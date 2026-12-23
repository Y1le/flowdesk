import {t,state} from './client'
const row=(zh,en,icon,path,...more)=>({zh,en,icon,path,paths:[path,...more]})
export const sections=[
 {zh:'工作台',en:'WORKSPACE',items:[
 row('首页','Home','home-5','/home'),row('聊天','Chat','chat-3','/chat'),row('集成','Integrations','puzzle','/channels/overview','/channels/plugin','/channels/proxy_manage'),row('项目积分','Credits','box-3','/settings/team/subscription')]},
 {zh:'业务运营',en:'OPERATIONS',items:[
 row('客户','Customers','contacts-book','/customer/list','/customer/whatsapp','/customer/orders','/customer/tickets','/customer/tags','/customer/sessions','/customer/schedule','/knowledge/library','/knowledge/material','/customer/session-qc','/customer/session-qc/report','/customer/risk-center','/settings/team/risk-config'),
 row('营销','Marketing','megaphone','/marketing/broadcast','/marketing/broadcast-template','/marketing/social-posts','/marketing/template','/marketing/sms','/marketing/diversion','/marketing/batch-add-friends','/settings/team/lifecycle'),row('AI 中心','AI center','robot-2','/ai-agent/employee','/ai-agent/business-api','/ai-agent/knowledge','/ai-agent/debug','/ai-agent/questions','/automation','/settings/team/appstore','/bot/config','/settings/team/ai-qc','/nurture/overview','/nurture/report','/nurture/accounts')]},
 {zh:'洞察与治理',en:'MANAGEMENT',items:[
 row('报告','Reports','bar-chart-box','/reports/overview','/reports/service-overview','/reports/dashboard','/reports/channel','/reports/social-accounts','/reports/funnel','/reports/big-table','/reports/member-efficiency','/reports/agent-workload','/reports/busy-stats','/reports/customer-analysis','/customer/session-qc/analysis','/reports/tag','/reports/ai-efficiency','/reports/digest','/reports/issue-analysis','/reports/alert-panel'),row('团队','Team','group','/settings/team/members','/settings/schedule','/settings/shift-manage','/settings/team/bind-agents','/settings/menu-permission','/settings/team/views','/settings/monitor/login-log','/settings/monitor/online-log','/settings/monitor/operation-log'),row('设置','Settings','settings-3','/settings/team/system','/settings/customer-fields','/settings/openapi','/share','/data-migration','/settings/help/ai-robot','/settings/help/coze','/settings/help/coze-global','/settings/help/dify','/settings/help/openai-assistant','/settings/help/gptbots','/settings/help/whatsapp-warmup','/settings/help/line-warmup')]}
]
const ownerPages = new Set(['/channels/proxy_manage','/nurture/accounts','/nurture/report','/nurture/overview','/settings/team/ai-qc','/settings/team/appstore','/ai-agent/business-api','/settings/openapi','/data-migration','/share','/marketing/diversion','/marketing/batch-add-friends','/marketing/sms','/reports/social-accounts','/settings/menu-permission','/settings/team/bind-agents','/reports/issue-analysis','/marketing/social-posts','/reports/alert-panel','/reports/ai-efficiency','/reports/digest','/customer/session-qc/analysis','/marketing/template','/reports/busy-stats','/reports/funnel','/reports/big-table','/customer/risk-center','/settings/team/risk-config','/settings/team/views','/reports/dashboard','/reports/channel','/ai-agent/debug','/reports/customer-analysis','/reports/tag','/settings/customer-fields','/reports/service-overview','/reports/member-efficiency','/reports/agent-workload','/settings/monitor/online-log','/automation','/marketing/broadcast','/settings/monitor/operation-log','/settings/monitor/login-log','/marketing/broadcast-template'])
export function allowed(path) {
 return state.project?.role==='owner' || !ownerPages.has(path)
}
export function availableSections() {
 const lifecycle='/settings/team/lifecycle'
 return sections.map(group=>({...group,items:group.items.map(item=>{
   const paths=item.paths.filter(allowed)
   if(state.project?.role!=='owner') {
     if(item.path==='/customer/list') paths.push(lifecycle)
     if(item.path==='/marketing/broadcast') return {...item,paths:paths.filter(p=>p!==lifecycle)}
   }
   return {...item,paths}
 }).filter(item=>item.paths.length)}))
}
export function titles(){
 return {...Object.fromEntries(sections.flatMap(g=>g.items.map(i=>[i.path,t(i.zh,i.en)]))),
 '/customer/tags':t('标签列表','Tags'),
 '/customer/schedule':t('日程管理','Schedule'),
 '/settings/monitor/login-log':t('登录日志','Login log'),
 '/settings/shift-manage':t('班次管理','Shifts'),
 '/settings/schedule':t('排班管理','Roster'),
 '/marketing/broadcast-template':t('群发模板','Broadcast templates'),
 '/settings/monitor/online-log':t('在线日志','Online log'),
 '/reports/service-overview':t('服务概览','Service overview'),
 '/reports/member-efficiency':t('成员效率','Member efficiency'),
 '/reports/agent-workload':t('客服工作量','Agent workload'),
 '/settings/customer-fields':t('客户字段','Customer fields'),
 '/ai-agent/knowledge':t('知识库','Knowledge base'),
 '/ai-agent/questions':t('问题确认','Question review'),
 '/reports/customer-analysis':t('客户分析','Customer analysis'),
 '/reports/tag':t('标签报告','Tag report'),
 '/settings/team/lifecycle':t('客户生命周期','Customer lifecycle'),
 '/ai-agent/debug':t('调试台','Debug console'),
 '/customer/session-qc':t('会话质检','Quality review'),
 '/customer/session-qc/report':t('质检报表','Quality reports'),
 '/reports/dashboard':t('数据看板','Dashboard'),
 '/reports/channel':t('渠道分析','Channel analysis'),
 '/settings/team/views':t('视图管理','Views'),
 '/customer/risk-center':t('风险中心','Risk center'),
 '/settings/team/risk-config':t('AI 风险管理','Risk settings'),
 '/reports/big-table':t('大报表','Detailed report'),
 '/settings/help/ai-robot':t('AI 机器人配置教程','AI setup'),
 '/settings/help/coze':t('Coze 国内版接入教程','Coze China'),
 '/settings/help/coze-global':t('Coze 国际版接入教程','Coze Global'),
 '/settings/help/dify':t('Dify 接入教程','Dify'),
 '/settings/help/openai-assistant':t('OpenAI Responses 接入教程','OpenAI Responses'),
 '/settings/help/gptbots':t('GPTBots 接入教程','GPTBots'),
 '/settings/help/whatsapp-warmup':t('WhatsApp 养号指南','WhatsApp account guide'),
 '/settings/help/line-warmup':t('LINE 养号指南','LINE account guide'),
 '/reports/funnel':t('转化漏斗','Conversion funnel'),
 '/knowledge/material':t('素材库','Materials'),
 '/reports/busy-stats':t('客服忙碌统计','Busy time'),
 '/marketing/template':t('消息模板','Message templates'),
 '/customer/session-qc/analysis':t('会话分析','Session analysis'),
 '/reports/digest':t('自动周报','Report digests'),
 '/reports/ai-efficiency':t('AI 提效报表','AI efficiency'),
 '/reports/alert-panel':t('异常告警','Alerts'),
 '/marketing/social-posts':t('社媒发帖','Social posts'),
 '/reports/issue-analysis':t('问题分析','Issue analysis'),
 '/settings/team/bind-agents':t('绑定客服','Agent bindings'),
 '/settings/menu-permission':t('角色管理','Roles'),
 '/reports/social-accounts':t('社媒账号数据','Social accounts'),
 '/marketing/sms':t('短信营销','SMS marketing'),
 '/marketing/batch-add-friends':t('批量添加好友','Batch add friends'),
 '/marketing/diversion':t('分流链接','Routing links'),
 '/share':t('分销','Referrals'),
 '/data-migration':t('数据迁移服务','Data migration'),
 '/settings/openapi':t('开放平台','Open platform'),
 '/ai-agent/business-api':t('业务 API 管理','Business APIs'),
 '/settings/team/appstore':t('应用商店','App store'),
 '/bot/config':t('AI 机器人','AI bot'),
 '/settings/team/ai-qc':t('AI 工具','AI tools'),
 '/customer/whatsapp':t('WhatsApp 客户','WhatsApp customers'),
 '/nurture/overview':t('托管中心','Hosting center'),
 '/nurture/report':t('托管效果','Hosting results'),
 '/nurture/accounts':t('我的账号','My accounts'),
 '/knowledge/library':t('话术库','Saved replies'),
 '/channels/overview':t('连接渠道','Connect channels'),'/channels/plugin':t('网站客服','Website chat'),'/channels/proxy_manage':t('代理管理','Proxies'),
 '/customer/list':t('客户列表','Customers'),'/customer/orders':t('订单管理','Orders'),'/customer/tickets':t('工单管理','Tickets'),'/customer/sessions':t('会话列表','Conversations'),
 '/settings/monitor/operation-log':t('操作日志','Audit log'),'/menu-customization':t('菜单管理','Customize menu'),'/automation':t('自动化','Automation')}
}
