package main

import "testing"

func TestDashboardPluginReopen(t *testing.T) {
	f := setupPluginTest(t)
	a, b := f.create("Sales"), f.create("Team")
	tok := f.session(a)
	send := func(p pluginSnapshot, token, id string) {
		f.call(token, "POST", "/api/widget/"+p.Key+"/messages", result{"body": "Question", "client_id": id}, nil, 200)
	}
	send(a, tok, "q1")
	send(a, tok, "q2")
	send(b, f.session(b), "q3")
	action := func(name string) {
		row := f.chats(f.owner, a)[0]
		f.call(f.owner, "POST", f.root+"/"+a.ID+"/conversations/"+row.ID+"/action", result{"action": name, "version": row.Version}, nil, 200)
	}
	action("close")
	send(a, tok, "q4")
	action("close")
	action("reopen")
	send(a, tok, "q5")
	type stats struct {
		Customers int
		Fresh     int `json:"new_customers"`
		Customer  int `json:"visitor_returns"`
		Staff     int `json:"staff_returns"`
	}
	var report struct {
		Total    stats
		Days     []stats
		Accounts []struct {
			ID string
			stats
		}
	}
	path := f.prefix + "/reports/dashboard?mode=channel"
	f.call(f.owner, "GET", path, nil, &report, 200)
	if report.Total != (stats{2, 2, 1, 1}) || len(report.Accounts) != 3 || len(report.Days) != 7 {
		t.Fatal(report)
	}
	f.call(f.owner, "GET", path+"&account=site:"+a.ID, nil, &report, 200)
	if report.Total != (stats{1, 1, 1, 1}) {
		t.Fatal(report)
	}
	f.call(f.owner, "GET", path+"&account=site:"+b.ID, nil, &report, 200)
	if report.Total != (stats{1, 1, 0, 0}) {
		t.Fatal(report)
	}
	f.call(f.owner, "GET", path+"&from=2001-01-01&to=2001-01-01", nil, &report, 200)
	if report.Total != (stats{}) || len(report.Days) != 1 {
		t.Fatal(report)
	}
	f.call(f.one, "GET", path, nil, nil, 403)
	f.call(f.outsider, "GET", path, nil, nil, 403)
}
