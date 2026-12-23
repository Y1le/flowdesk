package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type hostedTestProvider struct {
	channel, url                                  string
	grant                                         HostedGrant
	beginErr, lookupErr, cancelErr, disconnectErr error
	lookups, disconnects                          int
	disconnectID                                  string
	onLookup                                      func()
}

func (p *hostedTestProvider) Provider() string { return "approved-test" }
func (p *hostedTestProvider) Channel() string  { return p.channel }
func (p *hostedTestProvider) Begin(_ context.Context, q HostedLinkRequest, state string) (string, error) {
	expiry := time.Now().Add(time.Hour)
	p.grant = HostedGrant{HostedState: HostedState{Verified: true, Provider: p.Provider(), RequestID: q.ID, ProjectID: q.ProjectID, Channel: q.Channel, ExternalID: "external-private", Status: "active", ExpiresAt: &expiry}, State: state, Name: "Demo account", SecretRef: "vault-private"}
	return p.url, p.beginErr
}
func (p *hostedTestProvider) Authorization(context.Context, HostedLinkRequest) (HostedGrant, error) {
	p.lookups++
	if p.onLookup != nil {
		p.onLookup()
	}
	return p.grant, p.lookupErr
}
func (p *hostedTestProvider) Cancel(context.Context, HostedLinkRequest) error { return p.cancelErr }
func (p *hostedTestProvider) State(_ context.Context, a HostedAccount, id string) (HostedState, error) {
	if id != p.disconnectID || a.ExternalID != "external-private" || a.SecretRef != "vault-private" {
		return HostedState{}, errors.New("identity mismatch")
	}
	x := p.grant.HostedState
	x.RequestID = id
	return x, p.lookupErr
}
func (p *hostedTestProvider) Disconnect(_ context.Context, a HostedAccount, id string) error {
	if id == "" || a.ExternalID != "external-private" || a.SecretRef != "vault-private" {
		return errors.New("wrong disconnect")
	}
	p.disconnectID = id
	p.disconnects++
	return p.disconnectErr
}

type hostedFixture struct {
	*App
	t                   *testing.T
	mux                 *http.ServeMux
	p                   *hostedTestProvider
	owner, agent, other Scope
	cookies             map[string]string
}

func newHostedFixture(t *testing.T, channel string) *hostedFixture {
	t.Helper()
	a := testApp(t)
	f := &hostedFixture{App: a, t: t, mux: http.NewServeMux(), owner: testProject(t, a), agent: testProject(t, a), other: testProject(t, a), cookies: map[string]string{}}
	f.exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", f.owner.Project, f.agent.User)
	f.agent.Project = f.owner.Project
	for _, s := range []Scope{f.owner, f.agent, f.other} {
		f.cookies[s.User] = newID() + newID()
		f.exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(f.cookies[s.User]), s.User)
	}
	if channel != "" {
		f.p = &hostedTestProvider{channel: channel, url: "https://provider.invalid/authorize"}
		a.hostedAccountRoutes(f.mux, f.p)
	} else {
		a.hostedAccountRoutes(f.mux)
	}
	return f
}

func (f *hostedFixture) exec(q string, args ...any) {
	f.t.Helper()
	_, e := f.db.Exec(q, args...)
	chatMust(f.t, e)
}
func (f *hostedFixture) call(s Scope, path string, in result, want int) result {
	f.t.Helper()
	method := "POST"
	if path == "" {
		method = "GET"
	} else if strings.HasSuffix(path, "/members") {
		method = "PUT"
	}
	raw, _ := json.Marshal(in)
	req := httptest.NewRequest(method, "/api/projects/"+s.Project+"/hosted-accounts"+path, bytes.NewReader(raw))
	req.AddCookie(&http.Cookie{Name: "desk_session", Value: f.cookies[s.User]})
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, req)
	if w.Code != want {
		f.t.Fatalf("%s got %d want %d: %s", path, w.Code, want, w.Body.String())
	}
	for _, secret := range []string{"external-private", "vault-private", "adapter-private", "state_hash", "secret_ref"} {
		if strings.Contains(w.Body.String(), secret) {
			f.t.Fatal("response leaked", secret)
		}
	}
	var out result
	chatMust(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}
