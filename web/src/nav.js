import {t,state} from './client'

function group(zh,en,...links) {
 const heading={zh,en}
 return links.map(([path,zh,en,icon])=>({path,zh,en,icon,group:heading}))
}

function row(zh,en,icon,...groups) {
 const pages=typeof groups[0]==='string' ? [{path:groups[0],zh,en,icon}] : groups.flat()
 const paths=pages.map(page=>page.path)
 return {zh,en,icon,path:paths[0],paths,pages}
}

export const sections=[
 {zh:'工作台',en:'WORKSPACE',items:[
  row('首页','Home','home-5','/home'),
  row('聊天','Chat','chat-3','/chat'),
  row('集成','Integrations','puzzle',
   group('','',
    ['/channels/overview','社媒','Social channels','links'],
    ['/channels/plugin','网站客服','Website chat','chat-3'],
    ['/channels/proxy_manage','代理管理','Proxy settings','global'])),
  row('项目积分','Credits','box-3','/settings/team/subscription')]},
 {zh:'业务运营',en:'OPERATIONS',items:[
  row('客户','Customers','contacts-book',
   group('客户管理','Customers',
    ['/customer/list','客户列表','Customers','contacts-book'],
    ['/customer/whatsapp','WhatsApp客户','WhatsApp customers','whatsapp'],
    ['/customer/orders','订单管理','Orders','shopping-bag-3'],
    ['/customer/tickets','工单管理','Tickets','customer-service-2'],
    ['/customer/tags','标签列表','Tags','price-tag-3']),
   group('沟通与资源','Communication & resources',
    ['/customer/sessions','会话列表','Conversations','chat-3'],
    ['/customer/schedule','日程管理','Schedule','calendar-schedule'],
    ['/knowledge/library','话术库','Saved replies','chat-quote'],
    ['/knowledge/material','素材库','Materials','folder-image']),
   group('服务与质检','Service & quality',
    ['/customer/session-qc','会话质检','Quality review','chat-check'],
    ['/customer/session-qc/report','质检报表','Quality reports','bar-chart-box'],
    ['/customer/risk-center','风险中心','Risk center','shield-check'],
    ['/settings/team/risk-config','AI风险管理','Risk settings','shield-flash'])),
  row('营销','Marketing','megaphone',
   group('群发触达','Outreach',
    ['/marketing/broadcast','消息群发','Broadcasts','megaphone'],
    ['/marketing/broadcast-template','群发模板','Broadcast templates','file-copy'],
    ['/marketing/social-posts','社媒发帖','Social posts','share-forward'],
    ['/marketing/template','消息模板','Message templates','message-3'],
    ['/marketing/sms','短信营销','SMS marketing','mail-send']),
   group('获客转化','Acquisition',
    ['/marketing/diversion','分流链接','Routing links','links'],
    ['/marketing/batch-add-friends','批量添加好友','Batch add friends','user-add'],
    ['/settings/team/lifecycle','客户生命周期','Customer lifecycle','route'])),
  row('AI 中心','AI center','robot-2',
   group('AI客服','AI support',
    ['/ai-agent/employee','AI员工','AI employees','robot-2'],
    ['/ai-agent/business-api','业务API管理','Business APIs','code-s-slash'],
    ['/ai-agent/knowledge','知识库','Knowledge base','book-open'],
    ['/ai-agent/debug','调试台','Debug console','terminal-box'],
    ['/ai-agent/questions','问题确认','Question review','question-answer']),
   group('自动化','Automation',
    ['/automation','自动化','Automation','share'],
    ['/settings/team/appstore','应用商店','App store','store-2'],
    ['/bot/config','AI机器人','AI bot','robot'],
    ['/settings/team/ai-qc','AI工具','AI tools','magic']),
   group('应用与托管','Apps & hosting',
    ['/nurture/overview','托管中心','Hosting center','cloud'],
    ['/nurture/report','托管效果','Hosting results','server'],
    ['/nurture/accounts','我的账号','My accounts','user-3']))]},
 {zh:'洞察与治理',en:'MANAGEMENT',items:[
  row('报告','Reports','bar-chart-box',
   group('经营分析','Business analytics',
    ['/reports/overview','经营总览','Business overview','pie-chart-2'],
    ['/reports/service-overview','服务概览','Service overview','customer-service-2'],
    ['/reports/dashboard','数据看板','Dashboard','dashboard-3'],
    ['/reports/channel','渠道分析','Channel analysis','bubble-chart'],
    ['/reports/social-accounts','社媒账号数据','Social accounts','share-box'],
    ['/reports/funnel','转化漏斗','Conversion funnel','filter-3'],
    ['/reports/big-table','大报表','Detailed report','table']),
   group('客服效能','Agent performance',
    ['/reports/member-efficiency','成员效率','Member efficiency','team'],
    ['/reports/agent-workload','客服工作量','Agent workload','bar-chart-2'],
    ['/reports/busy-stats','客服忙碌统计','Busy time','time'],
    ['/reports/customer-analysis','客户分析','Customer analysis','user-search'],
    ['/customer/session-qc/analysis','会话分析','Session analysis','chat-4']),
   group('智能与告警','AI & alerts',
    ['/reports/tag','标签报告','Tag report','price-tag-3'],
    ['/reports/ai-efficiency','AI提效报表','AI efficiency','sparkling'],
    ['/reports/digest','自动周报','Report digests','file-chart'],
    ['/reports/issue-analysis','问题分析','Issue analysis','question-answer'],
    ['/reports/alert-panel','异常告警','Alerts','alarm-warning'])),
  row('团队','Team','group',
   group('成员与排班','Agents & scheduling',
    ['/settings/team/members','客服管理','Agents','group'],
    ['/settings/schedule','排班管理','Roster','calendar-schedule'],
    ['/settings/shift-manage','班次管理','Shifts','time'],
    ['/settings/team/bind-agents','绑定客服','Agent bindings','links']),
   group('权限与视图','Roles & views',
    ['/settings/menu-permission','角色管理','Roles','shield-user'],
    ['/settings/team/views','视图管理','Views','layout-grid']),
   group('审计日志','Audit logs',
    ['/settings/monitor/login-log','登录日志','Login log','login-box'],
    ['/settings/monitor/online-log','在线日志','Online log','timer'],
    ['/settings/monitor/operation-log','操作日志','Audit log','history'])),
  row('设置','Settings','settings-3',
   group('','',
    ['/settings/team/system','系统设置','System settings','settings-3'],
    ['/settings/customer-fields','客户字段','Customer fields','list-settings'],
    ['/settings/openapi','开放平台','Open platform','code-s-slash'],
    ['/share','分销','Referrals','share-forward'],
    ['/data-migration','数据迁移服务','Data migration','database-2']),
   group('说明文档','Documentation',
    ['/settings/help/ai-robot','AI 机器人配置教程','AI setup','book-open'],
    ['/settings/help/coze','Coze 国内版接入教程','Coze China','book-open'],
    ['/settings/help/coze-global','Coze 国际版接入教程','Coze Global','book-open'],
    ['/settings/help/dify','Dify 接入教程','Dify','book-open'],
    ['/settings/help/openai-assistant','OpenAI Responses 接入教程','OpenAI Responses','book-open'],
    ['/settings/help/gptbots','GPTBots 接入教程','GPTBots','book-open']),
   group('养号指南','Account guides',
    ['/settings/help/whatsapp-warmup','WhatsApp 养号指南','WhatsApp account guide','whatsapp'],
    ['/settings/help/line-warmup','LINE 养号指南','LINE account guide','line']))]}
]

