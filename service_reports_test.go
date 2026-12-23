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
	for id, outgoing := range map[string]int{owner.User: 0, other.User: 1} {
		hours := events[id]["hours"].([]any)
		if len(hours) != 1 {
			t.Fatalf("unexpected hours for %s: %v", id, hours)
		}
		check(hours[0].(map[string]any), map[string]int{"hour": 0, "sessions": 1, "outgoing": outgoing})
	}
	shifts := get(tok, owner.Project, "from=2026-03-07&to=2026-03-07&mode=workload&shift_start=22:00&shift_end=06:00", 200)
	check(shifts["2026-03-07"], map[string]int{"sessions": 1, "closed": 1, "outgoing": 2})
	hours := shifts[owner.User]["hours"].([]any)
	if len(hours) != 2 {
		t.Fatalf("unexpected overnight workload: %v", hours)
	}
	check(hours[1].(map[string]any), map[string]int{"hour": 23, "sessions": 1, "outgoing": 1})
	check(get(tok, owner.Project, both+"&member="+other.User, 200)[""], map[string]int{"sessions": 1, "outgoing": 1, "first_samples": 0})
	check(get(tok, owner.Project, both+"&channel=widget", 200)[""], map[string]int{"sessions": 0})
	get(peer, owner.Project, both, 403)
	get(tok, other.Project, both, 403)
	for _, invalid := range []string{"from=2026-02-29&to=2026-03-01", "from=2026-01-10&to=2026-01-04", "days=367", "shift_start=12:00", "mode=unknown", "channel=unknown"} {
		get(tok, owner.Project, invalid, 400)
	}
}

func TestMemberScore(t *testing.T) {
	a := testApp(t)
	owner := testProject(t, a)
	alice, bob, cara, idle := owner.User, testProject(t, a).User, testProject(t, a).User, testProject(t, a).User
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE projects SET timezone='UTC' WHERE id=$1", owner.Project)
	exec("INSERT INTO members VALUES($1,$2,'agent'),($1,$3,'agent'),($1,$4,'agent')", owner.Project, bob, cara, idle)
	exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'x','X'),($1,'y','Y')", owner.Project)
	exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'x','x'),($1,'y','y')", owner.Project)
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at,assignee_id) VALUES
 ($1,'x','prior','2026-02-28 09:00Z','2026-02-28 10:00Z',$2),
 ($1,'x','visitor','2026-03-01 09:00Z','2026-03-01 10:00Z',$3),
 ($1,'x','staff','2026-03-02 09:00Z','2026-03-02 10:00Z',$2),
 ($1,'y','fresh','2026-03-02 09:00Z',NULL,$4)`, owner.Project, alice, bob, cara)
	exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,activity,body,author,user_id,client_id,created_at) VALUES
 ($1,'x','visitor','back','activity','reopen','','X',NULL,NULL,'2026-03-01 09:00Z'),
 ($1,'x','visitor','hi','incoming','','Hi','X',NULL,'v1','2026-03-01 09:00Z'),
 ($1,'x','visitor','again','incoming','','Hello','X',NULL,'v2','2026-03-01 09:00:05Z'),
 ($1,'x','visitor','answer','outgoing','','Hi','Alice',$2,'a1','2026-03-01 09:00:20Z'),
 ($1,'x','visitor','next','outgoing','','Hi','Bob',$3,'b1','2026-03-01 09:01:20Z'),
 ($1,'x','staff','manual','activity','reopen','','Alice',$2,NULL,'2026-03-02 09:00Z'),
 ($1,'x','staff','hi2','incoming','','Hi','X',NULL,'v3','2026-03-02 09:00Z'),
 ($1,'y','fresh','hi3','incoming','','Hi','Y',NULL,'v4','2026-03-02 09:00Z'),
 ($1,'y','fresh','fast','outgoing','','Hi','Cara',$4,'c1','2026-03-02 09:00:10Z')`, owner.Project, alice, bob, cara)
	exec(`INSERT INTO session_transfers(project_id,session_id,from_id,to_id,operator_id,created_at) VALUES
 ($1,'visitor',$2,$3,$2,'2026-03-01 09:01Z'),($1,'visitor',$3,$2,$3,'2026-03-01 09:02Z'),
 ($1,'visitor',$2,$3,$2,'2026-03-01 09:03Z')`, owner.Project, alice, bob)
	get := func(query string) map[string]map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", "/reports/service?mode=service&"+query, nil)
		res, err := a.serviceReport(req, owner)
		if err != nil {
			t.Fatal(err)
		}
		rows := map[string]map[string]any{}
		for _, raw := range res.(result)["rows"].([]json.RawMessage) {
			var row map[string]any
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			member, _ := row["member"].(string)
			day, _ := row["day"].(string)
			rows[member+day] = row
		}
		return rows
	}
	check := func(row map[string]any, want map[string]int) {
		t.Helper()
		for key, n := range want {
			if row[key] != float64(n) {
				t.Fatalf("%s want %d got %v", key, n, row)
			}
		}
	}
	const dates = "from=2026-03-01&to=2026-03-02"
	rows := get(dates)
	check(rows[""], map[string]int{"sessions": 3, "repeat_sessions": 2, "visitor_returns": 1})
	check(rows[alice], map[string]int{"team_size": 3, "sessions": 2, "volume_rank": 1, "volume_score": 100,
		"visitor_returns": 1, "return_rate": 50, "return_rank": 2, "return_score": 50, "closure": 50, "closure_score": 50,
		"avg_first": 20, "speed_size": 2, "speed_rank": 2, "speed_score": 0, "score": 55, "score_rank": 2})
	check(rows[bob], map[string]int{"sessions": 1, "volume_rank": 2, "volume_score": 50, "return_rate": 100,
		"closure_rank": 1, "speed_score": 0, "score": 65, "score_rank": 1})
	check(rows[cara], map[string]int{"sessions": 1, "volume_rank": 2, "volume_score": 50, "visitor_returns": 0,
		"return_rank": 3, "closure_rank": 3, "avg_first": 10, "speed_rank": 1, "speed_score": 100, "score": 35})
	check(rows[idle], map[string]int{"sessions": 0})
	if rows[idle]["score"] != nil || rows[bob]["speed_rank"] != nil || rows[""]["score"] != nil {
		t.Fatal("idle agents, missing first replies and totals must not receive invented rankings")
	}
	check(rows[alice+"2026-03-01"], map[string]int{"volume_rank": 1, "speed_size": 1, "speed_score": 100, "score": 75})
	check(rows[alice+"2026-03-02"], map[string]int{"visitor_returns": 0, "return_rank": 1, "return_score": 100, "score": 80})
	filtered := get(dates + "&member=" + alice)
	check(filtered[alice], map[string]int{"score": 55, "team_size": 3, "score_rank": 2})
	check(filtered[""], map[string]int{"sessions": 2})
	if filtered[bob] != nil || filtered[cara] != nil || filtered[""]["score"] != nil {
		t.Fatal("member filter exposed other agents or ranked totals")
	}
	solo := get("from=2026-02-28&to=2026-02-28")
	check(solo[alice], map[string]int{"team_size": 1, "speed_size": 0, "speed_score": 0, "score": 80})

	exec(`INSERT INTO session_transfers(project_id,session_id,from_id,to_id,operator_id,created_at) VALUES
 ($1,'staff',$2,$3,$2,'2026-03-02 09:05Z'),($1,'staff',$3,$2,$3,'2026-03-02 09:06Z')`, owner.Project, alice, bob)
	tied := get(dates)
	for _, member := range []string{alice, bob} {
		check(tied[member], map[string]int{"volume_rank": 1, "return_rank": 1, "closure_rank": 1, "score": 80, "score_rank": 1})
	}
	check(tied[cara], map[string]int{"volume_rank": 3, "return_rank": 3, "closure_rank": 3, "score": 20, "score_rank": 3})
}

