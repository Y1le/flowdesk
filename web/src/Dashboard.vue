<script setup>
import {computed,ref,watch,onBeforeUnmount} from 'vue'
import {projectApi,state,t,failure} from './client'
import {saveCsv} from './chatCommon'

const channel=computed(()=>state.route==='/reports/channel')
const report=ref(),loading=ref(false),from=ref(''),to=ref(''),metric=ref('new_customers'),attribute=ref('country')
const metrics=computed(()=>[
 ['customers',t('总接待客户数','Customers')],
 ['new_customers',t('接待新客','New customers')],
 ['visitor_returns',t('客户回聊','Visitor reopens')],
 ['staff_returns',t('成员回聊','Staff reopens')]
])
const performance=computed(()=>[
 ['sessions',t('会话量','Sessions')],['first_seconds',t('首响均值 (秒)','Avg. first reply (s)')],
 ['response_seconds',t('响应均值 (秒)','Avg. response (s)')],['closure',t('闭环率','Closure rate')],['rating',t('满意度','Rating')]
])
const labels=computed(()=>channel.value?metrics.value:performance.value)
const trendMax=computed(()=>Math.max(1,...(report.value?.days||[]).map(d=>d[metric.value])))
const locations=computed(()=>(report.value?.locations||[]).filter(item=>item.field_key===attribute.value))
const fields=computed(()=>[['country',t('国家','Country')],['language',t('语言','Language')]])
const agentName=row=>row.agent||t('未分配','Unassigned')
const stamp=computed(()=>report.value?report.value.from+' – '+report.value.to+' · '+report.value.timezone:'')
const rate=(num,den)=>den?(100*num/den).toFixed(1)+'%':'—'
function formatted(row,key) {
 if(key==='closure')return rate(row.closed,row.sessions)
 if(key==='rating')return row.rated?row.rating+' / 5':'—'
 return row[key]??'—'
}
let serial=0
async function load(reset=false) {
 const id=++serial
 if(reset){from.value='';to.value='';report.value=null}
 loading.value=true
 try {
  const data=await projectApi('/reports/dashboard'+(from.value?'?from='+from.value+'&to='+to.value:''))
  if(id!==serial)return
  report.value=data
  from.value=data.from;to.value=data.to
 }catch(e){if(id===serial){report.value=null;failure(e)}}finally{if(id===serial)loading.value=false}
}
function download(){
 const r=report.value
 const values=row=>labels.value.map(([key])=>formatted(row,key))
 saveCsv('report-'+r.from+'-'+r.to,[
  [stamp.value,...labels.value.map(([,name])=>name)],
  [t('网站客服','Website chat'),...values(r.total)],
  ...r.agents.map(row=>[agentName(row),...values(row)]),
  [],[t('日期','Date'),...metrics.value.map(([,name])=>name)],
  ...r.days.map(row=>[row.day,...metrics.value.map(([key])=>row[key])])
 ])
}
watch(()=>[state.project.id,state.project.timezone,state.route],()=>load(true),{immediate:true})
onBeforeUnmount(()=>serial++)
</script>
<template>
 <section class="board">
  <form class="hrow" @submit.prevent="load()">
   <input class="field" type="date" required :aria-label="t('开始时间','From')" v-model="from" :max="to">
   <span>–</span>
   <input class="field" type="date" required :aria-label="t('结束时间','To')" v-model="to" :min="from">
   <button class="btn primary" :disabled="loading">{{t('刷新','Refresh')}}</button>
   <button class="btn" v-if="channel" type="button" @click="load()" :disabled="loading">{{t('重算历史数据','Recalculate')}}</button>
   <button class="btn" :disabled="!report||loading" type="button" @click="download">{{t('导出报告','Export')}}</button>
  </form>
  <span class="muted">{{t('数据按会话创建时间归属统计','Grouped by session start')}} · {{stamp}}</span>
  <p v-if="loading" role="status">{{t('计算中…','Calculating…')}}</p>
  <p v-else-if="!report" role="alert">{{t('读取失败，请检查日期范围。','Check the date range and retry.')}}</p>
  <template v-if="report">
   <div v-if="channel" class="stats-grid">
    <button v-for="[key,label] in metrics" :key="key" class="card metric" :class="{picked:metric===key}" @click="metric=key">
     <span>{{label}}</span><b>{{report.total[key]}}</b>
    </button>
   </div>
   <article class="card">
    <h3>{{channel?t('社媒账号统计','Channel accounts'):t('客服效率看板','Service performance')}}</h3>
    <div class="wrap"><table>
     <thead><tr><th>{{t('渠道','Channel')}}</th><th v-for="[key,label] in labels" :key="key">{{label}}</th></tr></thead>
     <tbody><tr><td>{{t('网站客服','Website chat')}} · {{state.project.name}}</td><td v-for="[key] in labels" :key="key">{{formatted(report.total,key)}}</td></tr></tbody>
    </table></div>
   </article>
   <div class="charts">
    <article class="card">
     <h3>{{channel?t('整体趋势','Overall trend'):t('客户增长看板','Customer growth')}}</h3>
     <select class="field" v-model="metric" :aria-label="t('统计指标','Metric')">
      <option v-for="[key,label] in metrics" :key="key" :value="key">{{label}}</option>
     </select>
     <div class="trend">
      <div v-for="d in report.days" :key="d.day" :title="d.day+' · '+d[metric]">
       <b>{{d[metric]}}</b><i :style="{height:Math.round(90*d[metric]/trendMax)+'px'}"></i>
       <small>{{d.day.slice(5)}}</small>
      </div>
     </div>
    </article>
    <article v-if="!channel" class="card">
     <h3>{{t('渠道来源看板','Channel sources')}}</h3>
     <section class="source"><b>{{report.total.sessions}}</b><span>{{t('网站客服','Website chat')}} · {{rate(report.total.sessions,report.total.sessions)}}</span></section>
    </article>
    <article v-if="!channel" class="card">
     <h3>{{t('国家 / 语言看板','Countries and languages')}}</h3>
     <select class="field" v-model="attribute" :aria-label="t('客户字段','Contact field')"><option v-for="[key,name] in fields" :key="key" :value="key">{{name}}</option></select>
     <p v-if="!locations.length" class="muted">{{t('客户资料暂无这一字段的数据','No matching customer field data')}}</p>
     <div v-for="l in locations" :key="l.label" class="ratio">
      <span>{{l.label}}</span><progress :value="l.n" :max="report.total.sessions"></progress><b>{{l.n}}</b>
     </div>
    </article>
    <article v-if="!channel" class="card">
     <h3>{{t('问题类型看板','Issue categories')}}</h3>
     <small class="muted">{{t('按人工会话标签统计，一段可含多个标签。','Manual session labels. A session can have multiple labels.')}}</small>
     <p v-if="!report.topics.length" class="muted">{{t('暂无会话标签','No session labels')}}</p>
     <div class="ratio" v-for="l in report.topics" :key="l.label"><span>{{l.label}}</span><progress :value="l.n" :max="report.total.sessions"></progress><b>{{rate(l.n,report.total.sessions)}}</b></div>
    </article>
   </div>
   <article class="card">
    <h3>{{t('成员分配明细','Agent breakdown')}}</h3>
    <div class="wrap"><table>
     <thead><tr><th>{{t('成员名称','Agent')}}</th><th v-for="[key,label] in labels" :key="key">{{label}}</th></tr></thead>
     <tbody><tr v-for="row in report.agents" :key="row.assignee_id"><td>{{agentName(row)}}</td><td v-for="[key] in labels" :key="key">{{formatted(row,key)}}</td></tr></tbody>
    </table></div>
    <p v-if="!report.agents.length" class="muted">{{t('暂无数据','No data')}}</p>
    <small class="muted">{{t('按接待段的最后负责人分组。客户在各组内独立去重。','Grouped by final assignee. Contacts are deduplicated within each group.')}}</small>
   </article>
  </template>
 </section>
