<script setup>
import {computed,ref,watch} from 'vue'
import {state,t,projectApi,formatTime,toast} from './client'
import {saveCsv} from './chatCommon'
const report=ref(null),from=ref(''),to=ref(''),member=ref(''),error=ref(''),loading=ref(false),exporting=ref(false)
const owner=computed(()=>state.project?.role==='owner')
const data=computed(()=>report.value?.data)
const selected=ref('')
const endings=computed(()=>({
 manual:t('手动结束','Manual'),offline:t('下线','Offline'),expiry:t('班次到期','Shift ended'),removed:t('移出项目','Removed'),
 shift_changed:t('排班调整','Roster changed'),active:t('忙碌中','Active')
}))
const detailHeaders=computed(()=>[t('客服','Agent'),t('邮箱','Email'),t('开始时间','Started'),t('结束时间','Ended'),t('时区','Zone'),t('时长','Duration'),t('忙碌原因','Reason'),t('备注','Note'),t('结束方式','Ending')])
const graphs=computed(()=>[
 {title:t('每日忙碌次数','Daily busy periods'),list:data.value.days.map(x=>({key:x.day,label:x.day.slice(5),value:x.count}))},
 {title:t('忙碌开始时段分布','Starts by hour'),list:data.value.hours.map(x=>({key:x.hour,label:String(x.hour).padStart(2,'0'),value:x.count}))}
].map(g=>({...g,max:Math.max(1,...g.list.map(i=>i.value))})))
function duration(v){
 if(v==null)return '—'
 const n=Math.round(v)
 return [Math.floor(n/3600),Math.floor(n/60)%60,n%60].map(x=>String(x).padStart(2,'0')).join(':')
}
function stamp(v,zone){
 if(!v)return '—'
 try{return new Date(v).toLocaleString(t('zh-CN','en-GB'),{timeZone:zone,hourCycle:'h23'})}catch{return new Date(v).toISOString()}
}
function detail(x){
 return [x.name,x.email,stamp(x.started_at,x.zone),stamp(x.ended_at,x.zone),x.zone,duration(x.seconds),x.reason,x.note,endings.value[x.ending]]
}
function ratio(value){return value==null?'—':(100*value).toFixed(1)+'%'}
const base='/reports/busy-stats?'
let seq=0
async function load(page=1){
 const n=++seq
 if(!owner.value)return
 loading.value=true
 error.value=''
 const query=new URLSearchParams({page,member:member.value})
 if(from.value||to.value){query.set('from',from.value);query.set('to',to.value)}
 try{
  const result=await projectApi(base+query)
  if(n!==seq)return
  report.value=result
  from.value=result.from;to.value=result.to;selected.value=query.get('member')
 }catch(e){
  if(n!==seq)return
  report.value=null
  error.value=e.status===400?t('请选择不超过 366 天的有效日期区间。','Choose a date range of up to 366 days.'):t('读取失败，请核对项目权限。','Cannot load statistics. Check project access.')
 }finally{if(n===seq)loading.value=false}
}
const changed=computed(()=>report.value&&(from.value!==report.value.from||to.value!==report.value.to||member.value!==selected.value))
async function download(){
 exporting.value=true
 try{
  const query=new URLSearchParams({from:report.value.from,to:report.value.to,member:selected.value,export:'1'})
  const out=await projectApi(base+query)
  saveCsv('busy-'+out.from+'-'+out.to,[detailHeaders.value,...out.data.items.map(detail)])
 }catch{toast(t('导出失败，请重试','Export failed. Try again.'))}
 finally{exporting.value=false}
}
watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{
 report.value=null;from.value=to.value=member.value=selected.value=''
 load()
},{immediate:true})
</script>
<template>
<section class="busy-report">
 <div class="card">
  <div class="line">
   <h2 class="grow">{{t('客服忙碌统计','Agent busy statistics')}}</h2>
   <small v-if="data">{{report.zone}} · {{t('截至','As of')}} {{formatTime(data.as_of)}}</small>
  </div>
  <p v-if="!owner">{{t('仅项目所有者可查看。','Project owners only.')}}</p>
  <form class="line" v-else @submit.prevent="load()">
   <label>{{t('起始日','From')}} <input type="date" class="field" v-model="from" required :disabled="loading"></label>
   <label>{{t('截止日','To')}} <input type="date" class="field" v-model="to" required :min="from" :disabled="loading"></label>
   <select class="field" v-model="member" :disabled="loading" :aria-label="t('筛选客服','Filter agent')">
    <option value="">{{t('所有客服','All agents')}}</option>
    <option v-for="x in data?.members||[]" :key="x.member_id" :value="x.member_id">{{x.name}} · {{x.email}}</option>
   </select>
   <button class="btn primary" :disabled="loading">{{t('查询','Search')}}</button>
  </form>
  <p v-if="error" role="alert">{{error}}</p>
  <p v-if="loading">{{t('读取中…','Loading…')}}</p>
  <p v-else-if="changed" class="muted">{{t('条件已修改，请查询后查看新结果。','Filters changed. Search to update results.')}}</p>
  <div class="totals" v-if="data">
   <div>{{t('总次数','Busy periods')}}<strong>{{data.count}}</strong></div>
   <div>{{t('总时长','Total duration')}}<strong>{{duration(data.seconds)}}</strong></div>
   <div>{{t('平均时长','Average duration')}}<strong>{{duration(data.average)}}</strong></div>
  </div>
 </div>
 <template v-if="data&&owner">
  <div class="grid">
   <article v-for="g in graphs" :key="g.title" class="card">
    <h3>{{g.title}}</h3>
    <div class="chart">
     <div class="point" v-for="x in g.list" :key="x.key" :title="String(x.key)+' · '+x.value">
      <span>{{x.value}}</span>
      <i :style="{height:106*x.value/g.max+'px'}"></i>
      <small>{{x.label}}</small>
     </div>
    </div>
   </article>
   <article class="card">
    <h3>{{t('忙碌原因分布','Reasons')}}</h3>
    <div class="ranking">
     <div v-for="x in data.reasons" :key="x.reason">
      <div class="line"><span class="grow">{{x.reason}}</span><b>{{x.count}} · {{ratio(x.count/data.count)}}</b></div>
      <meter min="0" :max="data.count" :value="x.count" :aria-label="x.reason"></meter>
     </div>
     <p v-if="!data.reasons.length" class="muted">{{t('暂无忙碌记录','No busy periods')}}</p>
    </div>
   </article>
   <article class="card">
    <h3>{{t('客服忙碌时长排行','Agents by busy duration')}}</h3>
    <div class="ranking">
     <div class="line" v-for="(x,i) in data.ranking" :key="x.member_id">
      <b>{{i+1}}</b><span class="grow">{{x.name}}<small>{{x.email}}</small></span><strong>{{duration(x.seconds)}}</strong>
     </div>
     <p v-if="!data.ranking.length" class="muted">{{t('暂无忙碌记录','No busy periods')}}</p>
    </div>
   </article>
  </div>
  <article class="card">
   <h3>{{t('排班执行','Roster performance')}}</h3>
   <p class="muted">{{t('班次计入排班日，在线和忙碌各计入状态开始日。在线率为在线时长除以排班时长，未排班显示 —。','Shifts count on their roster date. Online and busy periods count on their start dates. Online rate is online time divided by scheduled time. Unscheduled days show —.')}}</p>
   <div class="scroll"><table>
    <thead><tr><th>{{t('日期','Day')}}</th><th>{{t('客服','Agent')}}</th><th>{{t('排班时长','Scheduled')}}</th><th>{{t('在线时长','Online')}}</th><th>{{t('忙碌时长','Busy')}}</th><th>{{t('在线率','Online rate')}}</th></tr></thead>
    <tbody><tr v-for="x in data.execution" :key="x.member_id+x.day">
     <td>{{x.day}}</td><td>{{x.name}}<small>{{x.email}}</small></td><td>{{duration(x.scheduled)}}</td><td>{{duration(x.online)}}</td><td>{{duration(x.busy)}}</td><td>{{ratio(x.online_rate)}}</td>
    </tr></tbody>
   </table></div>
   <p v-if="!data.execution.length">{{t('暂无排班或状态记录','No roster or presence records')}}</p>
  </article>
  <article class="card">
   <div class="line"><h3 class="grow">{{t('忙碌明细','Busy periods')}} · {{data.count}}</h3>
    <button class="btn" @click="download" :disabled="loading||changed||exporting||!data.count">{{t('导出全部明细','Export all details')}}</button>
   </div>
   <div class="scroll"><table>
    <thead><tr><th v-for="x in detailHeaders" :key="x">{{x}}</th></tr></thead>
    <tbody><tr v-for="x in data.items" :key="x.id">
     <td v-for="(v,i) in detail(x)" :key="i" :class="{wrap:i===6||i===7}">{{v||'—'}}</td>
    </tr></tbody>
   </table></div>
   <p v-if="!data.items.length">{{t('暂无明细','No details')}}</p>
   <div class="line pages" v-if="data.count>report.page_size">
    <button class="btn" :disabled="loading||changed||report.page===1" @click="load(report.page-1)">{{t('上一页','Previous')}}</button>
    {{report.page}} / {{Math.ceil(data.count/report.page_size)}}
    <button class="btn" :disabled="loading||changed||report.page*report.page_size>=data.count" @click="load(report.page+1)">{{t('下一页','Next')}}</button>
   </div>
  </article>
 </template>
