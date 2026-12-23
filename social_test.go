package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

type socialFake struct {
	owner         string
	allowed       atomic.Bool
	calls, checks atomic.Int32
	mu            sync.Mutex
	keys          []string
}

func (f *socialFake) Accounts(_ context.Context, project string) ([]socialAccount, error) {
	if f.allowed.Load() && project == f.owner {
		return []socialAccount{{Project: project, ID: "demo", Name: "Fixture"}}, nil
	}
	return nil, nil
}
func (f *socialFake) Publish(_ context.Context, account socialAccount, key string, p socialPayload) (socialReceipt, error) {
	f.mu.Lock()
	f.keys = append(f.keys, key)
	f.mu.Unlock()
	if account.Project != f.owner || account.ID != "demo" || p.Body != "Hello" || len(p.Files) != 1 || string(p.Files[0].Data) != "abc" {
		return socialReceipt{}, errors.New("invalid context")
	}
	switch f.calls.Add(1) {
	case 1:
		return socialReceipt{State: "rejected"}, nil
	case 2:
		return socialReceipt{}, errors.New("unknown outcome")
	default:
		return socialReceipt{State: "published", RemoteID: "receipt"}, nil
	}
}
func (f *socialFake) Lookup(_ context.Context, account socialAccount, key string) (socialReceipt, error) {
	f.checks.Add(1)
	return socialReceipt{State: "published", RemoteID: "confirmed"}, nil
}

func TestSocialOwnerDraftAndDelivery(t *testing.T) {
	a := testApp(t)
	a.sandbox = true
	m := http.NewServeMux()
	a.identityRoutes(m)
	svc := &socialService{App: a}
	svc.routes(m)
	srv := httptest.NewServer(m)
	defer srv.Close()
	owner, agent := newAPITester(t, srv.URL), newAPITester(t, srv.URL)
	for _, u := range []apiTester{owner, agent} {
		u.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	}
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	p := me.Projects[1].ID
	path := "/api/projects/" + p
	root := path + "/social-posts"
	other := "/api/projects/" + me.Projects[0].ID + "/social-posts"
	agent.request("GET", root, nil, nil, 403)
	var invite struct{ Token string }
	owner.request("POST", path+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", root, nil, nil, 403)
	mid := newID()
	_, err := a.db.Exec(`INSERT INTO materials(project_id,id,creator,name,filename,kind,format,size,payload,version) VALUES($1,$2,$3,'Asset','file.txt','file','txt',3,'abc',1)`, p, mid, me.User.ID)
	if err != nil {
		t.Fatal(err)
	}
	draft := result{"title": "Launch", "body": "Hello", "attachments": []string{mid}, "request_id": newID(), "planned_local": "2026-03-08T02:10"}
	owner.request("POST", root, draft, nil, 400)
	draft["planned_local"] = "2026-01-02T09:10"
	owner.request("POST", other, draft, nil, 409)
	agent.request("POST", root, draft, nil, 403)
	draft["status"] = "published"
	owner.request("POST", root, draft, nil, 400)
	delete(draft, "status")
	var row, replay struct{ ID string }
	owner.request("POST", root, draft, &row, 200)
	owner.request("POST", root, draft, &replay, 200)
	if row.ID == "" || row.ID != replay.ID {
		t.Fatal("create was not idempotent")
	}
	item := root + "/" + row.ID
	var list struct {
		Total int
		Items []struct {
			Status, Issue string
			Version       int
			Planned       string `json:"planned_local"`
		}
	}
	owner.request("GET", root+"?q=HELLO&status=draft", nil, &list, 200)
	if list.Total != 1 || list.Items[0].Planned != "2026-01-02T09:10" {
		t.Fatal("wrong local time or draft count")
	}
	owner.request("GET", other, nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("cross-project read")
	}
	delete(draft, "request_id")
	draft["version"] = 1
	owner.request("PATCH", item, draft, nil, 200)
	owner.request("PATCH", item, draft, nil, 409)
	owner.request("DELETE", item, result{"version": 1}, nil, 409)
	cmd := result{"version": 2, "account": "demo"}
	owner.request("POST", item+"/queue", cmd, nil, 503)
	fake := &socialFake{owner: p}
	svc.provider = fake
	owner.request("POST", item+"/queue", cmd, nil, 403)
	fake.allowed.Store(true)
	agent.request("POST", item+"/queue", cmd, nil, 403)
	owner.request("POST", item+"/queue", cmd, nil, 200)
	owner.request("POST", item+"/queue", cmd, nil, 409)
	owner.request("DELETE", item, result{"version": 3}, nil, 409)
	consume := func() {
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if err := svc.deliver(t.Context(), p, row.ID); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	read := func(status, issue string) int {
		t.Helper()
		owner.request("GET", root, nil, &list, 200)
		if list.Total != 1 || list.Items[0].Status != status || list.Items[0].Issue != issue {
			t.Fatalf("wrong post state: %+v", list)
		}
		return list.Items[0].Version
	}
	fake.allowed.Store(false)
	consume()
	version := read("attention", "authorization")
	if fake.calls.Load() != 0 {
		t.Fatal("revoked account got a post")
	}
	fake.allowed.Store(true)
	owner.request("POST", item+"/retry", result{"version": version}, nil, 200)
	consume()
	version = read("attention", "rejected")
	owner.request("POST", item+"/retry", result{"version": version}, nil, 200)
	consume()
	version = read("attention", "unknown")
	owner.request("POST", item+"/retry", result{"version": version}, nil, 200)
	consume()
	read("published", "")
	if fake.calls.Load() != 2 || fake.checks.Load() != 1 || fake.keys[0] != fake.keys[1] {
		t.Fatal("retry duplicated a delivery or changed its idempotency key")
	}
	owner.request("POST", item+"/retry", result{"version": version}, nil, 409)
	delete(draft, "version")
	draft["request_id"] = newID()
	draft["planned_local"] = "2099-02-01T09:45"
	owner.request("POST", root, draft, &row, 200)
	owner.request("POST", root+"/"+row.ID+"/queue", result{"account": "demo", "version": 1}, nil, 200)
	consume()
	if fake.calls.Load() != 2 {
		t.Fatal("future plan delivered early")
	}
	draft["request_id"] = newID()
	owner.request("POST", root, draft, &row, 200)
	owner.request("DELETE", root+"/"+row.ID, result{"version": 1}, nil, 200)
	owner.request("POST", root, draft, nil, 409)
	draft["planned_local"] = ""
	for _, missing := range []bool{false, true} {
		draft["request_id"] = newID()
		owner.request("POST", root, draft, &row, 200)
		owner.request("POST", root+"/"+row.ID+"/queue", result{"account": "demo", "version": 1}, nil, 200)
		if missing {
			if _, err := a.db.Exec("DELETE FROM materials WHERE project_id=$1 AND id=$2", p, mid); err != nil {
				t.Fatal(err)
			}
		}
		consume()
		consume()
		var state, issue string
		if err := a.db.QueryRow("SELECT status,issue FROM social_posts WHERE project_id=$1 AND id=$2", p, row.ID).Scan(&state, &issue); err != nil {
			t.Fatal(err)
		}
		if missing && (state != "attention" || issue != "attachment") || !missing && state != "published" || fake.calls.Load() != 3 {
			t.Fatal("missing attachment sent or terminal delivery repeated")
		}
	}
}
