package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBigTable(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", s.Project)
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	for _, p := range []Scope{s, other} {
		exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'customer','Test')", p.Project)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'c','customer')", p.Project)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,assignee_id,closed_at) VALUES
 ($1,'c','s1','2026-03-08 04:59:00Z',$2,'2026-03-08 04:59:50Z'),
 ($1,'c','s2','2026-03-08 05:00:00Z',$2,'2026-03-08 05:01:00Z'),
 ($1,'c','s3','2026-03-09 04:00:00Z',NULL,NULL)`, p.Project, p.User)
		exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,body,author,user_id,client_id,created_at) VALUES
 ($1,'c','s1','a','incoming','1','v',NULL,'a','2026-03-08 04:59:00Z'),
 ($1,'c','s1','b','incoming','2','v',NULL,'b','2026-03-08 04:59:04Z'),
 ($1,'c','s1','n','note','3','private',$2,'n','2026-03-08 04:59:05Z'),
 ($1,'c','s1','auto','outgoing','reply','bot',$2,'auto','2026-03-08 04:59:06Z'),
 ($1,'c','s1','m1','outgoing','4','agent',$2,'m1','2026-03-08 04:59:10Z'),
 ($1,'c','s1','m2','outgoing','5','agent',$2,'m2','2026-03-08 04:59:20Z'),
 ($1,'c','s2','c','incoming','6','v',NULL,'c','2026-03-08 05:00:00Z'),
 ($1,'c','s2','m3','outgoing','7','agent',$2,'m3','2026-03-08 05:00:30Z'),
 ($1,'c','s3','d','incoming','8','v',NULL,'d','2026-03-09 04:00:00Z')`, p.Project, p.User)
		exec("INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value) VALUES($1,'r',$2,'request','Hi','Hi','reply','Welcome')", p.Project, p.User)
		exec("INSERT INTO automation_runs(project_id,rule_id,incoming_id,output_id,outcome) VALUES($1,'r','a','auto','applied')", p.Project)
	}
	exec("INSERT INTO session_transfers(project_id,session_id,from_id,to_id,operator_id,created_at) VALUES($1,'s2',$2,$3,$3,'2026-03-08 05:00:20Z')", s.Project, other.User, s.User)
	exec("INSERT INTO shift_definitions VALUES($1,'night','Night','#000000','22:00','06:00')", s.Project)
	exec("INSERT INTO roster_slots VALUES($1,$2,'2026-03-07','night','America/New_York','2026-03-08 03:00:00Z','2026-03-08 10:00:00Z')", s.Project, s.User)
	get := func(q string) result {
		t.Helper()
		raw, e := a.bigTable(httptest.NewRequest("GET", "/?"+q, nil), s)
		chatMust(t, e)
		return raw.(result)["rows"].([]result)[0]
	}
	check := func(v result, values map[string]float64) {
		t.Helper()
		for k, want := range values {
			n, ok := v[k].(float64)
			if !ok || math.Abs(n-want) > 1e-7 {
				t.Fatalf("%s=%v want %v (%v)", k, v[k], want, v)
			}
		}
	}
	const q = "from=2026-03-07&to=2026-03-08&quick=6&timely=30"
	check(get(q), map[string]float64{"sessions": 2, "contacts": 1, "incoming": 3, "outgoing": 3, "automated": 1, "first_reply_n": 2, "first_reply_mean": 20, "first_reply_p90": 28, "first_wait_median": 20, "response_n": 2, "response_p90": 27.6, "waiting_max": 30, "first_rate": 1, "quick_count": 1, "quick_rate": 0.5, "timely_rate": 1, "reply_close_mean": 30, "inbound_close_mean": 55, "missed_transfers": 1, "messages_per_session": 3})
	check(get(q+"&member="+other.User), map[string]float64{"sessions": 1, "outgoing": 0, "missed_transfers": 1})
	check(get("from=2026-03-08&to=2026-03-08"), map[string]float64{"sessions": 1, "incoming": 1, "first_reply_mean": 30})
	check(get("from=2026-03-07&to=2026-03-07&shift=night&locked=1"), map[string]float64{"sessions": 2, "outgoing": 3})
	check(get("from=2026-03-07&to=2026-03-07&shift_start=22:00&shift_end=06:00"), map[string]float64{"sessions": 2})
	v := get("from=2026-03-09&to=2026-03-09")
	if v["waiting_mean"] != nil || v["response_p90"] != nil || v["quick_rate"] != nil || v["first_rate"] != float64(0) {
		t.Fatal("no samples", v)
	}
	for _, bad := range []string{"quick=0", "quick=70&timely=60", "from=2026-02-29", "locked=1", "shift_end=12:00"} {
		_, e := a.bigTable(httptest.NewRequest("GET", "/?"+bad, nil), s)
		chatStatus(t, e, 400)
	}
	for _, role := range []string{"agent", "owner"} {
		_, e := a.bigTable(httptest.NewRequest("GET", "/", nil), Scope{s.Project, other.User, role})
		chatStatus(t, e, 403)
	}
	token := newID() + newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,$3)", sum(token), s.User, time.Now().Add(time.Hour))
	mux := http.NewServeMux()
	a.bigTableRoutes(mux)
	body, _ := json.Marshal(result{"columns": []bigColumn{{"day", "=x"}, {"sessions", "Sessions"}, {"waiting_p90", "P90"}}})
	r := httptest.NewRequest("POST", "/api/projects/"+s.Project+"/reports/big-table/daily.xlsx?"+q, bytes.NewReader(body))
	r.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	z, e := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	chatMust(t, e)
	f, e := z.Open("xl/worksheets/sheet1.xml")
	chatMust(t, e)
	defer f.Close()
	sheet, e := io.ReadAll(f)
	chatMust(t, e)
	if strings.Count(string(sheet), "<row>") != 3 || !strings.Contains(string(sheet), "2026-03-08") || strings.Contains(string(sheet), "<f>") {
		t.Fatal(string(sheet))
	}
}
