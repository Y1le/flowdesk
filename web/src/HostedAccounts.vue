<script setup>
import {computed,onMounted,onBeforeUnmount,ref,watch} from 'vue'
import {state,projectApi,t,go,toast,formatTime} from './client'

const root='/hosted-accounts'
const channels={whatsapp:'WhatsApp',line:'LINE'}
const owner=computed(()=>state.project?.role==='owner')
const data=ref(null), busy=ref(false), error=ref(''), search=ref('')
const urls=ref({}), editing=ref(''), selected=ref([]), now=ref(Date.now())
const accounts=computed(()=>data.value?.accounts.filter(a=>
 [a.name,channels[a.channel],a.provider].join(' ').toLowerCase().includes(search.value.trim().toLowerCase()))||[])
const labels=computed(()=>({
 active:t('在线','Online'),offline:t('离线','Offline'),revoked:t('已撤销','Revoked'),expired:t('授权已过期','Authorization expired'),
 unknown:t('待核对','Needs verification'),disconnecting:t('断开中','Disconnecting'),
 waiting:t('等待授权','Waiting for approval'),cancelling:t('取消待确认','Cancellation pending'),
 pending:t('处理中','Pending'),running:t('托管中','Running'),paused:t('已暂停','Paused')
}))
function current(a){
 return ['active','offline'].includes(a.status) && a.expires_at && Date.parse(a.expires_at)<=now.value?'expired':a.status
}
function pending(channel){
 return data.value?.pending.find(p=>p.channel===channel && Date.parse(p.expires_at)>now.value)
}
function configured(a){return data.value.providers[a.channel]===a.provider}
function canBind(a){return ['active','offline'].includes(current(a))}
function held(a){return ['unknown','disconnecting'].includes(current(a))}
function edit(a){
 editing.value=editing.value===a.id?'':a.id
 selected.value=[...a.members]
}
let generation=0,timer
async function run(path='',body,method='POST'){
 if(busy.value||!owner.value)return
 const request=++generation
 busy.value=true
 error.value=''
 try{
  if(path){
   const response=await projectApi(root+path,method,body)
   if(request!==generation)return
   if(response.url)urls.value[response.id]=response.url
   if(response.status==='denied')error.value=t('账号身份或授权不符合要求。已有账号请用原账号重新授权。','Authorization declined. For an existing account, reauthorize the original identity.')
   else if(response.status==='unknown')error.value=t('服务商尚未确认结果，请查询状态。','The provider has not confirmed the result. Check the status.')
   else if(response.status==='linked')toast(t('授权已确认','Authorization verified'))
   else if(response.status==='cancelled')toast(t('申请已取消','Request cancelled'))
   else if(method==='PUT')toast(t('成员绑定已保存','Agent access saved'))
  }
  const snapshot=await projectApi(root)
  if(request!==generation)return
  data.value=snapshot
  now.value=Date.now()
  editing.value=''
  for(const id in urls.value)if(!snapshot.pending.some(p=>p.id===id)) delete urls.value[id]
 }catch(e){
  if(request!==generation)return
  if(!path||e.status===403)data.value=null
  error.value=e.status===503?t('授权服务商不可用。','The authorization provider is unavailable.'):
   e.status===409?t('账号、任务或申请状态已变化，请刷新后核对。','Account, task or request changed. Refresh to check the status.'):
   t('未能确认结果。请先刷新核对，避免重复操作。','Could not confirm the result. Refresh before trying again.')
 }finally{
  if(request===generation)busy.value=false
 }
}
function disconnect(a){
 if(confirm(t('断开后，绑定的客服将无法访问此账号。历史记录仍由管理员保留。确定断开？','Bound agents will lose access to this account. The owner keeps the history. Disconnect?')))
  run('/'+a.id+'/disconnect',{version:a.version})
}
function save(a){
 if(a.members.some(m=>!selected.value.includes(m)) && !confirm(t('确定撤销未选中客服的账号访问权限？','Revoke account access for unselected agents?')))return
 run('/'+a.id+'/members',{version:a.version,members:selected.value},'PUT')
}
onMounted(()=>{
 timer=setInterval(()=>{now.value=Date.now()},10000)
 watch(()=>[state.project?.id,state.project?.role,state.user?.id].join('/'),()=>{
  generation++
  data.value=null; urls.value={}; editing.value=''; selected.value=[]; search.value=''; error.value='';busy.value=false
  run()
 },{immediate:true})
})
onBeforeUnmount(()=>{generation++;clearInterval(timer)})
</script>

