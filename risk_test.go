package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebsiteRisk(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	key, visitor := testChatVisitor(t, a, s)
	send := func(id, body string) string {
		t.Helper()
		m, e := a.widgetPost(chatReq("", key, visitor, fmt.Sprintf(`{"body":%q,"client_id":%q}`, body, id)))
		chatMust(t, e)
		return m.(chatMessage).ID
	}
	exec := func(q string, v ...any) { t.Helper(); _, err := a.db.Exec(q, v...); chatMust(t, err) }
	token := newID() + newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token), s.User)
	mux := http.NewServeMux()
	a.riskRoutes(mux)
	call := func(project, path, body string, status int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		r := httptest.NewRequest(method, "/api/projects/"+project+"/risk"+path, strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s want %d got %d %s", path, status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	count := func(n int) {
		t.Helper()
		var found int
		chatMust(t, a.db.QueryRow("SELECT count(*) FROM risk_events WHERE project_id=$1", s.Project).Scan(&found))
		if found != n {
			t.Fatalf("expected %d got %d", n, found)
		}
	}
	old := send("original", "HELLO")
	call(s.Project, "/settings", `{"enabled":true,"one":-1}`, 400)
	call(s.Project, "/settings", `{"enabled":true}`, 200)
	contact := testChatRows(t, a, s)[0].ContactID
	rule := `{"keyword":"hello","level":"medium","enabled":true}`
	var created struct{ ID string }
	chatMust(t, json.Unmarshal([]byte(call(s.Project, "/rule", rule, 200)), &created))
	call(s.Project, "/rule", rule, 409)
	call(s.Project, "/rule", `{"keyword":"!","level":"high","enabled":true}`, 200)
	if !strings.Contains(call(s.Project, "/test", `{"text":"HELLO!"}`, 200), `"level":"high"`) {
		t.Fatal("sample mismatch")
	}
	count(0)
	mid := send("flag", "hello!")
	send("flag", "hello!")
	count(1)
	status := func(path, id, value string, version, want int) {
		t.Helper()
		call(s.Project, "/"+path, fmt.Sprintf(`{"id":%q,"status":%q,"reason":"Verified","version":%d}`, id, value, version), want)
	}
	status("decision", mid, "dismissed", 1, 200)
	status("decision", mid, "confirmed", 1, 409)
	status("decision", mid, "pending", 2, 200)
	status("decision", mid, "confirmed", 3, 200)
	status("contact", contact, "allow", 0, 200)
	send("allowed", "hello!")
	count(1)
	manual := fmt.Sprintf(`{"id":%q,"reason":"Observed","level":"low"}`, old)
	call(s.Project, "/flag", manual, 200)
	call(s.Project, "/flag", manual, 409)
	count(2)
	status("contact", contact, "block", 1, 200)
	send("blocked", "Normal")
	count(3)
	var data struct {
		Events []struct {
			ID, Status, Level, Origin string
			History                   []any
		}
		Lists []struct{ Mode string }
	}
	chatMust(t, json.Unmarshal([]byte(call(s.Project, "", "", 200)), &data))
	if len(data.Events) != 3 || data.Events[0].Status != "confirmed" || data.Events[0].Origin != "block" || data.Events[2].ID != mid || data.Events[2].Level != "high" || len(data.Events[2].History) != 4 || data.Lists[0].Mode != "block" {
		t.Fatal(data)
	}
	status("contact", contact, "normal", 2, 200)
	disable := fmt.Sprintf(`{"id":%q,"version":1,"keyword":"new","level":"high","enabled":false}`, created.ID)
	call(s.Project, "/rule", disable, 200)
	call(s.Project, "/rule", disable, 409)
	send("disabled", "new hello")
	count(3)
	call(other.Project, "", "", 403)
	exec("INSERT INTO members VALUES($1,$2,'owner')", other.Project, s.User)
	call(other.Project, "/flag", manual, 409)
	if strings.Contains(call(other.Project, "", "", 200), "Verified") {
		t.Fatal("tenant leak")
	}
	var n int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'risk.%'", s.Project).Scan(&n))
	if n != 13 {
		t.Fatal("missing audit", n)
	}
	call(s.Project, "/settings", `{"enabled":true,"version":1,"one":7,"five":7,"thirty":7,"repeated":2}`, 200)
	send("first_repeat", "repeat")
	count(3)
	send("second_repeat", "REPEAT")
	count(4)
	response := call(s.Project, "", "", 200)
	for _, kind := range []string{"repeated", "one", "five", "thirty"} {
		if !strings.Contains(response, `"kind":"`+kind+`"`) {
			t.Fatal("missing", kind, response)
		}
	}
	status("contact", contact, "allow", 3, 200)
	send("exempt", "!")
	count(4)
	status("contact", contact, "normal", 4, 200)
	call(s.Project, "/settings", `{"enabled":false,"version":2}`, 200)
	send("switch_off", "!")
	count(4)
	call(s.Project, "/settings", `{"enabled":true,"version":3}`, 200)
	exec("ALTER TABLE risk_events ADD CONSTRAINT simulate_failure CHECK (false) NOT VALID")
	send("failure", "!")
	count(4)
	exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	call(s.Project, "", "", 403)
	call(s.Project, "/test", `{"text":"sample"}`, 403)
	call(s.Project, "/flag", manual, 403)
}
