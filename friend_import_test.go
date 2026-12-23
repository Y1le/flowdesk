package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type friendFixture struct {
	account HostedAccount
	result  friendReceipt
}

func (f friendFixture) AuthorizedWhatsApp(context.Context, string) (HostedAccount, error) {
	return f.account, nil
}
func (f friendFixture) LookupFriend(context.Context, HostedAccount, string) (friendReceipt, error) {
	return f.result, nil
}

func TestFriendImport(t *testing.T) {
	a := testApp(t)
	one, two := testProject(t, a), testProject(t, a)
	m := http.NewServeMux()
	a.friendImportRoutes(m)
	ctx := t.Context()
	token := map[string]string{}
	for _, s := range []Scope{one, two} {
		token[s.User] = newID() + newID()
		_, e := a.db.Exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token[s.User]), s.User)
		chatMust(t, e)
	}
	type response struct {
		ID, Preview, Creator string
		Authorized, Replay   bool
		Rows                 []friendRow
		Total, Exclusions    int
	}
	call := func(s Scope, path string, in result, want int) response {
		t.Helper()
		method := "GET"
		if in != nil {
			method = "POST"
		}
		b, _ := json.Marshal(in)
		r := httptest.NewRequest(method, "/api/projects/"+s.Project+"/friend-imports"+path, bytes.NewReader(b))
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: token[s.User]})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s got %d want %d", method, path, w.Code, want)
		}
		var v response
		if e := json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Error(e)
		}
		return v
	}
	check := func(v response, expected ...string) {
		t.Helper()
		if len(expected) != len(v.Rows) {
			t.Fatalf("got %d rows, expected %d", len(v.Rows), len(expected))
		}
		for i, r := range v.Rows {
			if r.Status != expected[i] {
				t.Fatalf("row %d = %s, want %s", i, r.Status, expected[i])
			}
		}
	}
	const raw = "phone\n+1 (202) 555-0100\n0012025550100\n123\n1,2\n+12025550101\n+12025550102\n+12025550103"
	_, err := a.db.Exec("INSERT INTO members VALUES($1,$2,'agent')", one.Project, two.User)
	chatMust(t, err)
	agent := Scope{one.Project, two.User, "agent"}
	call(agent, "", nil, 403)
	call(agent, "/preview", result{"csv": raw}, 403)
	call(agent, "/exclude", result{"phone": "+12025550100"}, 403)
	call(agent, "", result{}, 403)
	call(Scope{two.Project, one.User, "owner"}, "", nil, 403)
	for _, bad := range []string{"phone\n", "phone,password\n+12025550100,x", "phone\n\"broken", "phone\n" + strings.Repeat("+12025550100\n", 501)} {
		call(one, "/preview", result{"csv": bad}, 400)
	}
	call(one, "/preview", result{"csv": raw, "credentials": "x"}, 400)
	call(one, "/exclude", result{"phone": "0"}, 400)
	preview := func(s Scope, text string) response { return call(s, "/preview", result{"csv": text}, 200) }
	save := func(text string, v response) result {
		return result{"authorized": true, "csv": text, "preview": v.Preview}
	}
	initial := preview(one, raw)
	check(initial, "waiting", "duplicate", "phone", "columns", "waiting", "waiting", "waiting")
	if initial.Rows[0].Phone != "+12025550100" || initial.Rows[0].Line != 2 || call(one, "", nil, 200).Total != 0 {
		t.Fatal("preview or normalization")
	}
	call(one, "", result{"csv": raw, "preview": initial.Preview}, 400)
	call(one, "", result{"csv": raw, "preview": initial.Preview, "authorized": false}, 400)
	call(one, "", result{"csv": raw, "authorized": true}, 400)
	call(two, "", save(raw, initial), 409)
	for range 2 {
		call(one, "/exclude", result{"phone": "0012025550101"}, 200)
	}
	call(one, "", save(raw, initial), 409)
	v := preview(one, raw)
	check(v, "waiting", "duplicate", "phone", "columns", "excluded", "waiting", "waiting")
	ids := make([]string, 5)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() { ids[i] = call(one, "", save(raw, v), 200).ID })
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatal("concurrent replay created multiple batches")
		}
	}
	id := ids[0]
	detail := func() response { return call(one, "/"+id, nil, 200) }
	if d := detail(); d.Creator != "Owner" || !d.Authorized {
		t.Fatal("authorization")
	}
	if d := call(one, "", nil, 200); d.Total != 1 || d.Exclusions != 1 {
		t.Fatal("batch list")
	}
	if d := preview(one, "\uFEFF"+strings.ReplaceAll(raw, "\n", "\r\n")); !d.Replay || d.ID != id {
		t.Fatal("duplicate file")
	}
	call(two, "/"+id, nil, 404)
	call(agent, "/"+id, nil, 403)
	check(preview(two, raw), "waiting", "duplicate", "phone", "columns", "waiting", "waiting", "waiting")
	check(preview(one, "phone\n+12025550100\n+12025550104"), "duplicate", "waiting")
	var audited bool
	chatMust(t, a.db.QueryRow(`SELECT EXISTS(SELECT FROM friend_batches b JOIN audit a ON a.project_id=b.project_id AND a.detail=b.id AND a.actor_id=b.actor_id
 WHERE b.project_id=$1 AND b.id=$2 AND b.actor_id=$3 AND b.created_at<=clock_timestamp() AND b.authorized AND a.action='friend.import')`, one.Project, id, one.User).Scan(&audited))
	if !audited {
		t.Fatal("missing authorization audit")
	}
	target := friendItem{one.Project, id, 2}
	provider := friendFixture{account: HostedAccount{ProjectID: two.Project, ExternalID: "fixture", Channel: "whatsapp"}}
	_, err = a.friendClaim(ctx, target, nil)
	chatStatus(t, err, 409)
	_, err = a.friendClaim(ctx, target, provider)
	chatStatus(t, err, 409)
	provider.account.ProjectID = one.Project
	call(one, "/exclude", result{"phone": "+12025550100"}, 200)
	_, err = a.friendClaim(ctx, target, provider)
	chatStatus(t, err, 409)
	check(detail(), "excluded", "duplicate", "phone", "columns", "excluded", "waiting", "waiting")
	target.Line = 7
	number, err := a.friendClaim(ctx, target, provider)
	chatMust(t, err)
	if number != "+12025550102" {
		t.Fatal("wrong number")
	}
	_, err = a.friendClaim(ctx, target, provider)
	chatStatus(t, err, 409)
	provider.result = friendReceipt{Request: "unrelated", ID: "sample", Added: true}
	chatStatus(t, a.friendReconcile(ctx, target, provider), 409)
	check(detail(), "excluded", "duplicate", "phone", "columns", "excluded", "unknown", "waiting")
	check(preview(one, "phone\n0012025550102"), "duplicate")
	provider.result = friendReceipt{Request: target.request(), ID: "sample", Failure: "permission"}
	chatMust(t, a.friendReconcile(ctx, target, provider))
	target.Line = 8
	_, err = a.friendClaim(ctx, target, provider)
	chatMust(t, err)
	provider.result = friendReceipt{Request: target.request(), ID: "sample2", Added: true}
	chatMust(t, a.friendReconcile(ctx, target, provider))
	check(detail(), "excluded", "duplicate", "phone", "columns", "excluded", "failed", "added")
	var count int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM chat_contacts").Scan(&count))
	if count != 0 {
		t.Fatal("fabricated chat contacts")
	}
}
