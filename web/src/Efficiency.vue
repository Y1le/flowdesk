<script setup>
import {ref,computed,watch,onMounted,onUnmounted} from 'vue'
import {state,t,projectApi,formatTime,toast} from './client'
const base='/reports/ai-efficiency'
const owner=computed(()=>state.project?.role==='owner')
const report=ref(null),members=ref([]),tab=ref(0),draft=ref(null)
const error=ref(''),loading=ref(false),saving=ref(false)
const from=ref(''),to=ref(''),member=ref(''),channel=ref('')
const total=computed(()=>report.value.total)
const params=computed(()=>report.value.parameters)
const tabs=computed(()=>t(['提效概览','降本分析','成员效率','渠道效率','AI 质检','经营洞察'],['Overview','Cost analysis','Members','Channels','AI quality','Insights']))
const format=(v,n=2)=>v==null?'—':Number(v).toLocaleString(t('zh-CN','en-US'),{maximumFractionDigits:n})
const usd=v=>v==null?'—':new Intl.NumberFormat('en-US',{style:'currency',currency:'USD'}).format(v)
const label=c=>c==='widget'?t('网站插件','Web widget'):t('来源未记录','Unknown source')
const unavailable=computed(()=>t(['AI 参与会话','AI 自动解决率','人均接待提升','响应时间下降'],['AI-served conversations','AI resolution rate','Capacity increase per agent','Response time reduction']))
const max=computed(()=>Math.max(1,...Object.values(report.value.daily).map(row=>row.classifications)))
let seq=0
async function refresh(){
 const n=++seq
 if(!owner.value)return
 loading.value=true
 error.value=''
 const q=new URLSearchParams({member:member.value,channel:channel.value})
 if(from.value||to.value){q.set('from',from.value);q.set('to',to.value)}
 try{
  const [data,people]=await Promise.all([projectApi(base+'?'+q),projectApi('/members')])
  if(n!==seq)return
  report.value=data
  from.value=data.from;to.value=data.to;members.value=people
 }catch(e){
  if(n!==seq)return
  report.value=null
  error.value=e.status===400?t('日期最长 366 天，请检查筛选项。','Check filters and select up to 366 days.'):t('读取失败，请检查权限。','Cannot load. Check your access.')
 }finally{if(n===seq)loading.value=false}
}
function edit(){
 const p=params.value
 draft.value={cost:p.hourly_cents/100,seconds:p.classification_seconds??'',hours:p.day_minutes/60,version:p.version}
 error.value=''
}
async function save(){
 if(saving.value)return
 saving.value=true
 const d=draft.value
 try{
  await projectApi(base+'/parameters','PUT',{version:d.version,hourly_cents:Math.round(d.cost*100),classification_seconds:d.seconds,day_minutes:Math.round(d.hours*60)})
  draft.value=null
  toast(t('成本参数已保存','Cost assumptions saved'))
  await refresh()
 }catch(e){
  if(e.status===409){draft.value=null;await refresh()}
  error.value=t('参数已变化或输入有误，请核对后重试。','Settings changed or invalid. Review and retry.')
 }finally{saving.value=false}
}
onMounted(()=>watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{
 from.value=to.value=channel.value=member.value=''
 report.value=draft.value=null
 members.value=[]
 refresh()
},{immediate:true}))
onUnmounted(()=>seq++)
</script>

