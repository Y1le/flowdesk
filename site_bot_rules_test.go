package main

import "testing"

func TestSitePluginBotRespectsRuleReply(t *testing.T) {
	f := newSiteBotFixture(t)
	f.a.automationRoutes(f.mux)
	v := f.site("Returns")
	v.enable("auto", 10)
	var rule websiteRule
	f.http.call(f.http.owner, "POST", f.http.prefix+"/automation", result{
		"request_id": newID(), "name": "Shipping hours", "keyword": "ship", "action": "reply", "value": "Ships on Tuesday",
	}, &rule, 200)
	endpoint := f.http.root + "/" + v.plugin.ID + "/automation/" + rule.ID
	f.http.call(f.http.owner, "PATCH", endpoint, result{"enabled": true}, nil, 200)
	v.receive("first", "ship")
	v.receive("first", "ship")
	f.run()
	rows := v.messages()
	if len(rows) != 2 || rows[1].Body != "Ships on Tuesday" || f.calls.Load() != 0 || len(v.config()["jobs"].([]any)) != 0 {
		t.Fatal("a completed automation reply must not also trigger a paid generation")
	}
	f.http.call(f.http.owner, "PATCH", endpoint, result{"enabled": false}, nil, 200)
	v.receive("second", "ship")
	f.run()
	if f.calls.Load() != 1 || len(v.messages()) != 4 {
		t.Fatal("bot failed after disabling rule")
	}
	v.check("sent", 5, 0)
}
