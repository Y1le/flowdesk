<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,go,formatTime,toast} from './client'
const config=computed(()=>state.route==='/settings/team/risk-config')
const owner=computed(()=>state.project?.role==='owner')
const data=ref(null),busy=ref(false),error=ref(''),loading=ref(false),dialog=ref(null)
const tab=ref('events'),level=ref(''),status=ref(''),page=ref(1),search=ref(''),query=ref('')
const sample=ref(''),sampleContact=ref(''),decision=ref(null)
const model=ref(null),origin=ref('')
const thresholds=computed(()=>({one:t('1 分钟来信','Messages in 1 min'),five:t('5 分钟来信','Messages in 5 min'),thirty:t('30 分钟来信','Messages in 30 min'),repeated:t('5 分钟同文重复','Same text in 5 min')}))
const counters=computed(()=>({total:t('今日事件','Today'),pending:t('疑似待确认','Pending'),high:t('高风险客户','High-risk customers'),auto:t('自动标记','Automatic'),manual:t('人工标记','Manual')}))
const tabs=computed(()=>({events:t('风险事件','Risk events'),pending:t('疑似待确认','Pending'),allow:t('白名单','Allowlist'),block:t('黑名单','Blocklist'),recent:t('手动标记','Manual flagging'),lists:t('名单历史','List history')}))
const levels=computed(()=>({low:t('低','Low'),medium:t('中','Medium'),high:t('高','High')}))
const states=computed(()=>({pending:t('疑似待确认','Pending'),confirmed:t('已确认','Confirmed'),dismissed:t('已排除','Dismissed')}))
const modes=computed(()=>({normal:t('普通','Standard'),allow:t('白名单','Allowlist'),block:t('黑名单','Blocklist')}))
const origins=computed(()=>({keyword:t('关键词','Keyword'),manual:t('人工','Manual'),block:t('黑名单','Blocklist'),...thresholds.value}))
function matchText(x){return x.keyword||thresholds.value[x.kind]+' '+x.observed+'/'+x.threshold}
const visible=computed(()=>{
 if(!data.value)return []
 if(['allow','block','lists'].includes(tab.value))return data.value.lists.filter(r=>(tab.value==='lists'||r.mode===tab.value)&&(r.name+' '+r.contact_id).toLowerCase().includes(query.value.toLowerCase()))
 if(tab.value==='recent')return data.value.recent
 return data.value.events.filter(e=>(!origin.value||origin.value===e.origin)&&(!level.value||level.value===e.level)&&(!status.value||status.value===e.status)&&(tab.value!=='pending'||e.status==='pending'))
})
let seq=0
async function load(){
 const id=++seq
 if(!owner.value){data.value=null;return}
 loading.value=true;error.value=''
 try{
  const result=await projectApi('/risk?'+new URLSearchParams({q:query.value,page:page.value}))
  if(id!==seq)return
  if(!result.rules)throw new Error()
  data.value=result
  if(!model.value)model.value=result.settings||{enabled:false,version:0,one:0,five:0,thirty:0,repeated:0}
  if(page.value>1&&!result.recent.length){page.value=1;return load()}
 }catch{if(id===seq){data.value=null;error.value=t('读取失败，请重试。','Unable to load. Try again.')}}
 finally{if(id===seq)loading.value=false}
}
function find(){query.value=search.value.trim();page.value=1;load()}
function open(kind,row,target){
 error.value=''
 const payload=kind==='rule'?{id:row?.id||'',keyword:row?.keyword||'',level:row?.level||'medium',enabled:row?.enabled||false,version:row?.version||0}
 :kind==='flag'?{id:row.id,level:'medium',reason:''}
 :{id:kind==='contact'?row.contact_id:row.id,status:target||'normal',reason:'',version:kind==='contact'?row.list_version:row.version}
 dialog.value={kind,row,payload}
}
async function run(kind,payload){
 if(busy.value)return
 busy.value=true;error.value=''
 const project=state.project.id
 try{
  const response=await projectApi('/risk/'+kind,'POST',payload)
  if(project!==state.project?.id)return
  if(kind==='test'){decision.value=response;return}
  dialog.value=null;decision.value=null
  if(kind==='settings')model.value=null
  toast(t('已保存','Saved'))
  if(kind==='flag'){tab.value='events';status.value='pending';level.value=''}
  await load()
 }catch(e){error.value=e.status===409?t('规则重复或记录已变更，请刷新。','Duplicate rule or record changed. Refresh.'):t('操作失败，请检查填写内容。','Check the fields and retry.')}
 finally{busy.value=false}
}
watch([()=>state.project?.id,owner,config],()=>{
 dialog.value=null;decision.value=null;model.value=null;data.value=null;sample.value='';sampleContact.value='';search.value='';tab.value='events';find()
},{immediate:true})
watch(()=>state.version,()=>{if(!dialog.value&&!busy.value)load()})
watch([sample,sampleContact],()=>decision.value=null)
onBeforeUnmount(()=>seq++)
</script>
<template>
 <section class="risk">
  <header>
   <h2>{{config?t('AI 风险管理','AI risk management'):t('风险中心','Risk center')}}</h2>
   <button class="btn" @click="go(config?'/customer/risk-center':'/settings/team/risk-config')">{{config?t('风险中心','Risk center'):t('规则设置','Rules')}}</button>
  </header>
  <p v-if="!owner">{{t('仅项目所有者可访问风险记录和规则。','Only project owners can access risk events and rules.')}}</p>
  <template v-else>
   <p class="hint">{{t('仅对新的网站来信执行本地关键词检测。白名单跳过自动检测，黑名单自动确认高风险，消息仍正常接收。AI 服务未接入。','Local keyword checks apply to future website messages. Allowlisted customers skip checks. Blocklisted messages are confirmed high risk and remain visible. No AI service connected.')}}</p>
   <p v-if="error&&!dialog" class="error" role="alert">{{error}}</p>
   <button v-if="!data" class="btn" :disabled="loading" @click="load">{{loading?t('读取中…','Loading…'):t('重试','Retry')}}</button>
   <template v-else-if="config">
    <form class="panel" v-if="model" @submit.prevent="run('settings',model)">
     <label><span><input type="checkbox" v-model="model.enabled"> {{t('启用网站来信自动检测','Enable automatic website checks')}}</span></label>
     <small>{{t('达到阈值即触发，填 0 关闭该项。统计包括当前消息。','Triggers at the specified count, including the current message. Zero disables a check.')}}</small>
     <div class="tools">
      <label v-for="(v,k) in thresholds" :key="k">{{v}}<input class="field" required type="number" min="0" max="10000" v-model.number="model[k]"></label>
     </div>
     <button class="btn primary" :disabled="busy">{{t('保存检测设置','Save detection settings')}}</button>
    </form>
    <div class="panel">
     <header><h3>{{t('来信关键词','Incoming keywords')}}</h3><button class="btn primary" @click="open('rule')">{{t('新增规则','New rule')}}</button></header>
     <p>{{t('不区分大小写，按连续文本匹配。多条规则命中时采用最高等级。','Literal case-insensitive matching. The highest matching severity wins.')}}</p>
     <div v-for="r in data.rules" :key="r.id" class="line">
      <strong>{{r.keyword}}</strong><span>{{levels[r.level]}} · {{r.enabled?t('启用','Enabled'):t('停用','Disabled')}}</span>
      <button class="btn" @click="open('rule',r)">{{t('编辑','Edit')}}</button>
     </div>
     <p v-if="!data.rules.length">{{t('暂无规则','No rules')}}</p>
    </div>
    <form class="panel" @submit.prevent="run('test',{id:sampleContact,text:sample})">
     <h3>{{t('样本测试','Test sample')}}</h3>
     <label>{{t('测试名单条件','List context')}}<select class="field" v-model="sampleContact">
      <option value="">{{t('普通客户','Standard customer')}}</option>
      <option v-for="r in data.lists" :key="r.contact_id" :value="r.contact_id">{{r.name}} · {{r.contact_id.slice(0,6)}} · {{modes[r.mode]}}</option>
     </select></label>
     <label>{{t('样本文本','Sample text')}}<textarea required maxlength="5000" class="field" v-model="sample"></textarea></label>
     <button class="btn primary" :disabled="busy">{{t('仅测试，不创建事件','Test without logging an event')}}</button>
     <p role="status" v-if="decision">{{modes[decision.mode]}} · {{levels[decision.level]||t('未触发','No alert')}} · {{decision.matches.map(matchText).join(' / ')}}</p>
    </form>
   </template>
   <template v-else>
    <div class="tools">
     <strong v-for="(name,key) in counters" :key="key">{{name}} · {{data.today[key]}}</strong>
    </div>
    <div class="tools">
     <button v-for="(name,key) in tabs" :key="key" class="btn" :class="{primary:key===tab}" @click="tab=key;search='';status='';level='';origin='';find()">{{name}}</button>
    </div>
    <form class="tools" @submit.prevent="find">
     <input type="search" class="field" maxlength="120" v-model="search" :placeholder="t('客户、消息或 ID','Customer, message or ID')">
     <template v-if="tab==='events'||tab==='pending'">
      <select class="field" v-model="origin"><option value="">{{t('全部类型','All types')}}</option><option v-for="(v,k) in origins" :key="k" :value="k">{{v}}</option></select>
      <select class="field" v-model="level"><option value="">{{t('全部等级','All levels')}}</option><option v-for="(v,k) in levels" :key="k" :value="k">{{v}}</option></select>
      <select class="field" v-if="tab==='events'" v-model="status"><option value="">{{t('全部状态','All statuses')}}</option><option v-for="(v,k) in states" :key="k" :value="k">{{v}}</option></select>
     </template>
     <button class="btn" :disabled="loading">{{t('查询','Search')}}</button>
     <small>{{tab==='recent'?data.remaining:visible.length}} · {{state.project.timezone}}</small>
    </form>
    <p v-if="!visible.length&&!loading">{{t('暂无记录','No records')}}</p>
    <article v-for="r in visible" :key="r.id||r.contact_id" class="panel">
     <header><strong>{{r.name}} · {{modes[r.mode]}}</strong>
      <span v-if="r.status" :class="{error:r.level==='high'}">{{levels[r.level]}} · {{states[r.status]}} · {{origins[r.origin]}}</span>
     </header>
     <template v-if="r.id">
      <p>{{r.body}}</p>
      <small>{{formatTime(r.created_at)}} · {{t('接待段','Session')}} {{r.session_id}}</small>
      <p v-if="r.matches?.length">{{t('命中','Matches')}} · {{r.matches.map(x=>matchText(x)+' ('+levels[x.level]+')').join(' / ')}}</p>
      <small v-if="r.status">{{t('网站客服','Website')}} · {{r.origin==='manual'?t('人工','Manual'):t('自动','Automatic')}} · {{formatTime(r.flagged_at)}} · {{t('评分与置信度不可用','Score and confidence unavailable')}}</small>
     </template>
     <details>
      <summary>{{t('证据与处置记录','Evidence and decisions')}}</summary>
      <small>{{t('客户','Customer')}} {{r.contact_id}} · {{r.id||''}}</small>
      <p v-for="(e,i) in r.history" :key="i">{{formatTime(e.at)}} · {{e.actor||t('系统','System')}} · {{states[e.status]}} · {{e.reason}}</p>
      <p v-for="(e,i) in r.list_history" :key="'l'+i">{{formatTime(e.at)}} · {{e.actor}} · {{modes[e.status]}} · {{e.reason}}</p>
     </details>
     <div class="tools">
      <button v-if="tab==='recent'" class="btn primary" @click="open('flag',r)">{{t('标记风险','Flag risk')}}</button>
      <template v-if="r.status==='pending'">
       <button class="btn primary" @click="open('decision',r,'confirmed')">{{t('确认风险','Confirm')}}</button>
       <button class="btn" @click="open('decision',r,'dismissed')">{{t('排除','Dismiss')}}</button>
      </template>
      <button v-else-if="r.status" class="btn" @click="open('decision',r,'pending')">{{t('重新核查','Reopen')}}</button>
      <button class="btn" @click="open('contact',r,r.mode==='normal'?'allow':'normal')">{{t('调整名单','Change list')}}</button>
     </div>
    </article>
    <footer v-if="tab==='recent'&&data.remaining>25">
     <button class="btn" :disabled="page<=1" @click="page--;load()">{{t('上一页','Previous')}}</button>
     {{page}} / {{Math.ceil(data.remaining/25)}}
     <button class="btn" :disabled="page*25>=data.remaining" @click="page++;load()">{{t('下一页','Next')}}</button>
    </footer>
   </template>
   <div class="mask" v-if="dialog" @click.self="!busy&&(dialog=null)">
    <form role="dialog" aria-modal="true" class="panel" @submit.prevent="run(dialog.kind,dialog.payload)">
     <h3>{{dialog.kind==='rule'?t('关键词规则','Keyword rule'):dialog.kind==='contact'?t('调整名单','Change list'):dialog.kind==='flag'?t('标记风险','Flag risk'):states[dialog.payload.status]}}</h3>
     <p v-if="dialog.row?.name">{{dialog.row.name}} · {{dialog.row.body}}</p>
     <template v-if="dialog.kind==='rule'">
      <label>{{t('关键词','Keyword')}}<input class="field" required maxlength="120" v-model.trim="dialog.payload.keyword"></label>
      <label><span><input type="checkbox" v-model="dialog.payload.enabled"> {{t('启用','Enabled')}}</span></label>
     </template>
     <label v-if="dialog.payload.level">{{t('风险等级','Severity')}}<select class="field" v-model="dialog.payload.level">
      <option v-for="(v,k) in levels" :key="k" :value="k">{{v}}</option>
     </select></label>
     <label v-if="dialog.kind==='contact'">{{t('名单','List')}}<select class="field" v-model="dialog.payload.status">
      <option v-for="(v,k) in modes" :key="k" :value="k" :disabled="k===dialog.row.mode">{{v}}</option>
     </select></label>
     <label v-if="dialog.kind!=='rule'">{{t('原因','Reason')}}<textarea class="field" required maxlength="1000" v-model.trim="dialog.payload.reason"></textarea></label>
     <p class="error" role="alert" v-if="error">{{error}}</p>
     <footer><button class="btn" type="button" :disabled="busy" @click="dialog=null;error=''">{{t('取消','Cancel')}}</button>
      <button class="btn primary" :disabled="busy">{{t('保存','Save')}}</button></footer>
    </form>
   </div>
  </template>
 </section>
</template>
<style scoped>
.risk,.panel,label{display:grid;gap:12px;grid-template-columns:minmax(0,1fr)}
.risk{color:#263852;font-size:14px}
header,.tools,.line,footer{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
header,.line{justify-content:space-between}
h2,h3,p{margin:0}h2{font-size:19px}h3{font-size:16px}
small{color:#64748b}p{white-space:pre-wrap;line-height:1.6}.error{color:#b52c45}
.hint{background:#eef5ff;color:#315d9a;padding:12px;border-radius:9px}
.panel{padding:15px;background:white;border:1px solid #e2e8f0;border-radius:12px;overflow-wrap:anywhere}
.line{border-top:1px solid #eef2f7;padding-top:10px}
summary{cursor:pointer;color:#245bc4}details p{margin-top:8px}
label{gap:5px}.field{min-width:0;max-width:100%}textarea.field{height:92px;padding:10px;resize:vertical}
footer{justify-content:flex-end}
.mask{position:fixed;inset:0;z-index:80;background:#0f172a66;display:grid;place-items:center;padding:14px}
.mask form{width:min(490px,100%);min-width:0;max-height:92dvh;overflow:auto}
@media(max-width:680px){.tools .field{flex:1 1 125px}.panel{padding:12px}}
</style>
