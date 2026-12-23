<script setup>
import {computed,onMounted,onBeforeUnmount,ref} from 'vue'
import {state,t,projectApi,failure} from './client'
import {saveCsv,clientID} from './chatCommon'

const path='/reports/issues'
const from=ref(''),to=ref(''),limit=ref(30),enabled=ref(false),busy=ref(false)
const stats=ref(null),preview=ref(null),approved=ref(false),notice=ref(''),progress=ref(0)
let stopped=false
const names=computed(()=>({
 product:t('产品咨询','Product'),price:t('价格','Pricing'),order:t('订单','Order'),delivery:t('配送','Delivery'),
 refund:t('退款','Refund'),account:t('账户','Account'),technical:t('技术问题','Technical'),other:t('其他','Other')
}))
const totals=computed(()=>{
 const map=new Map()
 for(const row of stats.value?.counts||[])map.set(row.topic,(map.get(row.topic)||0)+row.n)
 return [...map].sort((a,b)=>b[1]-a[1])
})
const days=computed(()=>{
 const map=new Map()
 for(const {day,topic,n} of stats.value?.counts||[]){
  if(!map.has(day))map.set(day,{day,total:0})
  const record=map.get(day)
  record[topic]=n
  record.total+=n
 }
 return [...map.values()]
})
function discard(){preview.value=null;approved.value=false;progress.value=0;notice.value=''}
function reset(){discard();stats.value=null}
async function load(){
 const q=from.value&&to.value?'?'+new URLSearchParams({from:from.value,to:to.value}):''
 const data=await projectApi(path+q)
 stats.value=data
 from.value=data.from
 to.value=data.to
}
async function query(){
 if(busy.value)return
 discard()
 busy.value=true
 try{await load()}catch(e){failure(e)}finally{busy.value=false}
}
async function review(){
 if(!stats.value||!enabled.value||busy.value)return
 busy.value=true;discard()
 try{
  const data=await projectApi(path+'/preview','POST',{from:stats.value.from,to:stats.value.to,limit:limit.value})
  if(!data.items.length){await load();return}
  preview.value=data
 }catch(e){
  if(e.status===503||e.status===409)notice.value=t('请先配置平台模型、服务端问题分析费率和可用积分。自带密钥暂不支持。','Configure a platform model, issue pricing and credits first. Project keys are unavailable for this operation.')
  else failure(e)
 }finally{busy.value=false}
}
async function classify(){
 if(!approved.value||!enabled.value||!preview.value||busy.value)return
 const batch=preview.value
 const selected=batch.items.filter(i=>i.selected)
 if(!selected.length)return
 busy.value=true;stopped=false;notice.value='';progress.value=0
 try{
  for(const item of selected){
   if(stopped)break
   const v=await projectApi(path+'/classify','POST',{session:item.session,from:stats.value.from,to:stats.value.to,quote:item.quote,request_id:clientID(),confirmed:true})
   if(v.status!=='success'){
    notice.value=v.status==='rejected'?t('服务商拒绝请求，已释放本段积分。','Provider rejected the request. Credits released.'):t('结果待核对，已保留预占，请勿重复操作。','Outcome pending. The hold remains. Do not retry.')
    break
   }
   progress.value++
  }
  if(!notice.value)notice.value=t('已完成 ','Completed ')+progress.value+' / '+selected.length
 }catch(e){
  if(e.status===409)notice.value=t('积分不足或预览已变化，请刷新并重新核对。','Insufficient credits or a changed preview. Refresh before continuing.')
  else notice.value=t('请求中断，先核对分类记录与冻结积分。','Request interrupted. Check results and held credits first.')
 }finally{
  approved.value=false;preview.value=null
  if(!stopped||state.route==='/reports/issue-analysis'){
   try{await load()}catch(e){failure(e)}
  }
  busy.value=false
 }
}
const checked=computed(()=>preview.value?.items.filter(i=>i.selected).length||0)
function download(){
 const rows=[[t('日期','Date'),t('问题分类','Issue'),t('接待段','Sessions')],...stats.value.counts.map(x=>[x.day,names.value[x.topic],x.n])]
 saveCsv('issues-'+stats.value.from+'-'+stats.value.to,rows)
}
onMounted(query)
onBeforeUnmount(()=>{stopped=true})
</script>
<template>
 <section class="issues">
  <div class="card">
   <form class="hrow" @submit.prevent="query">
    <h3 class="grow">{{t('问题分析','Issue analysis')}}</h3>
    <span class="muted">{{state.project.timezone}}</span>
    <input type="date" class="field" v-model="from" :max="to" @input="reset" :disabled="busy" required :aria-label="t('开始日期','From')">
    <input type="date" class="field" v-model="to" :min="from" @input="reset" :disabled="busy" required :aria-label="t('结束日期','To')">
    <button class="btn" :disabled="busy">{{t('查询','Search')}}</button>
   </form>
   <p>{{t('按接待开始日统计已结束且有访客来信的接待段。每段只能成功分类一次。','By start date, for closed sessions with incoming messages. Each session may be classified successfully once.')}}</p>
   <div v-if="stats" class="hrow">
    <b>{{t('已分类','Classified')}} {{stats.classified}} / {{stats.total}}</b>
    <span>{{t('可分析','Available')}} {{stats.pending}}</span>
    <span>{{t('处理中或待核对','Running or on hold')}} {{stats.held}}</span>
   </div>
  </div>
  <div class="card">
   <label><input type="checkbox" v-model="enabled" @change="discard" :disabled="busy"> <b>{{t('AI 问题分类','AI issue classification')}}</b></label>
   <p>{{t('仅本页有效。关闭时只查询历史。每次最多预览 30 段，勾选并确认后逐段扣项目积分。','Applies on this page only. Off shows history. Preview up to 30 sessions. Only the selected and confirmed sessions use project credits.')}}</p>
   <form v-if="enabled" class="hrow" @submit.prevent="review">
    <label>{{t('每批上限','Batch size')}} <input class="field" type="number" v-model.number="limit" required min="1" max="30" :disabled="busy" @input="discard"></label>
    <button class="btn" :disabled="busy||!stats?.pending">{{t('预览待分析内容','Preview pending sessions')}}</button>
   </form>
   <p v-if="notice" role="status">{{notice}}</p>
   <template v-if="preview">
    <p>{{preview.provider}} · {{preview.host}} · {{preview.model}} · {{t('费率','Rate')}} {{preview.rate}} · {{preview.credits}} {{t('积分 / 段','credits / session')}}</p>
    <p>{{t('每段仅传最近 5 条访客消息，每条最多 500 字。请逐条检查并排除敏感内容。','Only the last 5 visitor messages per session are sent, up to 500 characters each. Review and exclude sensitive content.')}}</p>
    <div class="proposals">
     <label v-for="item in preview.items" :key="item.session">
      <input type="checkbox" v-model="item.selected" :disabled="busy" @change="approved=false">
      <span>{{item.day}} · {{item.session.slice(0,10)}}<span v-for="(body,i) in item.messages" :key="i" class="body">{{body}}</span></span>
     </label>
    </div>
    <p><label><input type="checkbox" v-model="approved" :disabled="busy||!checked"> {{t('我授权向上述服务商发送选中的访客消息并消耗最多','I authorize sending the selected visitor messages and spending up to')}} {{checked*preview.credits}} {{t('积分','credits')}}</label></p>
    <button class="btn primary" :disabled="busy||!checked||!approved" @click="classify">{{t('确认分析','Confirm analysis')}} · {{checked}}</button>
    <button v-if="busy" class="btn" @click="stopped=true">{{t('当前段后停止','Stop after this session')}} · {{progress}} / {{checked}}</button>
    <button v-else class="btn" @click="discard">{{t('取消','Cancel')}}</button>
   </template>
  </div>
  <article class="card" v-if="stats">
   <div class="hrow"><h3 class="grow">{{t('高频问题日对比','Daily issues')}}</h3><button class="btn" @click="download" :disabled="!days.length">{{t('导出','Export CSV')}}</button></div>
   <p v-if="!days.length">{{t('暂无已分类数据','No classified sessions')}}</p>
   <template v-else>
    <div v-for="[topic,n] in totals" :key="topic" class="count"><span>{{names[topic]}}</span><progress :value="n" :max="stats.classified"></progress><b>{{n}}</b></div>
    <div class="scroll"><table><thead><tr><th>{{t('日期','Date')}}</th><th>{{t('合计','Total')}}</th><th v-for="[topic] in totals" :key="topic">{{names[topic]}}</th></tr></thead>
     <tbody><tr v-for="day in days" :key="day.day"><td>{{day.day}}</td><td>{{day.total}}</td><td v-for="[topic] in totals" :key="topic">{{day[topic]||0}}</td></tr></tbody>
    </table></div>
   </template>
  </article>
 </section>
</template>
<style scoped>
.issues{display:grid;gap:14px;grid-template-columns:minmax(0,1fr);overflow-wrap:anywhere}
.issues .hrow{flex-wrap:wrap;gap:10px}
h3{margin:0}
p{color:#53647b;line-height:1.65}
input[type=number]{width:84px}
.count{display:grid;grid-template-columns:110px minmax(0,1fr) 50px;align-items:center;gap:10px;margin:14px 0}
progress{width:100%;accent-color:#356add}
.proposals{max-height:360px;overflow:auto}
.proposals label{display:flex;gap:9px;align-items:flex-start;padding:10px 0;border-bottom:1px solid #e7edf5;cursor:pointer}
.body{display:block;margin-top:5px;white-space:pre-wrap;overflow-wrap:anywhere}
.scroll{overflow:auto}
th,td{white-space:nowrap;padding:10px 14px;text-align:left;border-bottom:1px solid #e7edf5}
</style>
