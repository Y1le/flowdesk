package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

// One verified account must be the same resource in contacts, hosting,
// credit settlement, reporting, disconnect and re-authorization.
func TestHostedAccountJourney(t *testing.T) {
	f := newHostedFixture(t, "whatsapp")
	auth := f.begin(f.owner, "", 0)
	expires := time.Now().Add(2 * time.Hour)
	f.p.grant.ExpiresAt = &expires
	id := f.link(f.owner, auth+"/link", "linked")
	f.call(f.owner, "/"+id+"/members", result{"version": 1, "members": []string{f.agent.User}}, 200)
	f.exec("INSERT INTO credit_accounts(project_id,balance) VALUES($1,100)", f.owner.Project)
	w := &waService{f.App, &waMock{event: WhatsAppEvent{Provider: f.p.Provider(), Channel: "whatsapp", Account: f.p.grant.ExternalID, EventID: "first", ExternalID: "visitor", Name: "Customer", Body: "A public question"}}}
	person := waInbound(t, w)["contact"].(string)
	agent := f.agent
	agent.Role = "agent"
	_, err := w.history(waRequest(person, ""), agent)
	chatMust(t, err)
	fake := &hostingFake{meter: hostingMeter{Unit: "quota", MaxUnits: 70, UnitPrice: 1}, authorization: "customer_owned", app: f.App, t: t, reply: hostingReply}
	h := &hostingFixture{t: t, a: f.App, s: f.owner, h: f.mux, cookie: f.cookies[f.owner.User], fake: fake}
	(&hostingService{App: f.App, adapters: map[string]hostingAdapter{f.p.Provider(): fake}}).registerHosting(f.mux)
	path, start := h.quote(id)
	h.call(path+"/start", start, 200)
	h.balance(30, 70)
	f.call(f.owner, "/"+id+"/disconnect", result{"version": 2}, 409)
	h.call(path+"/stop", result{"request_id": "stop-once"}, 200)
	h.balance(52, 0)
	report, err := f.hostingReport(httptest.NewRequest("GET", "/?account="+id, nil), f.owner)
	chatMust(t, err)
	data, err := json.Marshal(report)
	chatMust(t, err)
	var decoded struct {
		Report struct {
			Summary struct {
				Cost string `json:"cost"`
			} `json:"summary"`
		} `json:"report"`
	}
	chatMust(t, json.Unmarshal(data, &decoded))
	if decoded.Report.Summary.Cost != "48" {
		t.Fatal("report does not match credit settlement")
	}
	f.call(f.owner, "/"+id+"/disconnect", result{"version": 2}, 200)
	_, err = w.history(waRequest(person, ""), agent)
	chatStatus(t, err, 404)
	_, err = w.history(waRequest(person, ""), f.owner)
	chatMust(t, err)
	version := int(f.account()["version"].(float64))
	if f.link(f.owner, f.begin(f.owner, id, version)+"/link", "linked") != id {
		t.Fatal("lost identity")
	}
	_, err = w.history(waRequest(person, ""), agent)
	chatMust(t, err)
	h.balance(52, 0)
}
