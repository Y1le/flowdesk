package main

import "testing"

func TestHomeUsage(t *testing.T) {
	f := newSampleWorkspace(t)
	check := func(sites, hosted, active float64) {
		t.Helper()
		data := f.call("GET", "home/usage", nil)
		if data["sites"] != sites || data["official"] != sites || data["members"] != float64(3) || data["hosted"] != hosted || data["active"] != active {
			t.Fatalf("unexpected usage %#v", data)
		}
	}
	check(2, 2, 11)
	f.exec("UPDATE channel_accounts SET status='revoked' WHERE project_id=$1 AND channel='line'", f.owner.Project)
	check(2, 1, 10)
	f.exec("UPDATE site_plugin_messages SET created_at=now()-interval '2 months' WHERE project_id=$1", f.owner.Project)
	check(2, 1, 9)
	f.exec("UPDATE projects SET widget_enabled=false WHERE id=$1", f.owner.Project)
	check(1, 1, 9)
}
