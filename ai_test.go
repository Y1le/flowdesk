package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type aiFixture struct {
	a                    *App
	api                  *aiService
	owner                apiTester
	scope                Scope
	path                 string
	calls, code          atomic.Int32
	userKey, platformKey string
}

func TestAIConcurrentReplayAndRevocation(t *testing.T) {
	f := newAIFixture(t)
	v := f.request("PUT", "/settings", result{"mode": "platform", "model": "platform-model", "version": 0}, 200)
	checkCreditErr(t, f.a.applyVerifiedPayment(t.Context(), fixtureCreditOrder(t, f.a, f.scope, newID())))
	payload, err := json.Marshal(result{"request_id": newID(), "quote": v["quote"]})
	checkCreditErr(t, err)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			out, err := f.api.test(httptest.NewRequest("POST", "/", bytes.NewReader(payload)), f.scope)
			if err != nil {
				t.Error(err)
				return
			}
			status := out.(result)["status"]
			if status != "success" && status != "running" {
				t.Error("unexpected replay state")
			}
		})
	}
	wg.Wait()
	if f.calls.Load() != 1 {
		t.Fatal("concurrent retry started multiple model requests")
	}
	expectCreditState(t, f.a, f.scope, 93, 0, 3)
	_, err = f.a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", f.scope.Project, f.scope.User)
	checkCreditErr(t, err)
	if _, err = f.api.selectModel(t.Context(), f.scope); err == nil {
		t.Fatal("access allowed after owner role changed")
	}
	f.request("POST", "/test", result{"request_id": newID(), "quote": v["quote"]}, 403)
	if f.calls.Load() != 1 {
		t.Fatal("revoked owner could spend credits")
	}
}

func TestAIUnconfiguredAndKeyRotation(t *testing.T) {
	f := newAIFixture(t)
	v := f.request("PUT", "/settings", result{"mode": "byok", "model": "own-model", "key": f.userKey, "version": 0}, 200)
	t.Setenv("FLOWDESK_AI_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(newID())))
	if _, err := newAIService(f.a).selectModel(t.Context(), f.scope); err == nil {
		t.Fatal("rotated key did not require reconfiguration")
	}
	t.Setenv("FLOWDESK_AI_ENDPOINT", "")
	m := http.NewServeMux()
	f.a.aiRoutes(m)
	server := httptest.NewServer(m)
	defer server.Close()
	f.owner.url = server.URL
	info := f.request("GET", "/settings", nil, 200)
	if info["ready"] != false || info["platform"] != false || info["byok"] != false || info["quote"] != "" {
		t.Fatal("unavailable model appeared ready")
	}
	f.request("POST", "/test", result{"request_id": newID(), "quote": v["quote"]}, 503)
	f.request("PUT", "/settings", result{"mode": "disabled", "version": v["version"]}, 200)
	var deleted bool
	checkCreditErr(t, f.a.db.QueryRow("SELECT key_cipher IS NULL FROM ai_settings WHERE project_id=$1", f.scope.Project).Scan(&deleted))
	if !deleted || f.calls.Load() != 0 {
		t.Fatal("key removal required an active provider")
	}
}

func newAIFixture(t *testing.T) *aiFixture {
	t.Helper()
	f := &aiFixture{a: testApp(t), userKey: newID(), platformKey: newID()}
	f.code.Store(200)
	fake := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Method != "POST" {
			t.Error("unexpected endpoint")
			w.WriteHeader(500)
			return
		}
		var data struct {
			Model    string
			Messages []struct{ Role, Content string }
		}
		if json.NewDecoder(r.Body).Decode(&data) != nil || len(data.Messages) != 1 || data.Messages[0].Role != "user" || data.Messages[0].Content != "Reply with OK." {
			t.Error("unexpected probe content")
			w.WriteHeader(400)
			return
		}
		key := f.userKey
		if data.Model == "platform-model" {
			key = f.platformKey
		} else if data.Model != "own-model" {
			t.Error("model outside allowlist")
		}
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("wrong credential selected")
		}
		if f.code.Load() == 302 {
			w.Header().Set("Location", "/leak")
		}
		w.WriteHeader(int(f.code.Load()))
		_ = json.NewEncoder(w).Encode(result{"choices": []result{{"message": result{"content": key}}}})
	}))
	t.Cleanup(fake.Close)
	t.Setenv("FLOWDESK_AI_ENDPOINT", fake.URL+"/v1/chat/completions")
	t.Setenv("FLOWDESK_AI_MODELS", "own-model,platform-model")
	t.Setenv("FLOWDESK_AI_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(newID())))
	t.Setenv("FLOWDESK_AI_PLATFORM_KEY", f.platformKey)
	t.Setenv("FLOWDESK_AI_TEST_CREDITS", "7")
	t.Setenv("FLOWDESK_AI_TEST_RATE", "test-v1")
	f.api = newAIService(f.a)
	f.api.client.Transport = fake.Client().Transport
	f.a.sandbox = true
	m := http.NewServeMux()
	f.a.identityRoutes(m)
	f.api.routes(m)
	server := httptest.NewServer(m)
	t.Cleanup(server.Close)
	f.owner = newAPITester(t, server.URL)
	f.owner.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var me testIdentity
	f.owner.request("GET", "/api/me", nil, &me, 200)
	f.scope = Scope{me.Projects[0].ID, me.User.ID, "owner"}
	f.path = "/api/projects/" + f.scope.Project + "/ai"
	return f
}

