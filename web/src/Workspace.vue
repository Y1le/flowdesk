<script setup>
import {ref,computed,watch,onBeforeUnmount,defineAsyncComponent,h} from 'vue'
import {state,projectApi,go,toast,loadMe,t,formatTime,failure} from './client'
import {subpaths} from './menu'
import {titles,availableSections} from './nav'
import {statusName,saveCsv} from './chatCommon'
function pageComponent(loader){
 return defineAsyncComponent({
  loader,
  delay:200,
  loadingComponent:()=>h('p',{role:'status',class:'muted'},t('正在打开页面…','Opening page…')),
  errorComponent:()=>h('div',{role:'alert',class:'card'},[
   h('p',t('页面加载失败，请检查网络后重新加载。','Could not load this page. Check your connection and reload.')),
   h('button',{class:'btn',onClick:()=>location.reload()},t('重新加载','Reload'))
  ]),
  onError(error,retry,fail,attempts){if(attempts===1)retry();else fail()}
 })
}
const Tags=pageComponent(()=>import('./Tags.vue'))
const Sessions=pageComponent(()=>import('./Sessions.vue'))
const Schedule=pageComponent(()=>import('./Schedule.vue'))
const LoginLog=pageComponent(()=>import('./LoginLog.vue'))
const Shifts=pageComponent(()=>import('./Shifts.vue'))
const AISettings=pageComponent(()=>import('./AISettings.vue'))
const OnlineLog=pageComponent(()=>import('./OnlineLog.vue'))
const ServiceReports=pageComponent(()=>import('./ServiceReports.vue'))
const CustomerFields=pageComponent(()=>import('./CustomerFields.vue'))
const Knowledge=pageComponent(()=>import('./Knowledge.vue'))
const CustomerReports=pageComponent(()=>import('./CustomerReports.vue'))
const Lifecycle=pageComponent(()=>import('./Lifecycle.vue'))
const AIStaff=pageComponent(()=>import('./AIStaff.vue'))
const Quality=pageComponent(()=>import('./Quality.vue'))
const Dashboard=pageComponent(()=>import('./Dashboard.vue'))
const AuditLog=pageComponent(()=>import('./AuditLog.vue'))
const Views=pageComponent(()=>import('./Views.vue'))
const Risk=pageComponent(()=>import('./Risk.vue'))
const BigTable=pageComponent(()=>import('./BigTable.vue'))
const HelpGuide=pageComponent(()=>import('./HelpGuide.vue'))
const Funnel=pageComponent(()=>import('./Funnel.vue'))
const Materials=pageComponent(()=>import('./Materials.vue'))
const Busy=pageComponent(()=>import('./Busy.vue'))
const MessageTemplates=pageComponent(()=>import('./MessageTemplates.vue'))
const SessionAnalysis=pageComponent(()=>import('./SessionAnalysis.vue'))
const Digests=pageComponent(()=>import('./Digests.vue'))
const Efficiency=pageComponent(()=>import('./Efficiency.vue'))
const Alerts=pageComponent(()=>import('./Alerts.vue'))
const Social=pageComponent(()=>import('./Social.vue'))
const Issues=pageComponent(()=>import('./Issues.vue'))
const Bindings=pageComponent(()=>import('./Bindings.vue'))
const Roles=pageComponent(()=>import('./Roles.vue'))
const SocialReport=pageComponent(()=>import('./SocialReport.vue'))
const SMS=pageComponent(()=>import('./SMS.vue'))
const FriendImport=pageComponent(()=>import('./FriendImport.vue'))
const Diversion=pageComponent(()=>import('./Diversion.vue'))
const Referrals=pageComponent(()=>import('./Referrals.vue'))
const DataMigration=pageComponent(()=>import('./DataMigration.vue'))
const OpenPlatform=pageComponent(()=>import('./OpenPlatform.vue'))
const BusinessAPI=pageComponent(()=>import('./BusinessAPI.vue'))
const AppStore=pageComponent(()=>import('./AppStore.vue'))
const Bot=pageComponent(()=>import('./Bot.vue'))
const AITools=pageComponent(()=>import('./AITools.vue'))
const WhatsApp=pageComponent(()=>import('./WhatsApp.vue'))
const Hosting=pageComponent(()=>import('./Hosting.vue'))
const HostingReport=pageComponent(()=>import('./HostingReport.vue'))
const HostedAccounts=pageComponent(()=>import('./HostedAccounts.vue'))
const emit=defineEmits(['panel','refresh'])
const page=computed(()=>state.route)
const owner=computed(()=>state.project.role==='owner')
const nav=computed(()=>availableSections().flatMap(g=>g.items).find(i=>i.paths.includes(page.value)))
const search=ref(''),days=ref(7),report=ref(null),list=ref([]),members=ref([]),code=ref(''),busy=ref(false),loading=ref(false)
const zones=['UTC',...Intl.supportedValuesOf('timeZone')]
const edited=ref({})
function reset(){const {name,timezone,widget_enabled}=state.project;edited.value={name,timezone,widget_enabled}}
let count=0
async function refresh(clear=false){
 const id=++count
 if(clear){report.value=null;list.value=[];members.value=[];code.value='';search.value='';reset()}
 loading.value=true
 try{
  const request=page.value==='/reports/overview'||page.value==='/home'?'/reports?days='+days.value:page.value==='/customer/list'?'/conversations':page.value==='/settings/team/members'?'/members':null
  if(!request)return
  if(request==='/conversations'){
   const [items,rights]=await Promise.all([projectApi(request),projectApi('/permissions')])
   if(id===count){list.value=items;canExportContacts.value=rights.export_contacts===true}
   return
  }
  const data=await projectApi(request)
  if(id!==count)return
  if(request.startsWith('/reports'))report.value=data
  else if(request==='/members')members.value=data
 }catch(e){if(id===count){canExportContacts.value=false;if(e.status===403)list.value=[];failure(e)}}finally{if(id===count)loading.value=false}
}
const stageMembers=ref(null),canExportContacts=ref(false),exporting=ref(false)
const filtered=computed(()=>list.value.filter(x=>(!stageMembers.value||stageMembers.value.has(x.contact_id))&&[x.name,x.email,x.note,...x.tags,x.last_message].join(' ').toLowerCase().includes(search.value.trim().toLowerCase())))
const visibleMembers=computed(()=>members.value.filter(x=>(x.name+x.email).toLowerCase().includes(search.value.toLowerCase())))
const metrics=computed(()=>{
 let r=report.value
 if(!r)return []
 const duration=n=>n==null?'—':Math.round(n)+' s'
 return [[t('接待客户数','Customers'),r.contacts],[t('接待段数','Sessions'),r.sessions],[t('客户消息','Incoming'),r.incoming],[t('客服与自动回复','Outgoing'),r.outgoing],[t('已结束','Closed'),r.closed],[t('平均人工首响','Avg. human reply'),duration(r.first)],[t('处理时长（中位）','Median duration'),duration(r.median)],[t('会话关闭率','Closure rate'),r.sessions?(r.closed/r.sessions*100).toFixed(1)+'%':'—']]
})
const max=computed(()=>Math.max(1,...(report.value?.trend||[]).flatMap(x=>[x.incoming,x.outgoing])))
function selectChat(id){state.selected=id;go('/chat')}
async function save(){
 busy.value=true
 try{await projectApi('','PATCH',edited.value);await loadMe();reset();toast(t('设置已保存','Settings saved'))}catch(e){failure(e)}finally{busy.value=false}
}
async function invite(){try{code.value=(await projectApi('/invites','POST',{})).token}catch(e){failure(e)}}
async function remove(m){
 if(!window.confirm(t('确认移除此客服？进行中的会话会退回未分配。','Remove agent? Open chats will return to the queue.')))return
 try{await projectApi('/members/'+m.id,'DELETE');await refresh()}catch(e){failure(e)}
}
async function exportRows(){
 if(!canExportContacts.value||exporting.value||!filtered.value.length)return
 const ids=[...new Set(filtered.value.map(contact=>contact.contact_id))]
 if(ids.length>5000){toast(t('每次最多导出 5000 人，请缩小筛选范围。','Filter to at most 5,000 customers before exporting.'));return}
 exporting.value=true
 try{
  const rows=await projectApi('/contacts/export','POST',{ids})
  saveCsv('contacts.csv',[[t('姓名','Name'),t('邮箱','Email'),t('标签','Tags'),t('备注','Notes')],...rows.map(x=>[x.name,x.email,(x.tags||[]).join(', '),x.note])])
 }catch(e){if(e.status===403)canExportContacts.value=false;failure(e)}
 finally{exporting.value=false}
}
watch(page,()=>{stageMembers.value=null;refresh(true)},{immediate:true})
watch(()=>[days.value,state.version,state.project.timezone],()=>refresh())
onBeforeUnmount(()=>count++)
</script>
<template>
<div class="workarea">
 <aside v-if="nav?.paths.length>1 && subpaths(nav,state.menu).length" class="subnav">
  <strong>{{t(nav.zh,nav.en)}}</strong>
  <button v-for="url in subpaths(nav,state.menu)" :key="url" @click="go(url)" :class="{chosen:url===page}"><i :class="'ri-'+nav.icon+'-line'"></i>{{titles()[url]}}</button>
 </aside>
 <div class="inside" :class="{white:page.startsWith('/customer/')}">
  <template v-if="page==='/home'||page==='/reports/overview'">
   <div v-if="page==='/home'" class="intro">
    <div><h2>{{t('你好，欢迎使用','Welcome to')}} Flow<span>Desk</span></h2>
     <p>{{state.project.name}} · {{state.project.timezone}}</p>
     <div class="hrow"><button class="btn primary" @click="go('/channels/plugin')">{{t('接入网站客服','Set up live chat')}} <i class="ri-arrow-right-line"></i></button><button class="btn" @click="go('/chat')">{{t('进入聊天','Open inbox')}}</button></div>
    </div><img src="/brand.svg" alt="">
   </div>
   <div class="hrow card compact-row">
    <strong class="grow">{{t('经营总览','Overview')}} · {{state.project.timezone}}</strong>
    <select v-model.number="days" class="field"><option :value="1">{{t('今天','Today')}}</option><option :value="7">{{t('近 7 天','Last 7 days')}}</option><option :value="30">{{t('近 30 天','Last 30 days')}}</option></select>
    <button class="btn primary" @click="refresh()" :disabled="loading"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
   </div>
   <div class="stats"><div v-for="([name,v],i) in metrics" :key="name" class="card"><span class="muted">{{name}}</span><b :style="{color:['#1e293b','#2563eb','#e85866','#d18a20','#13a680','#805bd8','#2da2cc','#66758a'][i]}">{{v}}</b></div></div>
   <div class="card" v-if="report">
    <div class="hrow"><strong class="grow">{{t('消息趋势','Message activity')}}</strong><span class="blue">● {{t('收到','Incoming')}}</span><span style="color:#0caa92">● {{t('发出','Outgoing')}}</span></div>
    <div v-if="report.incoming+report.outgoing" class="trend">
     <div v-for="d in report.trend" :key="d.day" :title="d.day+' · '+d.incoming+' / '+d.outgoing"><div><b :style="{height:100*d.incoming/max+'%'}"></b><b :style="{height:100*d.outgoing/max+'%'}"></b></div><small>{{d.day.slice(5)}}</small></div>
    </div>
    <div v-else class="blank">{{t('本期暂无消息','No messages for this period')}}</div>
    <p class="muted">{{t('接待指标按接待开始日期归属，消息按发送日统计。内部备注不计入消息量。','Session metrics use the start date. Messages use the send date. Notes are excluded.')}}</p>
   </div>
  </template>
  <Tags v-else-if="page==='/customer/tags'"/>
  <Sessions v-else-if="page==='/customer/sessions'"/>
  <Schedule v-else-if="page==='/customer/schedule'"/>
  <LoginLog v-else-if="page==='/settings/monitor/login-log'"/>
  <Shifts :key="page" v-else-if="['/settings/schedule','/settings/shift-manage'].includes(page)"/>
  <OnlineLog v-else-if="page==='/settings/monitor/online-log'"/>
  <ServiceReports v-else-if="['/reports/service-overview','/reports/member-efficiency','/reports/agent-workload'].includes(page)"/>
  <CustomerFields v-else-if="['/settings/customer-fields'].includes(page)"/>
  <Knowledge v-else-if="['/ai-agent/knowledge','/ai-agent/questions'].includes(page)"/>
  <CustomerReports v-else-if="['/reports/customer-analysis','/reports/tag'].includes(page)"/>
  <Lifecycle v-else-if="['/settings/team/lifecycle'].includes(page)"/>
  <AIStaff v-else-if="['/ai-agent/debug'].includes(page)"/>
  <Quality v-else-if="['/customer/session-qc','/customer/session-qc/report'].includes(page)"/>
  <Dashboard v-else-if="['/reports/dashboard','/reports/channel'].includes(page)"/>
  <Views v-else-if="['/settings/team/views'].includes(page)"/>
  <Risk v-else-if="['/customer/risk-center','/settings/team/risk-config'].includes(page)"/>
  <BigTable v-else-if="['/reports/big-table'].includes(page)"/>
  <HelpGuide v-else-if="['/settings/help/ai-robot','/settings/help/coze','/settings/help/coze-global','/settings/help/dify','/settings/help/openai-assistant','/settings/help/gptbots','/settings/help/whatsapp-warmup','/settings/help/line-warmup'].includes(page)"/>
  <Funnel v-else-if="['/reports/funnel'].includes(page)"/>
  <Materials v-else-if="['/knowledge/material'].includes(page)"/>
  <Busy v-else-if="['/reports/busy-stats'].includes(page)"/>
  <MessageTemplates v-else-if="['/marketing/template'].includes(page)"/>
  <SessionAnalysis v-else-if="['/customer/session-qc/analysis'].includes(page)"/>
  <Digests v-else-if="['/reports/digest'].includes(page)"/>
  <Efficiency v-else-if="page==='/reports/ai-efficiency'"/>
  <Alerts v-else-if="page==='/reports/alert-panel'"/>
  <Social v-else-if="page==='/marketing/social-posts'"/>
  <Issues v-else-if="page==='/reports/issue-analysis'"/>
  <Bindings v-else-if="page==='/settings/team/bind-agents'"/>
  <Roles v-else-if="page==='/settings/menu-permission'"/>
  <SocialReport v-else-if="page==='/reports/social-accounts'"/>
  <SMS v-else-if="page==='/marketing/sms'"/>
  <FriendImport v-else-if="page==='/marketing/batch-add-friends'"/>
  <Diversion v-else-if="page==='/marketing/diversion'"/>
  <Referrals v-else-if="page==='/share'"/>
  <DataMigration v-else-if="page==='/data-migration'"/>
  <OpenPlatform v-else-if="page==='/settings/openapi'"/>
  <BusinessAPI v-else-if="page==='/ai-agent/business-api'"/>
  <AppStore v-else-if="page==='/settings/team/appstore'"/>
  <Bot v-else-if="page==='/bot/config'"/>
  <AITools v-else-if="page==='/settings/team/ai-qc'"/>
  <WhatsApp v-else-if="page==='/customer/whatsapp'"/>
  <Hosting v-else-if="page==='/nurture/overview'"/>
  <HostingReport v-else-if="page==='/nurture/report'"/>
  <HostedAccounts v-else-if="page==='/nurture/accounts'"/>
  <template v-else-if="page.startsWith('/customer/')">
   <div class="hrow">
    <Lifecycle compact @filter="stageMembers=$event" />
    <input class="field grow" :placeholder="t('搜索客户姓名、邮箱、备注、标签或消息','Search customers, email, tags, notes or messages')" v-model="search">
    <button class="btn" @click="search=''">{{t('重置','Reset')}}</button>
    <button class="btn" v-if="canExportContacts" @click="exportRows" :disabled="!filtered.length||exporting||loading">{{t('导出','Export')}}</button>
    <button class="btn primary" @click="refresh()">{{t('查询','Search')}}</button>
   </div>
   <p class="muted gap">{{t('共 ','Total ')}}{{filtered.length}}</p>
   <div class="gridwrap"><table><thead><tr><th>{{t('客户ID','Customer ID')}}</th><th>{{t('姓名','Name')}}</th><th>{{t('邮箱','Email')}}</th><th>{{t('访客标签','Tags')}}</th><th>{{t('状态','Status')}}</th><th>{{t('最后沟通','Last activity')}}</th><th>{{t('操作','Action')}}</th></tr></thead>
    <tbody><tr v-for="c in filtered" :key="c.id"><td :title="c.contact_id">{{c.contact_id.slice(0,9)}}</td><td>{{c.name}}</td><td>{{c.email||'—'}}</td><td>{{c.tags.join(' · ')||'—'}}</td><td>{{statusName(c.status)}}</td><td>{{formatTime(c.updated_at)}}</td><td><button class="blue" @click="selectChat(c.id)">{{t('查看会话','Chat')}}</button></td></tr></tbody>
   </table><div v-if="!filtered.length" class="blank">{{t('暂无数据','No customers')}}</div></div>
  </template>
  <template v-else-if="page==='/settings/team/members'">
   <div class="card stacked"><div class="hrow"><input class="field grow" v-model="search" :placeholder="t('搜索昵称或账号','Search team')"><button v-if="owner" class="btn primary" @click="invite">+ {{t('邀请成员','Invite agent')}}</button><button class="btn" @click="emit('panel','join')">{{t('加入项目','Join project')}}</button></div>
   <div v-if="code"><p class="muted">{{t('将此单次邀请码交给已注册的成员。有效期 24 小时。','Share this single-use code with a registered agent. Valid for 24 hours.')}}</p><input readonly class="field wide" @click="$event.target.select()" :value="code"></div>
   <div class="gridwrap"><table><thead><tr><th>{{t('昵称','Name')}}</th><th>{{t('账号','Email')}}</th><th>{{t('角色','Role')}}</th><th>{{t('操作','Action')}}</th></tr></thead>
   <tbody><tr v-for="m in visibleMembers" :key="m.id"><td>{{m.name}}</td><td>{{m.email||'—'}}</td><td>{{m.role==='owner'?t('项目管理员','Owner'):t('客服','Agent')}}</td><td><button class="blue" v-if="owner&&m.role==='agent'" @click="remove(m)">{{t('移除','Remove')}}</button></td></tr></tbody></table></div></div>
  </template>
  <AuditLog v-else-if="page==='/settings/monitor/operation-log'"/>
  <template v-else-if="page==='/settings/team/system'">
   <form class="card stacked editor" @submit.prevent="save">
    <h3>{{t('项目设置','Project settings')}}</h3>
    <label>{{t('项目名称','Project name')}}<input v-model="edited.name" :disabled="!owner" class="field" maxlength="64" required></label>
    <label>{{t('显示与报表时区','Time zone for display and reports')}}<select v-model="edited.timezone" :disabled="!owner" class="field"><option v-for="zone in zones" :key="zone">{{zone}}</option></select></label>
    <div class="hrow"><input id="enable" type="checkbox" v-model="edited.widget_enabled" :disabled="!owner"><label for="enable">{{t('启用网站客服插件','Enable website chat')}}</label></div>
    <p class="muted">{{t('基础功能免费，积分余额仅可用于本项目。','Base features are free. Credits apply only to this project.')}}</p>
    <div v-if="owner" class="hrow"><button class="btn primary" :disabled="busy">{{t('保存','Save')}}</button><button class="btn" type="button" @click="reset">{{t('取消修改','Reset')}}</button></div>
   </form>
  </template>
  <section v-else-if="page==='/ai-agent/employee'">
   <AIStaff />
   <AISettings v-if="owner"/>
  </section>
  <div v-else class="card stacked editor"><p>{{t('当前页面暂不可用','Page unavailable')}}</p><button class="btn" @click="go('/chat')">{{t('返回聊天','Back to chat')}}</button></div>
 </div>
