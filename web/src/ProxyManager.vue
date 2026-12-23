<script setup>
import {computed,ref,onMounted} from 'vue'
import {state,projectApi,t,go,toast,formatTime} from './client'

const labels={whatsapp:'WhatsApp',telegram:'Telegram',line:'LINE',tiktok:'TikTok'}
const columns=computed(()=>[t('备注名','Name'),t('代理地址','Proxy address'),t('用户名','Username'),t('出口国家','Exit country'),
 ...Object.values(labels),t('合计','Total'),t('检测时间','Last checked'),t('添加时间','Created'),t('操作','Actions')])
const titles=computed(()=>({
 add:t('添加代理','Add proxy'),edit:t('编辑代理','Edit proxy'),remove:t('删除代理','Delete proxy'),
 bind:t('绑定账号','Link account'),unbind:t('解绑代理','Unlink proxy'),detect:t('检测代理','Check proxy')
}))
const data=ref(null), busy=ref(false), error=ref(''), dialog=ref(null)
const mode=ref(''),target=ref(null),link=ref(null),form=ref({}),clearSecret=ref(false)
const channel=ref(''),account=ref(''),manual=ref(false),proxyId=ref('')
const localChannel=computed(()=>['whatsapp','line'].includes(channel.value))
const options=computed(()=>data.value?.accounts.filter(a=>a.channel===channel.value && a.eligible) || [])
const assigned=computed(()=>data.value?.bindings.find(b=>b.channel===channel.value && b.account_id===account.value.trim()))
const fields=computed(()=>['add','edit'].includes(mode.value)||mode.value==='bind'&&manual.value)
const address=row=>row.host.includes(':')?'['+row.host+']:'+row.port:row.host+':'+row.port
const links=row=>data.value?.bindings.filter(b=>b.proxy_id===row.id)||[]
const locked=computed(()=>mode.value==='edit' && links(target.value).length>0)
const accountName=b=>data.value.accounts.find(a=>a.id===b.account_id&&a.channel===b.channel)?.name||b.account_id
const pick=id=>data.value?.proxies.find(p=>p.id===id)
function open(action,row=null,b=null){
 error.value=''
 mode.value=action
 target.value=row
 link.value=b
 clearSecret.value=false
 form.value={host:row?.host||'',port:row?.port||'',username:row?.username||'',remark:row?.remark||'',password:''}
 if(action==='bind'){
  form.value={host:'',port:'',username:'',remark:'',password:''}
  proxyId.value=row?.id||data.value.proxies[0]?.id||''
  manual.value=!proxyId.value
  channel.value=b?.channel||'whatsapp'
  account.value=b?.id||''
 }
 dialog.value.showModal()
}
function close(){
 dialog.value.close()
 form.value.password=''
 mode.value=''
}
function explain(e){
 const messages={
  'Proxy credentials do not match':'密码与已有代理不符，请核对后重试',
  'Proxy already exists':'已有相同代理，请使用已有代理',
  'Invalid proxy configuration':'请检查公网主机、端口和账号格式',
  'Proxy encryption unavailable':'当前未配置代理密钥，无法保存密码',
  'Re-enter or clear the proxy password':'连接信息已修改，请重新输入密码或勾选清除',
  'Unbind accounts or resolve pending assignments first':'请先解绑账号或核对待确认的绑定',
  'Proxy verification failed':'协议或出口验证未通过',
  'Proxy provider unavailable':'授权服务商未配置',
  'Account already assigned':'该账号已绑定或等待回执，请先解绑或核对状态',
  'Active account authorization required':'请确认账号授权有效',
  'Proxy changed':'代理已变更，请刷新后重试'
 }
 return t(messages[e.message]||(e.status===409?'数据已变更，请刷新后重试':'操作未完成，请检查详情并刷新'),e.message)
}
async function load(){
 data.value=await projectApi('/proxies')
}
async function refresh(){
 if(busy.value)return
 busy.value=true
 error.value=''
 try{await load()}catch(e){error.value=explain(e)}finally{busy.value=false}
}
onMounted(async()=>{
 const focus=state.proxyFocus
 state.proxyFocus=null
 await refresh()
 if(!data.value || focus?.project!==state.project.id || !dialog.value)return
 const a=data.value.accounts.find(a=>a.id===focus.id)
 if(a){
  const b=data.value.bindings.find(b=>b.account_id===a.id && b.channel===a.channel)
  if(b?.status==='bound')open('unbind',pick(b.proxy_id),b)
  else if(!b)open('bind',null,a)
  else error.value=t('请先核对待确认的绑定','Check the pending assignment first')
 }
})
function payload(){
 const {password,...body}=form.value
 if(clearSecret.value)body.password=''
 else if(password!=='')body.password=password
 return body
}
async function request(path,body,method='POST'){
 if(busy.value)return
 busy.value=true
 error.value=''
 try{
  const r=await projectApi('/proxies'+path,method,body)
  if(mode.value)close()
  if(r?.status==='rejected')error.value=t('服务商拒绝操作，请检查账号授权','Provider declined the request. Check account authorization.')
  else if(['binding','unbinding'].includes(r?.status))error.value=t('服务商尚未确认，稍后请核对状态','Waiting for confirmation. Check the status later.')
  else toast(t('操作成功','Done'))
 }catch(e){
  if(e.status!==400 || !fields.value)close()
  error.value=explain(e)
 }finally{
  try{await load()}catch(e){if(mode.value)close();data.value=null;error.value=explain(e)}
  busy.value=false
 }
}
function submit(){
 const row=target.value
 const refVersion={version:row?.version}
 switch(mode.value){
  case 'add':return request('',payload())
  case 'edit':return request('/'+row.id,{...payload(),...refVersion},'PUT')
  case 'remove':return request('/'+row.id,refVersion,'DELETE')
  case 'detect':return request('/'+row.id+'/detect',refVersion)
  case 'unbind':return request('/bindings/'+link.value.id+'/unbind',refVersion)
  case 'bind':{
   const destination={channel:channel.value,account_id:account.value.trim()}
   if(manual.value)return request('/match',{...payload(),...destination})
   const id=proxyId.value
   return request('/'+id+'/bind',{version:pick(id).version,...destination})
  }
 }
}
</script>