func (f *hostedFixture) begin(s Scope, account string, version int) string {
	f.t.Helper()
	out := f.call(s, "/begin", result{"channel": f.p.channel, "account_id": account, "version": version}, 200)
	if out["status"] != "waiting" || out["url"] != f.p.url {
		f.t.Fatal(out)
	}
	return "/" + out["id"].(string)
}
func (f *hostedFixture) link(s Scope, path, want string) string {
	f.t.Helper()
	out := f.call(s, path, result{}, 200)
	if out["status"] != want {
		f.t.Fatal(path, out)
	}
	return out["account_id"].(string)
}
func (f *hostedFixture) account() result {
	f.t.Helper()
	accounts := f.call(f.owner, "", nil, 200)["accounts"].([]any)
	if len(accounts) != 1 {
		f.t.Fatal(accounts)
	}
	return accounts[0].(map[string]any)
}
func (f *hostedFixture) allowed(id string, agent bool) {
	f.t.Helper()
	var owner, allowed, other bool
	chatMust(f.t, f.db.QueryRow("SELECT channel_allowed($1,$2,$3),channel_allowed($1,$2,$4),channel_allowed($1,$2,$5)", f.owner.Project, id, f.owner.User, f.agent.User, f.other.User).Scan(&owner, &allowed, &other))
	if !owner || allowed != agent || other {
		f.t.Fatal("access:", owner, allowed, other)
	}
}

func TestHostedAccountDisabled(t *testing.T) {
	f := newHostedFixture(t, "")
	for _, ch := range []string{"whatsapp", "line"} {
		f.call(f.owner, "/begin", result{"channel": ch}, 503)
	}
	for _, ch := range []string{"whatsapp_api", "signal", ""} {
		f.call(f.owner, "/begin", result{"channel": ch}, 400)
	}
	f.call(f.owner, "/begin", result{"channel": "line", "secret_ref": "x"}, 400)
	f.call(f.agent, "", nil, 403)
	f.call(f.agent, "/begin", result{"channel": "line"}, 403)
	out := f.call(f.owner, "", nil, 200)
	if len(out["accounts"].([]any)) != 0 || len(out["providers"].(map[string]any)) != 0 || len(out["pending"].([]any)) != 0 {
		t.Fatal(out)
	}
}

func TestHostedAccountSingleUse(t *testing.T) {
	f := newHostedFixture(t, "line")
	path := f.begin(f.owner, "", 0)
	f.call(f.owner, "/begin", result{"channel": "line"}, 409)
	f.call(f.other, path+"/link", result{}, 409)
	f.call(f.agent, path+"/cancel", result{}, 403)
	f.call(f.owner, path+"/link", result{"status": "active"}, 400)
	f.p.grant.State = "unverified"
	f.link(f.owner, path+"/link", "unknown")
	if len(f.call(f.owner, "", nil, 200)["accounts"].([]any)) != 0 {
		t.Fatal("forged authorization")
	}
	f.call(f.owner, path+"/cancel", result{}, 200)
	f.call(f.owner, path+"/link", result{}, 409)
	path = f.begin(f.owner, "", 0)
	f.exec("UPDATE hosted_authorizations SET expires_at=now() WHERE id=$1", path[1:])
	f.call(f.owner, path+"/link", result{}, 409)
	path = f.begin(f.owner, "", 0)
	f.p.lookupErr = errors.New("adapter-private")
	f.link(f.owner, path+"/link", "unknown")
	f.p.lookupErr = nil
	id := f.link(f.owner, path+"/query", "linked")
	lookups := f.p.lookups
	f.call(f.owner, path+"/link", result{}, 409)
	if f.p.lookups != lookups {
		t.Fatal("reused grant")
	}
	f.call(f.other, "/"+id+"/status", result{"version": 1}, 404)
	f.link(f.other, f.begin(f.other, "", 0)+"/link", "denied")
	if len(f.call(f.other, "", nil, 200)["accounts"].([]any)) != 0 {
		t.Fatal("account hijacked")
	}
	f.link(f.owner, f.begin(f.owner, "", 0)+"/link", "denied")
	if a := f.account(); a["id"] != id || a["eligible"] != true {
		t.Fatal(a)
	}
	var leaked bool
	chatMust(t, f.db.QueryRow(`SELECT EXISTS(SELECT FROM audit WHERE detail LIKE '%private%' OR detail LIKE '%'||$1||'%')`, f.p.grant.State).Scan(&leaked))
	if leaked {
		t.Fatal("authorization secrets in audit")
	}
}

