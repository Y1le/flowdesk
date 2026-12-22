<script setup>
import {computed,ref,watch,onUnmounted} from 'vue'
import {projectApi,state,t} from './client'

const owner=computed(()=>state.project?.role==='owner')
const report=ref(null),loading=ref(false),error=ref(''),summary=ref(false)
const from=ref(''),to=ref(''),member=ref(''),status=ref(''),members=ref([])
const statuses=computed(()=>({
 online:t('在线中','Online'),
 offline:t('已下线（全部）','Offline (all)'),
 manual:t('手动下线','Manual sign-out'),
 expiry:t('班次结束','Shift ended'),
 shift_changed:t('排班调整','Roster changed'),
 removed:t('成员移除','Member removed')
}))
function duration(seconds){
 return [Math.floor(seconds/3600),Math.floor(seconds/60)%60,seconds%60].map(x=>String(x).padStart(2,'0')).join(':')
}
function timestamp(value,zone){
 const date=new Date(value)
 try{
  return date.toLocaleString(t('zh-CN','en-GB'),{timeZone:zone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'})
 }catch{return date.toISOString()}
}
let sequence=0
async function refresh(page=1){
 const current=++sequence
 if(!owner.value)return
 error.value=''
 loading.value=true
 const params=new URLSearchParams({from:from.value,to:to.value,status:status.value,member_id:member.value,page})
 try{
  const out=await projectApi('/online-log?'+params)
  if(current!==sequence)return
  report.value=out
  from.value=out.from
  to.value=out.to
  const selected=members.value.find(m=>m.member_id===member.value)
  members.value=out.members
  if(selected&&!out.members.some(m=>m.member_id===member.value))members.value.push(selected)
 }catch(e){
  if(current!==sequence)return
  report.value=null
  if(e.status===403)members.value=[]
  error.value=e.status===400?t('请选择不超过 366 天的有效日期范围。','Choose a valid range up to 366 days.'):t('无法读取日志，请检查权限后重试。','Could not load the log. Check your access and retry.')
 }finally{if(current===sequence)loading.value=false}
}
function reset(){
 sequence++
 report.value=null
 from.value=to.value=status.value=member.value=error.value=''
 members.value=[]
 summary.value=false
 refresh()
}
function inspect(id){
 member.value=id
 summary.value=false
 refresh()
}
watch(()=>[state.project?.id,state.project?.role].join('/'),reset,{immediate:true})
onUnmounted(()=>sequence++)
</script>

<template>
<section class="card presence">
 <div class="line">
  <h2 class="grow">{{t('在线日志','Online log')}}</h2>
  <small v-if="owner&&report">{{t('统计截至','As of')}} {{timestamp(report.as_of,report.zone)}} · {{report.zone}}</small>
 </div>
 <p v-if="!owner">{{t('仅项目所有者可查看在线日志。','Only project owners can view the online log.')}}</p>
 <template v-else>
  <form class="line filters" @submit.prevent="refresh()">
   <label>{{t('开始日','From')}}<input class="field" v-model="from" type="date" :disabled="loading" required></label>
   <label>{{t('截止日','To')}}<input class="field" v-model="to" type="date" :min="from" :disabled="loading" required></label>
   <select class="field" v-model="member" :disabled="loading" :aria-label="t('成员','Member')">
    <option value="">{{t('所有成员','All members')}}</option>
    <option v-for="m in members" :key="m.member_id" :value="m.member_id">{{m.name}} · {{m.email}}</option>
   </select>
   <select class="field" v-model="status" :disabled="loading" :aria-label="t('状态','Status')">
    <option value="">{{t('所有状态','All statuses')}}</option>
    <option v-for="(name,key) in statuses" :key="key" :value="key">{{name}}</option>
   </select>
   <button class="btn primary" :disabled="loading">{{t('查询','Search')}}</button>
   <button class="btn" type="button" :disabled="loading" @click="reset">{{t('重置','Reset')}}</button>
  </form>
  <p v-if="error" role="alert">{{error}}</p>
  <p v-if="loading" role="status">{{t('正在加载…','Loading…')}}</p>
  <template v-if="report">
   <div class="totals">
    <div>{{t('涉及成员','Members')}}<strong>{{report.summary.length}}</strong></div>
    <div>{{t('在线次数','Sessions')}}<strong>{{report.total}}</strong></div>
    <div>{{t('仍在进行','Still online')}}<strong>{{report.active}}</strong></div>
    <div>{{t('在线总时长','Total duration')}}<strong>{{duration(report.seconds)}}</strong></div>
   </div>
   <div class="line">
    <button class="btn" :class="{primary:!summary}" @click="summary=false">{{t('上下线明细','Session details')}}</button>
    <button class="btn" :class="{primary:summary}" @click="summary=true">{{t('成员汇总','Member summary')}}</button>
    <small>{{t('按上线时项目的本地日期归属，跨日时长计入上线日。','Sessions belong to the project date on which they started.')}}</small>
   </div>
   <p v-if="!report.total" class="empty">{{t('未找到符合条件的在线记录','No matching sessions')}}</p>
   <div v-else class="logs">
    <table v-if="summary">
     <thead><tr><th>{{t('成员','Member')}}</th><th>{{t('上线次数','Sessions')}}</th><th>{{t('进行中','Active')}}</th><th>{{t('总时长','Duration')}}</th><th></th></tr></thead>
     <tbody><tr v-for="x in report.summary" :key="x.member_id">
      <td>{{x.name}}<small>{{x.email}}</small></td><td>{{x.sessions}}</td><td>{{x.active}}</td><td>{{duration(x.seconds)}}</td>
      <td><button class="btn" @click="inspect(x.member_id)" :disabled="loading">{{t('明细','Details')}}</button></td>
     </tr></tbody>
    </table>
    <table v-else>
     <thead><tr><th>{{t('成员','Member')}}</th><th>{{t('上线时间','Online since')}}</th><th>{{t('下线时间','Offline at')}}</th><th>{{t('持续时长','Duration')}}</th><th>{{t('状态或下线原因','Status or reason')}}</th></tr></thead>
     <tbody><tr v-for="x in report.items" :key="x.id">
      <td>{{x.member_name}}<small>{{x.member_email}}</small></td>
      <td>{{timestamp(x.started_at,x.zone)}}<small>{{x.zone}} {{x.partial_start?t('仅统计迁移后','Tracked since migration'):''}}</small></td>
      <td>{{x.ended_at?timestamp(x.ended_at,x.zone):'—'}}</td>
      <td>{{duration(x.seconds)}}</td><td><span :class="{online:x.status==='online'}">{{statuses[x.status]}}</span></td>
     </tr></tbody>
    </table>
   </div>
   <div v-if="!summary&&report.total>report.page_size" class="line pages">
    <button class="btn" :disabled="loading||report.page<=1" @click="refresh(report.page-1)">{{t('上一页','Previous')}}</button>
    <span>{{report.page}} / {{Math.ceil(report.total/report.page_size)}}</span>
    <button class="btn" :disabled="loading||report.page*report.page_size>=report.total" @click="refresh(report.page+1)">{{t('下一页','Next')}}</button>
   </div>
  </template>
 </template>
</section>
</template>
<style scoped>
.presence{min-width:0;max-width:100%;font-size:14px}
.line,.filters label{display:flex;align-items:center;flex-wrap:wrap;gap:8px}
.line,.totals{margin-bottom:18px}
h2{margin:0}
small{display:block;color:#657189;font-size:12px}
.field,.filters label{max-width:100%;min-width:0}
.filters .field{width:auto}
.filters select{max-width:min(245px,100%)}
.totals{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(145px,100%),1fr));gap:12px}
.totals div{background:#f4f7fc;border-radius:10px;padding:14px;color:#506687}
strong{display:block;margin-top:7px;font-size:22px;color:#162944}
.logs{max-height:55vh;overflow:auto}
table{border-collapse:collapse;text-align:left;width:100%;white-space:nowrap}
th,td{padding:12px;border-bottom:1px solid #e6eaf1;font-variant-numeric:tabular-nums}
th{position:sticky;top:0;background:#f7f9fc;font-weight:500}
td small{margin-top:4px}
.online{color:#087d52}
.empty{text-align:center;color:#687791;padding:22px}
.pages{justify-content:flex-end;margin-top:15px}
[role=alert]{color:#bb3640}
@media(max-width:520px){.filters label,.filters select{flex:1 1 100%;max-width:100%}.filters label input{flex:1}.totals{grid-template-columns:1fr 1fr}.totals div{padding:10px}.totals strong{font-size:18px}}
</style>
