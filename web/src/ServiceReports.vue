<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,formatTime} from './client'
import {saveCsv} from './chatCommon'

const owner=computed(()=>state.project?.role==='owner')
const overview=computed(()=>state.route==='/reports/service-overview')
const workload=computed(()=>state.route==='/reports/agent-workload')
const efficiency=computed(()=>state.route==='/reports/member-efficiency')
const title=computed(()=>overview.value?t('服务概览','Service overview'):workload.value?t('客服工作量','Agent workload'):t('成员效率','Member efficiency'))
const data=ref(null),loading=ref(false),error=ref('')
const period=ref('7'),from=ref(''),to=ref(''),channel=ref(''),member=ref(''),dimension=ref('member')
const shift=ref(false),start=ref('09:00'),end=ref('18:00')
const sortKey=ref(''),descending=ref(true),order=ref([]),hidden=ref([])
const hourlyMetric=ref('sessions')
let seq=0
async function refresh(){
 const id=++seq
 if(!owner.value){data.value=null;loading.value=false;return}
 const query=new URLSearchParams({mode:workload.value?'workload':overview.value?'overview':'service',channel:channel.value})
 if(period.value==='custom'){
  query.set('from',from.value)
  query.set('to',to.value)
 }else query.set('days',period.value)
 if(shift.value){
  query.set('shift_start',start.value)
  query.set('shift_end',end.value)
 }
 error.value='';loading.value=true
 try{
  const result=await projectApi('/reports/service?'+query)
  if(seq!==id)return
  data.value=result
  if(period.value!=='custom'){from.value=result.dates[0];to.value=result.dates.at(-1)}
 }catch(e){
  if(seq!==id)return
  data.value=null
  error.value=e.status===400?t('请检查日期和班次，日期范围不能超过 366 天。','Check dates and shift times. Select up to 366 days.'):t('报表读取失败，请重试。','Unable to load report. Try again.')
 }finally{if(seq===id)loading.value=false}
}
watch([()=>state.route,()=>state.project?.id,owner],()=>{
 member.value='';data.value=null;sortKey.value='';order.value=[];hidden.value=[]
 hourlyMetric.value='sessions'
 dimension.value=overview.value?'day':'member'
 refresh()
},{immediate:true})
watch([period,from,to,shift,start,end,channel,()=>state.project?.timezone],(values,previous)=>{
 if(period.value!=='custom'&&values.every((v,i)=>i===1||i===2||v===previous[i]))return
 data.value=null;refresh()
})
watch(()=>state.version,()=>refresh())
onBeforeUnmount(()=>seq++)
const team=computed(()=>data.value?.rows.filter(r=>r.member&&!r.day)||[])
const total=computed(()=>data.value?.rows.find(r=>!r.day&&(r.member||'')===member.value)||{})
const byMember=computed(()=>dimension.value!=='day')
const showScore=computed(()=>efficiency.value&&(byMember.value||!!member.value))
const today=computed(()=>data.value?.today)
const peak=computed(()=>Math.max(1,...(today.value?.hours||[])))
const hours=Array.from({length:24},(_,hour)=>String(hour).padStart(2,'0')+':00')
const hourlyLabel=computed(()=>hourlyMetric.value==='sessions'?t('会话数','Sessions'):t('消息数','Messages'))
const hourlyRows=computed(()=>team.value.filter(r=>!member.value||r.member===member.value).map(r=>{
 const cells=Array(24).fill(0)
 for(const cell of r.hours||[])cells[cell.hour]=cell[hourlyMetric.value]
 return {member:r.member,label:name(r),cells}
}))
const hourPeak=computed(()=>hourlyRows.value.reduce((n,r)=>Math.max(n,...r.cells),1))
function downloadHours(){
 saveCsv('agent-workload-'+hourlyMetric.value+'-'+data.value.dates[0]+'-'+data.value.dates.at(-1),
  [[t('客服','Agent')+' / '+hourlyLabel.value,...hours],...hourlyRows.value.map(r=>[r.label,...r.cells])])
}
const fields=computed(()=>{
 const list=[]
 if(showScore.value)list.push(['score_rank',t('综合排名','Overall rank')],['score',t('综合分','Score')])
 list.push(['sessions',workload.value?t('活跃接待段','Active sessions'):efficiency.value?t('接待量','Sessions'):t('接待段','Sessions')])
 if(efficiency.value)list.push(['return_rate',t('回聊率','Customer return rate')])
 if(!workload.value)list.push(['closure',t('关闭率','Closure rate')],['avg_first',t('平均首响','Avg. first reply')])
 if(efficiency.value)list.push(['visitor_returns',t('客户主动重开','Customer reopens')])
 if(showScore.value)list.push(
  ['volume_rank',t('接待量排名','Volume rank')],['volume_score',t('接待量得分','Volume points')],
  ['return_rank',t('回聊率排名','Return rank')],['return_score',t('回聊率得分','Return points')],
  ['closure_rank',t('关闭率排名','Closure rank')],['closure_score',t('关闭率得分','Closure points')],
  ['speed_rank',t('首响排名','Speed rank')],['speed_score',t('响应速度得分','Speed points')],
  ['team_size',t('参评人数','Ranked agents')],['speed_size',t('首响参评人数','Agents with first replies')])
 list.push(
  ['contacts',t('去重客户','Customers')],
  ['outgoing',t('人工消息','Human messages')],
  ['replied',t('人工回复段','Replied sessions')],
  ['transfer_in',t('转入','Transfers in')],['transfer_out',t('转出','Transfers out')],
  ['closed',t('关闭段','Closed')])
 if(!byMember.value&&!member.value)list.push(['incoming',t('客户消息','Incoming')],['automated',t('自动回复','Automated replies')])
 if(!workload.value)list.push(
  ['new_contacts',t('新客户','New customers')],['repeat_sessions',t('再次接待段','Repeat sessions')],
  ['reply_rate',t('人工回复率','Reply rate')],['first_samples',t('首响样本','First replies')],
  ['median_first',t('首响中位数','Median first reply')],['p90_first',t('首响 P90','P90 first reply')],
  ['max_first',t('最长首响','Max. first reply')],['avg_duration',t('平均处理时长','Avg. duration')],
  ['median_duration',t('处理中位数','Median duration')],['p90_duration',t('处理 P90','P90 duration')],
  ['max_duration',t('最长处理时长','Max. duration')],['ratings',t('评价数','Ratings')],['rating',t('平均评分','Avg. rating')])
 return list
})
const ordered=computed(()=>[...fields.value].sort(([a],[b])=>{
 const pos=key=>order.value.includes(key)?order.value.indexOf(key):100
 return pos(a)-pos(b)
}))
const columns=computed(()=>ordered.value.filter(([k])=>!hidden.value.includes(k)))
function move(index,direction){
 const next=ordered.value.map(([k])=>k)
 next.splice(index+direction,0,...next.splice(index,1))
 order.value=next
}
function toggle(key){
 if(hidden.value.includes(key))hidden.value=hidden.value.filter(k=>k!==key)
 else if(columns.value.length>1)hidden.value.push(key)
}
function value(r,k){
 if(k==='reply_rate')return r.sessions?r.replied/r.sessions*100:null
 if(k.endsWith('_first')||k.endsWith('_duration')||k==='rating'||k==='closure'||k==='return_rate'||k.endsWith('score')||k.endsWith('_rank')||k.endsWith('_size'))return r[k]??null
 return r[k]??0
}
function display(r,k){
 const n=value(r,k)
 if(n==null)return '—'
 if(k==='closure'||k==='reply_rate'||k==='return_rate')return n.toFixed(2)+'%'
 if(k.endsWith('_first')||k.endsWith('_duration'))return n.toFixed(1)+' s'
 return k==='rating'||k.endsWith('score')?n.toFixed(2):n
}
const metrics=computed(()=>{
 let keys=['sessions','contacts','outgoing','closure','avg_first','median_duration']
 if(workload.value)keys=['sessions','contacts','outgoing','closed','transfer_in','transfer_out']
 if(efficiency.value)keys=['sessions','return_rate','closure','avg_first',...(member.value?['score','score_rank']:['visitor_returns','first_samples'])]
 return fields.value.filter(([k])=>keys.includes(k))
})
const rows=computed(()=>{
 if(!data.value)return []
 const {rows,dates}=data.value
 let list=[]
 if(dimension.value==='day'){
  const daily=new Map(rows.filter(r=>r.day&&(r.member||'')===member.value).map(r=>[r.day,r]))
  list=dates.map(day=>daily.get(day)||{day})
 }else list=rows.filter(r=>r.member&&(!member.value||r.member===member.value)&&Boolean(r.day)===(dimension.value==='both'))
 if(columns.value.some(([k])=>k===sortKey.value))list.sort((a,b)=>{
  const x=value(a,sortKey.value),y=value(b,sortKey.value)
  if(x==null||y==null)return Number(x==null)-Number(y==null)
  return descending.value?y-x:x-y
 })
 return list
})
function sort(key){
 descending.value=sortKey.value===key?!descending.value:true
 sortKey.value=key
}
function name(row){return row.name+' · '+row.member.slice(0,6)}
const heading=computed(()=>dimension.value==='day'?t('日期','Date'):dimension.value==='both'?t('日期 / 客服','Day / Agent'):t('客服','Agent'))
function label(row){return byMember.value?[row.day,name(row)].filter(Boolean).join(' · '):row.day}
function download(){
 const head=[heading.value,...columns.value.map(([,v])=>v)]
 const body=rows.value.map(r=>[label(r),...columns.value.map(([k])=>display(r,k))])
 saveCsv(state.route.split('/').at(-1)+'-'+data.value.dates[0]+'-'+data.value.dates.at(-1),[head,...body])
}
</script>
<template>
 <section class="service">
  <header><h2>{{title}}</h2><small>{{state.project?.timezone}}</small></header>
  <p class="panel" v-if="!owner">{{t('仅项目管理员可查看服务报表。','Only project owners can access service reports.')}}</p>
  <template v-else>
   <div v-if="overview&&today" class="panel live">
    <header>
     <h3>{{t('今日数据','Today')}} <small>{{today.day}} · {{t('全项目，不受下方筛选影响','Whole project, independent of filters')}}</small></h3>
     <button class="btn" :disabled="loading" @click="refresh"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
    </header>
    <div class="metrics">
     <div><small>{{t('新会话数','New sessions')}}</small><strong>{{today.new_sessions}}</strong></div>
     <div><small>{{t('处理中会话数','Conversations in progress')}}</small><strong>{{today.in_progress}}</strong></div>
     <div><small>{{t('在线成员数','Online members')}}</small><strong>{{today.online_members}}</strong></div>
    </div>
    <h3>{{t('会话量趋势','Session trend')}} <small>{{t('按小时','Hourly')}} · {{data.timezone}}</small></h3>
    <div class="scroll">
     <div class="trend">
      <div v-for="(n,h) in today.hours" :key="h" :title="hours[h]+' · '+n">
       <span>{{n}}</span><i :style="{height:(n?Math.max(3,n/peak*88):0)+'px'}"></i><small>{{hours[h].slice(0,2)}}</small>
      </div>
     </div>
    </div>
    <small>{{t('新会话按今天开始的接待段统计，含重开。处理中为当前已接入的会话。','New sessions include reopens today. In progress counts currently assigned open conversations.')}}</small>
   </div>
   <div class="panel filters">
    <label>{{t('日期范围','Date range')}}<select class="field" v-model="period">
     <option value="1">{{t('今天','Today')}}</option><option value="7">{{t('近 7 天','Last 7 days')}}</option>
     <option value="30">{{t('近 30 天','Last 30 days')}}</option><option value="custom">{{t('自定义','Custom')}}</option>
    </select></label>
    <template v-if="period==='custom'">
     <label>{{t('开始日期','From')}}<input class="field" type="date" v-model="from"></label>
     <label>{{t('结束日期','Through')}}<input class="field" type="date" v-model="to"></label>
    </template>
    <label>{{t('渠道','Channel')}}<select class="field" v-model="channel"><option value="">{{t('全部渠道','All channels')}}</option><option value="widget">{{t('网站插件','Website widget')}}</option></select></label>
    <label>{{t('客服','Agent')}}<select class="field" v-model="member">
     <option value="">{{t('全部客服','All agents')}}</option>
     <option v-if="member&&!team.some(r=>r.member===member)" :value="member">{{member.slice(0,6)}} · {{loading?t('读取中','Loading'):t('暂无记录','No activity')}}</option>
     <option v-for="r in team" :key="r.member" :value="r.member">{{name(r)}}</option>
    </select></label>
    <label>{{t('班次','Shift')}}<select class="field" v-model="shift"><option :value="false">{{t('全天','All day')}}</option><option :value="true">{{t('自定义','Custom')}}</option></select></label>
    <template v-if="shift">
     <label>{{t('上班','Starts')}}<input class="field" type="time" v-model="start"></label>
     <label>{{t('下班','Ends')}}<input class="field" type="time" v-model="end"></label>
    </template>
    <button class="btn primary" :disabled="loading" @click="refresh"><i class="ri-refresh-line"></i>{{t('重新计算','Recalculate')}}</button>
   </div>
   <p v-if="error" role="alert" class="error">{{error}}</p>
   <p v-else-if="!data" role="status">{{t('读取中…','Loading…')}}</p>
   <template v-else>
    <p class="meta">{{data.dates[0]}} — {{data.dates.at(-1)}} · {{t('统计截至','As of')}} {{formatTime(data.as_of)}} · {{data.timezone}}</p>
    <div class="metrics">
     <div class="panel" v-for="[k,v] in metrics" :key="k"><small>{{v}}</small><strong>{{display(total,k)}}</strong></div>
    </div>
    <div v-if="workload" class="panel hourly">
     <header>
      <h3>{{t('客服 × 小时','Agent by hour')}}</h3>
      <div class="switch">
       <button class="btn" :aria-pressed="hourlyMetric==='sessions'" @click="hourlyMetric='sessions'">{{t('会话数','Sessions')}}</button>
       <button class="btn" :aria-pressed="hourlyMetric==='outgoing'" @click="hourlyMetric='outgoing'">{{t('消息数','Messages')}}</button>
       <button class="btn" :disabled="!hourlyRows.length" @click="downloadHours"><i class="ri-download-line"></i>{{t('导出小时表','Export hours')}}</button>
      </div>
     </header>
     <p class="meta">{{t('按项目当地小时汇总。会话数按每人每自然日每小时去重，消息数仅计本人发送的人工消息。','Grouped by project-local hour. Sessions count once per agent, date and hour. Messages include only human replies sent by the agent.')}}</p>
     <div class="scroll" v-if="hourlyRows.length">
      <table>
       <thead><tr><th>{{hourlyLabel}}</th><th v-for="hour in hours" :key="hour" scope="col">{{hour.slice(0,2)}}</th></tr></thead>
       <tbody>
        <tr v-for="r in hourlyRows" :key="r.member">
         <th scope="row" :title="r.label">{{r.label}}</th>
         <td v-for="(n,h) in r.cells" :key="h" :title="r.label+' · '+hours[h]+' · '+n"
          :style="n?{backgroundColor:'rgba(42,104,219,'+(0.09+0.36*n/hourPeak)+')'}:{}">{{n}}</td>
        </tr>
       </tbody>
      </table>
     </div>
     <p v-else class="meta">{{t('所选范围暂无客服工作量','No agent activity in this range')}}</p>
    </div>
    <div v-if="efficiency" class="panel rules">
     <strong>{{t('综合分计算','How scores work')}}</strong>
     <p>{{t('接待量 30% + 回聊率 25% + 关闭率 25% + 响应速度 20%。回聊率 = 客户主动重开的接待段数 ÷ 本人参与接待段数。客服手动重开不计回聊。同一接待段多次转接，每人只计一次。','Volume 30% + customer return rate 25% + closure rate 25% + response speed 20%. Return rate is customer-reopened sessions divided by sessions handled. Staff reopens do not count. Each agent counts a session once across transfers.')}}</p>
     <p>{{t('各项按同期有接待的成员排名，平均首响越短越好，其余越高越好。单项分 = 100 × (参评人数 − 名次) ÷ (参评人数 − 1)。并列取靠前名次，只有一人参评时得 100 分。无首响者不参加速度排名，速度得 0 分。无接待者无综合分。','Rank active agents in the same period. Shorter average first reply wins for speed. Higher values win otherwise. Points = 100 × (agents − rank) ÷ (agents − 1). Ties share the best rank. A sole participant gets 100. Missing first replies receive 0 speed points and no speed rank. No sessions means no score.')}}</p>
     <p>{{t('按日期和客服查看时每天单独排名。筛选客服保留团队名次。项目汇总不计分。','Daily agent rows rank each day separately. Filtering by agent preserves team ranks. Project totals are unscored.')}}</p>
    </div>
    <div class="panel">
     <header>
      <select v-model="dimension" class="field" :aria-label="t('维度','Group by')">
       <option value="day">{{t('按日期','By day')}}</option><option value="member">{{t('按客服','By agent')}}</option><option value="both">{{t('按日期和客服','By day and agent')}}</option>
      </select>
      <button class="btn" :disabled="!rows.length||!total.sessions" @click="download"><i class="ri-download-line"></i>{{t('导出 CSV','Export CSV')}}</button>
     </header>
     <details>
      <summary>{{t('自定义列与顺序','Choose and arrange columns')}}</summary>
      <div class="arrange">
       <div v-for="([k,v],i) in ordered" :key="k">
        <label><input type="checkbox" :checked="!hidden.includes(k)" @change="toggle(k)" :disabled="columns.length===1&&!hidden.includes(k)">{{v}}</label>
        <button :disabled="!i" :aria-label="t('左移','Move left')+v" @click="move(i,-1)">←</button>
        <button :disabled="i===ordered.length-1" :aria-label="t('右移','Move right')+v" @click="move(i,1)">→</button>
       </div>
      </div>
     </details>
     <div class="scroll">
      <table>
       <thead><tr><th>{{heading}}</th><th v-for="[k,v] in columns" :key="k"><button @click="sort(k)">{{v}} {{sortKey===k?(descending?'↓':'↑'):'↕'}}</button></th></tr></thead>
       <tbody><tr v-for="r in rows" :key="(r.member||'')+(r.day||'')">
        <th :title="r.member">{{label(r)}}</th><td v-for="[k] in columns" :key="k">{{display(r,k)}}</td>
       </tr></tbody>
      </table>
     </div>
     <p v-if="!rows.length||!total.sessions" class="meta">{{t('所选范围暂无数据','No activity in this range')}}</p>
    </div>
    <div class="panel rules">
     <strong>{{t('统计口径','How to read this report')}}</strong>
     <p>{{workload?t('按事件发生时间统计。接待段在每个分组中去重，跨日或转接后分组之和可能超过总计。','Events use their actual dates. A session may appear on multiple days or under several agents.'):t('按接待开始日筛选，含该段截至查询时的全部记录。回复率和关闭率均以接待段数为分母。首响归第一位人工回复者，关闭及评分归最终负责人。','Grouped by start day, including subsequent activity through query time. Rates use participating sessions. First reply goes to its sender, closure and ratings to the final assignee.')}}</p>
     <p>{{t('一次转接分别计入转出和转入，关闭后回聊另开一段。备注不计消息，自动回复单列。跨夜班次按上班日统计。','Transfers count once in each direction. Reopening starts a new session. Notes are excluded and automation is separate. Overnight shifts use the start date.')}}</p>
    </div>
   </template>
  </template>
 </section>
