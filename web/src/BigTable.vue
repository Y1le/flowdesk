<script setup>
import {ref,computed,watch} from 'vue'
import {state,t,projectApi,formatTime,go,toast} from './client'
import {saveCsv} from './chatCommon'
const owner=computed(()=>state.project?.role==='owner')
const data=ref(null),members=ref([]),loading=ref(false),error=ref(''),applied=ref('')
const from=ref(''),to=ref(''),member=ref(''),shift=ref(''),locked=ref(false),start=ref('09:00'),end=ref('18:00')
const quick=ref(30),timely=ref(60),group=ref('member'),fields=ref(false),chart=ref(false),metric=ref('sessions')
const hidden=ref([]),order=ref([]),sort=ref('sessions'),desc=ref(true)
const measures=[
 ['first_reply','首响','First reply'],['first_wait','首次等待','First wait'],['waiting','等待','Wait'],
 ['response','响应','Response'],['reply_close','最后回复至关闭','Last reply to close'],['inbound_close','首条来信至关闭','First inbound to close']
]
const plain=[
 ['sessions','接待段','Sessions'],['contacts','客户数','Customers'],['assigned','分配段数','Assigned'],['received','有来信段数','Inbound sessions'],
 ['closed','关闭段数','Closed'],['incoming','客户消息','Incoming'],['outgoing','人工回复','Agent messages'],['automated','自动回复','Automated'],
 ['earliest','最早回复','Earliest reply'],['latest','最晚回复','Latest reply'],['messages_per_session','每段消息数','Messages per session'],
 ['transfer_in','转入','Transfers in'],['transfer_out','转出','Transfers out'],['missed_transfers','未回复转出','Transferred unanswered'],['first_rate','首响率','First response rate']
]
const metricNames=computed(()=>{
 const names=Object.fromEntries(plain.map(([key,z,e])=>[key,t(z,e)]))
 for(const [key,z,e] of measures){
  for(const [suffix,label] of [['mean',t('均值','mean')],['median',t('中位数','median')],['max',t('最大值','max')],['p90','P90'],['n',t('有效样本','samples')]]){
   names[key+'_'+suffix]=t(z,e)+' '+label+(suffix==='n'?'':t(' (秒)',' (s)'))
  }
 }
 for(const [key,limit] of [['quick',data.value?.quick||30],['timely',data.value?.timely||60]]){
  names[key+'_count']=t('响应次数','Responses')+' ≤ '+limit+'s'
  names[key+'_rate']=t('响应占比','Response rate')+' ≤ '+limit+'s'
 }
 return names
})
const byMember=computed(()=>['member','day_member'].includes(group.value))
const byDay=computed(()=>['day','day_member'].includes(group.value))
const visible=computed(()=>order.value.filter(k=>!hidden.value.includes(k)))
function columns(daily=false){
 const c=[]
 if(byDay.value||daily)c.push({key:'day',title:t('日期','Day')})
 if(byMember.value)c.push({key:'name',title:t('接待成员','Agent')})
 for(const key of visible.value)c.push({key,title:metricNames.value[key]})
 return c
}
function show(r,key){
 const v=r[key]
 if(v==null)return '—'
 if(key.endsWith('_rate'))return (100*v).toFixed(2)+'%'
 if(key==='earliest'||key==='latest')return new Date(v).toLocaleString(t('zh-CN','en-GB'),{timeZone:data.value.timezone,hourCycle:'h23'})
 return typeof v==='number'?Number(v.toFixed(2)):v
}
const days=computed(()=>{
 const entries=new Map(data.value.rows.filter(x=>x.day&&!x.member).map(x=>[x.day,x]))
 const empty={...data.value.rows[0]}
 for(const key of Object.keys(empty))empty[key]=key.endsWith('_n')||key.endsWith('_count')||['sessions','contacts','assigned','received','closed','incoming','outgoing','automated','transfer_in','transfer_out','missed_transfers'].includes(key)?0:null
 return data.value.dates.map(day=>entries.get(day)||{...empty,day})
})
const high=computed(()=>Math.max(1,...days.value.map(r=>r[metric.value]||0)))
const rows=computed(()=>{
 const list=group.value==='day'?[...days.value]:data.value.rows.filter(r=>!!r.member===byMember.value&&!!r.day===byDay.value)
 if(!sort.value)return list
 return list.sort((a,b)=>{
 const x=a[sort.value],y=b[sort.value]
 if(x==null||y==null)return Number(x==null)-Number(y==null)
 return (x<y?-1:x>y?1:0)*(desc.value?-1:1)
 })
})
function move(i,n){order.value.splice(i+n,0,...order.value.splice(i,1))}
function query(){
 const q=new URLSearchParams({quick:quick.value,timely:timely.value,member:member.value})
 if(from.value||to.value){q.set('from',from.value);q.set('to',to.value)}
 if(shift.value==='custom'){q.set('shift_start',start.value);q.set('shift_end',end.value)}
 else if(shift.value){q.set('shift',shift.value);if(locked.value)q.set('locked','1')}
 return q.toString()
}
let seq=0
async function refresh(recalculate=false){
 const n=++seq
 if(!owner.value)return
 error.value=''
 loading.value=true
 const params=query()
 try{
 const [out,people]=await Promise.all([projectApi('/reports/big-table?'+params),projectApi('/members')])
 if(n!==seq)return
 data.value=out
 members.value=people
 if(!from.value){from.value=out.dates[0];to.value=out.dates.at(-1)}
 applied.value=params.includes('from=')?params:query()
 if(recalculate)toast(t('已按原始消息重算所选时段','Recalculated from original messages'))
 }catch(e){if(n===seq){error.value=t('请检查日期、班次与响应阈值，最长 366 天。','Check dates, shifts and thresholds. Select up to 366 days.');data.value=null}}
 finally{if(n===seq)loading.value=false}
}
watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{
 data.value=null;members.value=[];from.value=to.value=member.value=shift.value=''
 hidden.value=[];order.value=Object.keys(metricNames.value)
 refresh()
},{immediate:true})
function csv(){
 const cols=columns()
 saveCsv('big-table',[cols.map(c=>c.title),...rows.value.map(r=>cols.map(c=>show(r,c.key)))])
}
async function excel(){
 const project=state.project.id
 try{
 const res=await fetch('/api/projects/'+project+'/reports/big-table/daily.xlsx?'+applied.value,{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify({columns:columns(true),member:byMember.value})})
 if(!res.ok)throw new Error()
 const file=await res.blob()
 if(project!==state.project?.id)return
 const a=document.createElement('a')
 a.href=URL.createObjectURL(file);a.download='daily.xlsx';a.click()
 setTimeout(()=>URL.revokeObjectURL(a.href),5000)
 }catch{toast(t('导出失败','Export failed'))}
}
</script>
<template>
<section class="card big-table">
 <div class="bar">
  <h2 class="grow">{{t('大报表','Detailed report')}}</h2>
  <small v-if="data">{{data.timezone}} · {{formatTime(data.as_of)}}</small>
  <button v-if="owner" class="btn" :disabled="loading" @click="refresh()">{{t('刷新','Refresh')}}</button>
 </div>
 <p v-if="!owner">{{t('仅项目所有者可查看。','Project owners only.')}}</p>
 <template v-else>
  <form @submit.prevent="refresh()">
   <div class="bar">
    <label>{{t('起始日','From')}} <input class="field" type="date" v-model="from" required></label>
    <label>{{t('截止日','To')}} <input class="field" type="date" :min="from" v-model="to" required></label>
    <select class="field" v-model="member" :aria-label="t('接待成员','Agent')">
     <option value="">{{t('所有接待成员','All agents')}}</option>
     <option v-for="m of members" :key="m.id" :value="m.id">{{m.name}}</option>
    </select>
    <button class="btn primary" :disabled="loading">{{t('统计指定时段','Run report')}}</button>
    <button class="btn" type="button" :disabled="loading" @click="refresh(true)">{{t('重算历史数据','Recalculate history')}}</button>
   </div>
   <div class="bar">
    <select class="field" v-model="shift" :aria-label="t('班次','Shift')">
     <option value="">{{t('不限班次','All shifts')}}</option>
     <option v-for="s of data?.shifts||[]" :key="s.id" :value="s.id">{{s.name}} · {{s.start}}–{{s.end}}</option>
     <option value="custom">{{t('自定义时段','Custom hours')}}</option>
    </select>
    <template v-if="shift==='custom'">
     <input class="field" v-model="start" type="time" required :aria-label="t('开始','Start')">
     <input class="field" v-model="end" type="time" required :aria-label="t('结束','End')">
    </template>
    <label><input type="checkbox" v-model="locked" :disabled="!shift||shift==='custom'">{{t('锁定班期','Lock to roster')}}</label>
    <button type="button" class="blue" @click="go('/settings/shift-manage')">+ {{t('添加班次','Add shift')}}</button>
    <label>{{t('快速响应阈值（秒）','Response thresholds (s)')}} <input class="field threshold" type="number" min="1" max="86399" required v-model.number="quick"></label>
    <input class="field threshold" :aria-label="t('第二阈值','Second threshold')" type="number" :min="quick+1" max="86400" v-model.number="timely" required>
   </div>
  </form>
  <p v-if="error" role="alert">{{error}}</p>
  <p v-if="loading">{{t('正在重新汇总…','Calculating…')}}</p>
  <template v-if="data">
   <p v-if="query()!==applied" class="note">{{t('条件已变更，当前结果仍为上次查询。','Filters changed. Displaying the previous results.')}}</p>
   <div class="bar">
    <label>{{t('添加维度','Dimensions')}}
     <select class="field" v-model="group" @change="sort=''">
      <option value="total">{{t('合计','Total')}}</option>
      <option value="member">{{t('接待成员','Agent')}}</option>
      <option value="day">{{t('日期','Day')}}</option>
      <option value="day_member">{{t('日期和接待成员','Day and agent')}}</option>
     </select>
    </label>
    <button class="btn" @click="fields=!fields">{{t('显示字段 / 调整列顺序','Fields / column order')}}</button>
    <button class="btn" @click="chart=!chart">{{t('按天图表','Daily chart')}}</button>
    <button class="btn" :disabled="!rows.length" @click="csv">{{t('导出 CSV','Export CSV')}}</button>
    <button class="btn" @click="excel">{{t('按天导出 Excel','Daily Excel')}}</button>
   </div>
   <div class="fields" v-if="fields">
    <div class="metric" v-for="(key,i) in order" :key="key">
     <label><input type="checkbox" :checked="!hidden.includes(key)" :disabled="!hidden.includes(key)&&visible.length===1" @change="hidden=$event.target.checked?hidden.filter(k=>k!==key):[...hidden,key]">{{metricNames[key]}}</label>
     <button class="plain" :disabled="!i" :aria-label="t('上移','Move up')" @click="move(i,-1)">↑</button>
     <button class="plain" :disabled="i===order.length-1" :aria-label="t('下移','Move down')" @click="move(i,1)">↓</button>
    </div>
   </div>
   <div v-if="chart" class="graph">
    <select class="field" v-model="metric" :aria-label="t('图表指标','Chart metric')">
     <option v-for="key in order.filter(k=>!['earliest','latest'].includes(k))" :key="key" :value="key">{{metricNames[key]}}</option>
    </select>
    <div class="plot">
     <div v-for="day in days" :key="day.day" class="bar-item" :title="day.day">
      <span>{{show(day,metric)}}</span>
      <i :style="{height:105*(day[metric]||0)/high+'px'}"></i>
      <small>{{day.day.slice(5)}}</small>
     </div>
    </div>
   </div>
   <div class="frame">
    <table>
     <thead><tr><th v-for="c in columns()" :key="c.key">
      <button class="plain" @click="desc=sort===c.key?!desc:true;sort=c.key">{{c.title}} {{sort===c.key?desc?'↓':'↑':''}}</button>
     </th></tr></thead>
     <tbody><tr v-for="r in rows" :key="(r.day||'')+(r.member||'')">
      <td v-for="c in columns()" :key="c.key">{{show(r,c.key)}}</td>
     </tr></tbody>
    </table>
    <p v-if="!rows.length">{{t('所选维度暂无记录','No rows for this dimension')}}</p>
   </div>
   <p class="muted">{{t('按接待开始日归属。转接不拆段，成员行可能重叠，合计与按天图表独立去重。等待从连续来信首条计，响应从末条计。无有效样本显示 —。','Grouped by session start. Transfers keep one session. Member rows may overlap. Totals and daily charts are calculated separately. Wait starts at the first consecutive inbound, response at the last. Missing samples show —.')}}</p>
  </template>
 </template>
