package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBroadcastTemplates(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	run := func(q string, v ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, v...); err != nil {
			t.Fatal(err)
		}
	}
	token := newID() + newID()
	run("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token), s.User)
	run("INSERT INTO members VALUES($1,$2,'owner')", other.Project, s.User)
	mux := http.NewServeMux()
	a.broadcastTemplateRoutes(mux)
	a.campaignRoutes(mux)
	call := func(method, project, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/api/projects/"+project+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s expected %d got %d: %s", method, path, want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const root = "/broadcast-templates"
	create := `{"request_id":"t1","title":"Welcome","body":"First message"}`
	call("POST", s.Project, root, `{"request_id":"bad","title":"  ","body":"bad"}`, 400)
	call("POST", s.Project, root, `{"request_id":"bad","title":"Test","body":"bad","approved":true}`, 400)
	call("POST", s.Project, root, `{"request_id":"bad","title":"Test","body":"{{nickname}}"}`, 400)
	call("POST", s.Project, root, `{"request_id":"bad","title":"Test","body":"{{remarkName || \" \"}}"}`, 400)
	if !validBroadcastBody(`Hi {{nickname || "Friend"}} {{remarkName || "Visitor"}}`) {
		t.Fatal("valid fallback rejected")
	}
	id := call("POST", s.Project, root, create, 200)
	if id != call("POST", s.Project, root, create, 200) {
		t.Fatal("duplicate request")
	}
	call("POST", s.Project, root, strings.Replace(create, "First", "Second", 1), 409)
	call("POST", s.Project, root, strings.Replace(create, "t1", "t2", 1), 409)
	var list []broadcastTemplate
	if err := json.Unmarshal([]byte(call("GET", s.Project, root, "", 200)), &list); err != nil || len(list) != 1 || list[0].Version != 1 || list[0].Body != "First message" {
		t.Fatal(list, err)
	}
	first := list[0].ID
	template := root + "/" + first
	if strings.TrimSpace(call("GET", other.Project, root, "", 200)) != "[]" {
		t.Fatal("foreign data exposed")
	}
	snapshot, _ := json.Marshal(campaignInput{Request: "draft", Title: "Spring", Body: list[0].Body})
	call("POST", s.Project, "/campaigns", string(snapshot), 200)
	copyBody := strings.NewReplacer("t1", "t2", "Welcome", "Welcome copy").Replace(create)
	call("POST", s.Project, root, copyBody, 200)
	if err := json.Unmarshal([]byte(call("GET", s.Project, root+"?q=COPY", "", 200)), &list); err != nil || len(list) != 1 || list[0].Title != "Welcome copy" {
		t.Fatal(list, err)
	}
	if strings.TrimSpace(call("GET", s.Project, root+"?q=%25", "", 200)) != "[]" {
		t.Fatal("search must treat % literally")
	}
	plan := campaignInput{Request: "variants", Title: "Offers", Variants: []campaignVariant{{ID: first, Version: 1, Body: "forged"}, {ID: list[0].ID, Version: 1}}}
	variants, _ := json.Marshal(plan)
	call("POST", other.Project, "/campaigns", string(variants), 409)
	call("POST", s.Project, "/campaigns", string(variants), 200)
	if strings.Contains(call("GET", s.Project, "/campaigns", "", 200), "forged") || !strings.Contains(call("GET", s.Project, root+"?q=COPY", "", 200), `"references":1`) {
		t.Fatal("incorrect template snapshot or usage")
	}
	edit := `{"version":1,"title":"Revised","body":"Second message"}`
	call("PATCH", other.Project, template, edit, 409)
	call("DELETE", other.Project, template+"?version=1", "", 409)
	call("PATCH", s.Project, template, edit, 200)
	call("POST", s.Project, "/campaigns", string(variants), 409)
	call("PATCH", s.Project, template, edit, 409)
	call("DELETE", s.Project, template+"?version=1", "", 409)
	call("DELETE", s.Project, template+"?version=2", "", 200)
	call("POST", s.Project, root, create, 409)
	if err := json.Unmarshal([]byte(call("GET", s.Project, root, "", 200)), &list); err != nil || len(list) != 1 || list[0].Title != "Welcome copy" {
		t.Fatal(list, err)
	}
	if !strings.Contains(call("GET", s.Project, "/campaigns", "", 200), "First message") {
		t.Fatal("original body changed")
	}
	run("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	call("GET", s.Project, root, "", 403)
	call("POST", s.Project, root, create, 403)
	call("PATCH", s.Project, template, edit, 403)
	call("DELETE", s.Project, template+"?version=1", "", 403)
	var audit, messages int
	if err := a.db.QueryRow("SELECT (SELECT count(*) FROM audit WHERE action LIKE 'broadcast_template.%'),(SELECT count(*) FROM chat_messages)").Scan(&audit, &messages); err != nil || audit != 4 || messages != 0 {
		t.Fatal(audit, messages, err)
	}
}
