package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"
)

type apiTester struct {
	t      *testing.T
	url    string
	client *http.Client
}

func newAPITester(t *testing.T, url string) apiTester {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return apiTester{t, url, &http.Client{Jar: jar, Timeout: 5 * time.Second}}
}
func (c apiTester) request(method, path string, in, out any, want int) {
	c.t.Helper()
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			c.t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, c.url+path, &body)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		c.t.Fatalf("%s %s = %d, want %d", method, path, resp.StatusCode, want)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			c.t.Fatal(err)
		}
	}
}

type testIdentity struct {
	User     struct{ ID string }
	Projects []struct {
		ID, Timezone, Role string
		Tenant             string `json:"tenant_id"`
		Widget             string `json:"widget_key"`
	}
}

func TestProjectIdentityAndRevocation(t *testing.T) {
	a := testApp(t)
	srv := httptest.NewServer(a.handler(http.NotFoundHandler()))
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	owner.request("POST", "/api/auth/sandbox", result{}, nil, 403)
	var first, second testIdentity
	for idx, c := range []apiTester{owner, agent} {
		profile := []*testIdentity{&first, &second}[idx]
		c.request("POST", "/api/auth/register", result{"email": newID() + "@example.invalid", "password": newID(), "name": "User", "project": "One", "timezone": "UTC"}, nil, 200)
		c.request("GET", "/api/me", nil, profile, 200)
		if len(profile.Projects) != 1 || profile.Projects[0].Role != "owner" || profile.User.ID == "" {
			t.Fatal("registration did not produce an owner")
		}
	}
	p := first.Projects[0]
	if p.Tenant == second.Projects[0].Tenant {
		t.Fatal("unexpected shared tenant")
	}
	prefix := "/api/projects/" + p.ID
	add := result{"tenant_id": p.Tenant, "name": "Two", "timezone": "Asia/Tokyo"}
	var other struct{ ID string }
	owner.request("POST", "/api/projects", add, &other, 200)
	agent.request("POST", "/api/projects", add, nil, 403)
	agent.request("GET", prefix+"/members", nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", prefix+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 404)
	agent.request("GET", prefix+"/members", nil, nil, 200)
	agent.request("GET", prefix+"/audit", nil, nil, 403)
	agent.request("GET", "/api/projects/"+other.ID+"/members", nil, nil, 403)
	agent.request("PATCH", prefix, result{"name": "Changed", "timezone": "UTC"}, nil, 403)
	agent.request("GET", prefix+"/billing/ledger", nil, nil, 403)
	owner.request("DELETE", prefix+"/members/"+second.User.ID, nil, nil, 200)
	agent.request("GET", prefix+"/members", nil, nil, 403)
	agent.request("GET", prefix+"/providers", nil, nil, 403)
	agent.request("GET", "/api/projects/"+second.Projects[0].ID+"/members", nil, nil, 200)
}

func TestProjectTimezoneAndLogin(t *testing.T) {
	a := testApp(t)
	srv := httptest.NewServer(a.handler(nil))
	defer srv.Close()
	c := newAPITester(t, srv.URL)
	email, password := newID()+"@example.invalid", newID()
	c.request("POST", "/api/auth/register", result{"name": "A", "email": email, "password": password, "project": "Alpha"}, nil, 200)
	var me testIdentity
	c.request("GET", "/api/me", nil, &me, 200)
	p := me.Projects[0]
	prefix := "/api/projects/" + p.ID
	c.request("POST", "/api/auth/logout", result{}, nil, 200)
	c.request("GET", prefix+"/reports", nil, nil, 401)
	c.request("POST", "/api/auth/login", result{"email": email, "password": newID()}, nil, 401)
	c.request("POST", "/api/auth/login", result{"email": email, "password": password}, nil, 200)
	c.request("PATCH", prefix, result{"name": "Alpha", "timezone": "Mars/Invalid"}, nil, 400)
	c.request("PATCH", prefix, result{"name": "Alpha", "timezone": "America/New_York", "widget_enabled": false}, nil, 200)
	c.request("GET", "/api/widget/"+p.Widget, nil, nil, 404)
	var report struct {
		Timezone string
		From, To time.Time
		Trend    []struct{ Day string }
	}
	c.request("GET", prefix+"/reports?days=7", nil, &report, 200)
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	from := report.From.In(loc)
	if report.Timezone != loc.String() || from.Hour() != 0 || from.Minute() != 0 || !report.To.Equal(from.AddDate(0, 0, 7)) || len(report.Trend) != 7 {
		t.Fatal("incorrect local reporting boundaries")
	}
	for i, row := range report.Trend {
		if row.Day != from.AddDate(0, 0, i).Format(time.DateOnly) {
			t.Fatal("missing local day")
		}
	}
	var providers struct {
		Hosted  []string
		Payment bool `json:"payment_configured"`
	}
	c.request("GET", prefix+"/providers", nil, &providers, 200)
	if providers.Hosted == nil || len(providers.Hosted) > 0 || providers.Payment {
		t.Fatal("unexpected active service")
	}
	c.request("GET", prefix+"/billing/catalog", nil, nil, 503)
}
