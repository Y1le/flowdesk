package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServiceLifecycleAndIsolation(t *testing.T) {
	a := testApp(t)
	owner := testProject(t, a)
	sibling := newID()
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`INSERT INTO projects(id,name,tenant_id,widget_key) SELECT $1,'Sibling',tenant_id,$2 FROM projects WHERE id=$3`, sibling, newID(), owner.Project)
	run(`INSERT INTO members VALUES($1,$2,'owner')`, sibling, owner.User)
	run(`INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'person','Customer')`, owner.Project)
	run(`INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','person')`, owner.Project)
	token := newID() + newID()
	run(`INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '2 hour')`, sum(token), owner.User)
	mux := http.NewServeMux()
	a.serviceRoutes(mux)
	call := func(method, project, path, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/"+project+"/"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s expected %d got %d %s", method, path, want, res.Code, res.Body.String())
		}
		return strings.TrimSpace(res.Body.String())
	}
	order := `{"conversation_id":"thread","title":"Subscription","amount_minor":1850,"currency":"CNY","request_id":"req1","external_ref":"123"}`
	ticket := `{"conversation_id":"thread","title":"Shipping","request_id":"req2"}`
	call("POST", owner.Project, "orders", ticket, 400)
	call("POST", owner.Project, "tickets", order, 400)
	for _, sample := range []struct{ key, body, status string }{{"orders", order, "paid"}, {"tickets", ticket, "processing"}} {
		k := sample.key
		call("POST", sibling, k, sample.body, 404)
		raw := call("POST", owner.Project, k, sample.body, 200)
		if raw != call("POST", owner.Project, k, sample.body, 200) {
			t.Fatal("create replay changed ID")
		}
		call("POST", owner.Project, k, strings.Replace(sample.body, "title\":\"", "title\":\"other", 1), 409)
		var rec struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(raw), &rec); err != nil || rec.ID == "" {
			t.Fatal(raw)
		}
		path := k + "/" + rec.ID
		patch := `{"version":1,"status":"` + sample.status + `","detail":"note"}`
		if empty := call("GET", sibling, k, "", 200); empty != "[]" {
			t.Fatal("records visible in sibling")
		}
		call("PATCH", sibling, path, patch, 404)
		call("GET", sibling, path+"/history", "", 404)
		call("PATCH", owner.Project, path, `{"version":1,"status":"corrupt"}`, 400)
		call("PATCH", owner.Project, path, patch, 200)
		call("PATCH", owner.Project, path, patch, 409)
		var history []crmHistory
		if err := json.Unmarshal([]byte(call("GET", owner.Project, path+"/history", "", 200)), &history); err != nil || len(history) != 2 || history[0].Detail != "note" {
			t.Fatal(history, err)
		}
		var data []crmDTO
		if err := json.Unmarshal([]byte(call("GET", owner.Project, k, "", 200)), &data); err != nil || len(data) != 1 || data[0].Customer != "Customer" || data[0].Status != sample.status || data[0].Progress != "note" {
			t.Fatal(data, err)
		}
	}
	call("POST", owner.Project, "orders", strings.Replace(order, "req1", "req3", 1), 409)
	expectCreditState(t, a, owner, 0, 0, 0)
}