<template>
<section class="card hosted-accounts">
 <div class="hrow">
  <h2 class="grow">{{t('我的账号','My accounts')}}</h2>
  <button v-if="owner" class="btn" :disabled="busy" @click="run()"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
 </div>
 <p v-if="!owner">{{t('仅项目管理员可管理账号授权。','Project owners only.')}}</p>
 <template v-else>
  <p class="muted">{{t('接入范围为授权第三方服务和客户自有账号，FlowDesk 不代办资质。连接账号不会启动托管、启用 AI 接待或扣费。','Only authorized third-party services and customer-owned accounts are in scope. FlowDesk does not apply for provider credentials. Connecting does not start hosting, enable AI replies or incur charges.')}}</p>
  <p v-if="error" role="alert">{{error}}</p>
  <p v-if="busy" class="muted" role="status">{{t('处理中…','Working…')}}</p>
  <template v-if="data">
   <div class="options">
    <article v-for="(title,key) in channels" :key="key">
     <div class="hrow">
      <i class="logo" :class="'ri-'+key+'-fill'"></i>
      <div class="grow"><h3>{{title}}</h3>
       <div class="muted">{{data.providers[key]||t('尚未配置授权服务商','No authorized provider configured')}}</div>
      </div>
      <button class="btn primary" :disabled="busy||!data.providers[key]||!!pending(key)" @click="run('/begin',{channel:key})">{{t('连接账号','Connect')}}</button>
     </div>
    </article>
   </div>
   <article class="request" v-for="p in data.pending" :key="p.id">
    <div class="hrow">
     <strong>{{channels[p.channel]}} · {{labels[p.status]}}</strong>
     <span class="muted">{{t('有效期至','Expires')}} {{formatTime(p.expires_at)}}</span>
    </div>
    <p class="muted" v-if="p.status==='waiting'">{{t('在服务商页面完成授权后，返回此处确认。若授权链接已关闭，请取消后重新申请。','After approval on the provider page, return here to verify. If the link is gone, cancel and start again.')}}</p>
    <div class="hrow" v-if="pending(p.channel)">
     <a v-if="urls[p.id] && p.status==='waiting'" class="btn primary" :href="urls[p.id]" rel="noopener noreferrer" target="_blank">{{t('前往服务商授权','Open provider page')}} <i class="ri-external-link-line"></i></a>
     <button class="btn" :disabled="busy||!configured(p)" @click="run('/'+p.id+(p.status==='waiting'?'/link':'/query'),{})">{{p.status==='waiting'?t('确认授权','Verify authorization'):t('查询结果','Check result')}}</button>
     <button v-if="p.status!=='cancelling'" class="btn" :disabled="busy" @click="run('/'+p.id+'/cancel',{})">{{t('取消申请','Cancel request')}}</button>
    </div>
    <p v-else>{{t('申请已过期，请刷新。','Request expired. Refresh to continue.')}}</p>
   </article>
   <div class="hrow heading">
    <h3 class="grow">{{t('项目账号','Project accounts')}} · {{data.accounts.length}}</h3>
    <input v-if="data.accounts.length" class="field" type="search" v-model="search" :aria-label="t('搜索账号','Search accounts')" :placeholder="t('账号名称或渠道','Account or channel')">
    <button class="btn" @click="go('/nurture/overview')">{{t('托管中心','Hosting center')}} <i class="ri-arrow-right-line"></i></button>
   </div>
   <p v-if="!accounts.length" class="empty">{{data.accounts.length?t('没有匹配的账号。','No matching accounts.'):t('当前项目还没有连接 WhatsApp 或 LINE 账号。','No WhatsApp or LINE accounts are connected to this project.')}}</p>
   <article class="account" v-for="a in accounts" :key="a.id">
    <div class="hrow">
     <h3>{{a.name}}</h3>
     <span class="badge" :class="{active:current(a)==='active'}">{{labels[current(a)]}}</span>
     <span class="muted">{{channels[a.channel]}} · {{a.provider}}</span>
    </div>
    <div class="hrow muted">
     <span>{{t('授权到期','Authorization expires')}} · {{a.expires_at?formatTime(a.expires_at):t('未提供日期','No date supplied')}}</span>
     <span>{{t('最后更新','Updated')}} · {{formatTime(a.updated_at)}}</span>
     <span>{{t('托管','Hosting')}} · {{a.task?labels[a.task]:a.eligible && current(a)==='active'?t('可检查费用','Ready for a quote'):t('不可用','Unavailable')}}</span>
    </div>
    <p class="muted" v-if="a.task">{{t('请先在托管中心停止任务并核对结果，再断开或重新授权。','Stop and reconcile the task in Hosting center before disconnecting or reauthorizing.')}}</p>
    <p class="muted" v-if="!canBind(a)">{{t('成员访问已暂停。确认原账号授权后，保留的成员绑定将恢复。','Agent access is suspended. Verifying the original account restores retained bindings.')}}</p>
    <div class="hrow">
     <button class="btn" v-if="canBind(a)" :disabled="busy" @click="state.proxyFocus={project:state.project.id,id:a.id};go('/channels/proxy_manage')">{{t('换代理','Change proxy')}}</button>
     <button class="btn" :disabled="busy" :aria-expanded="editing===a.id" @click="edit(a)">{{t('绑定客服','Bound agents')}} · {{a.members.length}}</button>
     <button v-if="current(a)!=='revoked'" class="btn" :disabled="busy||!configured(a)" @click="run('/'+a.id+'/status',{version:a.version})">{{t('核对状态','Check status')}}</button>
     <button class="btn" :disabled="busy||!configured(a)||held(a)||!!a.task||!!pending(a.channel)" @click="run('/begin',{channel:a.channel,account_id:a.id,version:a.version})">{{t('重新授权','Reauthorize')}}</button>
     <button class="btn danger" v-if="current(a)!=='revoked'" :disabled="busy||!configured(a)||held(a)||!!a.task" @click="disconnect(a)">{{t('断开账号','Disconnect')}}</button>
    </div>
    <div v-if="editing===a.id" class="members">
     <p class="muted">{{t('账号在线或离线且授权有效时，所选客服可以访问此账号的联系人。管理员始终可见。','Selected agents can access contacts while authorization is valid, online or offline. The owner retains access.')}}</p>
     <label v-for="m in data.members" :key="m.id"><input type="checkbox" :disabled="busy||(!canBind(a) && !a.members.includes(m.id))" v-model="selected" :value="m.id">{{m.name}} · {{m.email}}</label>
     <p v-if="!data.members.length">{{t('请先邀请项目客服。','Invite agents to this project first.')}}</p>
     <div class="hrow">
      <button class="btn primary" :disabled="busy||!data.members.length" @click="save(a)">{{t('保存绑定','Save bindings')}}</button>
      <button class="btn" :disabled="busy" @click="editing=''">{{t('取消','Cancel')}}</button>
     </div>
    </div>
   </article>
  </template>
 </template>
