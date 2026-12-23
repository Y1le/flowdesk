package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCampaignsOwnerScopeAndLocalTime(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`INSERT INTO members VALUES ($1,$2,'owner')`, other.Project, s.User)
	run(`INSERT INTO chat_contacts(project_id,id,name,tags)
   VALUES ($1,'one','A','{vip,vip}'),($1,'two','B','{}'),($2,'one','C','{vip}')`, s.Project, other.Project)
	token := newID() + newID()
	run(`INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')`, sum(token), s.User)
	mux := http.NewServeMux()
	a.campaignRoutes(mux)
	call := func(method, p, suffix, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/projects/"+p+"/campaigns"+suffix, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s expected %d got %d %s", method, suffix, want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := `{"request_id":"sample","title":"Hello","tag":"vip","body":"Text","planned_local":"2031-06-01T15:10"}`
	create := call("POST", s.Project, "", body, 200)
	if create != call("POST", s.Project, "", body, 200) {
		t.Fatal("duplicate draft")
	}
	var row struct{ ID string }
	if err := json.Unmarshal([]byte(create), &row); err != nil || row.ID == "" {
		t.Fatal(create)
	}
	suffix := "/" + row.ID
	call("POST", s.Project, "", strings.Replace(body, "2031-06-01", "2031-06-31", 1), 400)
	call("POST", s.Project, "", strings.Replace(body, "vip", "absent", 1), 409)
	call("DELETE", other.Project, suffix+"?version=1", "", 409)
	if strings.Contains(call("GET", other.Project, "", "", 200), row.ID) {
		t.Fatal("foreign draft visible")
	}
	run(`UPDATE projects SET timezone='UTC' WHERE id=$1`, s.Project)
	var list struct {
		Drafts   []campaignDraft
		Counts   map[string]int
		Delivery bool `json:"delivery_enabled"`
	}
	if err := json.Unmarshal([]byte(call("GET", s.Project, "", "", 200)), &list); err != nil {
		t.Fatal(err)
	}
	if list.Delivery || list.Counts[""] != 2 || list.Counts["vip"] != 1 || len(list.Drafts) != 1 || list.Drafts[0].Planned != "2031-06-01T07:10" || list.Drafts[0].Recipients != 1 {
		t.Fatal(list)
	}
	update := `{"title":"Updated","body":"New message","version":1}`
	call("PATCH", other.Project, suffix, update, 409)
	call("PATCH", s.Project, suffix, update, 200)
	call("PATCH", s.Project, suffix, update, 409)
	call("DELETE", s.Project, suffix+"?version=1", "", 409)
	call("DELETE", s.Project, suffix+"?version=2", "", 200)
	if strings.Contains(call("GET", s.Project, "", "", 200), row.ID) {
		t.Fatal("delete failed")
	}
	run(`UPDATE members SET role='agent' WHERE project_id=$1`, s.Project)
	call("GET", s.Project, "", "", 403)
	call("POST", s.Project, "", body, 403)
	var n int
	if err := a.db.QueryRow(`SELECT count(*) FROM chat_messages`).Scan(&n); err != nil || n != 0 {
		t.Fatal("draft generated messages", n, err)
	}
}

type campaignStub struct {
	permissions map[string]string
	sent        []campaignDelivery
}

