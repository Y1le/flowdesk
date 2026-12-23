<script setup>
import {computed,ref,watch,onMounted,onUnmounted} from 'vue'
import {api,projectApi,state,loadMe,t,toast,lang,go,failure,formatTime} from './client'
import BusyToggle from './BusyToggle.vue'
import SiteDesk from './SiteDesk.vue'
import Widget from './Widget.vue'
import Billing from './Billing.vue'
import Access from './Access.vue'
import Workspace from './Workspace.vue'
import Channels from './Channels.vue'
import Replies from './Replies.vue'
import Service from './Service.vue'
import Automation from './Automation.vue'
import BroadcastTemplates from './BroadcastTemplates.vue'
import Campaigns from './Campaigns.vue'
import MenuEditor from './MenuEditor.vue'
import SectionMenu from './SectionMenu.vue'
import ProjectSearch from './ProjectSearch.vue'
import ApiUsage from './ApiUsage.vue'
import {navigation,readMenu,defaultMenu} from './menu'
import {titles,allowed,availableSections,pages} from './nav'
const widget=location.pathname.match(/^\/widget\/([a-f0-9]{32})\/?$/)?.[1]
const compact=ref(false),mobile=ref(false),panel=ref('')
try{compact.value=!widget&&localStorage.getItem('flow.compact')==='yes'}catch{}
const name=ref(''),timezone=ref('Asia/Shanghai'),invite=ref(''),error=ref(false),busy=ref(false),recent=ref([]),reminders=ref([])
const key=computed(()=>state.project?.id)
const sections=computed(availableSections)
const section=computed(()=>sections.value.flatMap(s=>s.items).find(i=>i.paths.includes(state.route)))
const labels=computed(titles)
const title=computed(()=>labels.value[state.route]||t('工作台','Workspace'))
const shown=computed(()=>navigation(sections.value,state.menu))
const caption=item=>item.promoted?labels.value[item.path]:t(item.zh,item.en)
const activeMenu=computed(()=>shown.value.flatMap(g=>g.items).find(i=>i.promoted&&i.path===state.route)?.id||section.value?.path)
watch(()=>[state.user?.id,key.value],([user,id])=>{
 state.menu=user&&id?readMenu(user,id):defaultMenu()
},{immediate:true})
const path=computed(()=>state.route)
const initial=computed(()=>state.user?.name?.slice(0,1)?.toUpperCase())
const owner=computed(()=>state.project?.role==='owner')
function navigate(url){panel.value='';mobile.value=false;go(url)}
function open(p){
 panel.value=panel.value===p?'':p
 mobile.value=false
 invite.value=name.value=''
 timezone.value=state.project?.timezone||'Asia/Shanghai'
}
function toggle(){
 if(matchMedia('(max-width:800px)').matches){mobile.value=!mobile.value;return}
 compact.value=!compact.value
 try{localStorage.setItem('flow.compact',compact.value?'yes':'no')}catch{}
}
function action(e){
 if(e.isComposing)return
 if(e.key==='Escape'){mobile.value=false;panel.value=''}
 if((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'&&state.project){
  e.preventDefault()
  if(!e.repeat)open('search')
 }
}
async function init(){try{error.value=false;await loadMe()}catch{error.value=true}}
async function logout(){try{await api('/api/auth/logout','POST',{});panel.value='';await init();go('/chat')}catch(e){failure(e)}}
async function select(id){try{await loadMe(id);panel.value='';navigate('/chat')}catch(e){failure(e)}}
async function add(join=false){
 busy.value=true
 try{
  const p=join?await api('/api/invites/accept','POST',{token:invite.value.trim()}):await api('/api/projects','POST',{tenant_id:state.project.tenant_id,name:name.value,timezone:timezone.value})
  await select(p.id)
 }catch(e){failure(e)}finally{busy.value=false}
}
let socket,timeout,poll,refreshNo=0
async function sync(){
 const seq=++refreshNo,id=key.value
 if(!id)return
 try{
  if(!owner.value&&state.project.website_access===false){
   await loadMe()
   if(seq!==refreshNo||id!==key.value)return
   if(state.project.website_access===false){recent.value=[];reminders.value=[];return}
  }
  const [items,credits,due]=await Promise.all([projectApi('/conversations'),projectApi('/billing'),projectApi('/schedule/due')])
  if(seq===refreshNo&&id===key.value){state.balance=credits.balance;recent.value=items;reminders.value=due}
 }catch(e){if(seq===refreshNo&&id===key.value&&(e.status===401||e.status===403)){recent.value=[];reminders.value=[];if(e.message==='Website access required'){state.project.website_access=false;state.project.widget_key='';state.selected='';panel.value=''}}}
}
function disconnect(){clearTimeout(timeout);if(socket){socket.onclose=null;socket.close();socket=null}}
function connect(id){
 if(!id||key.value!==id)return
 socket=new WebSocket((location.protocol==='https:'?'wss://':'ws://')+location.host+'/api/projects/'+id+'/events')
 socket.onopen=()=>{if(id===key.value){state.synced=true;state.version++;sync()}}
 socket.onmessage=()=>{if(id===key.value){state.version++;sync()}}
 socket.onclose=()=>{if(id===key.value){state.synced=false;timeout=setTimeout(()=>connect(id),2600)}}
}
watch(key,id=>{disconnect();recent.value=[];reminders.value=[];panel.value='';mobile.value=false;sync();connect(id)})
watch(path,()=>{panel.value='';mobile.value=false})
watch(()=>[state.lang,title.value],()=>{document.documentElement.lang=t('zh-CN','en');document.title=title.value+' · FlowDesk'},{immediate:true})
onMounted(()=>{
 if(!widget){init();window.addEventListener('keydown',action);poll=setInterval(()=>{if(!document.hidden&&state.user)loadMe().then(sync).catch(()=>{})},30000)}
})
onUnmounted(()=>{disconnect();clearInterval(poll);window.removeEventListener('keydown',action)})
const pendingQueue=computed(()=>owner.value?recent.value.filter(c=>c.status==='unassigned'&&!c.assignee_id):[])
const needsWebsite=computed(()=>!['/channels/plugin','/customer/list','/customer/whatsapp'].includes(path.value)&&state.project?.website_access===false&&(path.value==='/home'||path.value==='/settings/team/lifecycle'||/^\/(customer|reports|channels)\//.test(path.value)))
const unread=computed(()=>recent.value.filter(c=>c.unread&&!c.muted&&!c.archived))
function see(c){state.selected=c.id;navigate('/chat')}
async function copyID(){try{await navigator.clipboard.writeText(key.value);toast(t('已复制项目编号','Project ID copied'))}catch{toast(key.value)}}
const zones=Intl.supportedValuesOf('timeZone')
</script>

<template>
 <Widget v-if="widget" :widget-key="widget"/>
 <div v-else-if="error" class="center-screen"><button class="btn" @click="init">{{t('连接失败，重新连接','Offline · Retry')}}</button></div>
 <div v-else-if="state.busy" class="center-screen"><img src="/brand.svg" width="56"></div>
 <Access v-else-if="!state.user" />
 <div v-else-if="!state.project" class="center-screen"><p>{{t('你已无可用项目','No available project')}}</p><button class="btn" @click="logout">{{t('退出','Sign out')}}</button></div>
 <div v-else class="shell" :class="{compact,mobile}">
  <header class="bar">
   <button class="brand" @click="navigate('/home')"><img src="/brand.svg" alt=""><span>Flow<b>Desk</b></span></button>
   <button class="baricon menu-toggle" :aria-label="t('折叠菜单','Toggle menu')" aria-controls="main-menu" @click="toggle"><i class="ri-menu-line"></i></button>
   <strong class="crumb" :title="title">{{title}}</strong>
   <div class="grow"></div>
   <button class="finder" aria-keyshortcuts="Control+k Meta+k" :aria-label="t('搜索','Search')" @click="open('search')"><i class="ri-search-line"></i><span>{{t('搜索','Search')}}</span><kbd>Ctrl+K</kbd></button>
   <div class="account-controls">
    <BusyToggle :key="state.project.id"/>
    <button class="language" @click="lang" :title="t('切换英文','Switch to Chinese')"><i class="ri-translate-2"></i> {{ t('English','中文') }}</button>
    <button class="baricon" :aria-label="t('消息提醒','Notifications')" @click="open('notifications')"><i class="ri-notification-3-line"></i><small v-if="unread.length||reminders.length||pendingQueue.length" class="dot"></small></button>
    <button class="profile-btn" @click="open('account')"><span class="avatar">{{initial}}<small :class="['dot',state.synced?'online':'']"></small></span>
     <span class="details">{{state.user.name}}<small>{{owner?t('超级管理员','Project owner'):t('客服','Agent')}}</small></span><i class="ri-arrow-down-s-line"></i>
    </button>
   </div>
  </header>
  <div class="shell-body">
   <div v-if="mobile" class="shade" @click="mobile=false"></div>
   <aside class="rail" id="main-menu">
    <nav :aria-label="t('主菜单','Main menu')">
     <div v-for="group in shown" :key="group.zh">
      <small>{{t(group.zh,group.en)}}</small>
      <button v-for="item in group.items" :key="item.id" :title="caption(item)" :aria-label="caption(item)" :aria-current="activeMenu===item.id?'page':undefined" :class="{here:activeMenu===item.id}" @click="navigate(item.target)">
       <i :class="'ri-'+(item.promoted?pages[item.path].icon:item.icon)+'-line'"></i><span>{{caption(item)}}</span>
       <em v-if="item.path==='/channels/overview'">{{t('免费','Free')}}</em>
       <em v-if="item.path==='/chat'&&unread.length">{{unread.length}}</em>
       <i v-if="item.paths.length>1" class="ri-arrow-right-s-line arrow"></i>
      </button>
     </div>
    </nav>
    <button class="customize" :title="t('菜单管理','Customize menu')" :aria-current="path==='/menu-customization'?'page':undefined" :class="{here:path==='/menu-customization'}" @click="navigate('/menu-customization')"><i class="ri-settings-3-line"></i><span>{{t('菜单管理','Customize menu')}}</span></button>
    <div class="project-box">
     <div class="pj-row"><button @click="open('projects')" class="pj-name" :title="state.project.name" :aria-label="t('切换项目','Switch project')+' · '+state.project.name"><i class="ri-stack-line"></i><span>{{t('项目','Project')}} &nbsp;{{state.project.name}}</span></button><button @click="copyID" :title="t('复制项目编号','Copy project ID')"><i class="ri-file-copy-line"></i></button><button @click="open('projects')" :title="t('切换项目','Switch project')"><i class="ri-arrow-up-s-line"></i></button></div>
     <button class="free-row" @click="navigate('/settings/team/subscription')"><small>{{t('当前套餐','Current plan')}}</small><span>{{t('免费版','Free')}}</span>{{t('永久有效','Forever')}}<i class="ri-arrow-right-s-line"></i></button>
     <button class="balance" @click="navigate('/settings/team/subscription')">{{t('AI 积分','AI credits')}} <b>{{state.balance}}</b></button>
     <button class="mini" @click="toggle"><i class="ri-arrow-left-right-line"></i>{{t('切换简洁版','Compact view')}}</button>
     <button class="drawer-close" @click="mobile=false">{{t('收起菜单','Close menu')}}</button>
    </div>
   </aside>
   <main class="stage" :key="key">
    <SectionMenu v-if="section?.paths.length>1 && section.path!=='/channels/overview'" :item="section" @usage="open('usage')"/>
    <div class="stage-content">
     <div v-if="!allowed(path)" class="center-screen card">{{t('仅项目管理员可访问','Project owners only')}}</div>
     <div v-else-if="needsWebsite" class="center-screen card"><p>{{t('尚未绑定网站客服渠道，请联系项目管理员。','Ask your project owner for website channel access.')}}</p></div>
     <SiteDesk v-else-if="path==='/chat'"/>
     <MenuEditor v-else-if="path==='/menu-customization'"/>
     <Billing v-else-if="path==='/settings/team/subscription'"/>
     <Channels v-else-if="section?.path==='/channels/overview'"/>
     <Service v-else-if="path==='/customer/orders'||path==='/customer/tickets'" :key="path"/>
     <Automation v-else-if="path==='/automation'"/>
     <BroadcastTemplates v-else-if="path==='/marketing/broadcast-template'"/>
     <Campaigns v-else-if="path==='/marketing/broadcast'"/>
     <Replies v-else-if="path==='/knowledge/library'"/>
     <Workspace v-else @panel="open" @refresh="sync"/>
    </div>
   </main>
  </div>
  <div v-if="panel" class="shade modal" @click.self="panel=''">
   <section class="sheet" role="dialog" aria-modal="true">
    <button class="close-panel" @click="panel=''" :aria-label="t('关闭','Close')"><i class="ri-close-line"></i></button>
    <template v-if="panel==='account'">
     <h3>{{state.user.name}}</h3><p class="muted">{{state.user.sandbox?t('本机体验项目','Local sandbox'):state.user.email}}</p>
     <button class="pick" @click="open('projects')"><i class="ri-stack-line"></i>{{state.project.name}} · {{t('切换项目','Switch projects')}}</button>
     <button class="pick" @click="navigate('/settings/team/system')"><i class="ri-settings-3-line"></i>{{t('系统设置','Settings')}}</button>
     <button class="pick" @click="logout"><i class="ri-logout-box-line"></i>{{t('退出登录','Sign out')}}</button>
    </template>
    <template v-else-if="panel==='projects'">
     <h3>{{t('切换项目','Switch project')}}</h3>
     <button v-for="p in state.projects" :key="p.id" class="pick" @click="select(p.id)"><i :class="key===p.id?'ri-checkbox-circle-fill blue':'ri-stack-line'"></i>{{p.name}}<small>{{p.timezone}}</small></button>
     <div class="hrow" style="margin-top:16px"><button v-if="owner" class="btn primary" @click="open('new')">+ {{t('新建项目','New project')}}</button><button class="btn" @click="open('join')">{{t('使用邀请码','Join with code')}}</button></div>
    </template>
    <form v-else-if="panel==='new'||panel==='join'" class="stacked" @submit.prevent="add(panel==='join')">
     <h3>{{panel==='new'?t('新建独立项目','Create project'):t('加入项目','Join a project')}}</h3>
     <template v-if="panel==='new'"><p class="muted">{{t('基础功能免费。新项目有独立的客户、账本和积分余额。','Base features are free. Customers and credits stay separate.')}}</p><label>{{t('项目名称','Project name')}}<input class="field" required v-model.trim="name" maxlength="64"></label><label>{{t('时区','Time zone')}}<select class="field" v-model="timezone"><option>UTC</option><option v-for="z of zones" :key="z">{{z}}</option></select></label></template>
     <label v-else>{{t('一次性邀请码','Single-use invite code')}}<input class="field" v-model.trim="invite" required></label>
     <button class="btn primary" :disabled="busy">{{t('确认','Confirm')}}</button>
    </form>
    <ProjectSearch v-else-if="panel==='search'" :contacts="recent" @navigate="navigate" @chat="see" @usage="open('usage')"/>
    <ApiUsage v-else-if="panel==='usage'&&owner"/>
    <template v-else>
     <template v-if="pendingQueue.length">
      <h3>{{t('网站客服待分配','Website queue')}} · {{pendingQueue.length}}</h3>
      <p class="muted">{{t('客户仍在等待接入，可手动认领或检查渠道绑定。','Customers are waiting. Claim a conversation or check agent bindings.')}}</p>
      <button class="pick" v-for="c in pendingQueue" :key="c.id" @click="see(c)">{{c.name}}<small>{{t('待分配','Unassigned')}}</small></button>
      <button class="btn" @click="navigate('/settings/team/bind-agents')">{{t('绑定客服','Agent bindings')}}</button>
     </template>
     <template v-if="reminders.length">
      <h3>{{t('日程提醒','Reminders')}} · {{reminders.length}}</h3>
      <button class="pick" v-for="reminder in reminders" :key="reminder.id" @click="state.scheduleFocus=reminder.id;navigate('/customer/schedule')">
       <span>{{reminder.title}} {{reminder.customer}}</span><small>{{formatTime(reminder.starts_at)}}</small>
      </button>
     </template>
     <h3>{{t('未读会话','Unread chats')}}</h3><p v-if="!unread.length" class="muted">{{t('暂无新消息','No new messages')}}</p>
     <button class="pick" v-for="c in unread" :key="c.id" @click="see(c)">{{c.name}}<small>{{c.unread}}</small></button>
    </template>
   </section>
  </div>
 </div>
 <div v-if="state.message" role="status" class="toast">{{state.message}}</div>
</template>
