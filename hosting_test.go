package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type hostingFake struct {
	meter                  hostingMeter
	authorization          string
	t                      *testing.T
	app                    *App
	apply, lookups, quotes atomic.Int32
	reply                  func(hostingCommand) (hostingReceipt, error)
}

func (p *hostingFake) Authorization() string { return p.authorization }
func (p *hostingFake) Quote(_ context.Context, a HostedAccount) (hostingQuote, error) {
	p.quotes.Add(1)
	return hostingQuote{hostingMeter: p.meter, Ref: "internal-quote", Rate: "v1", Limit: 70, ValidUntil: time.Now().Add(time.Minute), Expires: time.Now().Add(time.Hour)}, nil
}
func (p *hostingFake) Apply(ctx context.Context, c hostingCommand) (hostingReceipt, error) {
	p.apply.Add(1)
	var held int
	if err := p.app.db.QueryRowContext(ctx, `SELECT reserved FROM credit_holds WHERE project_id=$1 AND ref=$2 AND charged IS NULL`, c.Account.ProjectID, "hosting:"+c.TaskID).Scan(&held); err != nil || held != 70 {
		p.t.Errorf("provider reached without committed hold: %d %v", held, err)
	}
	return p.reply(c)
}
func (p *hostingFake) Lookup(_ context.Context, c hostingCommand) (hostingReceipt, error) {
	p.lookups.Add(1)
	return p.reply(c)
}
func hostingReply(c hostingCommand) (hostingReceipt, error) {
	status := map[string]string{"start": "running", "resume": "running", "pause": "paused", "stop": "stopped"}[c.Action]
	r := hostingReceipt{Verified: true, Project: c.Account.ProjectID, ExternalID: c.Account.ExternalID, TaskID: c.TaskID, RequestID: c.RequestID, Action: c.Action, Provider: c.Provider, ID: "receipt-" + c.RequestID, Status: status}
	if status == "stopped" {
		cost := int64(48)
		r.Actual = &cost
		units := int64(48)
		r.ActualUnits = &units
	}
	return r, nil
}

type hostingFixture struct {
	t      *testing.T
	a      *App
	s      Scope
	fake   *hostingFake
	h      *http.ServeMux
	cookie string
}

