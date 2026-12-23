<script setup>
import {computed,onMounted,onBeforeUnmount,ref,watch} from 'vue'
import {formatTime,go,projectApi,state,t} from './client'

const owner=computed(()=>state.project?.role==='owner')
const items=ref([]),balance=ref(0),busy=ref(false),error=ref(''),notice=ref('')
const offer=ref(null),confirmed=ref(false),history=ref(null),now=ref(Date.now())
let timer
onMounted(()=>{timer=setInterval(()=>{now.value=Date.now()},1000)})
let generation=0
onBeforeUnmount(()=>{generation++;clearInterval(timer)})
const labels=computed(()=>({
  active:t('已连接','Connected'),offline:t('离线','Offline'),revoked:t('授权已撤销','Revoked'),
  expired:t('授权已过期','Expired'),disconnecting:t('解绑中','Disconnecting'),
  pending:t('等待回执','Awaiting receipt'),unknown:t('待核对','Unconfirmed'),
  running:t('托管中','Running'),paused:t('已暂停','Paused'),stopped:t('已结束','Ended'),
  rejected:t('请求被拒','Request rejected'),start:t('启动','Start'),pause:t('暂停','Pause'),
  resume:t('恢复','Resume'),stop:t('停止托管','Stop hosting'),reconcile:t('查询回执','Check receipt')
}))
const ended=account=>!account.task||account.task.finished_at
const expired=at=>at&&Date.parse(at)<=now.value
const eligible=account=>account.eligible&&!expired(account.expires_at)
const uncertain=task=>['pending','unknown'].includes(task.status)
const invalidOffer=computed(()=>!offer.value||expired(offer.value.valid_until)||expired(offer.value.expires_at)||offer.value.limit>balance.value)
function clear(){
  offer.value=history.value=null
  confirmed.value=false
}
function describe(e){
  if(e.status===403)return t('需要项目管理员权限。','Project owner access required.')
  if(e.status===503)return t('未接入托管服务商。','Hosting provider unavailable.')
  if(e.status===502)return t('服务商未确认托管资格，未启动任务。','The provider could not confirm eligibility. No task started.')
  if(e.message==='Insufficient project credits')return t('项目可用积分不足。','Insufficient project credits.')
  if(e.message==='Hosting quote unavailable')return t('报价无效或服务期限超过账号授权期。','Invalid quote or service period exceeds account authorization.')
  if(e.status===409)return t('授权、报价或任务状态已改变，请刷新后重新检查。','Authorization, quote or task changed. Refresh and check again.')
  return t('请先刷新并核对任务状态，避免重复提交。','Refresh and check the task before submitting again.')
}
async function run(fn){
  if(!owner.value||busy.value)return
  const id=generation
  busy.value=true
  error.value=notice.value=''
  try{await fn(()=>generation===id)}
  catch(e){if(generation===id)error.value=describe(e)}
  finally{if(generation===id)busy.value=false}
}
async function load(valid){
  const data=await projectApi('/hosting')
  if(!valid())return
  clear()
  items.value=data.items
  balance.value=data.balance
}
function quote(account){
  run(async valid=>{
    clear()
    const res=await projectApi('/hosting/quote','POST',{account_id:account.id})
    if(valid())offer.value={...res.quote,id:res.id,account:account.id}
  })
}
function act(account,action){
  run(async valid=>{
    const start=action==='start'
    if(start&&(!confirmed.value||invalidOffer.value||offer.value.account!==account.id))return
    const id=start?offer.value.id:account.task.id
    const body=action==='reconcile'?{}:{request_id:crypto.randomUUID()}
    if(start)Object.assign(body,{confirm_hosting:true,limit:offer.value.limit,max_units:offer.value.max_units,unit_name:offer.value.unit_name,unit_price:offer.value.unit_price,expires_at:offer.value.expires_at})
    clear()
    const res=await projectApi('/hosting/'+encodeURIComponent(id)+'/'+action,'POST',body)
    if(!valid())return
    notice.value=res.outcome==='unknown'?t('未取得有效回执，积分继续冻结。','No verified receipt. Credits remain held.'):
      res.outcome==='rejected'?t('服务商拒绝本次操作。','The provider rejected this operation.'):
      t('任务状态','Task status')+' · '+labels.value[res.status]
    await load(valid)
  })
}
function events(task){
  if(history.value?.id===task.id){clear();return}
  run(async valid=>{
    clear()
    const res=await projectApi('/hosting/'+encodeURIComponent(task.id)+'/events')
    if(valid())history.value={id:task.id,items:res.items}
  })
}
watch(()=>[state.project?.id,owner.value],()=>{
  generation++
  clear()
  items.value=[]
  busy.value=false
  balance.value=0
  error.value=notice.value=''
  run(load)
},{immediate:true})
</script>

