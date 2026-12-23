package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type botTransport func(*http.Request) (*http.Response, error)

func (fn botTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

type botFixture struct {
	t                          *testing.T
	a                          *App
	svc                        *aiService
	owner                      Scope
	key, token, cookie, answer string
	response                   int
	calls                      atomic.Int32
	hook                       func()
	mux                        *http.ServeMux
}

func newBotFixture(t *testing.T) *botFixture {
	t.Helper()
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://mock.invalid/chat")
	t.Setenv("FLOWDESK_AI_MODELS", "example")
	t.Setenv("FLOWDESK_AI_PLATFORM_KEY", newID())
	t.Setenv("FLOWDESK_AI_BOT_RATE", "website-v1")
	t.Setenv("FLOWDESK_AI_BOT_CREDITS", "5")
	a := testApp(t)
	s := testProject(t, a)
	f := &botFixture{t: t, a: a, svc: newAIService(a), owner: s, cookie: newID() + newID(), response: 200,
		answer: `{"handoff":false,"replies":["Ships tomorrow"]}`, mux: http.NewServeMux()}
	a.botRoutes(f.mux)
	a.serviceReportRoutes(f.mux)
	f.key, f.token = testChatVisitor(t, a, s)
	f.exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(f.cookie), s.User)
	f.exec("INSERT INTO ai_settings(project_id,mode,model,version) VALUES($1,'platform','example',1)", s.Project)
	f.exec(`INSERT INTO ai_staff(project_id,id,name,language,instructions,handoff,libraries,enabled)
 VALUES($1,'staff','Robin','en','Support shipping','Refunds',ARRAY['sales'],true)`, s.Project)
	f.exec(`INSERT INTO knowledge_entries(project_id,id,library,kind,title,body,enabled,editor) VALUES
 ($1,'k','sales','faq','ship','Dispatch next day',true,$2),
 ($1,'k2','hidden','faq','ship','private',true,$2),
 ($1,'k3','sales','faq','ship','private',false,$2)`, s.Project, s.User)
	f.svc.client.Transport = botTransport(func(r *http.Request) (*http.Response, error) {
		f.calls.Add(1)
		payload, e := io.ReadAll(r.Body)
		if e != nil {
			return nil, e
		}
		if !bytes.Contains(payload, []byte("Dispatch next day")) || !bytes.Contains(payload, []byte("Support shipping")) ||
			bytes.Contains(payload, []byte("private")) || bytes.Contains(payload, []byte("example.org")) {
			t.Error("unauthorized context or missing staff evidence")
		}
		if f.hook != nil {
			f.hook()
		}
		raw, _ := json.Marshal(result{"choices": []result{{"message": result{"content": f.answer}}}})
		return &http.Response{StatusCode: f.response, Body: io.NopCloser(bytes.NewReader(raw)), Header: make(http.Header)}, nil
	})
	return f
}

func (f *botFixture) exec(q string, args ...any) {
	f.t.Helper()
	_, e := f.a.db.Exec(q, args...)
	chatMust(f.t, e)
}
func (f *botFixture) req(method, path string, body result, want int) result {
	f.t.Helper()
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/projects/"+f.owner.Project+path, bytes.NewReader(data))
	r.AddCookie(&http.Cookie{Name: "desk_session", Value: f.cookie})
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s expected %d got %d %s", path, want, w.Code, w.Body.String())
	}
	var out result
	chatMust(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}
func (f *botFixture) config() result { return f.req("GET", "/bot", nil, 200) }
func (f *botFixture) consent(mode string, cap int) result {
	cfg := f.config()
	return result{"version": cfg["version"], "mode": mode, "staff_id": "staff", "staff_version": 1, "quote": cfg["quote"], "consent": true, "auto_send": mode == "auto", "cap": cap, "candidates": 1}
}
func (f *botFixture) enable(mode string, cap int) {
	f.t.Helper()
	f.req("PUT", "/bot", f.consent(mode, cap), 200)
}
func (f *botFixture) fund() {
	f.t.Helper()
	chatMust(f.t, f.a.applyVerifiedPayment(f.t.Context(), fixtureCreditOrder(f.t, f.a, f.owner, newID())))
}
func (f *botFixture) row() chatSummary { return testChatRows(f.t, f.a, f.owner)[0] }
func (f *botFixture) receive(id, body string) {
	f.t.Helper()
	_, e := f.a.widgetPost(chatReq("", f.key, f.token, fmt.Sprintf(`{"client_id":%q,"body":%q}`, id, body)))
	chatMust(f.t, e)
}
func (f *botFixture) run() {
	f.t.Helper()
	chatMust(f.t, f.svc.runBot(f.t.Context()))
}
func (f *botFixture) messages() []chatMessage {
	f.t.Helper()
	v, e := f.a.widgetHistory(chatReq("", f.key, f.token, ""))
	chatMust(f.t, e)
	return v.([]chatMessage)
}
func (f *botFixture) check(status string, calls int32, spent, frozen float64) {
	f.t.Helper()
	cfg := f.config()
	jobs := cfg["jobs"].([]any)
	if len(jobs) == 0 || jobs[0].(map[string]any)["status"] != status || f.calls.Load() != calls || cfg["spent"] != spent || cfg["frozen"] != frozen {
		f.t.Fatalf("want %s %d calls spent %v frozen %v, got %v calls spent %v frozen %v jobs %v", status, calls, spent, frozen, f.calls.Load(), cfg["spent"], cfg["frozen"], jobs)
	}
}
func (f *botFixture) action(action string) {
	f.t.Helper()
	c := f.row()
	f.req("POST", "/conversations/"+c.ID+"/bot", result{"version": c.Version, "action": action}, 200)
}

