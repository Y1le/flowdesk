package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLifecycleStages(t *testing.T) {
	a := testApp(t)
	owner, peer := testProject(t, a), testProject(t, a)
	for _, p := range []Scope{owner, peer} {
		_, e := a.db.Exec("INSERT INTO chat_contacts(project_id,id,name,email) VALUES ($1,'same','Amy','amy@example.invalid'),($1,$2,'Bob','bob@example.invalid')", p.Project, p.User)
		chatMust(t, e)
	}
	_, e := a.db.Exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", owner.Project, peer.User)
	grantTestWebsite(t, a, owner.Project, peer.User)
	chatMust(t, e)
	mux := http.NewServeMux()
	a.lifecycleRoutes(mux)
	sessions := map[string]string{}
	for _, p := range []Scope{owner, peer} {
		cookie := newID() + newID()
		sessions[p.User] = cookie
		_, e := a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(cookie), p.User)
		chatMust(t, e)
	}
	call := func(user, project, method, suffix string, body any, want int) string {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/projects/"+project+"/lifecycle"+suffix, strings.NewReader(string(raw)))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: sessions[user]})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d %s", method, suffix, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	admin := func(method, suffix string, b any, want int) string {
		t.Helper()
		return call(owner.User, owner.Project, method, suffix, b, want)
	}
	create := func(name string, order int) string {
		var v struct{ ID string }
		chatMust(t, json.Unmarshal([]byte(admin("POST", "", result{"name": name, "name_en": name, "color": "#2255ff", "sort": order, "enabled": true}, 200)), &v))
		return v.ID
	}
	var initial struct {
		Stages []struct {
			Name     string
			Assigned int
		}
		Enabled bool
	}
	chatMust(t, json.Unmarshal([]byte(admin("GET", "", nil, 200)), &initial))
	if initial.Enabled || len(initial.Stages) != 5 {
		t.Fatal(initial)
	}
	admin("PATCH", "", result{"enabled": true, "version": 1}, 200)
	call(peer.User, peer.Project, "PATCH", "", result{"enabled": true, "version": 1}, 200)
	for i, x := range []string{"新客户", "询价中", "已成交", "老客户", "已流失"} {
		if initial.Stages[i].Name != x || initial.Stages[i].Assigned != 0 {
			t.Fatal("bad defaults", initial)
		}
	}
	later := create("Converted", 2)
	first := create("Qualified", 1)
	if s := admin("GET", "", nil, 200); strings.Index(s, later) < strings.Index(s, first) {
		t.Fatal("order", s)
	}
	call(peer.User, owner.Project, "POST", "", result{}, 403)
	call(owner.User, peer.Project, "GET", "", nil, 403)
	admin("POST", "", result{"name": "bad", "color": "url(x)", "enabled": true}, 400)
	edit := result{"name": "目标", "name_en": "Qualified", "sort": 1, "enabled": false, "version": 1, "color": "#112233"}
	target := func(id string, v int) result { return result{"id": id, "version": v} }
	assign := func(stage string, v int, ids ...result) result {
		return result{"stage_id": stage, "stage_version": v, "contacts": ids}
	}
	amy := target("same", 0)
	bob := target(owner.User, 0)
	call(peer.User, owner.Project, "PUT", "/assign", assign(first, 1, amy), 200)
	call(peer.User, owner.Project, "PATCH", "", result{"enabled": false, "version": 1}, 403)
	admin("PATCH", "", result{"enabled": false, "version": 2}, 200)
	admin("PUT", "/assign", assign(later, 1, bob), 409)
	if s := admin("GET", "?stage="+first, nil, 200); !strings.Contains(s, "Amy") {
		t.Fatal("global switch lost contact")
	}
	admin("PATCH", "", result{"enabled": true, "version": 1}, 409)
	admin("PATCH", "", result{"enabled": true, "version": 3}, 200)
	admin("PUT", "/assign", assign(later, 1, bob, amy), 409)
	admin("PUT", "/assign", assign(later, 1, target(peer.User, 0)), 404)
	admin("PUT", "/assign", assign(later, 1, bob, bob), 400)
	admin("PUT", "/assign", result{"source": "ai"}, 400)
	if s := admin("GET", "?stage=none&q=BOB", nil, 200); !strings.Contains(s, "Bob") || strings.Contains(s, "Amy") {
		t.Fatal("filter or batch rollback", s)
	}
	if s := admin("GET", "?compact=1&stage="+first, nil, 200); !strings.Contains(s, `"contact_ids":["same"]`) {
		t.Fatal("compact", s)
	}
	call(peer.User, peer.Project, "PUT", "/assign", assign(first, 1, amy), 404)
	call(peer.User, peer.Project, "GET", "?contact="+owner.User, nil, 404)
	admin("PATCH", "/"+first, edit, 200)
	admin("PATCH", "/"+first, edit, 409)
	admin("DELETE", "/"+first+"?version=2", nil, 409)
	admin("PUT", "/assign", assign(first, 2, bob), 409)
	if s := admin("GET", "?stage="+first, nil, 200); !strings.Contains(s, "Amy") {
		t.Fatal("disabled dropped assignments")
	}
	edit["enabled"] = true
	edit["version"] = 2
	admin("PATCH", "/"+first, edit, 200)
	admin("PUT", "/assign", assign(first, 1, bob), 409)
	admin("PUT", "/assign", assign(later, 1, target("same", 1)), 200)
	admin("DELETE", "/"+first+"?version=3", nil, 200)
	admin("PUT", "/assign", assign("", 0, target("same", 2)), 200)
	admin("PUT", "/assign", assign("", 0, target("same", 3)), 200)
	if s := admin("GET", "?contact=same", nil, 200); !strings.Contains(s, "Qualified") || !strings.Contains(s, `"history_total":3`) || !strings.Contains(s, "manual") {
		t.Fatal("transition snapshots", s)
	}
	if s := call(peer.User, peer.Project, "GET", "?contact=same", nil, 200); !strings.Contains(s, `"history_total":0`) {
		t.Fatal("cross-project history")
	}
	_, e = a.db.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", owner.Project, peer.User)
	chatMust(t, e)
	call(peer.User, owner.Project, "GET", "", nil, 403)
	call(peer.User, owner.Project, "PUT", "/assign", assign(later, 1, bob), 403)
}