<template>
<section class="efficiency card">
 <div class="line">
  <h2 class="grow">{{t('AI 提效报表','AI efficiency')}}</h2>
  <small v-if="report">{{report.zone}} · {{formatTime(report.as_of)}}</small>
  <button v-if="report&&owner" class="btn" @click="edit">{{t('成本参数设置','Cost settings')}}</button>
 </div>
 <p v-if="!owner">{{t('仅项目所有者可查看。','Project owners only.')}}</p>
 <template v-else>
  <form class="line" @submit.prevent="refresh">
   <label>{{t('从','From')}} <input class="field" type="date" v-model="from" required :disabled="loading"></label>
   <label>{{t('至','To')}} <input class="field" type="date" v-model="to" :min="from" required :disabled="loading"></label>
   <select class="field" v-model="member" :disabled="loading" :aria-label="t('成员','Member')">
    <option value="">{{t('所有成员','All members')}}</option>
    <option v-for="m in members" :key="m.id" :value="m.id">{{m.name}}</option>
   </select>
   <select class="field" v-model="channel" :disabled="loading" :aria-label="t('渠道','Channel')">
    <option value="">{{t('所有渠道','All channels')}}</option>
    <option v-for="c in ['widget','unknown']" :key="c" :value="c">{{label(c)}}</option>
   </select>
   <button class="btn primary" :disabled="loading">{{t('查询','Search')}}</button>
  </form>
  <p v-if="error&&!draft" role="alert">{{error}}</p>
  <p v-if="loading">{{t('统计中…','Loading…')}}</p>
  <template v-if="report">
   <div class="line tabs">
    <button v-for="(name,i) in tabs" :key="i" class="btn" :class="{primary:i===tab}" @click="tab=i">{{name}}</button>
   </div>
   <p class="muted">{{report.from}} – {{report.to}} · {{t('当前 AI 数据仅覆盖生命周期辅助分类。模型调试、自动化和人工质检均排除。','AI usage covers lifecycle classification only. Tests, automation and manual reviews are excluded.')}}</p>
   <template v-if="tab<=1">
    <div class="metrics">
     <div>{{t('AI 估算节省工时','Estimated hours saved')}}<strong>{{format(total.saved_hours,4)}}</strong></div>
     <div>{{t('折算工作日','Workdays saved')}}<strong>{{format(total.saved_days,5)}}</strong></div>
     <div>{{t('估算人力成本（美元）','Estimated labor value (USD)')}}<strong>{{usd(total.saved_usd)}}</strong></div>
     <div>{{t('成功分类 / 实际改写','Classifications / updates')}}<strong>{{total.classifications}} / {{total.applied}}</strong></div>
    </div>
    <p v-if="params.classification_seconds==null">{{t('请先设置人工单次分类耗时，才能估算节省。','Set manual seconds per classification to estimate savings.')}}</p>
   </template>

   <template v-if="tab===0">
    <h3>{{t('按日分类趋势','Daily classification trend')}}</h3>
    <div class="line"><span class="blue">{{t('成功分类','Classified')}}</span><span class="green">{{t('实际改写','Stage updated')}}</span></div>
    <div class="trend">
     <div v-for="day in report.dates" :key="day" :title="day">
      <small>{{report.daily[day]?.classifications||0}} / {{report.daily[day]?.applied||0}}</small>
      <i :style="{height:100*(report.daily[day]?.classifications||0)/max+'px'}"></i>
      <i class="applied" :style="{height:100*(report.daily[day]?.applied||0)/max+'px'}"></i>
      <small>{{day.slice(5)}}</small>
     </div>
    </div>
    <h3>{{t('同时段 AI 与人工接待','AI and human service in the same period')}}</h3>
    <div class="scroll">
     <table><thead><tr><th>{{t('来源','Source')}}</th><th>{{t('接待会话','Conversations')}}</th><th>{{t('首响样本','First replies')}}</th><th>{{t('平均首响（秒）','Average first reply (s)')}}</th></tr></thead>
      <tbody><tr><td>{{t('人工客服','Human')}}</td><td>{{total.human_conversations}}</td><td>{{total.human_sessions}}</td><td>{{format(total.avg_first)}}</td></tr>
      <tr><td>{{t('AI 客服','AI agent')}}</td><td colspan="3">{{t('尚未采集 AI 对客回复','No AI service telemetry')}}</td></tr></tbody>
     </table>
    </div>
    <p>{{t('辅助分类涉及会话','Conversations with AI classification')}} · {{total.classified_conversations}}</p>
    <div class="metrics"><div v-for="x in unavailable" :key="x">{{x}}<b>{{t('未采集','Unavailable')}}</b></div></div>
   </template>
   <template v-else-if="tab===1">
    <h3>{{t('估算依据','Estimate assumptions')}}</h3>
    <p>{{t('节省工时 = 实际改写次数 × 单次人工分类秒数 ÷ 3600。','Hours saved = stage updates × manual seconds per classification ÷ 3600.')}}</p>
    <p>{{total.applied}} × {{format(params.classification_seconds)}} ÷ 3600 × {{usd(params.hourly_cents/100)}} = {{usd(total.saved_usd)}}</p>
    <p>{{t('每工作日小时数','Hours per workday')}} · {{format(params.day_minutes/60)}}</p>
    <p>{{t('估算为被替代的人工工作量，不代表实付或净利润。','Estimates represent displaced manual effort. Actual payments and net profit are measured separately.')}}</p>
    <div class="metrics">
     <div>{{t('分类已结算积分','Settled credits')}}<strong>{{total.settled}}</strong></div>
     <div>{{t('冻结积分','Held credits')}}<strong>{{total.held}}</strong></div>
     <div>{{t('已计费但状态变化','Paid but superseded')}}<strong>{{total.superseded}}</strong></div>
    </div>
   </template>
   <template v-else-if="tab===2||tab===3">
    <p>{{t('分类按完成日与接待段负责人归属，人工首响按接待开始日与回复人归属。','Classification uses completion date and session assignee. Human first replies use session start date and reply author.')}}</p>
    <div class="scroll">
     <table><thead><tr>
      <th>{{tab===2?t('成员','Member'):t('渠道','Channel')}}</th>
      <th>{{t('成功分类','Classified')}}</th><th>{{t('改写阶段','Updates')}}</th><th>{{t('估算节省工时','Est. hours saved')}}</th>
      <th>{{t('人工首响样本','Human samples')}}</th><th>{{t('平均首响（秒）','First reply (s)')}}</th>
     </tr></thead><tbody>
      <tr v-for="x in tab===2?report.members:report.channels" :key="x.member||x.channel||'none'">
       <td>{{tab===2?x.name||t('未分配','Unassigned'):label(x.channel)}}</td><td>{{x.classifications}}</td><td>{{x.applied}}</td>
       <td>{{format(x.saved_hours,4)}}</td><td>{{x.human_sessions}}</td><td>{{format(x.avg_first)}}</td>
      </tr>
     </tbody></table>
    </div>
    <p v-if="!(tab===2?report.members:report.channels).length">{{t('暂无样本','No samples')}}</p>
   </template>
   <p v-else-if="tab===4">{{t('未采集 AI 质检结果。人工评分、复核和申诉不纳入本页。','AI review outcomes are unavailable. Manual scores, reviews and disputes are excluded.')}}</p>
   <template v-else>
    <p>{{t('成功分类','Classified')}} {{total.classifications}} · {{t('阶段保持不变','Unchanged')}} {{total.unchanged}} · {{t('因状态已变而未覆盖','Superseded')}} {{total.superseded}}</p>
    <p>{{t('结果不明，需对账','Unknown results requiring reconciliation')}} · {{total.uncertain}}</p>
    <p>{{t('缺少 AI 接待与对照组数据，无法判断人均接待提升、响应改善或收入变化。','AI service and control-group data are unavailable. Capacity, response and revenue changes cannot be attributed.')}}</p>
   </template>
  </template>
  <div v-if="draft" class="shade modal">
   <form class="sheet" role="dialog" aria-modal="true" @submit.prevent="save">
    <h3>{{t('成本参数设置','Cost assumptions')}}</h3>
    <label>{{t('人均小时成本（美元）','Hourly labor cost (USD)')}}<input class="field" type="number" v-model.number="draft.cost" step=".01" required min="0" max="1000000"></label>
    <label>{{t('人工单次分类耗时（秒）','Manual seconds per classification')}}<input class="field" type="number" v-model.number="draft.seconds" step="1" required min="0" max="86400"></label>
    <label>{{t('每日工作小时数','Hours per workday')}}<input class="field" type="number" v-model.number="draft.hours" step=".25" required min=".25" max="24"></label>
    <p>{{t('价格仅用于估算。保存会按新参数重算历史估算，不会扣减积分。','For estimates only. Saving updates historical estimates without charging credits.')}}</p>
    <p v-if="error" role="alert">{{error}}</p>
    <div class="line">
     <button type="button" class="btn" :disabled="saving" @click="draft=null;error=''">{{t('取消','Cancel')}}</button>
     <button class="btn primary" :disabled="saving">{{t('保存','Save')}}</button>
    </div>
   </form>
  </div>
 </template>
