package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type sampleWorkspace struct {
	*App
	t             *testing.T
	owner         Scope
	cookie        string
	api           http.Handler
	agent, widget string
	now           time.Time
}

func (f *sampleWorkspace) exec(q string, args ...any) {
	f.t.Helper()
	_, err := f.db.Exec(q, args...)
	chatMust(f.t, err)
}

func (f *sampleWorkspace) request(method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	b, err := json.Marshal(body)
	chatMust(f.t, err)
	req := httptest.NewRequest(method, "/api/projects/"+f.owner.Project+"/"+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "desk_session", Value: f.cookie})
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, req)
	return w
}

func (f *sampleWorkspace) call(method, path string, body any) result {
	f.t.Helper()
	w := f.request(method, path, body)
	if w.Code != 200 {
		f.t.Fatalf("%s %s: HTTP %d %s", method, path, w.Code, w.Body.String())
	}
	var out result
	chatMust(f.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

func newSampleWorkspace(t *testing.T) *sampleWorkspace {
	t.Helper()
	for _, key := range []string{"FLOWDESK_AI_ENDPOINT", "FLOWDESK_OPENAI_MODELS", "FLOWDESK_DEEPSEEK_MODELS", "FLOWDESK_CALLBACK_URLS"} {
		t.Setenv(key, "")
	}
	t.Setenv("FLOWDESK_OPENAPI_KEY", newID()+newID())
	a := testApp(t)
	loc, err := time.LoadLocation("Asia/Shanghai")
	chatMust(t, err)
	f := &sampleWorkspace{App: a, t: t, owner: testProject(t, a), cookie: newID() + newID(), agent: newID(), widget: newID(), now: time.Now().In(loc)}
	p, u := f.owner.Project, f.owner.User
	// The HTTPS business adapter dials independently of the AI and channel adapters.
	f.exec("ALTER TABLE business_api_tools ADD CHECK (destination IN ('mock.lookup','mock.write'))")
	f.exec("UPDATE projects SET name='云帆商店',widget_key=$2 WHERE id=$1", p, f.widget)
	f.exec("UPDATE users SET name='陈晨',email='owner@example.invalid' WHERE id=$1", u)
	f.exec("INSERT INTO auth_sessions VALUES ($1,$2,now()+interval '2 hours')", sum(f.cookie), u)
	a.payments = testCreditProvider{}
	order, err := a.pendingCreditOrder(t.Context(), f.owner, newID(), a.payments.Provider(), creditProduct{"workspace", "USD", 950, 1200})
	chatMust(t, err)
	chatMust(t, a.applyVerifiedPayment(t.Context(), verifiedPayment{Provider: order.Provider, OrderID: order.ID, EventID: newID(), TransactionID: newID(), Currency: order.Currency, AmountMinor: order.AmountMinor}))
	f.exec(`INSERT INTO login_events(project_id,user_id,name,mode,success,platform,browser,network)
		VALUES($1,$2,'陈晨','sandbox',true,'desktop','Chrome','127.0.0.1')`, p, u)
	f.configureChannels()
	t.Setenv("FLOWDESK_PROXY_KEY", newID()+newID())
	f.adapters.proxy = &proxyProviderTest{provider: "sample-local", authorization: "authorized_third_party"}
	f.api = a.handler(nil)
	f.team()
	f.customers()
	f.library()
	f.marketing()
	f.channels()
	site := &pluginTest{t: t, h: f.api, root: "/api/projects/" + p + "/site-plugins", owner: u, sessions: map[string]string{u: f.cookie}}
	extra := site.create("海外站", websiteBinding{User: f.agent, Receiving: true})
	site.call(site.session(extra), "POST", "/api/widget/"+extra.Key+"/messages", result{"body": "Is this available in blue?", "client_id": newID()}, nil, 200)
	proxy := f.call("POST", "proxies", result{"host": "sample.example.com", "port": 1080, "username": "demo", "remark": "测试代理"})
	f.call("POST", "proxies/"+proxy["id"].(string)+"/bind", result{"version": 1, "channel": "telegram", "account_id": "demo-tg"})
	f.call("POST", "reports/alerts/config", result{"metric": "unassigned", "enabled": true, "threshold": 1, "version": 0})
	f.call("PUT", "reports/ai-efficiency/parameters", result{"version": 0, "hourly_cents": 6000, "day_minutes": 480, "classification_seconds": 90})
	f.call("PUT", "reports/digests/schedule", result{"enabled": true, "weekday": 1, "clock": "09:00", "version": 0})
	f.call("POST", "reports/digests", result{"kind": "custom", "request_id": newID(), "from": f.now.AddDate(0, 0, -6).Format(time.DateOnly), "to": f.now.Format(time.DateOnly)})
	return f
}

func (f *sampleWorkspace) team() {
	second := newID()
	f.exec(`INSERT INTO users(id,name,email) VALUES ($1,'林夏','lin@example.invalid'),($2,'许言','xu@example.invalid')`, f.agent, second)
	f.exec(`INSERT INTO members(project_id,user_id,role) VALUES ($1,$2,'agent'),($1,$3,'agent')`, f.owner.Project, f.agent, second)
	v := f.call("GET", "bindings", nil)["version"]
	f.call("PUT", "bindings", result{"version": v, "bindings": []websiteBinding{{f.agent, true}, {second, false}}})
	role := f.call("POST", "roles", result{"name": "售后专员", "export_contacts": true})
	f.call("PUT", "roles/members/"+f.agent, result{"role_id": role["id"], "version": 0, "role_version": 1})
	shift := f.call("POST", "shifts", result{"version": 0, "name": "日班", "color": "#1770de", "start": "09:00", "end": "18:00"})
	var slots []result
	for day := 0; day < 5; day++ {
		slots = append(slots, result{"member_id": []string{f.agent, second}[day%2], "day": f.now.AddDate(0, 0, day).Format(time.DateOnly), "shift_id": shift["id"]})
	}
	f.call("PUT", "roster/assignments", result{"version": 1, "zone": "Asia/Shanghai", "slots": slots})
	f.call("PUT", "roster/availability", result{"online": true})
	online := f.call("GET", "busy", nil)["online_id"]
	status := f.call("PUT", "busy", result{"request_id": newID(), "online_id": online, "busy": true, "reason": "团队例会"})
	f.call("PUT", "busy", result{"request_id": newID(), "online_id": online, "busy": false, "busy_id": status["busy_id"]})
}

func (f *sampleWorkspace) customers() {
	f.call("POST", "tags/groups", result{"name": "服务类型", "values": []result{{"name": "售后", "kind": "manual"}, {"name": "咨询", "kind": "manual"}, {"name": "会员", "kind": "manual"}}})
	f.call("POST", "customer-fields", customerField{Key: "city", Name: "所在城市", Kind: "text", Visible: true, Agent: true})
	f.call("PATCH", "lifecycle", result{"enabled": true, "version": 1})
	var stages []any
	for i, s := range []struct{ name, color string }{{"新咨询", "#3376db"}, {"已下单", "#0d9488"}, {"回访中", "#a855f7"}} {
		stage := f.call("POST", "lifecycle", result{"name": s.name, "color": s.color, "sort": i + 1, "enabled": true})
		stages = append(stages, stage["id"])
	}
	f.call("POST", "risk/settings", result{"enabled": true})
	f.call("POST", "risk/rule", result{"keyword": "重复扣款", "level": "medium", "enabled": true})
	f.call("POST", "views", savedChatView{Name: "售后待回复", Tag: "售后", Flags: []string{"waiting"}, Visibility: "all"})
	category := f.call("POST", "session-analysis/categories", result{"main": "物流配送", "sub": "配送时效", "enabled": true})
	for i, row := range []struct {
		name, city, question, reply, state string
		stage                              int
	}{
		{"吴桐", "苏州", "这款支持电脑夹层吗？", "有独立的笔记本电脑夹层。", "history", 0},
		{"夏宁", "广州", "请问快递到哪个站点了？", "已到天河站，今天下午派送。", "archive", 2},
		{"顾晓", "深圳", "订单确认后多久发货？", "工作日付款后 24 小时内发货。", "closed", 1},
		{"何安", "佛山", "周末可以收货吗？", "可以，我已为您备注周六送货。", "reopen", 2},
		{"周雨", "杭州", "收到的背包有一道划痕。", "已收到照片，我帮您转给售后同事。", "handoff", 1},
		{"宋晴", "成都", "退款记录里有重复扣款，能核对一下吗？", "", "waiting", 0},
		{"陆遥", "上海", "蓝色旅行包还有库存吗？", "还有两件，需要为您预留吗？", "open", 0},
		{"方禾", "珠海", "上周下单的旅行包能换颜色吗？", "可以，您希望换成哪种颜色？", "followup", 1},
	} {
		session, e := f.widgetStart(chatReq("", f.widget, "", fmt.Sprintf(`{"name":%q,"email":"guest%d@example.invalid"}`, row.name, i)))
		chatMust(f.t, e)
		token := session.(map[string]string)["token"]
		incoming := func(text string) chatMessage {
			v, e := f.widgetPost(chatReq("", f.widget, token, fmt.Sprintf(`{"body":%q,"client_id":%q}`, text, newID())))
			chatMust(f.t, e)
			return v.(chatMessage)
		}
		q := incoming(row.question)
		var chat, customer, sid string
		chatMust(f.t, f.db.QueryRow(`SELECT m.conversation_id,c.contact_id,m.session_id FROM chat_messages m
			JOIN chat_conversations c ON c.id=m.conversation_id AND c.project_id=m.project_id WHERE m.project_id=$1 AND m.id=$2`, f.owner.Project, q.ID).Scan(&chat, &customer, &sid))
		base := "conversations/" + chat
		tags := []string{"售后"}
		if row.stage == 0 {
			tags = []string{"咨询"}
		}
		if i%2 == 0 {
			tags = append(tags, "会员")
		}
		f.call("PATCH", base+"/contact", result{"name": row.name, "tags": tags, "note": "偏好文字回复"})
		f.call("PATCH", "contacts/"+customer+"/fields", result{"key": "city", "value": row.city, "version": 1, "revision": 0})
		f.call("PUT", "lifecycle/assign", result{"stage_id": stages[row.stage], "stage_version": 1, "contacts": []result{{"id": customer, "version": 0}}})
		if row.reply == "" {
			continue
		}
		reply := f.call("POST", base+"/messages", result{"kind": "outgoing", "body": row.reply, "client_id": newID()})
		action := func(name, assignee string) {
			var version int
			chatMust(f.t, f.db.QueryRow("SELECT version FROM chat_conversations WHERE project_id=$1 AND id=$2", f.owner.Project, chat).Scan(&version))
			f.call("POST", base+"/action", result{"action": name, "version": version, "assignee_id": assignee})
		}
		switch row.state {
		case "closed", "archive", "reopen":
			action("close", "")
			_, err := f.visitorEvaluation(chatReq("", f.widget, token, fmt.Sprintf(`{"id":%q,"rating":5,"feedback":"回复清楚，谢谢！"}`, sid)))
			chatMust(f.t, err)
			f.call("PATCH", "sessions/"+sid, result{"version": 1, "tags": []string{"配送"}})
			if row.state == "archive" {
				action("archive", "")
			}
			if row.state == "reopen" {
				incoming("今天可以改成自提吗？")
			}
			if row.state == "closed" {
				f.call("POST", "quality/"+sid, result{"action": "score", "version": 0, "score": 96, "result": "pass", "evidence_id": reply["id"], "reason": "说明了发货期限", "labels": []string{"解释清晰"}})
				f.call("POST", "session-analysis/"+sid, result{"version": 0, "category_id": category["id"], "category_version": 1, "evidence_id": q.ID, "kind": "platform", "subject": "云帆商店", "sentiment": "neutral", "reason": "咨询发货时效"})
			}
		case "history":
			action("archive", "")
		case "handoff":
			f.call("POST", base+"/messages", result{"kind": "note", "body": "请查看外包装情况并确认换货地址。", "client_id": newID()})
			action("assign", f.agent)
			agent := Scope{Project: f.owner.Project, User: f.agent, Role: "agent"}
			_, err := f.staffPost(chatReq(chat, "", "", `{"kind":"outgoing","client_id":"after-handoff","body":"您好，我是林夏，已为您登记换货。"}`), agent)
			chatMust(f.t, err)
			ticket := f.call("POST", "tickets", result{"conversation_id": chat, "title": "背包划痕换货", "request_id": newID()})
			f.call("PATCH", "tickets/"+ticket["id"].(string), result{"version": 1, "status": "processing", "detail": "待仓库确认替换件"})
		case "followup":
			incoming("深蓝色，谢谢。")
			order := f.call("POST", "orders", result{"conversation_id": chat, "title": "轻旅双肩包", "amount_minor": 26900, "currency": "CNY", "request_id": newID(), "external_ref": "YF-1086"})
			f.call("PATCH", "orders/"+order["id"].(string), result{"version": 1, "status": "paid", "detail": "订单已付款"})
			f.call("POST", "schedule", result{"request_id": newID(), "category": "visit", "recurrence": "none", "title": "确认换色结果", "conversation_id": chat, "assignee_id": f.owner.User, "start_local": f.now.Add(30 * time.Minute).Format("2006-01-02T15:04"), "remind_minutes": 15, "timezone": "Asia/Shanghai"})
		}
	}
}

func (f *sampleWorkspace) library() {
	f.call("POST", "knowledge", result{"title": "退换货条件", "kind": "faq", "library": "售后手册", "body": "签收后七天内可申请换货，请保留订单号和商品照片。", "enabled": true})
	f.call("POST", "knowledge/questions", result{"title": "换货的运费由谁承担？", "library": "售后手册", "body": "待仓库确认取件方式"})
	f.call("POST", "ai/staff", result{"name": "小帆", "language": "中文", "instructions": "根据售后手册回答客户问题。", "handoff": "退款争议请转人工处理。", "enabled": true, "libraries": []string{"售后手册"}})
	data := []byte("寄回商品时，请在包装内附上订单号与换货颜色。")
	doc := f.call("POST", "materials", result{"filename": "寄回说明.txt", "name": "寄回说明", "size": len(data), "category": "售后", "description": "换货包裹清单"})
	f.call("PUT", "materials/"+doc["id"].(string)+"/chunk", result{"offset": 0, "data": data})
	f.call("POST", "replies", result{"title": "查询物流", "category": "配送", "body": "请提供订单号，我来帮您查询物流进度。"})
	f.call("POST", "automation", result{"request_id": newID(), "name": "换货提示", "keyword": "换货", "action": "note", "value": "核对订单号与换货颜色"})
	f.call("POST", "open-platform", result{"name": "订单同步示例", "enabled": false, "scopes": []string{"contacts", "conversations"}, "hooks": []openHook{}})
	f.call("POST", "business-api", result{"name": "order_lookup", "description": "按订单号查询模拟订单", "request_id": newID(), "destination": "mock.lookup", "access": "read", "parameters": []businessParameter{{"order_id", "string", true}}, "timeout_ms": 1500, "enabled": true})
}

func (f *sampleWorkspace) marketing() {
	f.call("POST", "diversions", result{"name": "会员服务入口", "enabled": false, "targets": []string{"website"}})
	f.call("PUT", "referrals", result{"enabled": true, "version": 0})
	f.call("POST", "broadcast-templates", result{"request_id": newID(), "title": "发货提醒", "body": "您的包裹已经发出，请留意物流通知。"})
	f.call("POST", "message-templates", result{"request_id": newID(), "template": testMessageDraft()})
	f.call("POST", "campaigns", result{"request_id": newID(), "title": "会员回访", "tag": "会员", "body": "最近购买的背包使用体验如何？", "planned_local": f.now.AddDate(0, 0, 1).Format("2006-01-02T15:04")})
	f.call("POST", "social-posts", result{"request_id": newID(), "title": "春季上新", "body": "轻旅系列新增深蓝色。", "attachments": []string{}})
	f.call("POST", "sms", result{"request_id": newID(), "title": "预约提醒", "body": "明天为您安排换货上门取件。", "provider": "twilio", "numbers": []string{"+12025550101", "+12025550102"}, "consent_confirmed": true})
	const csv = "phone\n+12025550108\n+12025550109"
	preview := f.call("POST", "friend-imports/preview", result{"csv": csv})
	f.call("POST", "friend-imports", result{"csv": csv, "authorized": true, "preview": preview["preview"]})
	f.call("POST", "archive-imports", result{"source": "salesmartly", "workspace": "云帆旧站", "client_id": newID(), "confirm": true, "part": 1, "chunks": 1, "lines": []string{`{"id":"legacy-1","name":"季蓝","tags":["会员"],"messages":[{"id":"m1","direction":"in","body":"想了解保修期限。","at":"2025-01-01T01:00:00Z"}]}`}})
}

// Reject inbound HTTP callbacks. Only the fixture can inject verified messages.
type sampleMessenger struct{}

func (sampleMessenger) Supports(provider, channel string) bool {
	return provider == "approved-test" && (channel == "whatsapp" || channel == "line")
}
func (sampleMessenger) Verify(*http.Request) (WhatsAppEvent, error) {
	return WhatsAppEvent{}, errors.New("sample workspace")
}
func (sampleMessenger) Send(_ context.Context, r WhatsAppReply) (WhatsAppDelivery, error) {
	return WhatsAppDelivery{RequestID: r.RequestID, State: "accepted", Receipt: "local-" + r.RequestID}, nil
}

func (f *sampleWorkspace) configureChannels() {
	p := &hostedTestProvider{channel: "whatsapp", url: "https://provider.invalid/authorize"}
	line := &hostedTestProvider{channel: "line", url: p.url}
	fake := &hostingFake{meter: hostingMeter{Unit: "quota", MaxUnits: 70, UnitPrice: 1}, authorization: "customer_owned", app: f.App, t: f.t, reply: hostingReply}
	f.adapters = serviceAdapters{accounts: []HostedAuthorizationProvider{p, line}, messaging: sampleMessenger{}, hosting: map[string]hostingAdapter{p.Provider(): fake}}
}

func (f *sampleWorkspace) channels() {
	for _, provider := range f.adapters.accounts {
		p := provider.(*hostedTestProvider)
		handshake := f.call("POST", "hosted-accounts/begin", result{"channel": p.Channel()})
		expires := time.Now().Add(3 * time.Hour)
		p.grant.ExpiresAt = &expires
		p.grant.Name = map[string]string{"whatsapp": "WhatsApp 售后", "line": "LINE 咨询"}[p.Channel()]
		link := f.call("POST", "hosted-accounts/"+handshake["id"].(string)+"/link", result{})
		id := link["account_id"].(string)
		f.call("PUT", "hosted-accounts/"+id+"/members", result{"members": []string{f.agent}, "version": 1})
		event := WhatsAppEvent{Channel: p.Channel(), Provider: p.Provider(), Account: p.grant.ExternalID, EventID: "sample-" + p.Channel(), ExternalID: "visitor", Name: "Mina", Body: "Can I change the delivery date?", Country: "US", Language: "en", Phone: "+12025550106", Group: "会员", Source: "网站"}
		if p.Channel() == "line" {
			event.Name, event.Body, event.Phone = "Yuki", "Do you have a blue bag?", "+12025550107"
		}
		r := waRequest("", "")
		r.Header.Set("X-Test", "verified")
		incoming, e := (&waService{f.App, &waMock{event: event}}).receiveChannel(r, p.Channel() == "line")
		chatMust(f.t, e)
		if p.Channel() == "line" {
			continue
		}
		person := incoming.(result)["contact"].(string)
		f.call("POST", "whatsapp/"+person+"/messages", result{"request_id": newID(), "body": "Yes, which date would work for you?"})
		res := f.call("POST", "hosting/quote", result{"account_id": id})
		q := res["quote"].(map[string]any)
		path := "hosting/" + res["id"].(string)
		f.call("POST", path+"/start", result{"request_id": newID(), "limit": q["limit"], "unit_name": q["unit_name"], "max_units": q["max_units"], "unit_price": q["unit_price"], "expires_at": q["expires_at"], "confirm_hosting": true})
		f.call("POST", path+"/stop", result{"request_id": newID()})
	}
}

func TestSampleWorkspaceIntegrity(t *testing.T) {
	f := newSampleWorkspace(t)
	var transferred, scored reception
	var sessions struct{ Items []reception }
	chatMust(t, json.Unmarshal(f.request("GET", "sessions", nil).Body.Bytes(), &sessions))
	for _, item := range sessions.Items {
		switch item.Name {
		case "周雨":
			transferred = item
		case "顾晓":
			scored = item
		}
	}
	if transferred.AssigneeID != f.agent || transferred.Transfers != 1 || scored.Status != "closed" {
		t.Fatal("expected a handoff to the after-sales agent and a closed review session")
	}
	checks := []struct{ path, want string }{
		{"sessions/" + transferred.ID + "/messages", "已为您登记换货"},
		{"conversations/" + transferred.ConversationID + "/messages", "请查看外包装情况"},
		{"contacts/" + transferred.ContactID + "/fields", "杭州"},
		{"quality/" + scored.ID, "说明了发货期限"},
		{"members", "林夏"}, {"roles", "售后专员"}, {"roster", "日班"}, {"bindings", "许言"},
		{"binding-targets", f.agent}, {"permissions", `"website_access":true`}, {"views", "售后待回复"},
		{"login-log", "Chrome"}, {"online-log", "陈晨"}, {"audit", "digest.created"}, {"busy", `"busy":false`},
		{"customers", `"total":11`}, {"customers?channel=website", `"total":9`}, {"site-plugins", "海外站"}, {"proxies", "测试代理"}, {"proxies", `"telegram":1`}, {"conversations", "方禾"}, {"sessions?status=active", "周雨"}, {"sessions?status=history", "吴桐"},
		{"sessions?status=closed", "顾晓"}, {"sessions?status=unassigned", "宋晴"}, {"sessions", `"transfers":1`},
		{"customer-fields", "所在城市"}, {"orders", "轻旅双肩包"}, {"tickets", "背包划痕换货"},
		{"quality", "解释清晰"}, {"schedule", "确认换色结果"}, {"tags", "服务类型"}, {"lifecycle", "已下单"},
		{"risk", "重复扣款"}, {"automation", "换货提示"}, {"replies", "查询物流"},
		{"knowledge", "退换货条件"}, {"knowledge/questions", "换货的运费由谁承担"}, {"materials", "寄回说明"},
		{"campaigns", "会员回访"}, {"broadcast-templates", "发货提醒"}, {"message-templates", "order_ready"},
		{"social-posts", "春季上新"}, {"sms", "预约提醒"}, {"friend-imports", `"total":2`},
		{"diversions", "会员服务入口"}, {"referrals", `"enabled":true`}, {"archive-imports", "云帆旧站"},
		{"bot", `"effective":false`}, {"ai/settings", `"mode":"disabled"`}, {"ai/tools", `"effective":false`},
		{"ai/staff", "小帆"}, {"ai/staff/check", `"configured":false`}, {"stage-ai", `"lifecycle":true`},
		{"analysis-ai", "配送时效"}, {"channel-bot", "LINE 咨询"}, {"appstore", `"catalog"`},
		{"business-api", "order_lookup"}, {"open-platform", "订单同步示例"}, {"hosted-accounts", "WhatsApp 售后"},
		{"hosted-accounts", "LINE 咨询"}, {"hosting", `"eligible":true`}, {"whatsapp", "Mina"},
		{"reports", `"contacts":8`}, {"reports/dashboard", `"visitor_returns":1`}, {"reports/dashboard?mode=channel", "LINE 咨询"}, {"reports/dashboard?mode=channel", `"visitor_returns":null`}, {"reports/service", `"ratings":3`},
		{"reports/service?mode=workload", "陈晨"}, {"reports/customers", "方禾"}, {"reports/social-accounts", `"available":false`},
		{"reports/hosting", `"cost":"48"`}, {"reports/ai-efficiency", `"classification_seconds":90`},
		{"reports/alerts", `"unassigned"`}, {"reports/digests", `"kind":"custom"`}, {"reports/digests/schedule", `"enabled":true`},
		{"reports/big-table", "陈晨"}, {"reports/busy-stats", "团队例会"}, {"reports/funnel", "方禾"},
		{"reports/issues", `"total":3`}, {"session-analysis", "配送时效"},
		{"billing", `"balance":1152`}, {"billing/ledger", `"kind":"settle"`}, {"billing/orders", "workspace"},
		{"billing/catalog", "fixture"}, {"providers", `"payment_configured":true`},
	}
	for _, c := range checks {
		w := f.request("GET", c.path, nil)
		if w.Code != 200 || !json.Valid(w.Body.Bytes()) || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("GET %s: HTTP %d missing %q", c.path, w.Code, c.want)
		}
	}
	open := f.call("GET", "open-platform", nil)
	clients := open["items"].([]any)
	if open["ready"] != true || len(clients) != 1 || clients[0].(map[string]any)["enabled"] != false {
		t.Error("expected one disabled app with a workspace signing key")
	}
	expectCreditState(t, f.App, f.owner, 1152, 0, 3)
	t.Logf("Checked %d project API responses", len(checks))
}
