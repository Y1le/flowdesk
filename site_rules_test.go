package main

import (
	"fmt"
	"net/http"
	"testing"
)

func TestSitePluginRules(t *testing.T) {
	f := setupPluginTest(t)
	base := f.prefix + "/automation"
	add := func(action, value string) string {
		t.Helper()
		var rule websiteRule
		f.call(f.owner, "POST", base, result{"request_id": newID(), "name": value, "keyword": "Price", "action": action, "value": value}, &rule, 200)
		return rule.ID
	}
	list := func(path string) []websiteRule {
		t.Helper()
		var rules []websiteRule
		f.call(f.owner, "GET", path, nil, &rules, 200)
		return rules
	}
	tag, note := add("tag", "VIP"), add("note", "internal")
	first, second := add("reply", "one"), add("reply", "two")
	on, off := result{"enabled": true}, result{"enabled": false}
	f.call(f.owner, "PATCH", base+"/"+second, on, nil, 200)
	a, b := f.create("Sales"), f.create("Support")
	sales, support := f.root+"/"+a.ID+"/automation", f.root+"/"+b.ID+"/automation"
	for _, rule := range list(sales) {
		if rule.Enabled || rule.Runs != 0 || rule.Skipped != 0 {
			t.Fatal("plugin inherited default rule", rule)
		}
	}
	path := "/api/widget/" + a.Key + "/messages"
	token := f.session(a)
	send := func(n int) {
		t.Helper()
		f.call(token, "POST", path, result{"body": "PRICE?", "client_id": fmt.Sprint(n)}, nil, 200)
	}
	send(1)
	f.call(f.one, "GET", sales, nil, nil, 403)
	f.call(f.one, "PATCH", sales+"/"+first, on, nil, 403)
	f.call(f.outsider, "PATCH", sales+"/"+first, on, nil, 403)
	f.call(f.owner, "PATCH", f.root+"/default/automation/"+first, on, nil, 404)
	f.call(f.owner, "PATCH", sales+"/"+newID(), on, nil, 404)
	f.call(f.owner, "PATCH", sales+"/"+first, result{}, nil, 400)
	for _, id := range []string{second, tag, first, note, first} {
		f.call(f.owner, "PATCH", sales+"/"+id, on, nil, 200)
	}
	send(2)
	send(2)
	thread := f.chats(f.owner, a)[0]
	if len(thread.Tags) != 1 || thread.Tags[0] != "VIP" || thread.Status != "unassigned" || !thread.Waiting || thread.Unread != 2 || thread.LastMessage != "one" {
		t.Fatal(thread)
	}
	var messages []chatMessage
	f.call(token, "GET", path, nil, &messages, 200)
	if len(messages) != 3 || messages[2].Body != "one" || messages[2].Author != "Automation" || messages[2].Activity != "automation" || messages[2].Seq != 0 {
		t.Fatal("public history", messages)
	}
	var directory struct {
		Total int
		Items []struct{ Tags []string }
	}
	f.call(f.owner, "GET", f.prefix+"/customers?account=site:"+a.ID+"&tag=VIP", nil, &directory, 200)
	if directory.Total != 1 || len(directory.Items) != 1 || len(directory.Items[0].Tags) != 1 || directory.Items[0].Tags[0] != "VIP" {
		t.Fatal("rule tag missing from customer directory", directory)
	}
	history := f.root + "/" + a.ID + "/conversations/" + thread.ID + "/messages"
	f.call(f.owner, "GET", history, nil, &messages, 200)
	if len(messages) != 4 || messages[2].Kind != "note" || messages[2].Body != "internal" {
		t.Fatal("private history", messages)
	}
	rules := list(sales)
	if len(rules) != 4 || rules[0].Runs != 1 || rules[1].Runs != 1 || rules[2].Runs != 1 || rules[3].Skipped != 1 || !rules[3].Enabled {
		t.Fatal("wrong run counts", rules)
	}
	f.call(f.session(b), "POST", "/api/widget/"+b.Key+"/messages", result{"body": "price", "client_id": "1"}, nil, 200)
	if row := f.chats(f.owner, b)[0]; row.LastMessage != "price" || len(row.Tags) != 0 {
		t.Fatal("other plugin ran a rule", row)
	}
	if list(support)[2].Enabled || list(support)[2].Runs != 0 || list(base)[2].Enabled || list(base)[3].Skipped != 0 || !list(base)[3].Enabled {
		t.Fatal("rules or counters leaked into another inbox")
	}
	f.call(f.owner, "PATCH", sales+"/"+first, off, nil, 200)
	f.call(f.owner, "PATCH", base+"/"+second, off, nil, 200)
	send(3)
	if row := f.chats(f.owner, a)[0]; row.LastMessage != "two" || len(row.Tags) != 1 || list(sales)[2].Runs != 1 {
		t.Fatal("independent disabling", row)
	}
	f.call(f.owner, "DELETE", base+"/"+second, nil, nil, 200)
	send(4)
	if row := f.chats(f.owner, a)[0]; row.LastMessage != "PRICE?" || len(list(sales)) != 3 {
		t.Fatal("deleted rule ran", row)
	}
	f.call(f.owner, "DELETE", f.root+"/"+a.ID+fmt.Sprintf("?version=%d", a.Version), nil, nil, 200)
	f.call(f.owner, "PATCH", sales+"/"+first, on, nil, 404)
	f.call(f.owner, "GET", sales, nil, nil, 404)
	f.call(f.owner, "GET", history, nil, &messages, 200)
	if len(messages) != 9 || messages[6].Body != "two" {
		t.Fatal("deleted history", messages)
	}
}

