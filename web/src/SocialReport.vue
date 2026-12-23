<script setup>
import {computed,ref,watch,onMounted} from 'vue'
import {projectApi,state,t} from './client'
import {saveCsv} from './chatCommon'

const owner=computed(()=>state.project?.role==='owner')
const report=ref(null),busy=ref(false),error=ref('')
const from=ref(''),to=ref(''),account=ref(''),status=ref(''),metric=ref('followers'),page=ref(1)
const metrics=computed(()=>({
 followers:t('粉丝数','Followers'),following:t('关注数','Following'),
 likes:t('获赞数','Likes'),videos:t('视频数','Videos')
}))
const display=v=>v==null?'—':v.toLocaleString(t('zh-CN','en-US'))
const stamp=v=>v?new Date(v).toISOString().slice(0,19).replace('T',' '):''
const accountName=a=>a.name+' · '+a.id.slice(-6)
const stateLabel=a=>a.active?t('已授权','Authorized'):t('已停用','Disabled')
const choices=computed(()=>report.value?.accounts.filter(a=>!status.value||a.active===(status.value==='active'))||[])
const selected=computed(()=>choices.value.filter(a=>!account.value||a.id===account.value))
const days=computed(()=>{
 const out=[]
 if(report.value){
  const date=new Date(report.value.from+'T00:00:00Z')
  while(date.toISOString().slice(0,10)<=report.value.to){
   out.push(date.toISOString().slice(0,10))
   date.setUTCDate(date.getUTCDate()+1)
  }
 }
 return out
})
const index=computed(()=>new Map((report.value?.snapshots||[]).map(s=>[s.day+'|'+s.account_id,s])))
const sample=(d,a)=>index.value.get(d+'|'+a.id)
const trend=computed(()=>days.value.map(day=>{
 const points=selected.value.map(a=>sample(day,a))
 const values={}
 for(const key of Object.keys(metrics.value)){
  const total=points.reduce((sum,s)=>sum+(s?.[key]??0),0)
  values[key]=points.length&&points.every(s=>s?.[key]!=null)&&Number.isSafeInteger(total)?total:null
 }
 return {day,values,observed:points.filter(Boolean).length}
}))
const peak=computed(()=>Math.max(1,...trend.value.map(d=>d.values[metric.value]??0)))
const latest=computed(()=>trend.value.at(-1))
const count=computed(()=>days.value.length*selected.value.length)
const pages=computed(()=>Math.ceil(count.value/20))
function row(i){
 const a=selected.value[i%selected.value.length]
 const day=days.value[days.value.length-1-Math.floor(i/selected.value.length)]
 return {day,a,s:sample(day,a)}
}
const rows=computed(()=>{
 const out=[]
 for(let i=(page.value-1)*20;i<Math.min(page.value*20,count.value);i++)out.push(row(i))
 return out
})
let serial=0
async function load(){
 if(!owner.value)return
 const seq=++serial
 busy.value=true;error.value=''
 try{
  const q=new URLSearchParams({from:from.value,to:to.value,status:status.value,account:account.value})
  const data=await projectApi('/reports/social-accounts?'+q)
  if(seq!==serial)return
  report.value=data
  from.value=data.from;to.value=data.to;page.value=1
 }catch(e){
  if(seq===serial)error.value=e.status===400?t('请检查 UTC 日期，最多 366 天，不能选择未来日期。','Check the UTC dates. Choose up to 366 days ending no later than today.'):t('读取失败，请重试。','Could not load the report. Please try again.')
 }finally{
  if(seq===serial)busy.value=false
 }
}
function recent(n){
 const date=new Date(report.value.today+'T00:00:00Z')
 to.value=report.value.today
 date.setUTCDate(date.getUTCDate()-n+1)
 from.value=date.toISOString().slice(0,10)
 load()
}
function download(){
 const csv=[[t('日期','Day')+' (UTC)',t('账号','Account'),t('本地编号','Local ID'),t('最近授权状态','Last grant status'),t('采样时间','Observed at')+' (UTC)',t('采样状态','Sample'),...Object.values(metrics.value)]]
 for(let i=0;i<count.value;i++){
  const {day,a,s}=row(i)
  csv.push([day,a.name,a.id,stateLabel(a),stamp(s?.observed_at),s?t('已采样','Observed'):t('缺少快照','Missing'),...Object.keys(metrics.value).map(k=>s?.[k])])
 }
 saveCsv('TikTok-UTC-'+report.value.from+'-'+report.value.to,csv)
}
onMounted(()=>watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{
 serial++
 report.value=null;error.value='';busy.value=false
 account.value='';status.value='';from.value='';to.value=''
 load()
},{immediate:true}))
</script>

