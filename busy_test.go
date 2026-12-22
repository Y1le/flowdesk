package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestBusyTransitions(t *testing.T) {
	a := testApp(t)
	owner, agent := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	exec("INSERT INTO members VALUES($1,$2,'agent')", owner.Project, agent.User)
	mux := http.NewServeMux()
	a.shiftRoutes(mux)
	a.busyRoutes(mux)
	cookies := map[string]string{}
	for _, s := range []Scope{owner, agent} {
		cookies[s.User] = newID() + newID()
		exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(cookies[s.User]), s.User)
	}
	call := func(s Scope, project, method, path string, cmd any, want int) result {
		t.Helper()
		raw, _ := json.Marshal(cmd)
		r := httptest.NewRequest(method, "/api/projects/"+project+path, bytes.NewReader(raw))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: cookies[s.User]})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s got %d want %d %s", method, path, w.Code, want, w.Body.String())
			return nil
		}
		var out result
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			t.Error(e)
		}
		return out
	}
	p := owner.Project
	status := func() result { return call(agent, p, "GET", "/busy", nil, 200) }
	put := func(cmd result, want int) result { return call(agent, p, "PUT", "/busy", cmd, want) }
	availability := func(on bool) { call(agent, p, "PUT", "/roster/availability", result{"online": on}, 200) }
	report := func() result { return call(owner, p, "GET", "/reports/busy-stats", nil, 200)["data"].(map[string]any) }
	call(agent, p, "GET", "/reports/busy-stats", nil, 403)
	call(owner, agent.Project, "GET", "/busy", nil, 403)
	call(owner, p, "GET", "/reports/busy-stats?from=2026-01-01&to=2027-01-02", nil, 400)
	if report()["average"] != nil {
		t.Fatal("empty average")
	}
	cmd := result{"request_id": newID(), "online_id": "1", "busy": true, "reason": "Meeting", "note": "Case review"}
	put(cmd, 409)
	availability(true)
	cmd["online_id"] = status()["online_id"]
	var group sync.WaitGroup
	for range 6 {
		group.Go(func() { put(cmd, 200) })
	}
	group.Wait()
	v := status()
	if v["busy"] != true || report()["count"] != float64(1) {
		t.Fatal(v)
	}
	another := result{"request_id": newID(), "online_id": v["online_id"], "busy": true, "reason": "Break"}
	put(another, 409)
	cmd["note"] = "changed"
	put(cmd, 409)
	cmd["note"] = "Case review"
	stop := result{"request_id": newID(), "online_id": v["online_id"], "busy": false, "busy_id": v["busy_id"]}
	put(stop, 200)
	put(stop, 200)
	put(cmd, 200)
	if status()["busy"] != false {
		t.Fatal("old replay reopened")
	}
	put(another, 200)
	stop["request_id"] = newID()
	put(stop, 409)
	availability(true)
	if !status()["busy"].(bool) {
		t.Fatal("renewal split busy interval")
	}
	availability(false)
	if status()["busy"] != false {
		t.Fatal("offline still busy")
	}
	availability(true)
	cmd["request_id"] = newID()
	put(cmd, 409)
	cmd["online_id"] = status()["online_id"]
	put(cmd, 200)
	exec("UPDATE roster_presence SET expires_at=statement_timestamp()+interval '15 milliseconds' WHERE project_id=$1", p)
	deadline := time.Now().Add(2 * time.Second)
	for status()["online"].(bool) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if status()["busy"] != false {
		t.Fatal("expiry ignored")
	}
	availability(true)
	cmd["online_id"] = status()["online_id"]
	cmd["request_id"] = newID()
	put(cmd, 200)
	exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", p, agent.User)
	call(agent, p, "GET", "/busy", nil, 403)
	call(agent, p, "PUT", "/busy", cmd, 403)
	data := report()
	endings := map[string]bool{}
	for _, item := range data["items"].([]any) {
		endings[item.(map[string]any)["ending"].(string)] = true
	}
	if len(endings) != 4 || !endings["manual"] || !endings["offline"] || !endings["expiry"] || !endings["removed"] {
		t.Fatal(endings)
	}
	if len(data["hours"].([]any)) != 24 || len(data["days"].([]any)) != 7 {
		t.Fatal("missing chart points")
	}
	call(owner, p, "PUT", "/roster/availability", result{"online": true}, 200)
	cmd["request_id"] = newID()
	call(owner, p, "PUT", "/busy", cmd, 409)
	cmd["online_id"] = call(owner, p, "GET", "/busy", nil, 200)["online_id"]
	call(owner, p, "PUT", "/busy", cmd, 200)
	call(owner, p, "PATCH", "/roster", result{"enforced": true, "version": 0}, 200)
	if v := call(owner, p, "GET", "/busy", nil, 200); v["online"] != false || v["busy"] != false || v["can_go_online"] != false {
		t.Fatal("off-shift busy state", v)
	}
	if v := report()["items"].([]any)[0].(map[string]any); v["ending"] != "shift_changed" {
		t.Fatal("unexpected closure", v)
	}
}
func TestBusyAttribution(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	for _, p := range []Scope{s, other} {
		exec(`INSERT INTO shift_definitions VALUES($1,'night','Night','#456789','22:00','06:00')`, p.Project)
		exec(`INSERT INTO roster_slots VALUES($1,$2,'2024-03-09','night','America/New_York','2024-03-09 22:00:00-05','2024-03-10 06:00:00-04')`, p.Project, p.User)
		exec(`WITH o AS (INSERT INTO online_intervals(project_id,member_id,member_name,member_email,zone,start_day,started_at,ends_at,reason)
 VALUES($1,$2,'Night','test@example.invalid','America/New_York','2024-03-09','2024-03-09 23:00:00-05','2024-03-10 04:00:00-04','expiry') RETURNING id)
 INSERT INTO busy_intervals(project_id,member_id,online_id,id,start_request,end_request,zone,start_day,started_at,ended_at,reason,note)
 SELECT $1,$2,o.id,'busy'||n,'start'||n,'end'||n,'America/New_York','2024-03-10',
 '2024-03-10 00:30:00-05'::timestamptz+n*interval '2 minutes','2024-03-10 00:31:00-05'::timestamptz+n*interval '2 minutes','Meeting',''
 FROM o CROSS JOIN generate_series(0,25)n`, p.Project, p.User)
	}
	read := func(query string) map[string]any {
		t.Helper()
		out, e := a.busyReport(httptest.NewRequest("GET", "/?from=2024-03-09&to=2024-03-10"+query, nil), s)
		chatMust(t, e)
		var data map[string]any
		chatMust(t, json.Unmarshal(out.(result)["data"].(json.RawMessage), &data))
		return data
	}
	data := read("")
	if data["count"] != float64(26) || data["average"] != float64(60) || data["seconds"] != float64(1560) || len(data["items"].([]any)) != 25 {
		t.Fatal(data)
	}
	dates := data["execution"].([]any)
	first, last := dates[1].(map[string]any), dates[0].(map[string]any)
	if first["scheduled"] != float64(25200) || first["online"] != float64(14400) || first["online_rate"] != 4.0/7 || first["busy"] != float64(0) || last["busy"] != float64(1560) || last["online_rate"] != nil {
		t.Fatal(dates)
	}
	if len(read("&page=2")["items"].([]any)) != 1 || len(read("&export=1")["items"].([]any)) != 26 || read("&member=" + other.User)["count"] != float64(0) {
		t.Fatal("pagination or scope")
	}
}
