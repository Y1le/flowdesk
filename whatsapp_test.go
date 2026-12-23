package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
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

func TestWhatsAppPhoneAndPagination(t *testing.T) {
	w, owner, agent, mock, id := waSetup(t)
	mock.event.Account, mock.event.Phone = "second", "+86 138-0013-8000"
	waInbound(t, w)
	_, err := w.db.Exec(`UPDATE wa_people SET phone='+86 138-0013-8000' WHERE project_id=$1 AND id=$2`, owner.Project, id)
	chatMust(t, err)
	_, err = w.db.Exec(`INSERT INTO wa_people(project_id,account_id,id,external_id,name)
 SELECT $1,'account','contact-'||i,'visitor-'||i,'1380013' FROM generate_series(1,20) i`, owner.Project)
	chatMust(t, err)
	for _, tc := range []struct {
		query         string
		total, length int
	}{
		{"", 21, 20}, {"offset=20", 21, 1}, {"size=50", 21, 21}, {"size=1&offset=1", 21, 1},
		{"phone=%2B86138", 1, 1}, {"phone=1380013", 1, 1}, {"phone=1380013&country=GB", 1, 1}, {"phone=1380013&country=CN", 0, 0},
	} {
		v, err := w.people(httptest.NewRequest("GET", "/?"+tc.query, nil), agent)
		chatMust(t, err)
		var rows []result
		chatMust(t, json.Unmarshal(v.(result)["items"].(json.RawMessage), &rows))
		if v.(result)["total"] != tc.total || len(rows) != tc.length || tc.total == 1 && rows[0]["id"] != id {
			t.Fatalf("query %q total %v items %v", tc.query, v.(result)["total"], rows)
		}
	}
	for _, q := range []string{"size=0", "size=101", "size=NaN", "phone=abc", "phone=%2B", "offset=-1"} {
		_, err := w.people(httptest.NewRequest("GET", "/?"+q, nil), agent)
		chatStatus(t, err, 400)
	}
}

func TestWhatsAppNoteAndLastMessages(t *testing.T) {
	w, owner, agent, mock, id := waSetup(t)
	other := testProject(t, w.App)
	mock.event.Account, mock.event.Body = "second", "private chat"
	second := waInbound(t, w)["contact"].(string)
	_, err := w.db.Exec(`INSERT INTO wa_messages(project_id,account_id,contact_id,id,request_id,direction,state,body,created_at)
 SELECT $1,'account',$2,k,k,direction,state,body,now()+delay*interval '1 minute'
 FROM (VALUES ('a','in','received','new question',1),('b','out','accepted','first reply',2),
 ('c','out','delivered','last reply',3),('d','out','failed','failed reply',4),
 ('e','out','pending','unsent reply',5),('f','out','unknown','uncertain reply',6)) AS m(k,direction,state,body,delay)`, owner.Project, id)
	chatMust(t, err)
	list := func(s Scope) []result {
		t.Helper()
		v, err := w.people(httptest.NewRequest("GET", "/?account=account", nil), s)
		chatMust(t, err)
		var rows []result
		chatMust(t, json.Unmarshal(v.(result)["items"].(json.RawMessage), &rows))
		return rows
	}
	before := list(agent)[0]
	if before["last_customer"].(map[string]any)["body"] != "new question" || before["last_agent"].(map[string]any)["body"] != "last reply" {
		t.Fatalf("wrong latest messages %v", before)
	}
	update := func(s Scope, contact string, version int, note string, ok bool) {
		t.Helper()
		body, err := json.Marshal(result{"action": "note", "items": []waSelection{{ID: contact, Version: version}}, "value": note})
		chatMust(t, err)
		v, err := w.batch(waRequest("", string(body)), s)
		chatMust(t, err)
		if (len(v.(result)["done"].([]string)) == 1) != ok {
			t.Fatalf("note update result %v", v)
		}
	}
	update(agent, second, 1, "private", false)
	update(other, id, 1, "foreign", false)
	update(agent, id, 1, "  follow-up  ", true)
	update(owner, id, 1, "stale", false)
	after := list(agent)[0]
	if after["note"] != "follow-up" || after["updated_at"] == before["updated_at"] || after["last_at"] != before["last_at"] {
		t.Fatalf("note or time mismatch %v", after)
	}
	all := customerHTTP(t, w.App, agent)("GET", "?q=follow-up", nil, 200)
	if all.Total != 1 || all.Items[0]["id"] != id || all.Items[0]["note"] != "follow-up" {
		t.Fatalf("customer list mismatch %v", all)
	}
	export, err := w.people(httptest.NewRequest("POST", "/?phone=10000&q=follow-up", strings.NewReader("{}")), owner)
	chatMust(t, err)
	items := string(export.(result)["items"].(json.RawMessage))
	if export.(result)["total"] != 1 || !strings.Contains(items, "follow-up") || strings.Contains(items, "last_agent") || strings.Contains(items, "last_customer") {
		t.Fatalf("wrong export %s", items)
	}
	for _, note := range []string{"null", strconv.Quote(strings.Repeat("x", 2001))} {
		_, err = w.batch(waRequest("", `{"action":"note","items":[{"id":"`+id+`","version":2}],"value":`+note+`}`), agent)
		chatStatus(t, err, 400)
	}
	_, err = w.db.Exec("UPDATE channel_accounts SET expires_at=now()-interval '1 second' WHERE project_id=$1 AND id='account'", owner.Project)
	chatMust(t, err)
	update(agent, id, 2, "expired", false)
	if len(list(agent)) != 0 || list(owner)[0]["note"] != "follow-up" {
		t.Fatal("wrong access after expiry")
	}
	update(owner, id, 2, "", true)
	if list(owner)[0]["note"] != "" || mock.sends != 0 {
		t.Fatal("note not cleared or unexpected message")
	}
}