<template>
<section class="card social-report">
 <h2>{{t('社媒账号数据','Social account data')}}</h2>
 <p v-if="!owner">{{t('仅项目管理员可查看。','Only the project owner can view this report.')}}</p>
 <template v-else>
  <p class="muted">{{t('目前仅支持 TikTok。按 UTC 自然日保存当天首次有效快照，未采样的日期不回填。','TikTok only. The first valid snapshot is saved each UTC day. Missing days are never backfilled.')}}</p>
  <form class="filters" @submit.prevent="load">
   <label>{{t('开始日期','From')}} (UTC)<input class="field" type="date" v-model="from" :max="to||report?.today" :disabled="busy"></label>
   <label>{{t('结束日期','To')}} (UTC)<input class="field" type="date" v-model="to" :max="report?.today" :min="from" :disabled="busy"></label>
   <label>{{t('最近授权状态','Last grant status')}}
    <select class="field" v-model="status" :disabled="busy" @change="account='';load()">
     <option value="">{{t('全部状态','All statuses')}}</option><option value="active">{{t('已授权','Authorized')}}</option><option value="disabled">{{t('已停用','Disabled')}}</option>
    </select>
   </label>
   <label>{{t('TikTok 账号','TikTok account')}}
    <select class="field" v-model="account" :disabled="busy" @change="load">
     <option value="">{{t('全部账号','All accounts')}}</option>
     <option v-for="a in choices" :key="a.id" :value="a.id">{{accountName(a)}}</option>
    </select>
   </label>
   <button class="btn primary" :disabled="busy">{{t('查询','Apply')}}</button>
  </form>
  <div class="line" v-if="report">
   <button v-for="n in [7,30,90]" class="btn" :key="n" :disabled="busy" @click="recent(n)">{{t('近 '+n+' 天','Last '+n+' days')}}</button>
   <button class="btn end" :disabled="busy||!!error||!count" @click="download"><i class="ri-download-line"></i>{{t('导出 CSV','Export CSV')}}</button>
  </div>
  <p v-if="busy" role="status">{{t('加载中…','Loading…')}}</p>
  <p v-else-if="error" class="error" role="alert">{{error}}</p>
  <template v-else-if="report">
   <p v-if="!report.available" class="notice">{{t('尚未配置已获授权的 TikTok 数据服务，当前暂停采样。已有快照仍可查看。','No authorized TikTok analytics provider is configured. Collection is paused. Existing snapshots remain available.')}}</p>
   <p v-if="!report.accounts.length" class="empty">{{t('此项目还没有已登记的 TikTok 账号。','This project has no registered TikTok accounts yet.')}}</p>
   <p v-else-if="!selected.length" class="empty">{{t('没有符合筛选条件的账号。','No accounts match the filters.')}}</p>
   <template v-else>
    <div class="line">
     <strong>{{report.from}} – {{report.to}} · UTC</strong>
     <span>{{t('账号','Accounts')}} {{selected.length}} · {{t('已采样','Observed')}} {{report.snapshots.length}} / {{count}}</span>
    </div>
    <p v-if="!report.snapshots.length" class="empty">{{t('所选日期没有快照，无法判断实际数值。','No snapshots for the selected dates. Actual counts are unknown.')}}</p>
    <template v-else>
     <h3>{{t('结束日快照','End date snapshot')}} · {{latest.day}}</h3>
     <div class="totals">
      <button v-for="(label,key) in metrics" :key="key" :aria-pressed="metric===key" @click="metric=key">{{label}}<strong>{{display(latest.values[key])}}</strong></button>
     </div>
     <h3>{{metrics[metric]}} · {{t('每日趋势','Daily trend')}}</h3>
     <p class="muted">{{t('点击上方指标切换趋势。仅当所有所选账号当天都有该指标时才显示合计。短横线表示数据缺失，0 表示实测为零。','Select a metric above. Daily totals require that metric for every selected account. A dash means missing data. Zero is an observed value.')}}</p>
     <div class="chart" tabindex="0">
      <div v-for="d in trend" :key="d.day" :title="d.day+' · '+display(d.values[metric])">
       <small>{{display(d.values[metric])}}</small>
       <div class="plot"><i v-if="d.values[metric]!=null" :style="{height:100*d.values[metric]/peak+'%'}"></i></div>
       <small>{{d.day.slice(5)}}</small>
      </div>
     </div>
    </template>
    <h3>{{t('每日明细','Daily details')}}</h3>
    <div class="scroll">
     <table>
      <thead><tr><th>{{t('日期','Day')}} (UTC)</th><th>{{t('账号','Account')}}</th><th>{{t('采样时间','Observed at')}} (UTC)</th><th v-for="label in metrics" :key="label">{{label}}</th></tr></thead>
      <tbody><tr v-for="{a,day,s} in rows" :key="a.id+day">
       <td>{{day}}</td><td>{{accountName(a)}}<small>{{stateLabel(a)}} · {{stamp(a.checked_at)}} UTC</small></td>
       <td>{{s?stamp(s.observed_at).slice(11):t('缺少快照','Missing')}}</td>
       <td v-for="(_,key) in metrics" :key="key">{{display(s?.[key])}}</td>
      </tr></tbody>
     </table>
    </div>
    <div class="line nav"><button class="btn" :disabled="page===1" @click="page--">{{t('上一页','Previous')}}</button>{{page}} / {{pages}}<button class="btn" :disabled="page>=pages" @click="page++">{{t('下一页','Next')}}</button></div>
   </template>
  </template>
 </template>