</template>
<style scoped>
.board{display:grid;gap:16px;grid-template-columns:minmax(0,1fr);font-size:13px}
.board .hrow{flex-wrap:wrap}.board .field{width:auto;max-width:100%}.board .card{padding:18px;min-width:0}
.stats-grid,.charts{display:grid;gap:16px;grid-template-columns:repeat(2,minmax(0,1fr))}
.stats-grid{grid-template-columns:repeat(4,minmax(0,1fr))}
.metric{display:grid;gap:12px;text-align:left;border:1px solid #e5eaf3;cursor:pointer;color:#63748b}
.metric b,.source b{font-size:28px;color:#172b48}.metric.picked{border-color:#4382ed}
.source{display:flex;align-items:center;gap:16px;margin:38px 0}
.charts>article:only-child{grid-column:1/-1}
h3{margin:0 0 16px;font-size:15px}
.wrap,.trend{overflow:auto;max-width:100%}
table{border-collapse:collapse;width:100%}td,th{text-align:left;padding:12px;white-space:nowrap;border-bottom:1px solid #edf1f7}th{background:#f6f8fc;color:#60718d;font-weight:500}
.trend{display:flex;gap:8px;align-items:flex-end;margin-top:16px}
.trend div{display:grid;justify-items:center;flex:1;min-width:35px;gap:6px;padding-bottom:8px}
.trend i{background:#4285ed;width:58%;min-height:1px;border-radius:4px 4px 0 0}
.trend small{color:#7787a1}
.ratio{display:grid;grid-template-columns:1fr 2fr auto;align-items:center;gap:10px;margin:12px 0;overflow-wrap:anywhere}
.ratio progress{width:100%;accent-color:#327aea}
@media(max-width:860px){.charts{grid-template-columns:1fr}.stats-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
</style>
