package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type storeSnapshot struct {
	State                string
	Version              int
	Target               string
	HasRef               bool `json:"has_ref"`
	ModelVersion         int  `json:"model_version"`
	Grants               []string
	Checks, Calls, Units int
	LastCheck            string `json:"last_check"`
}

func storeClient(t *testing.T, st *appStore, s Scope) func(project, path, body string, want int) map[string]storeSnapshot {
	t.Helper()
	m := http.NewServeMux()
	st.routes(m)
	session := newID() + newID()
	_, err := st.db.Exec(`INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, sum(session), s.User)
	if err != nil {
		t.Fatal(err)
	}
	return func(project, path, body string, want int) map[string]storeSnapshot {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/projects/"+project+"/appstore"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: session})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d: %s", path, w.Code, want, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "ref:") || strings.Contains(w.Body.String(), "mock-private") {
			t.Fatal("exposed credential reference or provider details")
		}
		if want != 200 {
			return nil
		}
		var response struct {
			Catalog []storeSpec
			Project struct{ Installed map[string]storeSnapshot }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"platform", "byok", "coze-cn", "coze-global", "dify", "gptbots", "openai-responses", "google-text", "google-voice"} {
			if !slices.ContainsFunc(response.Catalog, func(s storeSpec) bool { return s.ID == id && s.NameEN != "" && s.NameZH != "" && len(s.Scopes) > 0 }) {
				t.Fatal("missing store entry", id)
			}
		}
		return response.Project.Installed
	}
}

func storeUseTx(t *testing.T, a *App, want int, fn func(*sql.Tx) error) {
	t.Helper()
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	err = fn(tx)
	if want == 200 {
		if err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return
	}
	var e *requestError
	if !errors.As(err, &e) || e.Status != want {
		t.Fatalf("wanted %d, got %v", want, err)
	}
}

func TestAppStoreProjectLifecycleAndUsage(t *testing.T) {
	a := testApp(t)
	s, peer := testProject(t, a), testProject(t, a)
	st := &appStore{App: a}
	call := storeClient(t, st, s)
	p := s.Project
	call(peer.Project, "", "", 403)
	if _, err := a.db.Exec("INSERT INTO members VALUES($1,$2,'agent')", peer.Project, s.User); err != nil {
		t.Fatal(err)
	}
	call(peer.Project, "", "", 403)
	call(peer.Project, "/dify/install", `{"version":0}`, 403)
	call(p, "/unknown/install", `{"version":0}`, 404)
	call(p, "/dify/install", `{}`, 400)
	call(p, "/dify/install", `{"version":0,"project":"other"}`, 400)
	if got := call(p, "/dify/install", `{"version":0}`, 200)["dify"]; got.State != "disabled" || got.Version != 1 || len(got.Grants) != 0 || got.HasRef {
		t.Fatalf("unsafe defaults %+v", got)
	}
	call(p, "/dify/install", `{"version":0}`, 409)
	call(p, "/dify/enable", `{"version":1}`, 409)
	if got := call(p, "/dify/check", `{"version":1}`, 200)["dify"]; got.LastCheck != "settings_missing" || got.Checks != 1 {
		t.Fatal(got)
	}
	for _, invalid := range []string{
		`{"version":1,"target":"app","grants":["bot.reply"],"credential_ref":"sk-private"}`,
		`{"version":1,"target":"https://invalid","grants":[],"credential_ref":"ref:desk"}`,
		`{"version":1,"target":"app","grants":[],"credential_ref":"ref:desk","url":"local"}`,
		`{"version":1,"target":"app","grants":[],"credential_ref":"ref:desk","script":"eval"}`,
		`{"version":1,"target":"app","grants":["tool.voice"],"credential_ref":"ref:desk"}`,
		`{"version":1,"target":"app","grants":["bot.reply","bot.reply"],"credential_ref":"ref:desk"}`,
	} {
		call(p, "/dify/save", invalid, 400)
	}
	call(p, "/dify/save", `{"version":1,"target":"sales","grants":[],"credential_ref":"ref:desk"}`, 200)
	call(p, "/dify/enable", `{"version":2}`, 409)
	call(p, "/dify/save", `{"version":2,"target":"sales","grants":["bot.reply"]}`, 200)
	if got := call(p, "/dify/check", `{"version":3}`, 200)["dify"]; got.LastCheck != "provider_missing" || !got.HasRef || got.Calls != 0 {
		t.Fatal(got)
	}
	if got := call(p, "/dify/enable", `{"version":3}`, 200)["dify"]; got.State != "enabled" || got.Version != 4 {
		t.Fatal(got)
	}
	if len(storeClient(t, st, peer)(peer.Project, "", "", 200)) != 0 {
		t.Fatal("another project saw our install")
	}
	guard := func(project, scope string, version, want int) {
		t.Helper()
		storeUseTx(t, a, want, func(tx *sql.Tx) error { return authorizeStoreApp(t.Context(), tx, project, "dify", scope, version) })
	}
	guard(peer.Project, "bot.reply", 4, 403)
	guard(p, "tool.text", 4, 403)
	guard(p, "bot.reply", 3, 403)
	guard(p, "bot.reply", 4, 200)
	use := func(tx *sql.Tx) error {
		return recordStoreAppUse(t.Context(), tx, p, "dify", "bot.reply", 4, "request-1", 17)
	}
	storeUseTx(t, a, 200, use)
	storeUseTx(t, a, 409, use)
	call(p, "/dify/disable", `{"version":4}`, 200)
	guard(p, "bot.reply", 5, 403)
	call(p, "/dify/enable", `{"version":5}`, 200)
	guard(p, "bot.reply", 4, 403)
	guard(p, "bot.reply", 6, 200)
	if got := call(p, "/dify/uninstall", `{"version":6}`, 200)["dify"]; got.State != "absent" || got.HasRef || got.Target != "" || len(got.Grants) != 0 || got.LastCheck != "" || got.Calls != 1 || got.Units != 17 || got.Checks != 2 {
		t.Fatalf("uninstall or usage %+v", got)
	}
	guard(p, "bot.reply", 6, 403)
	call(p, "/dify/check", `{"version":7}`, 409)
	call(p, "/dify/install", `{"version":7}`, 200)
	call(p, "/dify/save", `{"version":8,"target":"sales","grants":["bot.reply"]}`, 400)
	call(p, "/dify/save", `{"version":8,"target":"sales","grants":["bot.reply"],"credential_ref":"ref:new"}`, 200)
	call(p, "/dify/enable", `{"version":9}`, 200)
	guard(p, "bot.reply", 6, 403)
	guard(p, "bot.reply", 10, 200)
	if got := call(p, "/dify/revoke", `{"version":10}`, 200)["dify"]; got.State != "disabled" || got.HasRef || len(got.Grants) != 0 {
		t.Fatal(got)
	}
	guard(p, "bot.reply", 10, 403)
	var leaked, revoked bool
	if err := a.db.QueryRow(`SELECT bool_or(detail LIKE '%ref:%'),bool_or(action='appstore.revoke') FROM audit WHERE project_id=$1`, p).Scan(&leaked, &revoked); err != nil || leaked || !revoked {
		t.Fatal("audit events", err)
	}
}

type localStoreCheck func(context.Context, storeBinding) error

func (f localStoreCheck) Check(ctx context.Context, b storeBinding) error { return f(ctx, b) }

func TestAppStoreProviderContractAndIsolation(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	var checks int
	local := localStoreCheck(func(ctx context.Context, b storeBinding) error {
		checks++
		if ctx.Err() != nil || b.AppID != "coze-cn" || b.Target != "50671" || b.Version != 2 || !slices.Equal(b.Grants, []string{"bot.reply"}) {
			t.Fatalf("incorrect binding %+v", b)
		}
		if b.Project != s.Project || b.CredentialRef != "ref:local" {
			return errors.New("mock-private")
		}
		return nil
	})
	st := &appStore{App: a, providers: map[string]storeProvider{"coze-cn": local}}
	for _, tc := range []struct {
		s         Scope
		app, want string
	}{
		{s, "coze-cn", "local_ready"},
		{other, "coze-cn", "reference_unavailable"},
		{s, "coze-global", "provider_missing"},
	} {
		call := storeClient(t, st, tc.s)
		path := "/" + tc.app + "/"
		call(tc.s.Project, path+"install", `{"version":0}`, 200)
		call(tc.s.Project, path+"save", `{"version":1,"target":"50671","credential_ref":"ref:local","grants":["bot.reply"]}`, 200)
		got := call(tc.s.Project, path+"check", `{"version":2}`, 200)[tc.app]
		if got.LastCheck != tc.want || got.State != "disabled" || got.Checks != 1 || got.Calls != 0 {
			t.Fatal(got)
		}
	}
	if checks != 2 {
		t.Fatal("regional provider crossover")
	}
}

func TestAppStoreProjectModelBinding(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	p := s.Project
	call := storeClient(t, &appStore{App: a}, s)
	if _, err := a.db.Exec(`INSERT INTO ai_settings(project_id,version,mode,model) VALUES ($1,1,'platform','example')`, p); err != nil {
		t.Fatal(err)
	}
	call(p, "/byok/install", `{"version":0}`, 200)
	call(p, "/byok/save", `{"version":1,"model_version":1,"grants":["tool.text"]}`, 409)
	call(p, "/platform/install", `{"version":0}`, 200)
	call(p, "/platform/save", `{"version":1,"model_version":1,"grants":["tool.text"],"credential_ref":"ref:other"}`, 400)
	call(p, "/platform/save", `{"version":1,"model_version":1,"grants":["tool.text"]}`, 200)
	call(p, "/platform/enable", `{"version":2}`, 200)
	use := func(tx *sql.Tx) error { return authorizeStoreApp(t.Context(), tx, p, "platform", "tool.text", 3) }
	storeUseTx(t, a, 200, use)
	if _, err := a.db.Exec(`UPDATE ai_settings SET mode='byok',version=2,key_cipher='mock-private' WHERE project_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	storeUseTx(t, a, 409, use)
	if got := call(p, "/platform/check", `{"version":3}`, 200)["platform"]; got.LastCheck != "model_changed" {
		t.Fatal(got)
	}
	call(p, "/byok/save", `{"version":1,"model_version":2,"grants":["bot.reply"]}`, 200)
	call(p, "/byok/enable", `{"version":2}`, 200)
	call(p, "/byok/uninstall", `{"version":3}`, 200)
	var stillConfigured bool
	if err := a.db.QueryRow(`SELECT key_cipher IS NOT NULL FROM ai_settings WHERE project_id=$1`, p).Scan(&stillConfigured); err != nil || !stillConfigured {
		t.Fatal("uninstall changed shared model", err)
	}
}

func TestAppStoreNewSettingsRequireFreshGrant(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	p := s.Project
	call := storeClient(t, &appStore{App: a}, s)
	const path = "/google-voice/"
	call(p, path+"install", `{"version":0}`, 200)
	call(p, path+"save", `{"version":1,"target":"cloud-a","credential_ref":"ref:voice","grants":["tool.voice"]}`, 200)
	call(p, path+"enable", `{"version":2}`, 200)
	update := `{"version":3,"target":"cloud-b","credential_ref":"ref:replacement","grants":["tool.voice"]}`
	if got := call(p, path+"save", update, 200)["google-voice"]; got.State != "disabled" || got.Version != 4 || got.Target != "cloud-b" {
		t.Fatal("saved settings did not pause access", got)
	}
	call(p, path+"enable", `{"version":3}`, 409)
	storeUseTx(t, a, 403, func(tx *sql.Tx) error {
		return recordStoreAppUse(t.Context(), tx, p, "google-voice", "tool.voice", 3, "stale", 20)
	})
	call(p, path+"revoke", `{"version":4}`, 200)
	call(p, path+"save", update, 409)
	if got := call(p, "", "", 200)["google-voice"]; got.HasRef || len(got.Grants) > 0 || got.Calls != 0 {
		t.Fatal("stale update or usage persisted", got)
	}
	if _, err := a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", p, s.User); err != nil {
		t.Fatal(err)
	}
	call(p, path+"uninstall", `{"version":5}`, 403)
}