</section>
</template>

<style scoped>
.social-report{min-width:0;max-width:100%;font-variant-numeric:tabular-nums}.filters,.line{display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin:16px 0}.filters{align-items:flex-end}.filters label{display:grid;gap:6px;font-size:13px;max-width:260px;min-width:0}.filters .field{width:100%;min-width:0}.end{margin-left:auto}.notice,.empty{padding:18px;border-radius:8px;background:#f1f6fd;color:#395878;line-height:1.6}.empty{text-align:center;background:#f7f9fb;color:#5e7082;padding:42px 16px}.error{color:#b33131}.totals{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(145px,100%),1fr));gap:12px}.totals button{background:white;border:1px solid #dfe6ef;border-radius:10px;padding:14px;text-align:left;cursor:pointer;color:#546478;overflow-wrap:anywhere}.totals button[aria-pressed=true]{background:#f4f8ff;border-color:#5088ed;color:#205cb9}.totals strong{display:block;font-size:23px;margin-top:10px}.chart,.scroll{overflow-x:auto;max-width:100%}.chart{display:flex;gap:8px;padding:12px 0}.chart>div{flex:1 0 auto;min-width:55px;text-align:center}.plot{height:120px;display:flex;align-items:flex-end;justify-content:center;border-bottom:1px solid #d4dce6;margin:7px 0;background:linear-gradient(#f5f7fa 1px,transparent 1px) 0 0/100% 40px}.plot i{width:55%;max-width:62px;background:#4983de;border-radius:5px 5px 0 0}.social-report table{width:100%;white-space:nowrap;border-collapse:collapse}.social-report th,.social-report td{text-align:left;padding:12px;border-bottom:1px solid #e4eaf0}.social-report small{display:block;font-size:12px;color:#627186}.social-report td small{margin-top:5px}.nav{justify-content:flex-end}
@media(max-width:650px){.social-report{padding:12px}.filters{display:grid;grid-template-columns:repeat(2,minmax(0,1fr))}.filters label{max-width:none}.filters button,.end{grid-column:1/-1;width:100%}.totals{grid-template-columns:repeat(2,minmax(0,1fr))}.totals strong{font-size:18px}.totals button{padding:10px}.nav{justify-content:center}}
</style>
