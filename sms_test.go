package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type smsFake struct {
	project            string
	enabled            atomic.Bool
	submitted, checked atomic.Int32
	event              smsNotice
}

func (f *smsFake) Authorize(_ context.Context, project, provider string) (string, error) {
	if !f.enabled.Load() || project != f.project || provider != "twilio" {
		return "", errors.New("unavailable")
	}
	return "server-account", nil
}
func (f *smsFake) Submit(_ context.Context, v smsSubmission) (smsResult, error) {
	f.submitted.Add(1)
	if v.Account != "server-account" || v.Provider != "twilio" || v.Project != f.project || v.Body != "Notice" || v.Key == "" {
		return smsResult{}, errors.New("bad payload")
	}
	if strings.HasSuffix(v.Phone, "02") {
		return smsResult{}, errors.New("uncertain")
	}
	if strings.HasSuffix(v.Phone, "03") {
		return smsResult{State: "failed", Reason: "rejected"}, nil
	}
	return smsResult{State: "accepted", RemoteID: "accepted-one"}, nil
}
func (f *smsFake) Lookup(_ context.Context, v smsSubmission) (smsResult, error) {
	f.checked.Add(1)
	return smsResult{State: "delivered", RemoteID: "delivered-two"}, nil
}
func (f *smsFake) Verify(_ context.Context, h http.Header, _ []byte) (smsNotice, error) {
	if h.Get("Test-Proof") != "verified" {
		return smsNotice{}, errors.New("invalid")
	}
	return f.event, nil
}

