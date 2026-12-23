package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type friendFixture struct {
	account HostedAccount
	result  friendReceipt
}

func (f friendFixture) AuthorizedWhatsApp(context.Context, string) (HostedAccount, error) {
	return f.account, nil
}
func (f friendFixture) LookupFriend(context.Context, HostedAccount, string) (friendReceipt, error) {
	return f.result, nil
}

type friendResponse struct {
	ID, Preview, Creator string
	Authorized, Replay   bool
	Rows                 []friendRow
	Total, Exclusions    int
	Accounts             []struct{ ID, Name string }
	AccountID            string `json:"account_id"`
	AccountName          string `json:"account_name"`
	AccountActive        bool   `json:"account_active"`
	ProviderReady        bool   `json:"provider_ready"`
	Items                []friendResponse
}

func friendHTTP(t *testing.T, a *App, owners ...Scope) func(Scope, string, result, int) friendResponse {
	m := http.NewServeMux()
	a.friendImportRoutes(m)
	token := map[string]string{}
	for _, s := range owners {
		token[s.User] = newID() + newID()
		_, e := a.db.Exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token[s.User]), s.User)
		chatMust(t, e)
	}
	return func(s Scope, path string, in result, want int) friendResponse {
		t.Helper()
		method := "GET"
		if in != nil {
			method = "POST"
		}
		b, _ := json.Marshal(in)
		r := httptest.NewRequest(method, "/api/projects/"+s.Project+"/friend-imports"+path, bytes.NewReader(b))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: token[s.User]})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s got %d want %d", method, path, w.Code, want)
		}
		if strings.Contains(w.Body.String(), "fixture-private") || strings.Contains(w.Body.String(), "secret_ref") {
			t.Error("account credentials in response")
		}
		var v friendResponse
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Error(e)
		}
		return v
	}
}

