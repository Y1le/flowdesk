package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRepliesAPI(t *testing.T) {
	a := testApp(t)
	p := testProject(t, a)
	other := testProject(t, a)
	// Reuse the same owner across projects to exercise project scope independently of role.
	if _, err := a.db.Exec("INSERT INTO members VALUES ($1,$2,'owner'),($3,$4,'agent')", other.Project, p.User, p.Project, other.User); err != nil {
		t.Fatal(err)
	}
	login := func(id string) string {
		t.Helper()
		token := newID() + newID()
		if _, err := a.db.Exec("INSERT INTO auth_sessions VALUES ($1,$2,now()+interval '1 hour')", sum(token), id); err != nil {
			t.Fatal(err)
		}
		return token
	}
	owner, agent := login(p.User), login(other.User)
	m := http.NewServeMux()
	a.replyRoutes(m)
	call := func(token, project, method, suffix, body string, code int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/"+project+"/replies"+suffix, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("%s %s: got %d, want %d: %s", method, suffix, w.Code, code, w.Body.String())
		}
		return strings.TrimSpace(w.Body.String())
	}
	const create = `{"title":" Hello ","category":"Greeting","body":"Welcome aboard"}`
	const edit = `{"title":"Hello","category":"Greeting","body":"你好","version":1}`
	call(owner, p.Project, "POST", "", `{"title":"   ","body":"X"}`, 400)
	call(agent, p.Project, "POST", "", create, 403)
	response := call(owner, p.Project, "POST", "", create, 200)
	var row cannedReply
	if err := json.Unmarshal([]byte(response), &row); err != nil || row.ID == "" || row.Version != 1 {
		t.Fatalf("bad result %s", response)
	}
	call(owner, p.Project, "POST", "", strings.ToLower(create), 409)
	if got := call(owner, other.Project, "GET", "", "", 200); got != "[]" {
		t.Fatalf("cross-project disclosure %s", got)
	}
	call(owner, other.Project, "POST", "", create, 200)
	suffix := "/" + row.ID
	call(owner, other.Project, "PUT", suffix, edit, 409)
	call(owner, other.Project, "DELETE", suffix, `{"version":1}`, 409)
	call(agent, p.Project, "PUT", suffix, edit, 403)
	call(agent, p.Project, "DELETE", suffix, `{"version":1}`, 403)
	call(owner, p.Project, "PUT", suffix, edit, 200)
	call(owner, p.Project, "PUT", suffix, edit, 409)
	call(owner, p.Project, "DELETE", suffix, `{"version":1}`, 409)
	data := call(agent, p.Project, "GET", "", "", 200)
	var all []cannedReply
	if err := json.Unmarshal([]byte(data), &all); err != nil || len(all) != 1 || all[0].Version != 2 || all[0].Body != "你好" || all[0].Title != "Hello" {
		t.Fatalf("agent could not read current reply %s", data)
	}
	call(owner, p.Project, "DELETE", suffix, `{"version":2}`, 200)
	if got := call(agent, p.Project, "GET", "", "", 200); got != "[]" {
		t.Fatalf("deletion not visible: %s", got)
	}
	var logs int
	if err := a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'reply.%'", p.Project).Scan(&logs); err != nil || logs != 3 {
		t.Fatalf("audit count=%d err=%v", logs, err)
	}
}
