<script setup>
import { computed, onMounted, ref, watch, onUnmounted } from 'vue'
import { state,t,toast,projectApi,formatTime } from './client'
import { saveCsv, clientID } from './chatCommon'

const root='/whatsapp'
const empty=()=>({items:[],accounts:[],members:[],stages:[],facets:{},total:0})
const data=ref(empty()), filter=ref({date:'last'}), applied=ref(''), page=ref(0), selected=ref([])
const mode=ref('tag'), value=ref(''), group=ref(''), outcome=ref(null)
const busy=ref(false), loading=ref(false), warning=ref(''), person=ref(null), messages=ref([]), draft=ref(''), more=ref(false)
const account=computed(()=>data.value.accounts.find(a=>a.id===person.value?.account_id))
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
async function load(index=page.value,reset=false){
 const seq=++request
 if(reset){applied.value=new URLSearchParams(Object.entries(filter.value).filter(([,v])=>v)).toString();selected.value=[];outcome.value=null;close()}
 loading.value=true;warning.value=''
 try{
  const rows=await projectApi(root+'?'+applied.value+'&offset='+index*50)
  if(seq!==request)return
  data.value=rows;page.value=index
  selected.value=selected.value.filter(id=>rows.items.some(x=>x.id===id))
  if(person.value){
   const found=rows.items.find(x=>x.id===person.value.id)
   if(!found)close()
   else{person.value=found;await history()}
  }
 }catch(e){
  if(seq===request){data.value=empty();selected.value=[];close();warning.value=e.status===400?t('请检查日期和筛选条件','Check dates and filters'):t('无法读取客户，请检查授权后重试。','Check access and reload.')}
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
  saveCsv('whatsapp',[[t('客户 ID','Customer ID'),'ONE ID',t('外部 ID','External ID'),t('姓名','Name'),t('号码','Phone'),t('账号','Account'),t('渠道','Channel'),t('标签','Tags'),t('群组','Group'),t('阶段','Stage'),t('来源','Source'),t('语言','Language'),t('地区','Country'),t('创建时间','Created'),t('最近沟通','Last activity')],...rows.items.map(c=>[c.id,c.one_id,c.external_id,c.name,c.phone,c.account,c.channel,c.tags.join(', '),c.source_group,stage(c.stage_id),c.source,c.language,c.country,c.created_at,c.last_at])])
 }catch(e){toast(e.status===400?t('单次最多一万条，请缩小范围。','Select up to 10,000 records.'):t('无法导出，请检查权限。','Unable to export. Check permissions.'))}
 finally{busy.value=false}
}
watch(()=>state.version,()=>load())
onMounted(()=>load(0,true))
onUnmounted(()=>{thread++;request++})
</script>
<template>
<div class="wa">
 <header><h2><i class="ri-whatsapp-line"></i> {{t('WhatsApp 客户','WhatsApp customers')}}</h2>
  <button class="btn" @click="load()" :disabled="busy||loading">{{t('刷新','Refresh')}}</button>
  <button class="btn" v-if="data.export" :disabled="!data.total||loading||busy" @click="download">{{selected.length?t('导出选中','Export selected'):t('导出筛选结果','Export results')}}</button>
 </header>
 <p class="muted">{{state.project.timezone}} · {{t('按账号授权显示客户与消息。解绑或到期后仅项目管理员可以查看历史。','Access follows account bindings. Only owners can read history after expiry or unlinking.')}}</p>
 <form class="card filters" @submit.prevent="load(0,true)">
  <input class="field search" v-model="filter.q" maxlength="180" :placeholder="t('姓名、号码、客户 ID、ONE ID、外部 ID','Name, phone, customer ID, ONE ID, external ID')">
  <select class="field" v-model="filter.account"><option :value="undefined">{{t('全部账号','All accounts')}}</option><option v-for="a in data.accounts" :key="a.id" :value="a.id">{{a.name}} · {{status(a.status)}}</option></select>
  <select class="field" v-model="filter.member"><option :value="undefined">{{t('绑定成员','Bound member')}}</option><option v-for="u in data.members" :key="u.id" :value="u.id">{{u.name}}</option></select>
  <select class="field" v-model="filter.channel"><option :value="undefined">{{t('所有渠道','All channels')}}</option><option value="whatsapp">WhatsApp App</option><option value="whatsapp_api">WhatsApp API</option></select>
  <select class="field" v-model="filter.stage"><option :value="undefined">{{t('所有阶段','All stages')}}</option><option v-for="s in data.stages" :key="s.id" :value="s.id">{{stage(s.id)}}</option></select>
  <select class="field" v-for="[key,options,title] in fields" :key="key" v-model="filter[key]"><option :value="undefined">{{title}}</option><option v-for="v in data.facets[options]" :key="v" :value="v">{{v}}</option></select>
  <select class="field" v-model="filter.date"><option value="last">{{t('最近沟通','Last activity')}}</option><option value="created">{{t('创建时间','Created')}}</option></select>
  <label>{{t('从','From')}}<input class="field" type="date" v-model="filter.from"></label><label>{{t('至','To')}}<input class="field" type="date" v-model="filter.to"></label>
  <button type="button" class="btn" @click="filter={date:'last'};load(0,true)">{{t('重置','Reset')}}</button>
  <button class="btn primary">{{t('筛选','Filter')}}</button>
 </form>
 <p v-if="warning" class="notice" role="alert">{{warning}}</p>
 <div class="toolbar">
  <b>{{data.total}} {{t('位客户','customers')}}</b>
  <select v-model="group" class="field">
   <option value="">{{t('本页不分组','No grouping')}}</option>
   <option value="account">{{t('按账号','By account')}}</option>
   <option value="source_group">{{t('按群组','By group')}}</option>
   <option value="country">{{t('按地区','By region')}}</option>
   <option value="stage_id">{{t('按阶段','By stage')}}</option>
  </select>
  <span class="grow"></span>
  <button class="btn" :disabled="!page||loading" @click="selected=[];close();load(page-1)">{{t('上一页','Previous')}}</button>
  <span>{{page+1}} / {{Math.max(1,Math.ceil(data.total/50))}}</span>
  <button class="btn" :disabled="(page+1)*50>=data.total||loading" @click="selected=[];close();load(page+1)">{{t('下一页','Next')}}</button>
 </div>
 <div v-if="outcome" class="notice">
  {{t('批次','Batch')}} {{outcome.id}} · {{t('已更新','Updated')}} {{outcome.done.length}} · {{t('版本或权限已变更','Changed or inaccessible')}} {{outcome.skipped.length}}
  <details v-if="outcome.skipped.length"><summary>{{t('未更新的客户','Skipped customers')}}</summary>{{outcome.skipped.join(', ')}}</details>
 </div>
 <form class="toolbar" v-if="data.items.length" @submit.prevent="batch">
  <label><input type="checkbox" :checked="visible.length===data.items.length" @change="selected=$event.target.checked?data.items.map(x=>x.id):[]"> {{t('本页全选','Select page')}} · {{visible.length}}</label>
  <template v-if="visible.length">
   <select class="field" v-model="mode" @change="value=''"><option value="tag">{{t('添加标签','Add tag')}}</option><option value="untag">{{t('移除标签','Remove tag')}}</option><option value="stage">{{t('更新阶段','Set stage')}}</option></select>
   <select v-if="mode==='stage'" class="field" v-model="value" required><option v-for="s in data.stages.filter(x=>x.enabled)" :key="s.id" :value="s.id">{{stage(s.id)}}</option></select>
   <input v-else class="field" required list="wa-tags" v-model.trim="value" :placeholder="t('标签','Tag')" maxlength="64">
   <datalist id="wa-tags"><option v-for="tag in data.facets.tags" :key="tag" :value="tag"/></datalist>
   <button class="btn" :disabled="busy||!value">{{t('应用到选中项','Apply to selection')}}</button>
  </template>
 </form>
 <div class="card empty" v-if="!data.items.length&&!warning">
  <i class="ri-whatsapp-line"></i>
  <h3>{{loading?t('正在读取客户','Loading contacts'):data.accounts.length?t('未找到匹配的客户','No matching contacts'):t('尚无可查看的 WhatsApp 账号','No accessible WhatsApp accounts')}}</h3>
  <p>{{t('授权账号接入后，收到的客户消息会出现在这里。','Customers appear here when a linked account receives a message.')}}</p>
 </div>
 <div v-for="[key,rows] in groups" :key="key">
  <h3 v-if="group">{{key}} · {{rows.length}}</h3>
  <div class="card grid">
   <div class="entry head"><span></span><span>{{t('客户','Customer')}}</span><span>{{t('账号与渠道','Account & channel')}}</span><span>{{t('标签与阶段','Tags & stage')}}</span><span>{{t('最近沟通','Last activity')}}</span></div>
   <div v-for="row in rows" :key="row.id" class="entry">
    <input type="checkbox" :value="row.id" :aria-label="row.name" v-model="selected">
    <button class="blue" @click="open(row)">{{row.name}}<small>{{row.phone||row.external_id}}</small></button>
    <span>{{row.account}}<small>{{row.channel==='whatsapp_api'?'WhatsApp API':'WhatsApp App'}}</small></span>
    <span>{{row.tags.join(' · ')||'–'}}<small>{{stage(row.stage_id)}}</small></span>
    <button class="blue" @click="open(row)">{{formatTime(row.last_at)}} <i class="ri-arrow-right-s-line"></i></button>
   </div>
  </div>
 </div>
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
     <dt>{{t('创建时间','Created')}}</dt><dd>{{formatTime(person.created_at)}}</dd>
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
.wa{min-width:0;overflow-wrap:anywhere}header,.toolbar,label{display:flex;align-items:center;gap:10px;flex-wrap:wrap}header h2,header h3{flex:1;margin:0}.ri-whatsapp-line{color:#13966c}.filters{display:grid;gap:10px;grid-template-columns:repeat(auto-fit,minmax(min(165px,100%),1fr));padding:16px}.filters label{flex-wrap:nowrap}.filters .field,textarea{width:100%;min-width:0}.toolbar{margin:14px 0}.toolbar .field{max-width:100%}.search{grid-column:span 2}.entry{display:grid;grid-template-columns:20px 1.3fr 1fr 1fr 1fr;align-items:center;gap:14px;padding:14px;border-top:1px solid #edf0f5}.entry button{text-align:left;overflow-wrap:anywhere}.head,.history{background:#f5f7fb}.head{border-top:none}.grid{overflow:hidden}small{display:block;color:#738198;margin-top:5px}.shade{position:fixed;inset:0;background:#14203f47;z-index:100;display:flex;justify-content:flex-end}.drawer{width:min(480px,100%);padding:18px;overflow:auto;border-radius:0}.history{border-radius:10px;padding:14px;margin:16px 0}.history p{white-space:pre-wrap;background:white;padding:12px;border-radius:10px;width:fit-content;max-width:90%}.out p{background:#e0f2fa;margin-left:auto}.out small{text-align:right}dl{display:grid;grid-template-columns:1fr 2fr;gap:10px}dd{margin:0}.empty{text-align:center;padding:44px 16px}.empty i{font-size:36px}summary{cursor:pointer}.notice{padding:12px;background:#edf4ff;border-radius:8px}
@media(max-width:720px){.search{grid-column:auto}.filters{grid-template-columns:repeat(2,minmax(0,1fr));padding:10px}.filters label,.search{grid-column:1/-1}.entry{grid-template-columns:20px 1fr 1fr;gap:8px}.entry span:nth-child(4){grid-column:2}.head{display:none}.toolbar .field{min-width:0}.filters .field{padding:8px}}
</style>