func TestSitePluginRulesOwnerAndProject(t *testing.T) {
	a := testApp(t)
	s, admin, other := testProject(t, a), testProject(t, a), testProject(t, a)
	admin.Project = s.Project
	_, err := a.db.Exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'owner')", s.Project, admin.User)
	chatMust(t, err)
	f := &pluginTest{t: t, h: a.handler(nil), root: "/api/projects/" + s.Project + "/site-plugins", owner: s.User, sessions: map[string]string{}}
	for _, actor := range []Scope{s, admin, other} {
		token := newID() + newID()
		f.sessions[actor.User] = token
		_, err = a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(token), actor.User)
		chatMust(t, err)
	}
	p := f.create("Test")
	var rule websiteRule
	f.call(s.User, http.MethodPost, "/api/projects/"+s.Project+"/automation", result{"request_id": "1", "name": "Answer", "keyword": "help", "action": "reply", "value": "response"}, &rule, 200)
	path := f.root + "/" + p.ID + "/automation/" + rule.ID
	f.call(other.User, "PATCH", "/api/projects/"+other.Project+"/site-plugins/"+p.ID+"/automation/"+rule.ID, result{"enabled": true}, nil, 404)
	for _, actor := range []string{admin.User, admin.User, s.User} {
		f.call(actor, "PATCH", path, result{"enabled": true}, nil, 200)
	}
	token := f.session(p)
	messages := "/api/widget/" + p.Key + "/messages"
	f.call(token, "POST", messages, result{"body": "help", "client_id": "one"}, nil, 200)
	var author string
	var changes int
	chatMust(t, a.db.QueryRow(`SELECT user_id FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND kind='outgoing' AND activity='automation'`, s.Project, p.ID).Scan(&author))
	chatMust(t, a.db.QueryRow(`SELECT count(*) FROM audit WHERE project_id=$1 AND action='automation.plugin_enable' AND detail=$2`, s.Project, p.ID+" "+rule.ID).Scan(&changes))
	if author != admin.User || changes != 1 {
		t.Fatal("wrong enabling owner or repeated grants", author, changes)
	}
	_, err = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, admin.User)
	chatMust(t, err)
	f.call(token, "POST", messages, result{"body": "help", "client_id": "two"}, nil, 200)
	if row := f.chats(f.owner, p)[0]; row.LastMessage != "help" {
		t.Fatal("demoted owner still triggered replies", row)
	}
}
