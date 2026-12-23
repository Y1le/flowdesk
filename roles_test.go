package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestRoleAssignmentAndExport(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.sessionRoutes(m)
	a.roleRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	var one, two testIdentity
	for i, c := range []apiTester{owner, agent} {
		c.request("POST", "/api/auth/sandbox", result{}, nil, 200)
		c.request("GET", "/api/me", nil, []*testIdentity{&one, &two}[i], 200)
	}
	s := Scope{one.Projects[0].ID, one.User.ID, "owner"}
	path := "/api/projects/" + s.Project
	other := "/api/projects/" + one.Projects[1].ID
	root := path + "/roles"
	member := root + "/members/" + two.User.ID
	var invite struct{ Token string }
	owner.request("POST", path+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	key, token := testChatVisitor(t, a, s)
	_, err := a.widgetPost(chatReq("", key, token, `{"client_id":"a","body":"Question"}`))
	chatMust(t, err)
	c := testChatRows(t, a, s)[0]
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"b","kind":"outgoing","body":"Answer"}`), s)
	chatMust(t, err)
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"c","kind":"note","body":"INTERNAL"}`), s)
	chatMust(t, err)
	var sid string
	chatMust(t, a.db.QueryRow("SELECT id FROM chat_sessions WHERE project_id=$1 AND conversation_id=$2", s.Project, c.ID).Scan(&sid))
	contacts := result{"ids": []string{c.ContactID}}
	sessions := result{"ids": []string{sid}}
	contactPath, sessionPath := path+"/contacts/export", path+"/sessions/export"
	perms := func(client apiTester, website, customers, messages bool) {
		t.Helper()
		var got map[string]bool
		client.request("GET", path+"/permissions", nil, &got, 200)
		if got["website_access"] != website || got["export_contacts"] != customers || got["export_sessions"] != messages {
			t.Fatalf("unexpected effective permissions %+v", got)
		}
	}
	perms(owner, true, true, true)
	owner.request("POST", contactPath, contacts, nil, 200)
	owner.request("POST", other+"/contacts/export", contacts, nil, 404)
	owner.request("POST", other+"/sessions/export", sessions, nil, 404)
	agent.request("GET", root, nil, nil, 403)
	agent.request("POST", root, result{}, nil, 403)
	owner.request("POST", root, result{"name": "owner"}, nil, 400)
	owner.request("POST", root, result{"name": "Support", "role": "owner"}, nil, 400)
	owner.request("POST", root, result{"name": "Support", "type": "system"}, nil, 400)
	owner.request("POST", root, result{"name": "Support", "description": strings.Repeat("界", 257)}, nil, 400)
	owner.request("POST", root, result{"name": "Support", "description": " 售后客户导出 ", "export_contacts": true, "export_sessions": false}, nil, 200)
	owner.request("POST", root, result{"name": "support"}, nil, 409)
	var listing struct {
		Roles []struct {
			ID, Type, Description string
			CreatedAt             string `json:"created_at"`
			Version               int
		}
		ProjectCreatedAt string `json:"project_created_at"`
		Members          []struct{ ID string }
	}
	owner.request("GET", root, nil, &listing, 200)
	if len(listing.Roles) != 1 || len(listing.Members) != 2 {
		t.Fatal("missing roles or members")
	}
	role := listing.Roles[0].ID
	created := listing.Roles[0].CreatedAt
	if created == "" || listing.ProjectCreatedAt == "" || listing.Roles[0].Type != "custom" || listing.Roles[0].Description != "售后客户导出" {
		t.Fatalf("missing role details: %+v", listing)
	}
	assignment := result{"role_id": role, "version": 0, "role_version": 1}
	owner.request("PUT", root+"/members/"+s.User, assignment, nil, 403)
	owner.request("PATCH", other+"/roles/"+role, result{"name": "Changed", "version": 1}, nil, 409)
	owner.request("PUT", member, result{"role_id": newID(), "version": 0, "role_version": 1}, nil, 409)
	agent.request("PUT", member, assignment, nil, 403)
	agent.request("POST", contactPath, contacts, nil, 403)
	agent.request("POST", sessionPath, sessions, nil, 403)
	owner.request("PUT", member, assignment, nil, 200)
	owner.request("PUT", member, assignment, nil, 409)
	perms(agent, false, false, false)
	agent.request("POST", contactPath, contacts, nil, 403)
	_, err = a.db.Exec("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", s.Project, two.User.ID)
	chatMust(t, err)
	perms(agent, true, true, false)
	var resultBody json.RawMessage
	agent.request("POST", contactPath, contacts, &resultBody, 200)
	if !strings.Contains(string(resultBody), "Mina") || strings.Contains(string(resultBody), "INTERNAL") {
		t.Fatal("wrong customer details")
	}
	agent.request("POST", contactPath, result{"ids": []string{c.ContactID, c.ContactID}}, nil, 404)
	agent.request("POST", sessionPath, sessions, nil, 403)
	owner.request("PATCH", root+"/"+role, result{"name": "Chat", "version": 1, "export_sessions": true}, nil, 200)
	owner.request("GET", root, nil, &listing, 200)
	if listing.Roles[0].CreatedAt != created || listing.Roles[0].Description != "售后客户导出" {
		t.Fatal("editing permissions lost role metadata")
	}
	perms(agent, true, false, true)
	agent.request("POST", contactPath, contacts, nil, 403)
	agent.request("POST", sessionPath, sessions, &resultBody, 200)
	if !strings.Contains(string(resultBody), "Answer") || !strings.Contains(string(resultBody), "Question") || strings.Contains(string(resultBody), "INTERNAL") {
		t.Fatal("private note or missing public transcript")
	}
	_, err = a.db.Exec("DELETE FROM website_bindings WHERE project_id=$1 AND user_id=$2", s.Project, two.User.ID)
	chatMust(t, err)
	perms(agent, false, false, false)
	agent.request("POST", sessionPath, sessions, nil, 403)
	_, err = a.db.Exec("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", s.Project, two.User.ID)
	chatMust(t, err)
	owner.request("PUT", member, result{"version": 1, "role_id": ""}, nil, 200)
	perms(agent, true, false, false)
	owner.request("PUT", member, result{"version": 2, "role_id": role, "role_version": 1}, nil, 409)
	owner.request("PUT", member, result{"version": 2, "role_id": role, "role_version": 2}, nil, 200)
	owner.request("DELETE", root+"/"+role, result{"version": 1}, nil, 409)
	owner.request("PATCH", root+"/"+role, result{"name": "Chat", "version": 2, "description": "", "export_sessions": true}, nil, 200)
	owner.request("GET", root, nil, &listing, 200)
	if listing.Roles[0].Description != "" {
		t.Fatal("could not clear role description")
	}
	owner.request("DELETE", root+"/"+role, result{"version": 3}, nil, 200)
	perms(agent, true, false, false)
	agent.request("POST", sessionPath, sessions, nil, 403)
	owner.request("DELETE", path+"/members/"+two.User.ID, nil, nil, 200)
	agent.request("GET", path+"/permissions", nil, nil, 403)
	var n int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM project_role_assignments WHERE project_id=$1", s.Project).Scan(&n))
	if n != 0 {
		t.Fatal("membership deletion retained a role assignment")
	}
}

