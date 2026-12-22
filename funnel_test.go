package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebsiteFunnel(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	token, agent := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(token), s.User, sum(agent), other.User)
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", s.Project)
	add := func(scope Scope, id string, widget bool) {
		var visitor any
		if widget {
			exec("INSERT INTO chat_visitors(project_id,id,token_hash,name) VALUES($1,$2,$3,'Visitor')", scope.Project, id, []byte(newID()))
			visitor = id
		}
		exec("INSERT INTO chat_contacts(project_id,id,visitor_id,name) VALUES($1,$2,$3,'Visitor')", scope.Project, id, visitor)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,$2,$2)", scope.Project, id)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at) VALUES
  ($1,$2,$2,'2026-03-08 05:00Z','2026-03-08 05:20Z')`, scope.Project, id)
	}
	add(other, "won", true)
	add(s, "offline", false)
	exec(`INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value)
 VALUES($1,'r',$2,'r','Reply','Hi','reply','Auto')`, s.Project, s.User)
	for _, id := range []string{"quiet", "auto", "reverse", "staff", "refunded", "early", "won", "late", "ongoing", "outside"} {
		add(s, id, true)
		if id == "outside" {
			exec("UPDATE chat_sessions SET started_at='2026-03-09 04:00Z',closed_at=NULL WHERE project_id=$1 AND id=$2", s.Project, id)
			continue
		}
		post := func(session, suffix, kind, activity, body, at string, user any) {
			exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,activity,body,author,user_id,client_id,created_at)
    VALUES($1,$2,$3,$4,$5,$6,$7,'Actor',$8,CASE WHEN $5='activity' THEN NULL ELSE $4 END,$9)`, s.Project, id, session, id+suffix, kind, activity, body, user, at)
		}
		if id == "quiet" {
			post(id, "q", "incoming", "", "  ", "2026-03-08 05:01Z", nil)
			continue
		}
		if id == "reverse" {
			post(id, "a", "outgoing", "", "Early", "2026-03-08 05:01Z", s.User)
		}
		post(id, "q", "incoming", "", "Hi", "2026-03-08 05:02Z", nil)
		if id == "reverse" {
			continue
		}
		post(id, "a", "outgoing", "", "Answer", "2026-03-08 05:03Z", s.User)
		if id == "auto" {
			exec("INSERT INTO automation_runs(project_id,rule_id,incoming_id,output_id,outcome) VALUES($1,'r',$2,$3,'applied')", s.Project, id+"q", id+"a")
			post(id, "note", "note", "", "Private", "2026-03-08 05:04Z", s.User)
			continue
		}
		if id == "ongoing" {
			post(id, "later", "incoming", "", "Same session", "2026-03-08 05:11Z", nil)
			continue
		}
		exec("INSERT INTO chat_sessions(project_id,conversation_id,id,started_at) VALUES($1,$2,$3,'2026-03-08 05:30Z')", s.Project, id, id+"2")
		var actor any
		if id == "staff" {
			actor = s.User
		}
		post(id+"2", "reopen", "activity", "reopen", "", "2026-03-08 05:30Z", actor)
		post(id+"2", "return", "incoming", "", "Back", "2026-03-08 05:31Z", nil)
		if id == "staff" {
			continue
		}
		order := func(orderID, status, paidAt string) {
			exec(`INSERT INTO crm_items(project_id,kind,id,request_id,conversation_id,created_by,title,currency,amount_minor,status)
   VALUES($1,'orders',$2,$2,$3,$4,'Order','USD',100,$5)`, s.Project, orderID, id, s.User, status)
			exec(`INSERT INTO crm_updates(project_id,kind,item_id,version,actor,status,detail,created_at)
    VALUES($1,'orders',$2,2,$3,'paid','',$4)`, s.Project, orderID, s.User, paidAt)
		}
		switch id {
		case "won":
			order("o1", "fulfilled", "2026-03-09 03:59:59Z")
			order("o2", "paid", "2026-03-08 11:00Z")
		case "early":
			order(id, "paid", "2026-03-08 05:29Z")
			exec(`INSERT INTO crm_updates(project_id,kind,item_id,version,actor,status,detail,created_at)
   VALUES($1,'orders',$2,3,$3,'paid','Later note','2026-03-08 06:11Z')`, s.Project, id, s.User)
		case "late":
			order(id, "paid", "2026-03-09 04:00Z")
		case "refunded":
			order(id, "refunded", "2026-03-08 06:00Z")
		}
	}
	m := http.NewServeMux()
	a.funnelRoutes(m)
	type stage struct {
		Stage, Customers int
		Rate             *float64
		Lost             *int
	}
	type response struct {
		First  int `json:"first_customers"`
		Stages []stage
		Total  int
		Items  []struct {
			ID         string `json:"contact_id"`
			Order      string `json:"order_id"`
			FirstOrder string `json:"first_order_id"`
		}
	}
	get := func(cookie, project, q string, want int) response {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/projects/"+project+"/reports/funnel?"+q, nil)
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: cookie})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
		var data response
		chatMust(t, json.Unmarshal(w.Body.Bytes(), &data))
		return data
	}
	const q = "from=2026-03-08&to=2026-03-08"
	report := get(token, s.Project, q, 200)
	if report.Total != 9 || len(report.Stages) != 5 || report.First != 0 {
		t.Fatal(report)
	}
	for i, n := range []int{9, 8, 6, 4, 1} {
		v := report.Stages[i]
		if v.Stage != i+1 || v.Customers != n {
			t.Fatal(i, report)
		}
		if i == 0 {
			if v.Rate != nil || v.Lost != nil {
				t.Fatal("first stage has no denominator")
			}
		} else if *v.Lost != report.Stages[i-1].Customers-n || *v.Rate != []float64{0, 88.89, 75, 66.67, 25}[i] {
			t.Fatal(i, v)
		}
	}
	wins := get(token, s.Project, q+"&stage=5", 200)
	if len(wins.Items) != 1 || wins.Items[0].ID != "won" || wins.Items[0].Order != "o2" {
		t.Fatal(wins)
	}
	loss := get(token, s.Project, q+"&stage=4&lost=1", 200)
	if loss.Total != 3 || len(loss.Items) != 3 {
		t.Fatal(loss)
	}
	// The first paid update must follow the first real answer while the
	// customer's very first session is open. Later sessions cannot reset it.
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at)
	 VALUES($1,'staff','old','2025-01-01 00:00Z','2025-01-01 00:10Z')`, s.Project)
	firstOrder := func(id, customer, status, at string) {
		exec(`INSERT INTO crm_items(project_id,kind,id,request_id,conversation_id,created_by,title,currency,amount_minor,status)
		 VALUES($1,'orders',$2,$2,$3,$4,'First contact','USD',100,$5)`, s.Project, id, customer, s.User, status)
		exec(`INSERT INTO crm_updates(project_id,kind,item_id,version,actor,status,detail,created_at)
		 VALUES($1,'orders',$2,2,$3,'paid','',$4)`, s.Project, id, s.User, at)
	}
	firstOrder("first", "ongoing", "paid", "2026-03-08 05:05Z")
	firstOrder("duplicate", "ongoing", "fulfilled", "2026-03-08 05:06Z")
	firstOrder("repeat", "staff", "paid", "2026-03-08 05:09Z")
	firstOrder("earlier", "early", "paid", "2026-03-08 05:02Z")
	firstOrder("after_close", "early", "paid", "2026-03-08 05:20Z")
	firstOrder("reversed", "refunded", "refunded", "2026-03-08 05:09Z")
	firstOrder("auto_only", "auto", "paid", "2026-03-08 05:09Z")
	first := get(token, s.Project, q+"&first=1", 200)
	if first.First != 1 || first.Total != 1 || len(first.Items) != 1 || first.Items[0].ID != "ongoing" || first.Items[0].FirstOrder != "first" || first.Stages[4].Customers != 1 {
		t.Fatal(first)
	}
	firstOrder("both", "won", "fulfilled", "2026-03-08 05:07Z")
	exported := get(token, s.Project, q+"&first=1&page=2&export=1", 200)
	if exported.First != 2 || len(exported.Items) != 2 || exported.Stages[4].Customers != 1 || exported.Items[1].Order != "o2" || exported.Items[1].FirstOrder != "both" {
		t.Fatal(exported)
	}
	get(token, s.Project, q+"&first=1&stage=5", 400)
	get(token, s.Project, q+"&export=1", 400)
	empty := get(token, s.Project, "from=2026-03-01&to=2026-03-01", 200)
	if len(empty.Stages) != 5 || empty.Total != 0 || empty.Stages[4].Rate != nil {
		t.Fatal(empty)
	}
	get(agent, s.Project, q, 403)
	get(token, other.Project, q, 403)
	for _, bad := range []string{"from=bad", "stage=0", "stage=5&lost=1", "from=2026-03-08&to=2026-03-01", "from=2025-01-01&to=2026-12-31", "page=0"} {
		get(token, s.Project, bad, 400)
	}
}
