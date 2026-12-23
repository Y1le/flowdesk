package main

import (
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuditExportPagingAndPrivacy(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.operations(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	var me testIdentity
	for _, u := range []apiTester{owner, agent} {
		u.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	owner.request("GET", "/api/me", nil, &me, 200)
	p := me.Projects[1].ID
	path := "/api/projects/" + p
	root := path + "/audit"
	agent.request("GET", root+"/export", nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", path+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", root+"?page=1", nil, nil, 403)
	agent.request("GET", root+"/export", nil, nil, 403)
	secret := newID()
	_, err := a.db.Exec("UPDATE users SET name='=1+2' WHERE id=$1", me.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.db.Exec(`INSERT INTO audit(project_id,actor_id,action,detail,created_at)
 SELECT $1,$2,'knowledge.create',$3,'2026-03-09 03:59:59+00' FROM generate_series(1,105)`, p, me.User.ID, secret)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.db.Exec("INSERT INTO audit(project_id,action,detail) VALUES($1,'field.sdk',$2)", p, secret)
	if err != nil {
		t.Fatal(err)
	}
	var old []result
	owner.request("GET", root, nil, &old, 200)
	if len(old) != 100 || old[0]["action"] != "field.sdk" {
		t.Fatal("legacy response or system log missing")
	}
	query := "?from=2026-03-08&to=2026-03-08&member=" + me.User.ID + "&category=ai&q=知识&size=100&page=2"
	var raw json.RawMessage
	owner.request("GET", root+query, nil, &raw, 200)
	var page struct {
		Items []result
		Total int
	}
	if json.Unmarshal(raw, &page) != nil || page.Total != 105 || len(page.Items) != 5 || strings.Contains(string(raw), secret) {
		t.Fatal("date, keyword, paging or redaction error")
	}
	for _, q := range []string{"?page=0", "?size=101", "?category=invalid", "?from=2025-05-01&to=2025-04-01", "?from=nope"} {
		owner.request("GET", root+q, nil, nil, 400)
	}
	owner.request("GET", "/api/projects/"+me.Projects[0].ID+"/audit"+query, nil, &page, 200)
	if page.Total != 0 {
		t.Fatal("cross-project leak")
	}
	owner.request("GET", root+"?member=system&lang=en", nil, &page, 200)
	if page.Total != 1 || page.Items[0]["name"] != "System" {
		t.Fatal("missing system actor")
	}
	owner.request("GET", root+"?result=failure", nil, &page, 200)
	if page.Total != 0 {
		t.Fatal("unrecorded failures shown as transactions")
	}
	owner.request("GET", root+"?result=success&q=KNOWLEDGE", nil, &page, 200)
	if page.Total != 105 {
		t.Fatal("committed events not searchable in English")
	}
	res, err := owner.client.Get(srv.URL + root + "/export" + query + "&lang=en")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	rows, parseErr := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil || parseErr != nil || len(rows) != 106 || rows[1][1] != "'=1+2" || strings.Contains(string(b), secret) || !strings.Contains(string(b), "2026-03-08 23:59:59") {
		t.Fatal("unsafe or incomplete CSV")
	}
	if _, err = a.db.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", p, me.User.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = a.audit(httptest.NewRequest("GET", "/", nil), Scope{p, me.User.ID, "owner"}); err == nil {
		t.Fatal("stale owner permitted")
	}
}

func TestAuditRequestPrivacyAndLegacyRows(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	mux := http.NewServeMux()
	a.identityRoutes(mux)
	a.operations(mux)
	a.shiftRoutes(mux)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "[2001:db8:abc:1234::12]:4128"
		r.Header.Set("X-Forwarded-For", "198.51.100.211")
		r.Header.Set("X-Real-IP", "203.0.113.90")
		mux.ServeHTTP(w, r)
	}))
	defer srv.Close()
	owner := newAPITester(t, srv.URL)
	owner.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	p := me.Projects[0].ID
	base := "/api/projects/" + p
	secret := newID()
	owner.request("PATCH", base+"?token="+secret, result{"name": secret, "timezone": "UTC"}, nil, 200)
	owner.request("PUT", base+"/roster/availability", result{"online": true}, nil, 200)
	if _, err := a.db.Exec(`INSERT INTO audit(project_id,actor_id,action,detail)
 VALUES($1,$2,'project.updated','Asia/Shanghai')`, p, me.User.ID); err != nil {
		t.Fatal(err)
	}
	var raw json.RawMessage
	owner.request("GET", base+"/audit?page=1", nil, &raw, 200)
	var page struct{ Items []result }
	if err := json.Unmarshal(raw, &page); err != nil || len(page.Items) != 4 {
		t.Fatal("expected a historical event and three committed requests")
	}
	legacy, availability, project, created := page.Items[0], page.Items[1], page.Items[2], page.Items[3]
	if legacy["request"] != "" || legacy["ip"] != "" || legacy["params"] != "" || legacy["detail"] != "Asia/Shanghai" {
		t.Fatal("request metadata invented for historical event")
	}
	if project["request"] != "PATCH /api/projects/{project}" || project["ip"] != "2001:db8:abc::/48" ||
		project["params"] != "timezone=UTC" || availability["params"] != "online=true" || created["params"] != "" {
		t.Fatal("missing route template, masked IP or safe parameters")
	}
	res, err := owner.client.Get(srv.URL + base + "/audit/export?lang=en")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	csvBytes, err := io.ReadAll(res.Body)
	if err != nil || !strings.Contains(string(csvBytes), "Not recorded") || !strings.Contains(string(csvBytes), "online=true") ||
		!strings.Contains(string(csvBytes), "2001:db8:abc::/48") || !strings.Contains(string(csvBytes), "Hidden") {
		t.Fatal("export lost the distinction between missing and protected values")
	}
	var stored string
	if err = a.db.QueryRow("SELECT row_to_json(a)::text FROM audit a WHERE project_id=$1 AND action='project.updated' AND request_pattern IS NOT NULL", p).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{secret, "1234::12", "198.51.100", "203.0.113", "desk_session", "token="} {
		if strings.Contains(string(raw)+string(csvBytes)+stored, private) {
			t.Fatal("sensitive metadata retained or disclosed")
		}
	}
}