func TestFriendImport(t *testing.T) {
	a := testApp(t)
	one, two := testProject(t, a), testProject(t, a)
	ctx := t.Context()
	call := friendHTTP(t, a, one, two)
	check := func(v friendResponse, expected ...string) {
		t.Helper()
		if len(expected) != len(v.Rows) {
			t.Fatalf("got %d rows, expected %d", len(v.Rows), len(expected))
		}
		for i, r := range v.Rows {
			if r.Status != expected[i] {
				t.Fatalf("row %d = %s, want %s", i, r.Status, expected[i])
			}
		}
	}
	const raw = "phone\n+1 (202) 555-0100\n0012025550100\n123\n1,2\n+12025550101\n+12025550102\n+12025550103"
	_, err := a.db.Exec("INSERT INTO members VALUES($1,$2,'agent')", one.Project, two.User)
	chatMust(t, err)
	agent := Scope{one.Project, two.User, "agent"}
	call(agent, "", nil, 403)
	call(agent, "/preview", result{"csv": raw}, 403)
	call(agent, "/exclude", result{"phone": "+12025550100"}, 403)
	call(agent, "", result{}, 403)
	call(Scope{two.Project, one.User, "owner"}, "", nil, 403)
	for _, bad := range []string{"phone\n", "phone,password\n+12025550100,x", "phone\n\"broken", "phone\n" + strings.Repeat("+12025550100\n", 501)} {
		call(one, "/preview", result{"csv": bad}, 400)
	}
	call(one, "/preview", result{"csv": raw, "credentials": "x"}, 400)
	call(one, "/exclude", result{"phone": "0"}, 400)
	preview := func(s Scope, text string) friendResponse { return call(s, "/preview", result{"csv": text}, 200) }
	save := func(text string, v friendResponse) result {
		return result{"authorized": true, "csv": text, "preview": v.Preview}
	}
	initial := preview(one, raw)
	check(initial, "waiting", "duplicate", "phone", "columns", "waiting", "waiting", "waiting")
	if initial.Rows[0].Phone != "+12025550100" || initial.Rows[0].Line != 2 || call(one, "", nil, 200).Total != 0 {
		t.Fatal("preview or normalization")
	}
	call(one, "", result{"csv": raw, "preview": initial.Preview}, 400)
	call(one, "", result{"csv": raw, "preview": initial.Preview, "authorized": false}, 400)
	call(one, "", result{"csv": raw, "authorized": true}, 400)
	call(two, "", save(raw, initial), 409)
	for range 2 {
		call(one, "/exclude", result{"phone": "0012025550101"}, 200)
	}
	call(one, "", save(raw, initial), 409)
	v := preview(one, raw)
	check(v, "waiting", "duplicate", "phone", "columns", "excluded", "waiting", "waiting")
	ids := make([]string, 5)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() { ids[i] = call(one, "", save(raw, v), 200).ID })
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatal("concurrent replay created multiple batches")
		}
	}
	id := ids[0]
	detail := func() friendResponse { return call(one, "/"+id, nil, 200) }
	if d := detail(); d.Creator != "Owner" || !d.Authorized {
		t.Fatal("authorization")
	}
	if d := call(one, "", nil, 200); d.Total != 1 || d.Exclusions != 1 {
		t.Fatal("batch list")
	}
	if d := preview(one, "\uFEFF"+strings.ReplaceAll(raw, "\n", "\r\n")); !d.Replay || d.ID != id {
		t.Fatal("duplicate file")
	}
	call(two, "/"+id, nil, 404)
	call(agent, "/"+id, nil, 403)
	check(preview(two, raw), "waiting", "duplicate", "phone", "columns", "waiting", "waiting", "waiting")
	check(preview(one, "phone\n+12025550100\n+12025550104"), "duplicate", "waiting")
	var audited bool
	chatMust(t, a.db.QueryRow(`SELECT EXISTS(SELECT FROM friend_batches b JOIN audit a ON a.project_id=b.project_id AND a.detail=b.id AND a.actor_id=b.actor_id
 WHERE b.project_id=$1 AND b.id=$2 AND b.actor_id=$3 AND b.created_at<=clock_timestamp() AND b.authorized AND a.action='friend.import')`, one.Project, id, one.User).Scan(&audited))
	if !audited {
		t.Fatal("missing authorization audit")
	}
	target := friendItem{one.Project, id, 2}
	provider := friendFixture{account: HostedAccount{ProjectID: two.Project, ExternalID: "fixture", Channel: "whatsapp"}}
	_, err = a.friendClaim(ctx, target, nil)
	chatStatus(t, err, 409)
	_, err = a.friendClaim(ctx, target, provider)
	chatStatus(t, err, 409)
	provider.account.ProjectID = one.Project
	call(one, "/exclude", result{"phone": "+12025550100"}, 200)
	_, err = a.friendClaim(ctx, target, provider)
	chatStatus(t, err, 409)
	check(detail(), "excluded", "duplicate", "phone", "columns", "excluded", "waiting", "waiting")
	target.Line = 7
	number, err := a.friendClaim(ctx, target, provider)
	chatMust(t, err)
	if number != "+12025550102" {
		t.Fatal("wrong number")
	}
	_, err = a.friendClaim(ctx, target, provider)
	chatStatus(t, err, 409)
	provider.result = friendReceipt{Request: "unrelated", ID: "sample", Added: true}
	chatStatus(t, a.friendReconcile(ctx, target, provider), 409)
	check(detail(), "excluded", "duplicate", "phone", "columns", "excluded", "unknown", "waiting")
	check(preview(one, "phone\n0012025550102"), "duplicate")
	provider.result = friendReceipt{Request: target.request(), ID: "sample", Failure: "permission"}
	chatMust(t, a.friendReconcile(ctx, target, provider))
	target.Line = 8
	_, err = a.friendClaim(ctx, target, provider)
	chatMust(t, err)
	provider.result = friendReceipt{Request: target.request(), ID: "sample2", Added: true}
	chatMust(t, a.friendReconcile(ctx, target, provider))
	check(detail(), "excluded", "duplicate", "phone", "columns", "excluded", "failed", "added")
	var count int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM chat_contacts").Scan(&count))
	if count != 0 {
		t.Fatal("fabricated chat contacts")
	}
}

