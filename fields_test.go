package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFieldRights(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	key, token := testChatVisitor(t, a, s)
	_, token2 := testChatVisitor(t, a, other)
	mux := http.NewServeMux()
	a.chatRoutes(mux)
	a.fieldRoutes(mux)
	cookie := newID() + newID()
	_, e := a.db.Exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(cookie), s.User)
	chatMust(t, e)
	call := func(method, path, auth string, body any, want int) string {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
		if auth == "staff" {
			r.AddCookie(&http.Cookie{Name: "desk_session", Value: cookie})
		} else if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	base := "/api/projects/" + s.Project
	catalog := base + "/customer-fields"
	widget := "/api/widget/" + key
	sdk := widget + "/fields"
	write := func(k string) result {
		return result{"key": k, "value": "<img onerror=test>", "revision": 0, "version": 1}
	}
	for i := 0; i < 4; i++ {
		k := fmt.Sprint("k", i)
		call("POST", catalog, "staff", customerField{Key: k, Name: k, Kind: "text", Visible: true, Agent: i&1 != 0, SDK: i&2 != 0}, 200)
		call("PATCH", sdk, token, write(k), map[bool]int{true: 200, false: 403}[i&2 != 0])
	}
	call("PATCH", sdk, "", write("k2"), 401)
	call("PATCH", sdk, token2, write("k2"), 401)
	call("PATCH", sdk, token, result{"key": "k2", "contact_id": "other", "value": "oops"}, 400)
	call("POST", widget+"/messages", token, result{"client_id": "1", "body": "Hi"}, 200)
	contact := testChatRows(t, a, s)[0].ContactID
	path := base + "/contacts/" + contact + "/fields"
	if !strings.Contains(call("GET", path, "staff", nil, 200), "onerror") {
		t.Fatal("missing pre-contact value")
	}
	for i := 0; i < 4; i++ {
		b := write(fmt.Sprint("k", i))
		if i >= 2 {
			b["revision"] = 1
		}
		call("PATCH", path, "staff", b, map[bool]int{true: 200, false: 403}[i&1 != 0])
	}
	call("PATCH", path, "staff", write("k1"), 409)
	_, separate := testChatVisitor(t, a, s)
	call("PATCH", sdk, separate, result{"key": "k3", "value": "separate visitor"}, 200)
	if strings.Contains(call("GET", path, "staff", nil, 200), "separate visitor") {
		t.Fatal("a different visitor updated this contact")
	}
	call("PATCH", sdk, separate, result{"key": "k3", "value": true}, 400)
	call("PATCH", sdk, separate, result{"key": "k3", "value": nil, "revision": 1}, 200)
	call("PATCH", sdk, separate, result{"key": "k3", "value": "stale", "revision": 1}, 409)
	call("GET", sdk, separate, nil, 405)
	_, e = a.db.Exec("UPDATE chat_visitors SET expires_at=now() WHERE project_id=$1", s.Project)
	chatMust(t, e)
	call("PATCH", sdk, token, write("k2"), 401)
	_, token = testChatVisitor(t, a, s)
	call("PATCH", catalog+"/k2", "staff", customerField{Key: "k2", Name: "k2", Kind: "text", Visible: false, Version: 1}, 200)
	call("PATCH", sdk, token, write("k2"), 403)
	if strings.Contains(call("GET", path, "staff", nil, 200), "k2") {
		t.Fatal("hidden field leaked")
	}
	call("DELETE", catalog+"/k2?version=1", "staff", nil, 409)
	call("DELETE", catalog+"/k2?version=2", "staff", nil, 200)
	call("GET", "/api/projects/"+other.Project+"/customer-fields", "staff", nil, 403)
	call("GET", base+"/contacts/"+newID()+"/fields", "staff", nil, 404)
	for i := 3; i < 50; i++ {
		k := fmt.Sprint("field", i)
		call("POST", catalog, "staff", customerField{Key: k, Name: k, Kind: "text", Visible: true}, 200)
	}
	call("POST", catalog, "staff", customerField{Key: "over", Name: "over", Kind: "text", Visible: true}, 409)
	_, e = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1", s.Project)
	chatMust(t, e)
	call("GET", catalog, "staff", nil, 403)
	call("GET", path, "staff", nil, 403)
	call("PATCH", path, "staff", write("k1"), 403)
	grantTestWebsite(t, a, s.Project, s.User)
	call("GET", path, "staff", nil, 200)
	call("PATCH", path, "staff", result{"key": "k1", "value": "agent edit", "revision": 1, "version": 1}, 200)
	call("PATCH", path, "staff", write("k0"), 403)
	_, e = a.db.Exec("DELETE FROM members WHERE project_id=$1", s.Project)
	chatMust(t, e)
	call("GET", path, "staff", nil, 403)
	_, e = a.db.Exec("UPDATE projects SET widget_enabled=false WHERE id=$1", s.Project)
	chatMust(t, e)
	call("PATCH", sdk, token, write("k3"), 401)
}
func TestFieldTypes(t *testing.T) {
	for _, tc := range []struct{ kind, good, bad string }{
		{"number", "-0.5", "1e500"}, {"date", `"2024-02-29"`, `"2025-02-29"`}, {"boolean", "false", "0"}, {"text", `"ok"`, `"bad\u0000"`}, {"multi", `["x","y"]`, `["x","x"]`}, {"select", `"x"`, `"z"`},
	} {
		f := customerField{Kind: tc.kind, Options: []string{"x", "y"}}
		if !f.accepts([]byte(tc.good)) || f.accepts([]byte(tc.bad)) || !f.accepts([]byte("null")) {
			t.Fatal(tc.kind)
		}
	}
	for _, k := range []string{"__proto__", "constructor", "a/b", "a\x00"} {
		f := customerField{Key: k, Name: "OK", Kind: "text"}
		if f.valid() {
			t.Fatal("unsafe key", k)
		}
	}
}
