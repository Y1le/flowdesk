package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCampaignsOwnerScopeAndLocalTime(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`INSERT INTO members VALUES ($1,$2,'owner')`, other.Project, s.User)
	run(`INSERT INTO chat_contacts(project_id,id,name,tags)
   VALUES ($1,'one','A','{vip,vip}'),($1,'two','B','{}'),($2,'one','C','{vip}')`, s.Project, other.Project)
	token := newID() + newID()
	run(`INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, sum(token), s.User)
	mux := http.NewServeMux()
	a.campaignRoutes(mux)
	call := func(method, p, suffix, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/"+p+"/campaigns"+suffix, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s expected %d got %d %s", method, suffix, want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := `{"request_id":"sample","title":"Hello","tag":"vip","body":"Text","planned_local":"2031-06-01T15:10"}`
	create := call("POST", s.Project, "", body, 200)
	if create != call("POST", s.Project, "", body, 200) {
		t.Fatal("duplicate draft")
	}
	var row struct{ ID string }
	if err := json.Unmarshal([]byte(create), &row); err != nil || row.ID == "" {
		t.Fatal(create)
	}
	suffix := "/" + row.ID
	call("POST", s.Project, "", strings.Replace(body, "2031-06-01", "2031-06-31", 1), 400)
	call("POST", s.Project, "", strings.Replace(body, "vip", "absent", 1), 409)
	call("DELETE", other.Project, suffix+"?version=1", "", 409)
	if strings.Contains(call("GET", other.Project, "", "", 200), row.ID) {
		t.Fatal("foreign draft visible")
	}
	run(`UPDATE projects SET timezone='UTC' WHERE id=$1`, s.Project)
	var list struct {
		Drafts   []campaignDraft
		Counts   map[string]int
		Delivery bool `json:"delivery_enabled"`
	}
	if err := json.Unmarshal([]byte(call("GET", s.Project, "", "", 200)), &list); err != nil {
		t.Fatal(err)
	}
	if list.Delivery || list.Counts[""] != 2 || list.Counts["vip"] != 1 || len(list.Drafts) != 1 || list.Drafts[0].Planned != "2031-06-01T07:10" || list.Drafts[0].Recipients != 1 {
		t.Fatal(list)
	}
	update := `{"title":"Updated","body":"New message","version":1}`
	call("PATCH", other.Project, suffix, update, 409)
	call("PATCH", s.Project, suffix, update, 200)
	call("PATCH", s.Project, suffix, update, 409)
	call("DELETE", s.Project, suffix+"?version=1", "", 409)
	call("DELETE", s.Project, suffix+"?version=2", "", 200)
	if strings.Contains(call("GET", s.Project, "", "", 200), row.ID) {
		t.Fatal("delete failed")
	}
	run(`UPDATE members SET role='agent' WHERE project_id=$1`, s.Project)
	call("GET", s.Project, "", "", 403)
	call("POST", s.Project, "", body, 403)
	var n int
	if err := a.db.QueryRow(`SELECT count(*) FROM chat_messages`).Scan(&n); err != nil || n != 0 {
		t.Fatal("draft generated messages", n, err)
	}
}
