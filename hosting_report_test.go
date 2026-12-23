package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHostingReport(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	tok, peer := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(tok), s.User, sum(peer), other.User)
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	for _, owner := range []Scope{s, other} {
		exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", owner.Project)
		exec("INSERT INTO credit_accounts(project_id) VALUES($1)", owner.Project)
		exec(`INSERT INTO channel_accounts(project_id,id,name,channel,provider,external_id,secret_ref,status) VALUES
		($1,'wa','WA','whatsapp','p',$2,'private-secret','active'),($1,'line','LINE','line','p',$3,'private-secret','active')`, owner.Project, newID(), newID())
	}
	exec("UPDATE channel_accounts SET name='Foreign' WHERE project_id=$1", other.Project)
	add := func(owner Scope, id, account, status, start string, finish, charged any) {
		t.Helper()
		exec(`INSERT INTO hosting_quotes(project_id,id,account_id,account_version,user_id,provider,quote_ref,rate_version,reserved,valid_until,expires_at,unit_name,max_units,unit_price)
		 VALUES($1,$2,$3,1,$4,'p','private-ref','v1',70,now(),now(),'quota',70,1)`, owner.Project, id, account, owner.User)
		exec(`INSERT INTO credit_holds(project_id,ref,user_id,feature,rate_version,reserved,charged,created_at,finished_at)
		VALUES($1,$2,$3,'hosting','v1',70,$4,$5,$6)`, owner.Project, id, owner.User, charged, start, finish)
		exec(`INSERT INTO hosting_tasks(project_id,id,account_id,user_id,provider,rate_version,reserved,hold_ref,status,action,request_id,created_at,finished_at,charged,expires_at,unit_name,max_units,unit_price,actual_units)
		VALUES($1,$2,$3,$4,'p','v1',70,$2,$5,'start',$2,$6,$7,$8,now(),'quota',70,1,$8)`, owner.Project, id, account, owner.User, status, start, finish, charged)
	}
	for _, owner := range []Scope{s, other} {
		add(owner, "cross", "wa", "stopped", "2025-03-09 04:59:59Z", "2025-03-09 05:00:00Z", 48)
		exec(`INSERT INTO hosting_events(project_id,task_id,user_id,action,status,request_id,receipt,charged,created_at)
		SELECT $1,'cross',$2,'reconcile','stopped','same','duplicate',48,'2025-03-09 05:00Z' FROM generate_series(1,2)`, owner.Project, owner.User)
	}
	exec("UPDATE hosting_events SET receipt='Foreign' WHERE project_id=$1", other.Project)
	add(s, "unknown", "line", "unknown", "2025-03-10 03:59:59Z", nil, nil)
	add(s, "rejected", "wa", "rejected", "2025-03-10 04:00Z", "2025-03-10 04:01Z", 0)

	mux := http.NewServeMux()
	a.hostingReportRoutes(mux)
	type metrics struct {
		Tasks, Accounts, Started, Stopped, Rejected, Unknown int
		Opening, Held, Settled, Released, Closing, Cost      string
		Confirmed                                            int
	}
	type item struct {
		ID                string
		Charged, Released *int
		Actual            *int `json:"actual_units"`
		Period            *int `json:"period_cost"`
		Events            []struct{ Receipt string }
	}
	type response struct {
		Count    int
		Timezone string
		Report   struct {
			Summary   metrics
			ByAccount []metrics `json:"by_account"`
			Trend     []metrics
			Items     []item
		}
	}
	call := func(token, project, query string, export bool, want int) response {
		t.Helper()
		method, path := "GET", "/api/projects/"+project+"/reports/hosting"
		if export {
			method, path = "POST", path+"/export"
		}
		r := httptest.NewRequest(method, path+"?"+query, nil)
		r.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want || strings.Contains(w.Body.String(), "Foreign") || strings.Contains(w.Body.String(), "private-") {
			t.Fatal(w.Code, w.Body.String())
		}
		var out response
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const day = "from=2025-03-09&to=2025-03-09"
	read := func(query string) response { return call(tok, s.Project, query, false, 200) }
	got := read(day)
	if got.Timezone != "America/New_York" || got.Count != 2 || len(got.Report.ByAccount) != 2 || len(got.Report.Trend) != 1 ||
		got.Report.Summary != (metrics{2, 2, 1, 1, 0, 1, "70", "70", "48", "22", "70", "48", 0}) || got.Report.Trend[0] != got.Report.Summary {
		t.Fatal(got)
	}
	cross := read(day + "&account=wa").Report.Items[0]
	if cross.ID != "cross" || len(cross.Events) != 2 || cross.Events[0].Receipt != "duplicate" || *cross.Actual != 48 || *cross.Period != 48 || *cross.Released != 22 {
		t.Fatal(cross)
	}
	unknown := read(day + "&status=unknown").Report.Items[0]
	if unknown.Charged != nil || unknown.Released != nil || unknown.Period != nil || unknown.Actual != nil {
		t.Fatal(unknown)
	}
	if m := read(day + "&basis=start").Report.Summary; m.Cost != "0" || m.Settled != "48" || m.Released != "22" {
		t.Fatal(m)
	}
	if m := read("from=2025-03-08&to=2025-03-08&basis=start").Report.Summary; m.Cost != "48" || m.Closing != "70" || m.Settled != "0" {
		t.Fatal(m)
	}
	multi := read("from=2025-03-08&to=2025-03-10").Report
	if len(multi.Trend) != 3 || multi.Trend[2].Rejected != 1 || multi.Trend[2].Released != "70" || multi.Summary.Cost != "48" {
		t.Fatal(multi)
	}
	if empty := read(day + "&status=paused"); empty.Count != 0 || empty.Report.Summary.Cost != "0" || len(empty.Report.Trend) != 1 {
		t.Fatal(empty)
	}
	call(peer, s.Project, day, false, 403)
	call(peer, s.Project, day, true, 403)
	call(tok, other.Project, day, false, 403)
	call(tok, s.Project, day+"&account=absent", false, 404)
	for _, bad := range []string{"days=367", "page=0", "basis=other", "status=other", "from=bad", "from=2025-03-10&to=2025-03-09", "from=2999-01-01&to=2999-01-01"} {
		call(tok, s.Project, bad, false, 400)
	}
	for range 26 {
		add(s, newID(), "wa", "stopped", "2025-03-09 06:00Z", "2025-03-09 07:00Z", 1)
	}
	if len(read(day+"&page=2").Report.Items) != 3 {
		t.Fatal("wrong page size")
	}
	export := call(tok, s.Project, day+"&account=wa&page=2", true, 200)
	if len(export.Report.Items) != 27 || export.Report.Summary.Cost != "74" {
		t.Fatal(export)
	}
	var audits int
	if err := a.db.QueryRow("SELECT count(*) FROM audit WHERE action='hosting.export' AND project_id=$1 AND actor_id=$2 AND detail::jsonb->>'tasks'='27'", s.Project, s.User).Scan(&audits); err != nil || audits != 1 {
		t.Fatal(audits, err)
	}
	// The ledger can close just before midnight and the task a moment later.
	// New York's November 2 spans 25 hours, including both 01:30s.
	add(s, "fall", "wa", "stopped", "2025-11-02 04:00Z", "2025-11-03 05:00Z", 39)
	exec(`INSERT INTO hosting_events(project_id,task_id,user_id,action,status,request_id,receipt,created_at) VALUES
	($1,'fall',$2,'start','running','go','confirmed','2025-11-02 05:30Z'),
	($1,'fall',$2,'reconcile','running','go','confirmed','2025-11-02 06:30Z')`, s.Project, s.User)
	exec(`UPDATE credit_holds SET finished_at='2025-11-03 04:59:59.8Z' WHERE project_id=$1 AND ref='fall'`, s.Project)
	exec(`INSERT INTO credit_ledger(project_id,kind,hold_ref,delta,held_delta,balance,held,created_at) VALUES
	($1,'hold','fall',-70,70,0,70,'2025-11-02 03:59:59.9Z'),
	($1,'settle','fall',31,-70,31,0,'2025-11-03 04:59:59.9Z')`, s.Project)
	fall := read("from=2025-11-01&to=2025-11-03&account=wa").Report.Trend
	if len(fall) != 3 || fall[0].Closing != "70" || fall[0].Started != 0 || fall[1].Opening != "70" ||
		fall[1].Started != 1 || fall[1].Confirmed != 1 || fall[1].Settled != "39" || fall[1].Released != "31" || fall[1].Closing != "0" ||
		fall[2].Stopped != 1 || fall[2].Cost != "0" {
		t.Fatal(fall)
	}
	if len(read("").Report.Trend) != 7 || len(read("days=30").Report.Trend) != 30 {
		t.Fatal("invalid shortcut window")
	}
}
