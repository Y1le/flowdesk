<script setup>
import { computed,ref,watch,onBeforeUnmount,onMounted } from 'vue'
import { projectApi,state,t,toast,failure,go } from './client'
import { messageText,saveCsv } from './chatCommon'

const canExport=ref(false)
let permissionRequest=0
const tabs=computed(()=>({
  active:t('活跃会话','Active'), history:t('历史会话','History'), closed:t('已结束会话','Ended'),
  unassigned:t('未分配','Unassigned'),bot:t('机器人','Bot')
}))
const counts=ref({}),total=ref(0),rows=ref([]),members=ref([])
const ongoing=computed(()=>(counts.value.active||0)+(counts.value.history||0))
const overall=computed(()=>ongoing.value+(counts.value.closed||0))
const status=ref('active'),page=ref(1),size=ref(20),picked=ref([])
const selected=computed(()=>rows.value.filter(x=>picked.value.includes(x.id)))
const all=computed(()=>!!rows.value.length&&selected.value.length===rows.value.length)
const loading=ref(false),busy=ref(false),error=ref(false)
const current=ref(null),messages=ref([]),mode=ref(''),labels=ref(''),note=ref('')
const stamp=computed(()=>new Intl.DateTimeFormat('sv-SE',{timeZone:state.project.timezone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'}))
const when=instant=>instant?stamp.value.format(new Date(instant)):'—'
function defaults(){
  const end=when(new Date()).slice(0,10)
  const date=new Date(end+'T00:00:00Z')
  date.setUTCDate(date.getUTCDate()-29)
  return {start:date.toISOString().slice(0,10),end,received_start:'',received_end:'',q:'',tag:'',assignee:'',rating:''}
}
const draft=ref(defaults())
let applied={...draft.value},serial=0,disposed=false
async function load(){
  const n=++serial
  loading.value=true
  try{
    const params=new URLSearchParams({...applied,status:status.value,page:page.value,size:size.value})
    const data=await projectApi('/sessions?'+params)
    if(n!==serial)return
    error.value=false
    rows.value=data.items
    counts.value=data.counts
    total.value=data.total
    if(page.value>1&&!rows.value.length){turn(1);return}
    picked.value=selected.value.map(r=>r.id)
  }catch(e){
    if(n!==serial)return
    rows.value=[];counts.value={};total.value=0;picked.value=[];mode.value=''
    error.value=true
    failure(e)
  }finally{if(n===serial)loading.value=false}
}
function turn(i){page.value=i;picked.value=[];load()}
function search(){
  const d=draft.value
  if((d.end&&d.start>d.end)||(d.received_end&&d.received_start>d.received_end)){
    toast(t('开始日期不能晚于结束日期','Invalid date range'))
    return
  }
  applied={...d}
  turn(1)
}
function choose(key){status.value=key;turn(1)}
function jump(row){state.selected=row.conversation_id;go('/chat')}
async function open(row){
  current.value=row
  mode.value='view'
  messages.value=null
  labels.value=row.tags.join('，')
  note.value=row.note
  try{
    const data=await projectApi('/sessions/'+row.id+'/messages')
    if(current.value?.id===row.id)messages.value=data
  }catch(e){mode.value='';failure(e)}
}
async function save(){
  const batch=mode.value==='batch'
  const targets=batch?selected.value:[current.value]
  const tags=labels.value.split(/[,，]/).map(x=>x.trim()).filter(Boolean)
  if(batch&&!tags.length)return
  busy.value=true
  let saved=0
  try{
    for(const row of targets){
      if(disposed)return
      await projectApi('/sessions/'+row.id,'PATCH',{
        version:row.version,tags:batch?[...row.tags,...tags]:tags,note:batch?undefined:note.value
      })
      saved++
    }
    mode.value=''
    picked.value=[]
    toast(t('已保存','Saved'))
  }catch(e){
    if(batch||e.status===409)mode.value=''
    if(batch)toast(t('已保存 '+saved+' 条，请刷新后核对',saved+' saved. Check the updated list.'))
    else if(e.status===409)toast(t('记录已变更，请重新编辑','Record changed. Please reopen.'))
    else failure(e)
  }finally{busy.value=false;if(!disposed)load()}
}
async function download(){
  if(!canExport.value||busy.value)return
  busy.value=true
  try{
    const lines=await projectApi('/sessions/export','POST',{ids:selected.value.map(x=>x.id)})
    if(disposed)return
    if(!lines.length){toast(t('没有可导出的公开消息','No public messages to export'));return}
    saveCsv('chat-history',[[t('会话ID','Session ID'),state.project.timezone,t('发件人','Sender'),t('类型','Type'),t('消息','Message')],
      ...lines.map(m=>[m.session_id,when(m.created_at),m.author,m.kind,m.body])])
  }catch(e){
    if(e.status===403){canExport.value=false;toast(t('当前没有会话导出权限。','You no longer have permission to export sessions.'))}
    else if(e.status===413)toast(t('一次最多导出 5000 条消息，请减少选择','Select at most 5,000 messages'))
    else failure(e)
  }finally{busy.value=false}
}
async function refresh(){
  load()
  const id=++permissionRequest
  projectApi('/permissions').then(rights=>{
    if(!disposed&&id===permissionRequest)canExport.value=rights.export_sessions
  }).catch(()=>{if(id===permissionRequest)canExport.value=false})
  try{members.value=await projectApi('/members')}catch(e){failure(e)}
}
onMounted(refresh)
watch(()=>state.version,refresh)
watch(()=>state.project.id,()=>{
  canExport.value=false
  mode.value=''
  picked.value=[]
  rows.value=[]
  refresh()
})
watch(()=>state.project.timezone,()=>{draft.value=defaults();search()})
onBeforeUnmount(()=>{disposed=true;serial++})
</script>

<template>
<section class="sessions">
  <form class="filters" @submit.prevent="search">
    <label>{{t('筛选会话生成时间','Created')}}
      <span><input type="date" v-model="draft.start" :aria-label="t('生成开始日','Created from')"> – <input type="date" v-model="draft.end" :aria-label="t('生成结束日','Created to')"></span>
    </label>
    <label>{{t('筛选接待时间','Received')}}
      <span><input type="date" v-model="draft.received_start" :aria-label="t('接待开始日','Received from')"> – <input type="date" v-model="draft.received_end" :aria-label="t('接待结束日','Received to')"></span>
    </label>
    <select class="field" :aria-label="t('选择社媒账号','Channel account')"><option>{{t('网站客服','Website chat')}} · {{state.project.name}}</option></select>
    <select class="field" v-model="draft.assignee" :aria-label="t('接待成员','Agent')">
      <option value="">{{t('全部成员','All agents')}}</option>
      <option v-for="m in members" :value="m.id" :key="m.id">{{m.name}}</option>
    </select>
    <select class="field" v-model="draft.rating" :aria-label="t('客户评分','Rating')">
      <option value="">{{t('全部评分','All ratings')}}</option>
      <option v-for="score in 5" :key="score" :value="score">{{score}} ★</option>
    </select>
    <button type="button" class="btn" @click="go('/customer/tags')"><i class="ri-price-tag-3-line"></i>{{t('会话标签管理','Manage labels')}}</button>
    <button type="button" class="btn" @click="mode='filter'">{{draft.tag||t('筛选会话标签','Filter session labels')}}</button>
    <button class="btn primary">{{t('查询','Search')}}</button>
  </form>
  <div class="hint"><i class="ri-information-line"></i>{{t('默认显示最近 30 天会话记录，可修改日期范围','Showing the last 30 days by default. Change the dates for older sessions.')}} · {{state.project.timezone}}</div>
  <div class="summary">
    <button @click="choose('open')" :class="{chosen:status==='open'}">
      <span>{{t('进行中会话数','In progress')}}</span><b>{{ongoing}}</b>
      <small>{{tabs.active}} {{counts.active||0}}　|　{{tabs.history}} {{counts.history||0}}</small>
    </button>
    <button @click="choose('closed')" :class="{chosen:status==='closed'}"><span>{{t('结束会话数','Ended')}}</span><b>{{counts.closed||0}}</b></button>
    <button @click="choose('')" :class="{chosen:status===''}">
      <span>{{t('总会话数','All sessions')}}</span><b>{{overall}}</b>
      <small>{{tabs.bot}} {{counts.bot||0}}　|　{{tabs.unassigned}} {{counts.unassigned||0}}</small>
    </button>
  </div>
  <div class="tabs" role="tablist">
    <button role="tab" v-for="(name,key) in tabs" :key="key" :aria-selected="key===status" @click="choose(key)">{{name}} <span>{{counts[key]||0}}</span></button>
  </div>
  <form class="hrow toolbar" @submit.prevent="search">
    <input class="field grow" v-model="draft.q" maxlength="200" type="search" :placeholder="t('名称、备注名、访客标签、会话标签等','Name, labels, session ID or messages')">
    <button class="btn primary"><i class="ri-search-line"></i>{{t('搜索','Search')}}</button>
    <button type="button" class="btn" @click="draft=defaults();search()">{{t('重置','Reset')}}</button>
    <button type="button" class="btn" :disabled="!selected.length||busy" @click="labels='';mode='batch'">{{t('批量操作','Bulk actions')}} {{selected.length||''}}</button>
    <button v-if="canExport" type="button" class="btn" :disabled="!selected.length||busy" @click="download"><i class="ri-download-2-line"></i>{{t('导出聊天记录','Export messages')}}</button>
    <button class="btn" type="button" :aria-label="t('刷新','Refresh')" @click="refresh"><i class="ri-refresh-line"></i></button>
  </form>
  <div class="records" :aria-busy="loading">
    <table>
      <thead><tr>
        <th><input type="checkbox" :checked="all" :disabled="!rows.length" :aria-label="t('选择本页','Select page')" @change="picked=all?[]:rows.map(x=>x.id)"></th>
        <th v-for="name in [t('联系人','Contact'),t('会话ID','Session ID'),t('接待成员','Agent'),t('社媒渠道','Channel'),t('社媒账号信息','Account'),t('访客标签','Visitor tags'),t('会话备注','Notes'),t('会话标签','Session labels'),t('客户评分','Rating'),t('客户反馈','Feedback'),t('接待时间','Received'),t('会话生成时间','Created'),t('操作','Actions')]" :key="name">{{name}}</th>
      </tr></thead>
      <tbody><tr v-for="row in rows" :key="row.id">
        <td><input type="checkbox" :aria-label="row.name+' '+row.id" v-model="picked" :value="row.id"></td>
        <td><button class="blue" @click="open(row)">{{row.name}}</button><small>{{tabs[row.status]}}<span v-if="tabs[row.assignment]"> · {{tabs[row.assignment]}}</span></small></td>
        <td :title="row.id">{{row.id.slice(0,12)}}</td>
        <td>{{row.assignee||'—'}}</td>
        <td>{{t('网站客服','Website chat')}}</td><td>{{state.project.name}}</td>
        <td>{{row.contact_tags.join(' · ')||'—'}}</td><td :title="row.note">{{row.note||'—'}}</td>
        <td>{{row.tags.join(' · ')||'—'}}</td><td>{{row.rating?'★ '+row.rating:'—'}}</td>
        <td :title="row.feedback">{{row.feedback||'—'}}</td><td>{{when(row.received_at)}}</td><td>{{when(row.started_at)}}</td>
        <td><button class="blue" @click="open(row)">{{t('详情','Details')}}</button>　<button class="blue" @click="jump(row)">{{t('聊天','Chat')}}</button></td>
      </tr></tbody>
    </table>
    <div class="empty" v-if="!rows.length">{{error?t('加载失败，请刷新','Could not load sessions'):loading?t('读取中…','Loading…'):t('暂无数据','No matching sessions')}}</div>
  </div>
  <div class="hrow pager">
    <span>{{t('共 ','Total ')}}{{total}}</span>
    <select class="field" :aria-label="t('每页数量','Page size')" v-model.number="size" @change="turn(1)">
      <option v-for="n in [20,50,100]" :key="n" :value="n">{{n}}{{t(' 条/页',' per page')}}</option>
    </select>
    <button class="btn" :aria-label="t('上一页','Previous page')" :disabled="page===1" @click="turn(page-1)">‹</button>
    <span class="blue">{{page}}</span>
    <button class="btn" :aria-label="t('下一页','Next page')" :disabled="page*size>=total" @click="turn(page+1)">›</button>
  </div>
  <div v-if="mode" class="shade modal" @click.self="mode=''" @keydown.esc="mode=''">
    <section role="dialog" aria-modal="true" class="sheet stacked">
      <button class="close-panel" :aria-label="t('关闭','Close')" @click="mode=''"><i class="ri-close-line"></i></button>
      <template v-if="mode==='filter'">
        <h3>{{t('筛选会话标签','Filter session labels')}}</h3>
        <p class="muted">{{t('在详情中修改标签，或选择多条会话批量添加。','Edit labels in details or select sessions to add labels in bulk.')}}</p>
        <input v-model="draft.tag" class="field" maxlength="32" :placeholder="t('筛选会话标签','Filter by session label')">
        <div class="hrow"><button class="btn" v-for="name in new Set(rows.flatMap(x=>x.tags))" :key="name" @click="draft.tag=name">{{name}}</button></div>
        <button class="btn primary" @click="mode='';search()">{{t('查询','Search')}}</button>
      </template>
      <template v-else>
        <template v-if="mode==='view'">
          <h3>{{current.name}} · {{tabs[current.status]}}</h3>
          <div class="muted">{{current.id}}<br>{{when(current.started_at)}} – {{when(current.closed_at)}}<br>
            {{t('接待成员','Agent')}} {{current.assignee||'—'}} · {{t('人工首响','First reply')}} {{when(current.first_reply_at)}}<br>
            {{t('收到','Incoming')}} {{current.incoming}} · {{t('发出','Outgoing')}} {{current.outgoing}} · {{t('转接次数','Transfers')}} {{current.transfers}}<br>
            <span v-if="current.rating">★ {{current.rating}} / 5　{{current.feedback}}</span>
          </div>
          <div class="transcript">
            <span v-if="!messages">{{t('加载中','Loading')}}</span>
            <article v-for="m in messages" :key="m.id" :class="m.kind">
              <small>{{m.kind==='note'?t('内部备注 · ','Private note · '):''}}{{m.author}} · {{when(m.created_at)}}</small>
              {{messageText(m)}}
            </article>
          </div>
          <label>{{t('会话备注','Session note')}}<textarea v-model.trim="note" class="field" maxlength="2000" rows="2"></textarea></label>
        </template>
        <h3 v-else>{{t('批量添加标签','Add labels to selected sessions')}} · {{selected.length}}</h3>
        <label>{{t('会话标签','Session labels')}}<input v-model="labels" class="field" :placeholder="t('多个标签用逗号分隔','Separate labels with commas')"></label>
        <div class="hrow">
          <button v-if="mode==='view'" class="btn" @click="jump(current)">{{t('打开聊天','Open chat')}}</button>
          <button class="btn primary" :disabled="busy||(mode==='batch'&&!labels.trim())" @click="save">{{t('保存','Save')}}</button>
        </div>
      </template>
    </section>
  </div>
</section>
</template>
<style scoped>
.sessions{min-width:0;display:flex;flex-direction:column;gap:16px;min-height:100%;font-size:13px}
.filters{display:flex;gap:10px;align-items:end;flex-wrap:wrap}
.filters label{display:grid;gap:6px;color:#58677e;max-width:100%}
.filters label span{border:1px solid #dbe1e9;border-radius:8px;display:flex;align-items:center;padding:6px;color:#8c99ac}
.filters input{border:0;min-width:0;max-width:48%;color:#475569}
.filters select{max-width:min(180px,100%)}
.hint{color:#6582a6;display:flex;align-items:center;gap:6px}
.summary{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:15px}
.summary button{display:grid;grid-template-rows:auto 1fr auto;gap:6px;background:#f5f8ff;border:1px solid transparent;border-radius:10px;padding:14px 18px;text-align:left}
.summary button:nth-child(2){background:#f1faf7}
.summary button:last-child{background:#f6f5ff}
.summary button.chosen,.summary button:hover{border-color:#6390fa}
.summary b{font-size:24px}
small{display:block;font-size:12px;line-height:1.55;color:#70829d}
.tabs{white-space:nowrap;display:flex;overflow-x:auto;border-bottom:1px solid var(--line);gap:22px}
.tabs button{padding:10px 0;border-bottom:2px solid transparent;color:#52647c}
.tabs button[aria-selected=true]{color:var(--blue);border-color:var(--blue)}
.tabs span{padding:2px 6px;background:#eff3fa;border-radius:12px}
.toolbar input{min-width:min(260px,100%)}
.records{overflow:auto;min-height:180px;border-radius:8px;position:relative}
table{border-collapse:collapse;min-width:100%;text-align:left;white-space:nowrap}
th,td{padding:13px;border-bottom:1px solid #edf1f5;overflow:hidden;text-overflow:ellipsis;max-width:225px;background:white}
th{background:#f7f9fc;color:#53657b;font-weight:500}
td:last-child,th:last-child{position:sticky;right:0;box-shadow:-5px 0 7px #1e293b06}
.empty{display:grid;place-items:center;height:148px;color:#8997ad;position:sticky;left:0}
.pager{justify-content:flex-end;margin-top:auto}
.sheet{width:min(540px,94vw);overflow-wrap:anywhere}
.transcript{overflow:auto;max-height:30vh;flex-shrink:0}
article{border-radius:8px;white-space:pre-wrap;padding:8px 12px;background:#f4f6f9;margin-bottom:8px}
article.outgoing{background:#eff6ff}
article.note{background:#fff8e7}
article.activity{background:none;color:#74859a}
@media(max-width:800px){.summary{gap:5px}.summary button{padding:10px 6px;font-size:12px}.summary small{font-size:11px}.summary b{font-size:20px}.sessions{gap:12px}.filters label span{max-width:100%}.records{max-width:100%}.sheet{padding:22px 16px}}
</style>
