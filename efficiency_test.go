package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEfficiencyReport(t *testing.T) {
	a := testApp(t)
	s, other := testProject(t, a), testProject(t, a)
	exec := func(q string, args ...any) { t.Helper(); _, e := a.db.Exec(q, args...); chatMust(t, e) }
	exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", s.Project)
	exec("INSERT INTO members VALUES($1,$2,'agent')", s.Project, other.User)
	tok, peer := newID()+newID(), newID()+newID()
	exec("INSERT INTO auth_sessions VALUES($1,$2,now()+interval '1 hour'),($3,$4,now()+interval '1 hour')", sum(tok), s.User, sum(peer), other.User)
	mux := http.NewServeMux()
	a.efficiencyRoutes(mux)
	call := func(key, project, path string, body result, want int) map[string]any {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "PUT"
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/projects/"+project+"/reports/ai-efficiency"+path, bytes.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: "desk_session", Value: key})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s got %d expected %d %s", path, w.Code, want, w.Body.String())
		}
		var data map[string]any
		chatMust(t, json.Unmarshal(w.Body.Bytes(), &data))
		return data
	}
	const day = "?from=2026-03-08&to=2026-03-08"
	get := func(q string) map[string]any { return call(tok, s.Project, q, nil, 200) }
	empty := get(day)
	check := func(row map[string]any, k string, want any) {
		t.Helper()
		if row[k] != want {
			t.Fatalf("%s=%v want %v row %v", k, row[k], want, row)
		}
	}
	check(empty["parameters"].(map[string]any), "hourly_cents", float64(6000))
	check(empty["total"].(map[string]any), "avg_first", nil)
	check(empty["total"].(map[string]any), "saved_usd", nil)
	check(empty["total"].(map[string]any), "applied", float64(0))
	call(peer, s.Project, day, nil, 403)
	call(tok, other.Project, day, nil, 403)
	for _, q := range []string{"?from=2026-02-29&to=2026-03-08", "?from=2025-01-01&to=2026-01-02", "?channel=fake"} {
		call(tok, s.Project, q, nil, 400)
	}
	for _, p := range []Scope{s, other} {
		exec("INSERT INTO chat_visitors(project_id,id,token_hash,name) VALUES($1,'v',$2,'Customer')", p.Project, []byte(newID()))
		exec("INSERT INTO chat_contacts(project_id,id,visitor_id,name) VALUES($1,'customer','v','Customer')", p.Project)
		exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','customer')", p.Project)
		exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,assignee_id,started_at,closed_at)
 SELECT $1,'thread','session'||i,$2,'2026-03-08 05:00Z'::timestamptz+i*interval '1 hour',
 '2026-03-08 05:30Z'::timestamptz+i*interval '1 hour' FROM generate_series(0,6)i`, p.Project, p.User)
		exec(`INSERT INTO stage_ai_settings(project_id,owner_id,version,enabled,history,cap,ai_version,lifecycle_version,quote)
 VALUES($1,$2,1,false,5,200,1,1,'quote')`, p.Project, p.User)
		exec(`INSERT INTO stage_ai_jobs(project_id,session_id,contact_id,contact_version,settings_version,candidates,status,provider,model,credits,updated_at)
 SELECT $1,'session'||i,'customer',0,1,'[]',state,'compatible','model',5,stamp::timestamptz FROM (VALUES
 (0,'applied','2026-03-08 05:30Z'),(1,'unchanged','2026-03-08 06:30Z'),
 (2,'superseded','2026-03-08 07:30Z'),(3,'unknown','2026-03-08 08:30Z'),
 (4,'applied','2026-03-09 03:59:59Z'),(5,'applied','2026-03-09 04:00:00Z')) events(i,state,stamp)`, p.Project)
		exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,body,author,user_id,client_id,created_at)
 SELECT $1,'thread','session0',k,kind,'text','sender',$2,k,'2026-03-08 05:00Z'::timestamptz+n*interval '1 second'
 FROM (VALUES ('n','note',1),('auto','outgoing',3),('human','outgoing',20)) msg(k,kind,n)`, p.Project, p.User)
		exec("INSERT INTO automation_rules(project_id,id,created_by,request_id,name,keyword,action,value) VALUES($1,'rule',$2,'r','welcome','hi','reply','hello')", p.Project, p.User)
		exec("INSERT INTO automation_runs(project_id,rule_id,incoming_id,output_id,outcome) VALUES($1,'rule','n','auto','applied')", p.Project)
		exec("INSERT INTO ai_probes(project_id,request_id,user_id,version,mode,model,status,created_at) VALUES($1,'probe',$2,1,'platform','test','success','2026-03-08 06:00Z')", p.Project, p.User)
	}
	check(get(day)["total"].(map[string]any), "saved_usd", nil)
	settings := result{"version": 0, "hourly_cents": 6000, "day_minutes": 480, "classification_seconds": 90}
	call(peer, s.Project, "/parameters", settings, 403)
	call(tok, s.Project, "/parameters", settings, 200)
	call(tok, s.Project, "/parameters", settings, 409)
	settings["day_minutes"] = 0
	call(tok, s.Project, "/parameters", settings, 400)
	data := get(day + "&channel=widget")
	row := data["total"].(map[string]any)
	for k, want := range map[string]float64{"classifications": 3, "classified_conversations": 1, "applied": 2, "unchanged": 1, "settled": 20, "held": 5, "saved_hours": 0.05, "saved_days": 0.00625, "saved_usd": 3, "human_sessions": 1, "avg_first": 20} {
		check(row, k, want)
	}
	for k, v := range data["unavailable"].(map[string]any) {
		if v != nil {
			t.Fatal("fabricated", k)
		}
	}
	if len(data["members"].([]any)) != 1 || len(data["channels"].([]any)) != 1 {
		t.Fatal("wrong dimensions")
	}
	check(get(day + "&member=" + other.User)["total"].(map[string]any), "applied", float64(0))
	check(get("?from=2026-03-09&to=2026-03-09")["total"].(map[string]any), "applied", float64(1))
	settings["version"] = 1
	settings["day_minutes"] = 360
	settings["hourly_cents"] = 12000
	call(tok, s.Project, "/parameters", settings, 200)
	check(get(day)["total"].(map[string]any), "saved_usd", float64(6))
	check(call(peer, other.Project, day, nil, 200)["parameters"].(map[string]any), "version", float64(0))
	exec("UPDATE members SET role='agent' WHERE project_id=$1 AND user_id=$2", s.Project, s.User)
	call(tok, s.Project, day, nil, 403)
}

