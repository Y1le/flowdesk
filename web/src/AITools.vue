<script setup>
import { ref, computed, watch } from 'vue'
import { state, projectApi, go, t, toast, formatTime } from './client'
import { toolNames, toolStates } from './ToolsAssistant.vue'

const data=ref(null), policy=ref(null), consent=ref(false), error=ref(''), busy=ref(false)
const names=computed(toolNames), statuses=computed(toolStates)
const active=computed(()=>data.value?.effective?t('已授权','Authorized'):data.value?.enabled?t('授权已失效','Grant expired'):t('已关闭','Off'))
const allowed=computed(()=>{
 const p=policy.value,d=data.value
 if(!d?.quote||!p?.tools.length||p.cap<Math.max(d.spent+d.frozen,d.price)||p.call_limit<=d.calls)return false
 if(p.tools.includes('qc')&&(!p.labels?.length||p.labels.length>20))return false
 return !p.tools.includes('tag')||(d.tags.length>0&&d.tags.length<=30)
})
let seq=0
async function load(){
 const id=++seq
 data.value=null
 error.value=''
 consent.value=false
 if(state.project?.role!=='owner')return
 try{
  const d=await projectApi('/ai/tools')
  if(id!==seq)return
  data.value=d
  policy.value={...d.policy,labels:(d.policy.labels||[]).filter(x=>d.labels.includes(x)),tools:d.policy.tools.filter(k=>d.media||!['image','voice'].includes(k))}
  if(!d.staff.some(x=>x.id===policy.value.staff))policy.value.staff=''
 }catch{if(id===seq)error.value=t('无法读取工具设置。','Could not load tool settings.')}
}
async function save(enabled){
 if(busy.value||!data.value)return
 const id=seq,d=data.value,p={...policy.value}
 if(!p.tools.includes('candidates')){p.auto=false;p.staff=''}
 if(!p.tools.includes('qc'))p.labels=[]
 busy.value=true
 error.value=''
 try{
  await projectApi('/ai/tools','PUT',{enabled,version:d.version,...(enabled?{policy:p,consent:consent.value,quote:d.quote}:{})})
  if(id!==seq)return
  toast(enabled?t('工具授权已保存','Tool grant saved'):t('已停用工具','Tools disabled'))
  await load()
 }catch(e){if(id===seq)error.value=e.status===409?t('设置、费率或目录已变化，请刷新后重新确认。','Settings, price or catalog changed. Refresh and confirm again.'):t('请检查预算、工具和授权范围。','Check the budget, tools and permissions.')}
 finally{busy.value=false}
}
watch(()=>[state.project?.id,state.project?.role],load,{immediate:true})
watch(policy,()=>consent.value=false,{deep:true})
</script>
<template>
 <section class="tools">
  <div class="card stack">
   <header><h3>{{t('AI 工具','AI tools')}} · {{active}}</h3><button class="btn" :disabled="busy" @click="load">{{t('刷新','Refresh')}}</button></header>
   <nav>
    <button class="btn" @click="go('/ai-agent/employee')">{{t('模型与员工','Models and staff')}}</button>
    <button class="btn" @click="go('/customer/session-qc/analysis')">{{t('会话分析 · 独立授权','Session analysis · Separate grant')}}</button>
    <button class="btn" @click="go('/customer/session-qc')">{{t('人工质检','Manual QC')}}</button>
    <button class="btn" @click="go('/customer/tags')">{{t('客户标签','Customer tags')}}</button>
   </nav>
   <template v-if="data">
    <p v-if="!data.quote" class="warn">{{t('请先配置可用的项目模型与工具费率。','Configure the project model and tool pricing first.')}}</p>
    <p v-else>{{data.provider}} · {{data.model}} · {{data.host}} · {{data.mode==='byok'?t('自带密钥，供应商另计费','Own key, billed by provider'):data.price+t(' 积分/次',' credits per call')+' · '+data.rate}}</p>
    <div class="stats">
     <span>{{t('已用积分','Spent')}} <b>{{data.spent}}</b></span>
     <span>{{t('冻结积分','Held')}} <b>{{data.frozen}}</b></span>
     <span>{{t('累计调用','Calls')}} <b>{{data.calls}}</b></span>
    </div>
    <p>{{t('工具仅提供建议。客服确认后可填入回复框，仍需手动发送。质检和打标均保留人工操作。','Tools suggest only. Agents can insert drafts and must send them manually. People submit scores and tags.')}}</p>
    <button v-if="data.enabled" class="btn stop" :disabled="busy" @click="save(false)">{{t('停用全部工具','Disable all tools')}}</button>
   </template>
  </div>
  <form v-if="data&&policy" class="card stack" @submit.prevent="save(true)">
   <h3>{{t('项目授权范围','Project permissions')}}</h3>
   <div class="grid">
    <label v-for="(name,k) in names" :key="k" class="choice">
     <input type="checkbox" v-model="policy.tools" :value="k" :disabled="!data.media&&['image','voice'].includes(k)">{{name}}
    </label>
   </div>
   <small v-if="!data.media">{{t('图片和语音供应商尚未接入。','Image and voice providers are not connected.')}}</small>
   <div class="grid">
    <label>{{t('最近公开消息数','Recent public messages')}}<input type="number" min="1" max="30" required v-model.number="policy.history"></label>
    <label>{{t('累计积分上限','Lifetime credit cap')}}<input type="number" :min="Math.max(data.price,data.spent+data.frozen)" required v-model.number="policy.cap"></label>
    <label>{{t('累计调用上限','Lifetime call limit')}}<input type="number" :min="data.calls+1" required v-model.number="policy.call_limit"></label>
   </div>
   <div v-if="policy.tools.includes('candidates')" class="grid">
    <label>{{t('候选条数','Candidates')}}<input type="number" min="1" max="5" required v-model.number="policy.candidates"></label>
    <label>{{t('知识范围','Knowledge scope')}}<select v-model="policy.staff"><option value="">{{t('不引用知识库','No knowledge base')}}</option><option v-for="x in data.staff" :key="x.id" :value="x.id">{{x.name}} · v{{x.version}}</option></select></label>
    <label class="choice"><input type="checkbox" v-model="policy.auto">{{t('接待员打开会话时，对授权后的最新来信自动生成一次','Generate once for new inbound messages in an open assigned chat')}}</label>
   </div>
   <div class="stack" v-if="policy.tools.includes('qc')">
    <b>{{t('管理员可在已结束会话中质检。请选择 1 至 20 个可用标签。','Owners can review closed sessions. Choose 1 to 20 QC labels.')}}</b>
    <nav><label v-for="x in data.labels" :key="x" class="choice"><input type="checkbox" v-model="policy.labels" :value="x">{{x}}</label></nav>
   </div>
   <details v-if="policy.tools.includes('tag')" open>
    <summary>{{t('只发送 AI 标签规则，需配置 1 至 30 条','Only AI tag rules are shared. Configure 1 to 30.')}} · {{data.tags.length}}</summary>
    <p v-for="x in data.tags" :key="x.name">{{x.name}} · {{x.rule}}</p>
   </details>
   <label class="choice"><input type="checkbox" required v-model="consent">{{t('我授权将所选工具所需的本段公开消息、回复草稿、员工指令与匹配的知识片段、标签规则或所选文件发给上述供应商，按次计费。拒绝也占用调用次数。','I authorize sharing the selected tools’ inputs with this provider at the shown price. Inputs may include public session messages, reply drafts, staff instructions, matched knowledge, tag rules or selected files. Rejections count toward the call limit.')}}</label>
   <button class="btn primary" :disabled="busy||!consent||!allowed">{{t('确认授权并保存','Authorize and save')}}</button>
  </form>
  <p role="alert" v-if="error" class="error">{{error}}</p>
  <div v-if="data" class="card stack">
   <h3>{{t('近期调用','Recent calls')}}</h3>
   <p v-if="!data.runs.length">{{t('暂无调用记录','No calls yet')}}</p>
   <article v-for="x in data.runs" :key="x.request_id">
    <header><b>{{names[x.tool]}} · {{x.automatic?t('自动','Auto'):t('手动','Manual')}}</b>{{statuses[x.status]}} · {{x.credits}} {{t('积分','credits')}}</header>
    <small>{{formatTime(x.created_at)}} · {{x.provider}} · {{x.model}} · {{x.rate||'BYOK'}} · {{x.request_id}}</small>
   </article>
  </div>
 </section>