<template>
<section class="proxy">
 <header><button @click="go('/channels/overview')"><i class="ri-arrow-left-s-line"></i>{{t('连接渠道','Connect channels')}}</button> / <b>{{t('代理管理','Proxy management')}}</b></header>
 <article>
  <div class="hrow">
   <h2 class="grow">{{t('代理管理','Proxy management')}}</h2>
   <button class="btn" :disabled="busy" @click="refresh">{{t('刷新','Refresh')}}</button>
   <button class="btn primary" :disabled="busy||!data" @click="open('add')">{{titles.add}}</button>
  </div>
  <p class="note">{{t('集成与换代理时的「使用已有代理」从这里选择。绑定数为各渠道当前使用该代理的账号数，含手动填写的相同代理。','Choose a saved proxy when connecting or switching accounts. Counts include matching manually entered proxies.')}}</p>
  <p v-if="error&&!mode" role="alert">{{error}}</p>
  <div class="grid-wrap">
   <table>
    <thead><tr><th v-for="title in columns" :key="title">{{title}}</th></tr></thead>
    <tbody>
     <tr v-if="!data?.proxies.length"><td colspan="12" class="empty">{{busy?t('加载中…','Loading…'):data?t('暂无代理，点击右上角「添加代理」','No proxies. Click “Add proxy” to get started.'):t('请刷新重试','Refresh to retry')}}</td></tr>
     <template v-for="p in data?.proxies" :key="p.id">
      <tr>
       <td>{{p.remark||'–'}}</td><td>{{address(p)}} <small>{{p.protocol?.toUpperCase()}}</small></td><td>{{p.username||'–'}}</td><td>{{p.country||'–'}}</td>
       <td v-for="(_,key) in labels" :key="key">{{p[key]}}</td>
       <td>{{p.total}}</td><td>{{formatTime(p.detected_at)}}</td><td>{{formatTime(p.created_at)}}</td>
       <td class="actions">
        <button :disabled="busy" @click="open('edit',p)">{{t('编辑','Edit')}}</button>
        <button :disabled="busy||!data.provider" @click="open('detect',p)">{{t('检测','Check')}}</button>
        <button :disabled="busy||!data.provider" @click="open('bind',p)">{{t('绑定','Link')}}</button>
        <button class="danger" :disabled="busy||links(p).length>0" @click="open('remove',p)">{{t('删除','Delete')}}</button>
       </td>
      </tr>
      <tr v-if="links(p).length">
       <td colspan="12" class="linked"><div v-for="b in links(p)" :key="b.id">
        {{labels[b.channel]}} · {{accountName(b)}}
        <button v-if="b.status==='bound'" :disabled="busy||!data.provider" @click="open('unbind',p,b)">{{t('解绑','Unlink')}}</button>
        <template v-else>{{b.status==='binding'?t('绑定待确认','Link pending'):t('解绑待确认','Unlink pending')}}
         <button :disabled="busy||!data.provider" @click="request('/bindings/'+b.id+'/query',{version:p.version})">{{t('核对状态','Check status')}}</button>
        </template>
       </div></td>
      </tr>
     </template>
    </tbody>
   </table>
  </div>
  <p class="note" v-if="data?.proxies.length&&!data.provider">{{t('尚未配置授权服务商，暂时无法检测和绑定。','Checking and linking require an authorized provider.')}}</p>
 </article>
 <dialog ref="dialog" aria-labelledby="proxy-title" @cancel.prevent="!busy&&close()">
  <form v-if="mode" @submit.prevent="submit">
   <div class="hrow"><h2 id="proxy-title" class="grow">{{titles[mode]}}</h2>
    <button type="button" :aria-label="t('关闭','Close')" :disabled="busy" @click="close"><i class="ri-close-line"></i></button>
   </div>
   <fieldset :disabled="busy">
    <template v-if="mode==='bind'">
     <label><span>{{t('渠道','Channel')}}</span><select class="field" v-model="channel" @change="account=''"><option v-for="(text,key) in labels" :key="key" :value="key">{{text}}</option></select></label>
     <label><span>{{t('渠道账号','Account')}}</span>
      <select v-if="localChannel" class="field" required v-model="account"><option disabled value="">{{t('请选择授权账号','Select authorized account')}}</option><option v-for="a in options" :key="a.id" :value="a.id">{{a.name}} · {{a.id.slice(-6)}}</option></select>
      <input v-else class="field" required maxlength="256" v-model.trim="account" :placeholder="t('服务商授权账号 ID','Provider account ID')">
     </label>
     <label><span>{{t('连接方式','Connection')}}</span><select class="field" v-model="manual"><option :value="false" :disabled="!data.proxies.length">{{t('使用已有代理','Use saved proxy')}}</option><option :value="true">{{t('手动填写','Enter manually')}}</option></select></label>
     <label v-if="!manual"><span>{{t('选择代理','Proxy')}}</span><select v-model="proxyId" class="field" required><option v-for="p in data.proxies" :key="p.id" :value="p.id">{{p.remark}} {{address(p)}} {{p.username}}</option></select></label>
     <p v-if="assigned" role="alert">{{t('请先解绑原代理或核对待确认状态','Unlink the existing proxy or check its pending status first.')}}</p>
    </template>
    <template v-if="fields">
     <label><span><em>*</em>{{t('主机','Host')}}</span><input class="field" required v-model.trim="form.host" maxlength="253" placeholder="proxy.example.com" :disabled="locked"></label>
     <label><span><em>*</em>{{t('端口','Port')}}</span><input class="field" required type="number" v-model.number="form.port" min="1" max="65535" placeholder="1080" :disabled="locked"></label>
     <label><span>{{t('账号','Username')}}</span><input class="field" maxlength="256" v-model.trim="form.username" :placeholder="t('可选','Optional')" :disabled="locked" autocomplete="off"></label>
     <label><span>{{t('密码','Password')}}</span><input type="password" class="field" v-model="form.password" maxlength="1024" autocomplete="new-password" :disabled="locked||clearSecret||!data.key_ready" :placeholder="!data.key_ready?t('未配置加密密钥','Encryption key unavailable'):mode==='edit'&&target.has_password?t('留空保留原密码','Leave blank to keep'):t('可选','Optional')"></label>
     <label v-if="mode==='edit'&&target.has_password&&!locked" class="clear"><input type="checkbox" v-model="clearSecret">{{t('清除原密码','Clear password')}}</label>
     <label><span>{{t('代理备注','Note')}}</span><input class="field" v-model.trim="form.remark" maxlength="128" :placeholder="t('选填，下次可直接选择该代理','Optional name for quick selection')"></label>
     <p v-if="locked" class="muted">{{t('此代理存在绑定或待确认的账号，只能修改备注。','Only notes can change while linked or pending.')}}</p>
    </template>
    <p v-if="mode==='remove'">{{t('确定删除该代理？','Delete this proxy?')}} {{address(target)}}</p>
    <p v-if="mode==='unbind'">{{t('确认解绑后可重新选择其他代理。','After unlinking, you can choose another proxy.')}} {{accountName(link)}} · {{address(target)}}</p>
    <p class="muted" v-if="mode==='detect'||mode==='bind'">{{data.provider?t('确认将连接信息交给授权服务商验证协议和出口。','Confirm sharing connection details with the authorized provider for protocol and exit verification.'):t('尚未配置授权服务商','Authorized provider unavailable')}} {{data.provider}}</p>
    <p v-if="error" role="alert">{{error}}</p>
   </fieldset>
   <footer>
    <button class="btn" type="button" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
    <button class="btn primary" :disabled="busy||mode==='bind'&&(!data.provider||!!assigned)||mode==='unbind'&&!data.provider">{{t('确定','Confirm')}}</button>
   </footer>
  </form>
 </dialog>
