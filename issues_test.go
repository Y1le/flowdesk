package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestIssueBatch(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	exec("INSERT INTO ai_settings(project_id,mode,model,version) VALUES($1,'platform','sample',1)", s.Project)
	t.Setenv("FLOWDESK_AI_ENDPOINT", "https://mock.invalid/chat")
	t.Setenv("FLOWDESK_AI_MODELS", "sample")
	t.Setenv("FLOWDESK_AI_PLATFORM_KEY", newID())
	t.Setenv("FLOWDESK_AI_ISSUE_RATE", "issue-v1")
	t.Setenv("FLOWDESK_AI_ISSUE_CREDITS", "2")
	svc := newAIService(a)
	calls := 0
	answer := "delivery"
	svc.client.Transport = staffTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, e := io.ReadAll(r.Body)
		chatMust(t, e)
		if strings.Contains(string(raw), "secret") || !strings.Contains(string(raw), "visitor-request") {
			t.Fatal("wrong outbound scope")
		}
		status := 200
		if answer == "reject" {
			status = 429
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(fmt.Sprintf(`{"choices":[{"message":{"content":"%s"}}]}`, answer)))}, nil
	})
	exec(`INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'v','secret')`, s.Project)
	exec(`INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'c','v')`, s.Project)
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at)
 SELECT $1,'c','s'||n,'2026-02-12 04:00Z'::timestamptz+n*interval '1 minute','2026-02-12 04:00Z'::timestamptz+n*interval '1 minute'+interval '30 seconds' FROM generate_series(1,31)n`, s.Project)
	exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,body,author,user_id,client_id)
 SELECT $1,'c',id,id||k,k,CASE WHEN k='incoming' THEN 'visitor-request' ELSE 'secret' END,'secret',CASE WHEN k<>'incoming' THEN $2::text END,id||k FROM chat_sessions CROSS JOIN unnest(ARRAY['incoming','note','outgoing'])k WHERE project_id=$1`, s.Project, s.User)
	const from = "2026-02-10"
	const to = "2026-02-15"
	request := func(p result) *http.Request {
		raw, e := json.Marshal(p)
		chatMust(t, e)
		return chatReq("", "", "", string(raw))
	}
	preview := func(sc Scope, n int) (issueBatch, error) {
		out, e := svc.issuePreview(request(result{"from": from, "to": to, "limit": n}), sc)
		if e != nil {
			return issueBatch{}, e
		}
		return out.(issueBatch), nil
	}
	if _, e := preview(s, 31); e == nil {
		t.Fatal("batch too large")
	}
	if _, e := preview(Scope{s.Project, other.User, "owner"}, 1); e == nil {
		t.Fatal("member missing")
	}
	if _, e := preview(Scope{s.Project, s.User, "agent"}, 1); e == nil {
		t.Fatal("agent sees preview")
	}
	b, e := preview(s, 30)
	chatMust(t, e)
	if len(b.Items) != 30 || b.Credits != 2 || calls != 0 {
		t.Fatal("preview")
	}
	run := func(i issueItem, id string, confirm bool) (any, error) {
		return svc.issueClassify(request(result{"from": from, "to": to, "session": i.Session, "quote": i.Quote, "request_id": id, "confirmed": confirm}), s)
	}
	id := newID()
	if _, e = run(b.Items[0], id, false); e == nil {
		t.Fatal("unconfirmed")
	}
	if _, e = run(b.Items[0], id, true); e == nil {
		t.Fatal("no credits")
	}
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), fixtureCreditOrder(t, a, s, newID())))
	t.Setenv("FLOWDESK_AI_ISSUE_CREDITS", "3")
	if _, e = run(b.Items[0], id, true); e == nil || calls != 0 {
		t.Fatal("stale quote")
	}
	t.Setenv("FLOWDESK_AI_ISSUE_CREDITS", "2")
	for i, item := range b.Items {
		ref := newID()
		_, e = run(item, ref, true)
		chatMust(t, e)
		if i == 0 {
			_, e = run(item, ref, true)
			chatMust(t, e)
			if _, e = run(item, newID(), true); e == nil {
				t.Fatal("duplicate bill")
			}
		}
	}
	if calls != 30 {
		t.Fatal(calls)
	}
	expectCreditState(t, a, s, 40, 0, 61)
	next, e := preview(s, 30)
	chatMust(t, e)
	if len(next.Items) != 1 {
		t.Fatal("expected one remaining")
	}
	answer = "reject"
	_, e = run(next.Items[0], newID(), true)
	chatMust(t, e)
	expectCreditState(t, a, s, 40, 0, 63)
	answer = "unrecognized"
	_, e = run(next.Items[0], newID(), true)
	chatMust(t, e)
	expectCreditState(t, a, s, 38, 2, 64)
	if _, e = run(next.Items[0], newID(), true); e == nil {
		t.Fatal("retried uncertain call")
	}
	for _, project := range []Scope{s, other} {
		req := request(nil)
		req.URL.RawQuery = "from=" + from + "&to=" + to
		o, e := svc.issueSummary(req, project)
		chatMust(t, e)
		var stats struct{ Total, Classified, Held, Pending int }
		chatMust(t, json.Unmarshal(o.(json.RawMessage), &stats))
		if project == s && (stats.Total != 31 || stats.Classified != 30 || stats.Held != 1 || stats.Pending != 0) || project == other && stats.Total != 0 {
			t.Fatal(stats)
		}
	}
}
