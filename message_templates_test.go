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

func testMessageDraft() result {
	return result{"name": "order_ready", "language": "zh_CN", "category": "utility", "provider": "Test provider", "space_id": "12345", "account": "desk-one", "phone": "+12025550100", "tags": []string{"订单", "通知"}, "header_type": "text", "header": "订单更新", "body": "您好 {{1}}，订单 {{2}} 已发货。", "examples": []string{"小李", "A10"}, "footer": "谢谢", "button_type": "cta", "buttons": []result{{"kind": "url", "text": "查看订单", "value": "https://shop.example.invalid/order"}}}
}

func TestMessageTemplateDraftLifecycle(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.messageTemplateRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	for _, u := range []apiTester{owner, agent} {
		u.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	base := "/api/projects/" + me.Projects[0].ID
	root := base + "/message-templates"
	other := "/api/projects/" + me.Projects[1].ID + "/message-templates"
	agent.request("GET", root, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", base+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", root, nil, nil, 403)
	draft := testMessageDraft()
	payload := result{"request_id": newID(), "template": draft}
	agent.request("POST", root, payload, nil, 403)
	var first, second struct{ ID string }
	owner.request("POST", root, payload, &first, 200)
	owner.request("POST", root, payload, &second, 200)
	if first.ID == "" || first.ID != second.ID {
		t.Fatal("create replay was not idempotent")
	}
	var list struct {
		Items []struct {
			ID, Status, Author string
			Template           struct{ Body string }
		}
		Total int
	}
	owner.request("GET", root+"?status=draft&provider=TEST&space_id=12345&account=desk&q=订单", nil, &list, 200)
	if list.Total != 1 || len(list.Items) != 1 || list.Items[0].Status != "draft" || list.Items[0].Template.Body != draft["body"] || list.Items[0].Author == "" {
		t.Fatal("draft or filters incorrect")
	}
	owner.request("GET", other, nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("cross project read")
	}
	owner.request("GET", root+"?status=approved", nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("fabricated approval")
	}
	draft["name"] = "another"
	owner.request("POST", root, payload, nil, 409)
	payload["request_id"] = newID()
	owner.request("POST", root, payload, &second, 200)
	edit := result{"version": 1, "template": draft}
	owner.request("PATCH", other+"/"+second.ID, edit, nil, 409)
	agent.request("PATCH", root+"/"+second.ID, edit, nil, 403)
	owner.request("PATCH", root+"/"+second.ID, edit, nil, 200)
	owner.request("PATCH", root+"/"+second.ID, edit, nil, 409)
	items := []result{{"id": first.ID, "version": 1}, {"id": second.ID, "version": 1}}
	remove := result{"items": items}
	owner.request("DELETE", root, remove, nil, 409)
	owner.request("GET", root, nil, &list, 200)
	if list.Total != 2 {
		t.Fatal("partial batch deletion")
	}
	items[1]["version"] = 2
	agent.request("DELETE", root, remove, nil, 403)
	owner.request("DELETE", root, remove, nil, 200)
	owner.request("POST", root, payload, nil, 409)
	owner.request("GET", root, nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("retired key recreated a template")
	}
	var n int
	if err := a.db.QueryRow("SELECT (SELECT count(*) FROM broadcast_templates)+(SELECT count(*) FROM chat_messages)").Scan(&n); err != nil || n != 0 {
		t.Fatal("message draft escaped into another module")
	}
}

func TestMessageTemplateValidation(t *testing.T) {
	bad := []result{
		{"name": "UPPER CASE"}, {"name": "order-1"}, {"language": "中文/EN"}, {"category": "arbitrary"},
		{"body": strings.Repeat("字", 1025)}, {"footer": strings.Repeat("x", 61)}, {"body": "Message\n {{1}} {{2}} "},
		{"body": "Hi {{2}}"}, {"body": "Hi {{0}}"}, {"body": "Hi {{name}}"}, {"body": "Hi {{1}"}, {"examples": []string{"one"}},
		{"examples": []string{"one", " "}}, {"header_type": "image"}, {"button_type": "none"},
		{"buttons": []result{{"kind": "url", "text": "Link", "value": "javascript:alert(1)"}}},
		{"buttons": []result{{"kind": "url", "text": "Link", "value": "https://name:pass@host.invalid"}}},
	}
	for i, change := range bad {
		draft := testMessageDraft()
		for k, v := range change {
			draft[k] = v
		}
		raw, _ := json.Marshal(draft)
		var value messageDraft
		if err := json.Unmarshal(raw, &value); err != nil {
			t.Fatal(err)
		}
		if value.validate() == nil {
			t.Fatalf("accepted invalid draft %d", i)
		}
	}
	var valid messageDraft
	raw, _ := json.Marshal(result{"name": "demo", "body": strings.Repeat("字", 1024), "language": "en", "category": "marketing", "header_type": "none", "footer": strings.Repeat("字", 60), "button_type": "quick_reply", "buttons": []result{{"kind": "reply", "text": "Yes"}}})
	if json.Unmarshal(raw, &valid) != nil || valid.validate() != nil {
		t.Fatal("valid local-only draft rejected")
	}
}

func TestMessageTemplateConcurrentUpdateAndStatus(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	draft := testMessageDraft()
	call := func(method, id string, in result) (any, error) {
		raw, _ := json.Marshal(in)
		r := httptest.NewRequest(method, "/", bytes.NewReader(raw))
		r.SetPathValue("id", id)
		return a.writeMessageTemplate(r, s)
	}
	for _, key := range []string{"status", "remote_id"} {
		d := testMessageDraft()
		d[key] = "approved"
		if _, err := call("POST", "", result{"template": d, "request_id": newID()}); err == nil {
			t.Fatal("accepted provider state from browser")
		}
	}
	out, err := call("POST", "", result{"template": draft, "request_id": newID()})
	if err != nil {
		t.Fatal(err)
	}
	id := out.(result)["id"].(string)
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 6 {
		wg.Go(func() {
			_, err := call("PATCH", id, result{"template": draft, "version": 1})
			if err == nil {
				wins.Add(1)
			} else if p, ok := err.(*requestError); !ok || p.Status != 409 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("lost concurrent update")
	}
	if _, err = a.db.Exec("UPDATE message_templates SET status='pending',remote_id='test-only' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if _, err = call("PATCH", id, result{"template": draft, "version": 2}); err == nil {
		t.Fatal("submitted template edited")
	}
	if _, err = call("DELETE", "", result{"items": []result{{"id": id, "version": 2}}}); err == nil {
		t.Fatal("submitted template deleted")
	}
	if _, err = a.db.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", s.Project, s.User); err != nil {
		t.Fatal(err)
	}
	if _, err = call("POST", "", result{"template": draft, "request_id": newID()}); err == nil {
		t.Fatal("stale owner wrote template")
	}
}
