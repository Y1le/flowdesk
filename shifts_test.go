package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestShiftWallTime(t *testing.T) {
	loc, e := time.LoadLocation("America/New_York")
	if e != nil {
		t.Fatal(e)
	}
	for _, d := range []struct {
		day, clock string
		valid      bool
	}{
		{"2026-03-08", "02:30", false}, {"2026-11-01", "01:30", false}, {"2026-03-08", "03:15", true}, {"2026-11-01", "03:15", true},
	} {
		day, _ := time.Parse(time.DateOnly, d.day)
		if _, e := shiftBoundary(day, d.clock, loc); (e == nil) != d.valid {
			t.Fatal(d, e)
		}
	}
}

func TestShiftRoster(t *testing.T) {
	a := testApp(t)
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.shiftRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	c, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	var me, other testIdentity
	for client, user := range map[apiTester]*testIdentity{c: &me, agent: &other} {
		client.request("POST", "/api/auth/register", result{"email": newID() + "@example.invalid", "password": newID(), "name": "Agent", "project": "Team", "timezone": "Asia/Tokyo"}, nil, 200)
		client.request("GET", "/api/me", nil, user, 200)
	}
	p := "/api/projects/" + me.Projects[0].ID
	r := p + "/roster"
	s := p + "/shifts"
	var night, early, adjacent struct{ ID string }
	create := func(version int, name, start, end string, out any, want int) {
		c.request("POST", s, result{"version": version, "name": name, "color": "#1770de", "start": start, "end": end}, out, want)
	}
	create(0, "Invalid", "22:00", "22:00", nil, 400)
	create(0, "Night", "22:00", "06:00", &night, 200)
	create(0, "Stale", "12:00", "16:00", nil, 409)
	create(1, "Night", "12:00", "16:00", nil, 409)
	create(1, "Morning", "05:00", "13:00", &early, 200)
	create(2, "Day", "06:00", "14:00", &adjacent, 200)
	slot := func(user, day, id string) result { return result{"member_id": user, "day": day, "shift_id": id} }
	assign := func(v, want int, list ...result) {
		c.request("PUT", r+"/assignments", result{"version": v, "zone": "Asia/Tokyo", "slots": list}, nil, want)
	}
	owner := me.User.ID
	first := slot(owner, "2026-01-31", night.ID)
	foreign := slot(other.User.ID, "2026-02-01", night.ID)
	assign(3, 400, foreign)
	assign(3, 400, first, first)
	assign(3, 400, slot(owner, "2026-01-31", newID()))
	assign(3, 200, first)
	assign(4, 409, slot(owner, "2026-02-01", early.ID), slot(owner, "2026-02-02", night.ID))
	c.request("DELETE", s+"/"+night.ID+"?version=4", nil, nil, 409)
	c.request("PATCH", s+"/"+night.ID, result{"version": 4, "name": "Night", "color": "#111111", "start": "21:00", "end": "06:00"}, nil, 409)
	var report struct {
		Slots []struct {
			Day   string
			Start time.Time `json:"starts_at"`
			End   time.Time `json:"ends_at"`
		}
		Members []struct{ ID string }
		Online  bool
	}
	query := r + "?from=2026-01-31&to=2026-02-02"
	c.request("GET", r+"?from=2026-01-01&to=2026-03-02", nil, nil, 400)
	c.request("GET", query, nil, &report, 200)
	if len(report.Slots) != 1 || report.Slots[0].Day != "2026-01-31" || report.Slots[0].Start.UTC().Format(time.RFC3339) != "2026-01-31T13:00:00Z" || report.Slots[0].End.UTC().Format(time.RFC3339) != "2026-01-31T21:00:00Z" {
		t.Fatalf("bad overnight or partial commit %+v", report)
	}
	assign(4, 200, slot(owner, "2026-02-01", adjacent.ID))
	agent.request("GET", r, nil, nil, 403)
	var invite struct{ Token string }
	c.request("POST", p+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("PATCH", r, result{"version": 5, "enforced": true}, nil, 403)
	agent.request("POST", s, result{}, nil, 403)
	agent.request("GET", query, nil, &report, 200)
	if len(report.Members) != 1 || report.Members[0].ID != other.User.ID || len(report.Slots) != 0 {
		t.Fatal("unscoped roster")
	}
	set := func(online bool, want int) {
		agent.request("PUT", r+"/availability", result{"online": online}, nil, want)
	}
	set(true, 200)
	c.request("PATCH", r, result{"version": 5, "enforced": true}, nil, 200)
	agent.request("GET", r, nil, &report, 200)
	if report.Online {
		t.Fatal("off duty agent stayed online")
	}
	set(true, 403)
	set(false, 200)
	loc, _ := time.LoadLocation("Asia/Tokyo")
	now := time.Now().In(loc)
	start := now.Add(-time.Hour)
	create(6, "Current", start.Format("15:04"), now.Add(time.Hour).Format("15:04"), &early, 200)
	assign(7, 200, slot(other.User.ID, start.Format(time.DateOnly), early.ID))
	set(true, 200)
	agent.request("GET", r, nil, &report, 200)
	if !report.Online {
		t.Fatal("should be online")
	}
	assign(8, 200, slot(other.User.ID, start.Format(time.DateOnly), ""))
	agent.request("GET", r, nil, &report, 200)
	if report.Online {
		t.Fatal("removed shift should end online state")
	}
	c.request("DELETE", s+"/"+early.ID+"?version=9", nil, nil, 200)
	var n int
	if e := a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'roster.%'", me.Projects[0].ID).Scan(&n); e != nil || n != 8 {
		t.Fatal(n, e)
	}
}