</section>
</template>
<style scoped>
.busy-report{display:grid;grid-template-columns:minmax(0,1fr);gap:14px;font-size:14px;font-variant-numeric:tabular-nums}
.card{min-width:0;max-width:100%;overflow-wrap:anywhere}
.line{display:flex;flex-wrap:wrap;align-items:center;gap:10px;margin-bottom:12px}
h2,h3{margin:0}
.field{max-width:100%;width:auto;min-width:0}
select.field{max-width:min(265px,100%)}
.totals,.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(180px,100%),1fr));gap:12px}
.totals div{background:#f4f7fc;border-radius:10px;padding:15px;color:#647590}
.totals strong{display:block;font-size:23px;margin-top:6px;color:#142c51}
.grid{grid-template-columns:repeat(auto-fit,minmax(min(420px,100%),1fr))}
.chart{display:flex;align-items:end;height:176px;overflow:auto;gap:5px}
.point{min-width:29px;flex:1;display:grid;justify-items:center;gap:6px;font-size:12px}
.point i{border-radius:4px 4px 0 0;width:72%;max-width:52px;background:#3579df}
small{display:block;color:#78879c;white-space:nowrap}
.ranking{max-height:225px;overflow:auto;margin-top:16px}
meter{width:100%;height:12px;margin-bottom:12px}
.scroll{overflow:auto;max-height:385px}
table{width:100%;text-align:left;border-spacing:0;white-space:nowrap}
th,td{padding:10px;border-bottom:1px solid #e4eaf2}
th{position:sticky;top:0;background:#f4f7fc;font-weight:500}
.wrap{white-space:pre-wrap;min-width:120px;max-width:260px;overflow-wrap:anywhere}
.pages{margin-top:12px;justify-content:flex-end}
[role=alert]{color:#af3344}
</style>
