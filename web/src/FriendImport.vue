<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { projectApi, state, t } from './client'

const root='/friend-imports'
const owner=computed(()=>state.project?.role==='owner')
const tab=ref('import'), busy=ref(false), error=ref(''), notice=ref('')
const mode=ref('phones'), phones=ref(''), account=ref('')
const csv=ref('phone\n'), consent=ref(false), batch=ref(null), status=ref(''), rowPage=ref(1)
const phone=ref(''), excludeConfirm=ref(false), page=ref(1), list=ref(null)
const accounts=computed(()=>list.value?.accounts||[])
const input=computed(()=>({
 account_id:account.value,
 [mode.value]:mode.value==='phones'?phones.value:csv.value
}))
const ready=computed(()=>mode.value==='phones'?account.value&&phones.value.trim():csv.value.trim()&&csv.value.trim()!=='phone')
const accountLabel=item=>item.account_id?item.account_name+' · '+item.account_id.slice(-6):t('未绑定账号','No account selected')
const waitingLabel=item=>!item.account_id?t('等待授权账号','Awaiting account'):item.account_active?t('等待服务商接入','Awaiting provider'):t('账号授权不可用','Account unavailable')
const statuses=computed(()=>({
 waiting:batch.value?.id?waitingLabel(batch.value):t('可导入','Eligible'),
 duplicate:t('重复号码','Duplicate'), excluded:t('已退订','Opted out'),
 phone:t('号码格式不正确','Invalid number'), columns:t('列数不正确','Wrong column count'),
 failed:t('添加失败','Failed'), unknown:t('结果待核对','Outcome unknown'), added:t('已添加','Added')
}))
const reasons=computed(()=>({
 permission:t('账号权限不足','Account permission denied'),unreachable:t('号码不可达','Unreachable'),
 rejected:t('服务商拒绝','Rejected by provider'),limit:t('超过服务商限额','Provider limit reached')
}))
const totals=computed(()=>{
 const counts={}
 for(const row of batch.value?.rows||[])counts[row.status]=(counts[row.status]||0)+1
 return counts
})
const filtered=computed(()=>batch.value?.rows.filter(row=>!status.value||row.status===status.value)||[])
const date=value=>new Intl.DateTimeFormat(t('zh-CN','en-GB'),{timeZone:state.project?.timezone||'UTC',dateStyle:'medium',timeStyle:'medium'}).format(new Date(value))
let epoch=0
function show(data=null){
 batch.value=data
 consent.value=false
 status.value=''
 rowPage.value=1
}
function change(next){
 tab.value=next
 show()
 error.value=notice.value=''
 phone.value=''
 excludeConfirm.value=false
}
async function run(fn){
 if(busy.value||!owner.value)return
 const id=epoch
 busy.value=true
 error.value=notice.value=''
 try{await fn(()=>epoch===id)}
 catch(e){
  if(id!==epoch)return
  if(e.status===409){
   show()
   error.value=t('账号授权、名单或退订状态有变化，请核对后重新预览。','The account, list or opt-outs changed. Check your selection and preview again.')
   account.value=''
   await history(()=>epoch===id).catch(()=>{if(epoch===id)list.value=null})
  }else if(e.status===400 || e instanceof TypeError && tab.value==='import' && e.message==='csv'){
   if(tab.value==='exclude')error.value=t('请输入有效的国际号码。','Enter a valid international number.')
   else if(mode.value==='phones')error.value=t('请选择账号并输入 1 至 500 行号码，最多 192 KiB。','Choose an account and enter 1 to 500 numbers, up to 192 KiB.')
   else error.value=t('请检查 UTF-8 编码、phone 表头、CSV 引号、行数和文件大小。','Check UTF-8 encoding, phone header, CSV quotes, row count and file size.')
  }else error.value=t('未能完成操作，请核对权限或重试。','Unable to complete this request. Check access or retry.')
 }finally{if(id===epoch)busy.value=false}
}
async function history(valid,next=1){
 const data=await projectApi(root+'?page='+next)
 if(valid()){
  list.value=data
  page.value=next
  if(!accounts.value.some(item=>item.id===account.value))account.value=''
 }
}
function loadFile(event){
 const file=event.target.files?.[0]
 event.target.value=''
 if(!file)return
 show()
 csv.value='phone\n'
 run(async valid=>{
  if(file.size>192*1024)throw new TypeError('csv')
  const bytes=await file.arrayBuffer()
  if(!valid())return
  try{csv.value=new TextDecoder('utf-8',{fatal:true}).decode(bytes)}
  catch{throw new TypeError('csv')}
 })
}
async function preview(valid){
 if(!ready.value)return
 const data=await projectApi(root+'/preview','POST',input.value)
 if(valid()){
  show(data)
  if(data.id)clearInput()
 }
}
function clearInput(){
 phones.value=''
 csv.value='phone\n'
}
async function save(valid){
 if(!consent.value||!batch.value?.preview)return
 const data=await projectApi(root,'POST',{...input.value,preview:batch.value.preview,authorized:true})
 if(!valid())return
 show(data)
 clearInput()
 await history(valid)
}
async function detail(valid,id){
 const data=await projectApi(root+'/'+id)
 if(valid())show(data)
}
async function exclude(valid){
 if(!excludeConfirm.value)return
 await projectApi(root+'/exclude','POST',{phone:phone.value})
 if(!valid())return
 phone.value=''
 excludeConfirm.value=false
 notice.value=t('已登记。该号码已从待处理名单排除。','Opt-out recorded. This number is excluded from waiting lists.')
 await history(valid)
}
watch([()=>state.project?.id,()=>state.user?.id,owner],()=>{
 epoch++
 busy.value=false
 list.value=null
 clearInput()
 mode.value='phones'
 account.value=''
 change('import')
 run(history)
},{immediate:true})
onBeforeUnmount(()=>epoch++)
</script>