type friendChannelFixture struct {
	provider, grant string
	lookups         []HostedAccount
	onLookup        func()
}

func (p *friendChannelFixture) Provider() string      { return p.provider }
func (p *friendChannelFixture) Authorization() string { return p.grant }
func (p *friendChannelFixture) LookupFriend(_ context.Context, account HostedAccount, request string) (friendReceipt, error) {
	p.lookups = append(p.lookups, account)
	if p.onLookup != nil {
		p.onLookup()
	}
	return friendReceipt{Request: request, ID: "fixture-receipt", Added: true}, nil
}

func TestFriendAccounts(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	call := friendHTTP(t, a, s, other)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := a.db.Exec(query, args...)
		chatMust(t, err)
	}
	if d := call(s, "", nil, 200); d.Accounts == nil || len(d.Accounts) != 0 || d.ProviderReady {
		t.Fatal("empty account list")
	}
	exec(`INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,secret_ref,status,expires_at)
 VALUES ($1,'wa','whatsapp','test','fixture-private-id','Desk','fixture-private-ref','active',now()+interval '1 hour'),
 ($1,'backup','whatsapp','test','backup','Other','ref','active',null),
 ($1,'line','line','test','line','LINE','ref','active',null),
 ($1,'api','whatsapp_api','test','api','Cloud','ref','active',null),
 ($1,'expired','whatsapp','test','expired','Expired','ref','active',now()),
 ($1,'offline','whatsapp','test','offline','Offline','ref','offline',null),
 ($1,'missing','whatsapp','test','missing','No key','','active',null),
 ($1,'revoked','whatsapp','test','revoked','Revoked','ref','revoked',null),
 ($2,'foreign','whatsapp','test','foreign','Foreign','ref','active',null)`, s.Project, other.Project)
	if d := call(s, "", nil, 200); len(d.Accounts) != 2 || d.Accounts[0].ID != "wa" || d.Accounts[1].ID != "backup" || d.ProviderReady {
		t.Fatalf("wrong connected accounts %v", d.Accounts)
	}
	const lines = "+1 202-555-0100\r\n   \r\n12025550100\n0012025550100\ninvalid\n+12025550101\n+12025550102\n+12025550103"
	for _, id := range []string{"line", "api", "expired", "offline", "missing", "revoked", "foreign"} {
		call(s, "/preview", result{"account_id": id, "phones": lines}, 409)
	}
	for _, in := range []result{
		{"phones": lines}, {"account_id": "wa", "phones": " \n "}, {"account_id": "wa", "phones": lines, "csv": "phone\n+12025550100"},
		{"account_id": "wa", "phones": strings.Repeat("+12025550100\n", 501)},
		{"account_id": "wa", "phones": strings.Repeat("1", 192*1024+1)},
		{"account_id": "wa", "phones": lines, "secret_ref": "forged"},
	} {
		call(s, "/preview", in, 400)
	}
	preview := func() friendResponse { return call(s, "/preview", result{"account_id": "wa", "phones": lines}, 200) }
	save := func(id, token string, yes bool, want int) friendResponse {
		t.Helper()
		return call(s, "", result{"account_id": id, "phones": lines, "preview": token, "authorized": yes}, want)
	}
	v := preview()
	if v.AccountID != "wa" || v.AccountName != "Desk" || len(v.Rows) != 7 || v.Rows[0].Line != 1 || v.Rows[0].Phone != "+12025550100" || v.Rows[1].Line != 3 || v.Rows[1].Status != "duplicate" || v.Rows[2].Status != "duplicate" || v.Rows[3].Status != "phone" {
		t.Fatalf("wrong paste preview %+v", v)
	}
	save("wa", v.Preview, false, 400)
	save("backup", v.Preview, true, 409)
	exec("UPDATE channel_accounts SET status='revoked' WHERE project_id=$1 AND id='wa'", s.Project)
	save("wa", v.Preview, true, 409)
	exec("UPDATE channel_accounts SET status='active',version=version+1 WHERE project_id=$1 AND id='wa'", s.Project)
	save("wa", v.Preview, true, 409)
	v = preview()
	call(s, "/exclude", result{"phone": "+1 202 555-0101"}, 200)
	save("wa", v.Preview, true, 409)
	v = preview()
	if v.Rows[4].Status != "excluded" || call(s, "", nil, 200).Total != 0 {
		t.Fatal("opt-out or preview changed history")
	}
	b := save("wa", v.Preview, true, 200)
	if b.ID == "" || b.AccountID != "wa" || !b.AccountActive || !b.Authorized || b.Rows[0].Line != 1 || b.Rows[4].Status != "excluded" {
		t.Fatal("binding or consent missing")
	}
	if d := save("wa", v.Preview, true, 200); !d.Replay || d.ID != b.ID {
		t.Fatal("batch replay failed")
	}
	if d := call(s, "", nil, 200); len(d.Items) != 1 || d.Items[0].AccountName != "Desk" || !d.Items[0].AccountActive {
		t.Fatal("missing batch account")
	}
	csv := call(s, "/preview", result{"account_id": "backup", "csv": "phone\n+12025550100"}, 200)
	if csv.AccountID != "backup" || csv.Rows[0].Status != "duplicate" {
		t.Fatal("CSV and paste must share project deduplication")
	}
	call(s, "/preview", result{"account_id": "backup", "phones": lines}, 200)
	p := &friendChannelFixture{provider: "test"}
	x := friendItem{s.Project, b.ID, 1}
	_, err := a.friendClaim(ctx, x, p)
	chatStatus(t, err, 409)
	p.grant = "authorized_third_party"
	p.provider = "wrong"
	_, err = a.friendClaim(ctx, x, p)
	chatStatus(t, err, 409)
	p.provider = "test"
	n, err := a.friendClaim(ctx, x, p)
	chatMust(t, err)
	if n != "+12025550100" {
		t.Fatal("incorrect claimed number")
	}
	p.grant = "unauthorized"
	chatStatus(t, a.friendReconcile(ctx, x, p), 409)
	p.grant = "authorized_third_party"
	exec("UPDATE channel_accounts SET status='offline' WHERE project_id=$1 AND id='wa'", s.Project)
	chatStatus(t, a.friendReconcile(ctx, x, p), 409)
	if len(p.lookups) != 0 {
		t.Fatal("unauthorized provider call")
	}
	exec("UPDATE channel_accounts SET status='active' WHERE project_id=$1 AND id='wa'", s.Project)
	chatMust(t, a.friendReconcile(ctx, x, p))
	if len(p.lookups) != 1 || p.lookups[0] != (HostedAccount{s.Project, "whatsapp", "fixture-private-id", "fixture-private-ref"}) {
		t.Fatal("lookup did not use the selected account")
	}
	x.Line = 7
	_, err = a.friendClaim(ctx, x, p)
	chatMust(t, err)
	p.onLookup = func() {
		exec("UPDATE channel_accounts SET status='revoked',version=version+1 WHERE project_id=$1 AND id='wa'", s.Project)
	}
	chatStatus(t, a.friendReconcile(ctx, x, p), 409)
	chatStatus(t, a.friendReconcile(ctx, x, p), 409)
	if len(p.lookups) != 2 {
		t.Fatal("provider called after revocation")
	}
	x.Line = 8
	_, err = a.friendClaim(ctx, x, p)
	chatStatus(t, err, 409)
	exec("UPDATE channel_accounts SET status='active',version=version+1 WHERE project_id=$1 AND id='wa'", s.Project)
	_, err = a.friendClaim(ctx, x, p)
	chatStatus(t, err, 409)
	if d := call(s, "/"+b.ID, nil, 200); d.AccountActive || d.Rows[0].Status != "added" || d.Rows[5].Status != "unknown" || d.Rows[6].Status != "waiting" {
		t.Fatal("revocation changed prior outcomes or stale grant resumed")
	}
}