<template>
  <section class="hosting card">
    <header class="hrow">
      <h3 class="grow">{{t('托管中心','Hosting center')}}</h3>
      <template v-if="owner">
        <button class="btn" @click="go('/nurture/accounts')">{{t('我的账号','My accounts')}}</button>
        <button class="btn" @click="go('/nurture/report')">{{t('托管效果','Hosting report')}}</button>
        <button class="btn" :disabled="busy" @click="run(load)">{{t('刷新','Refresh')}}</button>
      </template>
    </header>
    <p v-if="!owner">{{t('仅项目管理员可查看并授权托管任务。','Only project owners can view and authorize hosting tasks.')}}</p>
    <template v-else>
      <aside>
        <b>{{t('可用积分','Available credits')}} · {{balance}}</b>
        <p>{{t('每个 WhatsApp 或 LINE 任务都需单独确认费用和截止时间。托管授权不包含 AI 聊天接待。','Confirm the cost and end time for each WhatsApp or LINE task. Hosting does not authorize AI chat replies.')}}</p>
        <p>{{t('每消耗 1 个额度扣 1 积分。按确认的额度上限冻结等额积分，暂停时保留。收到最终回执后按实际用量扣分，未用部分解冻。','Each quota unit costs 1 credit. Credits up to the approved cap stay on hold during pauses. Verified usage determines the charge and unused credits are released.')}}</p>
      </aside>
      <p v-if="error" role="alert">{{error}}</p>
      <p v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
      <p v-else-if="notice" role="status">{{notice}}</p>
      <div v-if="!items.length&&!busy&&!error" class="empty">
        <b>{{t('尚未连接 WhatsApp 或 LINE 账号','No WhatsApp or LINE accounts connected')}}</b>
        <p>{{t('在“我的账号”查看连接与授权状态。','Open My accounts to check connections and authorizations.')}}</p>
      </div>
      <article v-for="account in items" :key="account.id">
        <div class="hrow">
          <span class="channel" :class="account.channel">{{account.channel==='line'?'LINE':'WhatsApp'}}</span>
          <strong>{{account.name}}</strong>
          <span class="grow muted">{{account.provider}} · {{labels[account.status==='active'&&expired(account.expires_at)?'expired':account.status]}}</span>
          <b v-if="account.task">{{labels[account.task.status]}}</b>
        </div>
        <p v-if="!account.available" class="warn">{{t('此账号尚未接入托管服务商。','Hosting provider unavailable for this account.')}}</p>
        <p v-if="!eligible(account)" class="warn">{{t('账号授权不可用，无法启动或恢复托管。','Account authorization unavailable. Start and resume are disabled.')}}</p>
        <template v-if="account.task">
          <p>{{t('启动申请','Requested')}} {{formatTime(account.task.created_at)}} · {{t('授权截止','Authorized until')}} {{formatTime(account.task.expires_at)}} · {{account.task.rate_version}}</p>
          <p>{{t('额度上限','Quota cap')}} {{account.task.max_units??'–'}} · {{t('实际用量','Verified usage')}} {{account.task.actual_units??'–'}} · {{account.task.charged==null?t('冻结积分','Credits held'):t('已扣积分','Credits charged')}} {{account.task.charged??account.task.reserved}}</p>
          <p v-if="uncertain(account.task)" class="warn">{{t('上次操作尚未确认，积分继续冻结。请查询回执，无需重新提交。','Last operation unconfirmed. Credits remain held. Check the receipt before taking further action.')}}</p>
          <p v-else-if="!ended(account)&&(!eligible(account)||expired(account.task.expires_at))" class="warn">{{t('授权不可用。显示上次确认的状态，请停止托管或查询最终回执。','Authorization unavailable. Last confirmed state shown. Stop hosting or check the final receipt.')}}</p>
        </template>
        <div class="hrow actions">
          <button v-if="ended(account)" class="btn primary" :disabled="busy||!account.available||!eligible(account)" @click="quote(account)">{{t('检查资格与报价','Check eligibility and price')}}</button>
          <template v-else>
            <button v-if="account.task.status==='running'" class="btn" :disabled="busy||!account.available" @click="act(account,'pause')">{{labels.pause}}</button>
            <button v-if="account.task.status==='paused'" class="btn" :disabled="busy||!account.available||!eligible(account)||expired(account.task.expires_at)" @click="act(account,'resume')">{{labels.resume}}</button>
            <button v-if="!uncertain(account.task)" class="btn danger" :disabled="busy||!account.available" @click="act(account,'stop')">{{labels.stop}}</button>
            <button class="btn" :disabled="busy||!account.available" @click="act(account,'reconcile')">{{labels.reconcile}}</button>
          </template>
          <button v-if="account.task" class="btn" :disabled="busy" :aria-expanded="history?.id===account.task.id" @click="events(account.task)">{{t('任务记录','Task history')}}</button>
        </div>
        <form v-if="offer?.account===account.id" @submit.prevent="act(account,'start')">
          <b>{{t('本次额度上限','Quota cap')}} {{offer.max_units}} · {{t('冻结积分','Credits held')}} {{offer.limit}}</b>
          <p>{{t('计价版本','Rate')}} {{offer.rate_version}} · {{t('报价有效至','Quote valid until')}} {{formatTime(offer.valid_until)}}</p>
          <p v-if="invalidOffer" class="warn">{{offer.limit>balance?t('可用积分不足','Insufficient credits'):t('报价已过期，请重新检查。','Quote expired. Check again.')}}</p>
          <label><input type="checkbox" v-model="confirmed" :disabled="invalidOffer">
            {{t('我授权此账号托管至','I authorize hosting until')}} {{formatTime(offer.expires_at)}} ({{state.project.timezone}}){{t('，确认额度上限为 ',' with a quota cap of ')}}{{offer.max_units}}{{t('，同意冻结 ',' and agree to hold ')}}{{offer.limit}} {{t('积分。','credits.')}}
          </label>
          <div class="hrow">
            <button class="btn primary" :disabled="busy||!confirmed||invalidOffer||!eligible(account)">{{t('确认并启动','Confirm and start')}}</button>
            <button class="btn" type="button" @click="clear">{{t('取消','Cancel')}}</button>
          </div>
        </form>
        <div v-if="history&&account.task&&history.id===account.task.id" class="history">
          <small>{{t('最近 100 条任务记录','Last 100 task events')}} · {{history.id}}</small>
          <p v-for="(entry,i) in history.items" :key="i">
            {{formatTime(entry.created_at)}} · {{entry.user}} · {{labels[entry.action]}} · {{labels[entry.status]}}
            <span v-if="entry.charged!=null"> · {{t('已扣积分','Credits charged')}} {{entry.charged}}</span>
            <span v-if="entry.receipt"> · {{t('回执','Receipt')}} {{entry.receipt}}</span>
          </p>
        </div>
      </article>
    </template>
  </section>
</template>

<style scoped>
.hosting{min-width:0;overflow-wrap:anywhere;line-height:1.65}
header{margin-bottom:14px}
aside,form,.history{background:#f2f6ff;border-radius:10px;padding:13px 16px;margin:12px 0}
article{padding:18px 0;border-bottom:1px solid var(--line)}
article:last-child{border:0;padding-bottom:0}
.channel{padding:2px 9px;border-radius:6px;font-size:12px;font-weight:600;color:#146648;background:#e4f8f1}
.line{color:#205c35;background:#ecf9e9}
.actions,label{margin-top:10px}
p,small{color:#53647b}
label{display:flex;align-items:baseline;gap:6px;margin-bottom:12px}
.history{background:#f8fafc;max-height:310px;overflow:auto}
.history p{border-top:1px solid var(--line);padding:8px 0}
.empty{text-align:center;padding:36px 12px}
.warn{color:#985614}
[role=alert],.danger{color:#a52e25}
@media(max-width:640px){
  .hosting{padding:13px}
  header h3{flex-basis:100%}
  .btn{min-height:40px;padding:6px 10px}
  .hrow{gap:7px}
}
</style>
