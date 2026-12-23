package main

import "testing"

type siteBotFixture struct {
	*botFixture
	http *pluginTest
}

func newSiteBotFixture(t *testing.T) *siteBotFixture {
	t.Helper()
	f := newBotFixture(t)
	f.fund()
	f.a.sitePluginRoutes(f.mux)
	f.a.chatRoutes(f.mux)
	prefix := "/api/projects/" + f.owner.Project
	h := &pluginTest{t: t, h: f.mux, prefix: prefix, root: prefix + "/site-plugins", owner: f.owner.User, sessions: map[string]string{f.owner.User: f.cookie}}
	return &siteBotFixture{f, h}
}

type siteBotVisitor struct {
	*siteBotFixture
	plugin               pluginSnapshot
	visitor, path, token string
}

func (f *siteBotFixture) site(name string) *siteBotVisitor {
	p := f.http.create(name)
	return &siteBotVisitor{f, p, "/api/widget/" + p.Key + "/messages", "/site-plugins/" + p.ID, f.http.session(p)}
}

func (v *siteBotVisitor) receive(id, body string) {
	v.t.Helper()
	v.http.call(v.token, "POST", v.visitor, result{"body": body, "client_id": id}, nil, 200)
}

func (v *siteBotVisitor) messages() []chatMessage {
	v.t.Helper()
	var out []chatMessage
	v.http.call(v.token, "GET", v.visitor, nil, &out, 200)
	return out
}

func (v *siteBotVisitor) config() result { return v.req("GET", v.path+"/bot", nil, 200) }
func (v *siteBotVisitor) grant(mode string, cap int) result {
	cfg := v.config()
	return result{"mode": mode, "cap": cap, "version": cfg["version"], "staff_id": "staff", "staff_version": 1,
		"consent": true, "auto_send": mode == "auto", "quote": cfg["quote"], "candidates": 1}
}
func (v *siteBotVisitor) enable(mode string, cap int) {
	v.t.Helper()
	v.req("PUT", v.path+"/bot", v.grant(mode, cap), 200)
}
func (v *siteBotVisitor) row() chatSummary {
	v.t.Helper()
	return v.http.chats(v.owner.User, v.plugin)[0]
}
func (v *siteBotVisitor) thread() string { return v.path + "/conversations/" + v.row().ID }
func (v *siteBotVisitor) check(status string, spent, frozen float64) {
	v.t.Helper()
	cfg := v.config()
	jobs := cfg["jobs"].([]any)
	if len(jobs) == 0 || jobs[0].(map[string]any)["status"] != status || cfg["spent"] != spent || cfg["frozen"] != frozen {
		v.t.Fatalf("want %s spent %.0f frozen %.0f, got %v", status, spent, frozen, cfg)
	}
}

func TestSitePluginBotIndependentConsentAndBudgets(t *testing.T) {
	f := newSiteBotFixture(t)
	f.enable("auto", 15)
	a, b := f.site("Sales"), f.site("Support")
	a.receive("a1", "ship")
	f.run()
	if a.config()["mode"] != "off" || b.config()["mode"] != "off" || f.calls.Load() != 0 {
		t.Fatal("new plugin inherited default grant")
	}
	f.req("PUT", b.path+"/bot", a.grant("auto", 5), 409)
	for _, key := range []string{"cap", "consent", "auto_send", "version"} {
		g := a.grant("auto", 5)
		delete(g, key)
		f.req("PUT", a.path+"/bot", g, 400)
	}
	a.enable("auto", 5)
	f.run()
	if f.calls.Load() != 0 || len(a.config()["jobs"].([]any)) != 0 {
		t.Fatal("backfilled pre-consent messages")
	}
	a.receive("a2", "ship")
	a.receive("a2", "ship")
	b.receive("b1", "ship")
	f.run()
	f.run()
	a.check("sent", 5, 0)
	msg := a.messages()
	if len(msg) != 3 || msg[2].Activity != "bot" || msg[2].Author != "AI · Robin" || msg[2].Body != "Ships tomorrow" || len(b.messages()) != 1 || f.calls.Load() != 1 {
		t.Fatalf("plugin bot output %+v", msg)
	}
	var actor string
	chatMust(t, f.a.db.QueryRow("SELECT user_id FROM site_plugin_messages WHERE project_id=$1 AND plugin_id=$2 AND id=$3", f.owner.Project, a.plugin.ID, msg[2].ID).Scan(&actor))
	if actor != f.owner.User || !a.row().Waiting || a.row().Assignee != "" {
		t.Fatal("wrong consent owner or human wait state")
	}
	a.enable("off", 0)
	f.req("PUT", a.path+"/bot", a.grant("auto", 4), 400)
	a.enable("auto", 5)
	b.enable("auto", 10)
	a.receive("a3", "ship")
	b.receive("b2", "ship")
	f.run()
	f.run()
	a.check("cap", 5, 0)
	b.check("sent", 5, 0)
	f.receive("default", "ship")
	f.run()
	f.check("sent", 3, 5, 0)
	expectCreditState(t, f.a, f.owner, 85, 0, 7)
}

