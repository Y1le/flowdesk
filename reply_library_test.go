package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func replyClients(t *testing.T) (*App, apiTester, apiTester, string, string) {
	t.Helper()
	a := testApp(t)
	here, other := testProject(t, a), testProject(t, a)
	_, err := a.db.Exec(`INSERT INTO members VALUES ($1,$2,'agent'), ($3,$4,'owner')`, here.Project, other.User, other.Project, here.User)
	chatMust(t, err)
	server := httptest.NewServer(a.handler(http.NotFoundHandler()))
	t.Cleanup(server.Close)
	login := func(user string) apiTester {
		client := newAPITester(t, server.URL)
		u, err := url.Parse(server.URL)
		chatMust(t, err)
		token := newID() + newID()
		_, err = a.db.Exec(`INSERT INTO auth_sessions VALUES ($1,$2,now()+interval '1 hour')`, sum(token), user)
		chatMust(t, err)
		client.client.Jar.SetCookies(u, []*http.Cookie{{Name: "desk_session", Value: token}})
		return client
	}
	return a, login(here.User), login(other.User), here.Project, other.Project
}

func TestReplyLibraries(t *testing.T) {
	a, owner, agent, project, other := replyClients(t)
	root := "/api/projects/" + project + "/replies"
	foreign := "/api/projects/" + other + "/replies"
	var libraries []struct{ ID, Name string }
	agent.request("GET", root+"/libraries", nil, &libraries, 200)
	if len(libraries) != 1 || libraries[0].ID != "default" || libraries[0].Name != "默认话术库" {
		t.Fatalf("default library %v", libraries)
	}
	var library struct{ ID string }
	agent.request("POST", root+"/libraries", result{"name": "sales"}, nil, 403)
	owner.request("POST", root+"/libraries", result{"name": "\n"}, nil, 400)
	owner.request("POST", root+"/libraries", result{"name": " Sales "}, &library, 200)
	owner.request("POST", root+"/libraries", result{"name": "sales"}, nil, 409)
	agent.request("GET", root+"/libraries", nil, &libraries, 200)
	if len(libraries) != 2 || libraries[1].ID != library.ID || libraries[1].Name != "Sales" {
		t.Fatalf("saved library %v", libraries)
	}
	var saved struct{ ID string }
	owner.request("POST", root, result{"title": "Welcome", "body": "Default"}, nil, 200)
	input := result{"title": "Welcome", "body": "In sales", "library_id": library.ID}
	owner.request("POST", foreign, input, nil, 404)
	owner.request("POST", root, input, &saved, 200)
	owner.request("POST", root, input, nil, 409)
	owner.request("PUT", root+"/"+saved.ID, result{"version": 1, "title": "Welcome", "body": "New sales"}, nil, 200)
	var rows []struct {
		Body    string
		Library string `json:"library_id"`
		Version int
	}
	agent.request("GET", root+"?library_id="+library.ID, nil, &rows, 200)
	if len(rows) != 1 || rows[0].Body != "New sales" || rows[0].Library != library.ID || rows[0].Version != 2 {
		t.Fatalf("filtered replies %v", rows)
	}
	agent.request("GET", root, nil, &rows, 200)
	if len(rows) != 2 {
		t.Fatalf("chat draft picker missing replies %v", rows)
	}
	var count int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action='reply.library.create' AND detail=$2", project, library.ID).Scan(&count))
	if count != 1 {
		t.Fatal("missing library audit")
	}
}