</template>
<style scoped>
.service{color:#253650;font-size:14px;display:grid;gap:14px;grid-template-columns:minmax(0,1fr)}
header,.filters{display:flex;align-items:center;gap:12px;flex-wrap:wrap}
header{justify-content:space-between}
h2,p{margin:0}h2{font-size:19px}
h3{margin:0;font-size:15px}h3 small{font-weight:400;margin-left:6px}
.panel{background:white;padding:16px;border-radius:12px;border:1px solid #e8edf4;min-width:0}
.filters{align-items:flex-end}
.filters label{display:grid;gap:6px;font-size:12px;color:#53657b;min-width:0;max-width:100%}
.field{min-width:0;max-width:235px}
small,.meta,.rules{font-size:13px;color:#607089}
.metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(145px,1fr));gap:10px}
.metrics strong{display:block;font-size:22px;margin-top:10px}
.live,.hourly{display:grid;grid-template-columns:minmax(0,1fr);gap:14px}
.live .metrics div{background:#f5f8fc;border-radius:8px;padding:12px}
.trend{display:flex;min-width:590px;gap:5px}
.trend div{display:flex;flex:1;min-width:0;align-items:center;justify-content:end;flex-direction:column;gap:5px;font-size:12px;font-variant-numeric:tabular-nums}
.trend i{display:block;width:78%;max-width:32px;border-radius:4px 4px 0 0;background:#417be2}
.switch{display:flex;gap:6px;flex-wrap:wrap}
.switch [aria-pressed=true]{background:#e9f1ff;color:#174baf;border-color:#adc8f3}
.hourly th,.hourly td{padding:10px 7px;text-align:center;min-width:29px}
.hourly th:first-child{text-align:left}
.rules{line-height:1.7}.rules p{margin-top:5px}
.scroll{overflow:auto;max-height:58vh}
table{border-collapse:separate;border-spacing:0;min-width:100%;font-size:13px}
th,td{background:white;padding:13px;text-align:right;white-space:nowrap;border-bottom:1px solid #e8edf4;font-variant-numeric:tabular-nums}
thead th{background:#f6f8fc;position:sticky;top:0;z-index:2}
tr th:first-child{position:sticky;left:0;text-align:left;z-index:1;max-width:230px;overflow:hidden;text-overflow:ellipsis}
thead tr th:first-child{z-index:3}
details{margin:14px 0}summary{color:#245bc4;cursor:pointer;font-size:13px}
.arrange{display:grid;grid-template-columns:repeat(auto-fill,minmax(220px,1fr));gap:10px;margin-top:12px}
.arrange div{display:flex;gap:8px;align-items:center}
.arrange label{flex:1}.arrange button{color:#245bc4}
button:disabled{opacity:.5}.error{color:#b52c45}
@media(max-width:680px){.panel{padding:12px}.metrics{grid-template-columns:repeat(2,minmax(0,1fr))}.filters label{flex:1 1 115px}.field{max-width:100%}tr th:first-child{max-width:125px}}
</style>
