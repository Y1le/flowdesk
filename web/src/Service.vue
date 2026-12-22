<script setup>
import {computed,ref,watch,onBeforeUnmount} from 'vue'
import {state,t,go,projectApi,formatTime,toast} from './client.js'
import {subpaths} from './menu'
import {titles,sections} from './nav.js'
const isOrder=computed(()=>state.route==='/customer/orders')
const apiPath=computed(()=>isOrder.value?'/orders':'/tickets')
const menu=computed(()=>subpaths(sections.flatMap(g=>g.items).find(i=>i.path==='/customer/list'),state.menu))
const statuses=computed(()=>isOrder.value?['pending','paid','fulfilled','cancelled','refunded']:['pending','processing','completed','closed'])
const after={paid:['fulfilled','refunded'],fulfilled:['refunded'],processing:['completed','closed'],completed:['closed','processing'],closed:['processing']}
const records=ref([]),people=ref([]),history=ref([]),query=ref(''),filter=ref(''),error=ref(''),busy=ref(false)
const draft=ref(null),editing=ref(null),failed=ref(false),fetching=ref(false)
const next=computed(()=> {
  const v=editing.value.status
  return [v,...(v==='pending'?(isOrder.value?['paid','cancelled']:['processing','closed']):(after[v]||[]))]
})
const label=v=>({
 pending:isOrder.value?t('待付款','Awaiting payment'):t('待处理','Pending'),
 processing:t('处理中','In progress'),completed:t('已完成','Completed'),closed:t('已关闭','Closed'),
 paid:t('已付款','Paid'),fulfilled:t('已履约','Fulfilled'),cancelled:t('已取消','Cancelled'),refunded:t('已退款','Refunded')
})[v]
const matches=computed(()=>records.value.filter(r=>[r.customer,r.title,r.external_ref,r.id,r.note,r.progress,r.platform].join(' ').toLowerCase().includes(query.value.trim().toLowerCase())))
const visible=computed(()=>matches.value.filter(r=>!filter.value||filter.value===r.status))
const newLabel=computed(()=>isOrder.value?t('新建订单','New order'):t('新建工单','New ticket'))
const locale=computed(()=>state.lang==='zh'?'zh-CN':'en')
const currencies=['CNY','USD','EUR','GBP','HKD','AUD','SGD','CAD','JPY','KRW','INR','THB']
const fraction=currency=>new Intl.NumberFormat('en',{style:'currency',currency}).resolvedOptions().maximumFractionDigits
function displayPrice(v){
  const fmt=new Intl.NumberFormat(locale.value,{style:'currency',currency:v.currency,currencyDisplay:'code'})
  return fmt.format(v.amount_minor/10**fraction(v.currency))
}
function openChat(id){state.selected=id;go('/chat')}
let counter=0, detailRequest=0
async function load(){
 const no=++counter
 fetching.value=true
 try{
  const [items,contacts]=await Promise.all([projectApi(apiPath.value),projectApi('/conversations')])
  if(no!==counter)return
  records.value=items;people.value=contacts;failed.value=false
 }catch{
  if(no!==counter)return
  records.value=[];people.value=[];failed.value=true;close()
 }finally{if(no===counter)fetching.value=false}
}
function close(){detailRequest++;draft.value=null;editing.value=null;history.value=[];error.value=''}
function start(){
 close()
 draft.value={request_id:crypto.randomUUID(),conversation_id:people.value.length===1?people.value[0].id:'',title:'',note:'',platform:'',external_ref:'',currency:'CNY',amount:''}
}
async function edit(v){
 close()
 editing.value=v
 draft.value={status:v.status,detail:''}
 const seq=++detailRequest
 try{const list=await projectApi(apiPath.value+'/'+v.id+'/history');if(detailRequest===seq)history.value=list}
 catch{if(detailRequest===seq)error.value=t('无法读取历史记录','History unavailable')}
}
function toMinor(amount,currency){
 const [whole,decimal='']=amount.split('.'),digits=fraction(currency)
 if(!/^\d+(\.\d+)?$/.test(amount)||decimal.length>digits)return 0
 const n=Number(whole+decimal.padEnd(digits,'0'))
 return Number.isSafeInteger(n)&&n>0?n:0
}
async function submit(){
 if(busy.value)return
 const item=editing.value,x=draft.value
 const request=detailRequest
 error.value=''
 let path=apiPath.value,payload
 if(item){
   path+='/'+item.id
   payload={status:x.status,version:item.version,detail:x.detail}
 }else{
   payload={title:x.title,note:x.note,request_id:x.request_id,conversation_id:x.conversation_id}
   if(isOrder.value){
     const amount=toMinor(x.amount.trim(),x.currency)
     if(!amount){error.value=t('请输入有效金额，检查币种小数位。','Check amount and currency precision.');return}
     Object.assign(payload,{platform:x.platform,external_ref:x.external_ref,amount_minor:amount,currency:x.currency})
   }
 }
 busy.value=true
 try{
   await projectApi(path,item?'PATCH':'POST',payload)
   if(detailRequest!==request)return
   close();query.value='';filter.value='';await load();toast(t('已保存','Saved'))
 }catch(e){
   if(detailRequest!==request)return
   error.value=e.message==='Duplicate order number'?t('该平台订单号已登记','Order number already recorded'):
   e.status===409?t('记录已变更，请关闭窗口再重新打开。','Record changed. Close and reopen it.'):
   t('保存失败，请检查填写内容和项目权限。','Save failed. Check inputs and access.')
   if(item&&e.status===409)await load()
 }finally{busy.value=false}
}
watch(apiPath,()=>{close();query.value='';filter.value='';records.value=[];people.value=[];load()},{immediate:true})
watch(()=>state.version,load)
onBeforeUnmount(()=>{counter++;detailRequest++})
</script>
<template>
 <div class="crm">
  <nav v-if="menu.length">
   <small>{{t('客户管理','Customers')}}</small>
   <button v-for="url in menu" :key="url" :class="{active:state.route===url}" @click="go(url)">
    <i class="ri-contacts-book-line"></i> {{titles()[url]}}
   </button>
  </nav>
  <section>
   <header><h2>{{titles()[state.route]}}</h2>
    <button class="btn primary" @click="start" :disabled="failed||fetching&&!people.length"><i class="ri-add-line"></i>{{newLabel}}</button>
   </header>
   <div class="filters">
    <input class="field search" v-model="query" :placeholder="t('搜索客户、编号或内容','Search customer, ID or text')">
    <button class="btn" @click="query='';filter=''">{{t('重置','Reset')}}</button>
    <button class="btn" @click="load"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
   </div>
   <div class="tabs">
    <button v-for="key in ['',...statuses]" :key="key" :class="{active:key===filter}" @click="filter=key">
      {{key?label(key):t('全部','All')}} <b>{{matches.filter(r=>!key||key===r.status).length}}</b>
    </button>
   </div>
   <div class="grid">
    <table>
     <thead><tr>
      <th>{{isOrder?t('订单号','Order ID'):t('工单号','Ticket ID')}}</th><th>{{t('关联客户','Customer')}}</th>
      <th>{{isOrder?t('订单名称','Order'):t('问题摘要','Issue')}}</th>
      <th>{{t('状态','Status')}}</th>
      <template v-if="isOrder"><th>{{t('平台','Platform')}}</th><th>{{t('订单金额','Order value')}}</th></template>
      <th v-else>{{t('最新进展','Latest update')}}</th>
      <th>{{t('创建人','Created by')}}</th><th>{{t('更新时间','Updated')}}</th><th>{{t('操作','Actions')}}</th>
     </tr></thead>
     <tbody><tr v-for="r in visible" :key="r.id">
       <td :title="r.id">{{r.external_ref||r.id.slice(0,10)}}</td>
       <td><button class="text" @click="openChat(r.conversation_id)">{{r.customer}}</button></td>
       <td :title="r.title">{{r.title}}</td>
       <td><span class="tag" :class="r.status">{{label(r.status)}}</span></td>
       <template v-if="isOrder"><td>{{r.platform||'–'}}</td><td>{{displayPrice(r)}}</td></template>
       <td v-else :title="r.progress">{{r.progress||'–'}}</td>
       <td>{{r.creator}}</td><td>{{formatTime(r.updated_at)}}</td>
       <td><button class="text" @click="edit(r)">{{t('查看 / 更新','Details')}}</button></td>
     </tr></tbody>
    </table>
   </div>
   <div v-if="!visible.length" class="empty">
     <i :class="isOrder?'ri-bill-line':'ri-coupon-line'"></i>
     {{failed?t('读取失败，请刷新。','Unable to load. Refresh to retry.'):fetching?t('读取中…','Loading…'):t('暂无数据','No records')}}
   </div>
  </section>
  <div class="overlay" v-if="draft" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
   <form role="dialog" aria-modal="true" @submit.prevent="submit">
    <header><h3>{{editing?editing.title:newLabel}}</h3><button type="button" class="btn" :disabled="busy" @click="close" :aria-label="t('关闭','Close')"><i class="ri-close-line"></i></button></header>
    <p v-if="isOrder" class="hint">{{t('仅登记客户订单，不会收款、退款或变更项目积分。','Records a customer sale only. No payment, refund or credit transfer will occur.')}}</p>
    <div v-if="!editing&&!people.length" class="empty">
     {{t('请先通过访客聊天建立客户会话。','Start a chat to create your first customer.')}}
     <button type="button" class="btn primary" @click="go('/chat')">{{t('前往聊天','Open chat')}}</button>
    </div>
    <template v-else>
     <template v-if="!editing">
      <label>{{t('关联客户','Customer')}}
       <select class="field" required v-model="draft.conversation_id"><option value="">{{t('选择客户','Select customer')}}</option>
        <option v-for="v in people" :key="v.id" :value="v.id">{{v.name}} · {{v.email||v.id.slice(0,8)}}</option>
       </select>
      </label>
      <label>{{isOrder?t('订单名称','Order name'):t('问题摘要','Issue')}}<input class="field" required maxlength="180" v-model.trim="draft.title"></label>
      <template v-if="isOrder">
       <div class="pair">
        <label>{{t('平台','Platform')}}<input class="field" maxlength="80" v-model.trim="draft.platform"></label>
        <label>{{t('平台订单号','External order ID')}}<input class="field" maxlength="120" v-model.trim="draft.external_ref"></label>
       </div>
       <div class="pair">
        <label>{{t('币种','Currency')}}<select class="field" v-model="draft.currency"><option v-for="c in currencies" :key="c">{{c}}</option></select></label>
        <label>{{t('订单金额','Order value')}}<input class="field" inputmode="decimal" required v-model="draft.amount" placeholder="0.00"></label>
       </div>
      </template>
      <label>{{t('备注','Notes')}}<textarea class="field" maxlength="2000" v-model="draft.note"></textarea></label>
     </template>
     <template v-else>
      <div>{{editing.customer}} · {{isOrder?displayPrice(editing):editing.id.slice(0,10)}} · {{formatTime(editing.created_at)}}</div>
      <label>{{t('状态','Status')}}<select class="field" v-model="draft.status"><option v-for="s in next" :key="s" :value="s">{{label(s)}}</option></select></label>
      <label>{{t('补充进展','Add an update')}}<textarea class="field" maxlength="2000" :required="draft.status===editing.status" v-model="draft.detail"></textarea></label>
      <details open><summary>{{t('变更记录','History')}}</summary>
       <article v-for="h in history" :key="h.version"><b>{{label(h.status)}}</b> · {{h.author}} · {{formatTime(h.created_at)}}<div>{{h.detail}}</div></article>
      </details>
     </template>
     <p v-if="error" role="alert">{{error}}</p>
     <footer><button type="button" :disabled="busy" class="btn" @click="close">{{t('取消','Cancel')}}</button><button :disabled="busy" class="btn primary">{{t('保存','Save')}}</button></footer>
    </template>
   </form>
  </div>
 </div>
