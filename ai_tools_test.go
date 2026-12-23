package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type mockToolMedia struct{}

func (mockToolMedia) Recognize(_ context.Context, _ aiModel, k string, b []byte) (string, string) {
	if len(b) == 0 {
		return "rejected", ""
	}
	return "success", "mock " + k
}

func TestAIToolGrantScopeAndSettlement(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	agent := Scope{s.Project, other.User, "agent"}
	exec := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, agent.User)
	exec("INSERT INTO ai_settings(project_id,mode,model,version) VALUES($1,'platform','sample',1)", s.Project)
	exec("INSERT INTO credit_accounts(project_id,balance) VALUES($1,100)", s.Project)
	exec("INSERT INTO quality_labels(project_id,name) VALUES($1,'Care')", s.Project)
	exec("INSERT INTO customer_tags(project_id,name,kind,ai_rule) VALUES($1,'Interested','ai','Asks about pricing'),($1,'Private','manual','')", s.Project)
	exec("INSERT INTO ai_staff(project_id,id,name,language,instructions,handoff,libraries,enabled) VALUES($1,'bot','Assistant','English','No promises','Ask staff','{help}',true)", s.Project)
	exec("INSERT INTO knowledge_entries(project_id,id,library,kind,title,body,enabled,editor) VALUES($1,'1','help','faq','Puzzle','Allowed fact',true,$2),($1,'2','secret','faq','Puzzle','Hidden fact',true,$2)", s.Project, s.User)
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://mock.invalid/chat")
	t.Setenv("FLOWDESK_AI_MODELS", "sample")
	t.Setenv("FLOWDESK_AI_MASTER_KEY", base64.StdEncoding.EncodeToString([]byte(newID())))
	t.Setenv("FLOWDESK_AI_PLATFORM_KEY", newID())
	t.Setenv("FLOWDESK_AI_TOOLS_RATE", "v1")
	t.Setenv("FLOWDESK_AI_TOOLS_CREDITS", "5")
	svc := &aiTools{newAIService(a), mockToolMedia{}}
	var calls atomic.Int32
	var hook func()
	code := 200
	output := `["First","Second"]`
	var last string
	svc.client.Transport = staffTransport(func(req *http.Request) (*http.Response, error) {
		calls.Add(1)
		b, err := io.ReadAll(req.Body)
		chatMust(t, err)
		last = string(b)
		for _, x := range []string{"internal", "Hidden fact", "Private", "example.org", "Mina", s.Project, s.User} {
			if strings.Contains(last, x) {
				t.Errorf("disclosed %s", x)
			}
		}
		if hook != nil {
			hook()
		}
		raw, _ := json.Marshal(result{"choices": []result{{"message": result{"content": output}}}})
		return &http.Response{StatusCode: code, Body: io.NopCloser(bytes.NewReader(raw))}, nil
	})
	req := func(method, id string, v any) *http.Request {
		b, _ := json.Marshal(v)
		r := httptest.NewRequest(method, "/", bytes.NewReader(b))
		r.SetPathValue("id", id)
		return r
	}
	settings := func() toolSettings {
		t.Helper()
		v, err := svc.settingsTools(req("GET", "", nil), s)
		chatMust(t, err)
		return v.(toolSettings)
	}
	_, err := svc.settingsTools(req("GET", "", nil), agent)
	chatStatus(t, err, 403)
	d := settings()
	if d.Enabled || d.Effective || d.Quote == "" || d.Price != 5 {
		t.Fatal("invalid defaults")
	}
	policy := toolPolicy{Tools: []string{"translate", "rewrite", "correct", "summary", "candidates", "tag", "qc", "image", "voice"}, History: 5, Candidates: 2, Auto: true, Staff: "bot", Labels: []string{"Care"}, Cap: 50, CallLimit: 25}
	save := func(enabled, consent bool, want int) {
		t.Helper()
		_, err := svc.settingsTools(req("PUT", "", result{"version": d.Version, "enabled": enabled, "policy": policy, "quote": d.Quote, "consent": consent}), s)
		if want != 200 {
			chatStatus(t, err, want)
			return
		}
		chatMust(t, err)
		d = settings()
	}
	save(true, false, 400)
	policy.Candidates = 0
	save(true, true, 400)
	policy.Candidates = 2
	policy.Labels = []string{"private"}
	save(true, true, 400)
	policy.Labels = []string{"Care"}
	save(true, true, 200)
	if !d.Effective {
		t.Fatal("grant inactive")
	}
	save(true, true, 200)
	key, token := testChatVisitor(t, a, s)
	_, err = a.widgetPost(chatReq("", key, token, `{"client_id":"one","body":"Puzzle"}`))
	chatMust(t, err)
	c := testChatRows(t, a, s)[0]
	chatDo(t, a, s, c.ID, "claim", c.Version)
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"note","kind":"note","body":"internal"}`), s)
	chatMust(t, err)
	get := func() result {
		t.Helper()
		v, err := svc.chatTools(req("GET", c.ID, nil), s)
		chatMust(t, err)
		return v.(result)
	}
	if get()["auto"] != true {
		t.Fatal("expected auto offer")
	}
	_, err = svc.chatTools(req("GET", c.ID, nil), other)
	chatStatus(t, err, 404)
	input := func(k string) toolInput {
		return toolInput{Tool: k, Version: d.Version, Confirmed: true, Latest: get()["latest"].(string), Request: newID()}
	}
	run := func(in toolInput, want int, status string) result {
		t.Helper()
		v, err := svc.runTool(req("POST", c.ID, in), s)
		if want != 200 {
			chatStatus(t, err, want)
			return nil
		}
		chatMust(t, err)
		if v.(result)["status"] != status {
			t.Fatalf("unexpected outcome %v", v)
		}
		return v.(result)
	}
	check := func(spent, frozen int64) {
		t.Helper()
		var balance, held int64
		chatMust(t, a.db.QueryRow("SELECT balance,held FROM credit_accounts WHERE project_id=$1", s.Project).Scan(&balance, &held))
		d := settings()
		if d.Spent != spent || d.Frozen != frozen || balance != 100-spent-frozen || held != frozen {
			t.Fatalf("spent %v frozen %v wallet %v/%v", d.Spent, d.Frozen, balance, held)
		}
	}
	in := input("candidates")
	in.Confirmed = false
	run(in, 400, "")
	in.Automatic = true
	_, err = svc.runTool(req("POST", c.ID, in), agent)
	chatStatus(t, err, 404)
	exec("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", s.Project, agent.User)
	_, err = svc.runTool(req("POST", c.ID, in), agent)
	chatStatus(t, err, 403)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, e := svc.runTool(req("POST", c.ID, in), s)
			if e != nil || v == nil {
				t.Errorf("replay %v", e)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 || !strings.Contains(last, "Allowed fact") {
		t.Fatal("automatic candidate replay or missing knowledge")
	}
	check(5, 0)
	run(input("qc"), 403, "")
	in = input("translate")
	in.Language = "English"
	output = `["Translated"]`
	run(in, 200, "success")
	if !strings.Contains(last, "Puzzle") {
		t.Fatal("missing incoming text")
	}
	in.Draft = "changed"
	run(in, 409, "")
	in = input("rewrite")
	in.Draft = "hello"
	in.Tone = "friendly"
	run(in, 200, "success")
	if strings.Contains(last, "Puzzle") {
		t.Fatal("included extra history")
	}
	in = input("correct")
	in.Draft = "test"
	code = 429
	run(in, 200, "rejected")
	check(15, 0)
	code = 503
	in = input("summary")
	run(in, 200, "unknown")
	run(in, 200, "unknown")
	check(15, 5)
	code = 200
	output = `{"labels":["Interested"],"reason":"Asked","evidence":1}`
	run(input("tag"), 200, "success")
	if !strings.Contains(last, "Asks about pricing") {
		t.Fatal("missing rule")
	}
	output = `{"labels":["Private"],"reason":"Asked","evidence":1}`
	run(input("tag"), 200, "unknown")
	in = input("image")
	in.Media = []byte("not an image")
	run(in, 400, "")
	in.Media = []byte("\x89PNG\r\n\x1a\n")
	run(in, 200, "success")
	in = input("voice")
	in.Media = []byte("RIFF0000WAVE")
	run(in, 200, "success")
	check(30, 10)
	var clean bool
	chatMust(t, a.db.QueryRow(`SELECT (SELECT count(*) FROM chat_messages WHERE project_id=$1 AND kind<>'activity')=2 AND
 NOT EXISTS(SELECT FROM chat_contacts WHERE project_id=$1 AND cardinality(tags)>0)`, s.Project).Scan(&clean))
	if !clean {
		t.Fatal("assistant mutated chat or tags")
	}
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"reply","kind":"outgoing","body":"Reply"}`), s)
	chatMust(t, err)
	c = testChatRows(t, a, s)[0]
	chatDo(t, a, s, c.ID, "close", c.Version)
	output = `{"score":79,"labels":["Care"],"reason":"Needs improvement","evidence":2}`
	run(input("qc"), 200, "success")
	chatMust(t, a.db.QueryRow("SELECT NOT EXISTS(SELECT FROM quality_events WHERE project_id=$1)", s.Project).Scan(&clean))
	if !clean {
		t.Fatal("unexpected quality event")
	}
	hook = func() { save(false, false, 200) }
	output = `["Summary"]`
	if run(input("summary"), 200, "superseded")["answer"].(result) != nil {
		t.Fatal("returned revoked answer")
	}
	hook = nil
	check(40, 10)
	save(true, true, 200)
	run(input("summary"), 409, "")
	t.Setenv("FLOWDESK_AI_TOOLS_CREDITS", "7")
	if settings().Effective {
		t.Fatal("repriced grant active")
	}
	save(true, true, 409)
	check(40, 10)
	own := newID()
	_, err = svc.save(req("PUT", "", result{"provider": "compatible", "model": "sample", "mode": "byok", "key": own, "version": 1}), s)
	chatMust(t, err)
	d = settings()
	if d.Effective || d.Price != 0 || d.Quote == "" {
		t.Fatal("BYOK must be independently authorized")
	}
	policy.CallLimit = d.Calls + 1
	save(true, true, 200)
	run(input("summary"), 200, "success")
	run(input("summary"), 409, "")
	check(40, 10)
	b, _ := json.Marshal(settings())
	if bytes.Contains(b, []byte(own)) || bytes.Contains(b, []byte("Puzzle")) || bytes.Contains(b, []byte("Reply")) {
		t.Fatal("sensitive data in usage history")
	}
}
