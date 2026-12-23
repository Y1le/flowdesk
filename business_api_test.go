package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type businessFixture struct {
	*businessAPIService
	owner       apiTester
	scope       Scope
	root, other string
}

func newBusinessFixture(t *testing.T, adapter BusinessAPIAdapter) businessFixture {
	t.Helper()
	a := testApp(t)
	a.sandbox = true
	svc := newBusinessAPI(a)
	m := http.NewServeMux()
	a.identityRoutes(m)
	if adapter != nil {
		svc.targets["mock.write"] = businessTarget{"write", adapter}
		svc.register(m)
	} else {
		a.businessAPIRoutes(m)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	owner := newAPITester(t, srv.URL)
	owner.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var me testIdentity
	owner.request("GET", "/api/me", nil, &me, 200)
	s := Scope{me.Projects[0].ID, me.User.ID, "owner"}
	return businessFixture{svc, owner, s, "/api/projects/" + s.Project + "/business-api", "/api/projects/" + me.Projects[1].ID + "/business-api"}
}

func businessDraft(access string) result {
	target := "mock.lookup"
	if access == "write" {
		target = "mock.write"
	}
	return result{"request_id": newID(), "name": "订单 " + access, "destination": target, "access": access,
		"enabled": true, "timeout_ms": 1000, "parameters": []businessParameter{
			{"order_id", "string", true}, {"itemCount", "integer", false}, {"amount", "number", false}, {"paid", "boolean", false},
		}}
}

func TestBusinessAPIManagementAndSchemas(t *testing.T) {
	f := newBusinessFixture(t, nil)
	owner, root := f.owner, f.root
	agent := newAPITester(t, owner.url)
	agent.request("POST", "/api/auth/sandbox", result{}, nil, 200)
	var invite struct{ Token string }
	owner.request("POST", "/api/projects/"+f.scope.Project+"/invites", result{}, &invite, 200)
	agent.request("POST", "/api/invites/accept", invite, nil, 200)
	agent.request("GET", root, nil, nil, 403)
	agent.request("POST", root, result{}, nil, 403)
	owner.request("GET", root+"?page=0", nil, nil, 400)
	for key, value := range (result{
		"destination": "https://destination.invalid", "url": "http://example.invalid", "access": "write", "timeout_ms": 10001,
		"parameters": []businessParameter{{"A", "integer", true}, {"a", "integer", false}},
		"headers":    "denied", "request_id": "invalid",
	}) {
		body := businessDraft("read")
		body[key] = value
		owner.request("POST", root, body, nil, 400)
	}
	for _, param := range []businessParameter{{"missing", "array", true}, {"api_key", "string", true}, {"bad key", "boolean", false}, {"prototype", "boolean", true}} {
		body := businessDraft("read")
		body["parameters"] = []businessParameter{param}
		owner.request("POST", root, body, nil, 400)
	}
	d := businessDraft("read")
	var item, replay struct {
		ID      string
		Version int
		Replay  bool
	}
	owner.request("POST", root, d, &item, 200)
	owner.request("POST", root, d, &replay, 200)
	if item.Version != 1 || item.ID == "" || !replay.Replay || replay.ID != item.ID {
		t.Fatal("create replay did not return original version")
	}
	d["name"] = "changed"
	owner.request("POST", root, d, nil, 409)
	owner.request("POST", root, businessDraft("read"), nil, 409)
	itemURL := root + "/" + item.ID
	agent.request("GET", itemURL+"/versions", nil, nil, 403)
	agent.request("POST", itemURL+"/test", result{}, nil, 403)
	agent.request("POST", itemURL+"/approve", result{}, nil, 403)
	agent.request("DELETE", itemURL, result{}, nil, 403)
	req := result{"request_id": newID(), "version": 1}
	for _, args := range []result{
		{}, {"order_id": nil}, {"order_id": " "}, {"order_id": 2}, {"order_id": "a", "extra": 2},
		{"order_id": "a", "paid": "true"}, {"order_id": "a", "itemCount": 2.5}, {"order_id": "a", "itemCount": 9007199254740992},
		{"order_id": "a", "itemCount": json.Number("1.00000000000000001")}, {"order_id": "a", "amount": []string{}},
		{"order_id": "a", "amount": "3"}, {"order_id": "a", "amount": json.Number("1e999")}, {"order_id": strings.Repeat("a", 2001)},
	} {
		req["arguments"] = args
		owner.request("POST", itemURL+"/test", req, nil, 400)
	}
	owner.request("POST", itemURL+"/test", json.RawMessage(`{"request_id":"`+newID()+`","version":1,"arguments":{"order_id":"a","order_id":"b"}}`), nil, 400)
	secret := newID()
	req["arguments"] = result{"order_id": secret, "paid": false, "amount": 1.25, "itemCount": 0}
	owner.request("POST", f.other+"/"+item.ID+"/test", req, nil, 409)
	req["confirmed"] = true
	owner.request("POST", itemURL+"/approve", req, nil, 400)
	owner.request("POST", itemURL+"/test", req, nil, 400)
	delete(req, "confirmed")
	var run BusinessAPIResult
	owner.request("POST", itemURL+"/test", req, &run, 200)
	if run.Status != "succeeded" || !strings.Contains(string(run.Data), `"accepted_fields":4`) || strings.Contains(string(run.Data), secret) {
		t.Fatalf("unexpected mock result %+v", run)
	}
	var duplicate BusinessAPIResult
	owner.request("POST", itemURL+"/test", req, &duplicate, 200)
	if !duplicate.Replay || len(duplicate.Data) != 0 || duplicate.Status != "succeeded" {
		t.Fatalf("replay should return metadata only %+v", duplicate)
	}
	d["version"], d["enabled"], d["request_id"] = 1, false, newID()
	owner.request("PUT", f.other+"/"+item.ID, d, nil, 409)
	owner.request("PUT", itemURL, d, nil, 200)
	owner.request("PUT", itemURL, d, nil, 200)
	d["request_id"] = newID()
	owner.request("PUT", itemURL, d, nil, 409)
	req["request_id"], req["version"] = newID(), 2
	owner.request("POST", itemURL+"/test", req, nil, 409)
	d["enabled"], d["version"] = true, 2
	owner.request("PUT", itemURL, d, nil, 200)
	owner.request("POST", itemURL+"/test", req, nil, 409)
	del := result{"request_id": newID(), "version": 3}
	owner.request("DELETE", itemURL, del, nil, 200)
	owner.request("DELETE", itemURL, del, nil, 200)
	req["version"] = 4
	owner.request("POST", itemURL+"/test", req, nil, 409)
	var versions []result
	owner.request("GET", itemURL+"/versions", nil, &versions, 200)
	if len(versions) != 4 || versions[0]["deleted"] != true || versions[1]["name"] != "changed" || versions[3]["version"] != float64(1) {
		t.Fatalf("versions: %+v", versions)
	}
	owner.request("GET", f.other+"/"+item.ID+"/versions", nil, &versions, 200)
	if len(versions) != 0 {
		t.Fatal("versions crossed projects")
	}
	var list struct {
		Items, Runs []result
		Total       int
	}
	owner.request("GET", root, nil, &list, 200)
	b, _ := json.Marshal(list)
	if len(list.Items) != 0 || list.Total != 1 || list.Runs[0]["name"] != "订单 read" || strings.Contains(string(b), secret) {
		t.Fatalf("history after deletion: %s", b)
	}
	owner.request("GET", f.other, nil, &list, 200)
	if list.Total != 0 {
		t.Fatal("history crossed projects")
	}
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE project_id=$1 AND action LIKE 'business_api.%' AND position($2 in detail)=0`, f.scope.Project, secret).Scan(&count); err != nil || count != 6 {
		t.Fatalf("audit count=%d err=%v", count, err)
	}
}

type businessTestAdapter struct {
	calls, auth atomic.Int32
	mode        atomic.Value
	started     chan BusinessAPIGrant
	release     chan struct{}
}

func (b *businessTestAdapter) Authorize(_ context.Context, g BusinessAPIGrant) error {
	b.auth.Add(1)
	if b.mode.Load() == "denied" {
		return errors.New("private credential")
	}
	return nil
}

func (b *businessTestAdapter) Execute(ctx context.Context, g BusinessAPIGrant, args map[string]any) (BusinessAPIReply, error) {
	b.calls.Add(1)
	switch b.mode.Load() {
	case "block":
		b.started <- g
		select {
		case <-b.release:
		case <-ctx.Done():
			return BusinessAPIReply{}, ctx.Err()
		}
	case "timeout":
		<-ctx.Done()
		return BusinessAPIReply{}, ctx.Err()
	case "declined":
		return BusinessAPIReply{Status: "rejected"}, nil
	case "error":
		return BusinessAPIReply{}, errors.New("private credential")
	case "invalid":
		return BusinessAPIReply{"succeeded", json.RawMessage("{")}, nil
	}
	return BusinessAPIReply{"succeeded", json.RawMessage(`{"ok":true}`)}, nil
}

func TestBusinessAPIWriteApprovalConcurrency(t *testing.T) {
	b := &businessTestAdapter{started: make(chan BusinessAPIGrant, 1), release: make(chan struct{})}
	b.mode.Store("block")
	f := newBusinessFixture(t, b)
	var item struct{ ID string }
	d := businessDraft("write")
	d["timeout_ms"] = 4000
	f.owner.request("POST", f.root, d, &item, 200)
	path := f.root + "/" + item.ID
	args := result{"order_id": newID()}
	req := result{"request_id": newID(), "version": 1, "arguments": args}
	f.owner.request("POST", path+"/test", req, nil, 403)
	req["confirmed"] = false
	f.owner.request("POST", path+"/approve", req, nil, 400)
	req["confirmed"] = true
	f.owner.request("POST", path+"/approve", req, nil, 200)
	f.owner.request("POST", path+"/approve", req, nil, 200)
	delete(req, "confirmed")
	req["arguments"] = result{"order_id": "different"}
	f.owner.request("POST", path+"/test", req, nil, 409)
	if b.auth.Load() != 0 {
		t.Fatal("unapproved request reached adapter")
	}
	req["arguments"] = args
	in := BusinessAPIRequest{item.ID, req["request_id"].(string), 1, args}
	revoked := f.scope
	revoked.User = newID()
	if _, err := f.reserve(t.Context(), revoked, in, businessExecute); err == nil {
		t.Fatal("forged owner")
	}
	done := make(chan error, 1)
	go func() {
		out, err := f.reserve(t.Context(), f.scope, in, businessExecute)
		if err == nil && (out.Status != "succeeded" || out.Replay) {
			err = errors.New("first execution failed")
		}
		done <- err
	}()
	select {
	case g := <-b.started:
		if g.Project != f.scope.Project || g.User != f.scope.User || g.Access != "write" || g.Destination != "mock.write" || g.Version != 1 || g.RequestID != in.RequestID {
			t.Fatalf("wrong authorization context %+v", g)
		}
	case err := <-done:
		t.Fatalf("dispatch failed: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("adapter did not start")
	}
	var out BusinessAPIResult
	f.owner.request("POST", path+"/test", req, &out, 200)
	if !out.Replay || out.Status != "running" {
		t.Fatalf("unexpected concurrent request %+v", out)
	}
	close(b.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.owner.request("POST", path+"/test", req, &out, 200)
	if !out.Replay || out.Status != "succeeded" || b.calls.Load() != 1 || b.auth.Load() != 1 {
		t.Fatalf("duplicate dispatch: %+v", out)
	}
	req["request_id"], req["confirmed"] = newID(), true
	f.owner.request("POST", path+"/approve", req, nil, 200)
	if _, err := f.db.Exec(`UPDATE business_api_runs SET approved_at=now()-interval '6 minutes' WHERE request_id=$1`, req["request_id"]); err != nil {
		t.Fatal(err)
	}
	delete(req, "confirmed")
	f.owner.request("POST", path+"/test", req, nil, 409)
	req["request_id"], req["confirmed"] = newID(), true
	f.owner.request("POST", path+"/approve", req, nil, 200)
	d["version"], d["request_id"], d["enabled"] = 1, newID(), false
	f.owner.request("PUT", path, d, nil, 200)
	delete(req, "confirmed")
	f.owner.request("POST", path+"/test", req, nil, 409)
	if b.calls.Load() != 1 {
		t.Fatal("stale approval executed")
	}
}

func TestBusinessAPIUnknownAndAuth(t *testing.T) {
	b := &businessTestAdapter{}
	f := newBusinessFixture(t, b)
	var item struct{ ID string }
	d := businessDraft("write")
	d["timeout_ms"] = 100
	f.owner.request("POST", f.root, d, &item, 200)
	path := f.root + "/" + item.ID
	secret := newID()
	args := result{"order_id": secret}
	for _, tc := range []struct{ mode, status, reason string }{
		{"denied", "rejected", "authorization"}, {"declined", "rejected", "declined"}, {"timeout", "unknown", "timeout"},
		{"error", "unknown", "uncertain"}, {"invalid", "unknown", "uncertain"},
	} {
		b.mode.Store(tc.mode)
		req := result{"request_id": newID(), "version": 1, "arguments": args, "confirmed": true}
		f.owner.request("POST", path+"/approve", req, nil, 200)
		delete(req, "confirmed")
		var out BusinessAPIResult
		f.owner.request("POST", path+"/test", req, &out, 200)
		if out.Status != tc.status || out.Reason != tc.reason || len(out.Data) > 0 {
			t.Fatalf("%s response %+v", tc.mode, out)
		}
		f.owner.request("POST", path+"/test", req, &out, 200)
		if !out.Replay || out.Status != tc.status {
			t.Fatalf("unsafe replay: %+v", out)
		}
	}
	if b.calls.Load() != 4 || b.auth.Load() != 5 {
		t.Fatalf("calls %d auth %d", b.calls.Load(), b.auth.Load())
	}
	var history json.RawMessage
	f.owner.request("GET", f.root, nil, &history, 200)
	if strings.Contains(string(history), secret) || strings.Contains(string(history), "private credential") || !strings.Contains(string(history), "timeout") {
		t.Fatal("history is inaccurate or leaked private data")
	}
	req := result{"request_id": newID(), "version": 1, "arguments": args, "confirmed": true}
	f.owner.request("POST", path+"/approve", req, nil, 200)
	if _, err := f.db.Exec(`UPDATE business_api_runs SET status='running',started_at=now()-interval '1 minute' WHERE request_id=$1`, req["request_id"]); err != nil {
		t.Fatal(err)
	}
	delete(req, "confirmed")
	var out BusinessAPIResult
	f.owner.request("POST", path+"/test", req, &out, 200)
	if !out.Replay || out.Status != "unknown" || out.Reason != "interrupted" || b.calls.Load() != 4 {
		t.Fatal("stale reservation resubmitted")
	}
}

func TestBusinessAPIApprovedAppEntry(t *testing.T) {
	f := newBusinessFixture(t, nil)
	var item struct{ ID string }
	f.owner.request("POST", f.root, businessDraft("write"), &item, 200)
	in := BusinessAPIRequest{item.ID, newID(), 1, map[string]any{"order_id": newID(), "itemCount": 12}}
	if _, err := f.ExecuteBusinessAPI(t.Context(), f.scope, in); err == nil {
		t.Fatal("unapproved write")
	}
	approval := result{"request_id": in.RequestID, "version": 1, "arguments": in.Arguments, "confirmed": true}
	f.owner.request("POST", f.root+"/"+item.ID+"/approve", approval, nil, 200)
	out, err := f.ExecuteBusinessAPI(t.Context(), f.scope, in)
	if err != nil || out.Status != "succeeded" || out.Replay {
		t.Fatalf("approved write: %+v %v", out, err)
	}
	in.RequestID = newID()
	approval["request_id"] = in.RequestID
	f.owner.request("POST", f.root+"/"+item.ID+"/approve", approval, nil, 200)
	if _, err = f.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", f.scope.Project, f.scope.User); err != nil {
		t.Fatal(err)
	}
	if _, err = f.ExecuteBusinessAPI(t.Context(), f.scope, in); err == nil {
		t.Fatal("stale owner sent a write")
	}
}

type businessTransport func(*http.Request) (*http.Response, error)

func (fn businessTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestBusinessAPIHTTPSExplicitAuthorization(t *testing.T) {
	f := newBusinessFixture(t, businessMock{})
	var calls atomic.Int32
	for _, key := range []string{"https.read", "https.write"} {
		client := f.targets[key].adapter.(businessHTTPS).client
		client.Transport = businessTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			if r.URL.Scheme != "https" || r.URL.Host != "service.example.invalid" || !aiRequestID.MatchString(r.Header.Get("Idempotency-Key")) ||
				r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Error("invalid HTTPS request")
			}
			switch r.Method {
			case "GET":
				if r.URL.Path != "/lookup" || r.URL.Query().Get("order_id") != "a & b" || r.URL.Query().Get("paid") != "false" {
					t.Error("invalid query")
				}
			case "POST":
				raw, _ := io.ReadAll(r.Body)
				var body result
				if r.URL.Path != "/change" || r.URL.RawQuery != "" || json.Unmarshal(raw, &body) != nil || len(body) != 2 || body["order_id"] != "a & b" || body["paid"] != false || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("invalid post %s", raw)
				}
			default:
				t.Error("unsupported method")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"receipt":"fixture-receipt"}`)), Header: make(http.Header)}, nil
		})
	}
	for _, access := range []string{"read", "write"} {
		d := businessDraft(access)
		d["destination"] = "https." + access
		d["authorized"] = true
		for _, invalid := range []string{"http://service.example.invalid", "https://localhost/", "https://127.0.0.1", "https://10.2.3.4", "https://[::1]", "https://me:secret@service.example.invalid", "https://service.example.invalid/?token=123", "https://service.example.invalid/#abc"} {
			d["endpoint"] = invalid
			f.owner.request("POST", f.root, d, nil, 400)
		}
		endpoint := "https://service.example.invalid/lookup"
		if access == "write" {
			endpoint = "https://service.example.invalid/change"
		}
		d["endpoint"], d["authorized"] = endpoint, false
		f.owner.request("POST", f.root, d, nil, 400)
		d["authorized"] = true
		var item struct{ ID string }
		f.owner.request("POST", f.root, d, &item, 200)
		path := f.root + "/" + item.ID
		args := result{"order_id": "a & b", "paid": false}
		req := result{"request_id": newID(), "version": 1, "arguments": args}
		before := calls.Load()
		if access == "write" {
			req["live_confirmed"] = true
			f.owner.request("POST", path+"/test", req, nil, 403)
			delete(req, "live_confirmed")
			req["confirmed"] = true
			f.owner.request("POST", path+"/approve", req, nil, 200)
			delete(req, "confirmed")
		}
		f.owner.request("POST", path+"/test", req, nil, 403)
		_, err := f.ExecuteBusinessAPI(t.Context(), f.scope, BusinessAPIRequest{item.ID, req["request_id"].(string), 1, args})
		if err == nil || calls.Load() != before {
			t.Fatal("live request without explicit owner test")
		}
		req["live_confirmed"] = true
		var run BusinessAPIResult
		f.owner.request("POST", path+"/test", req, &run, 200)
		if run.Status != "succeeded" || string(run.Data) != `{"receipt":"fixture-receipt"}` {
			t.Fatalf("missing receipt %+v", run)
		}
		f.owner.request("POST", path+"/test", req, &run, 200)
		if !run.Replay || calls.Load() != before+1 {
			t.Fatal("repeated HTTPS call")
		}
		d["authorized"], d["enabled"], d["version"], d["request_id"] = false, false, 1, newID()
		f.owner.request("PUT", path, d, nil, 200)
		f.owner.request("POST", path+"/test", req, nil, 409)
		if calls.Load() != before+1 {
			t.Fatal("replay after revocation")
		}
		var history json.RawMessage
		f.owner.request("GET", f.root, nil, &history, 200)
		if strings.Contains(string(history), "fixture-receipt") {
			t.Fatal("receipt leaked into history")
		}
	}
}

func TestBusinessAPIHTTPSReceipts(t *testing.T) {
	for _, tc := range []struct {
		code         int
		body, status string
	}{
		{202, `{}`, "unknown"}, {204, "", "succeeded"}, {302, "", "unknown"},
		{403, "sensitive error", "rejected"}, {408, "", "unknown"}, {500, "", "unknown"},
		{200, "not JSON", "unknown"}, {200, `"` + strings.Repeat("x", 16384) + `"`, "unknown"},
	} {
		client := publicClient()
		var count atomic.Int32
		client.Transport = businessTransport(func(r *http.Request) (*http.Response, error) {
			count.Add(1)
			return &http.Response{StatusCode: tc.code, Header: http.Header{"Location": []string{"https://redirect.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		g := BusinessAPIGrant{Access: "read", Destination: "https.read", Endpoint: "https://service.example.invalid/", Authorized: true, RequestID: newID()}
		out := callBusiness(t.Context(), businessHTTPS{client}, g, map[string]any{}, time.Second)
		if count.Load() != 1 || out.Status != tc.status || len(out.Data) > 0 {
			t.Fatalf("receipt %d: %+v", tc.code, out)
		}
	}
}