func (f *aiFixture) request(method, path string, body result, status int) result {
	f.owner.t.Helper()
	var raw json.RawMessage
	f.owner.request(method, f.path+path, body, &raw, status)
	for _, secret := range []string{f.userKey, f.platformKey, "Reply with OK.", "/v1/chat/completions"} {
		if strings.Contains(string(raw), secret) {
			f.owner.t.Fatal("secret, endpoint or prompt exposed")
		}
	}
	var out result
	if err := json.Unmarshal(raw, &out); err != nil {
		f.owner.t.Fatal(err)
	}
	return out
}

func TestAIProjectIsolationAndKeyLifecycle(t *testing.T) {
	f := newAIFixture(t)
	guest := newAPITester(t, f.owner.url)
	guest.request("GET", f.path+"/settings", nil, nil, 401)
	guest.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	guest.request("GET", f.path+"/settings", nil, nil, 403)
	var invite struct{ Token string }
	f.owner.request("POST", "/api/projects/"+f.scope.Project+"/invites", result{}, &invite, 200)
	guest.request("POST", "/api/invites/accept", invite, nil, 200)
	guest.request("GET", f.path+"/settings", nil, nil, 403)
	guest.request("PUT", f.path+"/settings", result{}, nil, 403)
	guest.request("POST", f.path+"/test", result{}, nil, 403)
	v := f.request("GET", "/settings", nil, 200)
	if v["mode"] != "disabled" || v["has_key"] != false || v["version"] != float64(0) {
		t.Fatal("expected disabled initial state")
	}
	for _, bad := range []result{
		{"mode": "byok", "model": "own-model", "version": 0},
		{"mode": "byok", "model": "own-model", "key": "abc\r\nBad: injected", "version": 0},
		{"mode": "platform", "model": "arbitrary", "version": 0},
		{"mode": "platform", "model": "own-model", "key": f.userKey, "version": 0},
		{"mode": "platform", "model": "own-model", "endpoint": "https://other.invalid", "version": 0},
	} {
		f.request("PUT", "/settings", bad, 400)
	}
	save := result{"mode": "byok", "model": "own-model", "key": f.userKey, "version": 0}
	v = f.request("PUT", "/settings", save, 200)
	if v["has_key"] != true || v["mode"] != "byok" {
		t.Fatal("key not configured")
	}
	f.request("PUT", "/settings", save, 409)
	var stored []byte
	checkCreditErr(t, f.a.db.QueryRow("SELECT key_cipher FROM ai_settings WHERE project_id=$1", f.scope.Project).Scan(&stored))
	if len(stored) == 0 || strings.Contains(string(stored), f.userKey) {
		t.Fatal("key stored without encryption")
	}
	var leaks bool
	checkCreditErr(t, f.a.db.QueryRow("SELECT EXISTS(SELECT FROM audit WHERE strpos(detail,$1)>0)", f.userKey).Scan(&leaks))
	if leaks {
		t.Fatal("key in audit")
	}
	v = f.request("PUT", "/settings", result{"mode": "byok", "model": "own-model", "version": v["version"]}, 200)
	p := result{"request_id": newID(), "quote": v["quote"]}
	for i := 0; i < 2; i++ {
		if f.request("POST", "/test", p, 200)["status"] != "success" {
			t.Fatal("BYOK probe failed")
		}
	}
	if f.calls.Load() != 1 {
		t.Fatal("duplicate probe escaped")
	}
	expectCreditState(t, f.a, f.scope, 0, 0, 0)
	other := testProject(t, f.a)
	_, err := f.a.db.Exec("INSERT INTO ai_settings(project_id,mode,model,key_cipher,version) VALUES($1,'byok','own-model',$2,1)", other.Project, stored)
	checkCreditErr(t, err)
	if _, err = f.api.selectModel(t.Context(), other); err == nil {
		t.Fatal("moved key was accepted in another project")
	}
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://different.invalid/test")
	if _, err = newAIService(f.a).selectModel(t.Context(), f.scope); err == nil {
		t.Fatal("key could be forwarded to a different endpoint")
	}
	v = f.request("PUT", "/settings", result{"mode": "disabled", "version": v["version"]}, 200)
	if v["has_key"] != false || v["mode"] != "disabled" {
		t.Fatal("BYOK key not removed")
	}
	if _, err = f.api.selectModel(t.Context(), f.scope); err == nil {
		t.Fatal("disabled model selected")
	}
	if f.calls.Load() != 1 {
		t.Fatal("unexpected provider call")
	}
}

