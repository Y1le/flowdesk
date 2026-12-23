package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestScheduleLocalTime(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, stamp := range []string{"2026-03-08T02:15", "2026-11-01T01:30", "2026-02-31T12:30"} {
		if _, err := scheduleInstant(stamp, loc); err == nil {
			t.Fatalf("%s should not be accepted", stamp)
		}
	}
	got, err := scheduleInstant("2026-03-08T03:15", loc)
	if err != nil || got.UTC().Format(time.RFC3339) != "2026-03-08T07:15:00Z" {
		t.Fatalf("wrong local conversion: %v %v", got, err)
	}
}

func TestScheduleVisibilityRemindersAndLifecycle(t *testing.T) {
	a := testApp(t)
	owner := testProject(t, a)
	other := testProject(t, a)
	agent := testProject(t, a)
	peer := testProject(t, a)
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("INSERT INTO members VALUES ($1,$2,'agent'),($1,$3,'agent')", owner.Project, agent.User, peer.User)
	grantTestWebsite(t, a, owner.Project, agent.User, peer.User)
	run("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'c','Ada'),($2,'c','Bob')", owner.Project, other.Project)
	run("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'here','c'),($2,'there','c')", owner.Project, other.Project)
	tokens := map[string]string{}
	for _, u := range []string{owner.User, other.User, agent.User, peer.User} {
		key := newID() + newID()
		run("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(key), u)
		tokens[u] = key
	}
	mux := http.NewServeMux()
	a.scheduleRoutes(mux)
	call := func(user, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/projects/"+owner.Project+"/schedule"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: tokens[user]})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s => %d expected %d %s", method, path, w.Code, want, w.Body.String())
		}
		return strings.TrimSpace(w.Body.String())
	}
	create := `{"request_id":"R1","category":"visit","recurrence":"none","title":"Follow up","conversation_id":"here","assignee_id":"` + agent.User + `","start_local":"2025-11-10T10:30","end_local":"2025-11-10T11:30","remind_minutes":15,"timezone":"Asia/Shanghai"}`
	call(owner.User, "POST", "", strings.Replace(create, "here", "there", 1), 404)
	call(owner.User, "POST", "", strings.Replace(create, agent.User, other.User, 1), 400)
	call(owner.User, "POST", "", strings.Replace(create, "Asia/Shanghai", "UTC", 1), 409)
	call(other.User, "GET", "", "", 403)
	call(owner.User, "POST", "", strings.Replace(create, `"remind_minutes":15`, `"remind_minutes":16`, 1), 400)
	call(owner.User, "POST", "", strings.Replace(create, "2025-11-10T10:30", "2025-11-10T11:45", 1), 400)
	data := call(owner.User, "POST", "", create, 200)
	if call(owner.User, "POST", "", create, 200) != data {
		t.Fatal("replayed request created new record")
	}
	call(owner.User, "POST", "", strings.Replace(create, "Follow up", "Edited", 1), 409)
	var row struct{ ID string }
	if err := json.Unmarshal([]byte(data), &row); err != nil || row.ID == "" {
		t.Fatalf("missing id: %v", err)
	}
	id := "/" + row.ID
	if !strings.Contains(call(agent.User, "GET", "", "", 200), "Ada") {
		t.Fatal("linked customer missing")
	}
	if !strings.Contains(call(peer.User, "GET", "", "", 200), "Follow up") {
		t.Fatal("linked schedule missing in shared read-only view")
	}
	if call(owner.User, "GET", "/due", "", 200) != "[]" || !strings.Contains(call(agent.User, "GET", "/due", "", 200), "Follow up") {
		t.Fatal("wrong reminder recipients")
	}
	call(peer.User, "POST", id+"/action", `{"version":1,"action":"complete"}`, 404)
	call(agent.User, "POST", id+"/action", `{"version":1,"action":"dismiss"}`, 200)
	if call(agent.User, "GET", "/due", "", 200) != "[]" {
		t.Fatal("dismissed reminder still visible")
	}
	update := strings.Replace(create, `"request_id":"R1"`, `"version":2`, 1)
	call(owner.User, "PATCH", id, strings.Replace(update, "10:30", "10:45", 1), 200)
	if call(agent.User, "GET", "/due", "", 200) == "[]" {
		t.Fatal("rescheduling should restore reminder")
	}
	call(agent.User, "POST", id+"/action", `{"version":2,"action":"complete"}`, 409)
	call(agent.User, "POST", id+"/action", `{"version":3,"action":"complete"}`, 200)
	if call(agent.User, "GET", "/due", "", 200) != "[]" {
		t.Fatal("completed reminder still visible")
	}
	call(owner.User, "POST", id+"/action", `{"version":4,"action":"reopen"}`, 200)
	run("UPDATE projects SET timezone='UTC' WHERE id=$1", owner.Project)
	if !strings.Contains(call(owner.User, "GET", "", "", 200), "2025-11-10T02:45") {
		t.Fatal("timezone change lost instant")
	}
	run("DELETE FROM members WHERE project_id=$1 AND user_id=$2", owner.Project, agent.User)
	call(agent.User, "GET", "/due", "", 403)
	call(owner.User, "DELETE", id+"?version=3", "", 409)
	call(owner.User, "DELETE", id+"?version=5", "", 200)
	if strings.Contains(call(owner.User, "GET", "", "", 200), "Follow up") {
		t.Fatal("deleted entry still listed")
	}
	private := `{"request_id":"R2","title":"Private","category":"meeting","recurrence":"weekly","start_local":"2026-03-01T09:00","remind_minutes":0,"timezone":"UTC"}`
	if err := json.Unmarshal([]byte(call(peer.User, "POST", "", private, 200)), &row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(call(owner.User, "GET", "", "", 200), "Private") {
		t.Fatal("private entry leaked")
	}
	call(owner.User, "POST", "/"+row.ID+"/action", `{"version":1,"action":"complete"}`, 404)
	call(peer.User, "POST", "/"+row.ID+"/action", `{"version":1,"action":"complete"}`, 200)
	if !strings.Contains(call(peer.User, "GET", "", "", 200), "2026-03-08T09:00") {
		t.Fatal("missing next occurrence")
	}
	var count int
	if err := a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'schedule.%'", owner.Project).Scan(&count); err != nil || count != 8 {
		t.Fatalf("unexpected audit count %d, %v", count, err)
	}
}
