package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChatViewSharing(t *testing.T) {
	a := testApp(t)
	owner, agent, third := testProject(t, a), testProject(t, a), testProject(t, a)
	mux := http.NewServeMux()
	a.viewRoutes(mux)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	cookies := map[string]string{}
	for _, p := range []Scope{owner, agent, third} {
		cookie := newID() + newID()
		cookies[p.User] = cookie
		exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(cookie), p.User)
	}
	add := func(who Scope) {
		exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", owner.Project, who.User)
		grantTestWebsite(t, a, owner.Project, who.User)
	}
	call := func(p Scope, method, path string, body any, want int) string {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, "/api/projects/"+owner.Project+"/views"+path, strings.NewReader(string(b)))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: cookies[p.User]})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	get := func(p Scope) string { return call(p, "GET", "", nil, 200) }
	add(agent)
	v := savedChatView{Name: "Priority", Query: "secret query", Tag: "VIP", Member: owner.User, Archived: true, Flags: []string{"waiting", "unread"}}
	var view struct{ ID string }
	chatMust(t, json.Unmarshal([]byte(call(agent, "POST", "", v, 200)), &view))
	path := "/" + view.ID
	if strings.Contains(get(owner), v.Query) {
		t.Fatal("owner could read private view")
	}
	call(agent, "POST", "", v, 409)
	call(owner, "DELETE", path+"?version=1", nil, 404)
	call(agent, "DELETE", path+"?version=1", nil, 200)
	chatMust(t, json.Unmarshal([]byte(call(owner, "POST", "", v, 200)), &view))
	path = "/" + view.ID
	call(third, "GET", "", nil, 403)
	v.Version = 1
	v.Visibility = "selected"
	v.Shares = []string{third.User}
	call(agent, "POST", "", v, 403)
	call(owner, "PATCH", path, v, 400)
	add(third)
	v.Shares = []string{third.User, agent.User}
	call(owner, "PATCH", path, v, 200)
	if s := get(agent); !strings.Contains(s, v.Query) || strings.Contains(s, third.User) || !strings.Contains(s, "waiting") {
		t.Fatal("missing filter or leaked recipient", s)
	}
	v.Shares = nil
	v.Visibility = "private"
	call(agent, "PATCH", path, v, 404)
	call(agent, "DELETE", path+"?version=2", nil, 404)
	call(owner, "PATCH", path, v, 409)
	v.Version = 2
	v.Visibility = "selected"
	v.Shares = []string{third.User}
	call(owner, "PATCH", path, v, 200)
	if strings.Contains(get(agent), v.Query) || !strings.Contains(get(third), v.Query) {
		t.Fatal("wrong recipient")
	}
	exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", owner.Project, third.User)
	call(third, "GET", "", nil, 403)
	add(third)
	if strings.Contains(get(third), v.Query) {
		t.Fatal("revoked grant resurrected")
	}
	v.Version = 3
	call(owner, "PATCH", path, v, 409)
	call(owner, "DELETE", path+"?version=3", nil, 409)
	var second struct{ ID string }
	chatMust(t, json.Unmarshal([]byte(call(owner, "POST", "", savedChatView{Name: "Next"}, 200)), &second))
	batch := func(ver int) result {
		return result{"visibility": "all", "views": []result{{"id": view.ID, "version": 4}, {"id": second.ID, "version": ver}}}
	}
	call(agent, "PUT", "/permissions", batch(1), 403)
	call(owner, "PUT", "/permissions", batch(2), 409)
	if strings.Contains(get(agent), v.Query) {
		t.Fatal("partial batch")
	}
	call(owner, "PUT", "/permissions", batch(1), 200)
	if !strings.Contains(get(agent), v.Query) || !strings.Contains(get(third), "Next") {
		t.Fatal("team scope unavailable")
	}
	call(owner, "DELETE", path+"?version=5", nil, 200)
	exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", owner.Project, agent.User)
	if strings.Contains(get(third), v.Query) {
		t.Fatal("departed author's filter remains")
	}
	call(agent, "GET", "", nil, 403)
}
func TestViewValidation(t *testing.T) {
	for _, v := range []savedChatView{
		{Name: " "}, {Name: "long", Query: strings.Repeat("x", 161)},
		{Name: "a", Flags: []string{"read", "unread"}}, {Name: "a", Flags: []string{"unknown"}},
		{Name: "a", Flags: []string{"group", "individual"}}, {Name: "a", Shares: []string{"owner"}},
		{Name: "a", Shares: []string{"recipient", "recipient"}},
	} {
		if v.validate("owner") == nil {
			t.Fatal("bad view accepted", v)
		}
	}
}