func TestHostedAccountCancelAndLateResult(t *testing.T) {
	f := newHostedFixture(t, "line")
	f.p.url = "javascript:alert(1)"
	bad := f.call(f.owner, "/begin", result{"channel": "line"}, 200)
	if bad["url"] != nil || bad["status"] != "unknown" {
		t.Fatal(bad)
	}
	path := "/" + bad["id"].(string)
	f.p.cancelErr = errors.New("adapter-private")
	f.link(f.owner, path+"/cancel", "cancelling")
	f.link(f.owner, path+"/query", "cancelling")
	f.p.grant.Status = "cancelled"
	f.link(f.owner, path+"/query", "cancelled")
	f.p.url = "https://provider.invalid/authorize"
	path = f.begin(f.owner, "", 0)
	f.p.cancelErr = nil
	f.p.onLookup = func() { f.link(f.owner, path+"/cancel", "cancelled") }
	f.call(f.owner, path+"/link", result{}, 409)
	path = f.begin(f.owner, "", 0)
	f.p.onLookup = func() { f.exec("UPDATE hosted_authorizations SET expires_at=now() WHERE id=$1", path[1:]) }
	f.call(f.owner, path+"/link", result{}, 409)
	if len(f.call(f.owner, "", nil, 200)["accounts"].([]any)) != 0 {
		t.Fatal("late result connected an account")
	}
}

func TestHostedAccountAccessAndRelink(t *testing.T) {
	f := newHostedFixture(t, "whatsapp")
	id := f.link(f.owner, f.begin(f.owner, "", 0)+"/link", "linked")
	f.allowed(id, false)
	root := "/" + id
	for _, bad := range [][]string{{f.owner.User}, {f.other.User}, {f.agent.User, f.agent.User}} {
		f.call(f.owner, root+"/members", result{"version": 1, "members": bad}, 400)
	}
	bind := result{"version": 1, "members": []string{f.agent.User}}
	f.call(f.agent, root+"/members", bind, 403)
	f.call(f.owner, root+"/members", bind, 200)
	f.call(f.owner, root+"/members", bind, 409)
	f.allowed(id, true)
	f.p.grant.Status = "offline"
	f.call(f.owner, root+"/status", result{"version": 2}, 200)
	if a := f.account(); a["status"] != "offline" || a["eligible"] != false {
		t.Fatal(a)
	}
	f.allowed(id, true)
	f.exec("UPDATE channel_accounts SET expires_at=now() WHERE project_id=$1", f.owner.Project)
	if a := f.account(); a["status"] != "expired" || a["eligible"] != false {
		t.Fatal(a)
	}
	f.allowed(id, false)
	f.p.grant.Status = "active"
	f.call(f.owner, root+"/status", result{"version": 3}, 200)
	f.allowed(id, false)
	path := f.begin(f.owner, id, 4)
	f.p.grant.ExternalID = "other"
	f.link(f.owner, path+"/link", "denied")
	f.allowed(id, false)
	if f.link(f.owner, f.begin(f.owner, id, 4)+"/link", "linked") != id {
		t.Fatal("wrong account")
	}
	f.allowed(id, true)
	f.p.disconnectErr = errors.New("adapter-private")
	if out := f.call(f.owner, root+"/disconnect", result{"version": 5}, 200); out["status"] != "unknown" {
		t.Fatal(out)
	}
	f.allowed(id, false)
	f.call(f.owner, root+"/disconnect", result{"version": 7}, 409)
	f.call(f.owner, "/begin", result{"channel": "whatsapp", "account_id": id, "version": 7}, 409)
	f.p.grant.Status = "revoked"
	f.call(f.owner, root+"/status", result{"version": 7}, 200)
	if a := f.account(); a["status"] != "revoked" || f.p.disconnects != 1 {
		t.Fatal(a)
	}
	f.allowed(id, false)
	f.call(f.owner, root+"/status", result{"version": 8}, 409)
	f.link(f.owner, f.begin(f.owner, id, 8)+"/link", "linked")
	f.allowed(id, true)
	f.call(f.owner, root+"/members", result{"version": 9, "members": []string{}}, 200)
	f.allowed(id, false)
	f.p.disconnectErr = nil
	if out := f.call(f.owner, root+"/disconnect", result{"version": 10}, 200); out["status"] != "revoked" {
		t.Fatal(out)
	}
	f.call(f.owner, root+"/members", result{"version": 12, "members": []string{f.agent.User}}, 409)
}