func checkImpact(t *testing.T, row map[string]any, expected result) {
	t.Helper()
	for k, want := range expected {
		if n, ok := want.(int); ok {
			want = float64(n)
		}
		if got, ok := row[k]; !ok || got != want {
			t.Fatalf("%s=%v want %v in %v", k, got, want, row)
		}
	}
}

func TestAIImpactWebsite(t *testing.T) {
	f := newBotFixture(t)
	f.a.efficiencyRoutes(f.mux)
	f.fund()
	get := func() map[string]any {
		return f.req("GET", "/reports/ai-efficiency?channel=widget", nil, 200)["total"].(map[string]any)
	}
	checkImpact(t, get(), result{"ai_sessions": 0, "manual_sessions": 0, "capacity_lift": nil, "ai_avg_first": nil})
	f.enable("suggest", 20)
	f.receive("draft", "ship")
	f.run()
	checkImpact(t, get(), result{"ai_sessions": 1, "candidate_sessions": 1, "auto_sessions": 0,
		"ai_first_samples": 0, "ai_avg_first": nil, "ai_per_agent_day": nil, "ai_avg_duration": nil})
	f.enable("auto", 20)
	f.receive("send", "ship")
	f.run()
	row := get()
	checkImpact(t, row, result{"ai_sessions": 1, "candidate_sessions": 1, "auto_sessions": 1,
		"ai_first_samples": 1, "human_sessions": 0, "manual_sessions": 0, "ai_agent_days": 0})
	if n, ok := row["ai_avg_first"].(float64); !ok || n < 0 {
		t.Fatal("missing bot first reply", row)
	}
	_, err := f.a.staffPost(chatReq(f.row().ID, "", "", `{"client_id":"agent","kind":"outgoing","body":"human takeover"}`), f.owner)
	chatMust(t, err)
	row = get()
	checkImpact(t, row, result{"ai_sessions": 1, "manual_sessions": 0, "ai_per_agent_day": 1, "human_sessions": 1, "ai_avg_first": row["ai_avg_first"]})
	if row["avg_first"].(float64) < row["ai_avg_first"].(float64) {
		t.Fatal("bot replied before agent", row)
	}
}