<template>
 <section class="card friends">
  <header><h3>{{t('批量添加好友','Batch add friends')}}</h3></header>
  <p v-if="!owner" role="alert">{{t('仅项目管理员可操作。','Only project owners have access.')}}</p>
  <template v-else>
   <p class="notice">{{t('尚未接入添加好友服务。确认后仅保存名单，不会添加好友、发送消息、创建客户或扣费。','The friend request service is offline. Confirming only saves the list. No requests, messages, contacts or charges are created.')}}</p>
   <nav>
    <button class="btn" :aria-pressed="tab==='import'" :disabled="busy" @click="change('import')">{{t('导入名单','Import')}}</button>
    <button class="btn" :aria-pressed="tab==='history'" :disabled="busy" @click="change('history');run(history)">{{t('导入记录','Batches')}} {{list?.total??''}}</button>
    <button class="btn" :aria-pressed="tab==='exclude'" :disabled="busy" @click="change('exclude')">{{t('退订登记','Opt-outs')}} {{list?.exclusions??''}}</button>
   </nav>
   <p v-if="error" role="alert">{{error}}</p>
   <p v-if="notice" role="status">{{notice}}</p>
   <p v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
   <form v-if="tab==='exclude'" @submit.prevent="run(exclude)">
    <h4>{{t('登记 WhatsApp 加好友退订','Register a WhatsApp opt-out')}}</h4>
    <p>{{t('立即排除本项目当前等待和以后导入的相同号码。此操作无法在本页撤销，也无法撤回已发出的请求。','Exclude the number from this project’s waiting and future lists. This page cannot undo the opt-out or retract existing requests.')}}</p>
    <label>{{t('国际号码','International number')}}<input class="field" type="tel" autocomplete="off" required maxlength="42" v-model="phone" @input="excludeConfirm=false" :disabled="busy"></label>
    <label class="confirm"><input type="checkbox" required v-model="excludeConfirm" :disabled="busy">{{t('我确认该号码已退订。','I confirm this number opted out.')}}</label>
    <button class="btn" :disabled="busy||!excludeConfirm||!phone.trim()">{{t('登记并排除','Record and exclude')}}</button>
   </form>
   <template v-else-if="batch">
    <header>
     <h4>{{batch.id?t('批次详情','Batch details'):t('导入预览','Preview')}}</h4>
     <button class="btn" :disabled="busy" @click="show()">{{tab==='history'?t('返回列表','Back to batches'):batch.id?t('继续导入','New import'):t('修改名单','Edit list')}}</button>
    </header>
    <p v-if="batch.replay" role="status">{{t('相同名单已导入，以下为原批次，未重复创建。','This file is already imported. Showing the existing batch.')}}</p>
    <p>WhatsApp · {{accountLabel(batch)}}</p>
    <p v-if="batch.id">{{t('整批授权','Batch authorized')}} · {{batch.creator}} · {{date(batch.created_at)}} · {{state.project.timezone}}<br>{{batch.id}}</p>
    <div class="counts">
     <button class="btn" :aria-pressed="!status" @click="status='';rowPage=1">{{t('全部','All')}} {{batch.rows.length}}</button>
     <button class="btn" v-for="(count,key) in totals" :key="key" :aria-pressed="status===key" @click="status=key;rowPage=1">{{statuses[key]}} {{count}}</button>
    </div>
    <div v-for="row in filtered.slice((rowPage-1)*25,rowPage*25)" :key="row.line" class="row">
     <span>#{{row.line}}</span><strong>{{row.phone||'—'}}</strong>
     <span :class="{bad:['phone','columns','failed','unknown'].includes(row.status)}">{{statuses[row.status]}} {{reasons[row.failure]||''}}</span>
    </div>
    <footer v-if="filtered.length>25">
     <button class="btn" :disabled="rowPage===1" @click="rowPage--">{{t('上一页','Previous')}}</button>
     {{rowPage}} / {{Math.ceil(filtered.length/25)}}
     <button class="btn" :disabled="rowPage*25>=filtered.length" @click="rowPage++">{{t('下一页','Next')}}</button>
    </footer>
    <form v-if="batch.preview" @submit.prevent="run(save)">
     <p>{{t('确认后保存全部校验结果。仅可导入的号码进入等待名单。','All results will be saved. Only eligible numbers enter the waiting list.')}}</p>
     <label class="confirm"><input type="checkbox" required v-model="consent" :disabled="busy">{{t('我确认已取得整批名单的 WhatsApp 加好友授权。','I confirm permission to request WhatsApp connections for this entire batch.')}}</label>
     <button class="btn primary" :disabled="busy||!consent">{{t('确认导入','Confirm import')}} · {{totals.waiting||0}}</button>
    </form>
   </template>
   <form v-else-if="tab==='import'" @submit.prevent="run(preview)">
    <div class="counts">
     <button class="btn" type="button" :disabled="busy" :aria-pressed="mode==='phones'" @click="mode='phones';error=''">{{t('粘贴手机号','Paste numbers')}}</button>
     <button class="btn" type="button" :disabled="busy" :aria-pressed="mode==='csv'" @click="mode='csv';error=''">{{t('CSV 导入','Import CSV')}}</button>
    </div>
    <header>
     <label for="friend-account">{{t('WhatsApp 账号','WhatsApp account')}}</label>
     <button type="button" class="btn" :disabled="busy" @click="run(history)">{{t('刷新账号','Refresh accounts')}}</button>
    </header>
    <select id="friend-account" class="field" v-model="account" :required="mode==='phones'" :disabled="busy||!accounts.length">
     <option value="" :disabled="mode==='phones'">{{mode==='phones'?t('选择名下已连接的 WhatsApp 账号','Select a connected WhatsApp account'):t('仅保存本地名单，不绑定账号','Save locally without an account')}}</option>
     <option v-for="item in accounts" :key="item.id" :value="item.id">{{item.name}} · {{item.id.slice(-6)}}</option>
    </select>
    <p v-if="list&&!accounts.length" role="status">{{t('当前没有可用的已连接 WhatsApp 账号。','There are no connected WhatsApp accounts available.')}}</p>
    <template v-if="mode==='phones'">
     <label for="friend-phones">{{t('手机号','Phone numbers')}}</label>
     <textarea id="friend-phones" class="field" rows="8" spellcheck="false" autocomplete="off" v-model="phones" :disabled="busy" required :placeholder="'+1 202-555-0100\n+1 202-555-0101'" aria-describedby="friend-hint"></textarea>
     <p id="friend-hint">{{t('每行一个完整国际号码，支持 +、空格和横线。空行会忽略，重复号码会自动去重。最多 500 条、192 KiB。','Enter one full international number per line. Plus signs, spaces and hyphens are supported. Blank lines and duplicates are skipped. Up to 500 numbers and 192 KiB.')}}</p>
     <button class="btn primary" :disabled="busy||!ready">{{t('添加好友','Add friends')}}</button>
     <p>{{t('下一步会先校验并预览名单。','Review the validation results before confirming.')}}</p>
    </template>
    <template v-else>
     <header>
      <h4>{{t('选择 CSV 或粘贴名单','Choose a CSV or paste a list')}}</h4>
      <a download="whatsapp.csv" href="data:text/csv;charset=utf-8,%EF%BB%BFphone%0D%0A">{{t('下载空白模板','Download blank template')}}</a>
     </header>
     <p>{{t('首行为 phone，其后每行一个带 + 或 00 国际区号的号码，共 7 至 15 位数字。UTF-8 编码，最多 500 行、192 KiB。请勿上传密钥或账号凭据。','Start with phone, then one international number per line with + or 00 and 7 to 15 digits. UTF-8, up to 500 numbers and 192 KiB. Do not upload credentials.')}}</p>
     <input type="file" accept=".csv,text/csv" :aria-label="t('选择文件','Choose file')" :disabled="busy" @change="loadFile">
     <textarea class="field" rows="8" spellcheck="false" autocomplete="off" v-model="csv" :aria-label="t('名单','List')" :disabled="busy"></textarea>
     <button class="btn primary" :disabled="busy||!ready">{{t('校验并预览','Validate and preview')}}</button>
    </template>
   </form>
   <template v-else>
    <header><h4>{{t('项目导入记录','Project batches')}}</h4><button class="btn" :disabled="busy" @click="run(v=>history(v,page))">{{t('刷新','Refresh')}}</button></header>
    <p v-if="list&&!list.items.length">{{t('暂无导入记录。','No batches yet.')}}</p>
    <div class="entry" v-for="item in list?.items" :key="item.id">
     <div><strong>{{date(item.created_at)}} · {{item.creator}}</strong>
      <p>WhatsApp · {{accountLabel(item)}}</p>
      <p>{{t('总数','Total')}} {{item.total}} · {{waitingLabel(item)}} {{item.waiting}} · {{t('已排除','Skipped')}} {{item.total-item.waiting-item.unknown-item.failed-item.added}} · {{statuses.unknown}} {{item.unknown}} · {{statuses.failed}} {{item.failed}} · {{statuses.added}} {{item.added}}</p>
     </div>
     <button class="btn" :disabled="busy" @click="run(v=>detail(v,item.id))">{{t('详情','Details')}}</button>
    </div>
    <footer v-if="list?.total>20">
     <button class="btn" :disabled="busy||page===1" @click="run(v=>history(v,page-1))">{{t('上一页','Previous')}}</button>
     {{page}} / {{Math.ceil(list.total/20)}}
     <button class="btn" :disabled="busy||page*20>=list.total" @click="run(v=>history(v,page+1))">{{t('下一页','Next')}}</button>
    </footer>
   </template>
  </template>
 </section>
