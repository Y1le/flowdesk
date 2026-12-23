<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,toast} from './client'

const root='/reports/alerts'
const owner=computed(()=>state.project?.role==='owner')
const data=ref(null),editing=ref(null),loading=ref(false),busy=ref(false),error=ref(''),page=ref(1),tab=ref('pending')
const labels=computed(()=>({unassigned:t('未分配积压','Unassigned backlog'),first_wait:t('最长人工首响等待','Longest first reply wait')}))
const tabs=computed(()=>({pending:t('未确认告警','Unacknowledged'),acked:t('已确认未恢复','Acknowledged'),history:t('历史记录','History')}))
const stamp=computed(()=>new Intl.DateTimeFormat('sv-SE',{timeZone:state.project.timezone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit'}))
const when=v=>v?stamp.value.format(new Date(v)):'—'
const unit=k=>k==='first_wait'?t('分钟','min'):t('人','customers')
const rows=computed(()=>{
 if(!data.value)return []
 if(tab.value==='history')return data.value.history
 return data.value.active.filter(a=>Boolean(a.ack_at)===(tab.value==='acked'))
})
const count=k=>k==='history'?data.value.count:data.value.active.filter(a=>Boolean(a.ack_at)===(k==='acked')).length
let seq=0
async function load(){
 const id=++seq
 if(!owner.value)return
 loading.value=true;error.value=''
 try{
  const result=await projectApi(root+'?page='+page.value)
  if(id!==seq)return
  if(!result.rules)throw new Error()
  data.value=result
 }catch{
  if(id===seq){data.value=null;error.value=t('告警读取失败，请刷新。','Unable to load alerts. Refresh to retry.')}
 }finally{if(id===seq)loading.value=false}
}
function edit(row){
 const {metric,enabled,threshold,version}=row
 editing.value={metric,enabled,threshold,version};error.value=''
}
async function write(path,payload={}){
 if(busy.value)return
 busy.value=true;error.value=''
 try{
  await projectApi(root+path,'POST',payload)
  editing.value=null;page.value=1
  toast(path==='/config'?t('配置已保存并完成检查','Settings saved and checked'):path==='/check'?t('已检查当前指标','Metrics checked'):t('已确认，恢复后将移入历史','Acknowledged until recovery'))
  await load()
 }catch(e){
  error.value=e.status===409?t('配置或告警已变化，请刷新后重试。','Rule or alert changed. Refresh and try again.'):t('操作失败，请检查权限和阈值。','Check your permissions and threshold.')
 }finally{busy.value=false}
}
watch([owner,()=>state.project?.id],()=>{data.value=null;editing.value=null;page.value=1;tab.value='pending';load()},{immediate:true})
watch(()=>state.version,()=>{if(!busy.value&&!editing.value)load()})
onBeforeUnmount(()=>seq++)
</script>
<template>
 <section class="alerts">
  <header><h2>{{t('异常告警','Alerts')}}</h2><small>{{state.project.timezone}}</small></header>
  <p v-if="!owner" class="panel">{{t('仅项目所有者可查看和管理告警。','Only project owners can view and manage alerts.')}}</p>
  <template v-else>
   <div class="tools">
    <button class="btn primary" :disabled="busy||loading" @click="write('/check')"><i class="ri-refresh-line"></i>{{t('刷新并检查','Refresh and check')}}</button>
    <small>{{t('站内告警 · 后台每 30 秒检查已开启的规则，不发送外部消息。','In-app only. Enabled rules are checked every 30 seconds. No external notifications.')}}</small>
   </div>
   <p v-if="error&&!editing" class="error" role="alert">{{error}}</p>
   <p v-if="loading&&!data" role="status">{{t('读取中…','Loading…')}}</p>
   <template v-if="data">
    <h3>{{t('告警配置','Alert settings')}}</h3>
    <div class="cards">
     <article class="panel" v-for="r in data.rules" :key="r.metric">
      <header><strong>{{labels[r.metric]}}</strong><span :class="{on:r.enabled}">{{r.enabled?t('已启用','Enabled'):t('已关闭','Off')}}</span></header>
      <p>{{t('最近检测','Last reading')}} <b>{{r.last_value??'—'}}</b> {{unit(r.metric)}} · {{t('阈值','Threshold')}} ≥ {{r.threshold}} {{unit(r.metric)}}</p>
      <small>{{r.metric==='first_wait'?t('网站已来信但尚无人工首响的进行中接待段，自首条来信起按整分钟取最大值。','Longest whole-minute wait from first incoming website message in an active session without a human reply.'):t('有访客来信且仍未分配的网站接待段，每客户计一次。','Website customers with an incoming message and an active unassigned session.')}}</small>
      <header><small>{{when(r.checked_at)}}</small><button class="btn" :disabled="busy" @click="edit(r)">{{t('配置','Configure')}}</button></header>
     </article>
    </div>
    <div class="tools">
     <button class="btn" v-for="(title,key) in tabs" :key="key" :class="{primary:key===tab}" @click="tab=key">{{title}} · {{count(key)}}</button>
    </div>
    <p class="empty panel" v-if="!rows.length"><i class="ri-notification-3-line"></i>{{tab==='history'?t('暂无历史记录','No history'):t('暂无告警','No alerts')}}</p>
    <article class="panel" v-for="r in rows" :key="r.id">
     <header>
      <strong>{{labels[r.metric]}} · {{r.initial_value}} {{unit(r.metric)}}</strong>
      <button class="btn primary" v-if="tab==='pending'" :disabled="busy" @click="write('/'+r.id+'/ack')">{{t('确认告警','Acknowledge')}}</button>
      <span v-if="r.end_reason" :class="{on:r.end_reason==='recovered'}">{{r.end_reason==='disabled'?t('规则已关闭','Rule disabled'):t('已恢复','Recovered')}}</span>
     </header>
     <p>{{t('触发阈值','Opening threshold')}} ≥ {{r.threshold}} · {{t('峰值','Peak')}} {{r.peak_value}} {{unit(r.metric)}}</p>
     <small>{{t('触发','Opened')}} {{when(r.opened_at)}}</small>
     <small v-if="r.ack_at">{{t('确认','Acknowledged')}} {{r.acknowledged_by}} · {{when(r.ack_at)}}</small>
     <small v-if="r.ended_at">{{t('结束','Ended')}} {{when(r.ended_at)}} · {{r.end_value}} {{unit(r.metric)}}</small>
    </article>
    <footer v-if="tab==='history'&&data.count>25">
     <button class="btn" :disabled="page<=1||loading" @click="page--;load()">{{t('上一页','Previous')}}</button>
     {{page}} / {{Math.ceil(data.count/25)}}
     <button class="btn" :disabled="page*25>=data.count||loading" @click="page++;load()">{{t('下一页','Next')}}</button>
    </footer>
    <div v-if="editing" class="mask" @click.self="!busy&&(editing=null)" @keydown.esc="!busy&&(editing=null)">
     <form role="dialog" aria-modal="true" class="panel" @submit.prevent="write('/config',editing)">
      <h3>{{labels[editing.metric]}}</h3>
      <label><input type="checkbox" v-model="editing.enabled"> {{t('开启告警','Enable alert')}}</label>
      <label>{{t('触发阈值','Threshold')}} · {{unit(editing.metric)}} <input type="number" min="1" max="100000" step="1" class="field" v-model.number="editing.threshold" required></label>
      <small>{{t('达到或超过阈值时触发。确认后继续监测，低于阈值自动恢复。关闭规则会结束当前告警并保留记录。','Triggers at or above the threshold. Acknowledgement keeps monitoring active. A lower reading recovers the alert. Disabling a rule archives its open alert.')}}</small>
      <p v-if="error" class="error" role="alert">{{error}}</p>
      <footer>
       <button class="btn" type="button" :disabled="busy" @click="editing=null;load()">{{t('取消','Cancel')}}</button>
       <button class="btn primary" :disabled="busy">{{t('保存并检查','Save and check')}}</button>
      </footer>
     </form>
    </div>
   </template>
  </template>
 </section>
</template>
<style scoped>
.alerts,.panel{display:grid;gap:14px;grid-template-columns:minmax(0,1fr);font-size:14px;color:#253650}
header,.tools,footer{display:flex;flex-wrap:wrap;align-items:center;gap:10px}
header{justify-content:space-between}footer{justify-content:flex-end}
h2,h3,p{margin:0}h2{font-size:19px}h3{font-size:16px}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(310px,100%),1fr));gap:14px}
.panel{padding:16px;background:white;border-radius:12px;border:1px solid #e8edf4;overflow-wrap:anywhere}
small,.empty{font-size:13px;color:#607089;line-height:1.6}
span{color:#52637b;background:#edf1f6;padding:4px 8px;border-radius:7px;font-size:12px}
.on{color:#117657;background:#def7ef}.error{color:#bd3045}
.empty{text-align:center;padding:34px}.empty i{font-size:25px;color:#6d91cb}
.mask{position:fixed;inset:0;z-index:80;background:#0f172a59;display:grid;place-items:center;padding:14px}
form.panel{width:min(440px,100%);min-width:0;max-height:92dvh;overflow:auto;padding:20px}
.field{display:block;width:100%;margin-top:6px}
@media(max-width:680px){.panel{padding:12px}.tools .btn{flex:1 1 auto}}
</style>