func (f *campaignStub) Consent(_ context.Context, project, account string, contacts []string) (map[string]string, error) {
	return f.permissions, nil
}
func (f *campaignStub) Submit(_ context.Context, d campaignDelivery) (string, error) {
	f.sent = append(f.sent, d)
	return "test-receipt", nil
}
func TestCampaignRecurrenceAndAuthorization(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	exec := func(q string, v ...any) {
		t.Helper()
		if _, err := a.db.Exec(q, v...); err != nil {
			t.Fatal(err)
		}
	}
	token := newID() + newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour')", sum(token), s.User)
	exec("INSERT INTO members VALUES ($1,$2,'owner')", other.Project, s.User)
	exec("UPDATE projects SET timezone='UTC' WHERE id=$1", s.Project)
	exec(`INSERT INTO channel_accounts(project_id,id,channel,provider,external_id,name,status) VALUES($1,'ac','whatsapp','fixture','a','Test','active')`, s.Project)
	exec(`INSERT INTO wa_people(project_id,account_id,id,external_id,name,tags)
  SELECT $1,'ac',id,id,id,'{vip,vip}' FROM unnest(ARRAY['allow','stop','lapse','missing','remove']) AS id`, s.Project)
	exec(`INSERT INTO broadcast_templates(project_id,id,created_by,request_id,category,language,title,body)
 VALUES($1,'t',$2,'t','marketing','en','A','Snapshot')`, s.Project, s.User)
	mux := http.NewServeMux()
	a.campaignRoutes(mux)
	call := func(method, project, suffix string, body any, want int) string {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/projects/"+project+"/campaigns"+suffix, strings.NewReader(string(raw)))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: token})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: want %d got %d: %s", method, suffix, want, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	plan := result{"request_id": "daily", "title": "Recurring", "variants": []campaignVariant{{ID: "t", Version: 1}}, "planned_local": "2099-03-01T10:00", "recurrence": "daily", "account_id": "ac", "tag": "vip"}
	call("POST", other.Project, "", plan, 409)
	var out struct{ ID string }
	raw := call("POST", s.Project, "", plan, 200)
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	id := "/" + out.ID
	list := func(view string) []campaignDraft {
		t.Helper()
		var response struct{ Drafts []campaignDraft }
		if err := json.Unmarshal([]byte(call("GET", s.Project, "?view="+view, nil, 200)), &response); err != nil {
			t.Fatal(err)
		}
		return response.Drafts
	}
	if len(list("recurring")) != 1 || len(list("broadcasts")) != 0 || list("recurring")[0].Recipients != 5 {
		t.Fatal("incorrect filters or duplicated contacts")
	}
	action := func(version int) result { return result{"version": version, "timezone": "UTC"} }
	call("POST", s.Project, id+"/schedule", result{"version": 1, "timezone": "Asia/Shanghai"}, 409)
	call("POST", s.Project, id+"/schedule", action(1), 200)
	call("POST", s.Project, id+"/schedule", action(1), 409)
	call("POST", s.Project, "/batch", result{"action": "pause", "items": []campaignRef{{out.ID, 2}, {"z", 1}}}, 409)
	if list("recurring")[0].Status != "scheduled" {
		t.Fatal("partial batch")
	}
	call("POST", s.Project, id+"/pause", action(2), 200)
	now := time.Date(2099, 3, 1, 10, 0, 0, 0, time.UTC)
	tick := func(at time.Time, want bool) {
		t.Helper()
		if found, err := a.runCampaignOccurrence(context.Background(), at); err != nil || found != want {
			t.Fatalf("found %v, error %v", found, err)
		}
	}
	tick(now, false)
	call("POST", s.Project, id+"/schedule", action(3), 200)
	exec("UPDATE broadcast_templates SET body='Changed',version=2 WHERE project_id=$1", s.Project)
	tick(now.Add(-time.Second), false)
	var wg sync.WaitGroup
	var winners int
	var lock sync.Mutex
	for range 8 {
		wg.Go(func() {
			found, err := a.runCampaignOccurrence(context.Background(), now)
			if err != nil {
				t.Error(err)
			}
			if found {
				lock.Lock()
				winners++
				lock.Unlock()
			}
		})
	}
	wg.Wait()
	if winners != 1 {
		t.Fatal(winners)
	}
	row := list("recurring")[0]
	if row.Runs != 1 || row.Next == nil || !row.Next.Equal(now.AddDate(0, 0, 1)) {
		t.Fatal(row)
	}
	hist := func() string { return call("GET", s.Project, id+"/occurrences", nil, 200) }
	if h := hist(); !strings.Contains(h, "delivery_disabled") || !strings.Contains(h, "Snapshot") || strings.Contains(h, "Changed") {
		t.Fatal(h)
	}
	call("POST", s.Project, id+"/pause", action(5), 200)
	grant := func(version int) result { return result{"version": version, "timezone": "UTC", "authorize": true} }
	call("POST", s.Project, id+"/schedule", grant(6), 503)
	f := &campaignStub{permissions: map[string]string{"allow": "granted", "stop": "unsubscribed", "lapse": "granted", "remove": "granted"}}
	a.campaignProvider = f
	exec("UPDATE wa_people SET one_id='same-person' WHERE project_id=$1 AND id='allow'", s.Project)
	exec(`INSERT INTO wa_people(project_id,account_id,id,external_id,name,tags,one_id) VALUES($1,'ac','copy','copy','Duplicate','{vip}','same-person')`, s.Project)
	f.permissions["copy"] = "granted"
	exec(`UPDATE wa_people SET phone='+1 (202) 555-0101' WHERE project_id=$1 AND id='stop'`, s.Project)
	exec(`INSERT INTO wa_people(project_id,account_id,id,external_id,name,tags,phone,one_id)
 VALUES ($1,'ac','hidden','a','Alias','{vip}','0012025550101','group'),
 ($1,'ac','join','b','Joined','{vip}','',' GROUP '),
 ($1,'ac','allow-copy','c','Other','{vip}','+1 202 555 0199','')`, s.Project)
	exec(`UPDATE wa_people SET phone='12025550199' WHERE project_id=$1 AND id='allow'`, s.Project)
	for _, contact := range []string{"hidden", "join", "allow-copy"} {
		f.permissions[contact] = "granted"
	}
	exec("INSERT INTO broadcast_templates(project_id,id,created_by,request_id,category,language,title,body) VALUES($1,'second',$2,'second','marketing','en','B','New message')", s.Project, s.User)
	update := result{"version": 6, "body": "New message", "title": "Revised", "planned_local": "2099-03-02T10:00", "recurrence": "daily", "account_id": "ac", "tag": "vip"}
	delete(update, "body")
	update["variants"] = []campaignVariant{{ID: "second", Version: 1}}
	call("PATCH", s.Project, id, update, 200)
	call("POST", other.Project, id+"/schedule", grant(7), 409)
	call("POST", s.Project, id+"/schedule", grant(7), 200)
	tick(now.AddDate(0, 0, 1), true)
	tick(now.AddDate(0, 0, 1), false)
	if len(f.sent) != 3 || !strings.Contains(hist(), "test-receipt") || !strings.Contains(hist(), "unsubscribed") || !strings.Contains(hist(), "duplicate") {
		t.Fatal(f.sent, hist())
	}
	exec(`INSERT INTO wa_people(project_id,account_id,id,external_id,name,tags) VALUES($1,'ac','new','new','New','{vip}')`, s.Project)
	exec("UPDATE wa_people SET customer_deleted_at=now() WHERE project_id=$1 AND id='remove'", s.Project)
	f.permissions["lapse"] = "unsubscribed"
	f.permissions["new"] = "granted"
	tick(now.AddDate(0, 0, 2), true)
	if len(f.sent) != 5 || f.sent[3].Contact == f.sent[4].Contact {
		t.Fatal(f.sent)
	}
	keys := map[string]bool{}
	for i, d := range f.sent {
		if keys[d.Key] || d.Key == "" || d.Body != "New message" || (i > 2 && d.Contact != "new" && d.Contact != "allow") {
			t.Fatal(f.sent)
		}
		keys[d.Key] = true
	}
	exec("UPDATE channel_accounts SET status='offline' WHERE project_id=$1", s.Project)
	tick(now.AddDate(0, 0, 3), true)
	if len(f.sent) != 5 || !strings.Contains(hist(), "account_unavailable") {
		t.Fatal(hist())
	}
	exec("UPDATE channel_accounts SET status='active' WHERE project_id=$1", s.Project)
	call("DELETE", s.Project, id+"?version=11", nil, 200)
	if len(list("trash")) != 1 || len(list("recurring")) != 0 {
		t.Fatal(hist())
	}
	call("POST", s.Project, id+"/restore", action(11), 409)
	call("POST", other.Project, id+"/restore", action(12), 409)
	call("POST", s.Project, id+"/restore", action(12), 200)
	tick(now.AddDate(0, 0, 4), false)
	if row = list("recurring")[0]; row.Status != "draft" || row.Next != nil || row.Runs != 4 || row.Authorized {
		t.Fatal(row)
	}
	update["version"] = 13
	delete(update, "variants")
	update["body"] = "Changed after restore"
	update["planned_local"] = "2099-03-05T10:00"
	call("PATCH", s.Project, id, update, 200)
	call("POST", s.Project, id+"/schedule", action(14), 200)
	tick(now.AddDate(0, 0, 4), true)
	if len(f.sent) != 5 || !strings.Contains(hist(), "authorization_required") {
		t.Fatal(hist())
	}
	call("POST", s.Project, "", result{"title": "immediate", "body": "Hello", "request_id": "single"}, 200)
	single := list("broadcasts")[0]
	call("POST", s.Project, "/"+single.ID+"/schedule", action(1), 200)
	tick(time.Now().Add(time.Minute), true)
	tick(time.Now().Add(time.Minute), false)
	if list("broadcasts")[0].Status != "completed" {
		t.Fatal("repeat once")
	}
	call("POST", s.Project, id+"/pause", action(16), 200)
	update["version"] = 17
	update["planned_local"] = "2099-03-06T10:00"
	call("PATCH", s.Project, id, update, 200)
	call("POST", s.Project, id+"/schedule", grant(18), 200)
	exec("UPDATE members SET role='agent' WHERE project_id=$1", s.Project)
	tick(now.AddDate(0, 0, 5), true)
	if len(f.sent) != 5 {
		t.Fatal("owner revocation ignored")
	}
	exec("UPDATE members SET role='owner' WHERE project_id=$1", s.Project)
	if row = list("recurring")[0]; row.Authorized || row.Status != "paused" || !strings.Contains(hist(), "owner_revoked") {
		t.Fatal(row, hist())
	}
	exec("UPDATE members SET role='agent' WHERE project_id=$1", s.Project)
	call("GET", s.Project, id+"/occurrences", nil, 403)
	call("POST", s.Project, id+"/schedule", action(9), 403)
}
func TestCampaignCalendar(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ start, repeat, want string }{
		{"2026-03-07T02:30", "daily", "2026-03-09T02:30"},
		{"2026-10-31T01:30", "daily", "2026-11-02T01:30"},
		{"2026-01-31T10:00", "monthly", "2026-03-31T10:00"},
		{"2026-03-01T10:00", "weekly", "2026-03-08T10:00"},
	} {
		start, e := scheduleInstant(tc.start, loc)
		next := nextCampaignTime(start, tc.repeat, loc, start)
		if e != nil || next == nil || next.In(loc).Format(campaignLayout) != tc.want {
			t.Fatal(tc, next, e)
		}
	}
}