</template>
<style scoped>
.crm{display:flex;height:100%;min-width:0;gap:6px;color:#1e293b;font-size:14px}
nav,section{border-radius:14px;background:#fff}
nav{width:216px;flex:none;background:#f9fbfe;padding:18px 8px}
nav small{color:#64748b;padding:0 12px;display:block;margin-bottom:12px}
nav button,.tabs button,.text{border:0;background:none;font:inherit;cursor:pointer}
nav button{width:100%;text-align:left;color:#475569;padding:11px 13px;border-radius:8px}
nav i{margin-right:7px}
nav button:hover,.tabs button:hover{background:#f5f8fc}
nav .active{background:#eff6ff;color:#2563eb;font-weight:600}
section{min-width:0;flex:1;overflow:auto;padding:20px}
header,.filters,.tabs,footer,.pair{display:flex;align-items:center;gap:10px}
header{justify-content:space-between;margin-bottom:18px}
h2,h3,p{margin:0;overflow-wrap:anywhere}h2{font-size:18px}
.filters{flex-wrap:wrap}.search{width:min(340px,100%)}
.tabs{gap:18px;margin:10px 0 12px;border-bottom:1px solid #e6ebf3;overflow:auto}
.tabs button{padding:10px 0;border-bottom:2px solid transparent;color:#526175;white-space:nowrap}
.tabs b{font-size:12px;margin-left:4px}
.tabs .active{color:#2563eb;border-color:#2563eb}
.grid{overflow:auto;border-radius:10px;border:1px solid #edf0f4}
table{border-collapse:collapse;font-size:13px;white-space:nowrap;width:100%;text-align:left}
th,td{padding:13px;max-width:235px;overflow:hidden;text-overflow:ellipsis}
td{border-top:1px solid #edf0f4}
th{background:#f8fafc;color:#64748b;font-weight:500}
.text{color:#2563eb;padding:0}
.tag{background:#f1f5f9;border-radius:6px;padding:4px 8px;color:#475569}
.pending{background:#fffbeb;color:#92400e}.processing{background:#eff6ff;color:#2563eb}
.completed,.paid,.fulfilled{background:#ecfdf5;color:#047857}
.empty{display:grid;justify-items:center;color:#64748b;padding:55px 12px;gap:14px}
.empty i{font-size:30px;color:#aabacd}
.overlay{position:fixed;inset:0;z-index:80;background:#0f172a59;display:grid;place-items:center;padding:14px}
form{width:min(500px,100%);max-height:90dvh;overflow:auto;padding:22px;background:white;border-radius:16px;box-shadow:0 12px 40px #10284722}
label{display:grid;gap:6px;margin-top:13px;font-size:13px;font-weight:500}
.pair label{flex:1;min-width:0}
.field{font-weight:400;min-width:0}
textarea.field{padding:8px 10px;height:82px;resize:vertical}
.hint{background:#eff6ff;color:#255bbb;border-radius:8px;padding:9px 12px;font-size:13px}
details{margin-top:14px;color:#475569;font-size:13px}
summary{cursor:pointer}article{border-top:1px solid #edf1f4;margin-top:9px;padding-top:9px;overflow-wrap:anywhere}
article div{white-space:pre-wrap;margin-top:5px}
footer{justify-content:flex-end;margin-top:18px}
p[role=alert]{color:#b91c1c;margin-top:10px}
@media(max-width:940px){
 .crm{flex-direction:column}nav{display:flex;gap:4px;overflow:auto;width:auto;padding:6px}
 nav small,nav i{display:none}nav button{font-size:13px;width:auto;white-space:nowrap;padding:8px}
 section{padding:14px}.search{flex:1;min-width:108px;max-width:340px}
}
</style>
