package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type waMock struct {
	event WhatsAppEvent
	sends int
	fail  bool
}

func (m *waMock) Verify(r *http.Request) (WhatsAppEvent, error) {
	if r.Header.Get("X-Test") != "verified" {
		return WhatsAppEvent{}, errors.New("unverified")
	}
	return m.event, nil
}
func (m *waMock) Send(_ context.Context, r WhatsAppReply) (WhatsAppDelivery, error) {
	m.sends++
	if m.fail || r.SecretRef != "ref" || r.Provider != "mock" || r.Account != "ac" || r.ExternalID != "visitor" {
		return WhatsAppDelivery{}, errors.New("timeout")
	}
	return WhatsAppDelivery{r.RequestID, "accepted", "receipt"}, nil
}
func waRequest(person, body string) *http.Request {
	r := httptest.NewRequest("POST", "/", strings.NewReader(body))
	r.SetPathValue("contact", person)
	return r
}
func waInbound(t *testing.T, w *waService) result {
	t.Helper()
	r := waRequest("", "")
	r.Header.Set("X-Test", "verified")
	v, e := w.receive(r)
	chatMust(t, e)
	return v.(result)
}
func waSetup(t *testing.T) (*waService, Scope, Scope, *waMock, string) {
	t.Helper()
	a := testApp(t)
	s, agent := testProject(t, a), testProject(t, a)
	agent.Project = s.Project
	agent.Role = "agent"
	_, e := a.db.Exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", s.Project, agent.User)
	chatMust(t, e)
	_, e = a.db.Exec(`INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,secret_ref,status)
 VALUES ($1,'account','whatsapp','mock','ac','Support','ref','active'),($1,'second','whatsapp','mock','second','Private','ref','active')`, s.Project)
	chatMust(t, e)
	_, e = a.db.Exec("INSERT INTO channel_agents VALUES($1,'account',$2)", s.Project, agent.User)
	chatMust(t, e)
	m := &waMock{event: WhatsAppEvent{Channel: "whatsapp", Provider: "mock", Account: "ac", EventID: "event", ExternalID: "visitor", Phone: "+10000000000", Name: "Customer", Body: "Hello", Country: "GB", Group: "Demo", Source: "Website", Language: "en"}}
	w := &waService{a, m}
	person := waInbound(t, w)["contact"].(string)
	return w, s, agent, m, person
}
func TestWhatsAppPrivateAccounts(t *testing.T) {
	w, s, agent, m, id := waSetup(t)
	other := testProject(t, w.App)
	_, e := w.receive(waRequest("", ""))
	chatStatus(t, e, 401)
	m.event.Name = "Modified"
	if waInbound(t, w)["duplicate"] != true {
		t.Fatal("duplicate accepted")
	}
	m.event.Account = "second"
	second := waInbound(t, w)["contact"].(string)
	if id == second {
		t.Fatal("contacts merged across accounts")
	}
	list := func(u Scope, q string, count int) {
		t.Helper()
		v, e := w.people(httptest.NewRequest("GET", "/?"+q, nil), u)
		chatMust(t, e)
		body, _ := json.Marshal(v)
		if v.(result)["total"] != count || strings.Contains(string(body), "secret_ref") || u == agent && strings.Contains(string(body), "Modified") {
			t.Fatalf("unexpected list %s", body)
		}
	}
	list(s, "", 2)
	list(other, "", 0)
	list(agent, "", 1)
	list(agent, "q=customer&group=Demo&country=GB&source=Website&language=en&member="+agent.User+"&channel=whatsapp&from=2000-01-01&date=last", 1)
	list(agent, "account=second", 0)
	_, e = w.history(waRequest(second, ""), agent)
	chatStatus(t, e, 404)
	_, e = w.history(waRequest(id, ""), other)
	chatStatus(t, e, 404)
	_, e = w.people(waRequest("", "{}"), agent)
	chatStatus(t, e, 403)
	_, e = w.db.Exec("INSERT INTO project_roles(project_id,id,name,export_contacts) VALUES($1,'r','Export',true)", s.Project)
	chatMust(t, e)
	_, e = w.db.Exec("INSERT INTO project_role_assignments(project_id,user_id,role_id) VALUES($1,$2,'r')", s.Project, agent.User)
	chatMust(t, e)
	v, e := w.people(waRequest("", "{}"), agent)
	chatMust(t, e)
	if v.(result)["total"] != 1 {
		t.Fatal("export scope")
	}
	b := `{"action":"tag","value":"priority","items":[{"id":"` + id + `","version":1},{"id":"` + second + `","version":1}]}`
	v, e = w.batch(waRequest("", b), agent)
	chatMust(t, e)
	if len(v.(result)["skipped"].([]string)) != 1 {
		t.Fatal("batch leaked")
	}
	list(s, "tag=priority", 1)
	for _, change := range []string{"status='revoked'", "status='expired'", "status='active',expires_at=now()-interval '1 second'"} {
		_, e = w.db.Exec("UPDATE channel_accounts SET "+change+" WHERE project_id=$1 AND id='account'", s.Project)
		chatMust(t, e)
		list(agent, "", 0)
		list(s, "", 2)
		_, e = w.history(waRequest(id, ""), agent)
		chatStatus(t, e, 404)
		_, e = w.history(waRequest(id, ""), s)
		chatMust(t, e)
		_, e = w.reply(waRequest(id, `{"body":"test","request_id":"`+newID()+`"}`), s)
		chatStatus(t, e, 404)
	}
	_, e = w.db.Exec("UPDATE channel_accounts SET status='active',expires_at=now()+interval '1 hour' WHERE project_id=$1", s.Project)
	chatMust(t, e)
	list(agent, "", 1)
	_, e = w.history(waRequest(id, ""), agent)
	chatMust(t, e)
	if m.sends != 0 {
		t.Fatal("sent without authorization")
	}
}
func TestWhatsAppReceiptAndReplay(t *testing.T) {
	w, s, agent, m, id := waSetup(t)
	key := newID()
	send := func(content string) (any, error) {
		return w.reply(waRequest(id, `{"body":"`+content+`","request_id":"`+key+`"}`), agent)
	}
	w.provider = nil
	_, e := send("hello")
	chatStatus(t, e, 503)
	w.provider = m
	v, e := send("hello")
	chatMust(t, e)
	if v.(result)["state"] != "accepted" {
		t.Fatal("unexpected result")
	}
	v, e = send("hello")
	chatMust(t, e)
	if v.(result)["duplicate"] != true || m.sends != 1 {
		t.Fatal("double delivery")
	}
	_, e = send("changed")
	chatStatus(t, e, 409)
	m.fail = true
	key = newID()
	v, e = send("again")
	chatMust(t, e)
	if v.(result)["state"] != "unknown" {
		t.Fatal("unknown collapsed")
	}
	_, e = send("again")
	chatMust(t, e)
	if m.sends != 2 {
		t.Fatal("ambiguous delivery retried")
	}
	m.event.Delivery = &WhatsAppDelivery{key, "delivered", "confirmation"}
	waInbound(t, w)
	if waInbound(t, w)["duplicate"] != true {
		t.Fatal("receipt repeated")
	}
	v, e = w.history(waRequest(id, ""), s)
	chatMust(t, e)
	data, _ := json.Marshal(v)
	if !strings.Contains(string(data), "delivered") || strings.Contains(string(data), "confirmation") {
		t.Fatal("receipt privacy")
	}
}
