package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestWebsiteBindings(t *testing.T) {
	a := testApp(t)
	owner, first, second, outsider := testProject(t, a), testProject(t, a), testProject(t, a), testProject(t, a)
	p := owner.Project
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	mux := http.NewServeMux()
	a.bindingRoutes(mux)
	a.shiftRoutes(mux)
	a.busyRoutes(mux)
	cookies := map[string]string{}
	for _, s := range []Scope{owner, first, second, outsider} {
		cookies[s.User] = newID() + newID()
		exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(cookies[s.User]), s.User)
	}
	for _, s := range []*Scope{&first, &second} {
		exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", p, s.User)
		s.Project = p
		s.Role = "agent"
	}
	call := func(s Scope, method, path string, data any, want int) result {
		t.Helper()
		raw, _ := json.Marshal(data)
		req := httptest.NewRequest(method, "/api/projects/"+p+path, bytes.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: cookies[s.User]})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		if want != 200 {
			return nil
		}
		if path == "/binding-targets" {
			var ids []string
			chatMust(t, json.Unmarshal(w.Body.Bytes(), &ids))
			return result{"ids": ids}
		}
		var out result
		chatMust(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	get := func() result { return call(owner, "GET", "/bindings", nil, 200) }
	put := func(version any, want int, bindings ...websiteBinding) result {
		t.Helper()
		return call(owner, "PUT", "/bindings", result{"version": version, "bindings": append([]websiteBinding{}, bindings...)}, want)
	}
	distribute := func() any {
		return call(owner, "POST", "/bindings/distribute", result{"version": get()["version"]}, 200)["assigned"]
	}
	online := func(s Scope, on bool) { call(s, "PUT", "/roster/availability", result{"online": on}, 200) }
	send := func(key, token, id string) error {
		_, e := a.widgetPost(chatReq("", key, token, fmt.Sprintf(`{"body":"Hello","client_id":%q}`, id)))
		return e
	}
	assign := func(s Scope, c chatSummary, target string) error {
		_, e := a.chatAction(chatReq(c.ID, "", "", fmt.Sprintf(`{"action":"assign","assignee_id":%q,"version":%d}`, target, c.Version)), s)
		return e
	}
	call(first, "GET", "/bindings", nil, 403)
	call(first, "GET", "/binding-targets", nil, 403)
	call(outsider, "GET", "/bindings", nil, 403)
	initial := get()["version"]
	call(first, "PUT", "/bindings", result{"version": initial, "bindings": []any{}}, 403)
	call(first, "POST", "/bindings/distribute", result{"version": initial}, 403)
	call(owner, "PUT", "/bindings", result{"version": initial}, 400)
	for _, invalid := range []string{owner.User, outsider.User, ""} {
		put(initial, 400, websiteBinding{invalid, true})
	}
	aa, bb := websiteBinding{first.User, true}, websiteBinding{second.User, true}
	put(initial, 400, aa, aa)
	v := put(initial, 200, websiteBinding{first.User, false})["version"]
	put(initial, 409, bb)
	ids := call(first, "GET", "/binding-targets", nil, 200)["ids"].([]string)
	if len(ids) != 2 || !slices.Contains(ids, owner.User) || !slices.Contains(ids, first.User) {
		t.Fatal(ids)
	}
	online(first, true)
	key, token := testChatVisitor(t, a, owner)
	chatMust(t, send(key, token, "one"))
	c := testChatRows(t, a, first)[0]
	if c.Status != "unassigned" || !c.Waiting || distribute() != float64(0) {
		t.Fatal("visibility alone caused routing")
	}
	chatStatus(t, assign(owner, c, second.User), 404)
	chatStatus(t, assign(second, c, first.User), 403)
	chatMust(t, assign(owner, c, first.User))
	v = put(v, 200, aa, bb)["version"]
	c = testChatRows(t, a, second)[0]
	if c.Assignee != first.User {
		t.Fatal(c)
	}
	chatMust(t, assign(first, c, second.User))
	v = put(v, 200, aa)["version"]
	call(second, "GET", "/binding-targets", nil, 403)
	c = testChatRows(t, a, owner)[0]
	if c.Status != "unassigned" || c.Assignee != "" || !c.Waiting || len(testChatRows(t, a, second)) != 0 {
		t.Fatal("grant removal failed", c)
	}
	var active, transfers int
	chatMust(t, a.db.QueryRow(`SELECT count(*) FILTER(WHERE assignee_id IS NULL AND closed_at IS NULL),
  (SELECT count(*) FROM session_transfers WHERE project_id=$1) FROM chat_sessions WHERE project_id=$1`, p).Scan(&active, &transfers))
	if active != 1 || transfers != 1 {
		t.Fatal(active, transfers)
	}
	chatStatus(t, assign(second, c, first.User), 403)
	chatStatus(t, assign(owner, c, second.User), 404)
	busy := call(first, "GET", "/busy", nil, 200)
	call(first, "PUT", "/busy", result{"online_id": busy["online_id"], "busy": true, "reason": "Break", "request_id": newID()}, 200)
	chatMust(t, send(key, token, "two"))
	if distribute() != float64(0) || get()["queued"] != float64(1) {
		t.Fatal("busy agent received chat")
	}
	online(first, false)
	if distribute() != float64(0) {
		t.Fatal("offline agent received chat")
	}
	online(first, true)
	exec("INSERT INTO roster_settings(project_id,enforced) VALUES($1,true) ON CONFLICT(project_id) DO UPDATE SET enforced=true", p)
	if distribute() != float64(0) {
		t.Fatal("off shift agent received chat")
	}
	exec("UPDATE roster_settings SET enforced=false WHERE project_id=$1", p)
	if distribute() != float64(1) || distribute() != float64(0) {
		t.Fatal("eligible agent did not receive queued chat exactly once")
	}
	c = testChatRows(t, a, first)[0]
	if !c.Waiting || c.Assignee != first.User {
		t.Fatal(c)
	}
	chatDo(t, a, owner, c.ID, "close", c.Version)
	v = put(v, 200, bb)["version"]
	online(second, true)
	chatMust(t, send(key, token, "three"))
	chatMust(t, send(key, token, "three"))
	c = testChatRows(t, a, second)[0]
	if c.Assignee != second.User || c.Status != "open" {
		t.Fatal(c)
	}
	var prior string
	chatMust(t, a.db.QueryRow("SELECT assignee_id FROM chat_sessions WHERE project_id=$1 AND closed_at IS NOT NULL", p).Scan(&prior))
	if prior != first.User {
		t.Fatal("changed closed session")
	}
	v = put(v, 200, aa, bb)["version"]
	done := make(chan error, 8)
	for range cap(done) {
		k, tok := testChatVisitor(t, a, owner)
		go func() { done <- send(k, tok, "one") }()
	}
	for range cap(done) {
		chatMust(t, <-done)
	}
	var n1, n2, events int
	chatMust(t, a.db.QueryRow(`SELECT count(*) FILTER(WHERE assignee_id=$2),count(*) FILTER(WHERE assignee_id=$3),
 (SELECT count(*) FROM audit WHERE project_id=$1 AND action='website.assigned')
 FROM chat_sessions WHERE project_id=$1 AND closed_at IS NULL`, p, first.User, second.User).Scan(&n1, &n2, &events))
	if n1 != 4 || n2 != 5 || events != 10 {
		t.Fatal("unbalanced or duplicate assignments", n1, n2, events)
	}
	exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", p, second.User)
	exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", p, second.User)
	call(second, "GET", "/binding-targets", nil, 403)
	put(v, 409, aa, bb)
	if get()["queued"] != float64(5) {
		t.Fatal("membership removal did not release active chats")
	}
	exec("UPDATE roster_presence SET expires_at=statement_timestamp() WHERE project_id=$1 AND member_id=$2", p, first.User)
	if distribute() != float64(0) {
		t.Fatal("expired presence received queued chats")
	}
	exec("UPDATE members SET role='owner' WHERE project_id=$1 AND user_id=$2", p, first.User)
	if get()["queued"] != float64(5) {
		t.Fatal("promoted owner lost assigned chats")
	}
	exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", p, first.User)
	call(first, "GET", "/binding-targets", nil, 403)
	if get()["queued"] != float64(9) {
		t.Fatal("demotion left invisible assigned chats")
	}
}