</div>
</template>
<style scoped>
.workarea{display:flex;gap:6px;height:100%;min-height:0}
.inside,.subnav{border-radius:14px;overflow:auto;min-width:0}
.inside{padding:20px;background:#f1f3f7;flex:1}.white{background:white}
.subnav{flex:none;width:216px;background:#fafcff;padding:18px 10px}
.subnav strong{display:block;font-size:13px;padding:4px 10px;color:#77869c;margin-bottom:14px}
.subnav button{display:flex;align-items:center;gap:10px;color:#475569;width:100%;padding:11px 12px;border-radius:9px}
.subnav button:hover,.subnav button.chosen{background:#eff6ff;color:#2563eb}
.intro{display:flex;align-items:center;justify-content:space-between;gap:20px;padding:32px 38px;border-radius:15px;background:linear-gradient(125deg,#d3e4ff,#e0f5ff 57%,#c6e1fc);margin-bottom:22px}
.intro img{width:116px;filter:drop-shadow(0 8px 12px #2872da42);margin-right:8%;transform:rotate(9deg)}
.intro h2{font-size:clamp(20px,2vw,29px)}.intro h2 span{color:#2563eb}.intro p{color:#4c6885;margin:14px 0 21px}
.compact-row{padding:13px 16px}
.stats{display:grid;grid-template-columns:repeat(4,1fr);gap:12px;margin:16px 0}.stats .card{padding:17px 19px}.stats b{display:block;margin-top:7px;font-size:25px}
.blank{display:grid;place-items:center;min-height:220px;color:#94a3b8}
.trend{display:flex;gap:4px;overflow:auto;margin:14px 0}
.trend>div{flex:1 0 45px;text-align:center;color:#738297}.trend>div>div{height:148px;display:flex;align-items:end;justify-content:center;gap:2px;border-bottom:1px solid #e2e8f0;margin-bottom:8px}
.trend b{display:block;width:26%;max-width:26px;background:#4292ff;border-radius:4px 4px 0 0}.trend b+b{background:#22c4a0}
.gap{margin:14px 0}
.editor{max-width:800px;margin:auto;padding:26px}.gridwrap{overflow:auto;border-radius:10px;background:white;border:1px solid #ecf0f4}
table{width:100%;border-collapse:collapse;font-size:13px}th,td{white-space:nowrap;text-align:left;padding:13px 18px;border-bottom:1px solid #edf1f5;color:#53657b;max-width:300px;overflow:hidden;text-overflow:ellipsis}th{background:#f8fafc;font-weight:600}td{color:#263852}
@media(max-width:850px){.workarea{flex-direction:column}.subnav{display:flex;padding:6px;width:100%}.subnav strong{display:none}.subnav button{width:auto;white-space:nowrap}.inside{padding:10px}.stats{grid-template-columns:1fr 1fr;gap:8px}.intro img{display:none}.intro{padding:21px}.stats .card{padding:12px}.stats b{font-size:20px}}
</style>
