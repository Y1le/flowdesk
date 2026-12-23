<script setup>
import {computed,ref,watch,onBeforeUnmount} from 'vue'
import {state,t,go,projectApi,formatTime,toast} from './client.js'
import {saveCsv,clientID} from './chatCommon.js'

const isOrder=computed(()=>state.route==='/customer/orders')
const owner=computed(()=>state.project?.role==='owner')
const apiPath=computed(()=>isOrder.value?'/orders':'/tickets')
const statuses=computed(()=>isOrder.value?['pending','paid','fulfilled','cancelled','refunded']:['pending','processing','completed','closed'])
const after={paid:['fulfilled','refunded'],fulfilled:['refunded'],processing:['completed','closed'],completed:['closed','processing'],closed:['processing']}
const next=computed(()=>{
  const v=editing.value.status
  return [v,...(v==='pending'?(isOrder.value?['paid','cancelled']:['processing','closed']):(after[v]||[]))]
})
const label=v=>({
 pending:isOrder.value?t('待付款','Awaiting payment'):t('待处理','Pending'),
 processing:t('处理中','In progress'),completed:t('已完成','Completed'),closed:t('已关闭','Closed'),today:t('今日新增','New today'),
 paid:t('已付款','Paid'),fulfilled:t('已履约','Fulfilled'),cancelled:t('已取消','Cancelled'),refunded:t('已退款','Refunded')
})[v]
const newLabel=computed(()=>isOrder.value?t('新建订单','New order'):t('新建工单','New ticket'))
const columns=computed(()=>isOrder.value
 ? [t('订单号','Order ID'),t('关联客户','Customer'),t('订单名称','Order name'),t('订单状态','Order status'),t('平台','Platform'),t('订单金额','Order value'),t('支付金额','Amount paid'),t('备注','Notes'),t('图片','Image'),t('创建人','Created by'),t('创建时间','Created')]
 : [t('工单号','Ticket ID'),t('问题摘要','Issue'),t('提交人','Submitted by'),t('状态','Status'),t('最新进展','Latest update'),t('创建时间','Created'),t('更新时间','Updated')])
const currencies=['CNY','USD','EUR','GBP','HKD','AUD','SGD','CAD','JPY','KRW','INR','THB']
const fraction=currency=>new Intl.NumberFormat('en',{style:'currency',currency}).resolvedOptions().maximumFractionDigits
function decimal(minor,currency){
 const digits=fraction(currency),text=String(minor).padStart(digits+1,'0')
 return digits?text.slice(0,-digits)+'.'+text.slice(-digits):text
}
function displayPrice(v,minor=v.amount_minor){
 return v.currency+' '+decimal(minor,v.currency)
}
function openChat(id){state.selected=id;go('/chat')}
const imageURL=id=>'/api/projects/'+state.project.id+'/materials/'+encodeURIComponent(id)+'/download'

const blank=()=>({number:'',customer:'',title:'',status:'',platform:'',start:'',end:'',q:''})
const filters=ref(blank()),applied=ref(blank()),page=ref(1),total=ref(0),size=ref(20)
const changedFilters=computed(()=>Object.keys(filters.value).some(k=>filters.value[k]!==applied.value[k]))
const pages=computed(()=>Math.max(1,Math.ceil(total.value/size.value)))
const records=ref([]),summary=ref({}),failed=ref(false),fetching=ref(false)
const canExport=ref(false),exporting=ref(false)
const draft=ref(null),editing=ref(null),error=ref(''),busy=ref(false)
const people=ref([]),history=ref([]),images=ref([]),imagePage=ref(1),imageCount=ref(0)
const targets=ref(null),loadingDetail=ref(false)
let counter=0,detailRequest=0,materialRequest=0
async function load(target=page.value){
 const no=++counter
 fetching.value=true
 try{
  const params=new URLSearchParams({...applied.value,page:target})
  const [data,rights]=await Promise.all([
   projectApi(apiPath.value+'/search?'+params),
   isOrder.value?projectApi('/permissions'):null
  ])
  if(no!==counter)return
  canExport.value=rights?.export_contacts===true
  total.value=data.total;size.value=data.size
  if(target>pages.value)return load(pages.value)
  page.value=target;records.value=data.items;summary.value=data.summary;failed.value=false
 }catch{
  if(no!==counter)return
  records.value=[];summary.value={};total.value=0;page.value=1
  canExport.value=false;failed.value=true;close()
 }finally{if(no===counter)fetching.value=false}
}
function search(){
 const f=filters.value
 if(f.start&&f.end&&f.start>f.end){toast(t('开始日期不能晚于结束日期','Start date must precede or match end date'));return}
 applied.value={...f}
 return load(1)
}
function reset(){filters.value=blank();return search()}
async function exportOrders(){
 exporting.value=true
 try{
  const rows=await projectApi('/orders/export','POST',applied.value)
  if(!isOrder.value)return
  saveCsv(t('订单','Orders'),[columns.value,...rows.map(r=>[
   r.external_ref||r.id,r.customer,r.title,label(r.status),r.platform,displayPrice(r),displayPrice(r,r.paid_minor),r.note,r.image_name,r.creator,r.created_at
  ])])
 }catch(e){
  toast(e.status===400?t('单次最多导出 5000 条订单，请缩小查询范围。','Narrow your search to 5,000 orders or fewer.'):t('导出失败，请检查权限。','Export failed. Check your permissions.'))
 }finally{exporting.value=false}
}

