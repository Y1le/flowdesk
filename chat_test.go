package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func chatReq(id, key, token, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.SetPathValue("id", id)
	req.SetPathValue("key", key)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func chatMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func chatStatus(t *testing.T, err error, status int) {
	t.Helper()
	var e *requestError
	if !errors.As(err, &e) || e.Status != status {
		t.Fatalf("want %d, got %v", status, err)
	}
}

func testChatVisitor(t *testing.T, a *App, s Scope) (string, string) {
	t.Helper()
	var key string
	chatMust(t, a.db.QueryRow("SELECT widget_key FROM projects WHERE id=$1", s.Project).Scan(&key))
	v, err := a.widgetStart(chatReq("", key, "", `{"name":"Mina","email":"test@example.org"}`))
	chatMust(t, err)
	return key, v.(map[string]string)["token"]
}

func testChatRows(t *testing.T, a *App, s Scope) []chatSummary {
	t.Helper()
	v, err := a.listChats(chatReq("", "", "", ""), s)
	chatMust(t, err)
	return v.([]chatSummary)
}

func chatDo(t *testing.T, a *App, s Scope, id, action string, version int64) {
	t.Helper()
	_, err := a.chatAction(chatReq(id, "", "", fmt.Sprintf(`{"action":%q,"version":%d}`, action, version)), s)
	chatMust(t, err)
}

func TestChatFirstSendConcurrencyAndReplay(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	key, token := testChatVisitor(t, a, s)
	if len(testChatRows(t, a, s)) != 0 {
		t.Fatal("opening a widget created an empty conversation")
	}
	const payload = `{"body":"你好","client_id":"v01"}`
	type result struct {
		msg any
		err error
	}
	done := make(chan result, 8)
	start := make(chan struct{})
	for range cap(done) {
		go func() {
			<-start
			m, e := a.widgetPost(chatReq("", key, token, payload))
			done <- result{m, e}
		}()
	}
	close(start)
	var id string
	for range cap(done) {
		res := <-done
		chatMust(t, res.err)
		if id != "" && res.msg.(chatMessage).ID != id {
			t.Fatal("duplicate delivery created another message")
		}
		id = res.msg.(chatMessage).ID
	}
	rows := testChatRows(t, a, s)
	if len(rows) != 1 || rows[0].Status != "unassigned" || !rows[0].Waiting || rows[0].Unread != 1 || rows[0].LastMessage != "你好" {
		t.Fatalf("unexpected queue: %+v", rows)
	}
	var events int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM changes WHERE project_id=$1", s.Project).Scan(&events))
	if events != 1 {
		t.Fatalf("got %d outbox records for one submission", events)
	}
	_, err := a.widgetPost(chatReq("", key, token, `{"body":"different","client_id":"v01"}`))
	chatStatus(t, err, 409)
	chatDo(t, a, s, rows[0].ID, "close", rows[0].Version)
	_, err = a.widgetPost(chatReq("", key, token, payload))
	chatMust(t, err)
	if testChatRows(t, a, s)[0].Status != "closed" {
		t.Fatal("old retry reopened conversation")
	}
	_, err = a.widgetPost(chatReq("", key, token, `{"body":"More help","client_id":"v02"}`))
	chatMust(t, err)
	rows = testChatRows(t, a, s)
	if len(rows) != 1 || rows[0].Status != "unassigned" || !rows[0].Waiting {
		t.Fatal("bad reopen")
	}
	var active, closed int
	chatMust(t, a.db.QueryRow("SELECT count(*) FILTER(WHERE closed_at IS NULL),count(closed_at) FROM chat_sessions WHERE project_id=$1", s.Project).Scan(&active, &closed))
	if active != 1 || closed != 1 {
		t.Fatalf("got %d active and %d closed", active, closed)
	}
}

func TestChatPrivateNotesContactAndIsolation(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	key, token := testChatVisitor(t, a, s)
	_, peer := testChatVisitor(t, a, s)
	otherKey, _ := testChatVisitor(t, a, other)
	_, err := a.widgetPost(chatReq("", key, token, `{"client_id":"a","body":"test","kind":"note"}`))
	chatStatus(t, err, 400)
	_, err = a.widgetPost(chatReq("", otherKey, token, `{"client_id":"a","body":"test"}`))
	chatStatus(t, err, 401)
	_, err = a.widgetPost(chatReq("", key, token, `{"client_id":"a","body":"test"}`))
	chatMust(t, err)
	c := testChatRows(t, a, s)[0]
	_, err = a.staffHistory(chatReq(c.ID, "", "", ""), other)
	chatStatus(t, err, 404)
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"x","body":"leak","kind":"outgoing"}`), other)
	chatStatus(t, err, 404)
	if len(testChatRows(t, a, other)) != 0 {
		t.Fatal("foreign conversation visible")
	}
	_, err = a.chatContact(chatReq(c.ID, "", "", `{"tags":["vip","VIP2","vip"],"note":"secret","name":"internal alias"}`), s)
	chatMust(t, err)
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"m1","kind":"note","body":"internal"}`), s)
	chatMust(t, err)
	c = testChatRows(t, a, s)[0]
	if c.Note != "secret" || len(c.Tags) != 2 || c.Name != "internal alias" || !c.Waiting || c.Status != "unassigned" || c.LastMessage != "test" {
		t.Fatalf("bad contact/note %+v", c)
	}
	const reply = `{"client_id":"a","kind":"outgoing","body":"hello"}`
	first, err := a.staffPost(chatReq(c.ID, "", "", reply), s)
	chatMust(t, err)
	second, err := a.staffPost(chatReq(c.ID, "", "", reply), s)
	chatMust(t, err)
	if first != second {
		t.Fatal("staff retry returned another message")
	}
	c = testChatRows(t, a, s)[0]
	if c.Assignee != s.User || c.Waiting || c.Unread != 0 || c.Status != "open" {
		t.Fatalf("unexpected auto-claim %+v", c)
	}
	v, err := a.widgetHistory(chatReq("", key, token, ""))
	chatMust(t, err)
	data, err := json.Marshal(v)
	chatMust(t, err)
	if len(v.([]chatMessage)) != 2 || v.([]chatMessage)[1].Body != "hello" {
		t.Fatalf("bad public history %s", data)
	}
	for _, private := range []string{"internal", "secret", "note", "seq", "activity", "vip"} {
		if strings.Contains(string(data), private) {
			t.Fatalf("leaked private data %s", data)
		}
	}
	v, err = a.widgetHistory(chatReq("", key, peer, ""))
	chatMust(t, err)
	if len(v.([]chatMessage)) != 0 {
		t.Fatal("matching name and email linked a foreign visitor")
	}
	_, err = a.db.Exec("UPDATE projects SET widget_enabled=false WHERE id=$1", s.Project)
	chatMust(t, err)
	_, err = a.widgetHistory(chatReq("", key, token, ""))
	chatStatus(t, err, 401)
	_, err = a.widgetStart(chatReq("", key, "", "{}"))
	chatStatus(t, err, 404)
}

