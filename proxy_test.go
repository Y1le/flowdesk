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

type proxyProviderTest struct {
	authorization, provider  string
	verification             string
	outcome                  string
	onVerify, onApply        func()
	checks, applies, queries []ProxyRequest
	lastPassword             string
}

func (p *proxyProviderTest) Authorization() string { return p.authorization }
func (p *proxyProviderTest) Provider() string      { return p.provider }
func (p *proxyProviderTest) Verify(_ context.Context, q ProxyRequest, password string) (ProxyVerification, error) {
	p.checks = append(p.checks, q)
	p.lastPassword = password
	v := ProxyVerification{Request: q, Verified: true, Country: "SG", Protocol: "socks5", ExpiresAt: time.Now().Add(time.Hour)}
	switch p.verification {
	case "fail":
		return v, errors.New("provider-secret")
	case "unsigned":
		v.Verified = false
	case "wrong-project":
		v.Request.ProjectID = "other"
	case "wrong-account":
		v.Request.AccountID = "other"
	case "wrong-host":
		v.Request.Host = "other.example.com"
	case "bad-country":
		v.Country = ""
	case "bad-protocol":
		v.Protocol = "ftp"
	case "expired":
		v.ExpiresAt = time.Now().Add(-time.Hour)
	}
	if p.onVerify != nil {
		p.onVerify()
	}
	return v, nil
}
func (p *proxyProviderTest) Apply(_ context.Context, q ProxyRequest, password string) (ProxyReceipt, error) {
	p.applies = append(p.applies, q)
	p.lastPassword = password
	if p.onApply != nil {
		p.onApply()
	}
	return p.receipt(q)
}
func (p *proxyProviderTest) Lookup(_ context.Context, q ProxyRequest) (ProxyReceipt, error) {
	p.queries = append(p.queries, q)
	return p.receipt(q)
}
func (p *proxyProviderTest) receipt(q ProxyRequest) (ProxyReceipt, error) {
	receipt := ProxyReceipt{Request: q, Verified: true, Status: "bound"}
	if q.Action == "unbind" {
		receipt.Status = "unbound"
	}
	switch p.outcome {
	case "uncertain":
		return receipt, errors.New("provider-secret")
	case "unsigned":
		receipt.Verified = false
	case "wrong-request":
		receipt.Request.RequestID = newID()
	case "wrong-account":
		receipt.Request.ExternalID = "different"
	case "rejected":
		receipt.Status = "rejected"
	case "pending":
		receipt.Status = "pending"
	}
	return receipt, nil
}

type proxyFixture struct {
	*hostedFixture
	service http.Handler
	adapter *proxyProviderTest
}

func newProxyFixture(t *testing.T, enabled bool) *proxyFixture {
	t.Helper()
	f := &proxyFixture{hostedFixture: newHostedFixture(t, ""), adapter: &proxyProviderTest{provider: "approved-test", authorization: "authorized_third_party"}}
	if enabled {
		t.Setenv("FLOWDESK_PROXY_KEY", newID()+newID())
		f.adapters.proxy = f.adapter
	} else {
		t.Setenv("FLOWDESK_PROXY_KEY", "invalid")
	}
	f.service = f.handler(nil)
	return f
}

