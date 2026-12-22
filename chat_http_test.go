package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the actual ServeMux boundaries, including two projects in the
// same company. Owning one project doesn't grant access to the other.
func TestChatHTTPAndRevocation(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	peer := testProject(t, a)
	key, token := testChatVisitor(t, a, s)
	_, err := a.db.Exec("UPDATE projects SET tenant_id=(SELECT tenant_id FROM projects WHERE id=$1),name='Sibling' WHERE id=$2", s.Project, peer.Project)
	chatMust(t, err)
	session := newID() + newID()
	_, err = a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(session), s.User)
	chatMust(t, err)
	h := a.handler(nil)
	call := func(method, path, body, credential string, want int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if credential == "staff" {
			r.AddCookie(&http.Cookie{Name: "desk_session", Value: session})
		}
		if credential == "visitor" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d, wanted %d, %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	projects := "/api/projects/"
	collection := projects + s.Project + "/conversations"
	widget := "/api/widget/" + key
	call("GET", widget, "", "", 200)
	call("GET", collection, "", "visitor", 401)
	call("GET", projects+peer.Project+"/conversations", "", "staff", 403)
	call("GET", widget+"/messages", "", "staff", 401)
	call("POST", widget+"/messages", `{"client_id":"1","body":"first contact","project_id":"bad"}`, "visitor", 400)
	call("POST", widget+"/messages", `{"client_id":"1","body":"first contact"}`, "visitor", 200)
	var list []chatSummary
	chatMust(t, json.Unmarshal(call("GET", collection, "", "staff", 200), &list))
	if len(list) != 1 || list[0].LastMessage != "first contact" {
		t.Fatal("first contact missing from inbox")
	}
	id := list[0].ID
	msg := collection + "/" + id + "/messages"
	call("POST", msg, `{"kind":"outgoing","body":"public","client_id":"2"}`, "staff", 200)
	call("POST", msg, `{"kind":"note","body":"private","client_id":"3"}`, "staff", 200)
	if !strings.Contains(string(call("GET", msg, "", "staff", 200)), "private") {
		t.Fatal("staff cannot see internal note")
	}
	history := string(call("GET", widget+"/messages", "", "visitor", 200))
	if strings.Contains(history, "private") || !strings.Contains(history, "public") {
		t.Fatal("wrong visitor history")
	}
	// Simulate revocation after scope resolution and before handler work.
	_, err = a.db.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	chatMust(t, err)
	call("GET", msg, "", "staff", 403)
	if len(testChatRows(t, a, s)) != 0 {
		t.Fatal("old scope still sees conversations")
	}
	old, err := a.staffHistory(chatReq(id, "", "", ""), s)
	chatMust(t, err)
	if len(old.([]chatMessage)) != 0 {
		t.Fatal("old scope still sees content")
	}
	_, err = a.staffPost(chatReq(id, "", "", `{"kind":"outgoing","body":"must fail","client_id":"4"}`), s)
	chatStatus(t, err, 403)
}

func TestChatValidation(t *testing.T) {
	for _, p := range []chatPost{
		{Body: "message", Kind: "note"},
		{ClientID: "1", Body: "  ", Kind: "outgoing"},
		{ClientID: "2", Body: "a\x00b", Kind: "note"},
		{ClientID: "3", Body: strings.Repeat("中", 5001), Kind: "outgoing"},
		{ClientID: "4", Body: "message", Kind: "incoming"},
	} {
		chatStatus(t, p.normalize(false), 400)
	}
	p := chatPost{ClientID: "5", Body: strings.Repeat("中", 5000)}
	chatMust(t, p.normalize(true))
	if p.Kind != "incoming" {
		t.Fatal("visitor cannot choose direction")
	}
}
