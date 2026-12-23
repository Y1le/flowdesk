package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestKnowledgeQuestionGroupingReviewAndExport(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	a.knowledgeRoutes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	for _, client := range []apiTester{owner, agent} {
		client.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	p := "/api/projects/" + me.Projects[0].ID
	kb := p + "/knowledge"
	q := kb + "/questions"
	other := "/api/projects/" + me.Projects[1].ID + "/knowledge/questions"
	var invite struct{ Token string }
	owner.request("POST", p+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	type group struct {
		ID, Body, Response, Status string
		Occurrences, Version       int
		Discovered                 string `json:"discovered_at"`
		Attention, Consensus       bool
		Candidates                 []struct {
			Body  string
			Votes int
		}
	}
	list := func(client apiTester, url string, want int) []group {
		t.Helper()
		var data struct {
			Total int
			Items []group
		}
		client.request("GET", url, nil, &data, 200)
		if data.Total != want {
			t.Fatalf("%s got %d, want %d", url, data.Total, want)
		}
		return data.Items
	}
	suggestion := result{"title": "Shipping?", "library": "FAQ", "body": "by Friday"}
	owner.request("POST", q, suggestion, nil, 200)
	owner.request("POST", q, suggestion, nil, 200)
	if list(owner, q, 1)[0].Consensus {
		t.Fatal("duplicate author should not form consensus")
	}
	suggestion["title"] = "SHIPPING?"
	agent.request("POST", q, suggestion, nil, 200)
	suggestion["body"] = "private old answer"
	owner.request("POST", q, suggestion, nil, 200)
	suggestion["body"] = "by Friday"
	owner.request("POST", q, suggestion, nil, 200)
	g := list(owner, q+"?flag=consensus&q=private+shipping", 1)[0]
	if g.Occurrences != 5 || len(g.Candidates) != 2 || g.Candidates[0].Votes != 2 || !g.Consensus || !g.Attention || g.Body != "by Friday" || g.Discovered == "" {
		t.Fatalf("unexpected candidates: %+v", g)
	}
	if own := list(agent, q, 1)[0]; own.Occurrences != 1 || len(own.Candidates) != 1 || own.Consensus {
		t.Fatal("member saw other submissions")
	}
	list(agent, q+"?q=private", 0)
	suggestion["library"] = "other"
	owner.request("POST", q, suggestion, nil, 200)
	another := list(owner, q+"?library=other", 1)[0]
	list(owner, q, 2)
	list(owner, other, 0)
	accept := result{"id": g.ID, "version": 1, "occurrences": g.Occurrences, "decision": "approve", "body": "confirmed tomorrow"}
	reject := result{"id": another.ID, "version": 1, "occurrences": 1, "decision": "reject", "body": "wrong library"}
	batch := result{"items": []result{accept, reject}}
	agent.request("POST", q+"/review", batch, nil, 403)
	owner.request("POST", other+"/review", batch, nil, 409)
	owner.request("POST", q+"/review", result{"items": []result{accept, accept}}, nil, 400)
	owner.request("POST", q, suggestion, nil, 200)
	owner.request("POST", q+"/review", batch, nil, 409)
	list(owner, kb, 0)
	list(owner, q, 2)
	reject["occurrences"] = 2
	owner.request("POST", q+"/review", batch, nil, 200)
	owner.request("POST", q+"/review", batch, nil, 409)
	list(owner, q, 0)
	list(owner, q+"?status=all", 2)
	list(owner, q+"?status=rejected", 1)
	approved := list(agent, q+"?status=approved&q=tomorrow", 1)[0]
	if approved.Response != "confirmed tomorrow" || approved.Occurrences != 1 || len(approved.Candidates) != 1 {
		t.Fatalf("approved history: %+v", approved)
	}
	if list(owner, q+"?status=approved", 1)[0].Discovered != g.Discovered {
		t.Fatal("approval changed discovery time")
	}
	list(owner, kb+"?q=tomorrow", 1)
	list(owner, kb+"?q=Friday", 0)
	owner.request("POST", other, result{"title": "tenant-secret", "library": "FAQ"}, nil, 200)
	for i := range 22 {
		owner.request("POST", q, result{"title": fmt.Sprintf("=SUM(%d)", i), "body": "@answer", "library": "FAQ"}, nil, 200)
	}
	if len(list(owner, q+"?page=2", 22)) != 2 {
		t.Fatal("wrong page size")
	}
	agent.request("GET", q+"/export", nil, nil, 403)
	res, err := owner.client.Get(srv.URL + q + "/export?lang=en&page=2&q=never&status=rejected")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	records, err := csv.NewReader(res.Body).ReadAll()
	if err != nil || len(records) != 23 || !strings.Contains(records[0][0], "Customer question") {
		t.Fatalf("export: %d rows, %v", len(records), err)
	}
	for _, record := range records[1:] {
		if !strings.HasPrefix(record[0], "'=SUM(") || record[3] != "'@answer" {
			t.Fatalf("unexpected CSV field: %v", record)
		}
	}
}

func TestKnowledgeStaffAndHandoffFilters(t *testing.T) {
	f := newBotFixture(t)
	f.a.knowledgeRoutes(f.mux)
	q := "/knowledge/questions"
	item := result{"title": "Ship", "library": "hidden", "staff_id": "staff", "body": "tomorrow"}
	f.req("POST", q, item, 400)
	item["library"] = "sales"
	f.req("POST", q, item, 200)
	item["staff_id"] = ""
	f.req("POST", q, item, 200)
	f.exec(`INSERT INTO bot_settings(project_id,owner_id,version,mode,candidates,staff_id,staff_version,ai_version,quote,price,rate,cap)
 VALUES($1,$2,1,'suggest',1,'staff',1,1,'fixture',1,'fixture',1)`, f.owner.Project, f.owner.User)
	f.receive("shipping", "ship")
	f.exec("UPDATE bot_jobs SET status='handoff' WHERE project_id=$1", f.owner.Project)
	data := f.req("GET", q+"?staff_id=staff&flag=handoff", nil, 200)
	if data["total"] != float64(1) {
		t.Fatalf("handoff missing: %v", data)
	}
	row := data["items"].([]any)[0].(map[string]any)
	if row["staff_name"] != "Robin" || row["transfers"] != float64(1) || row["attention"] != true {
		t.Fatalf("wrong staff attribution: %v", row)
	}
	f.req("GET", q+"?size=999", nil, 400)
	f.req("GET", q+"?status=unknown", nil, 400)
	f.req("GET", q+"?flag=unknown", nil, 400)
}
