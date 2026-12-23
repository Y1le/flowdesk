package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type tikTokFixture struct {
	grants  []socialAccount
	reads   int
	observe func(socialAccount) (tikTokSnapshot, error)
}

func TestSocialReportRetries(t *testing.T) {
	a := testApp(t)
	p := testProject(t, a).Project
	one := socialAccount{Project: p, ID: "a", Name: "One"}
	two := socialAccount{Project: p, ID: "b", Name: "Two"}
	f := &tikTokFixture{grants: []socialAccount{one, two}}
	clock := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
	svc := socialReportService{App: a, provider: f, clock: func() time.Time { return clock }}
	values := int64(3)
	retry := false
	f.observe = func(account socialAccount) (tikTokSnapshot, error) {
		if account.ID == two.ID && !retry {
			return tikTokSnapshot{}, errors.New("temporary")
		}
		if account.ID == one.ID && retry {
			t.Fatal("re-read successful account during retry")
		}
		if n, err := svc.collect(t.Context(), p); err != nil || n != 0 {
			t.Fatal("competing worker received project lock", n, err)
		}
		return tikTokSnapshot{Account: account, ObservedAt: clock, Videos: &values}, nil
	}
	n, err := svc.collect(t.Context(), p)
	chatStatus(t, err, 503)
	if n != 1 {
		t.Fatal("successful account lost after partial failure", n)
	}
	retry = true
	n, err = svc.collect(t.Context(), p)
	chatMust(t, err)
	if n != 1 || f.reads != 3 {
		t.Fatal("retry did not isolate missing account", n, f.reads)
	}
	clock = clock.Add(24 * time.Hour)
	f.grants = []socialAccount{one}
	f.observe = func(account socialAccount) (tikTokSnapshot, error) {
		clock = clock.Add(time.Minute)
		return tikTokSnapshot{Account: account, ObservedAt: clock, Videos: &values}, nil
	}
	n, err = svc.collect(t.Context(), p)
	chatStatus(t, err, 409)
	if n != 0 {
		t.Fatal("UTC rollover wrote a sample")
	}
	var total int
	chatMust(t, a.db.QueryRow("SELECT count(*) FROM tiktok_daily_snapshots WHERE project_id=$1", p).Scan(&total))
	if total != 2 {
		t.Fatal("unexpected historical rows", total)
	}
}

func (f *tikTokFixture) TikTokAccounts(context.Context, string) ([]socialAccount, error) {
	return f.grants, nil
}
func (f *tikTokFixture) ReadTikTok(_ context.Context, account socialAccount) (tikTokSnapshot, error) {
	f.reads++
	return f.observe(account)
}

