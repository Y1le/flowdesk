<script setup>
import {ref,computed,onMounted} from 'vue'
import {t,projectApi,failure,toast,formatTime} from './client'
const base='/open-platform'
const data=ref(null),busy=ref(false),form=ref(null),issued=ref(null),tab=ref('apps'),selected=ref('')
const scopes=computed(()=>({contacts:t('客户资料','Contacts'),conversations:t('会话状态','Conversations'),messages:t('公开消息','Public messages'),events:t('事件回调','Webhooks')}))
const events=['收到消息','发送消息','发送结果','收到评论','回复评论','通话更新','分配会话','关闭会话','更新客户','阶段变化','渠道状态','渠道掉线']
const logs=computed(()=>(data.value?.logs||[]).filter(row=>!selected.value||row.client_id===selected.value))
const statuses={queued:'排队中',sending:'发送中',delivered:'已送达',retry:'等待重试',failed:'失败',cancelled:'已取消'}
const create=()=>{form.value={name:'',enabled:false,version:0,scopes:[],hooks:[]}}
function edit(row){form.value=JSON.parse(JSON.stringify({id:row.id,name:row.name,enabled:row.enabled,version:row.version,scopes:row.scopes,hooks:row.hooks}))}
async function load(){
 busy.value=true
 try{data.value=await projectApi(base)}catch(e){failure(e)}
 finally{busy.value=false}
}
async function apply(action,row){
 if(busy.value)return
 if(action!=='save'&&!confirm(t('旧密钥或当前访问权限将立即失效，尚未发出的旧回调将取消。继续吗？','Current access will change immediately. Unsent callbacks will be cancelled. Continue?')))return
 busy.value=true
 try{
  const {id,...body}=row
  const result=action==='save'?await projectApi(base+(id?'/'+id:''),id?'PUT':'POST',body):await projectApi(base+'/'+id+'/'+action,'POST',{version:row.version})
  form.value=null
  if(result.secret)issued.value=result
  toast(t('已更新应用','Application updated'))
  await load()
 }catch(e){
  if(e.status===409)toast(t('名称重复或配置已变化，请刷新核对。','Duplicate name or stale settings. Refresh and check.'))
  else if(e.status===400)toast(t('请检查分组名称、地址和权限。','Check group names, URLs and permissions.'))
  else failure(e)
 }finally{busy.value=false}
}
async function copy(value){try{await navigator.clipboard.writeText(value);toast(t('已复制','Copied'))}catch{toast(t('请手动复制','Select and copy manually'))}}
onMounted(load)
</script>
<template>
<section class="open card">
 <header><h2>{{t('开放平台','Open platform')}}</h2><button class="btn" :disabled="busy||!!form" @click="load">{{t('刷新','Refresh')}}</button>
 <button class="btn primary" v-if="!issued&&!form&&tab==='apps'" :disabled="busy||!data?.ready" @click="create">{{t('创建应用','Create app')}}</button></header>
 <div v-if="issued" class="box">
  <h3>{{t('请立即安全保存，仅显示一次','Save these credentials now. Shown once.')}}</h3>
  <div v-for="(title,key) in {id:'App ID',secret:t('查询密钥','Query key'),webhook_secret:t('回调验签密钥','Webhook key')}" :key="key" class="token">
   <b>{{title}}</b><code>{{issued[key]}}</code><button class="btn" @click="copy(issued[key])">{{t('复制','Copy')}}</button>
  </div>
  <button class="btn primary" @click="issued=null">{{t('已保存，关闭','Saved, close')}}</button>
 </div>
 <form v-else-if="form" @submit.prevent="apply('save',form)">
  <label>{{t('应用名称','App name')}}<input class="field" required maxlength="64" v-model.trim="form.name"></label>
  <label><input type="checkbox" v-model="form.enabled">{{t('启用应用','Enable app')}}</label>
  <h3>{{t('授权范围','Permissions')}}</h3>
  <div class="bar"><label v-for="(name,key) in scopes" :key="key"><input type="checkbox" v-model="form.scopes" :value="key">{{name}}</label></div>
  <p class="muted">{{t('保存配置会取消旧版待投递事件。关闭回调权限后不再发送。','Saving cancels pending events from the prior version. No events are sent without webhook permission.')}}</p>
  <template v-if="form.scopes.includes('events')">
   <header><h3>{{t('分组回调','Callback groups')}}</h3><button class="btn" type="button" :disabled="form.hooks.length>=12" @click="form.hooks.push({label:'',destination:'',events:[],enabled:false})">{{t('添加地址','Add target')}}</button></header>
   <p class="notice">{{t('仅填写公开 HTTPS 地址，地址中请勿包含密钥、查询参数或片段。','Use public HTTPS endpoints without secrets, query strings or fragments.')}}</p>
   <datalist id="callback-presets"><option v-for="url in data.destinations" :key="url" :value="url"/></datalist>
   <div class="box" v-for="(hook,index) in form.hooks" :key="index">
    <label>{{t('分组名称','Group name')}}<input v-model.trim="hook.label" class="field" required maxlength="64"></label>
    <label>{{t('回调地址','Delivery URL')}}<input class="field" type="url" maxlength="500" list="callback-presets" required placeholder="https://example.org/events" v-model.trim="hook.destination"/></label>
    <div class="bar"><label><input type="checkbox" v-model="hook.enabled">{{t('启用分组','Enable group')}}</label><button type="button" class="btn" @click="form.hooks.splice(index,1)">{{t('移除','Remove')}}</button></div>
    <p>{{!hook.enabled?t('已停用','Paused'):hook.events.length?t('仅推送已选事件','Selected events only'):t('未勾选任何事件，将推送全部 12 类。','No selection sends all 12 event types.')}}</p>
    <div class="options"><label v-for="(name,i) in data.events" :key="name"><input type="checkbox" v-model="hook.events" :value="name">{{t(events[i],name)}}</label></div>
   </div>
  </template>
  <div class="bar"><button type="button" class="btn" :disabled="busy" @click="form=null">{{t('取消','Cancel')}}</button><button class="btn primary" :disabled="busy">{{t('保存配置','Save settings')}}</button></div>
 </form>
 <template v-else>
  <div class="bar tabs"><button class="btn" v-for="(title,key) in {apps:t('我的应用','My apps'),history:t('推送记录','Deliveries'),help:t('接入文档','Integration guide')}" :class="{primary:key===tab}" :key="key" @click="tab=key">{{title}}</button></div>
  <p v-if="data&&!data.ready" class="notice">{{t('需平台配置独立的开放平台主密钥才可签发应用密钥。','Configure the platform signing key to issue credentials.')}}</p>
  <template v-if="data&&tab==='apps'">
   <p class="muted">{{t('每个应用只访问本项目已授权的数据，每分钟限 120 次。内部备注不开放。','Permissions apply to this project only. Up to 120 reads a minute. Internal notes stay private.')}}</p>
   <p v-if="!data.items.length" class="empty">{{t('暂无应用。创建应用后选择查询权限与回调分组。','Create an application to grant access and subscribe to events.')}}</p>
   <article v-for="item in data.items" :key="item.id">
    <header><h3>{{item.name}}</h3><span>{{item.enabled?t('已启用','Enabled'):t('已停用','Disabled')}}</span></header>
    <p><code>{{item.id}}</code> · v{{item.version}}</p>
    <p>{{item.scopes.map(k=>scopes[k]).join(' / ')||t('无权限','No permissions')}} · {{item.hooks.length}} {{t('个分组','groups')}} · {{item.usage}} / 120</p>
    <div class="bar"><button class="btn" :disabled="busy||!data.ready" @click="edit(item)">{{t('编辑','Edit')}}</button><button class="btn" :disabled="busy||!data.ready" @click="apply('rotate',item)">{{t('轮换密钥','Rotate keys')}}</button><button class="btn" v-if="item.enabled" :disabled="busy" @click="apply('disable',item)">{{t('停用','Disable')}}</button></div>
   </article>
  </template>
  <template v-if="data&&tab==='history'">
   <select class="field" v-model="selected" :aria-label="t('应用','App')"><option value="">{{t('全部应用','All applications')}}</option><option v-for="item in data.items" :value="item.id" :key="item.id">{{item.name}}</option></select>
   <p class="muted">{{t('项目最近 100 条投递记录','Last 100 deliveries in this project')}}</p>
   <p v-if="!logs.length">{{t('暂无记录','No deliveries')}}</p>
   <article v-for="row in logs" :key="row.id"><b>#{{row.id}} · {{row.label}} · {{row.event}}</b><p>{{formatTime(row.created_at)}} · {{t(statuses[row.state],row.state)}} · HTTP {{row.status||'—'}} · {{row.attempts}} / 5</p></article>
  </template>
  <article v-if="tab==='help'">
   <h3>{{t('查询接口','Read API')}}</h3><p v-for="r in ['contacts','conversations','messages']" :key="r"><code>GET /api/open/v1/{{r}}?after=…</code></p>
   <p>{{t('每页最多 100 条。以最后一条 ID 续查。使用秒级时间戳和每次唯一的随机串。','Page by the last ID, up to 100 per request. Use Unix seconds and a fresh nonce.')}}</p>
   <code>X-App-ID · X-Timestamp · X-Nonce · X-Signature</code><p><code>HMAC-SHA256(queryKey, GET + "\n" + pathAndQuery + "\n" + timestamp + "\n" + nonce)</code></p>
   <h3>{{t('回调验签','Webhook verification')}}</h3><p><code>HMAC-SHA256(webhookKey, timestamp + "\n" + rawBody)</code></p>
   <p>{{t('使用小写十六进制签名，按 event_id 去重。只推送事件与资源编号，最多尝试五次。','Use lowercase hex signatures. Deduplicate by event_id. Only metadata and IDs are sent, with up to five attempts.')}}</p>
  </article>
 </template>
</section>
</template>
<style scoped>
.open{height:100%;overflow:auto;font-size:14px;color:#253754;line-height:1.6;overflow-wrap:anywhere}
header,.bar,.token{display:flex;align-items:center;flex-wrap:wrap;gap:10px}
h2,h3{margin:0 auto 0 0;font-size:18px}h3{font-size:16px}.tabs{margin:18px 0}
article,.box{border:1px solid #dee6f1;padding:16px;border-radius:12px;margin:14px 0}.box{background:#f5f9ff}
.empty,.notice{padding:20px;border-radius:10px;background:#f4f7fc;color:#526883}.notice{background:#fff6e2;color:#8d5a0c}
label{display:block;margin:10px 0}.field{max-width:100%}label .field{display:block;width:min(100%,520px);margin-top:5px}
.options{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(200px,100%),1fr))}
.token{margin:12px 0}.token code{flex:1;min-width:150px;user-select:all}input[type=checkbox]{vertical-align:middle;margin-right:6px}
@media(max-width:650px){.open,.box,article{padding:12px}header{gap:6px}.btn{white-space:normal;height:auto;min-height:32px}}
</style>
