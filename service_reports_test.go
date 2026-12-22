package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServiceReports(t *testing.T) {
	a := testApp(t)
	owner, other := testProject(t, a), testProject(t, a)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := a.db.Exec(query, args...)
		if err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", owner.Project)
	exec("INSERT INTO members VALUES($1,$2,'agent')", owner.Project, other.User)
	tok, peer := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(tok), owner.User, sum(peer), other.User)
	// Same session and conversation IDs in a second project detect unscoped joins.
	for _, scope := range []Scope{owner, other} {
		exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'contact','Test')", scope.Project)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','contact')", scope.Project)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,assignee_id,first_reply_at,closed_at,rating,rated_at)
  VALUES($1,'thread','first','2026-03-08 04:59:30Z',$2,'2026-03-08 04:59:50Z','2026-03-08 05:10:00Z',4,'2026-03-08 05:11:00Z')`, scope.Project, other.User)
	}
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at)
 VALUES($1,'thread','next','2026-03-09 03:59:59Z')`, owner.Project)
	exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,body,author,user_id,client_id,created_at) VALUES
 ($1,'thread','first','q','incoming','Hi','Customer',NULL,'q','2026-03-08 04:59:30Z'),
 ($1,'thread','first','note','note','Private','Owner',$2,'n','2026-03-08 04:59:32Z'),
 ($1,'thread','first','auto','outgoing','Welcome','Automation',$2,'a','2026-03-08 04:59:35Z'),
 ($1,'thread','first','answer','outgoing','First','Owner',$2,'m1','2026-03-08 04:59:50Z'),
 ($1,'thread','first','reply','outgoing','Next','Peer',$3,'m2','2026-03-08 05:01:30Z'),
 ($1,'thread','next','new','incoming','Hi again','Customer',NULL,'q2','2026-03-09 03:59:59Z')`, owner.Project, owner.User, other.User)
	exec(`INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value)
 VALUES($1,'rule',$2,'request','Hi','Hi','reply','Welcome')`, owner.Project, owner.User)
	exec("INSERT INTO automation_runs(project_id,rule_id,incoming_id,output_id,outcome) VALUES($1,'rule','q','auto','applied')", owner.Project)
	exec(`INSERT INTO session_transfers(project_id,session_id,from_id,to_id,operator_id,created_at) VALUES
 ($1,'first',$2,$3,$2,'2026-03-08 05:00:00Z'),($1,'first',$3,$2,$2,'2026-03-08 05:02:00Z'),($1,'first',$2,$3,$2,'2026-03-08 05:03:00Z')`, owner.Project, owner.User, other.User)
	mux := http.NewServeMux()
	a.serviceReportRoutes(mux)
	type item map[string]any
	get := func(token, project, query string, status int) map[string]item {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/projects/"+project+"/reports/service?"+query, nil)
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("expected %d got %d %s", status, w.Code, w.Body.String())
		}
		if status != 200 {
			return nil
		}
		var data struct {
			Rows     []item
			Timezone string
			Dates    []string
		}
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil || len(data.Dates) == 0 || data.Timezone != "America/New_York" {
			t.Fatal(err, data)
		}
		out := map[string]item{}
		for _, row := range data.Rows {
			member, _ := row["member"].(string)
			day, _ := row["day"].(string)
			out[member+day] = row
		}
		return out
	}
	check := func(row item, expected map[string]int) {
		t.Helper()
		for k, n := range expected {
			if row[k] != float64(n) {
				t.Fatalf("want %s=%d got %v", k, n, row)
			}
		}
	}
	const both = "from=2026-03-07&to=2026-03-08"
	rows := get(tok, owner.Project, both, 200)
	check(rows[""], map[string]int{"sessions": 2, "contacts": 1, "new_contacts": 1, "repeat_sessions": 1, "outgoing": 2, "incoming": 2, "automated": 1, "transfer_out": 3, "first_samples": 1, "avg_first": 20, "p90_first": 20, "median_duration": 630, "rating": 4})
	check(rows[owner.User], map[string]int{"sessions": 1, "outgoing": 1, "transfer_out": 2, "transfer_in": 1, "first_samples": 1, "closed": 0})
	check(rows[other.User], map[string]int{"sessions": 1, "outgoing": 1, "transfer_out": 1, "transfer_in": 2, "first_samples": 0, "closed": 1})
	check(rows["2026-03-08"], map[string]int{"sessions": 1, "repeat_sessions": 1, "outgoing": 0})
	if rows["2026-03-08"]["avg_first"] != nil || rows[other.User]["median_first"] != nil {
		t.Fatal("missing values must stay null")
	}
	const next = "from=2026-03-08&to=2026-03-08"
	events := get(tok, owner.Project, next+"&mode=workload", 200)
	check(events[""], map[string]int{"sessions": 2, "outgoing": 1, "incoming": 1, "closed": 1, "transfer_out": 3, "first_samples": 0})
	check(events[other.User], map[string]int{"outgoing": 1, "transfer_in": 2, "closed": 1})
	shifts := get(tok, owner.Project, "from=2026-03-07&to=2026-03-07&mode=workload&shift_start=22:00&shift_end=06:00", 200)
	check(shifts["2026-03-07"], map[string]int{"sessions": 1, "closed": 1, "outgoing": 2})
	check(get(tok, owner.Project, both+"&member="+other.User, 200)[""], map[string]int{"sessions": 1, "outgoing": 1, "first_samples": 0})
	check(get(tok, owner.Project, both+"&channel=widget", 200)[""], map[string]int{"sessions": 0})
	get(peer, owner.Project, both, 403)
	get(tok, other.Project, both, 403)
	for _, invalid := range []string{"from=2026-02-29&to=2026-03-01", "from=2026-01-10&to=2026-01-04", "days=367", "shift_start=12:00", "mode=unknown", "channel=unknown"} {
		get(tok, owner.Project, invalid, 400)
	}
}
