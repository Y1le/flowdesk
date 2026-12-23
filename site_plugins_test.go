package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type pluginSnapshot struct {
	sitePluginRef
	Key               string `json:"widget_key"`
	Default           bool   `json:"is_default"`
	Name, Title, Note string
	Enabled, Deleted  bool
	Bindings          []websiteBinding
	Stats             struct{ Total, Queued, Open, Closed, Waiting, Incoming, Outgoing int }
}

type pluginTest struct {
	t                                       *testing.T
	h                                       http.Handler
	root, prefix, owner, one, two, outsider string
	sessions                                map[string]string
}

func setupPluginTest(t *testing.T) *pluginTest {
	t.Helper()
	a := testApp(t)
	owner, one, two, outsider := testProject(t, a), testProject(t, a), testProject(t, a), testProject(t, a)
	prefix := "/api/projects/" + owner.Project
	f := &pluginTest{t, a.handler(nil), prefix + "/site-plugins", prefix, owner.User, one.User, two.User, outsider.User, map[string]string{}}
	for _, u := range []string{one.User, two.User} {
		_, err := a.db.Exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", owner.Project, u)
		chatMust(t, err)
	}
	for _, u := range []string{owner.User, one.User, two.User, outsider.User} {
		token := newID() + newID()
		f.sessions[u] = token
		_, err := a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(token), u)
		chatMust(t, err)
	}
	return f
}

func (f *pluginTest) run(actor, method, path string, in any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(in)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if session, ok := f.sessions[actor]; ok {
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: session})
	} else if actor != "" {
		req.Header.Set("Authorization", "Bearer "+actor)
	}
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	return w
}

