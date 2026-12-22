package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestDashboardByReception(t *testing.T) {
	a := testApp(t)
	owner := testProject(t, a)
	other := testProject(t, a)
	query := func(s Scope, params string) (result, error) {
		r := chatReq("", "", "", "")
		r.URL.RawQuery = params
		raw, err := a.dashboardReport(r, s)
		if err != nil {
			return nil, err
		}
		var value result
		b, err := json.Marshal(raw)
		chatMust(t, err)
		chatMust(t, json.Unmarshal(b, &value))
		return value, nil
	}
	key, token := testChatVisitor(t, a, owner)
	for i := 0; i < 2; i++ {
		_, err := a.widgetPost(chatReq("", key, token, fmt.Sprintf(`{"client_id":"q%d","body":"test"}`, i)))
		chatMust(t, err)
		row := testChatRows(t, a, owner)[0]
		_, err = a.staffPost(chatReq(row.ID, "", "", fmt.Sprintf(`{"client_id":"a%d","body":"reply","kind":"outgoing"}`, i)), owner)
		chatMust(t, err)
		chatDo(t, a, owner, row.ID, "close", testChatRows(t, a, owner)[0].Version)
	}
	row := testChatRows(t, a, owner)[0]
	chatDo(t, a, owner, row.ID, "reopen", row.Version)
	_, err := a.db.Exec(`UPDATE chat_sessions SET session_tags=ARRAY['Sales','Support'] WHERE project_id=$1 AND closed_at IS NOT NULL`, owner.Project)
	chatMust(t, err)
	v, err := query(owner, "")
	chatMust(t, err)
	total := v["total"].(map[string]any)
	if total["sessions"] != 3.0 || total["customers"] != 1.0 || total["new_customers"] != 1.0 || total["closed"] != 2.0 || total["response_seconds"] == nil || len(v["topics"].([]any)) != 2 || len(v["days"].([]any)) != 7 || len(v["agents"].([]any)) != 1 {
		t.Fatalf("totals: %+v", v)
	}
	if total["staff_returns"] != 1.0 || total["visitor_returns"] != 1.0 {
		t.Fatal("incorrect reopen source")
	}
	v, err = query(other, "")
	chatMust(t, err)
	if v["total"].(map[string]any)["sessions"] != 0.0 || len(v["agents"].([]any)) != 0 {
		t.Fatal("cross-project data")
	}
	_, err = query(owner, "from=2026-02-29&to=2026-03-01")
	chatStatus(t, err, 400)
	_, err = query(owner, "from=2025-02-28&to=2026-03-01")
	chatStatus(t, err, 400)
	_, err = a.db.Exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", owner.Project, owner.User)
	chatMust(t, err)
	_, err = query(owner, "")
	chatStatus(t, err, 403)
}
