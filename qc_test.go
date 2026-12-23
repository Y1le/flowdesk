package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQualityWorkflow(t *testing.T) {
	a := testApp(t)
	owner, peer := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := a.db.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
	}
	admin, agent := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(admin), owner.User, sum(agent), peer.User)
	exec("INSERT INTO members VALUES($1,$2,'agent')", owner.Project, peer.User)
	grantTestWebsite(t, a, owner.Project, peer.User)
	for _, s := range []Scope{owner, peer} {
		exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", s.Project)
		exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'c','Visitor')", s.Project)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','c')", s.Project)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,assignee_id,started_at,closed_at,rating,rated_at,feedback)
 VALUES($1,'thread','subject',$2,'2026-03-08 05:00Z','2026-03-08 05:20Z',4,'2026-03-08 05:21Z','Helpful')`, s.Project, peer.User)
		exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,author,body,user_id,client_id) VALUES
 ($1,'thread','subject','in','incoming','Guest','Question',NULL,'in'),
 ($1,'thread','subject','out','outgoing','Agent','Answer',$2,'out'),
 ($1,'thread','subject','note','note','Agent','Internal',$2,'note')`, s.Project, peer.User)
	}
	exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,assignee_id,started_at,closed_at) VALUES
 ($1,'thread','other',$2,'2026-03-09 03:59:59Z','2026-03-09 04:10Z'),
 ($1,'thread','outside',$2,'2026-03-09 04:20Z','2026-03-09 04:30Z'),
 ($1,'thread','unassigned',NULL,'2026-03-08 06:00Z','2026-03-08 06:10Z'),
 ($1,'thread','active',$3,'2026-03-09 04:40Z',NULL)`, owner.Project, owner.User, peer.User)
	exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,author,body,user_id,client_id)
 VALUES($1,'thread','other','x','incoming','Guest','Next session',NULL,'x')`, owner.Project)
	mux := http.NewServeMux()
	a.qualityRoutes(mux)
	request := func(token, project, path, body string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/projects/"+project+"/quality"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	call := func(token, path, body string, status int) string {
		t.Helper()
		w := request(token, owner.Project, path, body)
		if w.Code != status {
			t.Fatalf("%s expected %d got %d %s", path, status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const window = "?from=2026-03-08&to=2026-03-08"
	const subject = "/subject"
	const score = `{"action":"score","version":0,"result":"fail","score":0,"evidence_id":"out","reason":"Missing steps","labels":["Accuracy"," Accuracy "]}`
	const dispute = `{"action":"dispute","version":1,"evidence_id":"in","reason":"Check original request"}`
	const review = `{"action":"review","version":2,"result":"pass","score":95,"evidence_id":"out","reason":"Request was answered","labels":["Clear"]}`
	stats := func(token, filter string, wantSessions, wantScored, wantDisputed, wantReviewed int, wantAvg any) {
		t.Helper()
		raw := call(token, window+filter, "", 200)
		var data struct {
			Summary struct {
				Sessions, Scored, Disputed, Reviewed int
				Average                              any
			}
			Items  []struct{ ID string }
			Report []struct{ Sessions int }
		}
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			t.Fatal(err)
		}
		v := data.Summary
		if v.Sessions != wantSessions || len(data.Items) != wantSessions || v.Scored != wantScored || v.Disputed != wantDisputed || v.Reviewed != wantReviewed || v.Average != wantAvg {
			t.Fatal(raw)
		}
		count := 0
		for _, r := range data.Report {
			count += r.Sessions
		}
		if count != wantSessions {
			t.Fatal("drilldown disagrees with report")
		}
	}
	stats(admin, "", 2, 0, 0, 0, nil)
	stats(agent, "", 1, 0, 0, 0, nil)
	call(agent, "/other", "", 404)
	call(agent, "/other", dispute, 404)
	call(admin, "/active", score, 404)
	call(admin, "/unassigned", score, 404)
	call(agent, subject, score, 403)
	call(agent, subject, review, 403)
	call(admin, subject, strings.Replace(score, "out", "note", 1), 400)
	call(admin, subject, strings.Replace(score, "out", "x", 1), 400)
	call(admin, subject, strings.Replace(score, `"score":0`, `"score":101`, 1), 400)
	call(admin, subject, strings.Replace(score, `"score":0`, `"score":null`, 1), 400)
	call(admin, subject, strings.Replace(score, "Missing steps", " ", 1), 400)
	call(agent, subject, strings.Replace(dispute, "1", "0", 1), 409)
	call(admin, "?status=invalid", "", 400)
	call(admin, "?from=2026-03-09&to=2026-03-08", "", 400)
	if request(admin, peer.Project, subject, "").Code != 403 {
		t.Fatal("foreign access")
	}
	// Both raters submit the same version. Only one append can win.
	result := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() { result <- request(admin, owner.Project, subject, score).Code }()
	}
	one, two := <-result, <-result
	if !(one == 200 && two == 409 || one == 409 && two == 200) {
		t.Fatal(one, two)
	}
	stats(admin, "&tag=Accuracy", 1, 1, 0, 0, float64(0))
	call(admin, subject, dispute, 403)
	call(agent, subject, strings.Replace(dispute, `"version"`, `"score":100,"version"`, 1), 400)
	call(agent, subject, dispute, 200)
	stats(admin, "&status=dispute", 1, 1, 1, 0, float64(0))
	call(admin, subject, strings.Replace(review, "2", "1", 1), 409)
	call(admin, subject, review, 200)
	call(agent, subject, strings.Replace(dispute, "1", "3", 1), 409)
	stats(admin, "&agent="+peer.User+"&tag=Clear", 1, 1, 0, 1, float64(95))
	stats(admin, "&reviewer="+owner.User+"&result=pass", 1, 1, 0, 1, float64(95))
	stats(admin, "&today=1", 1, 1, 0, 1, float64(95))
	stats(agent, "&result=fail", 0, 0, 0, 0, nil)
	stats(admin, "&channel=widget", 0, 0, 0, 0, nil)
	exec("UPDATE chat_sessions SET session_tags=ARRAY['support'] WHERE project_id=$1 AND id='subject'", owner.Project)
	stats(admin, "&session_tag=support", 1, 1, 0, 1, float64(95))
	var report struct {
		Hits []struct {
			Tag  string
			Hits int
		}
		Trend []struct{ Scored, Passed int }
	}
	if err := json.Unmarshal([]byte(call(admin, window, "", 200)), &report); err != nil || len(report.Hits) != 1 || report.Hits[0].Tag != "Clear" || report.Hits[0].Hits != 1 || len(report.Trend) != 1 || report.Trend[0].Passed != 1 {
		t.Fatal(report, err)
	}
	stats(admin, "&tag=Accuracy", 0, 0, 0, 0, nil)
	stats(agent, "", 1, 1, 0, 1, float64(95))
	raw := call(agent, subject, "", 200)
	var detail struct {
		Visitor int `json:"visitor_rating"`
		History []struct {
			Action string
			Score  int
			Labels []string
			Actor  string `json:"actor_id"`
		}
		Messages []struct{ ID string }
	}
	if err := json.Unmarshal([]byte(raw), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Visitor != 4 || len(detail.History) != 3 || detail.History[1].Actor != peer.User || detail.History[1].Score != 0 || len(detail.History[1].Labels) != 1 || detail.History[2].Score != 95 || len(detail.Messages) != 3 || strings.Contains(raw, "Next session") {
		t.Fatal(raw)
	}
	if strings.Contains(request(agent, peer.Project, subject, "").Body.String(), "Missing steps") {
		t.Fatal("cross-project history")
	}
	var events, messages int
	if err := a.db.QueryRow(`SELECT (SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'quality.%'),(SELECT count(*) FROM chat_messages WHERE project_id=$1)`, owner.Project).Scan(&events, &messages); err != nil || events != 3 || messages != 4 {
		t.Fatal(events, messages, err)
	}
	call(agent, "/labels", `{"name":"New","version":0,"enabled":true}`, 403)
	call(admin, "/labels", `{"name":"New","version":0,"enabled":true}`, 200)
	call(admin, "/labels", `{"name":"Accuracy","version":1,"enabled":false}`, 200)
	call(admin, "/labels", `{"name":"Accuracy","version":1,"enabled":true}`, 409)
	call(admin, "/other", strings.Replace(score, "out", "x", 1), 400)
	call(admin, "/other", `{"action":"score","version":0,"result":"pass","score":79,"evidence_id":"x","reason":"Missing steps"}`, 200)
	call(admin, "/other", `{"action":"review","version":1,"score":80,"evidence_id":"x","reason":"Reviewed"}`, 200)
	var outcomes string
	chatMust(t, a.db.QueryRow(`SELECT string_agg(result,',' ORDER BY version) FROM quality_events WHERE project_id=$1 AND session_id='other'`, owner.Project).Scan(&outcomes))
	if outcomes != "fail,pass" {
		t.Fatalf("expected threshold at 80 on score and review, got %s", outcomes)
	}
}
