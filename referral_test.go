package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReferralConfirmationAndReconciliation(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	srv := httptest.NewServer(a.handler(nil))
	defer srv.Close()
	owner := newAPITester(t, srv.URL)
	owner.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var identity testIdentity
	owner.request("GET", "/api/me", nil, &identity, 200)
	path := "/api/projects/" + identity.Projects[0].ID + "/referrals"
	var panel struct {
		Code       string
		Version    int
		Enabled    bool
		Total      int
		Entries    []struct{ Kind, Amount, Alias, Reference string }
		Currencies []struct{ Currency, Net string }
	}
	read := func() { t.Helper(); owner.request("GET", path, nil, &panel, 200) }
	read()
	if panel.Enabled || panel.Code != "" {
		t.Fatal("unexpected default invitation")
	}
	enable := result{"version": 0, "enabled": true}
	owner.request("PUT", path, enable, nil, 200)
	owner.request("PUT", path, enable, nil, 409)
	read()
	code := panel.Code
	if len(code) != 32 || panel.Version != 1 || panel.Total != 0 {
		t.Fatal(panel)
	}
	stranger := newAPITester(t, srv.URL)
	sign := result{"name": "Visitor", "project": "Destination", "email": newID() + "@example.invalid", "password": newID(), "referral": code, "confirm_referral": false}
	stranger.request("POST", "/api/auth/register", sign, nil, 400)
	sign["confirm_referral"] = true
	stranger.request("POST", "/api/auth/register", sign, nil, 200)
	var joined testIdentity
	stranger.request("GET", "/api/me", nil, &joined, 200)
	stranger.request("GET", path, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", "/api/projects/"+identity.Projects[0].ID+"/invites", result{}, &invite, 200)
	stranger.request("POST", "/api/invites/accept", invite, nil, 200)
	stranger.request("GET", path, nil, nil, 403)
	stranger.request("PUT", path, enable, nil, 403)
	s := Scope{joined.Projects[0].ID, joined.User.ID, "owner"}
	payment := fixtureCreditOrder(t, a, s, "abc")
	unrelated := fixtureCreditOrder(t, a, testProject(t, a), "unrelated")
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), unrelated))
	read()
	if panel.Total != 1 || len(panel.Entries) != 0 {
		t.Fatal("unsettled or unrelated order leaked")
	}
	owner.request("PUT", path, result{"enabled": false, "version": 1}, nil, 200)
	sign["email"] = newID() + "@example.invalid"
	other := newAPITester(t, srv.URL)
	other.request("POST", "/api/auth/register", sign, nil, 409)
	owner.request("PUT", path, result{"enabled": true, "version": 2}, nil, 200)
	read()
	if panel.Code == code || !panel.Enabled {
		t.Fatal("revoked link revived")
	}
	other.request("POST", "/api/auth/register", sign, nil, 409)
	delete(sign, "referral")
	delete(sign, "confirm_referral")
	other.request("POST", "/api/auth/register", sign, nil, 200)
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), payment))
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), payment))
	read()
	if len(panel.Entries) != 1 || panel.Entries[0].Amount != "950" || len(panel.Currencies) != 1 || panel.Currencies[0].Net != "950" {
		t.Fatal(panel)
	}
	payment.EventID = newID()
	payment.RefundID = newID()
	checkCreditErr(t, a.applyVerifiedPayment(t.Context(), payment))
	read()
	if panel.Total != 1 || len(panel.Entries) != 2 || panel.Entries[0].Kind != "refund" || panel.Entries[0].Amount != "-950" || panel.Entries[0].Reference != panel.Entries[1].Reference || panel.Currencies[0].Net != "0" {
		t.Fatal(panel)
	}
	var raw json.RawMessage
	owner.request("GET", path, nil, &raw, 200)
	for _, secret := range []string{s.Project, s.User, payment.OrderID, payment.TransactionID, "Destination", "@example.invalid"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("private identifier exposed")
		}
	}
}