function close(){
 detailRequest++;materialRequest++
 draft.value=null;editing.value=null;targets.value=null;loadingDetail.value=false
 people.value=[];history.value=[];images.value=[];imagePage.value=1;imageCount.value=0;error.value=''
}
async function loadImages(n){
 const seq=++materialRequest
 try{
  const list=await projectApi('/materials?kind=image&page='+n)
  if(seq!==materialRequest)return
  images.value=list.items;imagePage.value=n;imageCount.value=list.total
  draft.value.image_id=''
 }catch{if(seq===materialRequest)toast(t('无法读取素材库图片','Could not load library images'))}
}
async function start(){
 close()
 const seq=detailRequest
 loadingDetail.value=true
 draft.value={request_id:clientID(),conversation_id:'',title:'',note:'',platform:'',external_ref:'',currency:'CNY',amount:'',image_id:''}
 if(isOrder.value)loadImages(1)
 try{
  const contacts=await projectApi('/conversations')
  if(seq!==detailRequest)return
  people.value=contacts
  if(contacts.length===1)draft.value.conversation_id=contacts[0].id
 }catch{if(seq===detailRequest)error.value=t('无法读取关联客户','Could not load customers')}
 finally{if(seq===detailRequest)loadingDetail.value=false}
}
async function edit(v){
 close()
 editing.value=v
 draft.value={status:v.status,detail:'',paid:isOrder.value?decimal(v.amount_minor,v.currency):''}
 const seq=detailRequest
 try{const list=await projectApi(apiPath.value+'/'+v.id+'/history');if(detailRequest===seq)history.value=list}
 catch{if(detailRequest===seq)error.value=t('无法读取历史记录','History unavailable')}
}
async function conversions(){
 close()
 const seq=detailRequest
 targets.value=[];loadingDetail.value=true
 try{
  const rows=await projectApi('/orders/conversions')
  if(seq===detailRequest)targets.value=rows
 }catch{if(seq===detailRequest)error.value=t('无法读取授权设置','Could not load authorizations')}
 finally{if(seq===detailRequest)loadingDetail.value=false}
}
async function authorize({client_id,client_version,label,destination,version,authorized}){
 const seq=detailRequest
 busy.value=true;error.value=''
 try{
  const rows=await projectApi('/orders/conversions','PUT',{client_id,client_version,label,destination,version,authorized:!authorized})
  if(seq===detailRequest)targets.value=rows
 }catch(e){
  if(seq===detailRequest)error.value=e.status===409?t('回调地址或授权已变更，请重新打开设置。','Callback changed. Reopen settings.'):t('无法修改授权，请检查权限。','Authorization failed. Check your permissions.')
 }finally{busy.value=false}
}
function toMinor(amount,currency){
 const [whole,dec='']=amount.split('.'),digits=fraction(currency)
 if(!/^\d+(\.\d+)?$/.test(amount)||dec.length>digits)return 0
 const n=Number(whole+dec.padEnd(digits,'0'))
 return Number.isSafeInteger(n)&&n>0?n:0
}
async function submit(){
 if(busy.value||loadingDetail.value)return
 const item=editing.value,x=draft.value,request=detailRequest
 error.value=''
 let path=apiPath.value,payload
 if(item){
   path+='/'+item.id
   payload={status:x.status,version:item.version,detail:x.detail}
   if(item.status==='pending'&&x.status==='paid'){
    const paid=toMinor(x.paid.trim(),item.currency)
    if(!paid||paid>item.amount_minor){error.value=t('支付金额须大于零且不超过订单金额。','Payment must be positive and within the order value.');return}
    payload.paid_minor=paid
   }
 }else{
   payload={title:x.title,note:x.note,request_id:x.request_id,conversation_id:x.conversation_id}
   if(isOrder.value){
     const amount=toMinor(x.amount.trim(),x.currency)
     if(!amount){error.value=t('请输入有效金额，检查币种小数位。','Check amount and currency precision.');return}
     Object.assign(payload,{platform:x.platform,external_ref:x.external_ref,amount_minor:amount,currency:x.currency,image_id:x.image_id})
   }
 }
 busy.value=true
 try{
   await projectApi(path,item?'PATCH':'POST',payload)
   if(detailRequest!==request)return
   close();await (item?load():reset());toast(t('已保存','Saved'))
 }catch(e){
   if(detailRequest!==request)return
   error.value=e.message==='Duplicate order number'?t('该平台订单号已登记','Order number already recorded'):
   e.message==='Image not found'?t('图片已失效，请重新选择。','Image unavailable. Choose another image.'):
   e.status===409?t('记录已变更，请关闭窗口再重新打开。','Record changed. Close and reopen it.'):
   t('保存失败，请检查填写内容和项目权限。','Save failed. Check inputs and access.')
   if(item&&e.status===409)await load()
 }finally{busy.value=false}
}
watch([apiPath,()=>state.project?.id],()=>{close();records.value=[];summary.value={};total.value=0;canExport.value=false;reset()},{immediate:true})
watch(()=>state.version,()=>load())
onBeforeUnmount(()=>{counter++;detailRequest++;materialRequest++})
</script>
<template>
 <section class="crm">
  <template v-if="!isOrder">
   <div class="summary">
    <div v-for="key in [...statuses,'today']" :key="key" :class="'card-'+key">
     <span>{{label(key)}}</span>
     <strong>{{summary[key]??0}}</strong>
    </div>
   </div>
   <div class="tabs">
    <button v-for="key in ['',...statuses]" :key="key" :aria-pressed="applied.status===key" @click="filters.status=key;search()">
     {{key?label(key):t('全部','All')}}
    </button>
   </div>
  </template>
  <form class="filters" @submit.prevent="search">
   <template v-if="isOrder">
    <input class="field" v-model.trim="filters.number" maxlength="120" :placeholder="columns[0]" :aria-label="columns[0]">
    <input class="field" v-model.trim="filters.customer" maxlength="100" :placeholder="columns[1]" :aria-label="columns[1]">
    <input class="field" v-model.trim="filters.title" maxlength="180" :placeholder="columns[2]" :aria-label="columns[2]">
    <select class="field" v-model="filters.status" :aria-label="columns[3]" :class="{muted:!filters.status}">
     <option value="">{{columns[3]}}</option>
     <option v-for="s in statuses" :key="s" :value="s">{{label(s)}}</option>
    </select>
    <input class="field" v-model.trim="filters.platform" maxlength="80" :placeholder="columns[4]" :aria-label="columns[4]">
    <label class="date" v-for="key in ['start','end']" :key="key">
     <span :class="{hidden:filters[key]}">{{key==='start'?t('创建时间起','Created from'):t('创建时间止','Created to')}}</span>
     <input type="date" class="field" v-model="filters[key]" :class="{blank:!filters[key]}" :title="state.project?.timezone">
    </label>
   </template>
   <input v-else class="field search" type="search" v-model.trim="filters.q" maxlength="200"
    :placeholder="t('搜索工单号 / 问题内容','Search ticket ID / issue')" :aria-label="t('搜索工单号 / 问题内容','Search ticket ID / issue')">
   <button class="btn primary"><i class="ri-search-line"></i>{{t('查询','Search')}}</button>
   <template v-if="isOrder">
    <button type="button" class="btn" @click="reset">{{t('重置','Reset')}}</button>
    <button type="button" class="btn" :disabled="!canExport||!total||fetching||exporting||changedFilters"
     :title="!canExport?t('需要客户导出权限','Requires contact export permission'):changedFilters?t('请先查询再导出','Run your search before exporting'):t('导出当前查询的全部订单','Export all matching orders')" @click="exportOrders">
     <i class="ri-download-2-line"></i>{{t('导出','Export')}}
    </button>
    <button v-if="owner" type="button" class="btn" @click="conversions"><i class="ri-settings-3-line"></i>{{t('转化回传设置','Conversion settings')}}</button>
   </template>
   <button type="button" class="btn add" @click="start" :disabled="failed"><i class="ri-add-line"></i>{{newLabel}}</button>
  </form>
  <div class="list" :aria-busy="fetching">
   <div class="grid">
    <table>
     <thead><tr>
      <th v-for="name in columns" :key="name" scope="col">{{name}}</th>
      <th scope="col">{{t('操作','Actions')}}</th>
     </tr></thead>
     <tbody>
      <tr v-for="r in records" :key="r.id">
       <td :title="r.id">{{r.external_ref||r.id.slice(0,10)}}</td>
       <td v-if="isOrder"><button class="text" @click="openChat(r.conversation_id)">{{r.customer}}</button></td>
       <td :title="r.title">{{r.title}}</td>
       <td v-if="!isOrder">{{r.creator}}</td>
       <td><span class="tag" :class="r.status">{{label(r.status)}}</span></td>
       <template v-if="isOrder">
        <td>{{r.platform||'–'}}</td>
        <td>{{displayPrice(r)}}</td>
        <td>{{displayPrice(r,r.paid_minor)}}</td>
        <td :title="r.note">{{r.note||'–'}}</td>
        <td><a v-if="r.image_id" :href="imageURL(r.image_id)" download :title="r.image_name"><i class="ri-image-line"></i> {{r.image_name}}</a><span v-else>–</span></td>
        <td>{{r.creator}}</td>
       </template>
       <td v-else :title="r.progress">{{r.progress||'–'}}</td>
       <td>{{formatTime(r.created_at)}}</td>
       <td v-if="!isOrder">{{formatTime(r.updated_at)}}</td>
       <td><button class="text" @click="edit(r)">{{t('查看 / 更新','Details')}}</button></td>
      </tr>
     </tbody>
    </table>
   </div>
   <div v-if="!records.length" class="empty" role="status">
    <i :class="isOrder?'ri-bill-line':'ri-coupon-line'"></i>
    <template v-if="failed">
     {{t('读取失败，请刷新。','Unable to load. Refresh to retry.')}}
     <button class="btn" @click="load()">{{t('刷新','Refresh')}}</button>
    </template>
    <template v-else>{{fetching?t('读取中…','Loading…'):t('暂无数据','No records')}}</template>
   </div>
  </div>
  <div class="pager">
   <span>{{t('共 '+total+' 条',total+' total')}}</span>
   <button class="btn" :disabled="page<=1||fetching" @click="load(page-1)" :aria-label="t('上一页','Previous page')"><i class="ri-arrow-left-s-line"></i></button>
   <b aria-current="page">{{page}}</b>
   <button class="btn" :disabled="page>=pages||fetching" @click="load(page+1)" :aria-label="t('下一页','Next page')"><i class="ri-arrow-right-s-line"></i></button>
  </div>

  <div v-if="targets" class="overlay" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
   <div class="dialog" role="dialog" aria-modal="true" aria-labelledby="conversion-title">
    <header>
     <h3 id="conversion-title">{{t('转化回传设置','Conversion settings')}}</h3>
     <button class="btn" @click="close" :disabled="busy" :aria-label="t('关闭','Close')"><i class="ri-close-line"></i></button>
    </header>
    <p class="hint">{{t('每个地址需单独授权。仅在本地统计授权后首次标记为已付款的订单，不向外部发送数据。','Authorize each destination separately. Only the first payment recorded after authorization counts. Matching is local. No data is sent.')}}</p>
    <p v-if="loadingDetail" class="empty">{{t('读取中…','Loading…')}}</p>
    <p v-else-if="!targets.length&&!error" class="empty">
     {{t('请在开放平台启用应用的事件权限和 HTTPS 回调地址。','Enable event access and an HTTPS callback in Open platform.')}}
     <button class="btn" @click="go('/settings/openapi')">{{t('开放平台','Open platform')}}</button>
    </p>
    <article v-for="item in targets" :key="item.client_id+'-'+item.label">
     <b>{{item.name}} · {{item.label}}</b>
     <div>{{item.destination}}</div>
     <div class="grant">
      <span>{{item.authorized?t('已授权，匹配 '+item.matched+' 笔订单','Authorized, '+item.matched+' orders matched'):t('未授权','Unauthorized')}}</span>
      <button class="btn" :class="{primary:!item.authorized}" :disabled="busy" @click="authorize(item)">
       {{item.authorized?t('撤销授权','Revoke'):t('授权此地址','Authorize destination')}}
      </button>
     </div>
    </article>
    <p v-if="error" role="alert">{{error}}</p>
   </div>
  </div>

  <div class="overlay" v-if="draft" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
   <form class="dialog" role="dialog" aria-modal="true" aria-labelledby="record-title" @submit.prevent="submit">
    <header><h3 id="record-title">{{editing?editing.title:newLabel}}</h3><button type="button" class="btn" :disabled="busy" @click="close" :aria-label="t('关闭','Close')"><i class="ri-close-line"></i></button></header>
    <p v-if="isOrder" class="hint">{{t('仅登记客户订单，不会收款、退款或变更项目积分。','Records a customer sale only. No payment, refund or credit transfer will occur.')}}</p>
    <div v-if="loadingDetail" class="empty">{{t('读取中…','Loading…')}}</div>
    <div v-else-if="!editing&&!people.length" class="empty">
     <p v-if="error" role="alert">{{error}}</p>
     <template v-else>
      {{t('请先通过访客聊天建立客户会话。','Start a chat to create your first customer.')}}
      <button type="button" class="btn primary" @click="go('/chat')">{{t('前往聊天','Open chat')}}</button>
     </template>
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
       <div class="pair materials">
        <label>{{t('图片','Image')}}
         <select class="field" v-model="draft.image_id">
          <option value="">{{t('选择素材库图片（可选）','Library image (optional)')}}</option>
          <option v-for="m in images" :key="m.id" :value="m.id">{{m.name}} · {{m.filename}}</option>
         </select>
        </label>
        <template v-if="imageCount>20">
         <button type="button" class="btn" :disabled="imagePage===1" @click="loadImages(imagePage-1)" :aria-label="t('上一页图片','Previous images')"><i class="ri-arrow-left-s-line"></i></button>
         <button type="button" class="btn" :disabled="imagePage*20>=imageCount" @click="loadImages(imagePage+1)" :aria-label="t('下一页图片','Next images')"><i class="ri-arrow-right-s-line"></i></button>
        </template>
       </div>
      </template>
      <label>{{t('备注','Notes')}}<textarea class="field" maxlength="2000" v-model="draft.note"></textarea></label>
     </template>
     <template v-else>
      <div class="record-info">
       <button type="button" class="text" @click="openChat(editing.conversation_id)">{{editing.customer}}</button>
       · {{editing.external_ref||editing.id}} · {{formatTime(editing.created_at)}}
       <p v-if="isOrder">{{columns[5]}} {{displayPrice(editing)}} · {{columns[6]}} {{displayPrice(editing,editing.paid_minor)}}</p>
      </div>
      <label>{{t('状态','Status')}}<select class="field" v-model="draft.status"><option v-for="s in next" :key="s" :value="s">{{label(s)}}</option></select></label>
      <label v-if="editing.status==='pending'&&draft.status==='paid'">{{t('支付金额','Amount paid')}} ({{editing.currency}})
       <input class="field" inputmode="decimal" required v-model="draft.paid">
      </label>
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
 </section>