func TestBotAuthorizationSuggestionAndPrivateDraft(t *testing.T) {
	f := newBotFixture(t)
	f.fund()
	f.receive("one", "ship")
	if f.config()["mode"] != "off" {
		t.Fatal("enabled by default")
	}
	for _, key := range []string{"version", "consent", "cap", "staff_version", "candidates", "auto_send"} {
		body := f.consent("auto", 100)
		delete(body, key)
		f.req("PUT", "/bot", body, 400)
	}
	forged := f.consent("auto", 100)
	forged["quote"] = "changed"
	f.req("PUT", "/bot", forged, 409)
	other := testProject(t, f.a)
	cookie := f.cookie
	f.cookie = newID() + newID()
	f.exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(f.cookie), other.User)
	f.req("GET", "/bot", nil, 403)
	f.exec("INSERT INTO members VALUES($1,$2,'agent')", f.owner.Project, other.User)
	f.req("GET", "/bot", nil, 403)
	path := "/conversations/" + f.row().ID + "/bot"
	f.req("GET", path, nil, 403)
	f.cookie = cookie
	p := f.req("POST", "/bot/preview", result{"staff_id": "staff", "question": "ship"}, 200)
	if len(p["sources"].([]any)) != 1 || p["handoff"] != false {
		t.Fatalf("preview %v", p)
	}
	f.enable("manual", 20)
	f.run()
	if len(f.config()["jobs"].([]any)) != 0 || f.calls.Load() != 0 {
		t.Fatal("backfilled a message or charged a preview")
	}
	f.receive("two", "ship")
	f.run()
	f.check("manual", 0, 0, 0)
	in := f.req("GET", path, nil, 200)
	generate := result{"action": "generate", "version": f.row().Version, "incoming_id": in["incoming_id"]}
	f.req("POST", path, generate, 200)
	f.req("POST", path, generate, 409)
	f.run()
	f.check("candidate", 1, 5, 0)
	out := f.req("GET", path, nil, 200)
	if out["replies"].([]any)[0] != "Ships tomorrow" || len(f.messages()) != 2 {
		t.Fatal("candidate visibility")
	}
	f.exec("UPDATE knowledge_entries SET version=version+1 WHERE project_id=$1 AND id='k'", f.owner.Project)
	if len(f.req("GET", path, nil, 200)["replies"].([]any)) != 0 {
		t.Fatal("stale candidate exposed")
	}
	body := f.consent("suggest", 20)
	body["candidates"] = 2
	f.req("PUT", "/bot", body, 200)
	f.answer = `{"handoff":false,"replies":["First","Second"]}`
	f.receive("three", "ship")
	f.run()
	f.check("candidate", 2, 10, 0)
	out = f.req("GET", path, nil, 200)
	if len(out["replies"].([]any)) != 2 || len(f.messages()) != 3 {
		t.Fatal("automatic drafts")
	}
	_, e := f.a.staffPost(chatReq(f.row().ID, "", "", `{"client_id":"approve","kind":"outgoing","body":"Second, edited"}`), f.owner)
	chatMust(t, e)
	if got := f.messages()[3]; got.Body != "Second, edited" || got.Author != "Owner" {
		t.Fatal("edited reply")
	}
}