func TestSocialReportUTC(t *testing.T) {
	a := testApp(t)
	project, other, agent := testProject(t, a), testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, err := a.db.Exec(q, args...); chatMust(t, err) }
	exec("UPDATE projects SET timezone='Pacific/Kiritimati' WHERE id=$1", project.Project)
	exec("UPDATE projects SET timezone='America/Los_Angeles' WHERE id=$1", other.Project)
	exec("INSERT INTO members(project_id,user_id,role) VALUES($1,$2,'agent')", project.Project, agent.User)
	keys := map[string]string{}
	for _, s := range []Scope{project, other, agent} {
		keys[s.User] = newID() + newID()
		exec("INSERT INTO auth_sessions(digest,user_id,expires_at) VALUES($1,$2,now()+interval '1 hour')", sum(keys[s.User]), s.User)
	}
	now := time.Date(2026, 3, 1, 23, 58, 0, 0, time.UTC)
	svc := socialReportService{App: a, clock: func() time.Time { return now.In(time.FixedZone("test", 14*3600)) }}
	m := http.NewServeMux()
	svc.routes(m)
	type payload struct {
		Available                 bool
		From, To, Today, Timezone string
		Accounts                  []struct {
			ID, Name string
			Active   bool
		}
		Snapshots []struct {
			Day                                 string
			Followers, Following, Likes, Videos *int64
		}
	}
	get := func(user, project Scope, q string, status int) payload {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/projects/"+project.Project+"/reports/social-accounts"+q, nil)
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: keys[user.User]})
		w := httptest.NewRecorder()
		m.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "private-key") {
			t.Fatal("provider identity disclosed")
		}
		var v payload
		chatMust(t, json.Unmarshal(w.Body.Bytes(), &v))
		return v
	}
	run := func(p Scope, n, status int) {
		t.Helper()
		got, err := svc.collect(t.Context(), p.Project)
		if status == 200 {
			chatMust(t, err)
		} else {
			chatStatus(t, err, status)
		}
		if got != n {
			t.Fatalf("got %d samples, want %d", got, n)
		}
	}
	run(project, 0, 503)
	get(agent, project, "", 403)
	get(other, project, "", 403)
	for _, bad := range []string{"?from=2026-01-01", "?from=2026-02-30&to=2026-03-01", "?from=2026-03-01&to=2026-03-02", "?from=2024-01-01&to=2026-03-01", "?status=bad", "?from=2026-03-01&to=2026-02-28"} {
		get(project, project, bad, 400)
	}
	v := get(project, project, "", 200)
	if v.Available || len(v.Accounts) != 0 || len(v.Snapshots) != 0 || v.To != "2026-03-01" || v.From != "2026-02-23" || v.Timezone != "UTC" {
		t.Fatal(v)
	}
	acc := socialAccount{Project: project.Project, ID: "private-key:1", Name: "=number"}
	otherAcc := socialAccount{Project: other.Project, ID: "private-key:1", Name: "Other"}
	f := &tikTokFixture{grants: []socialAccount{acc}}
	svc.provider = f
	zero, count := int64(0), int64(19)
	sample := func(a socialAccount) (tikTokSnapshot, error) {
		return tikTokSnapshot{Account: a, ObservedAt: now.In(time.FixedZone("west", -8*3600)), Followers: &count, Likes: &zero}, nil
	}
	f.observe = sample
	run(project, 1, 200)
	count = 100
	run(project, 0, 200)
	if f.reads != 1 {
		t.Fatal("duplicate provider read")
	}
	v = get(project, project, "", 200)
	if !v.Available || len(v.Accounts) != 1 || !v.Accounts[0].Active || len(v.Snapshots) != 1 {
		t.Fatal(v)
	}
	day := v.Snapshots[0]
	if day.Day != "2026-03-01" || day.Followers == nil || *day.Followers != 19 || day.Likes == nil || *day.Likes != 0 || day.Following != nil {
		t.Fatal("zero, missing or retry conflated", day)
	}
	id := v.Accounts[0].ID
	if len(get(other, other, "?account="+id, 200).Snapshots) != 0 {
		t.Fatal("foreign snapshots visible")
	}
	if len(get(project, project, "?account=unknown", 200).Snapshots) != 0 {
		t.Fatal("account filter ignored")
	}
	run(other, 0, 403)
	f.grants = []socialAccount{otherAcc}
	run(other, 0, 403)
	if f.reads != 1 {
		t.Fatal("provider called for foreign grant")
	}
	f.grants = []socialAccount{acc}
	now = now.Add(3 * time.Minute)
	f.observe = func(a socialAccount) (tikTokSnapshot, error) {
		s, _ := sample(a)
		s.ObservedAt = now.Add(-2 * time.Minute)
		return s, nil
	}
	run(project, 0, 503)
	f.observe = func(a socialAccount) (tikTokSnapshot, error) { return sample(otherAcc) }
	run(project, 0, 503)
	f.observe = func(a socialAccount) (tikTokSnapshot, error) {
		s, _ := sample(a)
		s.ObservedAt = now.Add(time.Minute)
		return s, nil
	}
	run(project, 0, 503)
	f.observe = func(a socialAccount) (tikTokSnapshot, error) { return tikTokSnapshot{}, errors.New("unavailable") }
	run(project, 0, 503)
	f.observe = sample
	count = -1
	run(project, 0, 503)
	count = 37
	now = now.Add(24 * time.Hour)
	run(project, 1, 200)
	v = get(project, project, "?account="+id+"&from=2026-03-01&to=2026-03-03&status=active", 200)
	if len(v.Snapshots) != 2 || v.Snapshots[0].Day != "2026-03-01" || v.Snapshots[1].Day != "2026-03-03" || *v.Snapshots[1].Followers != 37 {
		t.Fatal("backfill or UTC boundary failed", v)
	}
	if len(get(project, project, "?from=2026-03-02&to=2026-03-02", 200).Snapshots) != 0 {
		t.Fatal("missing day was filled")
	}
	now = now.Add(24 * time.Hour)
	f.observe = func(a socialAccount) (tikTokSnapshot, error) { f.grants = nil; return sample(a) }
	run(project, 0, 200)
	reads := f.reads
	run(project, 0, 200)
	v = get(project, project, "?status=disabled", 200)
	if f.reads != reads || len(v.Snapshots) != 2 || v.Accounts[0].Active || len(get(project, project, "?status=active", 200).Snapshots) != 0 {
		t.Fatal("revocation during read stored data", v)
	}
	svc.provider = nil
	if len(get(project, project, "", 200).Snapshots) != 2 {
		t.Fatal("history disappeared when provider unavailable")
	}
	exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", project.Project, project.User)
	_, err := svc.report(httptest.NewRequest("GET", "/", nil), project)
	chatStatus(t, err, 403)
}