</section>
</template>
<style scoped>
.big-table{max-width:100%;min-width:0;font-size:13px}
.bar,.metric{display:flex;align-items:center;flex-wrap:wrap;gap:9px}
.bar,.graph,.fields{margin-bottom:14px}
.field{width:auto;max-width:100%;min-width:0}
.threshold{width:88px}
h2{margin:0}
.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(285px,100%),1fr));gap:5px;max-height:250px;overflow:auto;background:#f4f7fc;padding:12px}
.metric label{margin-right:auto}
.frame,.plot{overflow:auto}
.frame{max-height:58vh}
table{white-space:nowrap;text-align:right;border-spacing:0;min-width:100%}
td,th{padding:11px;background:white;border-bottom:1px solid #e3e8f2}
th{position:sticky;top:0;background:#f5f8fc;z-index:2}
td:first-child,th:first-child{position:sticky;left:0;text-align:left;border-right:1px solid #dee5ef}
th:first-child{z-index:3}
.plot{display:flex;align-items:end;height:168px;gap:6px}
.bar-item{display:flex;flex-direction:column;align-items:center;gap:5px;min-width:62px;flex:1}
.bar-item i{background:#357be8;border-radius:4px 4px 0 0;width:60%}
[role=alert]{color:#ae3644}
.note{color:#956315}
</style>