</section>
</template>

<style scoped>
.proxy{flex:1;min-width:0;min-height:0;background:#f1f2f5;display:flex;flex-direction:column;color:#28303a}
header{display:flex;align-items:center;gap:12px;background:white;padding:0 16px;min-height:46px;color:#97a1ae}
header button{display:flex;align-items:center;gap:9px;color:#606772}header b{font-weight:500;color:#282f3a}
article{margin:16px;padding:20px;border-radius:10px;background:white;flex:1;overflow:auto}
h2{font-size:17px;font-weight:600}.note{margin:12px 0;color:#737d8c;font-size:12px;line-height:1.7}
.grid-wrap{overflow:auto;border:1px solid #e6e9ef;border-radius:12px}
table{width:100%;border-collapse:separate;border-spacing:0;white-space:nowrap;font-size:13px}
th,td{padding:9px 12px;text-align:center;background:white;max-width:240px;overflow:auto}
th{font-weight:500;background:#f7f8fa;color:#626b79;height:36px}
td{border-top:1px solid #e6e9ef}th:last-child,.actions{position:sticky;right:0;box-shadow:-3px 0 5px #3744540a}
td.empty{height:60px;color:#9299a3}.actions button,.linked button{margin:0 5px;color:var(--blue)}.actions .danger,[role=alert],em{color:#db4253}
.linked{text-align:left;white-space:normal;overflow-wrap:anywhere;background:#f8fbff}.linked div{display:inline-block;margin-right:20px}
dialog{border:0;border-radius:8px;margin:15vh auto 0;padding:16px;width:min(500px,94vw);max-height:80dvh;color:inherit;box-shadow:0 8px 42px #15182930}
dialog::backdrop{background:#0007}fieldset{border:0;display:grid;gap:18px;padding:0;margin:24px 0 32px;min-width:0}
label{display:grid;align-items:center;grid-template-columns:90px minmax(0,1fr);gap:10px;text-align:right}
label.clear{display:flex;justify-content:flex-end}em{margin-right:4px;font-style:normal}
.field{min-width:0;width:100%;height:32px;min-height:32px;padding:0 10px}.field:disabled{background:#f4f5f8;color:#7d8796}
footer{display:flex;gap:12px;justify-content:flex-end}[role=alert]{font-size:13px;margin:10px 0}
@media(max-width:800px){article{margin:8px;padding:12px}.actions,th:last-child{position:static}dialog{margin-top:5vh;max-height:90dvh}label{grid-template-columns:68px minmax(0,1fr)}.empty{text-align:left}}
</style>
