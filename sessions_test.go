package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReceptionHistory(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	peer := testProject(t, a)
	key, visitor := testChatVisitor(t, a, s)
	_, stranger := testChatVisitor(t, a, s)
	staff := newID() + newID()
	_, err := a.db.Exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(staff), s.User)
	chatMust(t, err)
	mux := http.NewServeMux()
	a.sessionRoutes(mux)
	project := "/api/projects/" + s.Project + "/sessions"
	widget := "/api/widget/" + key + "/rating"
	request := func(method, path, token, data string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(data))
		if token == staff {
			req.AddCookie(&http.Cookie{Name: "desk_session", Value: staff})
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	list := func(query string) []reception {
		t.Helper()
		var page struct {
			Items []reception `json:"items"`
		}
		chatMust(t, json.Unmarshal([]byte(request("GET", project+query, staff, "", 200)), &page))
		return page.Items
	}
	request("GET", project, visitor, "", 401)
	request("GET", "/api/projects/"+peer.Project+"/sessions", staff, "", 403)
	request("GET", project+"?status=unknown", staff, "", 400)
	request("GET", project+"?start=2025-13-12", staff, "", 400)
	if len(list("")) != 0 {
		t.Fatal("unexpected history before a message")
	}
	_, err = a.widgetPost(chatReq("", key, visitor, `{"client_id":"q","body":"Question A"}`))
	chatMust(t, err)
	id := testChatRows(t, a, s)[0].ID
	first := list("?status=unassigned")
	if len(first) != 1 || first[0].ConversationID != id {
		t.Fatal("unassigned list")
	}
	sid := first[0].ID
	if len(list("?status=active")) != 1 || len(list("?status=history")) != 0 {
		t.Fatal("new queue item must be active")
	}
	chatDo(t, a, s, id, "archive", testChatRows(t, a, s)[0].Version)
	if len(list("?status=active")) != 0 || len(list("?status=history")) != 1 || len(list("?status=unassigned")) != 1 {
		t.Fatal("an archived queue item belongs to history")
	}
	chatDo(t, a, s, id, "unarchive", testChatRows(t, a, s)[0].Version)
	_, err = a.staffPost(chatReq(id, "", "", `{"client_id":"reply","kind":"outgoing","body":"Reply A"}`), s)
	chatMust(t, err)
	_, err = a.staffPost(chatReq(id, "", "", `{"client_id":"secret","kind":"note","body":"INTERNAL"}`), s)
	chatMust(t, err)
	if len(list("?status=open")) != 1 {
		t.Fatal("missing open segment")
	}
	_, err = a.db.Exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, peer.User)
	grantTestWebsite(t, a, s.Project, peer.User)
	chatMust(t, err)
	for i, target := range []string{peer.User, s.User} {
		row := testChatRows(t, a, s)[0]
		data := fmt.Sprintf(`{"action":"assign","assignee_id":%q,"version":%d}`, target, row.Version)
		_, err = a.chatAction(chatReq(id, "", "", data), s)
		chatMust(t, err)
		segments := list("")
		if len(segments) != 1 || segments[0].ID != sid || segments[0].AssigneeID != target || segments[0].Transfers != i+1 {
			t.Fatal("a transfer must preserve the original reception and change only its assignment")
		}
	}
	var changes int
	chatMust(t, a.db.QueryRow(`SELECT count(*) FROM session_transfers WHERE project_id=$1 AND session_id=$2 AND operator_id=$3 AND ((from_id=$3 AND to_id=$4) OR (from_id=$4 AND to_id=$3))`, s.Project, sid, s.User, peer.User).Scan(&changes))
	if changes != 2 {
		t.Fatal("expected both transfer records")
	}
	rating := fmt.Sprintf(`{"id":%q,"rating":4,"feedback":"Helpful"}`, sid)
	request("POST", widget, visitor, rating, 404)
	chatDo(t, a, s, id, "close", testChatRows(t, a, s)[0].Version)
	chatDo(t, a, s, id, "archive", testChatRows(t, a, s)[0].Version)
	if len(list("?status=active")) != 0 || len(list("?status=history")) != 0 || len(list("?status=closed")) != 1 {
		t.Fatal("closed takes precedence over archive")
	}
	if !strings.Contains(request("GET", widget, visitor, "", 200), sid) {
		t.Fatal("missing evaluation opportunity")
	}
	request("POST", widget, stranger, rating, 404)
	request("POST", widget, visitor, rating, 200)
	request("POST", widget, visitor, rating, 200)
	request("POST", widget, visitor, strings.Replace(rating, "Helpful", "Changed", 1), 409)
	request("PATCH", project+"/"+sid, staff, `{"tags":["售后","售后"],"version":1}`, 200)
	request("PATCH", project+"/"+sid, staff, `{"tags":[],"version":1}`, 409)
	_, err = a.widgetPost(chatReq("", key, visitor, `{"client_id":"q2","body":"Question B"}`))
	chatMust(t, err)
	if next := list("?status=unassigned"); len(list("")) != 2 || len(next) != 1 || next[0].ID == sid || next[0].Transfers != 0 {
		t.Fatal("reopened chat must start a separate segment")
	}
	closed := list("?status=closed&rating=4")
	if len(closed) != 1 || closed[0].ID != sid || closed[0].Transfers != 2 || closed[0].Feedback != "Helpful" || len(closed[0].Tags) != 1 || closed[0].Incoming != 1 || closed[0].Outgoing != 1 {
		t.Fatalf("invalid closed segment %+v", closed)
	}
	if len(list("?tag=售后")) != 1 || len(list("?q=Question+B")) != 1 || len(list("?q=INTERNAL")) != 0 {
		t.Fatal("search scope")
	}
	if strings.Contains(request("GET", widget, visitor, "", 200), sid) {
		t.Fatal("rating should be hidden on reopen")
	}
	detail := request("GET", project+"/"+sid+"/messages", staff, "", 200)
	if !strings.Contains(detail, "INTERNAL") || strings.Contains(detail, "Question B") {
		t.Fatal("mixed segment histories")
	}
	payload := fmt.Sprintf(`{"ids":[%q]}`, sid)
	exported := request("POST", project+"/export", staff, payload, 200)
	if strings.Contains(exported, "INTERNAL") || strings.Contains(exported, "Question B") || !strings.Contains(exported, "Reply A") {
		t.Fatal("export not scoped to selected public messages")
	}
	request("POST", project+"/export", staff, fmt.Sprintf(`{"ids":[%q,%q]}`, sid, newID()), 404)
	_, err = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	chatMust(t, err)
	request("POST", project+"/export", staff, payload, 403)
	_, err = a.db.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	chatMust(t, err)
	request("GET", project+"/"+sid+"/messages", staff, "", 403)
}