</template>

<style scoped>
.friends,form,label{display:grid;gap:14px;grid-template-columns:minmax(0,1fr);align-content:start}
.friends{max-width:1100px;overflow-wrap:anywhere}
h3,h4,p{margin:0}p,.confirm,.row{font-size:13px;line-height:1.7;color:#526480}
.notice{background:#f1f6ff;border-radius:10px;padding:13px}
button[aria-pressed=true]{color:var(--blue);border-color:currentColor;background:#f6f9ff}
a{color:var(--blue);font-size:13px}
header,nav,.counts,footer,.entry,.confirm{display:flex;align-items:center;flex-wrap:wrap;gap:10px}
.entry,header{justify-content:space-between}.row,.entry{padding:9px;border-bottom:1px solid #e6ebf4}
.row{display:grid;grid-template-columns:55px 1fr 1fr;gap:8px}.row strong{font-variant-numeric:tabular-nums}
.bad,[role=alert]{color:#b33728}form button{justify-self:start}textarea{resize:vertical;font-family:monospace;line-height:1.7}
input,textarea,select{max-width:100%;min-width:0}label{gap:6px}footer{justify-content:end}
@media(max-width:580px){.friends{padding:12px}.row{grid-template-columns:50px minmax(0,1fr)}.row span:last-child{grid-column:2}.confirm{display:grid;grid-template-columns:auto 1fr;align-items:start}}
</style>
