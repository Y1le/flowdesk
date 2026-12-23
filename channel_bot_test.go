package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"
)

type channelMock struct {
	waMock
	sent []WhatsAppReply
}

func (m *channelMock) Supports(provider, channel string) bool {
	return provider == "mock" && (channel == "line" || channel == "whatsapp")
}
func (m *channelMock) Send(_ context.Context, w WhatsAppReply) (WhatsAppDelivery, error) {
	m.sent = append(m.sent, w)
	if m.fail || !m.Supports(w.Provider, w.Channel) || w.Channel != w.Account || w.ExternalID != "visitor" || w.SecretRef != "ref" {
		return WhatsAppDelivery{}, errors.New("uncertain transport")
	}
	return WhatsAppDelivery{w.RequestID, "accepted", "receipt"}, nil
}

type channelFixture struct {
	*botFixture
	bot  *channelBot
	mock *channelMock
}

func newChannelFixture(t *testing.T) *channelFixture {
	f := newBotFixture(t)
	f.fund()
	f.exec(`INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,secret_ref,status)
 VALUES($1,'line','line','mock','line','LINE','ref','active'),($1,'whatsapp','whatsapp','mock','whatsapp','WA','ref','active')`, f.owner.Project)
	m := &channelMock{}
	b := &channelBot{f.svc, m}
	b.register(f.mux)
	(&waService{f.a, m}).register(f.mux)
	return &channelFixture{f, b, m}
}
func (f *channelFixture) get(ch string) result { return f.req("GET", "/channel-bot/"+ch, nil, 200) }
func (f *channelFixture) grant(ch, mode string, cap int) result {
	settings := f.get(ch)["settings"].(map[string]any)
	return result{"mode": mode, "version": settings["version"], "cap": cap, "consent": true, "auto_send": mode == "auto", "staff_id": "staff", "staff_version": 1, "quote": settings["quote"], "candidates": 1}
}
func (f *channelFixture) enableChannel(ch, mode string, cap int) {
	f.req("PUT", "/channel-bot/"+ch, f.grant(ch, mode, cap), 200)
}
func (f *channelFixture) inbound(ch, event, body string) result {
	f.t.Helper()
	f.mock.event = WhatsAppEvent{Account: ch, Channel: ch, Provider: "mock", EventID: event, ExternalID: "visitor", Body: body, Name: "Person"}
	r := httptest.NewRequest("POST", "/api/providers/"+ch+"/events", nil)
	r.Header.Set("X-Test", "verified")
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	if w.Code != 200 {
		f.t.Fatal(w.Code, w.Body.String())
	}
	var out result
	chatMust(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}
func (f *channelFixture) step() { f.t.Helper(); chatMust(f.t, f.bot.run(f.t.Context())) }
func (f *channelFixture) checkChannel(ch, state string, spent, frozen float64) result {
	f.t.Helper()
	view := f.get(ch)
	cfg := view["settings"].(map[string]any)
	jobs := view["jobs"].([]any)
	if len(jobs) == 0 || jobs[0].(map[string]any)["status"] != state || cfg["spent"] != spent || cfg["frozen"] != frozen {
		f.t.Fatalf("wanted %s %d/%d, got %v", state, int(spent), int(frozen), view)
	}
	return jobs[0].(map[string]any)
}

func TestChannelBotGrantsDraftsAndAccounts(t *testing.T) {
	f := newChannelFixture(t)
	unauth := httptest.NewRecorder()
	f.mux.ServeHTTP(unauth, httptest.NewRequest("POST", "/api/providers/line/events", nil))
	if unauth.Code != 401 {
		t.Fatal(unauth.Code)
	}
	f.inbound("line", "before", "ship")
	if view := f.get("line"); view["mode"] != "off" || len(view["jobs"].([]any)) != 0 {
		t.Fatal(view)
	}
	body := f.grant("line", "auto", 5)
	f.req("PUT", "/channel-bot/whatsapp", body, 409)
	body["auto_send"] = false
	f.req("PUT", "/channel-bot/line", body, 400)
	f.bot.adapter = nil
	f.req("PUT", "/channel-bot/line", f.grant("line", "auto", 5), 409)
	f.bot.adapter = f.mock
	f.enableChannel("line", "suggest", 5)
	f.inbound("line", "one", "ship")
	if f.inbound("line", "one", "different")["duplicate"] != true {
		t.Fatal("duplicate")
	}
	f.step()
	j := f.checkChannel("line", "candidate", 5, 0)
	if j["replies"].([]any)[0] != "Ships tomorrow" || len(f.mock.sent) != 0 {
		t.Fatal(j)
	}
	f.inbound("line", "two", "ship")
	f.step()
	f.checkChannel("line", "cap", 5, 0)
	f.enableChannel("whatsapp", "auto", 10)
	f.inbound("whatsapp", "one", "ship")
	f.step()
	f.step()
	f.checkChannel("whatsapp", "sent", 5, 0)
	if f.calls.Load() != 2 || len(f.mock.sent) != 1 || f.mock.sent[0].Channel != "whatsapp" || f.mock.sent[0].Body != "Ships tomorrow" {
		t.Fatal("wrong delivery")
	}
	f.enableChannel("line", "off", 0)
	f.enableChannel("line", "suggest", 5)
	f.checkChannel("line", "cap", 5, 0)
}

func TestChannelBotTakeoverRevocationAndKnowledge(t *testing.T) {
	f := newChannelFixture(t)
	f.enableChannel("line", "auto", 40)
	person := f.inbound("line", "one", "ship")["contact"].(string)
	path := "/channel-bot/line/threads/" + person
	toggle := func(pause bool) {
		view := f.req("GET", path, nil, 200)
		f.req("POST", path, result{"paused": pause, "revision": view["revision"]}, 200)
	}
	f.hook = func() { toggle(true); toggle(false) }
	f.step()
	f.checkChannel("line", "superseded", 5, 0)
	f.hook = func() { f.req("POST", path+"/line-reply", result{"request_id": newID(), "body": "I can help"}, 200) }
	f.inbound("line", "two", "ship")
	f.step()
	f.checkChannel("line", "superseded", 10, 0)
	if f.req("GET", path, nil, 200)["paused"] != true || len(f.mock.sent) != 1 || f.mock.sent[0].Body != "I can help" {
		t.Fatal("manual reply did not pause")
	}
	f.inbound("line", "three", "ship")
	f.step()
	toggle(false)
	f.hook = func() {
		f.exec("UPDATE knowledge_entries SET version=version+1 WHERE project_id=$1 AND id='k'", f.owner.Project)
	}
	f.inbound("line", "four", "ship")
	f.step()
	f.checkChannel("line", "superseded", 15, 0)
	f.hook = func() {
		f.exec("UPDATE channel_accounts SET status='offline' WHERE project_id=$1 AND id='line'", f.owner.Project)
		f.exec("UPDATE channel_accounts SET status='active' WHERE project_id=$1 AND id='line'", f.owner.Project)
	}
	f.inbound("line", "five", "ship")
	f.step()
	f.checkChannel("line", "superseded", 20, 0)
	if f.get("line")["mode"] != "off" || len(f.mock.sent) != 1 || f.calls.Load() != 4 {
		t.Fatal("revoked grant resumed")
	}
}

func TestChannelBotUnknownAndHandoff(t *testing.T) {
	f := newChannelFixture(t)
	f.enableChannel("line", "auto", 20)
	f.enableChannel("whatsapp", "auto", 20)
	f.inbound("line", "one", "ship")
	f.mock.fail = true
	f.step()
	f.checkChannel("line", "delivery_unknown", 0, 5)
	f.inbound("line", "two", "ship")
	f.step()
	f.mock.fail = false
	f.response = 500
	f.inbound("whatsapp", "bad", "ship")
	f.step()
	f.step()
	f.checkChannel("whatsapp", "unknown", 0, 5)
	if f.calls.Load() != 2 || len(f.mock.sent) != 1 {
		t.Fatal("uncertain job repeated")
	}
	f.response = 200
	f.exec("UPDATE wa_people SET bot_paused=false WHERE project_id=$1", f.owner.Project)
	f.inbound("line", "three", "human please")
	f.inbound("line", "four", "ship")
	f.step()
	if f.checkChannel("line", "handoff", 0, 5)["paused"] != true || f.calls.Load() != 2 {
		t.Fatal("human request ignored")
	}
}

func TestChannelBotScopedAgent(t *testing.T) {
	f := newChannelFixture(t)
	f.enableChannel("line", "suggest", 10)
	person := f.inbound("line", "one", "ship")["contact"].(string)
	f.step()
	agent := testProject(t, f.a)
	f.exec("INSERT INTO members VALUES($1,$2,'agent')", f.owner.Project, agent.User)
	f.cookie = newID() + newID()
	f.exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(f.cookie), agent.User)
	path := "/channel-bot/line/threads/" + person
	f.req("GET", path, nil, 404)
	f.exec("INSERT INTO channel_agents VALUES($1,'line',$2)", f.owner.Project, agent.User)
	if view := f.get("line"); view["settings"] != nil || view["jobs"].([]any)[0].(map[string]any)["replies"].([]any)[0] != "Ships tomorrow" {
		t.Fatal(view)
	}
	f.req("PUT", "/channel-bot/line", result{"mode": "off", "version": 1}, 403)
	f.req("GET", "/channel-bot/whatsapp", nil, 404)
	view := f.req("GET", path, nil, 200)
	if len(view["messages"].([]any)) != 1 {
		t.Fatal(view)
	}
	f.req("POST", path, result{"revision": view["revision"], "paused": true}, 200)
	f.exec("UPDATE channel_accounts SET status='offline' WHERE project_id=$1", f.owner.Project)
	f.req("GET", path, nil, 404)
	f.req("GET", "/channel-bot/line", nil, 404)
}
func TestChannelBotExpiredDraftAndInterruptedWorker(t *testing.T) {
	f := newChannelFixture(t)
	f.enableChannel("line", "suggest", 30)
	f.inbound("line", "one", "ship")
	f.step()
	f.exec("UPDATE knowledge_entries SET enabled=false WHERE project_id=$1 AND id='k'", f.owner.Project)
	if len(f.checkChannel("line", "candidate", 5, 0)["replies"].([]any)) != 0 {
		t.Fatal("withdrawn evidence visible")
	}
	f.inbound("line", "two", "ship")
	f.step()
	f.checkChannel("line", "no_match", 5, 0)
	f.exec("UPDATE knowledge_entries SET enabled=true,version=version+1 WHERE project_id=$1 AND id='k'", f.owner.Project)
	f.enableChannel("line", "auto", 30)
	f.inbound("line", "three", "ship")
	f.inbound("line", "four", "ship")
	f.step()
	if f.calls.Load() != 1 {
		t.Fatal("superseded input billed")
	}
	f.response = 429
	f.step()
	f.checkChannel("line", "rejected", 5, 0)
	f.response = 200
	f.inbound("line", "five", "ship")
	f.hook = func() {
		f.exec("UPDATE channel_bot_jobs SET updated_at=now()-interval '3 minutes' WHERE project_id=$1 AND status='running'", f.owner.Project)
		f.step()
	}
	f.step()
	f.step()
	f.checkChannel("line", "unknown", 5, 5)
	if f.calls.Load() != 3 || len(f.mock.sent) != 0 {
		t.Fatal("interrupted worker replayed or sent a late answer")
	}
}
