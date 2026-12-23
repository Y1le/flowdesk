package main

import (
	"database/sql"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type auditEvent struct{ category, zh, en string }

var auditCategories = map[string][2]string{
	"team": {"团队与设置", "Team and settings"}, "customers": {"客户", "Customers"}, "service": {"客服", "Service"},
	"marketing": {"营销", "Marketing"}, "ai": {"AI 与知识库", "AI and knowledge"}, "other": {"其他", "Other"},
}

var auditEvents = map[string]auditEvent{
	"channel.bot.settings":          {"ai", "更新账号机器人授权", "Channel bot consent changed"},
	"channel.bot.pause":             {"ai", "人工接管账号会话", "Channel conversation taken over"},
	"channel.bot.resume":            {"ai", "恢复账号机器人", "Channel bot resumed"},
	"hosted.begin":                  {"service", "发起账号授权", "Start account authorization"},
	"hosted.link":                   {"service", "确认账号授权", "Verify account authorization"},
	"hosted.cancel":                 {"service", "取消账号授权", "Cancel account authorization"},
	"hosted.status":                 {"service", "核对账号状态", "Check account status"},
	"hosted.disconnect":             {"service", "断开账号授权", "Disconnect account"},
	"hosted.members":                {"service", "更新账号成员", "Update account members"},
	"customer.export":               {"service", "导出客户列表", "Customer list exported"},
	"customer.delete":               {"service", "移入回收站", "Customers archived"},
	"customer.restore":              {"service", "恢复客户", "Customers restored"},
	"customer.group.create":         {"service", "新增群聊分组", "Group category created"},
	"customer.group.delete":         {"service", "删除群聊分组", "Group category removed"},
	"customer.group.assign":         {"service", "分配群聊分组", "Group category assigned"},
	"customer.group.rename":         {"service", "重命名群聊分组", "Group category renamed"},
	"crm.orders.export":             {"service", "订单导出", "Orders exported"},
	"crm.orders.conversion.granted": {"service", "授权订单转化回传", "Order conversion authorized"},
	"crm.orders.conversion.revoked": {"service", "撤销订单转化回传", "Order conversion authorization revoked"},
	"site_plugin.created":           {"service", "新增插件", "Plugin created"},
	"site_plugin.updated":           {"service", "修改插件", "Plugin updated"},
	"site_plugin.deleted":           {"service", "停用并删除插件", "Plugin deleted"},
	"site_plugin.bindings":          {"service", "分配插件成员", "Plugin access updated"},
	"site_plugin.distributed":       {"service", "分配插件队列", "Plugin queue distributed"},
	"site_plugin.claim":             {"service", "接入会话", "Chat claimed"},
	"site_plugin.close":             {"service", "结束会话", "Chat closed"},
	"site_plugin.assign":            {"service", "转接会话", "Chat assigned"},
	"site_plugin.unassign":          {"service", "退回队列", "Chat returned"},
	"site_plugin.reopen":            {"service", "重开会话", "Chat reopened"},
	"site_plugin.outgoing":          {"service", "回复消息", "Reply sent"},
	"site_plugin.note":              {"service", "添加内部备注", "Internal note added"},
	"reply.library.create":          {"service", "创建话术库", "Reply library created"},
	"reply.import":                  {"service", "导入话术", "Replies imported"},
	"reply.export":                  {"service", "导出话术", "Replies exported"},
	"reply.sync":                    {"service", "同步话术到知识库", "Replies synced to knowledge base"},
	"draft.authorized":              {"marketing", "授权周期群发", "Campaign delivery authorized"},
	"draft.restored":                {"marketing", "恢复群发草稿", "Campaign restored"},
	"draft.paused":                  {"marketing", "暂停群发排期", "Campaign paused"},
	"draft.scheduled":               {"marketing", "启用群发排期", "Campaign scheduled"},
	"automation.plugin_enable":      {"ai", "启用插件自动化规则", "Plugin rule enabled"},
	"automation.plugin_disable":     {"ai", "停用插件自动化规则", "Plugin rule disabled"},
	"proxy.create":                  {"team", "添加代理", "Proxy created"},
	"proxy.update":                  {"team", "修改代理", "Proxy updated"},
	"proxy.delete":                  {"team", "删除代理", "Proxy deleted"},
	"proxy.detect":                  {"team", "检测代理", "Proxy checked"},
	"proxy.bind":                    {"team", "绑定代理", "Proxy binding requested"},
	"proxy.unbind":                  {"team", "解绑代理", "Proxy unbinding requested"},
	"proxy.query":                   {"team", "核对代理绑定", "Proxy binding checked"},
	"hosting.export":                {"service", "导出托管效果", "Hosting report exported"},
	"hosting.start":                 {"service", "确认托管额度", "Hosting quota confirmed"},
	"hosting.pause":                 {"service", "暂停托管", "Hosting paused"},
	"hosting.resume":                {"service", "恢复托管", "Hosting resumed"},
	"hosting.stop":                  {"service", "停止托管", "Hosting stopped"},
	"hosting.reconcile":             {"service", "核对托管回执", "Hosting receipt reconciled"},
	"whatsapp.reply":                {"customers", "回复客户", "WhatsApp reply"},
	"whatsapp.batch":                {"customers", "批量更新客户", "WhatsApp batch updated"},
	"whatsapp.export":               {"customers", "导出客户", "WhatsApp customers exported"},
	"ai.tools.consent":              {"ai", "配置工具授权", "Tool permissions changed"},
	"ai.tools.run":                  {"ai", "调用工具", "AI tool invoked"},
	"site_plugin.bot.settings":      {"ai", "配置插件机器人", "Plugin bot configured"},
	"site_plugin.bot.pause":         {"ai", "暂停插件机器人", "Plugin bot paused"},
	"site_plugin.bot.resume":        {"ai", "恢复插件机器人", "Plugin bot resumed"},
	"site_plugin.bot.generate":      {"ai", "生成插件回复候选", "Plugin suggestions requested"},
	"bot.settings":                  {"ai", "配置机器人", "Bot configured"},
	"bot.pause":                     {"ai", "暂停接待", "Bot paused"},
	"bot.resume":                    {"ai", "恢复接待", "Bot resumed"},
	"bot.generate":                  {"ai", "生成候选", "Generate suggestions"},
	"appstore.install":              {"ai", "安装应用", "App installed"},
	"appstore.save":                 {"ai", "保存应用配置", "App configured"},
	"appstore.enable":               {"ai", "启用应用", "App enabled"},
	"appstore.disable":              {"ai", "停用应用", "App disabled"},
	"appstore.check":                {"ai", "检查应用配置", "App checked"},
	"appstore.revoke":               {"ai", "撤回应用授权", "App revoked"},
	"appstore.uninstall":            {"ai", "卸载应用", "App uninstalled"},
	"business_api.create":           {"ai", "创建业务接口", "Business API created"},
	"business_api.update":           {"ai", "编辑业务接口", "Business API updated"},
	"business_api.delete":           {"ai", "删除业务接口", "Business API deleted"},
	"business_api.approve":          {"ai", "批准写入", "Write approved"},
	"business_api.start":            {"ai", "开始调用", "Business call started"},
	"business_api.finish":           {"ai", "结束调用", "Business call finished"},
	"open.saved":                    {"team", "更新开放应用", "API app saved"},
	"open.rotate":                   {"team", "轮换应用密钥", "API keys rotated"},
	"open.disable":                  {"team", "停用开放应用", "API app disabled"},
	"archive.chunk":                 {"customers", "写入归档分片", "History batch imported"},
	"archive.reverted":              {"customers", "回滚历史归档", "History import reverted"},
	"referral.changed":              {"marketing", "更改邀请链接", "Referral link changed"},
	"referral.accepted":             {"marketing", "确认分销邀请", "Referral accepted"},
	"diversion.saved":               {"marketing", "保存分流链接", "Routing link saved"},
	"friend.import":                 {"marketing", "导入好友名单", "Friend list imported"},
	"friend.exclude":                {"marketing", "登记好友退订", "Friend request opt-out recorded"},
	"sms.created":                   {"marketing", "创建短信草稿", "SMS draft created"},
	"sms.updated":                   {"marketing", "修改短信草稿", "SMS draft updated"},
	"sms.deleted":                   {"marketing", "删除短信草稿", "SMS draft deleted"},
	"sms.suppressed":                {"marketing", "登记短信退订", "SMS opt-out recorded"},
	"sms.queued":                    {"marketing", "提交短信批次", "SMS batch queued"},
	"analysis.ai.consent":           {"ai", "修改会话分析授权", "Analysis consent changed"},
	"website.bindings":              {"team", "更新网站渠道绑定", "Website bindings updated"},
	"website.distribute":            {"team", "分配网站队列", "Website queue distributed"},
	"role.created":                  {"team", "创建客服角色", "Agent role created"},
	"role.updated":                  {"team", "修改客服角色", "Agent role updated"},
	"role.deleted":                  {"team", "删除客服角色", "Agent role deleted"},
	"role.assigned":                 {"team", "分配客服角色", "Agent role assigned"},
	"role.unassigned":               {"team", "撤销客服角色", "Agent role removed"},
	"contact.export":                {"customers", "导出客户", "Customers exported"},
	"efficiency.parameters":         {"ai", "修改人力成本参数", "Labor assumptions updated"},
	"alert.config":                  {"service", "修改告警配置", "Alert rule updated"},
	"alert.ack":                     {"service", "确认告警", "Alert acknowledged"},
	"alert.opened":                  {"service", "触发告警", "Alert opened"},
	"alert.recovered":               {"service", "告警恢复", "Alert recovered"},
	"alert.disabled":                {"service", "停用告警", "Alert disabled"},
	"social.created":                {"marketing", "创建社媒帖子", "Social post created"},
	"social.updated":                {"marketing", "更新社媒帖子", "Social post updated"},
	"social.deleted":                {"marketing", "删除社媒帖子", "Social post deleted"},
	"social.queued":                 {"marketing", "社媒帖子排队", "Social post queued"},
	"digest.created":                {"service", "生成经营报告", "Report generated"},
	"digest.updated":                {"service", "编辑报告总结", "Report notes edited"},
	"digest.schedule":               {"service", "修改周报计划", "Weekly report schedule changed"},
	"message_template.created":      {"marketing", "创建消息模板", "Message template created"},
	"message_template.updated":      {"marketing", "更新消息模板", "Message template updated"},
	"message_template.deleted":      {"marketing", "删除消息模板", "Message template deleted"},
	"analysis.annotated":            {"service", "标注会话分析", "Session annotated"},
	"analysis.category":             {"service", "管理会话分类", "Session category changed"},
	"busy.start":                    {"team", "开始忙碌", "Busy period started"},
	"busy.end":                      {"team", "结束忙碌", "Busy period ended"},
	"material.upload":               {"ai", "上传素材", "Material uploaded"},
	"material.update":               {"ai", "编辑素材", "Material updated"},
	"material.sync":                 {"ai", "素材同步到知识库", "Material published to knowledge base"},
	"material.unlink":               {"ai", "取消知识库关联", "Material unlinked"},
	"material.delete":               {"ai", "删除素材", "Material deleted"},
	"risk.settings":                 {"customers", "更新检测设置", "Risk settings updated"},
	"risk.rule":                     {"customers", "更新检测规则", "Risk rule updated"},
	"risk.flag":                     {"customers", "标记风险", "Risk flagged"},
	"risk.decision":                 {"customers", "复核风险", "Risk reviewed"},
	"risk.contact":                  {"customers", "修改风险名单", "Risk list changed"},
	"view.created":                  {"team", "创建会话视图", "Inbox view created"},
	"view.updated":                  {"team", "修改会话视图", "Inbox view updated"},
	"view.deleted":                  {"team", "删除会话视图", "Inbox view deleted"},
	"view.permissions":              {"team", "设置视图权限", "View permissions updated"},
	"ai.settings":                   {"ai", "更新模型设置", "Model settings updated"},
	"ai.staff.create":               {"ai", "创建AI 员工", "AI staff profile created"},
	"ai.staff.delete":               {"ai", "删除AI 员工", "AI staff profile deleted"},
	"ai.staff.update":               {"ai", "更新AI 员工", "AI staff profile updated"},
	"automation.create":             {"service", "创建自动化规则", "Automation rule created"},
	"automation.delete":             {"service", "删除自动化规则", "Automation rule deleted"},
	"automation.disable":            {"service", "停用自动化规则", "Automation rule disabled"},
	"automation.enable":             {"service", "启用自动化规则", "Automation rule enabled"},
	"broadcast_template.created":    {"marketing", "创建群发模板", "Campaign template created"},
	"broadcast_template.deleted":    {"marketing", "删除群发模板", "Campaign template deleted"},
	"broadcast_template.updated":    {"marketing", "更新群发模板", "Campaign template updated"},
	"crm.orders.cancelled":          {"service", "订单已取消", "Order cancelled"},
	"crm.orders.fulfilled":          {"service", "订单已履约", "Order fulfilled"},
	"crm.orders.paid":               {"service", "订单已付款", "Order paid"},
	"crm.orders.pending":            {"service", "订单待付款", "Order pending"},
	"crm.orders.refunded":           {"service", "订单已退款", "Order refunded"},
	"crm.tickets.closed":            {"service", "工单已关闭", "Ticket closed"},
	"crm.tickets.completed":         {"service", "工单已完成", "Ticket completed"},
	"crm.tickets.pending":           {"service", "工单待处理", "Ticket pending"},
	"crm.tickets.processing":        {"service", "工单处理中", "Ticket in progress"},
	"draft.created":                 {"marketing", "创建群发草稿", "Campaign draft created"},
	"draft.deleted":                 {"marketing", "群发草稿移入回收站", "Campaign draft moved to trash"},
	"draft.updated":                 {"marketing", "更新群发草稿", "Campaign draft updated"},
	"field.agent":                   {"customers", "成员更新字段值", "Agent changed a field"},
	"field.created":                 {"customers", "创建自定义字段", "Custom field created"},
	"field.deleted":                 {"customers", "删除自定义字段", "Custom field deleted"},
	"field.sdk":                     {"customers", "插件更新字段值", "Widget changed a field"},
	"field.updated":                 {"customers", "更新自定义字段", "Custom field updated"},
	"knowledge.create":              {"ai", "创建知识库资料", "Knowledge entry created"},
	"knowledge.delete":              {"ai", "删除知识库资料", "Knowledge entry deleted"},
	"knowledge.update":              {"ai", "更新知识库资料", "Knowledge entry updated"},
	"lifecycle.enabled":             {"customers", "设置客户生命周期", "Lifecycle setting changed"},
	"member.joined":                 {"team", "加入项目", "Member joined"},
	"member.removed":                {"team", "移除项目成员", "Member removed"},
	"project.created":               {"team", "创建项目", "Project created"},
	"project.updated":               {"team", "更新项目设置", "Project settings updated"},
	"quality.dispute":               {"service", "提交质检申诉", "Quality score disputed"},
	"quality.label":                 {"service", "添加质检标签", "Quality label added"},
	"quality.review":                {"service", "复核质检评分", "Quality score reviewed"},
	"quality.score":                 {"service", "提交质检评分", "Quality score recorded"},
	"question.approve":              {"ai", "审核通过问题", "Question approved"},
	"question.reject":               {"ai", "驳回问题", "Question rejected"},
	"question.submit":               {"ai", "提交问题", "Question submitted"},
	"reply.create":                  {"service", "创建快捷话术", "Saved reply created"},
	"reply.delete":                  {"service", "删除快捷话术", "Saved reply deleted"},
	"reply.update":                  {"service", "更新快捷话术", "Saved reply updated"},
	"roster.assign":                 {"team", "分配班次", "Shift assigned"},
	"roster.availability":           {"team", "更新在线状态", "Availability updated"},
	"roster.enforce":                {"team", "更改排班约束", "Roster enforcement changed"},
	"schedule.cancel":               {"customers", "取消跟进", "Follow-up cancelled"},
	"schedule.complete":             {"customers", "完成跟进", "Follow-up completed"},
	"schedule.create":               {"customers", "创建跟进计划", "Follow-up created"},
	"schedule.delete":               {"customers", "删除跟进计划", "Follow-up deleted"},
	"schedule.dismiss":              {"customers", "忽略跟进提醒", "Reminder dismissed"},
	"schedule.reopen":               {"customers", "重新打开跟进", "Follow-up reopened"},
	"schedule.update":               {"customers", "更新跟进计划", "Follow-up updated"},
	"session.export":                {"service", "导出会话", "Sessions exported"},
	"session.labels":                {"service", "更新会话标签", "Session labels updated"},
	"shift.create":                  {"team", "创建班次", "Shift created"},
	"shift.delete":                  {"team", "删除班次", "Shift deleted"},
	"shift.update":                  {"team", "更新班次", "Shift updated"},
	"stage.assigned":                {"customers", "分配客户阶段", "Stage assigned"},
	"stage.created":                 {"customers", "创建客户阶段", "Stage created"},
	"stage.deleted":                 {"customers", "删除客户阶段", "Stage deleted"},
	"stage.updated":                 {"customers", "更新客户阶段", "Stage updated"},
	"tag.created":                   {"customers", "创建标签", "Tag created"},
	"tag.deleted":                   {"customers", "删除标签", "Tag deleted"},
	"tag.linked":                    {"customers", "关联客户标签", "Tag linked"},
	"tag.unlinked":                  {"customers", "取消关联客户标签", "Tag unlinked"},
	"tag.updated":                   {"customers", "更新标签", "Tag updated"},
	"tag_group.created":             {"customers", "创建标签组", "Tag group created"},
	"tag_group.deleted":             {"customers", "删除标签组", "Tag group deleted"},
	"tag_group.updated":             {"customers", "更新标签组", "Tag group updated"},
}

func auditDetail(action, detail string) string {
	switch action {
	case "project.updated":
		if validZone(detail) {
			return detail
		}
	case "ai.settings":
		if detail == "disabled" || detail == "byok" || detail == "platform" {
			return detail
		}
	case "roster.enforce", "roster.availability", "lifecycle.enabled":
		if detail == "true" || detail == "false" {
			return detail
		}
	}
	return ""
}

func recordRequest(tx *sql.Tx, r *http.Request, s Scope, action, detail string) error {
	// Only the mux template and the direct peer's network belong in the audit trail.
	_, err := tx.ExecContext(r.Context(), `INSERT INTO audit(project_id,actor_id,action,detail,request_pattern,request_network)
 VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,'')::cidr)`, s.Project, s.User, action, detail, r.Pattern, loginNetwork(r.RemoteAddr))
	if err != nil {
		return err
	}
	return signal(tx, s.Project)
}

func auditParams(code, detail, request string) string {
	if request == "" || detail == "" {
		return ""
	}
	switch code {
	case "project.updated":
		return "timezone=" + detail
	case "roster.availability":
		return "online=" + detail
	case "roster.enforce":
		return "enforced=" + detail
	}
	return ""
}

func auditCell(value string) string {
	trimmed := strings.TrimLeftFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ufeff' })
	if trimmed != "" && strings.ContainsAny(trimmed[:1], "=+-@") {
		return "'" + value
	}
	return value
}

func (a *App) audit(r *http.Request, s Scope) (any, error) { return a.auditQuery(r, s, nil) }
func (a *App) auditExport(w http.ResponseWriter, r *http.Request) {
	a.exportLog(w, r, a.auditQuery)
}

func (a *App) exportLog(w http.ResponseWriter, r *http.Request, query func(*http.Request, Scope, http.ResponseWriter) (any, error)) {
	s, err := a.scope(r)
	if err == nil {
		_, err = query(r, s, w)
	}
	if err != nil {
		if w.Header().Get("Content-Disposition") != "" {
			panic(http.ErrAbortHandler)
		}
		respond(w, nil, err)
	}
}

func logCSV(w http.ResponseWriter, filename string, header []string) (*csv.Writer, error) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	if _, err := w.Write([]byte("\ufeff")); err != nil {
		return nil, err
	}
	writer := csv.NewWriter(w)
	writer.UseCRLF = true
	return writer, writer.Write(header)
}