func newHostingFixture(t *testing.T) *hostingFixture {
	a := testApp(t)
	s := testProject(t, a)
	f := &hostingFixture{t: t, a: a, s: s, h: http.NewServeMux(), cookie: newID() + newID(), fake: &hostingFake{meter: hostingMeter{Unit: "quota", MaxUnits: 70, UnitPrice: 1}, authorization: "customer_owned", app: a, t: t, reply: hostingReply}}
	f.exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 day')", sum(f.cookie), s.User)
	f.exec("INSERT INTO credit_accounts(project_id,balance) VALUES($1,100)", s.Project)
	for _, ch := range []string{"whatsapp", "line", "whatsapp_api"} {
		f.exec(`INSERT INTO channel_accounts(project_id,id,provider,channel,external_id,name,status,secret_ref) VALUES ($1,$2,'test',$2,$3,'Channel','active','vault-only')`, s.Project, ch, newID())
	}
	(&hostingService{App: a, adapters: map[string]hostingAdapter{"test": f.fake}}).registerHosting(f.h)
	return f
}
func (f *hostingFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.a.db.Exec(query, args...); err != nil {
		f.t.Fatal(err)
	}
}
func (f *hostingFixture) http(path string, body any) (int, string) {
	method := "POST"
	if body == nil {
		method = "GET"
	}
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(method, "/api/projects/"+f.s.Project+"/hosting"+path, bytes.NewReader(b))
	r.AddCookie(&http.Cookie{Name: "desk_session", Value: f.cookie})
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}
func (f *hostingFixture) call(path string, body any, code int) result {
	f.t.Helper()
	got, b := f.http(path, body)
	if got != code || strings.Contains(b, "vault-only") || strings.Contains(b, "internal-quote") {
		f.t.Fatalf("%s got %d %s", path, got, b)
	}
	var out result
	if err := json.Unmarshal([]byte(b), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}
func (f *hostingFixture) quote(account string) (string, result) {
	f.t.Helper()
	out := f.call("/quote", result{"account_id": account}, 200)
	q := out["quote"].(map[string]any)
	return "/" + out["id"].(string), result{"request_id": newID(), "limit": q["limit"], "unit_name": q["unit_name"], "max_units": q["max_units"], "unit_price": q["unit_price"], "expires_at": q["expires_at"], "confirm_hosting": true}
}
func (f *hostingFixture) balance(balance, held int) {
	f.t.Helper()
	var b, h int
	if err := f.a.db.QueryRow("SELECT balance,held FROM credit_accounts WHERE project_id=$1", f.s.Project).Scan(&b, &h); err != nil || b != balance || held != h {
		f.t.Fatalf("credits = %d/%d, want %d/%d (%v)", b, h, balance, held, err)
	}
}

func TestHostingLifecycle(t *testing.T) {
	f := newHostingFixture(t)
	items := f.call("", nil, 200)["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["task"] != nil {
		t.Fatal(items)
	}
	path, start := f.quote("whatsapp")
	f.balance(100, 0)
	start["limit"] = 69
	f.call(path+"/start", start, 409)
	start["limit"] = 70
	start["confirm_hosting"] = false
	f.call(path+"/start", start, 409)
	start["confirm_hosting"] = true
	valid := start["expires_at"]
	start["expires_at"] = time.Now().Add(time.Hour * 2)
	f.call(path+"/start", start, 409)
	start["expires_at"] = valid
	if out := f.call(path+"/start", start, 200); out["status"] != "running" {
		t.Fatal(out)
	}
	f.balance(30, 70)
	f.call(path+"/start", start, 200)
	f.call("/quote", result{"account_id": "whatsapp"}, 409)
	f.call(path+"/pause", result{"request_id": start["request_id"]}, 409)
	f.call(path+"/resume", result{"request_id": "resume"}, 409)
	for _, a := range []string{"pause", "resume", "stop"} {
		r := f.call(path+"/"+a, result{"request_id": a}, 200)
		expected := map[string]string{"pause": "paused", "resume": "running", "stop": "stopped"}
		if r["status"] != expected[a] {
			t.Fatal(r)
		}
	}
	if out := f.call(path+"/stop", result{"request_id": "stop"}, 200); out["charged"] != float64(48) || out["actual_units"] != float64(48) {
		t.Fatal(out)
	}
	f.call(path+"/reconcile", result{}, 200)
	if f.fake.apply.Load() != 4 || f.fake.lookups.Load() != 0 {
		t.Fatal("duplicate dispatch")
	}
	f.balance(52, 0)
	events := f.call(path+"/events", nil, 200)["items"].([]any)
	if len(events) != 8 || events[0].(map[string]any)["charged"] != float64(48) {
		t.Fatal(events)
	}
	items = f.call("", nil, 200)["items"].([]any)
	if items[1].(map[string]any)["task"].(map[string]any)["status"] != "stopped" {
		t.Fatal(items)
	}
}

func TestHostingUnknownRecovery(t *testing.T) {
	f := newHostingFixture(t)
	path, input := f.quote("line")
	f.fake.reply = func(c hostingCommand) (hostingReceipt, error) { return hostingReceipt{}, context.DeadlineExceeded }
	if r := f.call(path+"/start", input, 200); r["status"] != "unknown" {
		t.Fatal(r)
	}
	f.call(path+"/start", input, 200)
	f.call(path+"/stop", result{"request_id": "stop"}, 409)
	f.call(path+"/reconcile", result{"charged": 0}, 400)
	for _, mode := range []string{"other", "excess", "missing", "unverified", "negative", "provider", "key", "mismatch", "absent"} {
		f.fake.reply = func(c hostingCommand) (hostingReceipt, error) {
			r, _ := hostingReply(c)
			cost := int64(48)
			r.Status, r.Actual = "stopped", &cost
			units := int64(48)
			r.ActualUnits = &units
			switch mode {
			case "other":
				r.Project = "other"
			case "absent":
				r.ActualUnits = nil
			case "mismatch":
				units = 49
			case "excess":
				units = 71
				cost = 71
			case "negative":
				cost = -1
			case "missing":
				r.Actual = nil
			case "unverified":
				r.Verified = false
			case "provider":
				r.Provider = "other"
			case "key":
				r.RequestID = "another"
			}
			return r, nil
		}
		if r := f.call(path+"/reconcile", result{}, 200); r["status"] != "unknown" {
			t.Fatal(mode, r)
		}
		f.balance(30, 70)
	}
	f.fake.reply = hostingReply
	if r := f.call(path+"/reconcile", result{}, 200); r["status"] != "running" {
		t.Fatal(r)
	}
	f.exec("UPDATE channel_accounts SET status='revoked', secret_ref='' WHERE project_id=$1", f.s.Project)
	f.call(path+"/stop", result{"request_id": "s"}, 200)
	f.balance(52, 0)
	if f.fake.apply.Load() != 2 || f.fake.lookups.Load() != 10 {
		t.Fatal("unsafe replay")
	}
}

func TestHostingConcurrentStarts(t *testing.T) {
	f := newHostingFixture(t)
	a, x := f.quote("line")
	b, y := f.quote("whatsapp")
	results := make(chan int, 2)
	for path, data := range map[string]result{a: x, b: y} {
		go func() { code, _ := f.http(path+"/start", data); results <- code }()
	}
	n, m := <-results, <-results
	if !(n == 200 && m == 409 || n == 409 && m == 200) || f.fake.apply.Load() != 1 {
		t.Fatalf("statuses %d, %d", n, m)
	}
	f.balance(30, 70)
}

func TestHostingEligibilityAndRejection(t *testing.T) {
	f := newHostingFixture(t)
	f.call("/quote", result{"account_id": "whatsapp_api"}, 404)
	p, x := f.quote("line")
	f.exec("UPDATE channel_accounts SET version=version+1 WHERE project_id=$1", f.s.Project)
	f.call(p+"/start", x, 409)
	p, x = f.quote("line")
	f.exec("UPDATE hosting_quotes SET valid_until=now()-interval '1 day' WHERE project_id=$1", f.s.Project)
	f.call(p+"/start", x, 409)
	if f.fake.apply.Load() != 0 {
		t.Fatal("stale quote")
	}
	p, x = f.quote("line")
	f.fake.reply = func(c hostingCommand) (hostingReceipt, error) {
		r, _ := hostingReply(c)
		r.Status = "rejected"
		r.Actual = new(int64)
		r.ActualUnits = new(int64)
		return r, nil
	}
	if r := f.call(p+"/start", x, 200); r["status"] != "rejected" || r["charged"] != float64(0) {
		t.Fatal(r)
	}
	f.balance(100, 0)
	f.fake.reply = hostingReply
	p, x = f.quote("line")
	f.call(p+"/start", x, 200)
	f.call(p+"/pause", result{"request_id": "p"}, 200)
	f.exec("UPDATE channel_accounts SET expires_at=now()-interval '1 day' WHERE project_id=$1", f.s.Project)
	f.call(p+"/resume", result{"request_id": "r"}, 409)
	f.call("/quote", result{"account_id": "whatsapp"}, 409)
	f.exec("UPDATE channel_accounts SET expires_at=NULL,status='offline' WHERE project_id=$1", f.s.Project)
	f.call(p+"/resume", result{"request_id": "r"}, 409)
	f.call(p+"/stop", result{"request_id": "stop"}, 200)
	f.balance(52, 0)
}

func TestHostingAccessAndNoAdapter(t *testing.T) {
	f := newHostingFixture(t)
	p, x := f.quote("line")
	scope := f.s
	other := testProject(t, f.a)
	f.exec("INSERT INTO members VALUES($1,$2,'owner')", other.Project, f.s.User)
	f.s.Project = other.Project
	f.call(p+"/start", x, 404)
	f.call("/quote", result{"account_id": "line"}, 404)
	f.s = scope
	f.h = http.NewServeMux()
	f.a.hostingRoutes(f.h)
	f.call("/quote", result{"account_id": "line"}, 503)
	f.call(p+"/start", x, 503)
	f.exec("UPDATE members SET role='agent' WHERE project_id=$1", scope.Project)
	f.call("", nil, 403)
	f.call("/quote", result{"account_id": "line"}, 403)
	f.call(p+"/start", x, 403)
	f.call(p+"/events", nil, 403)
	f.balance(100, 0)
}

func TestHostingPendingReplayAndLateReceipt(t *testing.T) {
	f := newHostingFixture(t)
	path, input := f.quote("line")
	waiting, unblock := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	f.fake.reply = func(c hostingCommand) (hostingReceipt, error) {
		r, _ := hostingReply(c)
		if first.CompareAndSwap(false, true) {
			close(waiting)
			<-unblock
			return r, nil
		}
		r.Status = "stopped"
		cost := int64(48)
		r.Actual = &cost
		units := int64(48)
		r.ActualUnits = &units
		return r, nil
	}
	done := make(chan int, 1)
	go func() { status, _ := f.http(path+"/start", input); done <- status }()
	select {
	case <-waiting:
	case status := <-done:
		t.Fatalf("provider not reached, status %d", status)
	case <-time.After(15 * time.Second):
		close(unblock)
		t.Fatal("provider not reached")
	}
	defer func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	}()
	f.balance(30, 70)
	second := *f
	second.h = http.NewServeMux()
	(&hostingService{App: f.a, adapters: map[string]hostingAdapter{"test": f.fake}}).registerHosting(second.h)
	if r := second.call(path+"/start", input, 200); r["status"] != "pending" {
		t.Fatal(r)
	}
	if r := second.call(path+"/reconcile", result{}, 200); r["status"] != "stopped" {
		t.Fatal(r)
	}
	close(unblock)
	if <-done != 200 {
		t.Fatal("late response failed")
	}
	if r := second.call(path+"/start", input, 200); r["status"] != "stopped" || r["charged"] != float64(48) {
		t.Fatal(r)
	}
	f.balance(52, 0)
	if f.fake.apply.Load() != 1 || f.fake.lookups.Load() != 1 {
		t.Fatal("replayed dispatch")
	}
}