func TestBotDeliveryAndManualTakeover(t *testing.T) {
	f := newBotFixture(t)
	f.fund()
	f.enable("auto", 50)
	f.receive("one", "ship")
	f.receive("one", "ship")
	_, e := f.a.staffPost(chatReq(f.row().ID, "", "", `{"client_id":"note","kind":"note","body":"private"}`), f.owner)
	chatMust(t, e)
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if e := f.svc.runBot(t.Context()); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	f.run()
	f.check("sent", 1, 5, 0)
	m := f.messages()
	if len(m) != 2 || m[1].Body != "Ships tomorrow" || m[1].Author != "AI · Robin" || m[1].Kind != "outgoing" {
		t.Fatalf("visitor history %+v", m)
	}
	c := f.row()
	if c.Status != "bot" || c.Assignee != "" || c.Unread != 1 || !c.Waiting {
		t.Fatalf("bot claimed a human response %+v", c)
	}
	rows := f.req("GET", "/reports/service", nil, 200)["rows"].([]any)
	total := rows[0].(map[string]any)
	if total["outgoing"] != 0.0 || total["automated"] != 1.0 || total["first_samples"] != 0.0 {
		t.Fatalf("report attribution %v", rows)
	}
	big, e := f.a.bigTable(httptest.NewRequest("GET", "/", nil), f.owner)
	chatMust(t, e)
	first := big.(result)["rows"].([]result)[0]
	if first["outgoing"] != 0.0 || first["automated"] != 1.0 {
		t.Fatalf("big table attribution %v", first)
	}
	f.receive("two", "ship")
	f.hook = func() {
		c := f.row()
		chatDo(t, f.a, f.owner, c.ID, "claim", c.Version)
	}
	f.run()
	f.hook = nil
	f.check("superseded", 2, 10, 0)
	if f.row().Status != "open" || len(f.messages()) != 3 {
		t.Fatal("late reply after takeover")
	}
	chatDo(t, f.a, f.owner, c.ID, "unassign", f.row().Version)
	f.receive("three", "ship")
	f.run()
	f.check("superseded", 2, 10, 0)
	f.action("resume")
	f.receive("four", "ship")
	f.action("pause")
	f.action("resume")
	f.run()
	f.check("stale", 2, 10, 0)
	f.receive("five", "ship")
	f.run()
	f.check("sent", 3, 15, 0)
	f.receive("six", "请转人工")
	f.run()
	f.check("handoff", 3, 15, 0)
	if f.row().Status != "unassigned" {
		t.Fatal("handoff did not return to queue")
	}
	f.receive("seven", "ship")
	f.run()
	f.check("sent", 4, 20, 0)
	f.enable("off", 0)
	if f.row().Status != "unassigned" {
		t.Fatal("disabled bot still handling the conversation")
	}
	expectCreditState(t, f.a, f.owner, 80, 0, 9)
}

func TestBotHoldsRevocationAndTurnOrdering(t *testing.T) {
	f := newBotFixture(t)
	f.enable("auto", 20)
	f.receive("zero", "ship")
	f.run()
	f.check("insufficient", 0, 0, 0)
	f.fund()
	f.receive("one", "ship")
	f.receive("two", "ship")
	f.run()
	f.check("pending", 0, 0, 0)
	f.response = 429
	f.run()
	f.check("rejected", 1, 0, 0)
	f.receive("three", "ship")
	f.response = 503
	f.run()
	f.run()
	f.check("unknown", 2, 0, 5)
	f.response = 200
	f.receive("four", "ship")
	f.answer = `{"handoff":true,"replies":[]}`
	f.run()
	f.check("handoff", 3, 5, 5)
	f.receive("five", "ship")
	f.answer = `{"replies":["never publish"]}`
	f.run()
	f.check("invalid", 4, 10, 5)
	f.enable("off", 0)
	f.req("PUT", "/bot", f.consent("auto", 10), 400)
	f.enable("auto", 15)
	f.receive("six", "ship")
	f.run()
	f.check("cap", 4, 10, 5)
	f.enable("auto", 30)
	f.receive("seven", "ship")
	t.Setenv("FLOWDESK_AI_BOT_CREDITS", "9")
	f.run()
	f.check("stale", 4, 10, 5)
	t.Setenv("FLOWDESK_AI_BOT_CREDITS", "5")
	f.receive("eight", "no match")
	f.run()
	f.check("no_match", 4, 10, 5)
	f.answer = `{"handoff":false,"replies":["not allowed"]}`
	f.receive("nine", "ship")
	f.hook = func() {
		f.exec("UPDATE knowledge_entries SET enabled=false WHERE project_id=$1 AND id='k'", f.owner.Project)
	}
	f.run()
	f.hook = nil
	f.check("superseded", 5, 15, 5)
	f.exec("UPDATE knowledge_entries SET enabled=true WHERE project_id=$1 AND id='k'", f.owner.Project)
	f.exec(`INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value,enabled)
 VALUES($1,'r',$2,'r','sale','sale','reply','Rule wins',true)`, f.owner.Project, f.owner.User)
	f.receive("ten", "ship sale")
	f.run()
	f.check("superseded", 5, 15, 5)
	if f.row().LastMessage != "Rule wins" {
		t.Fatal("automation priority")
	}
	f.receive("eleven", "ship")
	f.hook = func() { f.exec("UPDATE ai_staff SET enabled=false WHERE project_id=$1", f.owner.Project) }
	f.run()
	f.check("superseded", 6, 20, 5)
	if f.config()["mode"] != "off" {
		t.Fatal("employee disabled without revocation")
	}
	for _, m := range f.messages() {
		if strings.Contains(m.Body, "not allowed") {
			t.Fatal("stale answer leaked")
		}
	}
	expectCreditState(t, f.a, f.owner, 75, 5, 12)
}

