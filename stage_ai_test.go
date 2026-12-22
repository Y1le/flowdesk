package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type stageRoundTrip func(*http.Request) (*http.Response, error)

func (fn stageRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestStageAIConsentAccountingAndOverrides(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	exec("UPDATE projects SET lifecycle_enabled=true WHERE id=$1", s.Project)
	exec("INSERT INTO ai_settings(project_id,mode,model,version) VALUES($1,'platform','sample',1)", s.Project)
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://mock.invalid/chat")
	t.Setenv("FLOWDESK_AI_MODELS", "sample")
	t.Setenv("FLOWDESK_AI_PLATFORM_KEY", newID())
	t.Setenv("FLOWDESK_AI_STAGE_RATE", "lifecycle-v1")
	t.Setenv("FLOWDESK_AI_STAGE_CREDITS", "5")
	svc := newAIService(a)
	var calls atomic.Int32
	outcome := 200
	var hook func()
	svc.client.Transport = stageRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		if !bytes.Contains(raw, []byte("public text")) || bytes.Contains(raw, []byte("private")) || bytes.Contains(raw, []byte("previous")) || bytes.Contains(raw, []byte("example.invalid")) {
			t.Error("message scope")
		}
		if hook != nil {
			hook()
		}
		return &http.Response{StatusCode: outcome, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"2"}}]}`)), Header: make(http.Header)}, nil
	})
	req := func(scope Scope, body result, want int) result {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "PUT"
		}
		raw, _ := json.Marshal(body)
		out, e := svc.stageSettings(httptest.NewRequest(method, "/", bytes.NewReader(raw)), scope)
		if want != 200 {
			chatStatus(t, e, want)
			return nil
		}
		chatMust(t, e)
		return out.(result)
	}
	get := func() result { return req(s, nil, 200) }
	consent := func(history, cap int) result {
		cfg := get()
		return result{"enabled": true, "version": cfg["version"], "quote": cfg["quote"], "history": history, "cap": cap, "consent": true}
	}
	enable := func(history, cap int) { req(s, consent(history, cap), 200) }
	disable := func() { req(s, result{"enabled": false, "version": get()["version"]}, 200) }
	run := func() { t.Helper(); chatMust(t, svc.runStageAI(t.Context())) }
	check := func(status string, used int64, total int32) {
		t.Helper()
		var last string
		chatMust(t, a.db.QueryRow("SELECT status FROM stage_ai_jobs WHERE project_id=$1 ORDER BY seq DESC LIMIT 1", s.Project).Scan(&last))
		if last != status || get()["committed"] != used || calls.Load() != total {
			t.Fatalf("got status=%s committed=%v calls=%d, expected %s %d %d", last, get()["committed"], calls.Load(), status, used, total)
		}
	}
	closeChat := func() chatSummary {
		t.Helper()
		k, v := testChatVisitor(t, a, s)
		_, e := a.widgetPost(chatReq("", k, v, `{"client_id":"1","body":"previous text"}`))
		chatMust(t, e)
		_, e = a.widgetPost(chatReq("", k, v, `{"client_id":"2","body":"public text"}`))
		chatMust(t, e)
		c := testChatRows(t, a, s)[0]
		_, e = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"x","kind":"note","body":"private text"}`), s)
		chatMust(t, e)
		c = testChatRows(t, a, s)[0]
		chatDo(t, a, s, c.ID, "close", c.Version)
		return c
	}
	if get()["enabled"] != false {
		t.Fatal("enabled without consent")
	}
	closeChat()
	for _, field := range []string{"history", "cap", "consent", "enabled", "version"} {
		data := consent(1, 10)
		delete(data, field)
		req(s, data, 400)
	}
	req(s, consent(51, 10), 400)
	req(s, consent(1, 0), 400)
	req(Scope{s.Project, s.User, "agent"}, nil, 403)
	req(Scope{s.Project, newID(), "owner"}, nil, 403)
	req(s, result{"enabled": true, "version": 0, "history": 1, "cap": 10, "quote": "bad", "consent": true}, 409)
	enable(0, 10)
	run()
	var n int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM stage_ai_jobs").Scan(&n))
	if n != 0 {
		t.Fatal("backfilled old session")
	}
	closeChat()
	run()
	check("empty", 0, 0)
	enable(1, 10)
	closeChat()
	run()
	check("insufficient", 0, 0)
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), fixtureCreditOrder(t, a, s, newID())))
	closeChat()
	closeChat()
	closeChat()
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if e := svc.runStageAI(t.Context()); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	run()
	run()
	run()
	check("cap", 10, 2)
	expectCreditState(t, a, s, 90, 0, 5)
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM lifecycle_history WHERE source='ai' AND model='sample' AND credits=5").Scan(&n))
	if n != 2 {
		t.Fatal("missing AI history")
	}
	disable()
	enable(1, 10)
	closeChat()
	run()
	check("cap", 10, 2)
	req(s, consent(1, 5), 400)
	enable(1, 40)
	closeChat()
	t.Setenv("FLOWDESK_AI_STAGE_CREDITS", "6")
	run()
	check("stale", 10, 2)
	t.Setenv("FLOWDESK_AI_STAGE_CREDITS", "5")
	closeChat()
	disable()
	run()
	check("stale", 10, 2)
	enable(1, 40)
	c := closeChat()
	hook = func() {
		var first string
		chatMust(t, a.db.QueryRow("SELECT id FROM lifecycle_stages WHERE project_id=$1 ORDER BY sort LIMIT 1", s.Project).Scan(&first))
		b, _ := json.Marshal(result{"stage_id": first, "stage_version": 1, "contacts": []result{{"id": c.ContactID, "version": 0}}})
		_, e := a.lifecycle(httptest.NewRequest("PUT", "/", bytes.NewReader(b)), s)
		chatMust(t, e)
	}
	run()
	hook = nil
	check("superseded", 15, 3)
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM lifecycle_history WHERE contact_id=$1 AND source='manual'", c.ContactID).Scan(&n))
	if n != 1 {
		t.Fatal("manual edit lost")
	}
	closeChat()
	outcome = 429
	run()
	check("rejected", 15, 4)
	closeChat()
	outcome = 500
	run()
	run()
	check("unknown", 20, 5)
	expectCreditState(t, a, s, 80, 5, 10)
	closeChat()
	exec("UPDATE ai_settings SET version=version+1 WHERE project_id=$1", s.Project)
	run()
	check("stale", 20, 5)
	enable(1, 40)
	closeChat()
	exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	run()
	req(s, nil, 403)
	exec("UPDATE members SET role='owner' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	check("stale", 20, 5)
	if get()["enabled"] != false {
		t.Fatal("restored consent after revocation")
	}
	exec("UPDATE ai_settings SET mode='byok',key_cipher=decode('00','hex'),version=version+1 WHERE project_id=$1", s.Project)
	if get()["ready"] != false {
		t.Fatal("uncapped BYOK")
	}
	req(s, consent(1, 40), 409)
}
