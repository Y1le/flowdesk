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

type analysisTransport func(*http.Request) (*http.Response, error)

func (fn analysisTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestAnalysisAIConsentBudgetAndPrecedence(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	exec("INSERT INTO ai_settings(project_id,mode,model,version) VALUES($1,'platform','sample',1)", s.Project)
	exec("INSERT INTO analysis_categories(project_id,id,main,sub) VALUES($1,'label','Product','Help')", s.Project)
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://mock.invalid/chat")
	t.Setenv("FLOWDESK_AI_MODELS", "sample,other")
	t.Setenv("FLOWDESK_AI_PLATFORM_KEY", newID())
	t.Setenv("FLOWDESK_AI_ANALYSIS_RATE", "analysis-v1")
	t.Setenv("FLOWDESK_AI_ANALYSIS_CREDITS", "5")
	svc := newAIService(a)
	var calls atomic.Int32
	var hook func()
	status := 200
	const valid = `{"category":1,"evidence":1,"kind":"app","subject":"Puzzle","sentiment":"positive","reason":"Guest praised the game"}`
	output := valid
	mock := analysisTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Contains(raw, []byte("Puzzle")) || !bytes.Contains(raw, []byte("Product")) {
			t.Error("missing allowed message")
		}
		for _, v := range []string{"previous", "internal", "staff reply", "example.org", "Mina", s.Project, s.User} {
			if bytes.Contains(raw, []byte(v)) {
				t.Error("unauthorized context")
			}
		}
		if hook != nil {
			hook()
		}
		b, _ := json.Marshal(result{"choices": []result{{"message": result{"content": output}}}})
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(b))}, nil
	})
	for _, p := range svc.providers {
		p.client.Transport = mock
	}
	req := func(scope Scope, body result, want int) result {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "PUT"
		}
		b, _ := json.Marshal(body)
		res, err := svc.analysisAISettings(httptest.NewRequest(method, "/", bytes.NewReader(b)), scope)
		if want != 200 {
			chatStatus(t, err, want)
			return nil
		}
		chatMust(t, err)
		return res.(result)
	}
	get := func() result { return req(s, nil, 200) }
	grant := func(cap int) result {
		d := get()
		return result{"enabled": true, "version": d["version"], "quote": d["quote"], "history": 1, "cap": cap, "consent": true}
	}
	enable := func(cap int) { req(s, grant(cap), 200) }
	disable := func() { req(s, result{"enabled": false, "version": get()["version"]}, 200) }
	run := func() { t.Helper(); chatMust(t, svc.runAnalysisAI(t.Context())) }
	check := func(want string, spent, frozen int64, n int32) {
		t.Helper()
		var current string
		chatMust(t, a.db.QueryRow("SELECT status FROM analysis_ai_jobs WHERE project_id=$1 ORDER BY seq DESC LIMIT 1", s.Project).Scan(&current))
		d := get()
		if current != want || d["spent"] != spent || d["frozen"] != frozen || calls.Load() != n {
			t.Fatalf("status %s spent %v frozen %v calls %d", current, d["spent"], d["frozen"], calls.Load())
		}
	}
	type sample struct{ session, evidence string }
	closeChat := func() sample {
		t.Helper()
		key, v := testChatVisitor(t, a, s)
		_, err := a.widgetPost(chatReq("", key, v, `{"client_id":"1","body":"previous"}`))
		chatMust(t, err)
		msg, err := a.widgetPost(chatReq("", key, v, `{"client_id":"2","body":"Puzzle is great"}`))
		chatMust(t, err)
		c := testChatRows(t, a, s)[0]
		_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"x","kind":"note","body":"internal"}`), s)
		chatMust(t, err)
		_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"r","kind":"outgoing","body":"staff reply"}`), s)
		chatMust(t, err)
		row := testChatRows(t, a, s)[0]
		chatDo(t, a, s, c.ID, "close", row.Version)
		p := sample{evidence: msg.(chatMessage).ID}
		chatMust(t, a.db.QueryRow("SELECT session_id FROM chat_messages WHERE project_id=$1 AND id=$2", s.Project, p.evidence).Scan(&p.session))
		return p
	}
	manual := func(p sample) {
		raw, _ := json.Marshal(annotationInput{Evidence: p.evidence, Category: "label", CategoryVersion: 1, Kind: "app", Subject: "Puzzle", Sentiment: "negative", Reason: "Human review", Version: 0})
		r := httptest.NewRequest("POST", "/", bytes.NewReader(raw))
		r.SetPathValue("id", p.session)
		_, err := a.sessionAnalysis(r, s)
		chatMust(t, err)
	}
	report := func(scope Scope, source string) int {
		t.Helper()
		data, err := a.sessionAnalysis(httptest.NewRequest("GET", "/?source="+source, nil), scope)
		chatMust(t, err)
		var d struct{ Total int }
		chatMust(t, json.Unmarshal(data.(json.RawMessage), &d))
		return d.Total
	}
	if get()["enabled"] != false || get()["ready"] != true {
		t.Fatal("not opt-in")
	}
	req(Scope{s.Project, s.User, "agent"}, grant(10), 403)
	req(Scope{s.Project, other.User, "owner"}, nil, 403)
	closeChat()
	for _, field := range []string{"enabled", "consent", "version", "history", "cap"} {
		d := grant(10)
		delete(d, field)
		req(s, d, 400)
	}
	invalid := grant(10)
	invalid["quote"] = "old"
	req(s, invalid, 409)
	enable(10)
	run()
	var count int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM analysis_ai_jobs").Scan(&count))
	if count != 0 {
		t.Fatal("old closure queued")
	}
	closeChat()
	run()
	check("insufficient", 0, 0, 0)
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), fixtureCreditOrder(t, a, s, newID())))
	first := closeChat()
	closeChat()
	closeChat()
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			if err := svc.runAnalysisAI(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	run()
	run()
	run()
	check("cap", 10, 0, 2)
	expectCreditState(t, a, s, 90, 0, 5)
	if report(s, "ai") != 2 || report(other, "ai") != 0 {
		t.Fatal("AI reporting or isolation")
	}
	manual(first)
	if report(s, "ai") != 1 || report(s, "manual") != 1 {
		t.Fatal("human did not override")
	}
	disable()
	req(s, grant(5), 400)
	enable(10)
	closeChat()
	run()
	check("cap", 10, 0, 2)
	enable(50)
	closeChat()
	disable()
	run()
	check("stale", 10, 0, 2)
	enable(50)
	closeChat()
	exec("UPDATE ai_settings SET model='other',version=version+1 WHERE project_id=$1", s.Project)
	run()
	check("stale", 10, 0, 2)
	if get()["enabled"] != false {
		t.Fatal("old model authorization reused")
	}
	exec("UPDATE ai_settings SET mode='byok',key_cipher='abc',version=version+1 WHERE project_id=$1", s.Project)
	req(s, grant(50), 409)
	exec("UPDATE ai_settings SET mode='platform',key_cipher=NULL,version=version+1 WHERE project_id=$1", s.Project)
	enable(50)
	p := closeChat()
	manual(p)
	run()
	check("stale", 10, 0, 2)
	p = closeChat()
	hook = func() { manual(p) }
	run()
	hook = nil
	check("superseded", 15, 0, 3)
	if report(s, "manual") != 3 || report(s, "ai") != 1 {
		t.Fatal("manual precedence")
	}
	status = 429
	closeChat()
	run()
	check("rejected", 15, 0, 4)
	status = 200
	output = `{"category":0}`
	closeChat()
	run()
	check("abstained", 20, 0, 5)
	output = strings.Replace(valid, `"evidence":1`, `"evidence":2`, 1)
	closeChat()
	run()
	run()
	check("unknown", 20, 5, 6)
	status = 500
	closeChat()
	run()
	run()
	check("unknown", 20, 10, 7)
	expectCreditState(t, a, s, 70, 10, 13)
	disable()
	req(s, grant(29), 400)
	enable(30)
	closeChat()
	run()
	check("cap", 20, 10, 7)
	enable(50)
	closeChat()
	t.Setenv("FLOWDESK_AI_ANALYSIS_CREDITS", "6")
	run()
	check("stale", 20, 10, 7)
	t.Setenv("FLOWDESK_AI_ANALYSIS_CREDITS", "5")
	closeChat()
	exec("UPDATE analysis_categories SET version=version+1,main='Changed' WHERE project_id=$1", s.Project)
	run()
	check("stale", 20, 10, 7)
	enable(50)
	closeChat()
	exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	run()
	req(s, nil, 403)
	exec("UPDATE members SET role='owner' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	check("stale", 20, 10, 7)
	if get()["enabled"] != false {
		t.Fatal("restoring role must not restore consent")
	}
}