func TestAICreditSettlementAndAmbiguity(t *testing.T) {
	f := newAIFixture(t)
	v := f.request("PUT", "/settings", result{"mode": "platform", "model": "platform-model", "version": 0}, 200)
	if v["test_credits"] != float64(7) {
		t.Fatal("operator quote missing")
	}
	probe := func() result { return result{"request_id": newID(), "quote": v["quote"]} }
	f.request("POST", "/test", result{"request_id": newID(), "quote": "stale"}, 409)
	f.request("POST", "/test", result{"request_id": newID(), "quote": v["quote"], "credits": 0}, 400)
	f.request("POST", "/test", probe(), 409)
	if f.calls.Load() != 0 {
		t.Fatal("called without reservation")
	}
	checkCreditErr(t, f.a.applyVerifiedPayment(t.Context(), fixtureCreditOrder(t, f.a, f.scope, newID())))
	cases := []struct {
		code          int32
		status        string
		balance, held int64
		entries       int
	}{
		{200, "success", 93, 0, 3}, {401, "rejected", 93, 0, 5}, {503, "unknown", 86, 7, 6}, {302, "unknown", 79, 14, 7},
	}
	for i, c := range cases {
		f.code.Store(c.code)
		p := probe()
		for j := 0; j < 2; j++ {
			if f.request("POST", "/test", p, 200)["status"] != c.status {
				t.Fatal("unexpected result")
			}
		}
		expectCreditState(t, f.a, f.scope, c.balance, c.held, c.entries)
		if int(f.calls.Load()) != i+1 {
			t.Fatal("provider called twice")
		}
	}
	t.Setenv("FLOWDESK_AI_TEST_CREDITS", "")
	if newAIService(f.a).testCredits != 0 {
		t.Fatal("unconfigured test price enabled")
	}
	for _, url := range []string{"http://host.invalid", "https://key@host.invalid", "https://host.invalid?key=value", "https://host.invalid/#key"} {
		t.Setenv("FLOWDESK_AI_ENDPOINT", url)
		if _, err := newAIService(f.a).selectModel(t.Context(), f.scope); err == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
}