func TestServiceReportToday(t *testing.T) {
	a := testApp(t)
	owner, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []Scope{owner, other} {
		exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'x','X'),($1,'y','Y')", p.Project)
		exec(`INSERT INTO chat_conversations(project_id,id,contact_id,status,assignee_id)
 VALUES($1,'x','x','open',$2),($1,'y','y','unassigned',NULL)`, p.Project, p.User)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,assignee_id) VALUES
 ($1,'x','old',now()-interval '2 days',$2),($1,'y','new',date_trunc('day',now(),'Asia/Shanghai'),NULL)`, p.Project, p.User)
		exec("INSERT INTO roster_presence VALUES($1,$2,now()+interval '1 hour')", p.Project, p.User)
	}
	exec("INSERT INTO members VALUES($1,$2,'agent')", owner.Project, other.User)
	exec("INSERT INTO roster_presence VALUES($1,$2,now()-interval '1 minute')", owner.Project, other.User)
	get := func() map[string]any {
		t.Helper()
		req := httptest.NewRequest("GET", "/reports/service?mode=overview&from=2001-01-01&to=2001-01-01&channel=widget", nil)
		res, err := a.serviceReport(req, owner)
		if err != nil {
			t.Fatal(err)
		}
		var today map[string]any
		if err := json.Unmarshal(res.(result)["today"].(json.RawMessage), &today); err != nil {
			t.Fatal(err)
		}
		return today
	}
	today := get()
	hours := today["hours"].([]any)
	if today["new_sessions"] != 1.0 || today["in_progress"] != 1.0 || today["online_members"] != 1.0 || len(hours) != 24 || hours[0] != 1.0 || hours[23] != 0.0 {
		t.Fatal(today)
	}
	exec("UPDATE roster_presence SET expires_at=now() WHERE project_id=$1", owner.Project)
	if get()["online_members"] != 0.0 {
		t.Fatal("refresh retained expired presence")
	}
}