export const pages=Object.fromEntries([
 ...sections.flatMap(s=>s.items.flatMap(i=>i.pages)),
 {path:'/menu-customization',zh:'菜单管理',en:'Customize menu',icon:'menu-add'}
].map(page=>[page.path,page]))

export function titles() {
 return Object.fromEntries(Object.values(pages).map(({path,zh,en})=>[path,t(zh,en)]))
}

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

export const usageLink={action:'usage',icon:'speed-up',zh:'API调用上线',en:'API usage limits'}

export function searchProject(query,contacts) {
 const normalize=text=>text.toLowerCase().replace(/\s+/g,'')
 const term=normalize(query)
 const matches=value=>normalize(value).includes(term)
 const entries=[],related=[]
 for(const item of availableSections().flatMap(section=>section.items)){
  const moduleMatch=[item.zh,item.en].some(name=>normalize(name)===term)
  for(const path of item.paths){
   const page=pages[path]
   const result={path,icon:page.icon,label:t(page.zh,page.en),hint:item.paths.length>1?t(item.zh,item.en):''}
   if(moduleMatch||matches(page.zh)||matches(page.en))entries.push(result)
   else if(matches(item.zh)||matches(item.en))related.push(result)
   if(path==='/settings/openapi'&&[usageLink.zh,usageLink.en,'API调用上限'].some(matches)){
    entries.push({...usageLink,label:t(usageLink.zh,usageLink.en),hint:result.hint})
   }
  }
 }
 const menu=pages['/menu-customization']
 if(matches(menu.zh)||matches(menu.en))entries.push({...menu,label:t(menu.zh,menu.en)})
 const chats=contacts.filter(contact=>matches(contact.name)).slice(0,6).map(contact=>({
  contact,label:contact.name,icon:'user',hint:t('会话','Chat')
 }))
 return term ? [...entries,...chats,...related] : [...chats,...entries]
}
