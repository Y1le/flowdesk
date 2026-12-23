<script setup>
import { computed, onMounted, ref, watch, onUnmounted } from 'vue'
import { state,t,toast,projectApi,formatTime } from './client'
import { saveCsv, clientID } from './chatCommon'
import ChatDialog from './ChatDialog.vue'

const root='/whatsapp'
const empty=()=>({items:[],accounts:[],members:[],stages:[],facets:{},total:0})
const data=ref(empty()), filter=ref({date:'last'}), applied=ref(''), selected=ref([])
const page=ref(1), size=ref(20), jump=ref(1), advanced=ref(false), editing=ref(null)
const pages=computed(()=>Math.max(1,Math.ceil(data.value.total/size.value)))
const pageNumbers=computed(()=>{
 const start=Math.max(1,Math.min(page.value-2,pages.value-4))
 return Array.from({length:Math.min(5,pages.value)},(_,i)=>start+i)
})
const query=computed(()=>new URLSearchParams(Object.entries(filter.value).filter(([,v])=>v)).toString())
const mode=ref('tag'), value=ref(''), group=ref(''), outcome=ref(null)
const busy=ref(false), loading=ref(false), warning=ref(''), person=ref(null), messages=ref([]), draft=ref(''), more=ref(false)
const locked=computed(()=>busy.value||loading.value)
const accounts=computed(()=>new Map(data.value.accounts.map(a=>[a.id,a])))
const account=computed(()=>accounts.value.get(person.value?.account_id))
const dateFmt=computed(()=>new Intl.DateTimeFormat(t('zh-CN','en-GB'),{
 timeZone:state.project?.timezone||'UTC',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'
}))
const stamp=iso=>iso?dateFmt.value.format(new Date(iso)):'–'
const visible=computed(()=>data.value.items.filter(x=>selected.value.includes(x.id)))
const stage=id=>{
 const s=data.value.stages.find(x=>x.id===id)
 return s?t(s.name,s.name_en||s.name):'–'
}
const status=x=>({active:t('已授权','Active'),offline:t('离线','Offline'),expired:t('授权到期','Expired'),revoked:t('已解绑','Revoked'),disconnecting:t('解绑中','Disconnecting'),received:t('已接收','Received'),accepted:t('服务商已接收','Accepted'),delivered:t('已送达','Delivered'),failed:t('发送失败','Failed'),pending:t('等待回执','Pending')})[x]||t('结果待核实','Unconfirmed')
const groups=computed(()=>{
 const sets=new Map()
 for(const row of data.value.items){
  const k=group.value==='stage_id'?stage(row.stage_id):row[group.value]||'–'
  if(!sets.has(k))sets.set(k,[])
  sets.get(k).push(row)
 }
 return [...sets]
})
const fields=computed(()=>[
 ['group','groups',t('群组','Group')],['tag','tags',t('标签','Tag')],['country','countries',t('地区','Region')],['source','sources',t('来源','Source')],['language','languages',t('语言','Language')]
])
let request=0, thread=0, pending
function close(){thread++;person.value=null;messages.value=[];draft.value='';pending=null}
function reset(){filter.value={date:'last'};advanced.value=false;group.value='';load(1,true)}
function move(index){
 if(locked.value||!Number.isInteger(index)||index<1||index>pages.value){jump.value=page.value;return}
 selected.value=[];close();load(index)
}
async function load(index=page.value,reset=false){
 const seq=++request
 if(reset){applied.value=query.value;selected.value=[];outcome.value=null;close()}
 loading.value=true;warning.value=''
 try{
  const rows=await projectApi(root+'?'+applied.value+'&size='+size.value+'&offset='+(index-1)*size.value)
  if(seq!==request)return
  data.value=rows
  if(index>pages.value)return load(pages.value)
  page.value=jump.value=index
  selected.value=selected.value.filter(id=>rows.items.some(x=>x.id===id))
  if(editing.value&&!rows.items.some(x=>x.id===editing.value.id))editing.value=null
  if(person.value){
   const found=rows.items.find(x=>x.id===person.value.id)
   if(!found)close()
   else{person.value=found;await history()}
  }
 }catch(e){
  if(seq===request){data.value=empty();selected.value=[];editing.value=null;close();warning.value=e.status===400?t('请检查手机号、日期和筛选条件','Check phone, dates and filters'):t('无法读取客户，请检查授权后重试。','Check access and reload.')}
 }finally{if(seq===request)loading.value=false}
}
async function history(older=false){
 const id=person.value.id,seq=++thread
 try{
  const response=await projectApi(root+'/'+id+'/messages?offset='+(older?messages.value.length:0))
  if(seq!==thread)return
  more.value=response.items.length===100
  messages.value=[...response.items.reverse(),...older?messages.value:[]]
 }catch{if(seq===thread){close();toast(t('无法访问客户记录','History unavailable'))}}
}
function open(row){close();person.value=row;history()}
async function saveNote(){
 if(locked.value||!editing.value)return
 const {id,version,note}=editing.value
 busy.value=true
 try{
  const result=await projectApi(root+'/batch','POST',{action:'note',items:[{id,version}],value:note})
  editing.value=null
  toast(result.done.includes(id)?t('备注已保存','Note saved'):t('客户已变更或授权已失效，未保存备注。','Contact or access changed. Note not saved.'))
  await load()
 }catch{if(editing.value)editing.value.error=t('备注保存失败，请重试。','Failed to save the note. Try again.')}
 finally{busy.value=false}
}
async function reply(){
 if(busy.value||!draft.value.trim())return
 const id=person.value.id,body=draft.value
 pending=pending?.body===body?pending:{body,request_id:clientID()}
 busy.value=true
 try{
  const res=await projectApi(root+'/'+id+'/messages','POST',pending)
  if(id!==person.value?.id)return
  toast(status(res.state));pending=null;draft.value='';await load()
 }catch{toast(t('请先刷新核对回执，原文重试使用相同请求号。','Check receipts. Retrying unchanged text uses the same request ID.'))}
 finally{busy.value=false}
}
async function batch(){
 if(busy.value||!visible.value.length)return
 busy.value=true
 try{
  outcome.value=await projectApi(root+'/batch','POST',{items:visible.value.map(({id,version})=>({id,version})),action:mode.value,value:value.value})
  selected.value=[];value.value='';await load()
 }catch{toast(t('未更新，请检查权限或刷新后重试。','Check permissions and refresh before retrying.'))}
 finally{busy.value=false}
}
async function download(){
 busy.value=true
 try{
  const rows=await projectApi(root+'/export?'+applied.value,'POST',{ids:selected.value.length?selected.value:null})
  saveCsv('whatsapp',[[t('客户 ID','Customer ID'),'ONE ID',t('外部 ID','External ID'),t('姓名','Name'),t('备注','Note'),t('手机','Phone'),t('账号','Account'),t('渠道','Channel'),t('标签','Tags'),t('群组','Group'),t('阶段','Stage'),t('来源','Source'),t('语言','Language'),t('地区','Country'),t('创建时间','Created'),t('更新时间','Updated'),t('最近沟通','Last activity')],...rows.items.map(c=>[c.id,c.one_id,c.external_id,c.name,c.note,c.phone,c.account,c.channel,c.tags.join(', '),c.source_group,stage(c.stage_id),c.source,c.language,c.country,c.created_at,c.updated_at,c.last_at])])
 }catch(e){toast(e.status===400?t('单次最多一万条，请缩小范围。','Select up to 10,000 records.'):t('无法导出，请检查权限。','Unable to export. Check permissions.'))}
 finally{busy.value=false}
}
watch(()=>state.version,()=>load())
onMounted(()=>load(1,true))
onUnmounted(()=>{thread++;request++})
</script>
<template>
<div class="wa card">
 <header><h2><i class="ri-whatsapp-line"></i> {{t('WhatsApp 客户','WhatsApp customers')}}</h2>
  <button class="btn" @click="load()" :disabled="locked">{{t('刷新','Refresh')}}</button>
  <button class="btn" v-if="data.export" :disabled="!data.total||locked||query!==applied" @click="download">{{selected.length?t('导出选中','Export selected'):t('导出筛选结果','Export results')}}</button>
 </header>
 <form @submit.prevent="load(1,true)">
  <div class="toolbar">
   <label class="phone">{{t('手机号码','Phone number')}}<input class="field" v-model.trim="filter.phone" type="tel" maxlength="160" :placeholder="t('请输入手机号，例如 +86138 或 1380013','Enter a phone number, e.g. +86138 or 1380013')"></label>
   <button type="button" class="btn" @click="reset" :disabled="locked">{{t('重置','Reset')}}</button>
   <button class="btn primary" :disabled="locked">{{t('查询','Search')}}</button>
   <button type="button" class="blue" :aria-expanded="advanced" @click="advanced=!advanced">{{t('高级筛选','Advanced filters')}} <i :class="advanced?'ri-arrow-up-s-line':'ri-arrow-down-s-line'"></i></button>
   <span class="grow"></span>
   <span role="status">{{t('共 '+data.total+' 条',data.total+' customers')}}</span>
  </div>
  <div v-show="advanced" class="filters">
  <input class="field search" v-model="filter.q" maxlength="180" :placeholder="t('姓名、备注、号码、客户 ID、ONE ID、外部 ID','Name, note, phone, customer ID, ONE ID, external ID')">
  <select class="field" v-model="filter.account"><option :value="undefined">{{t('全部账号','All accounts')}}</option><option v-for="a in data.accounts" :key="a.id" :value="a.id">{{a.name}} · {{status(a.status)}}</option></select>
  <select class="field" v-model="filter.member"><option :value="undefined">{{t('绑定成员','Bound member')}}</option><option v-for="u in data.members" :key="u.id" :value="u.id">{{u.name}}</option></select>
  <select class="field" v-model="filter.channel"><option :value="undefined">{{t('所有渠道','All channels')}}</option><option value="whatsapp">WhatsApp App</option><option value="whatsapp_api">WhatsApp API</option></select>
  <select class="field" v-model="filter.stage"><option :value="undefined">{{t('所有阶段','All stages')}}</option><option v-for="s in data.stages" :key="s.id" :value="s.id">{{stage(s.id)}}</option></select>
  <select class="field" v-for="[key,options,title] in fields" :key="key" v-model="filter[key]"><option :value="undefined">{{title}}</option><option v-for="v in data.facets[options]" :key="v" :value="v">{{v}}</option></select>
  <select class="field" v-model="filter.date"><option value="last">{{t('最近沟通','Last activity')}}</option><option value="created">{{t('创建时间','Created')}}</option></select>
  <label>{{t('从','From')}}<input class="field" type="date" v-model="filter.from"></label><label>{{t('至','To')}}<input class="field" type="date" v-model="filter.to"></label>
  <p class="muted">{{state.project.timezone}} · {{t('按账号授权显示客户与消息。解绑或到期后仅项目管理员可以查看历史。','Access follows account bindings. Only owners can read history after expiry or unlinking.')}}</p>
  </div>
 </form>
 <p v-if="warning" class="notice" role="alert">{{warning}}</p>
 <p v-else-if="query!==applied" class="muted">{{t('筛选条件已变更，请点击查询更新结果。','Filters changed. Search to update the results.')}}</p>
 <div v-if="outcome" class="notice">
  {{t('批次','Batch')}} {{outcome.id}} · {{t('已更新','Updated')}} {{outcome.done.length}} · {{t('版本或权限已变更','Changed or inaccessible')}} {{outcome.skipped.length}}
  <details v-if="outcome.skipped.length"><summary>{{t('未更新的客户','Skipped customers')}}</summary>{{outcome.skipped.join(', ')}}</details>
 </div>
 <form class="toolbar" v-if="data.items.length" @submit.prevent="batch">
  <label><input type="checkbox" :disabled="locked" :checked="visible.length===data.items.length" :indeterminate="visible.length>0&&visible.length<data.items.length" @change="selected=$event.target.checked?data.items.map(x=>x.id):[]"> {{t('本页全选','Select page')}} · {{visible.length}}</label>
  <template v-if="visible.length">
   <select class="field" v-model="mode" @change="value=''"><option value="tag">{{t('添加标签','Add tag')}}</option><option value="untag">{{t('移除标签','Remove tag')}}</option><option value="stage">{{t('更新阶段','Set stage')}}</option></select>
   <select v-if="mode==='stage'" class="field" v-model="value" required><option v-for="s in data.stages.filter(x=>x.enabled)" :key="s.id" :value="s.id">{{stage(s.id)}}</option></select>
   <input v-else class="field" required list="wa-tags" v-model.trim="value" :placeholder="t('标签','Tag')" maxlength="64">
   <datalist id="wa-tags"><option v-for="tag in data.facets.tags" :key="tag" :value="tag"/></datalist>
   <button class="btn" :disabled="locked||!value">{{t('应用到选中项','Apply to selection')}}</button>
  </template>
  <span class="grow"></span>
  <select v-model="group" class="field" :aria-label="t('本页分组','Group page')">
   <option value="">{{t('本页不分组','No grouping')}}</option>
   <option value="account">{{t('按账号','By account')}}</option>
   <option value="source_group">{{t('按群组','By group')}}</option>
   <option value="country">{{t('按地区','By region')}}</option>
   <option value="stage_id">{{t('按阶段','By stage')}}</option>
  </select>
 </form>
 <div class="frame" tabindex="0">
  <table>
   <thead><tr>
    <th>{{t('姓名','Name')}}</th><th>{{t('备注','Note')}}</th><th>{{t('手机','Phone')}}</th>
    <th>{{t('状态','Status')}}</th><th>{{t('关联会话','Linked conversation')}}</th>
    <th>{{t('客户最后消息','Last customer message')}}</th><th>{{t('客服最后消息','Last agent message')}}</th>
    <th>{{t('创建时间','Created')}}</th><th>{{t('更新时间','Updated')}}</th><th class="actions">{{t('操作','Actions')}}</th>
   </tr></thead>
   <tbody v-for="[key,rows] in groups" :key="key">
    <tr v-if="group"><th class="group" colspan="10">{{key}} · {{rows.length}}</th></tr>
    <tr v-for="row in rows" :key="row.id" :class="{selected:selected.includes(row.id)}">
     <td :title="row.name">
      <input type="checkbox" :disabled="locked" :value="row.id" :aria-label="t('选择 ','Select ')+row.name" v-model="selected">
      <button class="blue" @click="open(row)">{{row.name}}</button>
     </td>
     <td :title="row.note">{{row.note||'–'}}</td>
     <td>{{row.phone||'–'}}</td>
     <td :title="t('账号授权状态','Account authorization')">{{status(accounts.get(row.account_id)?.status)}}</td>
     <td :title="row.account"><button class="blue" @click="open(row)">{{row.account}} <i class="ri-chat-3-line"></i></button><small>{{row.channel==='whatsapp_api'?'WhatsApp API':'WhatsApp App'}}</small></td>
     <td v-for="field in ['last_customer','last_agent']" :key="field" :title="row[field]?.body">
      {{row[field]?.body||'–'}}<small v-if="row[field]">{{stamp(row[field].created_at)}}</small>
     </td>
     <td>{{stamp(row.created_at)}}</td><td>{{stamp(row.updated_at)}}</td>
     <td class="actions"><button class="blue" :disabled="locked" @click="editing={id:row.id,name:row.name,note:row.note,version:row.version}">{{t('编辑备注','Edit note')}}</button></td>
    </tr>
   </tbody>
  </table>
  <div class="empty" v-if="!data.items.length&&!warning" role="status">
   <i class="ri-inbox-2-line"></i>{{loading?t('正在加载…','Loading…'):t('暂无数据','No data')}}
  </div>
 </div>
 <form class="toolbar pager" @submit.prevent="move(jump)">
  <select class="field" v-model.number="size" :aria-label="t('每页条数','Page size')" :disabled="locked" @change="move(1)">
   <option v-for="n in [20,50,100]" :key="n" :value="n">{{n}}{{t('条/页',' / page')}}</option>
  </select>
  <button type="button" :aria-label="t('上一页','Previous page')" :disabled="locked||page<=1" @click="move(page-1)"><i class="ri-arrow-left-s-line"></i></button>
  <button v-for="n in pageNumbers" :key="n" type="button" :aria-current="n===page?'page':undefined" :disabled="locked" @click="move(n)">{{n}}</button>
  <button type="button" :aria-label="t('下一页','Next page')" :disabled="locked||page>=pages" @click="move(page+1)"><i class="ri-arrow-right-s-line"></i></button>
  <label>{{t('前往','Go to')}} <input class="field" type="number" v-model.number="jump" min="1" :max="pages" :disabled="locked" required @change="move(jump)"> {{t('页','page')}}</label>
 </form>
 <ChatDialog v-if="editing" :title="t('编辑备注','Edit note')" @dismiss="!busy&&(editing=null)">
  <form @submit.prevent="saveNote">
   <label>{{editing.name}}<textarea class="field" v-model="editing.note" :disabled="busy" maxlength="2000" rows="5" autofocus></textarea></label>
   <p v-if="editing.error" role="alert">{{editing.error}}</p>
   <div class="toolbar"><span class="grow"></span>
    <button type="button" class="btn" :disabled="busy" @click="editing=null">{{t('取消','Cancel')}}</button>
    <button class="btn primary" :disabled="locked">{{t('保存','Save')}}</button>
   </div>
  </form>
 </ChatDialog>
 <div v-if="person" class="shade" @click.self="close" @keydown.esc="close">
  <section class="drawer card" role="dialog" :aria-label="person.name">
   <header><h3>{{person.name}}</h3><button class="btn" @click="close">{{t('关闭','Close')}}</button></header>
   <p>{{person.account}} · {{status(account?.status)}} · {{person.phone}}</p>
   <details>
    <summary>{{t('客户资料','Customer details')}}</summary>
    <dl><dt>{{t('客户 ID','Customer ID')}}</dt><dd>{{person.id}}</dd>
     <dt>ONE ID</dt><dd>{{person.one_id||'–'}}</dd>
     <dt>{{t('外部 ID','External ID')}}</dt><dd>{{person.external_id}}</dd>
     <dt>{{t('语言与地区','Language & region')}}</dt><dd>{{person.language||'–'}} · {{person.country||'–'}}</dd>
     <dt>{{t('来源与群组','Source & group')}}</dt><dd>{{person.source||'–'}} · {{person.source_group||'–'}}</dd>
     <dt>{{t('标签与阶段','Tags & stage')}}</dt><dd>{{person.tags.join(' · ')||'–'}} · {{stage(person.stage_id)}}</dd>
     <dt>{{t('备注','Note')}}</dt><dd>{{person.note||'–'}}</dd>
     <dt>{{t('创建时间','Created')}}</dt><dd>{{stamp(person.created_at)}}</dd>
     <dt>{{t('更新时间','Updated')}}</dt><dd>{{stamp(person.updated_at)}}</dd>
     <dt>{{t('最近沟通','Last activity')}}</dt><dd>{{formatTime(person.last_at)}}</dd>
    </dl>
   </details>
   <div class="history">
    <button class="blue" v-if="more" @click="history(true)">{{t('较早的消息','Older messages')}}</button>
    <div v-for="m in messages" :key="m.id" :class="{out:m.direction==='out'}">
     <small>{{m.actor||person.name}} · {{formatTime(m.created_at)}} · {{status(m.state)}}</small><p>{{m.body}}</p>
    </div>
   </div>
   <form v-if="data.connected&&account?.status==='active'" @submit.prevent="reply">
    <textarea class="field" v-model="draft" :disabled="busy" maxlength="4000" rows="3" required :placeholder="t('回复客户','Reply to customer')"></textarea>
    <button class="btn primary" :disabled="busy||!draft.trim()">{{t('发送回复','Send reply')}}</button>
   </form>
   <p class="notice" v-else>{{t('需要有效授权及已接入的消息服务才能回复。','Replies require an active account and a configured messaging service.')}}</p>
  </section>
 </div>