func TestRoleConcurrentWritesAndRevocation(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	write := func(id string, in result) (any, error) {
		b, _ := json.Marshal(in)
		method := "POST"
		if id != "" {
			method = "PATCH"
		}
		req := httptest.NewRequest(method, "/", bytes.NewReader(b))
		req.SetPathValue("role", id)
		return a.writeRole(req, s)
	}
	first, err := write("", result{"name": "QA"})
	chatMust(t, err)
	id := first.(result)["id"].(string)
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 6 {
		wg.Go(func() {
			_, err := write(id, result{"name": "Edit", "version": 1, "export_sessions": true})
			if err == nil {
				wins.Add(1)
			} else if e, ok := err.(*requestError); !ok || e.Status != 409 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("stale role edit succeeded")
	}
	peer := testProject(t, a)
	_, err = a.db.Exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, peer.User)
	chatMust(t, err)
	_, err = a.db.Exec("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", s.Project, peer.User)
	chatMust(t, err)
	wins.Store(0)
	for range 6 {
		wg.Go(func() {
			raw, _ := json.Marshal(result{"version": 0, "role_id": id, "role_version": 2})
			req := httptest.NewRequest("PUT", "/", bytes.NewReader(raw))
			req.SetPathValue("member", peer.User)
			_, err := a.assignRole(req, s)
			if err == nil {
				wins.Add(1)
			} else if e, ok := err.(*requestError); !ok || e.Status != 409 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("stale assignment accepted")
	}
	agent := Scope{s.Project, peer.User, "agent"}
	rights, err := a.permissions(httptest.NewRequest("GET", "/", nil), agent)
	chatMust(t, err)
	if !rights.(projectExportRights).Sessions || rights.(projectExportRights).Contacts {
		t.Fatal("role assignment leaked permissions")
	}
	_, err = a.db.Exec("UPDATE members SET role='owner' WHERE project_id=$1 AND user_id=$2", s.Project, peer.User)
	chatMust(t, err)
	_, err = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, peer.User)
	chatMust(t, err)
	rights, err = a.permissions(httptest.NewRequest("GET", "/", nil), agent)
	chatMust(t, err)
	if rights.(projectExportRights).Sessions {
		t.Fatal("old role revived after demotion")
	}
	_, err = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	chatMust(t, err)
	_, err = write(id, result{"name": "Escalate", "version": 2})
	chatStatus(t, err, 403)
}
