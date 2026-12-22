package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestDigestSnapshots(t *testing.T) {
	a := testApp(t)
	s := testProject(t, a)
	other := testProject(t, a)
	call := func(sc Scope, method, id, body string, want int) result {
		t.Helper()
		req := chatReq(id, "", "", body)
		req.Method = method
		x, err := a.digests(req, sc)
		if want != 200 {
			if e, ok := err.(*requestError); !ok || e.Status != want {
				t.Fatalf("want %d, got %v", want, err)
			}
			return nil
		}
		chatMust(t, err)
		var v result
		chatMust(t, json.Unmarshal(x.(json.RawMessage), &v))
		return v
	}
	key, token := testChatVisitor(t, a, s)
	_, err := a.widgetPost(chatReq("", key, token, `{"client_id":"q1","body":"test"}`))
	chatMust(t, err)
	today := time.Now().UTC().Format(time.DateOnly)
	_, err = a.db.Exec(`UPDATE projects SET timezone='UTC' WHERE id=$1`, s.Project)
	chatMust(t, err)
	custom := fmt.Sprintf(`{"kind":"custom","request_id":"replay","from":"%s","to":"%s"}`, today, today)
	v := call(s, "POST", "", custom, 200)
	id := v["id"].(string)
	if v["snapshot"].(map[string]any)["total"].(map[string]any)["sessions"] != 1.0 {
		t.Fatal(v)
	}
	if call(s, "POST", "", custom, 200)["id"] != id {
		t.Fatal("duplicate digest")
	}
	call(s, "POST", "", `{"kind":"week","request_id":"replay"}`, 409)
	call(s, "POST", "", `{"kind":"scheduled","request_id":"job"}`, 400)
	call(s, "POST", "", `{"kind":"custom","request_id":"job","from":"2025-01-01","to":"2026-02-01"}`, 400)
	if call(s, "GET", "", "", 200)["count"] != 1.0 || call(other, "GET", "", "", 200)["count"] != 0.0 {
		t.Fatal("history scope")
	}
	call(other, "GET", id, "", 404)
	call(other, "PATCH", id, `{"version":1,"notes":"change"}`, 409)
	call(Scope{s.Project, other.User, "owner"}, http.MethodGet, id, "", 403)
	call(Scope{s.Project, s.User, "agent"}, http.MethodGet, id, "", 403)
	updated := call(s, "PATCH", id, `{"version":1,"notes":"计划"}`, 200)
	if updated["version"] != 2.0 || updated["notes"] != "计划" {
		t.Fatal(updated)
	}
	call(s, "PATCH", id, `{"version":1,"notes":"stale"}`, 409)
	call(s, "PATCH", id, `{"version":2,"snapshot":{}}`, 400)
	_, err = a.db.Exec("UPDATE chat_sessions SET closed_at=now() WHERE project_id=$1", s.Project)
	chatMust(t, err)
	before := call(s, "GET", id, "", 200)
	if before["snapshot"].(map[string]any)["total"].(map[string]any)["closed"] != 0.0 {
		t.Fatal("snapshot changed")
	}
}
func TestDigestWeekDST(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	chatMust(t, err)
	for _, d := range []int{9, 12, 15} {
		p := digestRange{Kind: "week"}
		chatMust(t, p.period(time.Date(2026, 3, d, 0, 30, 0, 0, zone)))
		if p.From != "2026-03-02" || p.To != "2026-03-08" {
			t.Fatal(p)
		}
	}
}
