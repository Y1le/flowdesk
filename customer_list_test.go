package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type customerPage struct {
	Items   []result
	Total   int
	Export  bool
	Options struct{ Groups, Sources, Accounts []result }
}

func customerHTTP(t *testing.T, a *App, s Scope) func(string, string, any, int) customerPage {
	t.Helper()
	token := newID() + newID()
	_, err := a.db.Exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token), s.User)
	chatMust(t, err)
	handler := a.handler(nil)
	return func(method, path string, body any, status int) customerPage {
		t.Helper()
		payload, err := json.Marshal(body)
		chatMust(t, err)
		req := httptest.NewRequest(method, "/api/projects/"+s.Project+"/customers"+path, strings.NewReader(string(payload)))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s got %d, want %d %s", method, path, w.Code, status, w.Body.String())
		}
		var out customerPage
		chatMust(t, json.Unmarshal(w.Body.Bytes(), &out))
		if strings.Contains(w.Body.String(), "secret_ref") || strings.Contains(w.Body.String(), "DO_NOT_SHARE") {
			t.Fatalf("private information in response %s", w.Body.String())
		}
		return out
	}
}

func TestCustomerListScopeFiltersAndExport(t *testing.T) {
	w, owner, agent, mock, id := waSetup(t)
	a := w.App
	siteKey, token := testChatVisitor(t, a, owner)
	_, err := a.widgetPost(chatReq("", siteKey, token, `{"client_id":"test","body":"Question"}`))
	chatMust(t, err)
	c := testChatRows(t, a, owner)[0]
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"reply","kind":"outgoing","body":"Answer"}`), owner)
	chatMust(t, err)
	_, err = a.staffPost(chatReq(c.ID, "", "", `{"client_id":"note","kind":"note","body":"DO_NOT_SHARE"}`), owner)
	chatMust(t, err)
	mock.event.Account = "second"
	mock.event.Name = "DO_NOT_SHARE"
	secret := waInbound(t, w)["contact"].(string)
	exec := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	exec(`UPDATE chat_contacts SET note='Call back',tags='{VIP}',created_at='2026-06-01 16:00Z',
 stage_id=(SELECT id FROM lifecycle_stages WHERE project_id=$1 AND sort=1) WHERE project_id=$1`, owner.Project)
	exec(`INSERT INTO customer_fields(project_id,key,name,kind,visible,agent_edit,sdk_write,sort)
 VALUES($1,'city','City','text',true,true,false,1),($1,'phone','Mobile','text',false,false,false,2)`, owner.Project)
	exec(`INSERT INTO customer_field_values(project_id,visitor_id,field_key,value,source)
 SELECT project_id,visitor_id,'phone','"DO_NOT_SHARE"'::jsonb,'agent' FROM chat_contacts WHERE project_id=$1
 UNION ALL SELECT project_id,visitor_id,'city','"Foshan"'::jsonb,'agent' FROM chat_contacts WHERE project_id=$1`, owner.Project)
	exec("UPDATE wa_people SET one_id='A123' WHERE project_id=$1 AND id=$2", owner.Project, id)
	other := testProject(t, a)
	exec("INSERT INTO chat_contacts(project_id,id,name) VALUES ($1,$2,'DO_NOT_SHARE')", other.Project, c.ContactID)
	exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES ($1,$2,$3)", other.Project, c.ID, c.ContactID)
	outsider := other
	outsider.Project = owner.Project
	customerHTTP(t, a, outsider)("GET", "", nil, 403)
	get := customerHTTP(t, a, agent)
	for _, q := range []string{"", "?channel=whatsapp&country=gb&language=en&chat=group&account=account&status=received", "?q=A123", "?q=100000", "?q=Visitor", "?q=Demo"} {
		page := get("GET", q, nil, 200)
		if page.Total != 1 || page.Items[0]["id"] != id || page.Items[0]["reply_at"] == nil || page.Export || len(page.Options.Accounts) != 1 {
			t.Fatalf("wrong channel access %s %+v", q, page)
		}
	}
	get("POST", "/export", result{}, 403)
	get("POST", "/batch", result{"action": "delete", "keys": []string{"channel:" + id}}, 403)
	get("POST", "/groups", result{}, 403)
	get("GET", "?deleted=1", nil, 403)
	exec("INSERT INTO project_roles(project_id,id,name,export_contacts) VALUES($1,'r','Export',true)", owner.Project)
	exec("INSERT INTO project_role_assignments(project_id,user_id,role_id) VALUES($1,$2,'r')", owner.Project, agent.User)
	get("POST", "/export", result{"keys": []string{"channel:" + secret}}, 409)
	get("POST", "/export", result{"keys": []string{"website:" + c.ContactID}}, 409)
	page := get("POST", "/export", result{}, 200)
	if page.Total != 1 || page.Items[0]["id"] != id {
		t.Fatalf("export leaked %+v", page)
	}
	grantTestWebsite(t, a, owner.Project, agent.User)
	page = get("GET", "?q=call&city=foshan&member="+owner.User+"&chat=direct&tag=VIP&from=2026-06-02&to=2026-06-02", nil, 200)
	if !page.Export || page.Total != 1 || page.Items[0]["key"] != "website:"+c.ContactID || page.Items[0]["stage_en"] != "New customer" || page.Items[0]["last_at"] == page.Items[0]["reply_at"] {
		t.Fatalf("wrong profile %+v", page)
	}
	for _, q := range []string{"?q=Mina", "?q=example.org", "?q=VIP", "?q=Answer", "?stage=" + page.Items[0]["stage_id"].(string), "?date=reply&channel=website&from=2000-01-01"} {
		if p := get("GET", q, nil, 200); p.Total != 1 || p.Items[0]["id"] != c.ContactID {
			t.Fatalf("filter %s %+v", q, p)
		}
	}
	for _, q := range []string{"?q=DO_NOT_SHARE", "?account=second", "?channel=website&to=2026-06-01"} {
		if p := get("GET", q, nil, 200); p.Total != 0 {
			t.Fatalf("wrong match %s %+v", q, p)
		}
	}
	first := get("GET", "?size=1", nil, 200)
	second := get("GET", "?size=1&page=2", nil, 200)
	if first.Total != 2 || len(first.Items) != 1 || len(second.Items) != 1 || first.Items[0]["id"] == second.Items[0]["id"] {
		t.Fatal("pagination")
	}
	page = get("POST", "/export?channel=website", result{}, 200)
	if page.Total != 1 || page.Items[0]["id"] != c.ContactID {
		t.Fatal("filtered export")
	}
	for _, q := range []string{"?size=0", "?page=-1", "?size=101", "?from=2026-02-30", "?from=2026-01-01&to=2025-01-01", "?date=bad", "?chat=invalid"} {
		get("GET", q, nil, 400)
	}
	exec("UPDATE channel_accounts SET status='revoked' WHERE project_id=$1", owner.Project)
	if p := get("GET", "", nil, 200); p.Total != 1 || p.Items[0]["id"] != c.ContactID {
		t.Fatal("revoked account visible")
	}
	exec("DELETE FROM website_bindings WHERE project_id=$1", owner.Project)
	get("GET", "", nil, 403)
	get("POST", "/export", result{}, 403)
}

func TestCustomerListDeleteRestoreAndGroups(t *testing.T) {
	w, owner, agent, mock, id := waSetup(t)
	a := w.App
	get := customerHTTP(t, a, owner)
	siteKey, token := testChatVisitor(t, a, owner)
	_, err := a.widgetPost(chatReq("", siteKey, token, `{"client_id":"a","body":"History"}`))
	chatMust(t, err)
	c := testChatRows(t, a, owner)[0]
	mock.event.Account = "second"
	waInbound(t, w)
	get("POST", "/groups", result{"action": "create", "name": "Priority"}, 200)
	get("POST", "/groups", result{"action": "create", "name": "priority"}, 409)
	page := get("GET", "", nil, 200)
	if len(page.Options.Sources) != 2 || len(page.Options.Groups) != 1 {
		t.Fatalf("group options %+v", page.Options)
	}
	group := page.Options.Groups[0]["id"].(string)
	get("POST", "/groups", result{"action": "assign", "id": group, "source_group": "Demo", "account_id": "account"}, 200)
	get("POST", "/groups", result{"action": "assign", "id": group, "source_group": "Unknown", "account_id": "account"}, 409)
	get("POST", "/groups", result{"action": "rename", "id": group, "version": 1, "name": "Returning"}, 200)
	get("POST", "/groups", result{"action": "rename", "id": group, "version": 1, "name": "Wrong"}, 409)
	page = get("GET", "?group="+group, nil, 200)
	if page.Total != 1 || page.Items[0]["id"] != id || page.Items[0]["group_name"] != "Returning" {
		t.Fatalf("group mismatch %+v", page)
	}
	if get("GET", "?group=none", nil, 200).Total != 1 {
		t.Fatal("other account group changed")
	}
	other := testProject(t, a)
	customerHTTP(t, a, other)("POST", "/groups", result{"action": "delete", "id": group, "version": 2}, 409)
	keys := []string{"channel:" + id, "website:" + c.ContactID}
	batch := result{"action": "delete", "keys": keys}
	get("POST", "/batch", result{"action": "delete", "keys": []string{keys[0], keys[0]}}, 409)
	get("POST", "/batch", result{"action": "delete", "keys": []string{keys[0], "website:missing"}}, 409)
	customerHTTP(t, a, other)("POST", "/batch", batch, 409)
	if get("GET", "", nil, 200).Total != 3 {
		t.Fatal("partial batch persisted")
	}
	get("POST", "/batch", batch, 200)
	get("POST", "/batch", batch, 409)
	if get("GET", "", nil, 200).Total != 1 || get("GET", "?deleted=1", nil, 200).Total != 2 {
		t.Fatal("wrong recycle bin")
	}
	if get("POST", "/export", result{}, 200).Total != 1 {
		t.Fatal("deleted rows in normal export")
	}
	if p := customerHTTP(t, a, agent)("GET", "", nil, 200); p.Total != 0 || len(p.Options.Groups) > 0 {
		t.Fatal("deleted data leaked")
	}
	if chats := testChatRows(t, a, owner); len(chats) != 1 || chats[0].LastMessage != "History" {
		t.Fatal("chat history lost")
	}
	if _, err = w.history(waRequest(id, ""), owner); err != nil {
		t.Fatal(err)
	}
	report, err := a.customerReport(httptest.NewRequest("GET", "/", nil), owner)
	chatMust(t, err)
	var summary struct{ Count int }
	chatMust(t, json.Unmarshal(report.(result)["report"].(json.RawMessage), &summary))
	if summary.Count != 1 {
		t.Fatal("reports lost the deleted customer")
	}
	batch["action"] = "restore"
	customerHTTP(t, a, agent)("POST", "/batch", batch, 403)
	get("POST", "/batch", batch, 200)
	if get("GET", "?deleted=1", nil, 200).Total != 0 || get("GET", "?group="+group, nil, 200).Total != 1 || get("GET", "", nil, 200).Total != 3 {
		t.Fatal("restore failed")
	}
	get("POST", "/groups", result{"action": "delete", "id": group, "version": 2}, 200)
	if get("GET", "?group=none", nil, 200).Total != 2 {
		t.Fatal("group removal damaged provider data")
	}
	var events int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM audit WHERE project_id=$1 AND action IN ('customer.restore','customer.delete','customer.export','customer.group.assign','customer.group.create','customer.group.rename','customer.group.delete')", owner.Project).Scan(&events))
	if events != 7 {
		t.Fatalf("wrong audit count %d", events)
	}
}