</section>
</template>

<style scoped>
.hosted-accounts{min-width:0;max-width:100%;overflow-wrap:anywhere;display:grid;grid-template-columns:minmax(0,1fr);gap:14px}
.options{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,320px),1fr));gap:14px}
article{border-radius:12px;padding:16px;border:1px solid var(--line)}
.logo{font-size:30px;color:#168656}.heading{margin-top:10px}
.empty{background:#f7f9fc;text-align:center;padding:34px 14px;border-radius:12px;color:#52647e}
.account,.request,.members{display:grid;grid-template-columns:minmax(0,1fr);gap:12px}
.request{background:#f5f8ff;border-color:#d2e0ff}
.badge{padding:4px 10px;border-radius:14px;background:#fff3da;color:#8d5208;font-size:12px}
.active{color:#036644;background:#e2f7ef}
.danger,[role=alert]{color:#ab3434}
.members{border-top:1px solid var(--line);padding-top:10px}
.members label{display:flex;align-items:center;gap:8px;line-height:1.5}
.members input{width:16px;height:16px;flex-shrink:0;accent-color:var(--blue)}
@media(max-width:640px){
 .hosted-accounts,article{padding:12px}.hrow{gap:8px}.field{width:100%}
 .account .btn,.request .btn{flex:1 1 115px;min-height:40px}.options .btn{width:100%}
}
</style>