</template>
<style scoped>
.tools,.stack{display:grid;gap:14px;grid-template-columns:minmax(0,1fr);overflow-wrap:anywhere}
.tools{max-width:980px;margin:auto;font-size:14px;color:#273951}
.card{padding:20px}.tools h3,.tools p{margin:0;line-height:1.6}
nav,header,.choice,.stats{display:flex;align-items:center;flex-wrap:wrap;gap:10px}
header{justify-content:space-between}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(210px,100%),1fr));gap:12px}
.choice{flex-wrap:nowrap;line-height:1.55}.tools input[type=checkbox]{width:16px;height:16px;flex-shrink:0;accent-color:#2563eb}
.tools input[type=number],select{display:block;width:100%;margin-top:6px;border:1px solid #d6dfeb;border-radius:8px;padding:9px;background:white}
small{color:#617087}.stats span{background:#f2f6fc;border-radius:8px;padding:10px;flex:1;min-width:112px}.stats b{display:block;font-size:18px;margin-top:6px}
article{border-top:1px solid #e4eaf2;padding-top:12px;line-height:1.7}.stop,.warn{color:#b45309}summary{cursor:pointer}
@media(max-width:600px){.card{padding:14px}.tools .btn{white-space:normal;height:auto;min-height:36px}}
</style>