func TestHostedAccountTaskGuard(t *testing.T) {
	f := newHostedFixture(t, "line")
	id := f.link(f.owner, f.begin(f.owner, "", 0)+"/link", "linked")
	path := f.begin(f.owner, id, 1)
	p := f.owner.Project
	f.exec("INSERT INTO credit_accounts(project_id) VALUES($1) ON CONFLICT DO NOTHING", p)
	f.exec("INSERT INTO credit_holds(project_id,ref,user_id,feature,rate_version,reserved) VALUES($1,'ref',$2,'hosting','qa',1)", p, f.owner.User)
	f.exec(`INSERT INTO hosting_quotes(project_id,id,account_id,account_version,user_id,provider,quote_ref,rate_version,reserved,valid_until,expires_at) VALUES($1,'q',$2,1,$3,'approved-test','r','qa',1,now()+interval '1 hour',now()+interval '1 hour')`, p, id, f.owner.User)
	f.exec(`INSERT INTO hosting_tasks(project_id,id,account_id,user_id,provider,rate_version,reserved,hold_ref,status,action,request_id,expires_at)
 VALUES($1,'q',$2,$3,'approved-test','qa',1,'ref','running','start','request',now()+interval '1 hour')`, p, id, f.owner.User)
	f.call(f.owner, path+"/link", result{}, 409)
	f.link(f.owner, path+"/cancel", "cancelled")
	for _, status := range []string{"running", "pending", "unknown", "paused"} {
		f.exec("UPDATE hosting_tasks SET status=$1", status)
		f.call(f.owner, "/"+id+"/disconnect", result{"version": 1}, 409)
		f.call(f.owner, "/begin", result{"channel": "line", "account_id": id, "version": 1}, 409)
		if a := f.account(); a["task"] != status || a["eligible"] != false || f.p.disconnects != 0 {
			t.Fatal(a)
		}
	}
	f.p.grant.Status = "revoked"
	f.call(f.owner, "/"+id+"/status", result{"version": 1}, 200)
	if a := f.account(); a["task"] != "paused" || a["status"] != "revoked" {
		t.Fatal(a)
	}
}

func TestHostedAccountIdentityAndExpiry(t *testing.T) {
	f := newHostedFixture(t, "line")
	path := f.begin(f.owner, "", 0)
	verified := f.p.grant
	for _, corrupt := range []func(*HostedGrant){
		func(g *HostedGrant) { g.Verified = false },
		func(g *HostedGrant) { g.Channel = "whatsapp" },
		func(g *HostedGrant) { g.Provider = "wrong" },
		func(g *HostedGrant) { g.ProjectID = f.other.Project },
		func(g *HostedGrant) { g.RequestID = "wrong" },
		func(g *HostedGrant) { g.SecretRef = "" },
	} {
		f.p.grant = verified
		corrupt(&f.p.grant)
		f.link(f.owner, path+"/query", "unknown")
	}
	past := time.Now().Add(-time.Minute)
	f.p.grant = verified
	f.p.grant.ExpiresAt = &past
	f.link(f.owner, path+"/query", "denied")
	if len(f.call(f.owner, "", nil, 200)["accounts"].([]any)) != 0 {
		t.Fatal("unverified grant was accepted")
	}
	id := f.link(f.owner, f.begin(f.owner, "", 0)+"/link", "linked")
	f.call(f.owner, "/"+id+"/members", result{"version": 1, "members": []string{f.agent.User}}, 200)
	f.allowed(id, true)
	f.p.grant.Verified = false
	f.call(f.owner, "/"+id+"/status", result{"version": 2}, 200)
	f.allowed(id, false)
	if a := f.account(); a["status"] != "unknown" {
		t.Fatal(a)
	}
	f.p.grant.Verified = true
	f.p.grant.Status = "expired"
	f.call(f.owner, "/"+id+"/status", result{"version": 3}, 200)
	f.p.grant.Status = "active"
	f.call(f.owner, "/"+id+"/status", result{"version": 4}, 200)
	f.allowed(id, false)
	if a := f.account(); a["status"] != "expired" {
		t.Fatal(a)
	}
	f.call(f.owner, "/"+id+"/members", result{"version": 5, "members": []string{}}, 200)
	f.link(f.owner, f.begin(f.owner, id, 6)+"/link", "linked")
	f.allowed(id, false)
}