func TestAIImpactSessionCohorts(t *testing.T) {
	f := newBotFixture(t)
	f.a.efficiencyRoutes(f.mux)
	p := f.owner.Project
	other := testProject(t, f.a)
	f.exec("INSERT INTO members VALUES($1,$2,'agent')", p, other.User)
	f.exec("UPDATE projects SET timezone='America/New_York' WHERE id=$1", p)
	f.exec("INSERT INTO chat_contacts(project_id,id,name) VALUES($1,'guest','Guest')", p)
	f.exec("INSERT INTO chat_conversations(project_id,id,contact_id) VALUES($1,'thread','guest')", p)
	f.exec(`INSERT INTO chat_sessions(project_id,conversation_id,id,assignee_id,started_at,closed_at)
 SELECT $1,'thread',sid,$2,at_time::timestamptz,at_time::timestamptz+duration*interval '1 second'
 FROM (VALUES ('a','2026-03-08 05:00Z',60),('b','2026-03-08 06:00Z',120),('c','2026-03-08 07:00Z',60),
 ('d','2026-03-09 03:59Z',120),('e','2026-03-09 04:10Z',60),('f','2026-03-09 04:20Z',NULL)) x(sid,at_time,duration)`, p, f.owner.User)
	f.exec(`INSERT INTO chat_messages(project_id,conversation_id,session_id,id,kind,body,author,user_id,client_id,created_at)
 SELECT $1,'thread',id,'reply'||id,'outgoing','text','sender',CASE WHEN id='e' THEN $3 ELSE $2 END,id,
 started_at+CASE WHEN id IN ('b','d') THEN interval '20 seconds' ELSE interval '10 seconds' END
 FROM chat_sessions WHERE project_id=$1 AND id<>'f'`, p, f.owner.User, other.User)
	f.exec(`INSERT INTO ai_tool_runs(project_id,request_id,fingerprint,conversation_id,session_id,user_id,settings_version,
 tool,automatic,provider,model,mode,rate,credits,status,created_at)
 SELECT $1,'r'||n,'hash','thread',s.id,$2,1,tool,false,'compatible','model','platform','r',1,state,s.started_at+seconds*interval '1 second'
 FROM (VALUES (1,'a','translate','success',1),(2,'a','translate','success',2),(3,'a','rewrite','success',3),
 (4,'b','translate','rejected',1),(5,'b','candidates','superseded',2),(6,'b','correct','running',3),
 (7,'b','rewrite','unknown',4),(8,'b','translate','success',121),(9,'c','candidates','success',1),
 (10,'d','summary','success',1),(11,'d','qc','success',2),(12,'e','correct','success',1),
 (13,'f','rewrite','success',1)) x(n,sid,tool,state,seconds)
 JOIN chat_sessions s ON s.project_id=$1 AND s.id=x.sid`, p, f.owner.User)
	get := func(filter string) result {
		return f.req("GET", "/reports/ai-efficiency?from=2026-03-08&to=2026-03-09"+filter, nil, 200)
	}
	data := get("&channel=unknown")
	row := data["total"].(map[string]any)
	checkImpact(t, row, result{"ai_service_conversations": 1, "manual_conversations": 1, "ai_sessions": 4, "manual_sessions": 2,
		"ai_agent_days": 3, "manual_agent_days": 1, "ai_per_agent_day": 4.0 / 3, "manual_per_agent_day": 2,
		"ai_avg_first": 10, "manual_avg_first": 20, "ai_first_samples": 3, "manual_first_samples": 2,
		"ai_closed": 3, "manual_closed": 2, "ai_avg_duration": 60, "manual_avg_duration": 120,
		"response_reduction": 0.5, "duration_reduction": 0.5, "candidate_sessions": 1, "translated_sessions": 1, "polished_sessions": 3})
	daily := data["daily"].(map[string]any)
	checkImpact(t, daily["2026-03-08"].(map[string]any), result{"ai_sessions": 2, "manual_sessions": 2, "capacity_lift": 0})
	checkImpact(t, daily["2026-03-09"].(map[string]any), result{"ai_sessions": 2, "manual_sessions": 0, "capacity_lift": nil, "response_reduction": nil})
	checkImpact(t, get("&member=" + other.User)["total"].(map[string]any), result{"ai_sessions": 1, "manual_sessions": 0, "ai_first_samples": 1})
	checkImpact(t, get("&channel=widget")["total"].(map[string]any), result{"ai_sessions": 0, "manual_sessions": 0})
	f.exec("UPDATE chat_messages SET created_at='2026-03-08 06:00Z' WHERE project_id=$1 AND session_id='b'", p)
	f.exec("UPDATE chat_messages SET created_at='2026-03-09 03:59Z' WHERE project_id=$1 AND session_id='d'", p)
	checkImpact(t, get("")["total"].(map[string]any), result{"manual_avg_first": 0, "response_reduction": nil})
}

func TestAIImpactChannelEvidence(t *testing.T) {
	f := newChannelFixture(t)
	f.a.efficiencyRoutes(f.mux)
	f.enableChannel("line", "suggest", 5)
	f.inbound("line", "draft", "ship")
	f.step()
	f.enableChannel("whatsapp", "auto", 15)
	f.inbound("whatsapp", "ok", "ship")
	f.step()
	f.mock.fail = true
	f.inbound("whatsapp", "uncertain", "ship")
	f.step()
	data := f.req("GET", "/reports/ai-efficiency", nil, 200)
	checkImpact(t, data["total"].(map[string]any), result{"ai_sessions": 0, "manual_sessions": 0, "ai_avg_first": nil})
	rows := data["channel_events"].([]any)
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	checkImpact(t, rows[0].(map[string]any), result{"channel": "line", "candidate_jobs": 1, "auto_replies": 0})
	checkImpact(t, rows[1].(map[string]any), result{"channel": "whatsapp", "candidate_jobs": 0, "auto_replies": 1})
	for query, want := range map[string]int{"channel=line": 1, "channel=widget": 0, "member=" + f.owner.User: 0} {
		if got := f.req("GET", "/reports/ai-efficiency?"+query, nil, 200)["channel_events"].([]any); len(got) != want {
			t.Fatal(query, got)
		}
	}
}
