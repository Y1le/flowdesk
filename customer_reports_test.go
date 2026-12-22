package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCustomerReports(t *testing.T) {
	a := testApp(t)
	owner, other := testProject(t, a), testProject(t, a)
	exec := func(query string, args ...any) {
		t.Helper()
		_, e := a.db.Exec(query, args...)
		if e != nil {
			t.Fatal(e)
		}
	}
	tok, peer := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(tok), owner.User, sum(peer), other.User)
	exec("INSERT INTO members VALUES($1,$2,'agent')", owner.Project, other.User)
	for _, s := range []Scope{owner, other} {
		exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", s.Project)
		exec("INSERT INTO tag_groups(project_id,id,name) VALUES($1,'group','Support')", s.Project)
		exec(`INSERT INTO customer_tags(project_id,id,name,group_id) VALUES($1,'a','A','group'),($1,'b','B','group'),($1,'unused','unused',NULL)`, s.Project)
		exec(`INSERT INTO chat_contacts(project_id,id,name,tags) VALUES($1,'x','First','{A,B}'),($1,'y','Second','{A,C}'),($1,'z','Third','{}')`, s.Project)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) SELECT project_id,id,id FROM chat_contacts WHERE project_id=$1", s.Project)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at,assignee_id) VALUES
 ($1,'x','1','2026-03-08 05:00:00Z','2026-03-08 06:00Z',$2),
 ($1,'x','2','2026-03-09 03:59:59Z',NULL,$3),
 ($1,'y','3','2026-03-08 04:59:59Z','2026-03-08 05:01Z',$2),
 ($1,'y','4','2026-03-08 12:00Z',NULL,$3),
 ($1,'z','5','2026-03-08 16:00Z','2026-03-08 16:10Z',NULL),
 ($1,'z','6','2026-03-09 04:00Z',NULL,$2)`, s.Project, s.User, other.User)
	}
	exec("UPDATE chat_contacts SET name='Foreign' WHERE project_id=$1", other.Project)
	mux := http.NewServeMux()
	a.customerReportRoutes(mux)
	type bucket struct {
		Key                                                     string
		Customers, Fresh, Returning, Repeated, Sessions, Closed int
	}
	type payload struct {
		Report struct {
			Buckets []bucket
			Count   int
			Items   []struct{ Name string }
			Members []struct{ ID string }
		}
	}
	get := func(token, project, query string, want int) payload {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/projects/"+project+"/reports/customers?"+query, nil)
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want || strings.Contains(w.Body.String(), "Foreign") {
			t.Fatal(w.Code, w.Body.String())
		}
		var d payload
		if e := json.Unmarshal(w.Body.Bytes(), &d); e != nil {
			t.Fatal(e)
		}
		return d
	}
	const window = "from=2026-03-08&to=2026-03-08"
	query := func(extra string) payload { return get(tok, owner.Project, window+extra, 200) }
	all := query("").Report
	byKey := map[string]bucket{}
	for _, v := range all.Buckets {
		byKey[v.Key] = v
	}
	if all.Count != 3 || len(all.Items) != 3 || len(all.Members) != 2 || byKey[""] != (bucket{"", 3, 2, 1, 1, 4, 2}) {
		t.Fatal(all)
	}
	for key, n := range map[string]int{"group:group": 2, "tag:a": 2, "tag:b": 1, "tag:unused": 0, "ungrouped": 1, "untagged": 1} {
		if v, ok := byKey[key]; !ok || v.Customers != n {
			t.Fatalf("%s %v", key, v)
		}
	}
	for filter, name := range map[string]string{"&bucket=group:group&segment=returning": "Second", "&bucket=tag:a&segment=repeat": "First", "&bucket=untagged": "Third", "&q=SEC": "Second", "&member=" + other.User + "&segment=returning": "Second"} {
		d := query(filter).Report
		if len(d.Items) != 1 || d.Items[0].Name != name {
			t.Fatal(filter, d)
		}
	}
	if query("&channel=widget").Report.Count != 0 || query("&q=%25").Report.Count != 0 {
		t.Fatal("unexpected results")
	}
	exec(`INSERT INTO chat_contacts(project_id,id,name) SELECT $1,'p'||i,'More' FROM generate_series(1,26) i`, owner.Project)
	exec(`INSERT INTO chat_conversations(project_id,id,contact_id) SELECT $1,'p'||i,'p'||i FROM generate_series(1,26) i`, owner.Project)
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at) SELECT $1,'p'||i,'p'||i,'2026-03-08 14:00Z' FROM generate_series(1,26) i`, owner.Project)
	if len(query("&page=2").Report.Items) != 4 || len(query("&page=2&export=1").Report.Items) != 29 {
		t.Fatal("export or pagination truncated")
	}
	get(peer, owner.Project, "", 403)
	get(tok, other.Project, "", 403)
	for _, invalid := range []string{"days=367", "from=invalid", "page=-1", "segment=unknown", "channel=other", "from=2026-02-01&to=2026-01-01"} {
		get(tok, owner.Project, invalid, 400)
	}
}
