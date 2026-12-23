<script setup>
import {computed,onBeforeUnmount,ref,watch} from 'vue'
import {state,t,go,projectApi,toast,formatTime} from './client'
const config=ref(null),busy=ref(false),loading=ref(false),error=ref(''),consent=ref(false),history=ref(''),cap=ref('')
const owner=computed(()=>state.project?.role==='owner')
const used=computed(()=>config.value.spent+config.value.frozen)
const states=computed(()=>({
 pending:t('排队','Queued'),stale:t('授权已变更或已有标注','Grant changed or already annotated'),
 empty:t('无可用来信','No eligible messages'),cap:t('达到预算','Budget reached'),insufficient:t('积分不足','Insufficient credits'),
 running:t('已冻结，处理中','Reserved, processing'),unknown:t('结果待核，保持冻结','Uncertain, credits held'),
 rejected:t('请求被拒，已解冻','Rejected, released'),applied:t('已分析','Applied'),
 abstained:t('模型无法判断，已结算','Abstained, charged'),superseded:t('结果未采用，已结算','Superseded, charged')
}))
let seq=0
async function load(){
 const id=++seq
 config.value=null;consent.value=false;error.value=''
 if(!owner.value)return
 loading.value=true
 try{
  const d=await projectApi('/analysis-ai')
  if(seq!==id)return
  config.value=d;history.value=d.history||'';cap.value=d.cap||''
 }catch{if(seq===id)error.value=t('设置读取失败，请刷新。','Unable to load settings. Refresh to retry.')}
 finally{if(seq===id)loading.value=false}
}
async function save(enabled){
 if(busy.value||!config.value)return
 const id=seq,d=config.value
 const fields={version:d.version,enabled}
 if(enabled)Object.assign(fields,{consent:consent.value,quote:d.quote,history:history.value,cap:cap.value})
 busy.value=true;error.value=''
 try{
  await projectApi('/analysis-ai','PUT',fields)
  if(id!==seq)return
  toast(enabled?t('授权已保存','Authorization saved'):t('自动分析已关闭','Automatic analysis disabled'))
  await load()
 }catch(e){
  if(id===seq)error.value=e.status===409?t('模型、分类、费率或授权已变化。请刷新后重新确认。','The model, labels, price or grant changed. Refresh and confirm again.'):t('检查授权、消息范围和累计上限。','Check consent, message scope and cumulative cap.')
 }finally{busy.value=false}
}
watch([owner,()=>state.project?.id],load,{immediate:true})
watch([history,cap],()=>consent.value=false)
onBeforeUnmount(()=>seq++)
</script>
<template>
 <section class="analysis-ai" v-if="owner">
  <header>
   <h3>{{t('会话 AI 自动分析','Automatic session analysis')}}</h3>
   <button class="btn" @click="load" :disabled="busy||loading">{{t('刷新设置与用量','Refresh settings and usage')}}</button>
  </header>
  <p v-if="error" class="error" role="alert">{{error}}</p>
  <template v-if="config">
   <header>
    <strong>{{config.effective?t('已授权','Authorized'):config.enabled?t('当前授权已失效','Grant inactive'):t('已关闭','Off')}}</strong>
    <button v-if="config.enabled" class="btn" :disabled="busy" @click="save(false)">{{t('停用自动分析','Disable analysis')}}</button>
   </header>
   <div class="stats">
    <div>{{t('累计已用','Spent')}}<b>{{config.spent}}</b></div>
    <div>{{t('冻结中','Held')}}<b>{{config.frozen}}</b></div>
    <div>{{t('独立预算上限','Analysis cap')}}<b>{{config.cap||'—'}}</b></div>
   </div>
   <p>{{t('此预算只用于会话分析，扣减项目积分。停用、换模型或重新授权不会重置用量。','This separate analysis budget uses project credits. Usage persists across model changes, disabling and new grants.')}}</p>
   <div class="notice">
    <strong>{{config.provider||'—'}} · {{config.model||'—'}} · {{config.host||'—'}}</strong>
    <p>{{t('每段','Per session')}} {{config.price||'—'}} {{t('积分','credits')}} · {{t('费率版本','Rate')}} {{config.rate||'—'}}</p>
    <button class="blue" @click="go('/ai-agent/employee')">{{t('查看项目模型设置','View project model settings')}}</button>
   </div>
   <p v-if="!config.ready">{{t('需选择可用的平台积分模型、配置分析费率，并启用 1 至 100 个分类。自带密钥暂不可用。','Choose a platform credit model, configure an analysis price and enable 1–100 categories. Personal keys are unavailable.')}}</p>
   <form v-else @submit.prevent="save(true)">
    <p>{{t('仅分析本次授权后关闭的接待段，不补跑历史。启用分类名称和本段最近的访客来信会发送到上述模型，每条最多 1000 个字符。正文可能包含个人信息。不会附带内部备注、客服回复、客户资料或数据库 ID。','Only sessions closed after this authorization qualify. Enabled category names and recent visitor messages in that session go to the model above, up to 1,000 characters per message. Text may contain personal data. Private notes, staff replies, customer profile fields and database IDs are excluded.')}}</p>
    <details><summary>{{t('发送的分类名称','Category names shared')}} · {{config.categories.length}}</summary><p v-for="c in config.categories" :key="c.id">{{c.main}} / {{c.sub}}</p></details>
    <label>{{t('最近访客来信条数（1 至 50）','Recent visitor messages (1–50)')}}<input required type="number" min="1" max="50" step="1" class="field" v-model.number="history"></label>
    <label>{{t('会话分析累计积分上限','Total analysis credit cap')}}<input required type="number" :min="Math.max(1,used)" max="9007199254740991" step="1" class="field" v-model.number="cap"></label>
    <p>{{t('人工标注优先。已发出的请求即使模型无法判断或结果被人工覆盖，仍按约定结算。结果不明时保留冻结，不自动重发。修改模型或启用分类后需重新授权。','Manual annotations take priority. Completed requests are charged even if the model abstains or a manual result supersedes them. Unknown outcomes remain held without automatic retries. Model or category changes require new consent.')}}</p>
    <label><span><input type="checkbox" required v-model="consent"> {{t('我确认以上模型、发送范围、费率和预算，授权自动分析。','I authorize analysis with the model, data scope, price and budget shown.')}}</span></label>
    <button class="btn primary" :disabled="busy||!consent">{{config.effective?t('重新授权','Replace grant'):t('授权并启用','Authorize and enable')}}</button>
   </form>
   <h3>{{t('最近 20 次任务','Last 20 jobs')}}</h3>
   <small v-if="!config.jobs.length">{{t('暂无任务','No jobs')}}</small>
   <div v-for="j in config.jobs" :key="j.seq" class="job">
    <span :title="j.session_id">{{formatTime(j.updated_at)}} · {{j.session_id.slice(0,8)}} · {{j.provider}} / {{j.model}}</span>
    <span>{{states[j.status]}} · {{j.credits}} {{t('积分','credits')}}</span>
   </div>
  </template>
 </section>
</template>
<style scoped>
.analysis-ai,form,label{display:grid;grid-template-columns:minmax(0,1fr);gap:12px}
header,.job{display:flex;flex-wrap:wrap;justify-content:space-between;gap:10px;align-items:center}
.job{padding:10px 0;border-bottom:1px solid #e5edf5}
h3,p{margin:0}p,.job,summary{font-size:13px;line-height:1.65;color:#526480}
.notice,.stats div{background:#f1f6ff;border-radius:9px;padding:13px;overflow-wrap:anywhere}
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(128px,1fr));gap:10px}
.stats b{display:block;font-size:20px;margin-top:6px}
.error{color:#ba3240}.blue{color:#245bc4;padding:0;margin-top:8px}
label{gap:5px}.field{min-width:0;max-width:260px}
</style>
