package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestDigestSchedule(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	settings := func(method, body string) (digestSchedule, error) {
		req := chatReq("", "", "", body)
		req.Method = method
		v, err := a.digestSettings(req, s)
		if err != nil {
			return digestSchedule{}, err
		}
		return v.(digestSchedule), nil
	}
	initial, err := settings(http.MethodGet, "")
	chatMust(t, err)
	if initial.Enabled || initial.Version != 0 {
		t.Fatal(initial)
	}
	body := `{"enabled":true,"weekday":1,"clock":"09:00","version":0}`
	v, err := settings(http.MethodPut, body)
	chatMust(t, err)
	if v.Version != 1 || !v.Enabled {
		t.Fatal(v)
	}
	if _, err = settings(http.MethodPut, body); err == nil {
		t.Fatal("stale settings")
	}
	if _, err = settings(http.MethodPut, `{"weekday":8,"clock":"25:99","version":1}`); err == nil {
		t.Fatal("bad clock")
	}
	for _, invalid := range []string{`{"enabled":true,"weekday":2,"clock":"09:00","version":1}`, `{"enabled":true,"weekday":1,"clock":"09:01","version":1}`} {
		if _, e := settings(http.MethodPut, invalid); e == nil {
			t.Fatal("custom time bypass")
		}
	}
	_, err = a.db.Exec(`UPDATE projects SET timezone='America/New_York' WHERE id=$1`, s.Project)
	chatMust(t, err)
	_, err = a.db.Exec(`UPDATE digest_schedule SET changed_at='2026-03-08T18:00Z' WHERE project_id=$1`, s.Project)
	chatMust(t, err)
	step := func(at string, want bool) {
		t.Helper()
		now, e := time.Parse(time.RFC3339, at)
		chatMust(t, e)
		created, e := a.runWeeklyDigest(context.Background(), now)
		chatMust(t, e)
		if created != want {
			t.Fatalf("%s got %v", at, created)
		}
	}
	step("2026-03-08T20:00:00Z", false)
	step("2026-03-09T12:59:59Z", false)
	step("2026-03-09T13:00:00Z", true)
	step("2026-03-09T13:00:00Z", false)
	step("2026-03-15T18:00:00Z", false)
	var start, end string
	chatMust(t, a.db.QueryRow(`SELECT first_day::text,last_day::text FROM project_digests WHERE project_id=$1`, s.Project).Scan(&start, &end))
	if start != "2026-03-02" || end != "2026-03-08" {
		t.Fatal(start, end)
	}
	_, err = settings("PUT", `{"enabled":false,"weekday":1,"clock":"09:00","version":1}`)
	chatMust(t, err)
	step("2027-03-15T16:00:00Z", false)
}