func TestBotPublicReplyAndAccessRevocation(t *testing.T) {
	f := newBotFixture(t)
	f.fund()
	f.enable("auto", 40)
	f.receive("one", "ship")
	f.hook = func() {
		_, e := f.a.staffPost(chatReq(f.row().ID, "", "", `{"client_id":"manual","kind":"outgoing","body":"Handled by a person"}`), f.owner)
		chatMust(t, e)
	}
	f.run()
	f.hook = nil
	f.check("superseded", 1, 5, 0)
	if len(f.messages()) != 2 || f.row().LastMessage != "Handled by a person" {
		t.Fatal("manual reply raced with direct bot output")
	}
	c := f.row()
	chatDo(t, f.a, f.owner, c.ID, "close", c.Version)
	f.receive("two", "ship")
	f.run()
	f.check("superseded", 1, 5, 0)
	if !f.req("GET", "/conversations/"+c.ID+"/bot", nil, 200)["paused"].(bool) {
		t.Fatal("reopening silently re-enabled bot")
	}
	f.action("resume")
	f.receive("three", "ship")
	f.hook = func() { f.receive("four", "ship") }
	f.run()
	f.hook = nil
	f.check("pending", 2, 10, 0)
	if len(f.messages()) != 5 {
		t.Fatal("bot replied to superseded turn")
	}
	f.run()
	f.check("sent", 3, 15, 0)
	f.receive("five", "ship")
	f.hook = func() { f.enable("off", 0) }
	f.run()
	f.hook = nil
	f.check("superseded", 4, 20, 0)
	if len(f.messages()) != 7 || f.row().Status != "unassigned" {
		t.Fatal("late message after project disable")
	}
	f.enable("auto", 40)
	f.receive("six", "ship")
	f.exec("UPDATE ai_settings SET version=version+1 WHERE project_id=$1", f.owner.Project)
	f.run()
	f.check("stale", 4, 20, 0)
	if f.config()["mode"] != "off" {
		t.Fatal("model update retained permissions")
	}
	f.enable("auto", 40)
	f.receive("seven", "ship")
	f.exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", f.owner.Project, f.owner.User)
	f.exec("UPDATE members SET role='owner' WHERE project_id=$1 AND user_id=$2", f.owner.Project, f.owner.User)
	f.run()
	f.check("stale", 4, 20, 0)
	if f.config()["mode"] != "off" {
		t.Fatal("re-grant restored old consent")
	}
	f.enable("auto", 40)
	f.receive("eight", "ship")
	f.exec("UPDATE projects SET widget_enabled=false WHERE id=$1", f.owner.Project)
	f.run()
	f.check("stale", 4, 20, 0)
	if f.config()["mode"] != "off" {
		t.Fatal("widget disabled without revoking bot")
	}
	expectCreditState(t, f.a, f.owner, 80, 0, 9)
}

func TestBotFrozenCapAndInterruptedDispatch(t *testing.T) {
	f := newBotFixture(t)
	f.fund()
	f.enable("auto", 5)
	f.receive("one", "ship")
	f.hook = func() {
		f.hook = nil
		f.receive("two", "ship")
		f.run()
		f.check("cap", 1, 0, 5)
	}
	f.run()
	f.check("cap", 1, 5, 0)
	if len(f.messages()) != 2 {
		t.Fatal("superseded turn was sent")
	}
	f.enable("auto", 10)
	f.receive("three", "ship")
	f.hook = func() {
		f.exec("UPDATE bot_jobs SET updated_at=now()-interval '3 minutes' WHERE status='running' AND project_id=$1", f.owner.Project)
		f.run()
	}
	f.run()
	f.run()
	f.check("unknown", 2, 5, 5)
	if len(f.messages()) != 3 {
		t.Fatal("uncertain request was sent or retried")
	}
	expectCreditState(t, f.a, f.owner, 90, 5, 4)
}