func TestViewPermissionBatch(t *testing.T) {
	a := testApp(t)
	owner, peer, otherOwner, outsider := testProject(t, a), testProject(t, a), testProject(t, a), testProject(t, a)
	_, err := a.db.Exec("INSERT INTO members VALUES($1,$2,'agent'),($1,$3,'owner')", owner.Project, peer.User, otherOwner.User)
	chatMust(t, err)
	agent := Scope{owner.Project, peer.User, "agent"}
	save := func(method, id string, body result, want int) result {
		t.Helper()
		raw, err := json.Marshal(body)
		chatMust(t, err)
		r := httptest.NewRequest(method, "/", strings.NewReader(string(raw)))
		r.SetPathValue("view", id)
		out, err := a.saveChatView(r, owner)
		if want != 200 {
			chatStatus(t, err, want)
			return nil
		}
		chatMust(t, err)
		return out.(result)
	}
	check := func(count, events int) {
		t.Helper()
		got, err := a.chatViews(httptest.NewRequest("GET", "/", nil), agent)
		chatMust(t, err)
		var rows []savedChatView
		chatMust(t, json.Unmarshal(got.(json.RawMessage), &rows))
		if len(rows) != count {
			t.Fatalf("agent can see %d views, expected %d", len(rows), count)
		}
		for _, row := range rows {
			if row.Query != "sensitive" || row.Visibility != "selected" || len(row.Shares) != 0 {
				t.Fatal("filter changed or recipient list leaked")
			}
		}
		var n int
		chatMust(t, a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND actor_id=$2 AND action='view.permissions' AND detail NOT LIKE '%sensitive%'", owner.Project, owner.User).Scan(&n))
		if n != events {
			t.Fatalf("got %d permission events, want %d", n, events)
		}
	}
	first := save("POST", "", result{"name": "A", "query": "sensitive"}, 200)["id"].(string)
	second := save("POST", "", result{"name": "B", "query": "sensitive"}, 200)["id"].(string)
	if first > second {
		first, second = second, first
	}
	items := []result{{"id": first, "version": 1}, {"id": second, "version": 1}}
	batch := result{"views": items, "visibility": "selected"}
	for _, ids := range [][]string{{}, {peer.User, peer.User}, {otherOwner.User}, {outsider.User}} {
		batch["shares"] = ids
		save("PUT", "", batch, 400)
	}
	batch["shares"] = []string{peer.User}
	items[1]["id"] = first
	save("PUT", "", batch, 400)
	items[1] = result{"id": second, "version": 2}
	save("PUT", "", batch, 409)
	check(0, 0)
	items[1]["version"] = 1
	if save("PUT", "", batch, 200)["updated"] != 2 {
		t.Fatal("wrong batch size")
	}
	check(2, 2)
	save("PATCH", first, result{"name": "Renamed", "query": "sensitive", "version": 2, "visibility": "selected", "shares": []string{peer.User}}, 200)
	check(2, 2)
	items[0]["version"], items[1]["version"] = 3, 2
	save("PUT", "", result{"views": items, "visibility": "private"}, 200)
	check(0, 4)
	save("PATCH", first, result{"name": "Renamed", "query": "sensitive", "version": 4, "visibility": "selected", "shares": []string{peer.User}}, 200)
	check(1, 5)
}
