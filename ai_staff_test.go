package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type staffTransport func(*http.Request) (*http.Response, error)

func (fn staffTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestAIStaffAuthorizationAndDebug(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	var code, calls atomic.Int32
	code.Store(200)
	platform, own := newID(), newID()
	for _, prefix := range []string{"FLOWDESK_AI_", "FLOWDESK_OPENAI_", "FLOWDESK_DEEPSEEK_"} {
		t.Setenv(prefix+"MODELS", "fixture")
		t.Setenv(prefix+"PLATFORM_KEY", platform)
		t.Setenv(prefix+"DEBUG_CREDITS", "5")
		t.Setenv(prefix+"DEBUG_RATE", "fixture-v1")
	}
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://fixture.invalid/endpoint")
	t.Setenv("FLOWDESK_AI_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(newID())))
	svc := newAIService(a)
	for _, p := range svc.providers {
		p.client.Transport = staffTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			raw, _ := io.ReadAll(r.Body)
			body := string(raw)
			if !strings.Contains(body, "approved-fixture") || !strings.Contains(body, "退货") || strings.Contains(body, "private-fixture") || strings.Contains(body, "pending-fixture") || strings.Contains(body, own) || strings.Contains(body, platform) {
				t.Error("wrong retrieval scope or credential in request")
			}
			key := platform
			if p.provider == "deepseek" {
				key = own
			}
			if r.Header.Get("Authorization") != "Bearer "+key || r.URL.String() != p.endpoint || strings.Contains(body, "max_completion_tokens") != (p.provider == "openai") {
				t.Error("provider settings ignored")
			}
			return &http.Response{StatusCode: int(code.Load()), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"fixture output"}}]}`))}, nil
		})
	}
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.knowledgeRoutes(m)
	svc.routes(m)
	svc.staffRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	for _, client := range []apiTester{owner, agent} {
		client.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	s := Scope{me.Projects[0].ID, me.User.ID, "owner"}
	path := "/api/projects/" + s.Project
	other := "/api/projects/" + me.Projects[1].ID
	root := path + "/ai/staff"
	agent.request("GET", root, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", path+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", root, nil, nil, 403)
	agent.request("POST", root, result{}, nil, 403)
	for _, doc := range []struct {
		path, lib, body string
		enabled         bool
	}{
		{path, "甲", "approved-fixture", true}, {path, "乙", "private-fixture", true}, {path, "甲", "private-fixture", false}, {other, "甲", "private-fixture", true},
	} {
		owner.request("POST", doc.path+"/knowledge", result{"title": "退货", "kind": "faq", "library": doc.lib, "body": doc.body, "enabled": doc.enabled}, nil, 200)
	}
	owner.request("POST", path+"/knowledge/questions", result{"title": "退货", "library": "甲", "body": "pending-fixture"}, nil, 200)
	profile := result{"name": "Support", "language": "中文", "instructions": "staff-private-scope", "handoff": "人工接管", "enabled": true, "libraries": []string{"missing"}}
	owner.request("POST", root, profile, nil, 400)
	profile["libraries"] = []string{"甲"}
	var item struct{ ID string }
	owner.request("POST", root, profile, &item, 200)
	entry := root + "/" + item.ID
	agent.request("POST", entry+"/preview", result{}, nil, 403)
	owner.request("POST", entry+"/preview", result{"question": "退货"}, nil, 503)
	profile["version"] = 1
	owner.request("PUT", other+"/ai/staff/"+item.ID, profile, nil, 409)
	settings := path + "/ai/settings"
	owner.request("PUT", settings, result{"provider": "openai", "mode": "platform", "model": "fixture", "version": 0}, nil, 200)
	preview := func() result {
		var out result
		owner.request("POST", entry+"/preview", result{"question": "退货"}, &out, 200)
		b, _ := json.Marshal(out)
		if !strings.Contains(string(b), "approved-fixture") || strings.Contains(string(b), "private-fixture") || strings.Contains(string(b), "pending-fixture") || strings.Contains(string(b), own) || strings.Contains(string(b), platform) {
			t.Fatal("preview violates scope")
		}
		return result{"request_id": newID(), "question": "退货", "quote": out["quote"], "confirmed": true}
	}
	var check result
	owner.request("GET", root+"/check", nil, &check, 200)
	if check["credits"] != float64(5) || check["configured"] != true || check["enabled"] != float64(1) {
		t.Fatal("incomplete preflight")
	}
	agent.request("GET", root+"/check", nil, nil, 403)
	owner.request("POST", entry+"/preview", result{"question": "退货", "libraries": []string{"乙"}}, nil, 403)
	owner.request("POST", entry+"/preview", result{"question": "退货", "libraries": []string{"甲"}, "channel": "website"}, nil, 200)
	owner.request("POST", entry+"/preview", result{"question": "退货", "channel": "unknown"}, nil, 400)
	run := preview()
	agent.request("POST", entry+"/debug", run, nil, 403)
	run["confirmed"] = false
	owner.request("POST", entry+"/debug", run, nil, 400)
	run["confirmed"] = true
	owner.request("POST", entry+"/debug", run, nil, 409)
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), fixtureCreditOrder(t, a, s, newID())))
	run = preview()
	owner.request("PUT", entry, profile, nil, 200)
	owner.request("POST", entry+"/debug", run, nil, 409)
	if calls.Load() != 0 {
		t.Fatal("unconfirmed or stale preview sent")
	}
	for i, tc := range []struct {
		code          int32
		status        string
		balance, held int64
		entries       int
	}{
		{200, "success", 95, 0, 3}, {401, "rejected", 95, 0, 5}, {503, "unknown", 90, 5, 6}, {200, "success", 90, 5, 6},
	} {
		if i == 3 {
			owner.request("PUT", settings, result{"provider": "deepseek", "mode": "byok", "model": "fixture", "key": own, "version": 1}, nil, 200)
		}
		run = preview()
		code.Store(tc.code)
		for repeat := range 2 {
			var res result
			owner.request("POST", entry+"/debug", run, &res, 200)
			if res["status"] != tc.status || repeat == 0 && tc.status == "success" && res["answer"] != "fixture output" {
				t.Fatal("incorrect debug state")
			}
		}
		expectCreditState(t, a, s, tc.balance, tc.held, tc.entries)
		if int(calls.Load()) != i+1 {
			t.Fatal("duplicate generation")
		}
	}
	var staff json.RawMessage
	owner.request("GET", root, nil, &staff, 200)
	if !strings.Contains(string(staff), "unknown") || strings.Contains(string(staff), own) || strings.Contains(string(staff), platform) || strings.Contains(string(staff), "fixture output") {
		t.Fatal("unsafe or missing run history")
	}
	var n int
	checkCreditErr(t, a.db.QueryRow("SELECT count(*) FROM chat_messages").Scan(&n))
	if n != 0 {
		t.Fatal("debug sent a visitor message")
	}
	var traces string
	checkCreditErr(t, a.db.QueryRow("SELECT json_agg(d)::text FROM ai_staff_runs d").Scan(&traces))
	for _, secret := range []string{"退货", "approved-fixture", "staff-private-scope", platform, own, "fixture output"} {
		if strings.Contains(traces, secret) {
			t.Fatal("prompt or secret in trace")
		}
	}
	profile["enabled"], profile["version"] = false, 2
	owner.request("PUT", entry, profile, nil, 200)
	owner.request("POST", entry+"/preview", result{"question": "退货"}, nil, 409)
	owner.request("DELETE", entry, result{"version": 2}, nil, 409)
	owner.request("DELETE", entry, result{"version": 3}, nil, 200)
}
