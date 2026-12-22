package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type onlineReport struct {
	Total, Active, Seconds int
	Items                  []struct {
		ID           int
		Member       string `json:"member_id"`
		Day          string `json:"start_day"`
		Zone, Status string
		Seconds      int
		Started      time.Time  `json:"started_at"`
		End          *time.Time `json:"ended_at"`
	}
	Summary []struct{ Sessions, Seconds, Active int }
}

func TestOnlineLog(t *testing.T) {
	a := testApp(t)
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.shiftRoutes(m)
	a.onlineRoutes(m)
	server := httptest.NewServer(m)
	defer server.Close()
	owner, agent := newAPITester(t, server.URL), newAPITester(t, server.URL)
	var me, other testIdentity
	for client, who := range map[apiTester]*testIdentity{owner: &me, agent: &other} {
		client.request("POST", "/api/auth/register", result{"email": newID() + "@example.invalid", "password": newID(), "name": "Support", "project": "Team", "timezone": "Pacific/Kiritimati"}, nil, 200)
		client.request("GET", "/api/me", nil, who, 200)
	}
	project := me.Projects[0].ID
	base := "/api/projects/" + project
	path := base + "/online-log"
	presence := base + "/roster/availability"
	log := func(filter string) onlineReport {
		t.Helper()
		var out onlineReport
		owner.request("GET", path+filter, nil, &out, 200)
		return out
	}
	agent.request("GET", path, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", base+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", path, nil, nil, 403)
	for _, q := range []string{"?page=0", "?page=n", "?status=anything", "?from=2022-01-01", "?from=2022-01-01&to=2025-01-01"} {
		owner.request("GET", path+q, nil, nil, 400)
	}
	set := func(online bool, want int) {
		t.Helper()
		agent.request("PUT", presence, result{"online": online}, nil, want)
	}
	set(true, 200)
	first := log("")
	set(true, 200)
	got := log("?status=online")
	if first.Total != 1 || got.Total != 1 || got.Active != 1 || len(got.Items) != 1 || got.Items[0].End != nil || got.Items[0].ID != first.Items[0].ID || got.Items[0].Member != other.User.ID || len(got.Summary) != 1 || got.Summary[0].Active != 1 {
		t.Fatalf("renewal split %#v", got)
	}
	if log("?member_id="+me.User.ID).Total != 0 {
		t.Fatal("member filter")
	}
	var own onlineReport
	agent.request("GET", "/api/projects/"+other.Projects[0].ID+"/online-log", nil, &own, 200)
	if own.Total != 0 {
		t.Fatal("cross-project disclosure")
	}
	set(false, 200)
	set(false, 200)
	if v := log("?status=offline"); v.Total != 1 || v.Items[0].Status != "manual" || v.Items[0].End == nil {
		t.Fatal("manual close", v)
	}
	set(true, 200)
	owner.request("PATCH", base+"/roster", result{"version": 0, "enforced": true}, nil, 200)
	set(true, 403)
	if v := log("?status=shift_changed"); v.Total != 1 || v.Items[0].End == nil {
		t.Fatal("enforcement", v)
	}
	owner.request("PATCH", base+"/roster", result{"version": 1, "enforced": false}, nil, 200)
	set(true, 200)
	if _, e := a.db.Exec("UPDATE roster_presence SET expires_at=statement_timestamp()+interval '20 milliseconds' WHERE project_id=$1", project); e != nil {
		t.Fatal(e)
	}
	var expired onlineReport
	limit := time.Now().Add(3 * time.Second)
	for time.Now().Before(limit) {
		expired = log("?status=expiry")
		if expired.Total == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if expired.Total != 1 || expired.Items[0].End == nil {
		t.Fatal("automatic expiry", expired)
	}
	set(true, 200)
	if v := log(""); v.Total != 4 || v.Active != 1 || v.Items[0].Started.Before(*expired.Items[0].End) {
		t.Fatal("new interval overlaps previous", v)
	}
	owner.request("DELETE", base+"/members/"+other.User.ID, nil, nil, 200)
	agent.request("GET", path, nil, nil, 403)
	got = log("?member_id=" + other.User.ID)
	if got.Total != 4 || got.Active != 0 || got.Items[0].Status != "removed" || got.Summary[0].Sessions != 4 {
		t.Fatal("removal erased history", got)
	}
	if v := log("?page=2"); len(v.Items) != 0 || v.Total != 4 {
		t.Fatal("page count", v)
	}
}

func TestOnlineAttribution(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	// A historical shift spans midnight in the original zone and both sides of a DST change.
	_, e := a.db.Exec(`INSERT INTO online_intervals(project_id,member_id,member_name,member_email,zone,start_day,started_at,ends_at,reason)
 SELECT $1,$2,'Support','staff@example.invalid','America/New_York','2024-03-09',
 '2024-03-09 23:30:00-05'::timestamptz,'2024-03-10 03:30:00-04'::timestamptz,'manual'`, s.Project, s.User)
	if e != nil {
		t.Fatal(e)
	}
	for _, day := range []string{"2024-03-09", "2024-03-10"} {
		r := httptest.NewRequest("GET", "/online-log?from="+day+"&to="+day, nil)
		out, e := a.onlineLog(r, s)
		if e != nil {
			t.Fatal(e)
		}
		w := httptest.NewRecorder()
		respond(w, out, nil)
		var got onlineReport
		if e = json.Unmarshal(w.Body.Bytes(), &got); e != nil {
			t.Fatal(e)
		}
		if day == "2024-03-09" {
			if got.Total != 1 || got.Seconds != 10800 || got.Summary[0].Seconds != got.Seconds || got.Items[0].Zone != "America/New_York" || got.Items[0].Seconds != got.Seconds {
				t.Fatal(got)
			}
		} else if got.Total != 0 {
			t.Fatal("counted twice")
		}
	}
}
