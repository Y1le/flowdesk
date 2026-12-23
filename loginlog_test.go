package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoginLogMembershipAndFilters(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.loginLogRoutes(m)
	server := httptest.NewServer(m)
	defer server.Close()
	owner := newAPITester(t, server.URL)
	guest := newAPITester(t, server.URL)
	guest.request("GET", "/api/projects/none/login-log", nil, nil, 401)
	owner.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var me, tester testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	var log struct {
		Members []struct{ ID, Name string }
		Items   []struct {
			Name, Mode, Result, Platform, Network string
			Member                                string `json:"member_id"`
		}
		Total int
	}
	for _, p := range me.Projects {
		owner.request("GET", "/api/projects/"+p.ID+"/login-log", nil, &log, 200)
		if log.Total != 1 || len(log.Items) != 1 || log.Items[0].Mode != "sandbox" || log.Items[0].Result != "success" {
			t.Fatal("sandbox sign-in missing")
		}
	}
	p := me.Projects[1]
	path := "/api/projects/" + p.ID
	endpoint := path + "/login-log"
	email, pass := newID()+"@example.invalid", newID()
	guest.request("POST", "/api/auth/register", result{"name": "Guest QA", "email": email, "password": pass, "project": "Separate", "timezone": "UTC"}, nil, 200)
	guest.request("GET", "/api/me", nil, &tester, 200)
	other := "/api/projects/" + tester.Projects[0].ID + "/login-log"
	guest.request("GET", other, nil, &log, 200)
	if log.Total != 1 || log.Items[0].Mode != "register" {
		t.Fatal("registration not recorded")
	}
	owner.request("GET", other, nil, nil, 403)
	guest.request("GET", endpoint, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", path+"/invites", result{}, &invite, 200)
	guest.request("POST", "/api/invites/accept", invite, nil, 200)
	guest.request("GET", endpoint, nil, nil, 403)
	guest.request("POST", "/api/auth/logout", result{}, nil, 200)
	unknown := newID() + "@example.invalid"
	for _, addr := range []string{unknown, email} {
		guest.request("POST", "/api/auth/login", result{"email": addr, "password": newID()}, nil, 401)
	}
	guest.request("POST", "/api/auth/login", result{"email": email, "password": pass}, nil, 200)
	var payload json.RawMessage
	owner.request("GET", endpoint, nil, &payload, 200)
	for _, secret := range []string{email, unknown, pass, invite.Token, "127.0.0.1", "Go-http-client", "desk_session"} {
		if strings.Contains(string(payload), secret) {
			t.Fatal("unexpected personal or credential data exposed")
		}
	}
	if err := json.Unmarshal(payload, &log); err != nil {
		t.Fatal(err)
	}
	if log.Total != 3 || len(log.Items) != 3 || log.Items[0].Member != tester.User.ID || log.Items[0].Mode != "login" || log.Items[1].Result != "failure" || log.Items[2].Mode != "sandbox" {
		t.Fatal("membership was not fixed to login time")
	}
	owner.request("GET", endpoint+"?result=failure&q=guesT&member="+tester.User.ID, nil, &log, 200)
	if log.Total != 1 || len(log.Items) != 1 || log.Items[0].Name != "Guest QA" {
		t.Fatal("login filters leaked a nonmatching entry")
	}
	owner.request("GET", endpoint+"?mode=login&size=1&page=2", nil, &log, 200)
	if log.Total != 2 || len(log.Items) != 1 || log.Items[0].Result != "failure" {
		t.Fatal("mode filter must apply before pagination")
	}
	owner.request("GET", endpoint+"?mode=register", nil, &log, 200)
	if log.Total != 0 {
		t.Fatal("registration before invitation included")
	}
	owner.request("GET", endpoint+"?size=1&page=2", nil, &log, 200)
	if log.Total != 3 || len(log.Items) != 1 || log.Items[0].Result != "failure" {
		t.Fatal("inconsistent pagination")
	}
	owner.request("GET", endpoint+"?page=5&size=1", nil, &log, 200)
	if log.Total != 3 || len(log.Items) != 0 {
		t.Fatal("out-of-range page lost count")
	}
	for _, bad := range []string{"page=0", "size=200", "from=not-a-date", "to=2026-02-30", "from=2025-05-07&to=2025-05-03", "result=fake", "platform=fake", "from=2026-03-08T02:01", "mode=fake", "q=%00", "member=%00"} {
		owner.request("GET", endpoint+"?"+bad, nil, nil, 400)
	}
	owner.request("DELETE", path+"/members/"+tester.User.ID, nil, nil, 200)
	guest.request("POST", "/api/auth/login", result{"email": email, "password": pass}, nil, 200)
	guest.request("GET", endpoint, nil, nil, 403)
	owner.request("GET", endpoint, nil, &log, 200)
	if log.Total != 3 || len(log.Members) != 2 || log.Members[1].ID != tester.User.ID {
		t.Fatal("a later sign-in was shared after removal or history was lost")
	}
	owner.request("GET", "/api/projects/"+me.Projects[0].ID+"/login-log", nil, &log, 200)
	if log.Total != 1 || len(log.Members) != 1 || log.Members[0].ID != me.User.ID {
		t.Fatal("cross-project leak")
	}
}

func TestLoginLogTimeAndClientPrivacy(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	if _, err := a.db.Exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", s.Project); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/auth/login", nil)
	req.RemoteAddr = "[2001:db8:abc:1234::12]:4128"
	req.Header.Set("X-Forwarded-For", "198.51.100.211")
	req.Header.Set("User-Agent", "Mobile Safari iPhone sensitive-test-string")
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = recordLogin(req, tx, s.User, "login", true); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Exec("UPDATE login_events SET created_at='2026-03-09 03:59:59+00'"); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err = a.db.QueryRow("SELECT row_to_json(e)::text FROM login_events e").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "sensitive-test-string") || strings.Contains(stored, "1234::12") || strings.Contains(stored, "198.51.100") || !strings.Contains(stored, "2001:db8:abc::/48") {
		t.Fatal("wrong IP or raw user agent persisted")
	}
	for _, tc := range []struct {
		day, platform string
		count         int
	}{
		{"2026-03-08", "mobile", 1},
		{"2026-03-09", "mobile", 0},
		{"2026-03-08", "desktop", 0},
		{"2026-03-08T23:59", "mobile", 1},
		{"2026-03-08T23:58", "mobile", 0},
	} {
		r := httptest.NewRequest("GET", "/?from="+tc.day+"&to="+tc.day+"&platform="+tc.platform, nil)
		v, e := a.loginLog(r, s)
		if e != nil {
			t.Fatal(e)
		}
		if v.(result)["total"] != tc.count {
			t.Fatal("date range or platform did not match the local day")
		}
	}
	if _, err = a.db.Exec("DELETE FROM members WHERE user_id=$1 AND project_id=$2", s.User, s.Project); err != nil {
		t.Fatal(err)
	}
	if _, err = a.loginLog(httptest.NewRequest("GET", "/", nil), s); err == nil {
		t.Fatal("owner scope not rechecked")
	}
}