func TestSitePluginBotPrivateCandidates(t *testing.T) {
	f := newSiteBotFixture(t)
	a, b := f.site("Sales"), f.site("Other")
	agent := testProject(t, f.a).User
	f.exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", f.owner.Project, agent)
	token := newID() + newID()
	f.http.sessions[agent] = token
	f.exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token), agent)
	a.enable("manual", 20)
	a.receive("one", "ship")
	f.run()
	a.check("manual", 0, 0)
	path := a.thread() + "/bot"
	f.http.call(agent, "GET", f.http.prefix+path, nil, nil, 403)
	f.http.bind([]sitePluginRef{a.plugin.sitePluginRef}, []websiteBinding{{agent, false}}, 200)
	f.http.call(agent, "GET", f.http.prefix+a.path+"/bot", nil, nil, 403)
	f.http.call(agent, "PUT", f.http.prefix+a.path+"/bot", a.grant("auto", 30), nil, 403)
	f.http.call(agent, "GET", f.http.prefix+b.path+"/conversations/"+a.row().ID+"/bot", nil, nil, 403)
	info := f.req("GET", path, nil, 200)
	generate := result{"action": "generate", "version": a.row().Version, "incoming_id": info["incoming_id"]}
	f.http.call(agent, "POST", f.http.prefix+path, generate, nil, 200)
	f.http.call(agent, "POST", f.http.prefix+path, generate, nil, 409)
	f.run()
	a.check("candidate", 5, 0)
	var output struct{ Replies []string }
	f.http.call(agent, "GET", f.http.prefix+path, nil, &output, 200)
	if len(output.Replies) != 1 || output.Replies[0] != "Ships tomorrow" || len(a.messages()) != 1 {
		t.Fatal("candidate visibility")
	}
	f.exec("UPDATE knowledge_entries SET version=version+1 WHERE project_id=$1 AND id='k'", f.owner.Project)
	if len(f.req("GET", path, nil, 200)["replies"].([]any)) != 0 {
		t.Fatal("stale candidate")
	}
	a.enable("suggest", 20)
	a.receive("two", "ship")
	f.run()
	a.check("candidate", 10, 0)
	if len(a.messages()) != 2 || f.calls.Load() != 2 {
		t.Fatal("unexpected public message or provider call")
	}
	f.exec("DELETE FROM site_plugin_bindings WHERE project_id=$1 AND user_id=$2", f.owner.Project, agent)
	f.http.call(agent, "GET", f.http.prefix+path, nil, nil, 403)
}

func TestSitePluginBotInterruptAndRevoke(t *testing.T) {
	f := newSiteBotFixture(t)
	a := f.site("Support")
	a.enable("auto", 30)
	a.receive("one", "ship")
	path := a.thread()
	action := func(url, cmd string) {
		f.req("POST", path+"/"+url, result{"action": cmd, "version": a.row().Version}, 200)
	}
	f.hook = func() { action("action", "claim") }
	f.run()
	f.hook = nil
	a.check("superseded", 5, 0)
	action("action", "unassign")
	a.receive("two", "ship")
	f.run()
	if f.calls.Load() != 1 || len(a.messages()) != 2 || f.req("GET", path+"/bot", nil, 200)["paused"] != true {
		t.Fatal("handoff bypassed")
	}
	action("bot", "resume")
	a.receive("three", "ship")
	action("bot", "pause")
	action("bot", "resume")
	f.run()
	a.check("stale", 5, 0)
	a.receive("four", "请转人工")
	a.receive("five", "ship")
	f.run()
	a.check("handoff", 5, 0)
	action("bot", "resume")
	a.receive("six", "ship")
	f.hook = func() { a.enable("off", 0) }
	f.run()
	f.hook = nil
	a.check("superseded", 10, 0)
	a.enable("auto", 30)
	a.receive("seven", "ship")
	f.response = 503
	f.run()
	f.run()
	a.check("unknown", 10, 5)
	f.req("PUT", a.path+"/bot", a.grant("auto", 14), 400)
	a.receive("eight", "ship")
	f.exec("UPDATE site_plugins SET enabled=false WHERE project_id=$1 AND id=$2", f.owner.Project, a.plugin.ID)
	f.exec("UPDATE site_plugins SET enabled=true WHERE project_id=$1 AND id=$2", f.owner.Project, a.plugin.ID)
	f.run()
	a.check("stale", 10, 5)
	if a.config()["mode"] != "off" || len(a.messages()) != 8 || f.calls.Load() != 3 {
		t.Fatal("revoked or unknown job replayed")
	}
	expectCreditState(t, f.a, f.owner, 85, 5, 6)
}
