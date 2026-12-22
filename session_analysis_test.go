package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionAnalysis(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(sql string, v ...any) { t.Helper(); _, err := a.db.Exec(sql, v...); chatMust(t, err) }
	token, peer := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(token), s.User, sum(peer), other.User)
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	for _, p := range []Scope{s, other} {
		exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", p.Project)
		exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'c','Visitor')", p.Project)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'chat','c')", p.Project)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at) VALUES
 ($1,'chat','first','2026-03-08 05:00Z','2026-03-08 05:20Z'),
 ($1,'chat','second','2026-03-09 03:59:59Z','2026-03-09 04:03Z'),
 ($1,'chat','outside','2026-03-09 04:05Z','2026-03-09 04:10Z'),
 ($1,'chat','active','2026-03-09 04:11Z',NULL)`, p.Project)
		exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,author,body,user_id,client_id) VALUES
 ($1,'chat','first','q','incoming','Visitor','Problem',NULL,'q'),
 ($1,'chat','first','out','outgoing','Staff','Reply',$2,'out'),
 ($1,'chat','first','note','note','Staff','Private',$2,'n'),
 ($1,'chat','second','q2','incoming','Visitor','Thanks',NULL,'q2'),
 ($1,'chat','active','q3','incoming','Visitor','Open',NULL,'q3')`, p.Project, p.User)
	}
	mux := http.NewServeMux()
	a.sessionAnalysisRoutes(mux)
	req := func(user, p, path, body string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/projects/"+p+"/session-analysis"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: user})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	call := func(path, body string, status int) string {
		t.Helper()
		w := req(token, s.Project, path, body)
		if w.Code != status {
			t.Fatalf("%s expected %d got %d: %s", path, status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const window = "?from=2026-03-08&to=2026-03-08"
	type counts struct {
		Sessions, Analyzed, Positive, Neutral, Negative int
		Main, Sub, Subject                              string
	}
	type report struct {
		Summary                      counts
		Subjects, Mains, Subs, Items []counts
		Total                        int
	}
	get := func(filter string) report {
		t.Helper()
		var d report
		chatMust(t, json.Unmarshal([]byte(call(window+filter, "", 200)), &d))
		return d
	}
	initial := get("")
	if initial.Total != 2 || initial.Summary.Analyzed != 0 || len(initial.Mains) != 0 {
		t.Fatal(initial)
	}
	const category = `{"main":"Service","sub":"Support","enabled":true}`
	var created struct{ ID string }
	chatMust(t, json.Unmarshal([]byte(call("/categories", category, 200)), &created))
	call("/categories", category, 409)
	body := fmt.Sprintf(`{"version":0,"category_id":%q,"category_version":1,"evidence_id":"q","kind":"game","subject":"Puzzle","sentiment":"negative","reason":"Issue"}`, created.ID)
	for _, id := range []string{"q2", "note", "out"} {
		call("/first", strings.Replace(body, `"q"`, fmt.Sprintf("%q", id), 1), 404)
	}
	call("/active", strings.Replace(body, `"q"`, `"q3"`, 1), 404)
	call("/first", strings.Replace(body, "negative", "invalid", 1), 400)
	call("/first", strings.Replace(body, "Issue", "  ", 1), 400)
	call("?from=bad", "", 400)
	if req(peer, s.Project, window, "").Code != 403 || req(peer, s.Project, "/first", body).Code != 403 || req(token, other.Project, window, "").Code != 403 {
		t.Fatal("access control")
	}
	ch := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { ch <- req(token, s.Project, "/first", body).Code }()
	}
	x, y := <-ch, <-ch
	if !(x == 200 && y == 409 || x == 409 && y == 200) {
		t.Fatal(x, y)
	}
	d := get("&subject=Puzzle&kind=game&sentiment=negative")
	if d.Total != 1 || d.Summary.Analyzed != 1 || d.Summary.Negative != 1 || len(d.Subjects) != 1 || d.Mains[0].Main != "Service" || d.Subs[0].Sub != "Support" {
		t.Fatal(d)
	}
	if get("&sentiment=pending").Total != 1 {
		t.Fatal("pending filter")
	}
	edit := fmt.Sprintf(`{"id":%q,"version":1,"main":"Product","sub":"Help","enabled":true}`, created.ID)
	call("/categories", edit, 200)
	call("/categories", edit, 409)
	update := strings.Replace(body, `"version":0`, `"version":1`, 1)
	call("/first", update, 409)
	update = strings.ReplaceAll(strings.Replace(update, `"category_version":1`, `"category_version":2`, 1), "negative", "positive")
	call("/first", update, 200)
	d = get("&main=Product&sub=Help")
	if d.Total != 1 || d.Summary.Positive != 1 || d.Summary.Negative != 0 {
		t.Fatal(d)
	}
	raw := call("/first", "", 200)
	if strings.Contains(raw, "Private") || !strings.Contains(raw, "Support") || !strings.Contains(raw, "Product") {
		t.Fatal("evidence/history mismatch")
	}
	if strings.Contains(req(peer, other.Project, "/first", "").Body.String(), "Puzzle") {
		t.Fatal("foreign annotation")
	}
	call("/categories", strings.NewReplacer("true", "false", `"version":1`, `"version":2`).Replace(edit), 200)
	call("/first", strings.NewReplacer(`"version":1`, `"version":2`, `"category_version":2`, `"category_version":3`).Replace(update), 409)
	var audits int
	chatMust(t, a.db.QueryRow(`SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'analysis.%'`, s.Project).Scan(&audits))
	if audits != 5 {
		t.Fatal(audits)
	}
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,started_at,closed_at)
 SELECT $1,'chat','s'||i,'2026-03-08 12:00Z','2026-03-08 12:03Z' FROM generate_series(1,101) i`, s.Project)
	exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,author,body,client_id)
 SELECT $1,'chat','s'||i,'m'||i,'incoming','Guest','Sample','m'||i FROM generate_series(1,101) i`, s.Project)
	exec(`INSERT INTO session_annotations(project_id,session_id,version,actor_id,evidence_id,category_id,main,sub,kind,subject,sentiment,reason)
 SELECT $1,'s'||i,1,$2,'m'||i,$3,'Main','sub'||i,'app','A'||i,'neutral','Sample' FROM generate_series(1,101) i`, s.Project, s.User, created.ID)
	d = get("")
	if len(d.Subjects) != 30 || len(d.Subs) != 100 || d.Summary.Neutral != 101 || len(d.Items) != 25 || len(get("&export=1&page=2").Items) != 103 {
		t.Fatal("ranking or export mismatch")
	}
}
