package main

import (
	"net/http/httptest"
	"testing"
)

func grantTestWebsite(t *testing.T, a *App, project string, users ...string) {
	t.Helper()
	for _, user := range users {
		_, e := a.db.Exec("INSERT INTO website_bindings(project_id,user_id) VALUES($1,$2)", project, user)
		chatMust(t, e)
	}
}

func TestWebsiteProjectAccess(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	srv := httptest.NewServer(a.handler(nil))
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	owner.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	agent.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var admin, user testIdentity
	owner.request("GET", "/api/me", nil, &admin, 200)
	agent.request("GET", "/api/me", nil, &user, 200)
	project := admin.Projects[0].ID
	s := Scope{project, admin.User.ID, "owner"}
	prefix := "/api/projects/" + project
	var invite struct{ Token string }
	owner.request("POST", prefix+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	key, token := testChatVisitor(t, a, s)
	_, e := a.widgetPost(chatReq("", key, token, `{"client_id":"q","body":"restricted"}`))
	chatMust(t, e)
	thread := testChatRows(t, a, s)[0]
	check := func(access bool) {
		t.Helper()
		var me struct {
			Projects []struct {
				ID     string
				Access bool   `json:"website_access"`
				Key    string `json:"widget_key"`
			}
		}
		agent.request("GET", "/api/me", nil, &me, 200)
		seen := false
		for _, p := range me.Projects {
			if p.ID == project {
				seen = true
				if p.Access != access || !access && p.Key != "" {
					t.Fatal("wrong channel rights in identity")
				}
			}
		}
		if !seen {
			t.Fatal("missing project")
		}
		if access {
			var chats []chatSummary
			agent.request("GET", prefix+"/conversations", nil, &chats, 200)
			if len(chats) != 1 || chats[0].ID != thread.ID {
				t.Fatal("missing unassigned thread")
			}
			agent.request("GET", prefix+"/conversations/"+thread.ID+"/messages", nil, nil, 200)
			return
		}
		for _, path := range []string{"/conversations", "/conversations/" + thread.ID + "/messages", "/contacts/" + thread.ContactID + "/fields", "/sessions", "/schedule/due", "/tags", "/reports", "/orders", "/tickets", "/quality", "/views", "/binding-targets"} {
			agent.request("GET", prefix+path, nil, nil, 403)
		}
		agent.request("POST", prefix+"/conversations/"+thread.ID+"/action", result{"action": "claim", "version": thread.Version}, nil, 403)
		agent.request("GET", prefix+"/members", nil, nil, 200)
		owner.request("GET", prefix+"/conversations", nil, nil, 200)
	}
	check(false)
	grantTestWebsite(t, a, project, user.User.ID)
	check(true)
	chatDo(t, a, s, thread.ID, "claim", thread.Version)
	check(true)
	_, e = a.db.Exec("DELETE FROM website_bindings WHERE project_id=$1 AND user_id=$2", project, user.User.ID)
	chatMust(t, e)
	check(false)
}