func TestChatClaimsAndIndependentReadState(t *testing.T) {
	a := testApp(t)
	owner := testProject(t, a)
	agent := testProject(t, a)
	foreign := testProject(t, a)
	agent.Project = owner.Project
	agent.Role = "agent"
	_, err := a.db.Exec("INSERT INTO members(project_id,user_id,role) VALUES ($1,$2,'agent')", owner.Project, agent.User)
	chatMust(t, err)
	_, err = a.db.Exec("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", owner.Project, agent.User)
	chatMust(t, err)
	key, token := testChatVisitor(t, a, owner)
	_, err = a.widgetPost(chatReq("", key, token, `{"client_id":"a","body":"one"}`))
	chatMust(t, err)
	c := testChatRows(t, a, owner)[0]
	data, err := a.staffHistory(chatReq(c.ID, "", "", ""), owner)
	chatMust(t, err)
	seen := data.([]chatMessage)[0].Seq
	results := make(chan error, 2)
	for _, s := range []Scope{owner, agent} {
		go func() {
			_, e := a.chatAction(chatReq(c.ID, "", "", fmt.Sprintf(`{"action":"claim","version":%d}`, c.Version)), s)
			results <- e
		}()
	}
	n := 0
	for range 2 {
		if err := <-results; err != nil {
			chatStatus(t, err, 409)
		} else {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("claim had %d winners", n)
	}
	c = testChatRows(t, a, owner)[0]
	_, err = a.chatAction(chatReq(c.ID, "", "", fmt.Sprintf(`{"action":"assign","assignee_id":%q,"version":%d}`, foreign.User, c.Version)), owner)
	chatStatus(t, err, 404)
	_, err = a.widgetPost(chatReq("", key, token, `{"client_id":"b","body":"two"}`))
	chatMust(t, err)
	_, err = a.chatAction(chatReq(c.ID, "", "", fmt.Sprintf(`{"action":"read","seen_seq":%d}`, seen)), agent)
	chatMust(t, err)
	chatDo(t, a, agent, c.ID, "mute", 0)
	forAgent, forOwner := testChatRows(t, a, agent)[0], testChatRows(t, a, owner)[0]
	if forAgent.Unread != 1 || forOwner.Unread != 2 || !forAgent.Muted || forOwner.Muted || !forAgent.Waiting || !forOwner.Waiting {
		t.Fatalf("read cursor or mute mismatch %+v / %+v", forAgent, forOwner)
	}
	chatDo(t, a, owner, c.ID, "archive", forOwner.Version)
	c = testChatRows(t, a, owner)[0]
	if !c.Archived || c.Status != "open" {
		t.Fatal("archive must not close session")
	}
	chatDo(t, a, owner, c.ID, "close", c.Version)
	c = testChatRows(t, a, owner)[0]
	chatDo(t, a, owner, c.ID, "reopen", c.Version)
	c = testChatRows(t, a, owner)[0]
	if c.Archived || c.Status != "open" || c.Assignee != owner.User {
		t.Fatal("manual reopening must restore active queue")
	}
}
