<script setup>
import {ref,computed,watch,onMounted,onUnmounted} from 'vue'
import {state,t,toast,projectApi,formatTime} from './client'
import {clientID} from './chatCommon'

const info=ref(null),open=ref(false),saving=ref(false),reason=ref(''),note=ref(''),error=ref('')
const label=computed(()=>!info.value?t('接待状态','Availability'):!info.value.online?t('离线','Offline'):info.value.busy?t('忙碌','Busy'):t('在线','Online'))
let seq=0,previous=null
async function refresh(){
 if(saving.value||!state.project)return
 const n=++seq
 try{
  const data=await projectApi('/busy')
  if(n!==seq)return
  if(info.value?.online_id!==data.online_id||info.value?.busy_id!==data.busy_id){
   reason.value=note.value=''
   previous=null
  }
  info.value=data
  error.value=''
 }catch{if(n===seq){info.value=null;error.value=t('状态读取失败','Cannot read availability')}}
}
function show(){
 open.value=true
 refresh()
}
async function update(availability){
 if(!info.value||saving.value)return
 const v=info.value
 saving.value=true
 error.value=''
 seq++
 try{
  if(typeof availability==='boolean'){
   await projectApi('/roster/availability','PUT',{online:availability})
   info.value=await projectApi('/busy')
   previous=null
  }else{
   const body=v.busy?{busy:false,busy_id:v.busy_id,online_id:v.online_id}:{busy:true,reason:reason.value.trim(),note:note.value.trim(),online_id:v.online_id}
   const signature=JSON.stringify(body)
   if(previous?.signature!==signature)previous={signature,request_id:clientID()}
   info.value=await projectApi('/busy','PUT',{...body,request_id:previous.request_id})
   previous=null
   reason.value=note.value=''
  }
  open.value=false
  toast(label.value)
 }catch(e){
  saving.value=false
  await refresh()
  error.value=e.status===409?t('状态已变化，请重新核对。','Status changed. Review and retry.'):t('无法更新状态，请检查排班与输入。','Could not update. Check your shift and inputs.')
 }finally{saving.value=false}
}
let poll
onMounted(()=>{
 watch(()=>state.version,refresh,{immediate:true})
 poll=setInterval(()=>{if(!document.hidden)refresh()},30000)
})
onUnmounted(()=>{seq++;clearInterval(poll)})
</script>
<template>
<button class="activity" @click="show" :aria-label="t('接待状态','Availability')+' · '+label" :title="label">
 <i :class="{live:info?.online,busy:info?.busy}"></i><span>{{label}}</span>
</button>
<Teleport to="body">
 <div class="shade modal" v-if="open" @click.self="!saving&&(open=false)" @keydown.esc="!saving&&(open=false)">
  <form class="sheet presence" role="dialog" aria-modal="true" @submit.prevent="update()">
   <h3>{{t('接待状态','Availability')}} · {{label}}</h3>
   <p v-if="error" role="alert">{{error}}</p>
   <button v-if="!info" type="button" class="btn" @click="refresh">{{t('刷新','Refresh')}}</button>
   <template v-else-if="!info.online">
    <p class="muted">{{info.can_go_online?t('上线后可切换为忙碌。','Go online before starting a busy period.'):t('已开启排班控制，当前不在班次内。','Roster control is enabled. You are off duty.')}}</p>
    <button type="button" class="btn primary" :disabled="saving||!info.can_go_online" @click="update(true)">{{t('上线','Go online')}}</button>
   </template>
   <template v-else>
    <template v-if="info.busy">
     <strong>{{info.reason}}</strong>
     <small>{{t('开始于','Since')}} {{formatTime(info.started_at)}}</small>
     <p v-if="info.note">{{info.note}}</p>
    </template>
    <template v-else>
     <label>{{t('忙碌原因','Busy reason')}}<input class="field" required maxlength="64" v-model="reason" autofocus></label>
     <label>{{t('备注（选填）','Note (optional)')}}<textarea class="field" rows="3" maxlength="500" v-model="note"></textarea></label>
    </template>
    <button class="btn primary" type="submit" :disabled="saving||(!info.busy&&!reason.trim())">{{info.busy?t('结束忙碌','End busy period'):t('开始忙碌','Set busy')}}</button>
    <button class="btn" type="button" :disabled="saving" @click="update(false)">{{t('下线','Go offline')}}</button>
   </template>
   <button type="button" class="btn" :disabled="saving" @click="open=false">{{t('关闭','Close')}}</button>
  </form>
 </div>
</Teleport>
</template>
<style scoped>
.activity{display:inline-flex;align-items:center;gap:6px;color:#344961;font-size:13px;white-space:nowrap;padding:6px}
.activity i{width:10px;height:10px;background:#93a1b6;border-radius:50%;box-shadow:0 0 0 3px #ffffffa6}
.activity i.live{background:#13a675}
.activity i.busy{background:#e48824}
.presence{display:grid;gap:12px;max-width:94vw;overflow-wrap:anywhere}
.presence .field{display:block;margin-top:5px;width:100%}
.presence p{white-space:pre-wrap;margin:0}
[role=alert]{color:#a92c38}
@media(max-width:800px){.activity span{display:none}.activity{min-height:32px;padding:6px}}
</style>
