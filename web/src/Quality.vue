<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,go,toast} from './client'
import {messageText,saveCsv} from './chatCommon'

const report=computed(()=>state.route==='/customer/session-qc/report')
const owner=computed(()=>state.project?.role==='owner')
const stamp=computed(()=>new Intl.DateTimeFormat('sv-SE',{timeZone:state.project.timezone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'}))
const when=x=>stamp.value.format(new Date(x))
const statuses=computed(()=>({pending:t('待质检','Not scored'),score:t('已评分','Scored'),dispute:t('申诉待复核','Disputed'),review:t('已复核','Reviewed')}))
const verbs=computed(()=>({score:t('评分','Score'),dispute:t('申诉','Dispute'),review:t('复核','Review')}))
const data=ref(null),filters=ref({}),page=ref(1),loading=ref(false),error=ref('')
const summary=computed(()=>data.value?.summary)
const detail=ref(null),action=ref(''),reason=ref(''),score=ref(''),labels=ref(''),evidence=ref(''),conflict=ref(false),busy=ref(false),issue=ref('')
const last=computed(()=>detail.value?.history.at(-1))
const actions=computed(()=>{
 const row=detail.value
 if(!row)return []
 const options=[]
 if(owner.value){
  if(!last.value)options.push('score')
  else if(last.value.action!=='review')options.push('review')
 }
 if(row.assignee_id===state.user?.id&&last.value&&!row.history.some(e=>e.action==='dispute'))options.push('dispute')
 return options
})
const selected=computed(()=>detail.value?.messages.find(m=>m.id===evidence.value))
const outcome=ref(''),managing=ref(false),newLabel=ref(''),labelIssue=ref('')
const outcomes=computed(()=>({pass:t('通过','Pass'),fail:t('不通过','Fail'),pending:t('未检','Not scored')}))
const rate=row=>row.scored?(100*row.passed/row.scored).toFixed(1)+'%':'—'
async function changeLabel(row){
 if(busy.value)return
 labelIssue.value='';busy.value=true
 try{
  await projectApi('/quality/labels','POST',{name:row?.name||newLabel.value.trim(),enabled:!row?.enabled,version:row?.version||0})
  newLabel.value='';await load()
 }catch{labelIssue.value=t('操作失败，检查名称是否重复或刷新重试。','Check the label name or refresh and retry.')}
 finally{busy.value=false}
}
function addLabel(name){
 const selected=labels.value.split(/[,，]/).map(x=>x.trim()).filter(Boolean)
 labels.value=[...new Set([...selected,name])].join(', ')
}
const avg=n=>n==null?'—':Number(n).toFixed(2)
let serial=0,inspecting=0,applied={}
async function load(){
 const id=++serial
 loading.value=true;error.value=''
 try{
  const response=await projectApi('/quality?'+new URLSearchParams({...applied,page:String(page.value)}))
  if(id!==serial)return
  if(!response.summary)throw new Error('Invalid response')
  data.value=response
  if(!filters.value.from&&!filters.value.to){
   filters.value.from=response.from;filters.value.to=response.to
  }
  if(page.value>1&&!response.items.length){page.value=1;return load()}
 }catch(e){
  if(id===serial){data.value=null;error.value=e.status===400?t('请检查日期范围，最多 366 天。','Select up to 366 days.'):t('读取失败，请重试。','Unable to load. Try again.')}
 }finally{if(id===serial)loading.value=false}
}
function apply(){
 applied={...filters.value}
 page.value=1
 load()
}
function reset(){
 filters.value={q:'',status:'',agent:'',tag:'',session_tag:'',reviewer:'',result:'',channel:'',today:''}
 apply()
}
function focusAgent(id){
 filters.value={...applied,from:data.value.from,to:data.value.to,agent:id}
 apply()
}
function close(){
 inspecting++;detail.value=null;issue.value='';action.value='';conflict.value=false
}
function prepare(kind){
 outcome.value=last.value?.result||''
 action.value=kind;reason.value='';score.value=last.value?.score??''
 labels.value=last.value?.labels.join(', ')||''
 evidence.value=last.value?.evidence_id||''
 issue.value=''
}
async function inspect(id){
 const ticket=++inspecting
 error.value=''
 try{
  const row=await projectApi('/quality/'+id)
  if(ticket!==inspecting)return
  detail.value=row;conflict.value=false;prepare(actions.value[0]||'')
 }catch{
  if(ticket===inspecting){close();error.value=t('无法打开接待记录，请刷新列表。','Session unavailable. Refresh the list.')}
 }
}
async function submit(){
 if(busy.value||conflict.value||!selected.value||!action.value)return
 const ticket=inspecting,id=detail.value.id
 const body={version:last.value?.version||0,action:action.value,reason:reason.value.trim(),evidence_id:evidence.value}
 if(body.action!=='dispute'){
  body.score=score.value
  body.result=outcome.value
  body.labels=labels.value.split(/[,，]/).map(x=>x.trim()).filter(Boolean)
 }
 busy.value=true;issue.value=''
 try{
  await projectApi('/quality/'+id,'POST',body)
  if(ticket!==inspecting)return
  toast(t('质检记录已保存','Quality record saved'))
  await Promise.all([inspect(id),load()])
 }catch(e){
  if(ticket!==inspecting)return
  conflict.value=e.status===409
  issue.value=conflict.value?t('记录已更新，重新读取后再提交。','This record changed. Reload before submitting.'):t('提交失败，请检查操作权限、评分、标签和证据。','Check permissions, score, labels and evidence.')
 }finally{busy.value=false}
}
function exportReport(){
 const header=[t('客服 ID','Agent ID'),t('客服','Agent'),t('接待段','Sessions'),t('评分样本','Scored'),outcomes.value.pass,outcomes.value.fail,t('通过率','Pass rate'),t('平均分','Mean score'),t('待复核申诉','Disputed'),t('已复核','Reviewed'),t('访客评价数','Visitor ratings'),t('访客平均星级','Visitor mean')]
 const lines=data.value.report.map(r=>[r.assignee_id,r.agent,r.sessions,r.scored,r.passed,r.failed,rate(r),avg(r.average),r.disputed,r.reviewed,r.ratings,avg(r.visitor_average)])
 saveCsv('quality-'+data.value.from+'-'+data.value.to,[header,...lines])
}
watch([()=>state.project?.id,()=>state.project?.timezone,owner,()=>state.route],()=>{close();data.value=null;reset()},{immediate:true})
watch(()=>state.version,load)
onBeforeUnmount(()=>{serial++;inspecting++})
</script>
<template>
 <section class="quality">
  <header>
   <h2>{{report?t('质检报表','Quality report'):t('会话质检','Session quality')}}</h2>
   <button class="btn" v-if="owner" @click="managing=!managing">{{t('质检标签管理','Manage quality labels')}}</button>
   <button class="btn" @click="go(report?'/customer/session-qc':'/customer/session-qc/report')">{{report?t('会话质检','Session quality'):t('质检报表','Quality report')}}</button>
  </header>
  <p class="meta">{{owner?t('项目全部已结束且有负责人的接待段','All closed sessions with an assignee'):t('仅本人最终负责的已结束接待段','Closed sessions assigned to you')}} · {{t('按接待开始日','By session start date')}} · {{state.project.timezone}}</p>
  <form class="filters" @submit.prevent="apply">
   <label>{{t('起始日','From')}}<input type="date" class="field" v-model="filters.from" :disabled="!!filters.today" required></label>
   <label>{{t('结束日','Through')}}<input type="date" class="field" v-model="filters.to" :disabled="!!filters.today" required></label>
   <label>{{t('渠道','Channel')}}<select class="field" v-model="filters.channel"><option value="">{{t('全部渠道','All channels')}}</option><option value="widget">{{t('网站客服','Website widget')}}</option></select></label>
   <label>{{t('会话标签','Session tag')}}<input class="field" list="qc-session-tags" maxlength="32" v-model.trim="filters.session_tag"></label>
   <datalist id="qc-session-tags"><option v-for="v in data?.session_tags" :key="v" :value="v"></option></datalist>
   <label>{{t('质检结果','Result')}}<select class="field" v-model="filters.result">
    <option value="">{{t('全部结果','All results')}}</option><option v-for="(name,key) in outcomes" :key="key" :value="key">{{name}}</option>
   </select></label>
   <label>{{t('复查状态','Review status')}}<select class="field" v-model="filters.status">
    <option value="">{{t('全部状态','All statuses')}}</option><option v-for="(name,key) in statuses" :key="key" :value="key">{{name}}</option>
   </select></label>
   <label v-if="owner">{{t('客服','Agent')}}<select class="field" v-model="filters.agent">
    <option value="">{{t('全部客服','All agents')}}</option>
    <option v-if="filters.agent&&!data?.agents.some(a=>a.assignee_id===filters.agent)" :value="filters.agent">{{filters.agent.slice(0,6)}}</option>
    <option v-for="a in data?.agents" :key="a.assignee_id" :value="a.assignee_id">{{a.agent}} · {{a.assignee_id.slice(0,6)}}</option>
   </select></label>
   <label>{{t('人工质检标签','Manual label')}}<input class="field" v-model.trim="filters.tag" list="quality-tags" maxlength="32"></label>
   <label>{{t('复查人','Reviewer')}}<select class="field" v-model="filters.reviewer">
    <option value="">{{t('全部复查人','All reviewers')}}</option>
    <option v-if="filters.reviewer&&!data?.reviewers.some(r=>r.reviewer_id===filters.reviewer)" :value="filters.reviewer">{{filters.reviewer.slice(0,6)}}</option>
    <option v-for="r in data?.reviewers" :key="r.reviewer_id" :value="r.reviewer_id">{{r.reviewer}} · {{r.reviewer_id.slice(0,6)}}</option>
   </select></label>
   <label>{{t('今日复查','Reviewed today')}}<input type="checkbox" true-value="1" false-value="" v-model="filters.today"></label>
   <datalist id="quality-tags"><option v-for="v in data?.tags" :key="v" :value="v"></option></datalist>
   <label>{{t('客户、会话或接待段 ID','Customer, chat or session ID')}}<input type="search" class="field" v-model.trim="filters.q" maxlength="120"></label>
   <button class="btn primary" :disabled="loading">{{t('查询','Search')}}</button>
   <button class="btn" type="button" @click="reset">{{t('重置','Reset')}}</button>
  </form>
  <p v-if="error" class="error" role="alert">{{error}}</p>
  <p v-if="loading&&!summary" role="status">{{t('读取中…','Loading…')}}</p>
  <template v-if="summary">
   <div v-if="owner&&managing" class="entry">
    <form class="filters" @submit.prevent="changeLabel()">
     <label>{{t('新增人工标签','New manual label')}}<input class="field" required maxlength="32" v-model.trim="newLabel"></label>
     <button class="btn" :disabled="busy">{{t('添加','Add')}}</button>
    </form>
    <p class="error" v-if="labelIssue">{{labelIssue}}</p>
    <div class="filters"><button class="btn" :disabled="busy" v-for="v in data.catalog" :key="v.name" @click="changeLabel(v)">{{v.name}} · {{v.enabled?t('停用','Disable'):t('启用','Enable')}}</button></div>
   </div>
   <p class="meta">{{applied.today?t('今日复查','Reviewed today'):data.from+' — '+data.to}} · {{t('统计截至','As of')}} {{when(data.as_of)}}</p>
   <div class="metrics">
    <div><small>{{t('可质检接待段','Eligible sessions')}}</small><b>{{summary.sessions}}</b></div>
    <div><small>{{t('评分样本','Scored sessions')}}</small><b>{{summary.scored}}</b></div>
    <div><small>{{t('内部平均分','Internal mean')}}</small><b>{{avg(summary.average)}} / 100</b></div>
    <div><small>{{t('待复核申诉','Disputed')}}</small><b>{{summary.disputed}}</b></div>
    <div><small>{{t('已复核','Reviewed')}}</small><b>{{summary.reviewed}}</b></div>
    <div><small>{{t('通过率','Pass rate')}}</small><b>{{rate(summary)}}</b></div>
   </div>
   <template v-if="report">
    <div class="split">
     <div class="entry">
      <h3>{{t('质检结果分布','Result distribution')}}</h3>
      <p>{{outcomes.pass}} {{summary.passed}} · {{outcomes.fail}} {{summary.failed}} · {{outcomes.pending}} {{summary.sessions-summary.scored}}</p>
      <p>{{t('人工已检','Manually scored')}} {{summary.scored}} · {{t('人工未检','Not manually scored')}} {{summary.sessions-summary.scored}}</p>
      <p class="meta">{{t('AI 质检状态、完成数和问题摘要暂无可核验记录。','AI review status, completion counts and issue summaries are unavailable.')}}</p>
      <h3>{{t('人工标签命中统计','Manual label counts')}}</h3>
      <button class="btn" v-for="item in data.hits" :key="item.tag" @click="filters.tag=item.tag;apply()">{{item.tag}} · {{item.hits}}</button>
      <small v-if="!data.hits.length">{{t('暂无标签','No labels')}}</small>
     </div>
     <div class="entry" v-if="!applied.today">
      <h3>{{t('区间末 7 日质检趋势','Last 7 days of range')}}</h3>
      <div class="trend" v-for="d in data.trend" :key="d.day">
       <small>{{d.day}}</small><progress :max="d.sessions||1" :value="d.scored"></progress>
       <small>{{d.scored}} / {{d.sessions}} · {{outcomes.pass}} {{d.passed}}</small>
      </div>
     </div>
    </div>
    <header><h3>{{t('客服汇总','By agent')}}</h3><button class="btn" v-if="owner" :disabled="!data.report.length" @click="exportReport">{{t('导出汇总 CSV','Export summary CSV')}}</button></header>
    <p class="meta">{{t('每段取最新评分，未评分不计平均分，申诉期间保留原分。访客星级单独计算。点击客服名查看样本。','Each session contributes its latest score. Disputed scores stand until review. Unscored sessions are excluded. Visitor ratings are separate. Select an agent to inspect samples.')}}</p>
    <div class="scroll">
     <table>
      <thead><tr>
       <th>{{t('客服','Agent')}}</th><th>{{t('接待段','Sessions')}}</th><th>{{t('评分样本','Scored')}}</th>
       <th>{{outcomes.pass}}</th><th>{{outcomes.fail}}</th><th>{{t('通过率','Pass rate')}}</th><th>{{t('平均分','Mean score')}}</th><th>{{t('待复核申诉','Disputed')}}</th><th>{{t('已复核','Reviewed')}}</th>
       <th>{{t('访客评价数','Visitor ratings')}}</th><th>{{t('访客平均星级','Visitor mean')}}</th>
      </tr></thead>
      <tbody><tr v-for="r in data.report" :key="r.assignee_id">
       <td><button class="blue" @click="focusAgent(r.assignee_id)">{{r.agent}} · {{r.assignee_id.slice(0,6)}}</button></td>
       <td>{{r.sessions}}</td><td>{{r.scored}}</td><td>{{r.passed}}</td><td>{{r.failed}}</td><td>{{rate(r)}}</td><td>{{avg(r.average)}}</td><td>{{r.disputed}}</td><td>{{r.reviewed}}</td>
       <td>{{r.ratings}}</td><td>{{avg(r.visitor_average)}} / 5</td>
      </tr></tbody>
     </table>
    </div>
   </template>
   <header><h3>{{t('接待段明细','Session details')}} · {{summary.sessions}}</h3><button v-if="applied.agent" class="btn" @click="focusAgent('')">{{t('取消客服筛选','Clear agent filter')}}</button></header>
   <div class="scroll">
    <table>
     <thead><tr><th>{{t('会话 ID','Conversation ID')}}</th><th>{{t('客户','Customer')}}</th><th>{{t('段序号','Session no.')}}</th><th>{{t('归属客服','Agent')}}</th>
      <th>{{t('项目','Project')}}</th><th>{{t('关闭时间','Closed')}}</th><th>{{t('消息数','Messages')}}</th><th>{{t('AI 问题摘要','AI issue summary')}}</th>
      <th>{{t('人工标签','Manual labels')}}</th><th>{{t('质检结果','Result')}}</th><th>{{t('内部评分','Internal score')}}</th><th>{{t('访客星级','Visitor stars')}}</th>
      <th>{{t('复查状态','Review status')}}</th><th>{{t('复查人','Reviewer')}}</th><th>{{t('操作','Action')}}</th></tr></thead>
     <tbody><tr v-for="r in data.items" :key="r.id">
      <td><button class="blue" :title="r.conversation_id" @click="inspect(r.id)">{{r.conversation_id.slice(0,9)}}</button></td>
      <td>{{r.customer}}</td><td :title="r.id">{{r.ordinal}}</td><td>{{r.agent}}</td><td>{{state.project.name}}</td><td>{{when(r.closed_at)}}</td><td>{{r.messages}}</td>
      <td>{{t('暂无数据','Unavailable')}}</td><td>{{r.labels.join(' · ')||'—'}}</td><td>{{outcomes[r.result||'pending']}}</td><td>{{r.score??'—'}}</td>
      <td>{{r.visitor_rating??'—'}}</td><td>{{statuses[r.status]}}</td><td>{{r.reviewer||'—'}}</td>
      <td><button class="blue" @click="inspect(r.id)">{{t('查看质检','Open review')}}</button></td>
     </tr></tbody>
    </table>
   </div>
   <p v-if="!summary.sessions" class="meta">{{t('暂无匹配的已结束接待段','No matching closed sessions')}}</p>
   <footer v-if="summary.sessions>25"><button class="btn" :disabled="page<=1" @click="page--;load()">{{t('上一页','Previous')}}</button>
    {{page}} / {{Math.ceil(summary.sessions/25)}}<button class="btn" :disabled="page*25>=summary.sessions" @click="page++;load()">{{t('下一页','Next')}}</button>
   </footer>
  </template>
  <div v-if="detail" class="mask" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
   <article role="dialog" aria-modal="true" aria-labelledby="quality-heading">
    <header>
     <h3 id="quality-heading">{{detail.customer}} · {{detail.agent}}</h3>
     <button class="btn" :disabled="busy" @click="close">{{t('关闭','Close')}}</button>
    </header>
    <p class="meta">{{detail.id}} · {{when(detail.started_at)}} — {{when(detail.closed_at)}}</p>
    <p>{{t('访客星级','Visitor rating')}} {{detail.visitor_rating??'—'}} / 5 · {{detail.feedback||t('无反馈','No feedback')}}</p>
    <div class="split">
     <div>
      <h3>{{t('聊天证据','Transcript')}}</h3>
      <div class="transcript">
       <div class="entry" v-for="m in detail.messages" :key="m.id" :class="{selected:m.id===evidence,private:m.kind==='note'}">
        <small>{{when(m.created_at)}} · {{m.author}} {{m.automated?t('自动化','Automation'):m.kind==='note'?t('内部备注','Private note'):''}}</small>
        <p>{{messageText(m)}}</p>
        <button v-if="action&&['incoming','outgoing'].includes(m.kind)" class="blue" :disabled="busy" @click="evidence=m.id">{{evidence===m.id?t('已选为证据','Selected'):t('选为证据','Use as evidence')}}</button>
       </div>
      </div>
     </div>
     <div>
      <h3>{{t('质检记录','Review history')}}</h3>
      <p v-if="!last" class="meta">{{t('尚未评分','Not scored yet')}}</p>
      <div class="entry" v-for="e in detail.history" :key="e.version">
       <strong>{{statuses[e.action]}} · {{outcomes[e.result]}} · {{e.score}} / 100</strong>
       <p><small>{{e.actor}} · {{when(e.created_at)}}</small></p>
       <p>{{e.labels.join(' · ')}}</p><p>{{e.reason}}</p>
       <blockquote>{{detail.messages.find(m=>m.id===e.evidence_id)?.body}}</blockquote>
      </div>
      <form v-if="action" @submit.prevent="submit">
       <select class="field" :value="action" @change="prepare($event.target.value)" v-if="actions.length>1" :disabled="busy">
        <option v-for="a in actions" :key="a" :value="a">{{verbs[a]}}</option>
       </select>
       <template v-if="action!=='dispute'">
        <label>{{t('质检结果','Result')}}<select class="field" required v-model="outcome">
         <option value="" disabled>{{t('请选择','Choose')}}</option><option value="pass">{{outcomes.pass}}</option><option value="fail">{{outcomes.fail}}</option>
        </select></label>
        <label>{{t('内部评分（0 至 100）','Internal score (0 to 100)')}}<input required class="field" type="number" min="0" max="100" step="1" v-model.number="score"></label>
        <label>{{t('人工标签（逗号分隔）','Manual labels (comma-separated)')}}<input class="field" v-model="labels" maxlength="660"></label>
        <div><button type="button" class="btn" v-for="v in data?.catalog.filter(v=>v.enabled)" :key="v.name" @click="addLabel(v.name)">+ {{v.name}}</button></div>
       </template>
       <label>{{verbs[action]}} · {{t('理由','Reason')}}<textarea required class="field" v-model="reason" maxlength="2000"></textarea></label>
       <small>{{t('消息证据','Evidence')}}</small>
       <blockquote>{{selected?.body||t('请从聊天记录选择一条公开消息。','Choose a public message from the transcript.')}}</blockquote>
       <p class="error" v-if="issue" role="alert">{{issue}}</p>
       <button v-if="conflict" type="button" class="btn" @click="inspect(detail.id)">{{t('重新读取','Reload')}}</button>
       <button v-else class="btn primary" :disabled="busy||!selected||!reason.trim()">{{t('提交','Submit')}} {{verbs[action]}}</button>
      </form>
     </div>
    </div>
   </article>
  </div>
 </section>
</template>
<style scoped>
.quality{display:grid;grid-template-columns:minmax(0,1fr);gap:14px;font-size:14px;color:#253650}
header,footer,.filters{display:flex;align-items:center;gap:12px;flex-wrap:wrap}
header{justify-content:space-between}footer{justify-content:flex-end}
h2,h3,p{margin:0}h2{font-size:19px}h3{font-size:16px}
.filters{align-items:flex-end}.filters label{max-width:205px}
label{display:grid;gap:5px;font-size:13px;color:#53657b;min-width:0}
.field{min-width:0;max-width:100%}
.metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(145px,1fr));gap:10px}
.metrics div{border:1px solid #e1e9f5;border-radius:10px;padding:14px;background:#f7faff}
.metrics b{display:block;margin-top:8px;font-size:20px}
.meta,small{font-size:13px;line-height:1.6;color:#607089}
.scroll{overflow:auto;border:1px solid #e8edf4;border-radius:10px;max-height:54vh}
.trend{display:flex;gap:8px;align-items:center;margin-top:5px}.trend progress{flex:1;min-width:24px;width:100%;accent-color:#2460dc}
.scroll td:last-child:has(button){position:sticky;right:0;background:white}
table{min-width:100%;font-size:13px;border-spacing:0}
td,th{padding:12px;white-space:nowrap;text-align:left;border-bottom:1px solid #eef2f7}
th{position:sticky;top:0;background:#f6f8fc}.blue{color:#245bc4}.error{color:#b52c45}
.mask{position:fixed;inset:0;background:#0f172a66;display:grid;place-items:center;z-index:80;padding:14px}
article{width:min(100%,990px);min-width:0;max-height:92dvh;overflow:auto;padding:20px;border-radius:14px;background:white;overflow-wrap:anywhere}
article header{position:sticky;top:-20px;background:white;padding:8px 0;z-index:1}
.split{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:20px;margin-top:16px}
.transcript{max-height:65dvh;overflow:auto}
.entry{padding:10px;margin:9px 0;border:1px solid #e3ebf8;border-radius:10px}
.entry p,blockquote{white-space:pre-wrap;margin:5px 0}
.private{background:#fff7e1}.selected{background:#ecf4ff;border-color:#70a7ff}
blockquote{color:#53657b;padding:7px 10px;border-left:3px solid #a5bde9;background:#f6f8fc;max-height:125px;overflow:auto}
.split form{display:grid;gap:10px;margin-top:14px}
textarea.field{height:84px;padding:10px;resize:vertical}
@media(max-width:720px){.split{grid-template-columns:minmax(0,1fr)}.transcript{max-height:32dvh}.filters label{flex:1 1 125px;max-width:100%}.metrics{grid-template-columns:repeat(2,minmax(0,1fr))}article{padding:14px}}
</style>