func TestHostingOnlyStartRejectionReleases(t *testing.T) {
	f := newHostingFixture(t)
	path, start := f.quote("line")
	f.call(path+"/start", start, 200)
	f.fake.reply = func(c hostingCommand) (hostingReceipt, error) {
		r, _ := hostingReply(c)
		r.Status = "rejected"
		r.Actual = new(int64)
		r.ActualUnits = new(int64)
		return r, nil
	}
	if r := f.call(path+"/pause", result{"request_id": "pause"}, 200); r["status"] != "running" || r["outcome"] != "rejected" {
		t.Fatal(r)
	}
	f.balance(30, 70)
	f.fake.reply = hostingReply
	f.call(path+"/stop", result{"request_id": "stop"}, 200)
	f.balance(52, 0)
	f.exec("UPDATE channel_accounts SET secret_ref='' WHERE project_id=$1", f.s.Project)
	f.call("/quote", result{"account_id": "line"}, 409)
}

func TestHostingFixedQuota(t *testing.T) {
	f := newHostingFixture(t)
	f.fake.authorization = "platform_credentials"
	f.call("/quote", result{"account_id": "line"}, 503)
	if f.fake.quotes.Load() != 0 {
		t.Fatal("unauthorized provider")
	}
	f.fake.authorization = "authorized_third_party"
	f.fake.meter = hostingMeter{Unit: "quota", MaxUnits: 35, UnitPrice: 2}
	f.call("/quote", result{"account_id": "line"}, 409)
	f.fake.meter = hostingMeter{Unit: "quota", MaxUnits: 70, UnitPrice: 1}
	path, x := f.quote("line")
	x["unit_price"] = 2
	f.call(path+"/start", x, 409)
	x["unit_price"] = 1
	x["max_units"] = 71
	f.call(path+"/start", x, 409)
	f.balance(100, 0)
	x["max_units"] = 70
	f.call(path+"/start", x, 200)
	f.balance(30, 70)
	f.call(path+"/stop", result{"request_id": "stop"}, 200)
	f.balance(52, 0)
	items := f.call("", nil, 200)["items"].([]any)
	task := items[0].(map[string]any)["task"].(map[string]any)
	if task["actual_units"] != float64(48) || task["charged"] != float64(48) || task["max_units"] != float64(70) || task["unit_price"] != float64(1) {
		t.Fatal(task)
	}
}