func (f *proxyFixture) request(s Scope, method, path string, in result, want int) result {
	f.t.Helper()
	raw, err := json.Marshal(in)
	chatMust(f.t, err)
	req := httptest.NewRequest(method, "/api/projects/"+s.Project+"/proxies"+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "desk_session", Value: f.cookies[s.User]})
	w := httptest.NewRecorder()
	f.service.ServeHTTP(w, req)
	for _, secret := range []string{"proxy-secret", "provider-secret", "password_cipher", "channel-secret", "upstream-secret"} {
		if strings.Contains(w.Body.String(), secret) {
			f.t.Fatal("secret in response")
		}
	}
	if w.Code != want {
		f.t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	var out result
	chatMust(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

func (f *proxyFixture) list() result { f.t.Helper(); return f.request(f.owner, "GET", "", nil, 200) }
func (f *proxyFixture) row() result {
	f.t.Helper()
	rows := f.list()["proxies"].([]any)
	if len(rows) != 1 {
		f.t.Fatalf("expected one proxy, got %d", len(rows))
	}
	return rows[0].(map[string]any)
}

func proxyInput() result {
	return result{"host": "EDGE.example.com", "port": 65535, "username": "client", "remark": "测试", "password": "proxy-secret"}
}

func (f *proxyFixture) create() string {
	f.t.Helper()
	return "/" + f.request(f.owner, "POST", "", proxyInput(), 200)["id"].(string)
}

func TestProxyLocalAccess(t *testing.T) {
	f := newProxyFixture(t, false)
	in := proxyInput()
	f.request(f.agent, "GET", "", nil, 403)
	f.request(f.agent, "POST", "", in, 403)
	f.request(Scope{Project: f.owner.Project, User: f.other.User}, "GET", "", nil, 403)
	f.request(f.owner, "POST", "", in, 503)
	delete(in, "password")
	path := "/" + f.request(f.owner, "POST", "", in, 200)["id"].(string)
	f.request(f.owner, "POST", "", in, 409)
	list := f.list()
	if list["key_ready"] != false || list["provider"] != "" || len(list["accounts"].([]any)) != 0 || len(list["bindings"].([]any)) != 0 {
		t.Fatal(list)
	}
	row := f.row()
	if row["host"] != "edge.example.com" || row["has_password"] != false || row["detected_at"] != nil || row["total"] != float64(0) {
		t.Fatal(row)
	}
	f.request(f.other, "DELETE", path, result{"version": 1}, 404)
	f.request(f.agent, "DELETE", path, result{"version": 1}, 403)
	f.request(f.owner, "POST", path+"/detect", result{"version": 1}, 503)
	f.request(f.owner, "POST", path+"/bind", result{"version": 1, "channel": "telegram", "account_id": "tg"}, 503)
	in["host"] = "second.example.com"
	in["channel"], in["account_id"] = "tiktok", "account"
	f.request(f.owner, "POST", "/match", in, 503)
	f.adapter.authorization = "unknown"
	f.adapters.proxy = f.adapter
	f.service = f.handler(nil)
	f.request(f.owner, "POST", path+"/detect", result{"version": 1}, 503)
	if len(f.adapter.checks) != 0 || f.row()["version"] != float64(1) {
		t.Fatal("unapproved provider enabled")
	}
	f.request(f.owner, "DELETE", path, result{"version": 2}, 409)
	f.request(f.owner, "DELETE", path, result{"version": 1}, 200)
	if len(f.list()["proxies"].([]any)) != 0 {
		t.Fatal("proxy not deleted")
	}
}

func TestProxyValidationAndSecrets(t *testing.T) {
	f := newProxyFixture(t, true)
	for _, host := range []string{"", "localhost", "server.local", "gateway.internal", "10.0.0.1", "192.168.0.1", "100.64.0.5", "127.0.0.1", "127.1", "0177.0.0.1", "0x7f.1", "::1", "::ffff:127.0.0.1", "fe80::1%eth0", "user@proxy.example.com", "https://proxy.example.com", "proxy.example.com/path", "proxy.example.com:8080"} {
		f.request(f.owner, "POST", "", result{"host": host, "port": 443}, 400)
	}
	for _, bad := range []result{{"port": 0}, {"port": 65536}, {"port": 1.5}, {"port": "3128"}, {"remark": strings.Repeat("字", 129)}, {"username": "x\n"}, {"password": "p\r"}, {"country": "CN"}, {"protocol": "http"}} {
		body := proxyInput()
		for k, v := range bad {
			body[k] = v
		}
		f.request(f.owner, "POST", "", body, 400)
	}
	path := f.create()
	var clear bool
	chatMust(t, f.db.QueryRow(`SELECT password_cipher IS NULL OR position('proxy-secret'::bytea in password_cipher)>0 FROM proxies WHERE project_id=$1`, f.owner.Project).Scan(&clear))
	if clear || f.row()["has_password"] != true {
		t.Fatal("password not encrypted")
	}
	f.request(f.other, "POST", path+"/detect", result{"version": 1}, 404)
	for _, mode := range []string{"fail", "unsigned", "wrong-project", "wrong-host", "bad-country", "bad-protocol", "expired"} {
		f.adapter.verification = mode
		f.request(f.owner, "POST", path+"/detect", result{"version": 1}, 502)
	}
	if f.row()["detected_at"] != nil {
		t.Fatal("failed detection recorded")
	}
	f.adapter.verification = ""
	f.request(f.owner, "POST", path+"/detect", result{"version": 1}, 200)
	if f.adapter.lastPassword != "proxy-secret" {
		t.Fatal("wrong credential")
	}
	row := f.row()
	if row["detected_at"] == nil || row["country"] != "SG" || row["protocol"] != "socks5" {
		t.Fatal(row)
	}
	in := proxyInput()
	delete(in, "password")
	in["version"] = 1
	f.request(f.owner, "PUT", path, in, 409)
	in["version"], in["remark"] = 2, strings.Repeat("字", 128)
	f.request(f.owner, "PUT", path, in, 200)
	if f.row()["country"] != "SG" {
		t.Fatal("remark invalidated detection")
	}
	t.Setenv("FLOWDESK_PROXY_KEY", newID()+newID())
	f.service = f.handler(nil)
	f.request(f.owner, "POST", path+"/detect", result{"version": 3}, 503)
	in["version"], in["host"] = 3, "2606:4700:4700::1111"
	f.request(f.owner, "PUT", path, in, 400)
	in["password"] = ""
	f.request(f.owner, "PUT", path, in, 200)
	row = f.row()
	if row["country"] != "" || row["protocol"] != "" || row["has_password"] != false || row["detected_at"] != nil {
		t.Fatal(row)
	}
	f.request(f.owner, "POST", path+"/detect", result{"version": 4}, 200)
	if f.adapter.lastPassword != "" {
		t.Fatal("password not cleared")
	}
	chatMust(t, f.db.QueryRow(`SELECT EXISTS(SELECT FROM audit WHERE project_id=$1 AND (detail LIKE '%secret%' OR detail LIKE '%client%'))`, f.owner.Project).Scan(&clear))
	if clear {
		t.Fatal("credentials in audit log")
	}
}

func (f *proxyFixture) account(s Scope, channel, id string) {
	f.t.Helper()
	f.exec(`INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,status,secret_ref)
 VALUES ($1,$2,$3,'partner',$4,'Team','active','channel-secret')`, s.Project, id, channel, id+"-upstream-secret")
}
func (f *proxyFixture) post(path string, body result, want int) result {
	f.t.Helper()
	if body == nil {
		body = result{}
	}
	body["version"] = f.row()["version"]
	return f.request(f.owner, "POST", path, body, want)
}

func TestProxyBindingChannelsAndGrants(t *testing.T) {
	f := newProxyFixture(t, true)
	f.account(f.owner, "whatsapp", "wa")
	f.account(f.owner, "line", "ln")
	f.account(f.other, "line", "other")
	path := f.create()
	for _, target := range []result{{"channel": "line", "account_id": "wa"}, {"channel": "line", "account_id": "other"}} {
		f.post(path+"/bind", target, 409)
	}
	f.post(path+"/bind", result{"channel": "whatsapp_api", "account_id": "wa"}, 400)
	f.exec(`UPDATE channel_accounts SET expires_at=now() WHERE id='ln'`)
	f.post(path+"/bind", result{"channel": "line", "account_id": "ln"}, 409)
	if len(f.adapter.checks) != 0 {
		t.Fatal("invalid account reached provider")
	}
	f.exec(`UPDATE channel_accounts SET expires_at=NULL WHERE id='ln'`)
	f.adapter.onVerify = func() { f.exec(`UPDATE channel_accounts SET status='revoked',version=version+1 WHERE id='wa'`) }
	f.post(path+"/bind", result{"channel": "whatsapp", "account_id": "wa"}, 409)
	f.adapter.onVerify = nil
	f.exec(`UPDATE channel_accounts SET status='active',version=version+1 WHERE id='wa'`)
	f.adapter.verification = "wrong-account"
	f.post(path+"/bind", result{"channel": "telegram", "account_id": "tg"}, 502)
	if len(f.adapter.applies) != 0 || len(f.list()["bindings"].([]any)) != 0 {
		t.Fatal("assignment without verified grant")
	}
	f.adapter.verification = ""
	var ids []string
	for channel, account := range map[string]string{"whatsapp": "wa", "line": "ln", "telegram": "tg", "tiktok": "tt"} {
		target := result{"channel": channel, "account_id": account}
		out := f.post(path+"/bind", target, 200)
		if out["status"] != "bound" || f.adapter.lastPassword != "proxy-secret" {
			t.Fatal(out)
		}
		req := f.adapter.applies[len(f.adapter.applies)-1]
		if req.ProjectID != f.owner.Project || req.Channel != channel || req.AccountID != account || req.Host != "edge.example.com" || req.Action != "bind" {
			t.Fatal("wrong provider request")
		}
		if channel == "whatsapp" || channel == "line" {
			if req.AccountProvider != "partner" || req.ExternalID != account+"-upstream-secret" {
				t.Fatal("wrong hosted account reference")
			}
		}
		f.post(path+"/bind", target, 409)
		ids = append(ids, out["id"].(string))
	}
	row := f.row()
	if row["whatsapp"] != float64(1) || row["telegram"] != float64(1) || row["line"] != float64(1) || row["tiktok"] != float64(1) || row["total"] != float64(4) {
		t.Fatal(row)
	}
	accounts := f.list()["accounts"].([]any)
	if len(accounts) != 2 || accounts[0].(map[string]any)["eligible"] != false || accounts[1].(map[string]any)["eligible"] != false {
		t.Fatal(accounts)
	}
	f.request(f.owner, "DELETE", path, result{"version": row["version"]}, 409)
	edit := proxyInput()
	edit["version"] = row["version"]
	f.request(f.owner, "PUT", path, edit, 409)
	delete(edit, "password")
	edit["port"] = 80
	f.request(f.owner, "PUT", path, edit, 409)
	edit["port"], edit["remark"] = 65535, "备注"
	f.request(f.owner, "PUT", path, edit, 200)
	f.exec(`UPDATE channel_accounts SET status='revoked',secret_ref='' WHERE project_id=$1`, f.owner.Project)
	for _, id := range ids {
		out := f.post("/bindings/"+id+"/unbind", nil, 200)
		if out["status"] != "unbound" || f.adapter.lastPassword != "" {
			t.Fatal(out)
		}
	}
	if len(f.list()["bindings"].([]any)) != 0 || f.row()["total"] != float64(0) {
		t.Fatal("assignment not released")
	}
	f.request(f.owner, "DELETE", path, result{"version": f.row()["version"]}, 200)
}

func TestProxyMatchAndReconcile(t *testing.T) {
	f := newProxyFixture(t, true)
	in := proxyInput()
	in["channel"], in["account_id"] = "telegram", "account-id"
	f.adapter.verification = "unsigned"
	f.request(f.owner, "POST", "/match", in, 502)
	if len(f.list()["proxies"].([]any)) != 0 {
		t.Fatal("failed verification persisted")
	}
	f.adapter.verification = ""
	f.adapter.outcome = "uncertain"
	out := f.request(f.owner, "POST", "/match", in, 200)
	path := "/" + out["proxy_id"].(string)
	binding := "/bindings/" + out["id"].(string)
	if out["status"] != "binding" || f.row()["total"] != float64(0) || f.row()["country"] != "SG" {
		t.Fatal(out)
	}
	f.request(f.owner, "POST", "/match", in, 409)
	f.request(f.other, "POST", binding+"/query", result{"version": 2}, 404)
	f.request(f.agent, "POST", binding+"/query", result{"version": 2}, 403)
	f.request(f.owner, "POST", binding+"/query", result{"version": 1}, 409)
	f.post(binding+"/unbind", nil, 409)
	edit := proxyInput()
	edit["version"], edit["host"] = f.row()["version"], "next.example.com"
	f.request(f.owner, "PUT", path, edit, 409)
	f.request(f.owner, "DELETE", path, result{"version": f.row()["version"]}, 409)
	f.adapter.provider = "new-partner"
	f.service = f.handler(nil)
	f.post(binding+"/query", nil, 503)
	f.adapter.provider = "approved-test"
	f.service = f.handler(nil)
	for _, outcome := range []string{"unsigned", "wrong-request", "wrong-account", "pending", "uncertain"} {
		f.adapter.outcome = outcome
		if f.post(binding+"/query", nil, 200)["status"] != "binding" {
			t.Fatal("unverified receipt resolved")
		}
	}
	f.adapter.outcome = ""
	if f.post(binding+"/query", nil, 200)["status"] != "bound" || len(f.adapter.applies) != 1 {
		t.Fatal("duplicate application")
	}
	for _, q := range f.adapter.queries {
		if q != f.adapter.applies[0] {
			t.Fatal("wrong reconciliation reference")
		}
	}
	f.post(binding+"/query", nil, 409)
	f.adapter.outcome = "uncertain"
	if f.post(binding+"/unbind", nil, 200)["status"] != "unbinding" || f.row()["total"] != float64(1) {
		t.Fatal("uncertain reversal released")
	}
	f.request(f.owner, "DELETE", path, result{"version": f.row()["version"]}, 409)
	f.adapter.outcome = "rejected"
	if f.post(binding+"/query", nil, 200)["status"] != "rejected" || f.row()["total"] != float64(1) {
		t.Fatal("rejected unbind lost binding")
	}
	f.adapter.outcome = "wrong-account"
	f.post(binding+"/unbind", nil, 200)
	f.adapter.outcome = ""
	if f.post(binding+"/query", nil, 200)["status"] != "unbound" || f.row()["total"] != float64(0) {
		t.Fatal("confirmed removal not applied")
	}
	f.adapter.outcome = "rejected"
	if f.post(path+"/bind", result{"channel": "telegram", "account_id": "account-id"}, 200)["status"] != "rejected" || len(f.list()["bindings"].([]any)) != 0 {
		t.Fatal("rejected binding persisted")
	}
}

func TestProxyChangedDuringProviderRequest(t *testing.T) {
	f := newProxyFixture(t, true)
	f.account(f.owner, "whatsapp", "wa")
	path := f.create()
	f.adapter.onVerify = func() {
		edit := proxyInput()
		edit["version"], edit["host"] = 1, "second.example.com"
		f.request(f.owner, "PUT", path, edit, 200)
	}
	target := result{"channel": "whatsapp", "account_id": "wa"}
	f.post(path+"/bind", target, 409)
	if f.row()["detected_at"] != nil || len(f.adapter.applies) > 0 {
		t.Fatal("stale verification applied to edited proxy")
	}
	f.adapter.onVerify = nil
	f.adapter.onApply = func() {
		f.exec(`UPDATE channel_accounts SET expires_at=now() WHERE id='wa'`)
	}
	f.post(path+"/bind", target, 409)
	bindings := f.list()["bindings"].([]any)
	if len(bindings) != 1 || bindings[0].(map[string]any)["status"] != "binding" || f.row()["total"] != float64(0) {
		t.Fatal("expired grant activated")
	}
	f.request(f.owner, "DELETE", path, result{"version": f.row()["version"]}, 409)
	f.exec(`UPDATE channel_accounts SET expires_at=now()+interval '1 hour',version=version+1 WHERE id='wa'`)
	binding := "/bindings/" + bindings[0].(map[string]any)["id"].(string)
	if f.post(binding+"/query", nil, 200)["status"] != "bound" || len(f.adapter.applies) != 1 {
		t.Fatal("recovery resubmitted the binding")
	}
}

func TestProxyManualMatchReusesOnlyExactCredentials(t *testing.T) {
	f := newProxyFixture(t, true)
	path := f.create()
	in := proxyInput()
	in["host"], in["remark"], in["channel"], in["account_id"] = "edge.example.com", "discarded", "telegram", "tg"
	for _, candidate := range []any{"incorrect", "", nil} {
		in["password"] = candidate
		f.request(f.owner, "POST", "/match", in, 409)
	}
	delete(in, "password")
	f.request(f.owner, "POST", "/match", in, 409)
	if len(f.adapter.checks) != 0 || f.row()["version"] != float64(1) {
		t.Fatal("mismatch touched provider or configuration")
	}
	in["password"] = "proxy-secret"
	out := f.request(f.owner, "POST", "/match", in, 200)
	if out["status"] != "bound" || out["proxy_id"] != path[1:] || f.adapter.lastPassword != "proxy-secret" {
		t.Fatal("manual match did not reuse exact proxy")
	}
	in["channel"], in["account_id"] = "tiktok", "tt"
	out = f.request(f.owner, "POST", "/match", in, 200)
	row := f.row()
	if out["proxy_id"] != path[1:] || row["remark"] != "测试" || row["total"] != float64(2) || row["telegram"] != float64(1) || row["tiktok"] != float64(1) {
		t.Fatal(row)
	}
	in["account_id"] = "other-account"
	delete(in, "password")
	other := f.request(f.other, "POST", "/match", in, 200)
	if other["proxy_id"] == path[1:] || f.adapter.lastPassword != "" || f.row()["total"] != float64(2) {
		t.Fatal("manual match crossed projects")
	}
	in["account_id"] = "another"
	in["password"] = "not-empty"
	f.request(f.other, "POST", "/match", in, 409)
	in["password"] = ""
	reused := f.request(f.other, "POST", "/match", in, 200)
	if reused["proxy_id"] != other["proxy_id"] || f.adapter.lastPassword != "" {
		t.Fatal("anonymous match did not reuse proxy")
	}
}
