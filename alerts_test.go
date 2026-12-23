package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAlertLifecycle(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	ctx := context.Background()
	exec := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	tok, peer := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(tok), s.User, sum(peer), other.User)
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	m := http.NewServeMux()
	a.alertRoutes(m)
	type incident struct {
		ID, Metric string
		Ack        string `json:"ack_by"`
		Reason     string `json:"end_reason"`
		Peak       int    `json:"peak_value"`
	}
	type panel struct {
		Rules []struct {
			Enabled bool
			Last    *int `json:"last_value"`
		}
		Active, History []incident
		Count           int
	}
	call := func(token, project, path, body string, want int) panel {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/projects/"+project+"/reports/alerts"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s expected %d got %d %s", path, want, w.Code, w.Body.String())
		}
		var d panel
		chatMust(t, json.Unmarshal(w.Body.Bytes(), &d))
		return d
	}
	read := func() panel { return call(tok, s.Project, "", "", 200) }
	check := func() { t.Helper(); chatMust(t, a.scanAlerts(ctx)) }
	concurrent := func() {
		t.Helper()
		done := make(chan error, 6)
		for i := 0; i < 6; i++ {
			go func() { done <- a.scanAlerts(ctx) }()
		}
		for i := 0; i < 6; i++ {
			chatMust(t, <-done)
		}
	}
	if d := read(); len(d.Active) != 0 || len(d.Rules) != 2 || d.Rules[0].Enabled || d.Rules[1].Enabled {
		t.Fatal(d)
	}
	const backlog = `{"metric":"unassigned","enabled":true,"threshold":1,"version":0}`
	const wait = `{"metric":"first_wait","enabled":true,"threshold":5,"version":0}`
	call(peer, s.Project, "", "", 403)
	call(peer, s.Project, "/config", backlog, 403)
	call(tok, other.Project, "", "", 403)
	call(tok, s.Project, "/config", strings.Replace(wait, "5", "0", 1), 400)
	call(tok, s.Project, "/config", backlog, 200)
	call(tok, s.Project, "/config", backlog, 409)
	call(tok, s.Project, "/config", wait, 200)
	check()
	if d := read(); len(d.Active) != 0 || *d.Rules[0].Last != 0 || *d.Rules[1].Last != 0 {
		t.Fatal(d)
	}
	send := func() {
		key, visitor := testChatVisitor(t, a, s)
		_, err := a.widgetPost(chatReq("", key, visitor, `{"client_id":"first","body":"Question"}`))
		chatMust(t, err)
	}
	send()
	concurrent()
	d := read()
	if len(d.Active) != 1 || d.Active[0].Metric != "unassigned" {
		t.Fatal(d)
	}
	id := d.Active[0].ID
	ack := "/" + id + "/ack"
	call(peer, s.Project, ack, "{}", 403)
	call(peer, other.Project, ack, "{}", 409)
	call(tok, s.Project, ack, "{}", 200)
	call(tok, s.Project, ack, "{}", 409)
	send()
	exec("UPDATE chat_messages SET created_at=now()-interval '6 minutes' WHERE project_id=$1 AND kind='incoming'", s.Project)
	concurrent()
	d = read()
	if len(d.Active) != 2 || d.Active[0].Metric != "first_wait" || d.Active[0].Peak < 6 || d.Active[1].Ack != s.User || d.Active[1].Peak != 2 {
		t.Fatal(d)
	}
	for _, row := range testChatRows(t, a, s) {
		_, err := a.staffPost(chatReq(row.ID, "", "", `{"kind":"outgoing","client_id":"answer","body":"Reply"}`), s)
		chatMust(t, err)
	}
	concurrent()
	d = read()
	if len(d.Active) != 0 || len(d.History) != 2 || d.Count != 2 || d.History[0].Reason != "recovered" {
		t.Fatal(d)
	}
	call(tok, s.Project, ack, "{}", 409)
	send()
	call(tok, s.Project, "/check", "{}", 200)
	d = read()
	if len(d.Active) != 1 || d.Active[0].ID == id || d.Active[0].Ack != "" {
		t.Fatal(d)
	}
	call(tok, s.Project, "/config", `{"metric":"unassigned","enabled":false,"threshold":1,"version":1}`, 200)
	check()
	d = read()
	if len(d.Active) != 0 || d.Count != 3 || d.History[0].Reason != "disabled" {
		t.Fatal(d)
	}
	var opened, recovered, acked int
	chatMust(t, a.db.QueryRow(`SELECT count(*) FILTER(WHERE action='alert.opened'),count(*) FILTER(WHERE action='alert.recovered'),
 count(*) FILTER(WHERE action='alert.ack') FROM audit WHERE project_id=$1`, s.Project).Scan(&opened, &recovered, &acked))
	if opened != 3 || recovered != 2 || acked != 1 {
		t.Fatal(opened, recovered, acked)
	}
}
