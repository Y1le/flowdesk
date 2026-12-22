<script setup>
import {ref,computed,onMounted} from 'vue'
import {projectApi,t,toast,formatTime} from './client'
const info=ref(null),editing=ref(false),busy=ref(false),error=ref('')
const history=ref(''),limit=ref(''),consent=ref(false)
const labels=computed(()=>({
 pending:t('待识别','Queued'),stale:t('已失效','Stale'),empty:t('无可用内容','No eligible content'),
 cap:t('已达上限','Cap reached'),insufficient:t('积分不足','Insufficient credits'),running:t('处理中，积分冻结','Processing, on hold'),
 unknown:t('结果不明，积分冻结','Unknown, on hold'),rejected:t('服务拒绝，已释放','Rejected, hold released'),
 applied:t('已更新','Applied'),unchanged:t('保持原阶段','Unchanged'),superseded:t('状态已变，未覆盖','Superseded')
}))
const valid=computed(()=>consent.value&&info.value?.ready&&Number.isSafeInteger(history.value)&&history.value>=0&&history.value<=50&&Number.isSafeInteger(limit.value)&&limit.value>=Math.max(1,info.value.committed))
function edit(){
 history.value=limit.value=''
 consent.value=false
 editing.value=true
 error.value=''
}
async function refresh(){
 busy.value=true
 error.value=''
 try{info.value=await projectApi('/stage-ai')}
 catch{info.value=null;error.value=t('无法读取 AI 配置，请检查项目权限。','Unable to load AI settings. Check project access.')}
 finally{busy.value=false}
}
async function save(enable){
 if(busy.value||(enable&&!valid.value))return
 const body={version:info.value.version,enabled:enable}
 if(enable)Object.assign(body,{history:history.value,cap:limit.value,consent:true,quote:info.value.quote})
 busy.value=true
 try{
  await projectApi('/stage-ai','PUT',body)
  editing.value=false
  await refresh()
  toast(t('已保存识别设置','Recognition settings saved'))
 }catch{
  editing.value=false
  await refresh()
  error.value=t('设置、报价或用量已变化，请核对后重新确认。','Review current settings, price and usage before trying again.')
 }finally{busy.value=false}
}
onMounted(refresh)
</script>
<template>
<section class="stage-ai">
 <div class="line">
  <b>{{t('AI 自动识别','Automatic AI recognition')}}</b>
  <span v-if="info" class="grow">{{info.effective?t('已启用','Enabled'):info.enabled?t('暂停，需重新授权','Paused, renew authorization'):t('未启用','Off')}}</span>
  <button class="btn" :disabled="busy||editing" @click="refresh">{{t('刷新','Refresh')}}</button>
  <button v-if="info?.enabled" class="btn" :disabled="busy" @click="save(false)">{{t('关闭识别','Turn off')}}</button>
  <button v-if="info?.ready&&!editing" class="btn primary" :disabled="busy" @click="edit">{{info.enabled?t('修改授权','Edit consent'):t('配置并开启','Set up')}}</button>
 </div>
 <p v-if="error" role="alert">{{error}}</p>
 <template v-if="info">
  <p v-if="!info.lifecycle">{{t('请先开启项目的客户生命周期。','Enable lifecycle for this project first.')}}</p>
  <p v-else-if="info.mode==='byok'">{{t('自带密钥无法核实消费上限，自动识别已停用。','Automatic recognition requires verifiable costs. BYOK is unavailable.')}}</p>
  <p v-else-if="!info.ready">{{t('需先配置平台模型、服务凭证及每次识别的固定积分价格。','Configure a platform model, credentials and a fixed credit rate per recognition.')}}</p>
  <p v-if="info.model">{{info.provider}} · {{info.model}} · {{info.host}} <span v-if="info.price">· {{info.price}} {{t('积分 / 次','credits per request')}} · {{info.rate}}</span></p>
  <p v-if="info.version">{{t('历史消息数','Messages')}} {{info.history}} · {{t('已用与冻结 / 累计上限','Spent and held / cumulative cap')}} {{info.committed}} / {{info.cap}} {{t('积分','credits')}}</p>
  <form v-if="editing" @submit.prevent="save(true)">
   <div class="line">
    <label>{{t('历史消息数（0 至 50）','Recent messages (0–50)')}}<input class="field" v-model.number="history" type="number" required min="0" max="50" step="1" @input="consent=false"></label>
    <label>{{t('项目累计积分上限','Project credit cap')}}<input class="field" v-model.number="limit" type="number" required :min="Math.max(1,info.committed)" max="9007199254740991" step="1" @input="consent=false"></label>
   </div>
   <p>{{t('仅处理授权后结束的接待。0 条不发送消息，不扣费。重开功能不会重置上限。模型判断不变也会计费，结果不明时积分保持冻结。','Only sessions closed after consent qualify. Zero messages means no request or fee. Re-enabling keeps prior usage. Unchanged predictions are billable. Unknown results remain on hold.')}}</p>
   <label><input type="checkbox" v-model="consent" required> {{t('我授权将本次接待的公开对话与启用的阶段名称发送至上述模型，并按所示报价从项目扣除积分。','I authorize sending this session’s public messages and enabled stage names to the model above, and charging the project at the displayed rate.')}}</label>
   <div class="line">
    <button type="button" class="btn" :disabled="busy" @click="editing=false">{{t('取消','Cancel')}}</button>
    <button class="btn primary" :disabled="busy||!valid">{{t('确认授权并启用','Authorize and enable')}}</button>
   </div>
  </form>
  <details v-if="info.jobs.length">
   <summary>{{t('最近识别任务','Recent jobs')}}</summary>
   <div class="job" v-for="j in info.jobs" :key="j.seq">
    <span>{{formatTime(j.created_at)}} · {{j.provider}} · {{j.model}}</span>
    <span>{{labels[j.status]}} · {{j.credits}} {{t('积分','credits')}}</span>
   </div>
  </details>
 </template>
</section>
</template>
<style scoped>
.stage-ai{background:#f5f7fb;padding:14px;border-radius:10px;margin-bottom:16px;font-size:13px;overflow-wrap:anywhere}
.line,.job{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.line b{font-size:14px}
p{color:#596984;line-height:1.55;margin:9px 0}
[role=alert]{color:#bd3645}
form{background:white;padding:14px;border-radius:8px}
form .line:last-child{margin-top:14px}
.field{display:block;margin-top:6px;width:100%}
label{max-width:100%}
summary{cursor:pointer;color:#205ed2}
.job{justify-content:space-between;border-top:1px solid #e1e6ee;padding-top:9px;margin-top:9px}
</style>