</template>
<style scoped>
.crm{display:flex;flex-direction:column;flex:1;height:100%;min-height:0;min-width:0;overflow:auto;background:#fff;border-radius:14px;padding:16px;gap:16px;font-size:14px;color:#303846}
.summary{display:grid;grid-template-columns:repeat(5,minmax(0,1fr));gap:12px}
.summary>div{display:grid;gap:7px;border:1px solid #e8ecf2;border-radius:10px;padding:14px 16px;color:#627084;font-size:13px}
.summary strong{font-size:24px;line-height:1.2;font-variant-numeric:tabular-nums;color:#24324a}
.card-pending strong{color:#d98316}.card-processing strong,.card-today strong{color:#2563eb}.card-completed strong{color:#169865}.card-closed strong{color:#6f7b90}
.tabs,.filters,header,footer,.pair,.grant,.pager{display:flex;align-items:center;gap:10px}
.tabs{gap:24px;overflow:auto;border-bottom:1px solid #e8ecf2;flex:none}
.tabs button{padding:5px 0 12px;border-bottom:2px solid transparent;color:#536178;white-space:nowrap}
.tabs button:hover,.text{color:var(--blue)}
.tabs [aria-pressed=true]{color:var(--blue);border-color:var(--blue);font-weight:500}
.filters{flex-wrap:wrap;gap:10px 12px}
.btn,.field{height:32px;min-height:32px;border-radius:6px;padding:4px 11px;white-space:nowrap;font-weight:400}
.filters>.field,.date{width:148px;min-width:0}
.filters .search{width:min(270px,100%)}
.filters option{color:#334155}
.date{position:relative}
.date .field{width:100%}
.date span{position:absolute;top:50%;transform:translateY(-50%);left:12px;color:#9ca3af;pointer-events:none}
.date:focus-within span,.date .hidden{clip-path:inset(100%)}
.date input.blank:not(:focus){color:transparent}
.date input.blank:not(:focus)::-webkit-calendar-picker-indicator{opacity:.58}
.add{margin-left:auto;border-color:#bad3fc;color:var(--blue)}
.list{flex:1;display:flex;flex-direction:column;min-height:220px}
.grid{overflow:auto;min-height:42px;border-radius:7px 7px 0 0}
table{border-spacing:0;font-size:13px;white-space:nowrap;width:100%;text-align:left}
th,td{height:46px;padding:8px 12px;max-width:220px;overflow:hidden;text-overflow:ellipsis;border-bottom:1px solid #eef1f6;background:white}
th{position:sticky;top:0;background:#f7f8fa;color:#515c6f;font-weight:500;height:42px;z-index:1}
th:last-child,td:last-child{position:sticky;right:0;box-shadow:-5px 0 6px -6px #12264744}
th:last-child{z-index:2}
tbody tr:hover td{background:#f8fbff}
.tag{background:#f1f5f9;border-radius:5px;padding:3px 8px;color:#475569}
.pending{background:#fffbeb;color:#92400e}.processing{background:#eff6ff;color:#2563eb}
.completed,.paid,.fulfilled{background:#ecfdf5;color:#047857}
.empty{display:grid;justify-items:center;align-content:center;color:#8390a3;padding:36px 12px;gap:12px;font-size:14px}
.list .empty{flex:1;border-bottom:1px solid #eef1f6}
.empty i{font-size:42px;color:#c3cfdf}
.pager{flex:none;justify-content:flex-end;font-size:13px;color:#566277;gap:8px}
.pager span{margin-right:6px}
.pager b,.pager .btn{width:32px;height:32px;border-radius:6px;display:grid;place-items:center;padding:0}
.pager b{background:#eff6ff;color:#2563eb;font-weight:500;border:1px solid #a6c8fe}
.overlay{position:fixed;inset:0;z-index:80;background:#0f172a59;display:grid;place-items:center;padding:14px}
.dialog{width:min(500px,100%);min-width:0;max-height:90dvh;overflow:auto;padding:22px;background:white;border-radius:16px;box-shadow:0 12px 40px #10284722}
header,.grant{justify-content:space-between}
header{margin-bottom:18px}
h3,p,.record-info,article{overflow-wrap:anywhere}
.record-info{margin-top:12px;line-height:1.7}
.dialog label{display:grid;gap:6px;margin-top:13px;font-size:13px;font-weight:500;grid-template-columns:minmax(0,1fr)}
.pair label{flex:1;min-width:0}
.materials{align-items:flex-end}
textarea.field{padding:8px 10px;height:82px;resize:vertical;white-space:pre-wrap}
.hint{background:#eff6ff;color:#255bbb;border-radius:8px;padding:9px 12px;font-size:13px;line-height:1.6}
details{margin-top:14px;color:#475569;font-size:13px}
summary{cursor:pointer}article{border-top:1px solid #edf1f4;margin-top:12px;padding-top:12px}
article div{white-space:pre-wrap;margin-top:6px}
footer{justify-content:flex-end;margin-top:18px}
p[role=alert]{color:#b91c1c;margin-top:10px}
@media(max-width:960px){
 .summary{grid-template-columns:repeat(auto-fit,minmax(110px,1fr));gap:8px}
 .summary>div{padding:10px}.summary strong{font-size:21px}
 .tabs{gap:18px}
}
@media(max-width:580px){
 .filters{gap:8px}
 .filters>.field,.date{width:calc(50% - 4px)}
 .filters .search{flex:1;min-width:145px}
 .btn{padding:4px 8px}
 .dialog{padding:16px}
 .summary{grid-template-columns:repeat(2,minmax(0,1fr))}
 .summary>div{display:flex;align-items:center;justify-content:space-between;gap:4px}
 .summary .card-today{grid-column:1/-1}
 th,td{padding:8px}
}
</style>