func TestSMSMarketingLifecycle(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	base := http.NewServeMux()
	a.identityRoutes(base)
	svc := &smsService{App: a}
	svc.registerSMS(base)
	server := httptest.NewServer(base)
	defer server.Close()
	owner, agent := newAPITester(t, server.URL), newAPITester(t, server.URL)
	for _, client := range []apiTester{owner, agent} {
		client.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	project := me.Projects[0].ID
	prefix := "/api/projects/" + project
	root := prefix + "/sms"
	other := "/api/projects/" + me.Projects[1].ID + "/sms"
	agent.request("GET", root, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", prefix+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", root, nil, nil, 403)
	people := []string{"+1 202-555-0101", "0012025550101", "+12025550102", "+12025550103", "+12025550104", "+12025550105"}
	input := result{"request_id": newID(), "title": "Test campaign", "body": "Notice", "provider": "twilio", "numbers": people}
	owner.request("POST", root, input, nil, 400)
	input["consent_confirmed"] = true
	input["numbers"] = []string{"not-a-number"}
	owner.request("POST", root, input, nil, 400)
	input["numbers"] = people
	agent.request("POST", root, input, nil, 403)
	owner.request("POST", root+"/suppress", result{"phone": "+12025550104"}, nil, 200)
	var created, repeat struct{ ID string }
	owner.request("POST", root, input, &created, 200)
	owner.request("POST", root, input, &repeat, 200)
	if created.ID == "" || created.ID != repeat.ID {
		t.Fatal("create replay created a duplicate")
	}
	path := root + "/" + created.ID
	owner.request("GET", other+"/"+created.ID, nil, nil, 404)
	agent.request("GET", path, nil, nil, 403)
	var view struct {
		Version    int
		Recipients []struct{ ID, Phone, State, Reason string }
	}
	owner.request("GET", path, nil, &view, 200)
	if len(view.Recipients) != 5 {
		t.Fatal("wrong deduplication")
	}
	var actor string
	var confirmed time.Time
	var imported, unique int
	chatMust(t, a.db.QueryRow("SELECT confirmed_by,confirmed_at,imported_count,unique_count FROM sms_consent_batches WHERE campaign=$1", created.ID).Scan(&actor, &confirmed, &imported, &unique))
	if actor != me.User.ID || confirmed.IsZero() || imported != 6 || unique != 5 {
		t.Fatal("missing authoritative batch evidence")
	}
	delete(input, "request_id")
	input["version"] = 1
	owner.request("PATCH", path, input, nil, 200)
	owner.request("PATCH", path, input, nil, 409)
	owner.request("GET", path, nil, &view, 200)
	ids := map[string]string{}
	for _, v := range view.Recipients {
		ids[v.Phone] = v.ID
	}
	submit := result{"version": 2, "confirmed": true}
	owner.request("POST", path+"/submit", submit, nil, 503)
	fake := &smsFake{project: project}
	svc.provider = fake
	owner.request("POST", path+"/submit", submit, nil, 403)
	fake.enabled.Store(true)
	owner.request("POST", path+"/submit", result{"version": 2}, nil, 400)
	agent.request("POST", path+"/submit", submit, nil, 403)
	owner.request("POST", path+"/submit", submit, nil, 200)
	owner.request("POST", path+"/submit", submit, nil, 409)
	owner.request("DELETE", path, result{"version": 3}, nil, 409)
	fake.event = smsNotice{Project: project, Account: "server-account", Provider: "twilio", Event: "stop-1", Phone: "+1 (202) 555-0105", State: "unsubscribed"}
	headers := http.Header{"Test-Proof": {"verified"}}
	if err := svc.smsWebhook(t.Context(), nil, nil); err == nil {
		t.Fatal("unsigned notice accepted")
	}
	for range 2 {
		chatMust(t, svc.smsWebhook(t.Context(), headers, nil))
	}
	var workers sync.WaitGroup
	for _, id := range ids {
		for range 3 {
			workers.Go(func() {
				if err := svc.runSMS(t.Context(), project, id); err != nil {
					t.Error(err)
				}
			})
		}
	}
	workers.Wait()
	if fake.submitted.Load() != 3 {
		t.Fatalf("unexpected submissions: %d", fake.submitted.Load())
	}
	owner.request("GET", path, nil, &view, 200)
	want := map[string]string{"01": "accepted", "02": "unknown", "03": "failed", "04": "suppressed", "05": "suppressed"}
	for _, r := range view.Recipients {
		if r.State != want[r.Phone[len(r.Phone)-2:]] {
			t.Fatalf("unexpected delivery state %q", r.State)
		}
	}
	uncertain := ids["+12025550102"]
	chatMust(t, svc.runSMS(t.Context(), project, uncertain))
	if fake.submitted.Load() != 3 {
		t.Fatal("unknown outcome resent")
	}
	chatMust(t, svc.checkSMS(t.Context(), project, uncertain))
	if fake.checked.Load() != 1 || fake.submitted.Load() != 3 {
		t.Fatal("lookup sent a new message")
	}
	fake.event = smsNotice{Project: project, Account: "server-account", Provider: "twilio", Event: "delivered-1", Key: ids["+12025550101"], State: "delivered", RemoteID: "accepted-one"}
	for range 2 {
		chatMust(t, svc.smsWebhook(t.Context(), headers, nil))
	}
	fake.event.Event = "old"
	fake.event.State = "accepted"
	chatMust(t, svc.smsWebhook(t.Context(), headers, nil))
	fake.event.Project = me.Projects[1].ID
	if err := svc.smsWebhook(t.Context(), headers, nil); err == nil {
		t.Fatal("cross-project receipt")
	}
	var listing struct {
		Items []struct{ Total, Delivered, Failed, Suppressed int }
	}
	owner.request("GET", root, nil, &listing, 200)
	if len(listing.Items) != 1 {
		t.Fatal("campaign missing")
	}
	stats := listing.Items[0]
	if stats.Total != 5 || stats.Delivered != 2 || stats.Failed != 1 || stats.Suppressed != 2 {
		t.Fatal("wrong counts or late event changed final result")
	}
	var leaked bool
	chatMust(t, a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM audit WHERE detail LIKE '%1202555%' OR detail LIKE '%Notice%')").Scan(&leaked))
	if leaked {
		t.Fatal("recipient data or message content logged")
	}
	input["request_id"] = newID()
	delete(input, "version")
	input["numbers"] = []string{"+12025550104", "+12025550105"}
	owner.request("POST", root, input, &created, 200)
	path = root + "/" + created.ID
	owner.request("POST", path+"/submit", result{"confirmed": true, "version": 1}, nil, 409)
	owner.request("DELETE", path, result{"version": 1}, nil, 200)
	owner.request("GET", path, nil, nil, 404)
	var retained, removed bool
	chatMust(t, a.db.QueryRow(`SELECT EXISTS(SELECT FROM sms_consent_batches WHERE campaign=$1),
		NOT EXISTS(SELECT FROM sms_recipients WHERE campaign=$1) AND
		EXISTS(SELECT FROM sms_campaigns WHERE id=$1 AND deleted_at IS NOT NULL AND body='' AND title='')`, created.ID).Scan(&retained, &removed))
	if !retained || !removed {
		t.Fatal("draft deletion did not separate consent evidence from sensitive data")
	}
}

func TestSMSDraftOptions(t *testing.T) {
	for _, provider := range []string{"twilio", "messagebird", "vonage", "telnyx", "custom", "arbitrary"} {
		item := smsDraft{Provider: provider, Body: "Notice", Title: "Campaign", Numbers: []string{"+12025550105"}, Consent: true}
		if (item.validateSMS() == nil) != (provider != "arbitrary") {
			t.Fatal("wrong provider validation", provider)
		}
	}
}
