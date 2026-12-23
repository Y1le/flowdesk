package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTagCatalog(t *testing.T) {
	a := testApp(t)
	one, two := testProject(t, a), testProject(t, a)
	m := http.NewServeMux()
	a.tagRoutes(m)
	session := newID() + newID()
	run := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	run("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(session), one.User)
	run("INSERT INTO members VALUES($1,$2,'agent')", two.Project, one.User)
	grantTestWebsite(t, a, two.Project, one.User)
	call := func(project, method, path, body string, status int, out any) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/"+project+"/tags"+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: session})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: got %d wanted %d. %s", method, path, w.Code, status, w.Body.String())
		}
		if out != nil {
			chatMust(t, json.Unmarshal(w.Body.Bytes(), out))
		}
	}
	var group, tag struct{ ID string }
	call(two.Project, "POST", "", "{}", 403, nil)
	call(one.Project, "POST", "/groups", `{"name":"来源"}`, 200, &group)
	call(one.Project, "POST", "", `{"name":"  VIP  ","group_id":"`+group.ID+`","color":"#456abc"}`, 200, &tag)
	call(one.Project, "POST", "", `{"name":"VIP"}`, 409, nil)
	call(one.Project, "POST", "", `{"name":"bad","color":"red"}`, 400, nil)
	call(one.Project, "POST", "", `{"name":"new","group_id":"missing"}`, 404, nil)
	run("INSERT INTO chat_contacts(project_id,id,name,tags) VALUES ($1,'a','Alice',ARRAY['VIP','X']),($2,'b','Bob',ARRAY['VIP'])", one.Project, two.Project)
	run("INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value) VALUES ($1,'r',$2,'r','rule','hello','tag','VIP')", one.Project, one.User)
	run("INSERT INTO campaign_drafts(project_id,id,created_by,request_id,title,body,tag) VALUES($1,'d',$2,'d','title','test','VIP')", one.Project, one.User)
	var list struct {
		Tags []struct {
			ID, Name       string
			Count, Version int
		}
		Groups []struct{ ID string }
	}
	call(one.Project, "GET", "", "", 200, &list)
	if len(list.Tags) != 2 || len(list.Groups) != 1 {
		t.Fatalf("missing chat tags: %+v", list)
	}
	call(one.Project, "DELETE", "/"+tag.ID, `{"version":1}`, 409, nil)
	call(one.Project, "PATCH", "/"+tag.ID, `{"version":1,"name":"X"}`, 409, nil)
	call(one.Project, "PATCH", "/"+tag.ID, `{"version":1,"name":"Priority","group_id":"`+group.ID+`"}`, 200, nil)
	call(one.Project, "PATCH", "/"+tag.ID, `{"version":1,"name":"late"}`, 409, nil)
	call(one.Project, "GET", "", "", 200, &list)
	var ok bool
	for _, item := range list.Tags {
		if item.ID == tag.ID && item.Name == "Priority" && item.Count == 1 && item.Version == 2 {
			ok = true
		}
	}
	if !ok {
		t.Fatalf("expected renamed tag and count: %+v", list)
	}
	var match bool
	chatMust(t, a.db.QueryRow(`SELECT
   (SELECT tags=ARRAY['Priority','X'] FROM chat_contacts WHERE project_id=$1 AND id='a')
   AND (SELECT tags=ARRAY['VIP'] FROM chat_contacts WHERE project_id=$2 AND id='b')
   AND (SELECT value='Priority' FROM automation_rules WHERE project_id=$1 AND id='r')
   AND (SELECT tag='Priority' AND version=2 FROM campaign_drafts WHERE project_id=$1 AND id='d')`, one.Project, two.Project).Scan(&match))
	if !match {
		t.Fatal("rename changed another project, or references out of sync")
	}
	run("DELETE FROM campaign_drafts WHERE project_id=$1", one.Project)
	call(one.Project, "DELETE", "/"+tag.ID, `{"version":2}`, 409, nil)
	run("UPDATE automation_rules SET deleted_at=now() WHERE project_id=$1", one.Project)
	call(one.Project, "DELETE", "/"+tag.ID, `{"version":2}`, 200, nil)
	call(one.Project, "DELETE", "/groups/"+group.ID, `{"version":1}`, 200, nil)
	call(one.Project, "GET", "", "", 200, &list)
	if len(list.Groups) != 0 || len(list.Tags) != 1 || list.Tags[0].Name != "X" {
		t.Fatal("delete did not update catalog")
	}
	call(two.Project, "GET", "", "", 200, &list)
	call(one.Project, "POST", "/groups", `{"name":"地域","values":[{"name":"巴黎","kind":"manual"},{"name":"巴黎"}]}`, 409, nil)
	call(one.Project, "POST", "/groups", `{"name":"地域","sort":2,"values":[{"name":"巴黎","kind":"manual"},{"name":"广州","kind":"ai","ai_rule":"广东"}]}`, 200, nil)
	_, err := a.automationCreate(chatReq("", "", "", `{"name":"rule","request_id":"manual-check","keyword":"abc","action":"tag","value":"巴黎"}`), one)
	chatStatus(t, err, 409)
	_, err = a.automationCreate(chatReq("", "", "", `{"name":"rule","request_id":"length-check","keyword":"abc","action":"tag","value":"`+strings.Repeat("标", 64)+`"}`), one)
	chatMust(t, err)
	var snapshot struct {
		Tags   []tagInfo
		Groups []tagGroup
	}
	call(one.Project, "GET", "", "", 200, &snapshot)
	if len(snapshot.Groups) != 1 || len(snapshot.Tags) != 4 {
		t.Fatalf("bad group save: %+v", snapshot)
	}
	for _, v := range snapshot.Tags {
		if v.GroupID == "" {
			continue
		}
		for range 2 {
			call(one.Project, "POST", "/"+v.ID+"/contacts", `{"version":1,"contact_id":"a","add":true}`, 200, nil)
		}
		call(one.Project, "POST", "/"+v.ID+"/contacts", `{"version":1,"contact_id":"b","add":true}`, 404, nil)
	}
	call(one.Project, "GET", "", "", 200, &snapshot)
	if snapshot.Groups[0].Count != 1 {
		t.Fatal("group count must deduplicate contacts")
	}
	call(one.Project, "DELETE", "/groups/"+snapshot.Groups[0].ID, `{"version":1}`, 200, nil)
	call(one.Project, "GET", "", "", 200, &snapshot)
	if len(snapshot.Groups) != 0 || len(snapshot.Tags) != 4 {
		t.Fatal("group deletion lost values")
	}
	if len(list.Tags) != 1 || list.Tags[0].Name != "VIP" {
		t.Fatal("project isolation")
	}
	call(one.Project, "PATCH", "/"+list.Tags[0].ID, `{"version":1,"name":"changed"}`, 404, nil)
	run("DELETE FROM members WHERE user_id=$1 AND project_id=$2", one.User, two.Project)
	call(two.Project, "GET", "", "", 403, nil)
}