func (f *pluginTest) call(actor, method, path string, in, out any, status int) string {
	f.t.Helper()
	w := f.run(actor, method, path, in)
	if w.Code != status {
		f.t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	if out != nil {
		chatMust(f.t, json.Unmarshal(w.Body.Bytes(), out))
	}
	return w.Body.String()
}

func (f *pluginTest) list(actor string) []pluginSnapshot {
	f.t.Helper()
	var data struct {
		Plugins []pluginSnapshot
		Admin   bool `json:"can_manage"`
	}
	f.call(actor, "GET", f.root, nil, &data, 200)
	if data.Admin != (actor == f.owner) {
		f.t.Fatal("wrong management access")
	}
	return data.Plugins
}
func (f *pluginTest) create(name string, bindings ...websiteBinding) pluginSnapshot {
	f.t.Helper()
	var created struct{ ID string }
	f.call(f.owner, "POST", f.root, result{"name": name, "title": name + " desk", "site_url": "https://example.org", "bindings": bindings}, &created, 200)
	for _, p := range f.list(f.owner) {
		if p.ID == created.ID && !p.Default && p.Enabled && len(p.Key) == 32 {
			return p
		}
	}
	f.t.Fatal("created plugin missing")
	return pluginSnapshot{}
}
func (f *pluginTest) session(p pluginSnapshot) string {
	f.t.Helper()
	var auth struct{ Token string }
	f.call("", "POST", "/api/widget/"+p.Key+"/session", result{"name": "A visitor"}, &auth, 200)
	if len(auth.Token) != 64 {
		f.t.Fatal("missing visitor token")
	}
	return auth.Token
}
func (f *pluginTest) chats(actor string, p pluginSnapshot) []chatSummary {
	f.t.Helper()
	var rows []chatSummary
	f.call(actor, "GET", f.root+"/"+p.ID+"/conversations", nil, &rows, 200)
	return rows
}
func (f *pluginTest) bind(plugins []sitePluginRef, bindings []websiteBinding, status int) {
	f.t.Helper()
	f.call(f.owner, "PUT", f.root+"/bindings", result{"plugins": plugins, "bindings": bindings}, nil, status)
}

func TestSitePluginQueueAndRevocation(t *testing.T) {
	f := setupPluginTest(t)
	a, b := f.create("Sales"), f.create("Service")
	bindings := []websiteBinding{{f.one, true}, {f.two, true}}
	f.bind([]sitePluginRef{a.sitePluginRef, b.sitePluginRef}, bindings, 200)
	f.call(f.one, "GET", f.prefix+"/conversations", nil, nil, 403)
	msg := result{"body": "question", "client_id": "1"}
	for _, p := range []pluginSnapshot{a, b} {
		f.call(f.session(p), "POST", "/api/widget/"+p.Key+"/messages", msg, nil, 200)
		if f.chats(f.owner, p)[0].Status != "unassigned" {
			t.Fatal("offline assignment")
		}
	}
	for _, user := range []string{f.one, f.two} {
		f.call(user, "PUT", f.prefix+"/roster/availability", result{"online": true}, nil, 200)
	}
	var distributed struct{ Assigned int }
	for _, want := range []int{1, 0} {
		f.call(f.owner, "POST", f.root+"/"+a.ID+"/distribute", result{}, &distributed, 200)
		if distributed.Assigned != want {
			t.Fatal(distributed)
		}
	}
	first := f.chats(f.owner, a)[0]
	if first.Assignee == "" || first.Status != "open" || !first.Waiting || f.chats(f.owner, b)[0].Status != "unassigned" {
		t.Fatal("queues interfered")
	}
	f.call(f.owner, "POST", f.root+"/"+b.ID+"/distribute", result{}, &distributed, 200)
	if f.chats(f.owner, b)[0].Assignee != first.Assignee {
		t.Fatal("round-robin cursor shared")
	}
	done := make(chan int, 8)
	for i := 0; i < cap(done); i += 2 {
		token := f.session(a)
		for range 2 {
			go func() { done <- f.run(token, "POST", "/api/widget/"+a.Key+"/messages", msg).Code }()
		}
	}
	for range cap(done) {
		if status := <-done; status != 200 {
			t.Fatal("concurrent incoming message", status)
		}
	}
	count := map[string]int{}
	for _, row := range f.chats(f.owner, a) {
		count[row.Assignee]++
	}
	if len(count) != 2 || count[first.Assignee] != 3 || count[f.one]+count[f.two] != 5 {
		t.Fatal("unbalanced delivery or duplicated thread", count)
	}
	snapshot := f.list(f.owner)
	if snapshot[1].Stats.Incoming != 5 || snapshot[1].Stats.Open != 5 || snapshot[2].Stats.Incoming != 1 {
		t.Fatal(snapshot)
	}
	f.bind([]sitePluginRef{snapshot[1].sitePluginRef}, []websiteBinding{}, 200)
	f.call(f.one, "GET", f.root+"/"+a.ID+"/conversations", nil, nil, 403)
	if f.list(f.owner)[1].Stats.Queued != 5 || f.chats(f.owner, b)[0].Assignee == "" {
		t.Fatal("unbinding did not isolate queue")
	}
	f.call(f.owner, "DELETE", f.prefix+"/members/"+first.Assignee, nil, nil, 200)
	f.call(first.Assignee, "GET", f.root+"/"+b.ID+"/conversations", nil, nil, 403)
	if f.chats(f.owner, b)[0].Status != "unassigned" {
		t.Fatal("removed agent still assigned")
	}
	f.bind([]sitePluginRef{snapshot[2].sitePluginRef}, []websiteBinding{}, 409)
}

func TestSitePluginAccessAndLifecycle(t *testing.T) {
	f := setupPluginTest(t)
	main := f.list(f.owner)[0]
	if !main.Default || main.ID != "default" || len(f.list(f.one)) != 0 {
		t.Fatal("default grants")
	}
	f.call(f.outsider, "GET", f.root, nil, nil, 403)
	f.call(f.one, "POST", f.root, result{"name": "blocked"}, nil, 403)
	f.call(f.owner, "POST", f.root, result{"name": "bad", "site_url": "javascript:alert(0)"}, nil, 400)
	f.call(f.owner, "POST", f.root, result{"name": "bad", "bindings": []websiteBinding{{f.outsider, true}}}, nil, 400)
	a := f.create("Sales", websiteBinding{f.one, true})
	b := f.create("Partners", websiteBinding{f.two, true})
	if len(f.list(f.one)) != 1 || f.list(f.one)[0].ID != a.ID {
		t.Fatal("cross-plugin discovery")
	}
	f.call(f.one, "GET", f.prefix+"/conversations", nil, nil, 403)
	f.call(f.one, "GET", f.root+"/"+b.ID+"/conversations", nil, nil, 403)
	f.call(f.one, "POST", f.root+"/"+a.ID+"/distribute", result{}, nil, 403)
	f.call(f.one, "PATCH", f.root+"/"+a.ID, result{"version": a.Version, "enabled": false}, nil, 403)
	f.call(f.owner, "PATCH", f.root+"/"+b.ID, result{"version": b.Version, "enabled": false}, nil, 200)
	f.bind([]sitePluginRef{main.sitePluginRef, a.sitePluginRef, b.sitePluginRef}, []websiteBinding{{f.two, true}}, 409)
	if len(f.list(f.one)) != 1 || len(f.list(f.two)) != 1 {
		t.Fatal("stale batch partially applied")
	}
	f.bind([]sitePluginRef{main.sitePluginRef, b.sitePluginRef}, []websiteBinding{{f.owner, true}}, 400)
	f.bind([]sitePluginRef{main.sitePluginRef, b.sitePluginRef}, []websiteBinding{{f.two, true}, {f.two, true}}, 400)
	b = f.list(f.owner)[2]
	f.bind([]sitePluginRef{main.sitePluginRef, b.sitePluginRef}, []websiteBinding{{f.two, true}}, 200)
	f.call(f.two, "GET", f.prefix+"/conversations", nil, nil, 200)
	f.call(f.two, "GET", f.root+"/"+a.ID+"/conversations", nil, nil, 403)
	f.call("", "GET", "/api/widget/"+b.Key, nil, nil, 404)
	f.call("", "POST", "/api/widget/"+b.Key+"/session", result{}, nil, 404)
	main = f.list(f.owner)[0]
	f.call(f.owner, "PATCH", f.root+"/default", result{"version": main.Version, "enabled": false, "title": "Web"}, nil, 200)
	f.call("", "GET", "/api/widget/"+main.Key, nil, nil, 404)
	f.call("", "GET", "/api/widget/"+a.Key, nil, nil, 200)
	f.call(f.owner, "PATCH", f.prefix, result{"name": "Test", "timezone": "UTC", "widget_enabled": true}, nil, 200)
	if !f.list(f.owner)[0].Enabled {
		t.Fatal("legacy setting not synced")
	}
	var info struct{ Name string }
	f.call("", "GET", "/api/widget/"+main.Key, nil, &info, 200)
	if info.Name != "Web" {
		t.Fatal(info)
	}
	f.call(f.owner, "DELETE", f.root+"/default?version=1", nil, nil, 400)
	f.call(f.owner, "PATCH", f.root+"/"+a.ID, result{"version": a.Version, "title": "Sales online", "name": "Online", "note": "internal"}, nil, 200)
	f.call(f.owner, "PATCH", f.root+"/"+a.ID, result{"version": a.Version, "title": "stale"}, nil, 409)
	data := f.call("", "GET", "/api/widget/"+a.Key, nil, &info, 200)
	if info.Name != "Sales online" || strings.Contains(data, "internal") {
		t.Fatal("wrong public widget info")
	}
}

func TestSitePluginMessagingAndHistory(t *testing.T) {
	f := setupPluginTest(t)
	a := f.create("Sales", websiteBinding{f.one, true})
	b := f.create("Service", websiteBinding{f.two, true})
	w := "/api/widget/" + a.Key
	path := f.root + "/" + a.ID
	primary := f.list(f.owner)[0]
	tok := f.session(a)
	if len(f.chats(f.one, a)) != 0 {
		t.Fatal("visiting created chat")
	}
	msg := result{"body": "question", "client_id": "1"}
	var incoming, retry chatMessage
	f.call(tok, "HEAD", w+"/messages", msg, nil, 200)
	if len(f.chats(f.one, a)) != 0 {
		t.Fatal("HEAD created a message")
	}
	f.call(tok, "POST", w+"/messages", msg, &incoming, 200)
	f.call(tok, "POST", w+"/messages", msg, &retry, 200)
	if incoming.ID == "" || incoming.ID != retry.ID || incoming.Seq != 0 {
		t.Fatal("visitor deduplication")
	}
	f.call(tok, "POST", w+"/messages", result{"body": "changed", "client_id": "1"}, nil, 409)
	for _, p := range []pluginSnapshot{b, primary} {
		f.call(tok, "GET", "/api/widget/"+p.Key+"/messages", nil, nil, 401)
		f.call(f.session(p), "POST", w+"/messages", msg, nil, 401)
	}
	row := f.chats(f.one, a)[0]
	if row.Status != "unassigned" || row.Unread != 1 || !row.Waiting || row.LastMessage != "question" {
		t.Fatal(row)
	}
	if len(f.chats(f.owner, b)) != 0 {
		t.Fatal("another plugin saw this chat")
	}
	var legacy []chatSummary
	f.call(f.owner, "GET", f.prefix+"/conversations", nil, &legacy, 200)
	if len(legacy) != 0 {
		t.Fatal("main inbox contains extra plugin")
	}
	id := "/conversations/" + row.ID
	f.call(f.owner, "GET", f.prefix+id+"/messages", nil, nil, 404)
	f.call(f.owner, "GET", f.root+"/"+b.ID+id+"/messages", nil, nil, 404)
	f.call(f.two, "GET", path+id+"/messages", nil, nil, 403)
	f.call(f.two, "POST", path+id+"/messages", result{"kind": "outgoing", "body": "bad", "client_id": "2"}, nil, 403)
	f.call(f.one, "POST", path+id+"/action", result{"action": "assign", "assignee_id": f.two, "version": row.Version}, nil, 404)
	f.call(f.one, "POST", path+id+"/action", result{"action": "claim", "version": row.Version}, nil, 200)
	f.call(f.one, "POST", path+id+"/action", result{"action": "close", "version": row.Version}, nil, 409)
	f.call(f.one, "POST", path+id+"/messages", result{"kind": "note", "body": "secret", "client_id": "n"}, nil, 200)
	if !f.chats(f.one, a)[0].Waiting {
		t.Fatal("note cleared wait")
	}
	reply := result{"kind": "outgoing", "body": "answer", "client_id": "2"}
	f.call(f.one, "POST", path+id+"/messages", reply, nil, 200)
	f.call(f.one, "POST", path+id+"/messages", reply, nil, 200)
	row = f.chats(f.one, a)[0]
	if row.Waiting || row.Unread != 0 || row.Assignee != f.one {
		t.Fatal(row)
	}
	var history []chatMessage
	data := f.call(tok, "GET", w+"/messages", nil, &history, 200)
	if len(history) != 2 || history[1].Body != "answer" || strings.Contains(data, "secret") || strings.Contains(data, "seq") {
		t.Fatal(data)
	}
	f.call(f.one, "POST", path+id+"/action", result{"action": "assign", "assignee_id": f.owner, "version": row.Version}, nil, 200)
	f.call(f.one, "POST", path+id+"/messages", result{"kind": "outgoing", "body": "bad", "client_id": "3"}, nil, 409)
	row = f.chats(f.owner, a)[0]
	f.call(f.owner, "POST", path+id+"/action", result{"action": "close", "version": row.Version}, nil, 200)
	f.call(tok, "POST", w+"/messages", msg, nil, 200)
	stats := f.list(f.owner)
	if stats[0].Stats.Total != 0 || stats[2].Stats.Total != 0 || stats[1].Stats.Closed != 1 || stats[1].Stats.Incoming != 1 || stats[1].Stats.Outgoing != 1 {
		t.Fatal("wrong stats", stats)
	}
	var rating struct{ ID string }
	f.call(tok, "GET", w+"/rating", nil, &rating, 200)
	if len(rating.ID) != 32 {
		t.Fatal("missing rating")
	}
	f.call(tok, "POST", w+"/rating", result{"id": rating.ID, "rating": 5}, nil, 200)
	f.call(tok, "POST", w+"/rating", result{"id": rating.ID, "rating": 4}, nil, 409)
	f.call(tok, "POST", w+"/messages", result{"body": "reopen", "client_id": "r"}, nil, 200)
	if f.chats(f.owner, a)[0].Status != "unassigned" {
		t.Fatal("new message did not reopen")
	}
	f.call(f.owner, "PATCH", path, result{"version": a.Version, "enabled": false}, nil, 200)
	f.call(tok, "GET", w+"/messages", nil, nil, 401)
	f.call(tok, "POST", w+"/messages", msg, nil, 401)
	a = f.list(f.owner)[1]
	f.call(f.owner, "DELETE", path+fmt.Sprintf("?version=%d", a.Version), nil, nil, 200)
	f.call(f.one, "GET", path+id+"/messages", nil, nil, 404)
	f.call(f.owner, "POST", path+id+"/messages", reply, nil, 404)
	data = f.call(f.owner, "GET", path+id+"/messages", nil, nil, 200)
	if !strings.Contains(data, "secret") || len(f.list(f.owner)) != 2 || len(f.list(f.one)) != 0 {
		t.Fatal("deleted plugin history")
	}
	if !strings.Contains(f.call(f.owner, "GET", f.root+"?deleted=1", nil, nil, 200), `"deleted":true`) {
		t.Fatal("missing archived plugin")
	}
}