func logOwnerZone(r *http.Request, tx *sql.Tx, s Scope) (string, error) {
	var tz string
	err := tx.QueryRowContext(r.Context(), `SELECT p.timezone FROM projects p JOIN members m ON m.project_id=p.id
 WHERE p.id=$1 AND m.user_id=$2 AND m.role='owner'`, s.Project, s.User).Scan(&tz)
	if err == sql.ErrNoRows {
		return "", problem(403, "Owner access required")
	}
	return tz, err
}

func (a *App) auditQuery(r *http.Request, s Scope, w http.ResponseWriter) (any, error) {
	if s.Role != "owner" {
		return nil, problem(403, "Owner access required")
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	tz, err := logOwnerZone(r, tx, s)
	if err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(tz)
	if err != nil {
		return nil, err
	}
	q := r.URL.Query()
	from, err := loginBoundary(q.Get("from"), zone, false)
	if err != nil {
		return nil, err
	}
	to, err := loginBoundary(q.Get("to"), zone, true)
	if err != nil {
		return nil, err
	}
	legacy := len(q) == 0 && w == nil
	page, size := 1, 20
	if legacy {
		size = 100
	}
	if q.Has("page") {
		page, _ = strconv.Atoi(q.Get("page"))
	}
	if q.Has("size") {
		size, _ = strconv.Atoi(q.Get("size"))
	}
	search, category, member := strings.ToLower(strings.TrimSpace(q.Get("q"))), q.Get("category"), q.Get("member")
	outcome := q.Get("result")
	if outcome != "" && outcome != "success" && outcome != "failure" {
		return nil, problem(400, "Invalid audit result")
	}
	_, known := auditCategories[category]
	if page < 1 || page > 1000000 || size < 1 || size > 100 || category != "" && !known || len(member) > 64 || utf8.RuneCountInString(search) > 120 || strings.ContainsRune(member+search, 0) || from != nil && to != nil && !from.Before(*to) {
		return nil, problem(400, "Invalid audit filters")
	}
	lang := 0
	if q.Get("lang") == "en" {
		lang = 1
	}
	system := [2]string{"系统", "System"}[lang]
	allowed, match := []string{}, []string{}
	for code, ev := range auditEvents {
		if ev.category == category || category == "other" {
			allowed = append(allowed, code)
		}
		if search != "" && strings.Contains(strings.ToLower(code+" "+ev.zh+" "+ev.en), search) {
			match = append(match, code)
		}
	}
	const where = ` FROM audit a LEFT JOIN users u ON u.id=a.actor_id
 WHERE a.project_id=$1 AND ($2::timestamptz IS NULL OR a.created_at >= $2)
 AND ($3::timestamptz IS NULL OR a.created_at < $3) AND ($4::text='' OR COALESCE(a.actor_id,'system')=$4)
 AND ($5::text='' OR (a.action=ANY($6::text[]))<>($5='other'))
 AND ($7::text='' OR strpos(lower(COALESCE(u.name,'系统 System')),$7)>0 OR a.action=ANY($8::text[]))
 AND $9::boolean`
	args := []any{s.Project, from, to, member, category, allowed, search, match, outcome != "failure"}
	total := 0
	actors := []result{}
	if w == nil && !legacy {
		if err = tx.QueryRowContext(ctx, "SELECT count(*)"+where, args...).Scan(&total); err != nil {
			return nil, err
		}
		people, e := tx.QueryContext(ctx, `SELECT DISTINCT COALESCE(a.actor_id,'system'),COALESCE(u.name,$2)
  FROM audit a LEFT JOIN users u ON u.id=a.actor_id WHERE a.project_id=$1 ORDER BY 2,1`, s.Project, system)
		if e != nil {
			return nil, e
		}
		defer people.Close()
		for people.Next() {
			var id, name string
			if e = people.Scan(&id, &name); e != nil {
				return nil, e
			}
			actors = append(actors, result{"id": id, "name": name})
		}
		if e = people.Err(); e != nil {
			return nil, e
		}
	}
	query := `SELECT COALESCE(u.name,''),a.action,a.detail,a.created_at,COALESCE(a.request_pattern,''),COALESCE(a.request_network::text,'')` + where + " ORDER BY a.id DESC"
	if w == nil {
		query += " LIMIT $10 OFFSET $11"
		args = append(args, size, (page-1)*size)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var writer *csv.Writer
	if w != nil {
		writer, err = logCSV(w, "audit.csv", [][]string{
			{"时间 (" + tz + ")", "成员", "分类", "操作", "请求", "IP（脱敏）", "结果", "参数", "详情"},
			{"Time (" + tz + ")", "Member", "Category", "Action", "Request", "Masked IP", "Result", "Parameters", "Details"},
		}[lang])
		if err != nil {
			return nil, err
		}
	}
	items := []result{}
	for rows.Next() {
		var name, code, detail, request, ip string
		var at time.Time
		if err = rows.Scan(&name, &code, &detail, &at, &request, &ip); err != nil {
			return nil, err
		}
		if name == "" {
			name = system
		}
		ev, ok := auditEvents[code]
		if !ok {
			code = "other"
			ev = auditEvent{"other", "其他操作", "Other action"}
		}
		categoryName := auditCategories[ev.category][lang]
		label := [2]string{ev.zh, ev.en}[lang]
		detail = auditDetail(code, detail)
		params := auditParams(code, detail, request)
		if writer != nil {
			missing := [2]string{"未记录", "Not recorded"}[lang]
			if request == "" {
				request, params = missing, missing
			} else if params == "" {
				params = [2]string{"已隐藏", "Hidden"}[lang]
			}
			if ip == "" {
				ip = missing
			}
			if err = writer.Write([]string{at.In(zone).Format("2006-01-02 15:04:05 -07:00"), auditCell(name), categoryName, label,
				auditCell(request), ip, [2]string{"已提交", "Committed"}[lang], auditCell(params), auditCell(detail)}); err != nil {
				return nil, err
			}
			continue
		}
		items = append(items, result{"name": name, "action": code, "detail": detail, "at": at, "category": categoryName, "label": label,
			"result": "success", "request": request, "ip": ip, "params": params})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if writer != nil {
		writer.Flush()
		return nil, writer.Error()
	}
	if legacy {
		return items, nil
	}
	categories := map[string]string{}
	for key, title := range auditCategories {
		categories[key] = title[lang]
	}
	return result{"items": items, "total": total, "page": page, "size": size, "actors": actors, "categories": categories, "timezone": tz}, nil
}
