<script setup>
import {ref,computed,watch,onMounted,onUnmounted} from 'vue'
import {state,t,projectApi,formatTime,toast} from './client'
import {saveCsv} from './chatCommon'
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
const channels=['widget','unknown','whatsapp','whatsapp_api','line']
const label=c=>({widget:t('默认网站插件','Default web widget'),unknown:t('来源未记录','Unknown source'),whatsapp:'WhatsApp',whatsapp_api:'WhatsApp API',line:'LINE'})[c]
const memberName=x=>x.name||t('未分配','Unassigned')
const metrics=computed(()=>[
 {key:'sessions',name:t('接待段','Sessions')},
 {key:'per_agent_day',name:t('人均日接待（段）','Sessions per agent-day'),change:'capacity_lift'},
 {key:'avg_first',name:t('平均首次响应（秒）','Average first response (s)'),change:'response_reduction'},
 {key:'avg_duration',name:t('平均处理时长（秒）','Average handling time (s)'),change:'duration_reduction'}
])
const samples=computed(()=>[
 {key:'assigned',name:t('有成员归属的接待段','Sessions with an agent')},
 {key:'agent_days',name:t('活跃成员日','Active agent-days')},
 {key:'first_samples',name:t('首响样本','First response samples')},
 {key:'closed',name:t('已关闭样本','Closed sessions')}
])
const evidence=computed(()=>[
 ['candidate_sessions',t('生成候选','Suggestions')],
 ['translated_sessions',t('翻译','Translation')],
 ['polished_sessions',t('润色或纠错','Rewrite or proofread')],
 ['auto_sessions',t('AI 自动回复','AI auto-reply')]
])
const selected=ref('sessions')
const metric=(x,group,key)=>x?.[group+'_'+key]??(key==='sessions'?0:null)
const trend=computed(()=>report.value.dates.map(day=>{
 const x=report.value.daily[day]
 return {day,ai:metric(x,'ai',selected.value),manual:metric(x,'manual',selected.value)}
}))
const peak=computed(()=>Math.max(0,...trend.value.flatMap(x=>[x.ai,x.manual]))||1)
function compare(x,key){
 const n=x[key]
 if(n==null)return '—'
 if(!n)return t('持平','No change')
 const word=key==='capacity_lift'?(n>0?t('提升','Up'):t('下降','Down')):(n>0?t('缩短','Shorter'):t('延长','Longer'))
 return word+' '+format(Math.abs(n)*100)+'%'
}
function download(){
 const r=report.value
 const groupNames=[t('AI 参与','AI-assisted'),t('纯人工','Human only')]
 const fields=[...metrics.value,...samples.value]
 const changes=metrics.value.filter(m=>m.change)
 const header=[t('维度','Dimension'),t('范围','Scope'),...groupNames.flatMap(g=>fields.map(m=>g+' · '+m.name)),
  ...changes.map(m=>m.name+' · '+t('对比','Comparison')),...evidence.value.map(([,name])=>name+t('（段）',' (sessions)')),
  t('渠道候选任务','Channel suggestion jobs'),t('渠道自动回复','Channel auto-replies')]
 const line=(type,name,x)=>[type,name,...['ai','manual'].flatMap(g=>fields.map(m=>metric(x,g,m.key)??(m.change?null:0))),
  ...changes.map(m=>compare(x,m.change)),...evidence.value.map(([key])=>x[key]??0),null,null]
 const scope=[r.from,r.to,r.zone,r.member?members.value.find(m=>m.id===r.member)?.name||r.member:t('所有成员','All members'),r.channel?label(r.channel):t('所有渠道','All channels')].join(' · ')
 const rows=[header,line(t('合计','Total'),scope,r.total),
  ...r.dates.map(d=>line(t('日期','Date'),d,r.daily[d]||{})),
  ...r.members.map(x=>line(t('成员','Member'),memberName(x),x)),
  ...r.channels.map(x=>line(t('渠道','Channel'),label(x.channel),x)),
  ...r.channel_events.map(x=>[t('渠道事件','Channel events'),label(x.channel),...Array(header.length-4).fill(null),x.candidate_jobs,x.auto_replies])]
 saveCsv('ai-efficiency-'+r.from+'-'+r.to,rows)
}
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
    <option v-for="c in channels" :key="c" :value="c">{{label(c)}}</option>
   </select>
   <button class="btn primary" :disabled="loading">{{t('查询','Search')}}</button>
   <button type="button" class="btn" :disabled="!report||loading" @click="download"><i class="ri-download-line"></i>{{t('导出提效 CSV','Export efficiency CSV')}}</button>
  </form>
  <p v-if="error&&!draft" role="alert">{{error}}</p>
  <p v-if="loading">{{t('统计中…','Loading…')}}</p>
  <template v-if="report">
   <div class="line tabs">
    <button v-for="(name,i) in tabs" :key="i" class="btn" :class="{primary:i===tab}" @click="tab=i">{{name}}</button>
   </div>
   <p class="muted">{{report.from}} – {{report.to}} · {{report.zone}} · {{report.channel?label(report.channel):t('所有渠道','All channels')}}</p>
   <template v-if="tab===0">
    <h3>{{t('AI 增效看板','AI impact')}}</h3>
    <p>{{t('同期 AI 参与 vs 纯人工','AI-assisted vs human only in the same period')}}</p>
    <p v-if="!total.ai_sessions&&!total.manual_sessions" class="muted">{{t('当前筛选下暂无可比较的接待段。','No session samples for these filters.')}}</p>
    <div class="scroll">
     <table><thead><tr>
      <th>{{t('指标','Metric')}}</th><th>{{t('AI 参与','AI-assisted')}}</th><th>{{t('纯人工','Human only')}}</th><th>{{t('对比','Comparison')}}</th>
     </tr></thead><tbody>
      <tr v-for="m in metrics" :key="m.key">
       <td>{{m.name}}</td><td class="blue">{{format(metric(total,'ai',m.key))}}</td>
       <td class="green">{{format(metric(total,'manual',m.key))}}</td><td>{{compare(total,m.change)}}</td>
      </tr>
      <tr v-for="m in samples" :key="m.key" class="muted">
       <td>{{m.name}}</td><td>{{metric(total,'ai',m.key)}}</td><td>{{metric(total,'manual',m.key)}}</td><td>—</td>
      </tr>
     </tbody></table>
    </div>
    <p>{{t('AI 参与会话','AI-assisted conversations')}} {{total.ai_service_conversations}} · {{t('按段统计，同一段可使用多项功能。','A session can use several features.')}}</p>
    <div class="metrics">
     <div v-for="[key,name] in evidence" :key="key">{{name}}<strong>{{total[key]}} {{t('段','sessions')}}</strong></div>
    </div>
    <p class="muted">{{t('候选生成后即计入，未发送也算。成功翻译、改写、纠错或 AI 自动回复也计入。同一接待段只算一次。其余有人工公开回复的段归入纯人工。','Generated suggestions count even when unsent. Successful translations, rewrites, corrections and AI auto-replies also count. Each session counts once. Other sessions with a public agent reply are human only.')}}</p>
    <details>
     <summary>{{t('查看计算口径','How metrics are calculated')}}</summary>
     <p>{{t('按接待开始日统计。优先归属首位人工回复者，其次是接待段负责人、首位成功使用工具的成员。人均日接待 = 本组有成员归属的段数 ÷ 本组去重的成员与日期组合数。','Sessions use the start date. Attribution uses the first human responder, then the assignee, then the first successful tool user. Capacity divides attributed sessions by distinct active agent and day pairs in each group.')}}</p>
     <p>{{t('首响从开始计至首次人工或 AI 公开回复，规则自动回复不计。处理时长从开始计至关闭。无回复不计首响，未关闭不计处理时长。','First response measures time to the first public agent or AI reply, excluding rule messages. Duration measures start to close. Unanswered sessions have no response sample. Open sessions have no duration sample.')}}</p>
     <p>{{t('对比以同期纯人工为基准。缺少样本或基准为零时显示“—”。两组客群和任务可能不同，差异不能单独证明 AI 带来的效果。','The same-period human-only group provides the baseline. Missing samples or a zero baseline give “—”. Differences in customers and tasks can also affect results.')}}</p>
    </details>
    <div class="line">
     <h3 class="grow">{{t('AI 提效趋势','AI efficiency trend')}}</h3>
     <select class="field" v-model="selected" :aria-label="t('趋势指标','Trend metric')">
      <option v-for="m in metrics" :key="m.key" :value="m.key">{{m.name}}</option>
     </select>
    </div>
    <div class="line"><span class="blue">{{t('AI 参与','AI-assisted')}}</span><span class="green">{{t('纯人工','Human only')}}</span></div>
    <div class="trend impact">
     <div v-for="x in trend" :key="x.day" :title="x.day">
      <small>{{format(x.ai)}} / {{format(x.manual)}}</small>
      <i :style="{height:100*x.ai/peak+'px'}"></i>
      <i class="applied" :style="{height:100*x.manual/peak+'px'}"></i>
      <small>{{x.day.slice(5)}}</small>
     </div>
    </div>
   </template>
   <template v-if="tab===0||tab===3">
    <h3>{{t('独立渠道事件','Channel events')}}</h3>
    <p class="muted">{{t('WhatsApp、WhatsApp API 和 LINE 无接待段或成员归属。按任务更新时间单列候选和已受理或送达的自动回复，筛选成员时排除。','WhatsApp, WhatsApp API and LINE have no session or agent attribution. Suggestions and accepted or delivered replies use job update time and are excluded when filtering by agent.')}}</p>
    <div v-if="report.channel_events.length" class="scroll">
     <table><thead><tr><th>{{t('渠道','Channel')}}</th><th>{{t('候选任务','Suggestion jobs')}}</th><th>{{t('自动回复','Auto-replies')}}</th></tr></thead>
      <tbody><tr v-for="x in report.channel_events" :key="x.channel"><td>{{label(x.channel)}}</td><td>{{x.candidate_jobs}}</td><td>{{x.auto_replies}}</td></tr></tbody>
     </table>
    </div>
    <p v-else>{{t('当前筛选下暂无渠道事件。','No channel events for these filters.')}}</p>
   </template>
   <template v-if="tab<=1">
    <h3>{{t('生命周期辅助分类','Lifecycle classification')}}</h3>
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
    <p>{{t('辅助分类涉及会话','Conversations with AI classification')}} · {{total.classified_conversations}}</p>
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
      <th>{{t('AI 参与（段）','AI-assisted sessions')}}</th><th>{{t('纯人工（段）','Human-only sessions')}}</th>
      <th>{{t('人均日接待对比','Capacity change')}}</th><th>{{t('首响对比','Response change')}}</th><th>{{t('处理时长对比','Duration change')}}</th>
      <th>{{t('成功分类','Classified')}}</th><th>{{t('改写阶段','Updates')}}</th><th>{{t('估算节省工时','Est. hours saved')}}</th>
      <th>{{t('人工首响样本','Human samples')}}</th><th>{{t('平均首响（秒）','First reply (s)')}}</th>
     </tr></thead><tbody>
      <tr v-for="x in tab===2?report.members:report.channels" :key="x.member||x.channel||'none'">
       <td>{{tab===2?memberName(x):label(x.channel)}}</td><td>{{x.ai_sessions}}</td><td>{{x.manual_sessions}}</td>
       <td>{{compare(x,'capacity_lift')}}</td><td>{{compare(x,'response_reduction')}}</td><td>{{compare(x,'duration_reduction')}}</td>
       <td>{{x.classifications}}</td><td>{{x.applied}}</td>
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
    <p v-for="m in metrics.filter(m=>m.change)" :key="m.key">{{m.name}} · {{compare(total,m.change)}}</p>
    <p>{{t('同期对比仅描述样本差异。缺少独立解决结果，无法计算 AI 自动解决率。','Comparisons describe the observed groups. Independent resolution outcomes are unavailable.')}}</p>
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
.impact div{min-width:max-content;padding:0 4px}
.blue{color:#2863be}
.green{color:#008866}
summary{cursor:pointer;color:#2863be}
.scroll{overflow:auto}
table{width:100%;text-align:left;white-space:nowrap;border-collapse:collapse}
td,th{padding:12px;border-bottom:1px solid #edf0f5}
th{background:#f5f8fb}
.field{max-width:100%;min-width:0;width:auto}
.sheet{max-width:94vw}
.sheet .field{display:block;width:100%;margin:4px 0 12px}
[role=alert]{color:#b63147}
</style>