</section>
</template>
<style scoped>
.efficiency{min-width:0;max-width:100%;font-size:14px;line-height:1.55}
.line,.trend{display:flex;gap:10px;align-items:center}
.line{flex-wrap:wrap;margin-bottom:14px}
h2{margin:0}
.tabs{border-bottom:1px solid #e1e8f0;padding-bottom:12px}
.metrics{display:grid;gap:10px;grid-template-columns:repeat(auto-fit,minmax(min(180px,100%),1fr))}
.metrics div{padding:16px;background:#f4f7fc;border-radius:10px;color:#556989}
.metrics strong,.metrics b{display:block;margin-top:5px}
.metrics strong{color:#19365d;font-size:23px}
.trend{height:162px;align-items:end;overflow:auto;text-align:center}
.trend div{min-width:62px;flex:1}
.trend small{display:block;color:#718095}
.trend i{display:inline-block;vertical-align:bottom;width:20%;background:#3777de;border-radius:3px 3px 0 0}
.trend .applied{background:#14a47e}
.green{color:#008866}
.scroll{overflow:auto}
table{width:100%;text-align:left;white-space:nowrap;border-collapse:collapse}
td,th{padding:12px;border-bottom:1px solid #edf0f5}
th{background:#f5f8fb}
.field{max-width:100%;min-width:0;width:auto}
.sheet{max-width:94vw}
.sheet .field{display:block;width:100%;margin:4px 0 12px}
[role=alert]{color:#b63147}
</style>