</div>
</template>
<style scoped>
.wa{min-width:0;overflow-wrap:anywhere;display:flex;flex-direction:column;gap:14px;min-height:100%;height:100%;padding:16px;color:#334155;font-size:13px}
header,.toolbar,label{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
header h2,header h3{flex:1;margin:0}
.ri-whatsapp-line{color:#13966c}
.field,.btn{min-height:32px;padding:5px 10px;font-size:13px;border-radius:6px}
.phone{flex-wrap:nowrap;flex:0 1 400px}
.phone input{flex:1}
.filters{display:grid;gap:10px;grid-template-columns:repeat(auto-fit,minmax(min(165px,100%),1fr));padding:12px;background:#f7f9fc;border-radius:8px;margin-top:12px}
.filters label{flex-wrap:nowrap}
.filters .field,textarea{width:100%;min-width:0}
.filters p{grid-column:1/-1}
.search{grid-column:span 2}
.frame{position:relative;flex:1;min-height:230px;overflow:auto;border:1px solid #edf1f5;border-radius:8px}
table{border-spacing:0;text-align:left;width:100%;white-space:nowrap}
th,td{padding:12px;max-width:210px;overflow:hidden;text-overflow:ellipsis;background:white;border-bottom:1px solid #edf1f5}
th{background:#f6f8fb;color:#4c5c73;font-weight:500}
thead th{position:sticky;top:0;z-index:1}
.group{background:#edf4ff}
td button{max-width:100%;text-align:left;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;vertical-align:middle}
td:first-child button{max-width:calc(100% - 25px)}
input[type=checkbox]{margin:0 8px 0 0;vertical-align:middle;width:15px;height:15px;accent-color:var(--blue)}
tbody tr:hover td,.selected td{background:#f5f9ff}
.actions{position:sticky;right:0;border-left:1px solid #edf1f5;box-shadow:-4px 0 6px #203c5a08}
th.actions{z-index:2}
.empty{position:sticky;left:0;min-height:180px;height:calc(100% - 44px);color:#8796aa;display:flex;flex-direction:column;gap:9px;justify-content:center;align-items:center}
.empty i{font-size:42px;color:#bccbdd}
.pager{justify-content:flex-end;gap:6px}
.pager button{min-width:30px;height:30px;border-radius:6px}
.pager button:hover:not(:disabled),.pager [aria-current]{color:var(--blue);background:#edf4ff}
.pager input{width:62px;text-align:center}
small{display:block;color:#738198;margin-top:5px}
.shade{position:fixed;inset:0;background:#14203f47;z-index:100;display:flex;justify-content:flex-end}
.drawer{width:min(480px,100%);padding:18px;overflow:auto;border-radius:0}
.history{background:#f5f7fb;border-radius:10px;padding:14px;margin:16px 0}
.history p{white-space:pre-wrap;background:white;padding:12px;border-radius:10px;width:fit-content;max-width:90%}
.out p{background:#e0f2fa;margin-left:auto}
.out small{text-align:right}
dl{display:grid;grid-template-columns:1fr 2fr;gap:10px}
dd{margin:0;white-space:pre-wrap}
summary{cursor:pointer}
.notice{padding:12px;background:#edf4ff;border-radius:8px}
[role=alert]{color:#ba3648}
textarea{margin-bottom:12px}
@media(max-height:650px){.wa{height:auto}.frame{max-height:65vh}}
@media(max-width:720px){
 .wa{padding:10px;height:auto}
 .phone{flex-basis:100%;flex-wrap:wrap;gap:6px}
 .phone input{flex-basis:100%}
 .filters{grid-template-columns:repeat(2,minmax(0,1fr));padding:10px}
 .filters label,.search{grid-column:1/-1}
 .filters .field{padding:8px}
 .pager{justify-content:center;gap:3px}
 .actions{position:static}
 th.actions{position:sticky;right:auto;z-index:1}
}
</style>
