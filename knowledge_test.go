package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestKnowledgeSearchVersionsAndPermissions(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.knowledgeRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	var me testIdentity
	for _, u := range []apiTester{owner, agent} {
		u.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	owner.request("GET", "/api/me", nil, &me, 200)
	p := "/api/projects/" + me.Projects[0].ID
	kb := p + "/knowledge"
	other := "/api/projects/" + me.Projects[1].ID + "/knowledge"
	agent.request("GET", kb, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", p+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	doc := result{"title": "配送说明", "body": "明天 发货 Shipping_A 70%", "kind": "document", "library": "After Sales", "enabled": true}
	agent.request("POST", kb, doc, nil, 403)
	owner.request("POST", kb, result{"kind": "document", "body": "missing title"}, nil, 400)
	var created struct{ ID string }
	owner.request("POST", kb, doc, &created, 200)
	entry := kb + "/" + created.ID
	check := func(client apiTester, path string, want int) {
		t.Helper()
		var data struct {
			Items []result
			Total int
		}
		client.request("GET", path, nil, &data, 200)
		if data.Total != want || len(data.Items) != want {
			t.Fatalf("unexpected search total for %s: %d", path, data.Total)
		}
	}
	for _, query := range []string{"明天", "配送+发货", "shIPPing_A", "70%25", "Shipping+明天"} {
		check(agent, kb+"?q="+query, 1)
	}
	check(agent, kb+"?q=shipping_b", 0)
	check(agent, kb+"?q=%25%25", 0)
	check(agent, kb+"?library=Unrelated", 0)
	check(agent, kb+"?library=After+Sales", 1)
	check(owner, other, 0)
	doc["version"] = 1
	doc["body"] = "今天发货"
	owner.request("PUT", other+"/"+created.ID, doc, nil, 409)
	owner.request("PUT", entry, doc, nil, 200)
	owner.request("PUT", entry, doc, nil, 409)
	check(agent, kb+"?q=明天", 0)
	check(agent, kb+"?q=今天", 1)
	agent.request("GET", entry+"/versions", nil, nil, 403)
	var revisions []struct {
		Body    string
		Version int
	}
	owner.request("GET", entry+"/versions", nil, &revisions, 200)
	if len(revisions) != 2 || revisions[1].Body != "明天 发货 Shipping_A 70%" || revisions[0].Version != 2 {
		t.Fatal("missing knowledge revisions")
	}
	doc["version"], doc["enabled"] = 2, false
	owner.request("PUT", entry, doc, nil, 200)
	check(agent, kb, 0)
	check(owner, kb, 0)
	agent.request("GET", kb+"?status=disabled", nil, nil, 403)
	check(owner, kb+"?status=disabled", 1)
	owner.request("DELETE", entry, result{"version": 2}, nil, 409)
	owner.request("DELETE", entry, result{"version": 3}, nil, 200)
	check(owner, kb+"?status=disabled", 0)

	questions := kb + "/questions"
	var q struct{ ID string }
	agent.request("POST", questions, result{"library": "售后", "title": "退换货？", "body": "未审核建议"}, &q, 200)
	review := questions + "/" + q.ID
	check(agent, kb+"?q=退换货", 0)
	check(owner, kb+"?q=未审核建议", 0)
	check(owner, questions, 1)
	decision := result{"version": 1, "decision": "approve", "body": "七天内免费退货"}
	agent.request("POST", review, decision, nil, 403)
	owner.request("POST", other+"/questions/"+q.ID, decision, nil, 409)
	owner.request("POST", review, decision, nil, 200)
	owner.request("POST", review, decision, nil, 409)
	check(agent, kb+"?kind=faq&q=七天", 1)
	check(agent, kb+"?q=未审核建议", 0)
	check(owner, questions, 0)
	check(owner, questions+"?status=approved", 1)
	agent.request("POST", questions, result{"library": "售后", "title": "体验退款", "body": "未通过"}, &q, 200)
	owner.request("POST", questions+"/"+q.ID, result{"version": 1, "decision": "reject", "body": "请核实"}, nil, 200)
	check(owner, questions+"?status=rejected", 1)
	check(owner, kb+"?q=体验退款", 0)
}

func TestKnowledgeConcurrentApproval(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	req := httptest.NewRequest("POST", "/", bytes.NewBufferString(`{"library":"general","title":"Which channel?"}`))
	out, err := a.submitKnowledge(req, s)
	if err != nil {
		t.Fatal(err)
	}
	id := out.(result)["id"].(string)
	var wg sync.WaitGroup
	var wins atomic.Int32
	for range 8 {
		wg.Go(func() {
			raw, _ := json.Marshal(result{"version": 1, "decision": "approve", "body": "website"})
			r := httptest.NewRequest("POST", "/", bytes.NewReader(raw))
			r.SetPathValue("question", id)
			_, err := a.reviewKnowledge(r, s)
			if err == nil {
				wins.Add(1)
			} else if e, ok := err.(*requestError); !ok || e.Status != 409 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var count int
	if err = a.db.QueryRow("SELECT count(*) FROM knowledge_entries WHERE project_id=$1", s.Project).Scan(&count); err != nil || wins.Load() != 1 || count != 1 {
		t.Fatal("approval was not atomic")
	}
	if _, err = a.db.Exec("DELETE FROM members WHERE project_id=$1 AND user_id=$2", s.Project, s.User); err != nil {
		t.Fatal(err)
	}
	if _, err = a.searchKnowledge(httptest.NewRequest("GET", "/", nil), s); err == nil {
		t.Fatal("stale membership could search")
	}
}
