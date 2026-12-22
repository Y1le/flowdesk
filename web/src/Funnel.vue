<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,go,projectApi} from './client'
import {saveCsv} from './chatCommon'

const owner=computed(()=>state.project?.role==='owner')
const data=ref(null),loading=ref(false),error=ref(''),from=ref(''),to=ref('')
const stage=ref(1),lost=ref(false),page=ref(1)
const first=ref(false),exporting=ref(false)
const firstTitle=computed(()=>t('首次咨询成交客户','First-session buyers'))
const names=computed(()=>[
 t('接入客户','Customers served'),t('访客发消息','Visitor message'),t('有效咨询（人工回复）','Valid inquiry (human reply)'),
 t('客户回聊','Customer returned'),t('回聊后成交客户','Converted after return')
])
const definitions=computed(()=>[
 t('区间内开始过接待的网站客户，同一客户仅计一次。','Website customers with a session starting in the period, counted once.'),
 t('至少有一条非空访客来信。','At least one nonblank incoming message.'),
 t('来信后同一接待段有人工公开回复，排除自动回复与备注。','A public human reply after the inquiry in the same session. Automated replies and notes are excluded.'),
 t('已回复的接待段关闭后，客户再次来信触发重开。','A visitor message reopened the conversation after the answered session closed.'),
 t('回聊后同一会话有订单首次付款，当前仍为已付款或已履约。','An order on that conversation first reached paid after the return and remains paid or fulfilled.')
])
const stamp=computed(()=>new Intl.DateTimeFormat('sv-SE',{timeZone:state.project.timezone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'}))
const when=value=>value?stamp.value.format(new Date(value)):'—'
const percent=n=>n==null?'—':n.toFixed(2)+'%'
const overall=computed(()=>{
 const rows=data.value?.stages
 return rows?.[0].customers?percent(rows[4].customers/rows[0].customers*100):'—'
})
let request=0,range={}
async function load(){
 const seq=++request
 if(!owner.value)return
 loading.value=true;error.value=''
 try{
  const q=new URLSearchParams({...range,stage:String(stage.value),lost:lost.value?'1':'0',first:first.value?'1':'0',page:String(page.value)})
  const next=await projectApi('/reports/funnel?'+q)
  if(seq!==request)return
  if(next.stages?.length!==5)throw new Error()
  data.value=next
  if(!range.from){from.value=next.from;to.value=next.to;range={from:next.from,to:next.to}}
  if(page.value>1&&!next.items.length){page.value=1;return load()}
 }catch(e){
  if(seq===request){
   data.value=null
   error.value=e.status===400?t('检查日期顺序，最多选择 366 天。','Check dates and choose up to 366 days.'):t('读取失败，请重试。','Could not load the funnel. Try again.')
  }
 }finally{if(seq===request)loading.value=false}
}
function choose(index,drop=false,initial=false){
 first.value=initial;stage.value=index;lost.value=drop;page.value=1;load()
}
function apply(){range={from:from.value,to:to.value};choose(1)}
function recent(days){
 const end=when(new Date()).slice(0,10)
 const d=new Date(end+'T00:00:00Z')
 d.setUTCDate(d.getUTCDate()-days+1)
 from.value=d.toISOString().slice(0,10);to.value=end;apply()
}
function open(id){state.selected=id;go('/chat')}
function download(){
 const d=data.value
 const head=[t('开始日','From'),t('结束日','Through'),t('时区','Time zone'),t('阶段','Stage'),t('去重客户','Customers'),t('上一阶段','Previous count'),t('逐级转化','Step rate'),t('未进入本阶段','Lost at step')]
 saveCsv('funnel-'+d.from+'-'+d.to,[head,...d.stages.map(r=>[d.from,d.to,d.timezone,names.value[r.stage-1],r.customers,r.previous??'—',percent(r.rate),r.lost??'—']),[d.from,d.to,d.timezone,firstTitle.value,d.first_customers,'—','—','—']])
}
async function exportFirst(){
 if(exporting.value)return
 exporting.value=true
 const id=request
 try{
  const d=await projectApi('/reports/funnel?'+new URLSearchParams({...range,first:'1',export:'1'}))
  if(id!==request)return
  const head=[t('时区','Time zone'),t('客户 ID','Customer ID'),t('客户','Customer'),t('接待段 ID','Session ID'),names.value[1],names.value[2],t('首次咨询付款时间','First session payment'),t('订单 ID','Order ID')]
  saveCsv('first-sales-'+d.from+'-'+d.to,[head,...d.items.map(r=>[d.timezone,r.contact_id,r.name,r.reply_session,when(r.inquiry_at),when(r.reply_at),when(r.first_paid_at),r.first_order_id])])
 }catch{if(id===request)error.value=t('导出失败，请重试。','Export failed. Try again.')}
 finally{exporting.value=false}
}
watch([owner,()=>state.project?.id,()=>state.project?.timezone],()=>{
 data.value=null;from.value='';to.value='';range={};choose(1)
},{immediate:true})
watch(()=>state.version,load)
onBeforeUnmount(()=>request++)
</script>
<template>
 <section class="funnel">
  <header><h2>{{t('转化漏斗','Conversion funnel')}}</h2><small>{{t('网站客服','Website chat')}} · {{state.project.timezone}}</small></header>
  <div v-if="!owner" class="panel">{{t('仅项目所有者可访问转化漏斗。','Only project owners can view the conversion funnel.')}}</div>
  <template v-else>
   <form class="panel tools" @submit.prevent="apply">
    <button type="button" class="btn" @click="recent(7)">{{t('近 7 天','Last 7 days')}}</button>
    <button type="button" class="btn" @click="recent(30)">{{t('近 30 天','Last 30 days')}}</button>
    <label>{{t('开始日','From')}}<input type="date" v-model="from" class="field" required></label>
    <label>{{t('结束日','Through')}}<input type="date" v-model="to" class="field" required></label>
    <button class="btn primary" :disabled="loading">{{t('查询','Apply')}}</button>
   </form>
   <p class="error" v-if="error" role="alert">{{error}}</p>
   <p v-if="!data&&loading" role="status">{{t('读取中…','Loading…')}}</p>
   <template v-if="data">
    <div class="panel">
     <header>
      <h3>{{t('回聊后成交占接入客户比例','Customers converted after return / all served')}} · <b>{{overall}}</b></h3>
      <button class="btn" @click="download"><i class="ri-download-line"></i>{{t('导出汇总 CSV','Export summary CSV')}}</button>
     </header>
     <p class="meta">{{data.from}} — {{data.to}} · {{t('统计截至','As of')}} {{when(data.as_of)}}</p>
     <p>{{t('各阶段逐级包含，转化率以上一阶段去重客户数为分母。留资和意向阶段暂无数据源，未列入。','Each stage is a subset of the previous one. Rates use distinct customers in the previous stage. Lead capture and intent lack data sources.')}}</p>
     <div class="steps">
      <div class="step labels"><span>{{t('阶段','Stage')}}</span><span>{{t('去重客户','Customers')}}</span><span>{{t('逐级转化','Step rate')}}</span><span>{{t('未进入本阶段','Lost at step')}}</span></div>
      <div class="step" v-for="r in data.stages" :key="r.stage">
       <button type="button" :class="{active:!first&&!lost&&stage===r.stage}" @click="choose(r.stage)">{{names[r.stage-1]}}</button>
       <button type="button" class="bar" @click="choose(r.stage)" :aria-label="names[r.stage-1]+' '+r.customers">
        <i :style="{width:(data.stages[0].customers?r.customers/data.stages[0].customers*100:0)+'%'}"></i>
        <strong>{{r.customers}}</strong>
       </button>
       <strong>{{percent(r.rate)}}</strong>
       <button v-if="r.stage>1" class="loss" :disabled="!r.lost" :class="{active:lost&&stage===r.stage-1}" @click="choose(r.stage-1,true)">{{r.lost}}</button>
       <span v-else>—</span>
      </div>
     </div>
     <details>
      <summary>{{t('统计口径与时间顺序','Definitions and event order')}}</summary>
      <ol><li v-for="(v,i) in definitions" :key="i"><strong>{{names[i]}}</strong> · {{v}}</li></ol>
      <p>{{t('所有步骤必须在所选日期内依序发生。未进入下一阶段表示区间内没有匹配记录，无法由此判断原因。','Steps must occur in sequence within the selected dates. Drop-off means no matching next step was recorded in the period. The cause is unknown.')}}</p>
     </details>
    </div>
    <div class="panel">
     <header>
      <h3>{{firstTitle}} · <b>{{data.first_customers}}</b></h3>
      <button class="btn" :disabled="loading" @click="choose(1,false,true)">{{t('查看首次成交明细','View first-session sales')}}</button>
      <button class="btn" :disabled="loading||exporting||!data.first_customers" @click="exportFirst">{{t('导出首次成交 CSV','Export first-session CSV')}}</button>
     </header>
     <p class="meta">{{t('仅统计项目内该客户历史首次接待中，人工回复后、结束前付款且未退款的订单，每人计一次。首次咨询成交不计入漏斗末级，若客户回聊后另有付款，可分别计入两处。','Counts each customer once for a non-refunded payment after a human reply and before their first-ever session ends. Only a separate payment after returning can also qualify them for the final funnel stage.')}}</p>
    </div>
    <div class="panel">
     <header>
      <h3>{{first?firstTitle:names[stage-1]}} <template v-if="lost">· {{t('未进入','Did not reach')}} {{names[stage]}}</template> · {{data.total}}</h3>
      <button class="btn" @click="choose(1)">{{t('全部客户','All customers')}}</button>
     </header>
     <p class="meta">{{t('点击阶段或流失人数查看客户及各阶段首次达成时间。','Select a stage or drop-off count to inspect customers and first qualifying times.')}}</p>
     <div class="scroll" v-if="data.total&&!loading">
      <table>
       <thead><tr><th>{{t('客户','Customer')}}</th><th v-for="name in first?names.slice(0,3):names" :key="name">{{name}}</th><th v-if="first">{{t('首次咨询付款时间','First session payment')}}</th><th>{{t('订单 ID','Order ID')}}</th></tr></thead>
       <tbody><tr v-for="r in data.items" :key="r.contact_id">
        <td><button class="blue" :title="r.contact_id" @click="open(r.conversation_id)">{{r.name}} · {{r.contact_id.slice(0,6)}}</button></td>
        <td>{{when(r.entered_at)}}</td><td>{{when(r.inquiry_at)}}</td><td :title="r.reply_session">{{when(r.reply_at)}}</td>
        <template v-if="first"><td>{{when(r.first_paid_at)}}</td><td>{{r.first_order_id}}</td></template>
        <template v-else><td :title="r.return_session">{{when(r.return_at)}}</td><td>{{when(r.paid_at)}}</td><td>{{r.order_id||'—'}}</td></template>
       </tr></tbody>
      </table>
     </div>
     <p v-else class="meta">{{loading?t('读取中…','Loading…'):t('暂无匹配客户','No matching customers')}}</p>
     <footer v-if="data.total>25">
      <button class="btn" :disabled="loading||page===1" @click="page--;load()">{{t('上一页','Previous')}}</button>
      {{page}} / {{Math.ceil(data.total/25)}}
      <button class="btn" :disabled="loading||page*25>=data.total" @click="page++;load()">{{t('下一页','Next')}}</button>
     </footer>
    </div>
   </template>
  </template>
 </section>
</template>
<style scoped>
.funnel,.panel{display:grid;grid-template-columns:minmax(0,1fr);gap:14px;font-size:14px;color:#263852}
.panel{background:white;border-radius:12px;padding:18px;border:1px solid #e6ebf3}
header,footer,.tools{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
header{justify-content:space-between}footer{justify-content:flex-end}.tools{align-items:flex-end}
h2,h3,p{margin:0}h2{font-size:19px}h3{font-size:16px}h3 b{color:#245bc4}
p,li{line-height:1.6}.meta,small,label,.labels{color:#607089;font-size:13px}
label{display:grid;gap:6px;min-width:0}.field{min-width:0}
.steps{display:grid;gap:8px}.step{display:grid;grid-template-columns:1.4fr 3fr 1fr 1fr;align-items:center;text-align:center;gap:8px}
.step>:first-child{text-align:left;overflow-wrap:anywhere}.step button{padding:8px;font:inherit}
.step button.active{border-radius:8px;background:#ecf3ff;color:#1e52b3;font-weight:600}
.bar{position:relative;min-height:42px;background:#f3f6fb;border-radius:7px;overflow:hidden}
.bar i{position:absolute;inset:0;margin:auto;background:#b2d3ff;border-radius:6px}
.bar strong{position:relative;color:#103c86}.loss,.blue,summary{color:#245bc4;cursor:pointer}
.loss:disabled{color:#718096;cursor:default}.scroll{overflow:auto;max-height:50vh}.error{color:#bf2b4c}
table{width:100%;border-spacing:0;font-size:13px;text-align:left}
th,td{padding:12px;border-bottom:1px solid #e8edf4;white-space:nowrap}th{position:sticky;top:0;background:#f6f8fc}
@media(max-width:680px){.panel{padding:12px}.tools label{flex:1 1 120px}.step{grid-template-columns:1.3fr 1fr 1fr 1fr;font-size:12px;gap:3px}.step button{padding:6px 0}}
</style>