func TestReplyTransfer(t *testing.T) {
	a, owner, agent, project, other := replyClients(t)
	root := "/api/projects/" + project + "/replies"
	var library struct{ ID string }
	owner.request("POST", root+"/libraries", result{"name": "Support"}, &library, 200)
	path := root + "/libraries/" + library.ID + "/"
	foreign := "/api/projects/" + other + "/replies/libraries/" + library.ID + "/"
	csv := result{"csv": "\uFEFF话术标题,话术内容,分类\r\nWelcome,\"Hello,\nfriend\",Greeting\r\n=1+2,@answer,+extra\r\n"}
	for _, action := range []string{"import", "export", "sync", "ai-import"} {
		agent.request("POST", path+action, csv, nil, 403)
		owner.request("POST", foreign+action, csv, nil, 404)
	}
	owner.request("POST", path+"ai-import", result{"text": "untrusted"}, nil, 503)
	owner.request("POST", path+"import", result{"csv": "title,body,category\nFirst,Valid,\nBad,,\n"}, nil, 400)
	owner.request("POST", path+"import", result{"csv": "title,body,category\nFirst,Valid,\nFIRST,Other,\n"}, nil, 409)
	var rows []cannedReply
	agent.request("GET", root, nil, &rows, 200)
	if len(rows) != 0 {
		t.Fatal("rejected imports left new replies")
	}
	var count struct{ Count int }
	owner.request("POST", path+"import", csv, &count, 200)
	if count.Count != 2 {
		t.Fatalf("import count %d", count.Count)
	}
	owner.request("POST", path+"import", csv, nil, 409)
	owner.request("POST", root, result{"title": "Other", "body": "Private"}, nil, 200)
	var transfer struct{ CSV string }
	owner.request("POST", path+"export", result{}, &transfer, 200)
	if !strings.Contains(transfer.CSV, "Welcome,\"Hello,\nfriend\",Greeting") || !strings.Contains(transfer.CSV, "'=1+2,'@answer,'+extra") || strings.Contains(transfer.CSV, "Private") {
		t.Fatalf("bad CSV %q", transfer.CSV)
	}
	owner.request("POST", root+"/libraries/default/import", result{"csv": transfer.CSV}, nil, 200)
	agent.request("GET", root+"?library_id=default", nil, &rows, 200)
	restored := false
	for _, row := range rows {
		if row.Title == "=1+2" && row.Body == "@answer" && row.Category == "+extra" {
			restored = true
		}
	}
	if len(rows) != 3 || !restored {
		t.Fatalf("reimport %v", rows)
	}
	var logs int
	chatMust(t, a.db.QueryRow(`SELECT count(*) FROM audit WHERE project_id=$1 AND action IN ('reply.import','reply.export') AND detail=$2`, project, library.ID).Scan(&logs))
	if logs != 2 {
		t.Fatalf("unexpected transfer audits %d", logs)
	}
}

func TestReplySync(t *testing.T) {
	a, owner, agent, project, _ := replyClients(t)
	root := "/api/projects/" + project
	path := root + "/replies/libraries/default/sync"
	var row cannedReply
	owner.request("POST", root+"/replies", result{"title": "Title", "body": "Initial"}, &row, 200)
	owner.request("POST", root+"/knowledge", result{"title": "Title", "library": "默认话术库", "kind": "faq", "body": "Separate", "enabled": true}, nil, 200)
	owner.request("POST", path, result{}, nil, 200)
	owner.request("POST", path, result{}, nil, 200)
	var page struct {
		Items []struct {
			ID, Title, Library, Body, Kind string
			Version                        int
		}
		Total int
	}
	owner.request("GET", root+"/knowledge?status=disabled", nil, &page, 200)
	if page.Total != 1 || page.Items[0].Body != "Initial" || page.Items[0].Version != 1 || page.Items[0].Kind != "faq" || page.Items[0].Library != "默认话术库" {
		t.Fatalf("first sync %v", page)
	}
	id := page.Items[0].ID
	entry := root + "/knowledge/" + id
	owner.request("PUT", entry, result{"title": "Title", "library": "默认话术库", "kind": "faq", "body": "Initial", "enabled": true, "version": 1}, nil, 200)
	reply := root + "/replies/" + row.ID
	owner.request("PUT", reply, result{"title": "Updated", "body": "Second", "version": 1}, nil, 200)
	owner.request("POST", path, result{}, nil, 200)
	agent.request("GET", root+"/knowledge?q=Second", nil, &page, 200)
	if page.Total != 1 || page.Items[0].ID != id || page.Items[0].Version != 3 || page.Items[0].Title != "Updated" {
		t.Fatalf("second sync %v", page)
	}
	owner.request("PUT", entry, result{"title": "Edited", "library": "默认话术库", "kind": "faq", "body": "Manual", "enabled": true, "version": 3}, nil, 200)
	owner.request("PUT", reply, result{"title": "Updated", "body": "Third", "version": 2}, nil, 200)
	owner.request("POST", path, result{}, nil, 409)
	var history []struct{ Body string }
	owner.request("GET", entry+"/versions", nil, &history, 200)
	if len(history) != 4 || history[0].Body != "Manual" || history[1].Body != "Second" {
		t.Fatalf("manual edit overwritten %v", history)
	}
	agent.request("GET", root+"/knowledge?q=Separate", nil, &page, 200)
	if page.Total != 1 || page.Items[0].Version != 1 {
		t.Fatal("unrelated entry overwritten")
	}
	owner.request("DELETE", reply, result{"version": 3}, nil, 200)
	agent.request("GET", root+"/knowledge?q=Manual", nil, &page, 200)
	if page.Total != 1 || page.Items[0].ID != id {
		t.Fatal("deleting reply removed knowledge entry")
	}
	var logs int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action='reply.sync'", project).Scan(&logs))
	if logs != 3 {
		t.Fatalf("unexpected sync audits %d", logs)
	}
}
