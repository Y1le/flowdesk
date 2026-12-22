<script setup>
import {computed,onMounted,ref} from 'vue'
import {t,state,projectApi,formatTime,toast,failure} from './client'
import {clientID} from './chatCommon'
const root='/reports/digests'
const page=ref(1), count=ref(0), history=ref([]), current=ref(null), notes=ref(''), busy=ref(false)
const from=ref(''), to=ref(''), changed=computed(()=>current.value && current.value.notes!==notes.value)
let pending
const title=kind=>({day:t('日报','Daily'),week:t('周报','Weekly'),scheduled:t('自动周报','Scheduled weekly'),custom:t('区间报告','Custom')})[kind]
const metrics=computed(()=>{
 if(!current.value)return []
 const v=current.value.snapshot.total
 const secs=x=>x==null?'—':x+t(' 秒',' s')
 return [
  [t('接待客户','Customers'),v.customers],[t('新客户','New customers'),v.new_customers],
  [t('接待段','Sessions'),v.sessions],[t('已结束','Closed'),v.closed],
  [t('客户回聊','Visitor returns'),v.visitor_returns],[t('成员回聊','Agent returns'),v.staff_returns],
  [t('平均首响','Avg. first reply'),secs(v.first_seconds)],[t('平均响应','Avg. response'),secs(v.response_seconds)],
  [t('评价样本','Ratings'),v.rated],[t('平均星级','Average stars'),v.rating??'—']
 ]
})
const text=computed(()=>{
 const v=current.value
 if(!v)return ''
 return [title(v.kind)+' · '+v.first_day+' – '+v.last_day+' · '+v.zone,
 ...metrics.value.map(([name,value])=>name+'  '+value),
 ...v.snapshot.topics.map(x=>'# '+x.label+'  '+x.n),
 '',notes.value].join('\n')
})
async function run(task){
 if(busy.value)return
 busy.value=true
 try{await task()}catch(e){if(e.status===409)toast(t('内容已更新，请重新打开报告核对。','Report changed. Reopen it before saving.'));else failure(e)}
 finally{busy.value=false}
}
async function list(n){
 const data=await projectApi(root+'?page='+n)
 history.value=data.items
 count.value=data.count
 page.value=n
}
function load(v){current.value=v;notes.value=v.notes}
function canSwitch(){return !changed.value||window.confirm(t('放弃本次未保存的修改？','Discard unsaved notes?'))}
function generate(kind){
 if(!canSwitch())return
 run(async()=>{
  const p=kind==='custom'?{kind,from:from.value,to:to.value}:{kind}
  const signature=JSON.stringify(p)
  if(pending?.signature!==signature)pending={signature,id:clientID()}
  load(await projectApi(root,'POST',{...p,request_id:pending.id}))
  pending=null
  await list(1)
 })
}
function open(id){if(canSwitch())run(async()=>load(await projectApi(root+'/'+id)))}
function save(){
 run(async()=>{
  const v=current.value
  load(await projectApi(root+'/'+v.id,'PATCH',{notes:notes.value,version:v.version}))
  toast(t('修改已保存','Saved'))
 })
}
function download(){
 const link=document.createElement('a')
 link.href=URL.createObjectURL(new Blob(['\uFEFF'+text.value],{type:'text/plain;charset=utf-8'}))
 link.download='FlowDesk-'+current.value.first_day+'-'+current.value.last_day+'.txt'
 link.click()
 setTimeout(()=>URL.revokeObjectURL(link.href),1000)
}
async function copy(){
 try{await navigator.clipboard.writeText(text.value);toast(t('报告已复制','Report copied'))}
 catch{toast(t('无法访问剪贴板，请导出报告。','Clipboard unavailable. Export the report instead.'))}
}
const plan=ref(null), enabled=ref(false)
const weekdays=computed(()=>t(['周一','周二','周三','周四','周五','周六','周日'],['Monday','Tuesday','Wednesday','Thursday','Friday','Saturday','Sunday']))
async function settings(){plan.value=await projectApi(root+'/schedule');enabled.value=plan.value.enabled}
function savePlan(){
 run(async()=>{
  const updated=await projectApi(root+'/schedule','PUT',plan.value)
  plan.value=updated;enabled.value=updated.enabled
  toast(t('计划已保存','Schedule saved'))
 })
}
onMounted(()=>run(async()=>{await Promise.all([list(1),settings()])}))
</script>
<template>
 <section class="digests">
  <div class="card">
   <div class="hrow">
    <h3 class="grow">{{t('自动周报','Report digests')}}</h3>
    <button class="btn primary" :disabled="busy" @click="generate('day')">{{t('生成日报','Daily report')}}</button>
    <button class="btn" :disabled="busy" @click="generate('week')">{{t('生成周报','Weekly report')}}</button>
   </div>
   <p class="muted">{{state.project.timezone}} · {{t('日报统计昨天，周报统计上周一至周日。也可以指定最多 366 天。','Daily covers yesterday. Weekly covers last Monday through Sunday. Select up to 366 days for a custom report.')}}</p>
   <form class="hrow" @submit.prevent="generate('custom')">
    <input class="field" type="date" v-model="from" :max="to" required :aria-label="t('起始日','From')">
    <input class="field" type="date" v-model="to" :min="from" required :aria-label="t('结束日','To')">
    <button class="btn" :disabled="busy">{{t('生成指定区间','Generate date range')}}</button>
   </form>
   <details>
    <summary>{{t('每周自动生成','Weekly schedule')}} · {{plan?(enabled?t('已开启','Enabled'):t('未开启','Off')):'—'}}</summary>
    <p class="muted">{{t('按项目时区生成上周报告，只保留在项目内。更改设置后，从下一个计划时间起生效。','Generate the previous week’s report in the project time zone. Reports stay in this project. Changes apply at the next scheduled time.')}}</p>
    <form v-if="plan" class="hrow" @submit.prevent="savePlan">
     <label><input type="checkbox" v-model="plan.enabled" :disabled="busy"> {{t('启用','Enable')}}</label>
     <select class="field" :disabled="busy" v-model="plan.weekday" :aria-label="t('生成日','Day')"><option v-for="(day,i) in weekdays" :key="day" :value="i+1">{{day}}</option></select>
     <input class="field" required v-model="plan.clock" type="time" :disabled="busy" :aria-label="t('生成时间','Time')">
     <button class="btn" :disabled="busy">{{t('保存计划','Save schedule')}}</button>
     <button type="button" class="btn" :disabled="busy" @click="run(settings)">{{t('重新读取','Reload')}}</button>
    </form>
    <button v-else class="btn" :disabled="busy" @click="run(settings)">{{t('重试','Retry')}}</button>
   </details>
  </div>
  <div class="sheet">
   <article class="card">
    <template v-if="current">
     <div class="hrow"><h3 class="grow">{{title(current.kind)}}</h3><button class="btn" @click="download">{{t('导出','Export')}}</button><button class="btn" @click="copy">{{t('复制','Copy')}}</button></div>
     <p>{{current.first_day}} — {{current.last_day}} · {{current.zone}}</p>
     <dl><div v-for="[name,value] in metrics" :key="name"><dt>{{name}}</dt><dd>{{value}}</dd></div></dl>
     <p v-if="current.snapshot.topics.length">{{t('会话标签','Session tags')}}</p>
     <span class="topic" v-for="x in current.snapshot.topics" :key="x.label">{{x.label}} · {{x.n}}</span>
     <p class="muted">{{t('按接待开始日汇总，转接沿用原段。生成后指标保持不变，备注可修改。','Sessions are grouped by start day. Transfers stay in the same session. Metrics are frozen. You can edit the notes.')}}</p>
     <label>{{t('经营总结与跟进计划','Summary and follow-up')}}<textarea class="field" v-model="notes" rows="7" maxlength="10000" :disabled="busy"></textarea></label>
     <div class="hrow"><button class="btn primary" :disabled="busy||!changed" @click="save">{{t('保存修改','Save changes')}}</button><span class="muted">{{notes.length}} / 10000</span></div>
    </template>
    <div class="empty" v-else><i class="ri-file-chart-line"></i>{{t('生成报告或打开一份历史报告，查看当时的经营数据。','Generate a report or open a saved snapshot.')}}</div>
    <p class="muted">{{t('AI 撰写和问题明细暂未接入。生成报告不调用模型，不向外部发送数据。','AI writing and issue analysis are unavailable. Reports run locally without model calls or external delivery.')}}</p>
   </article>
   <aside class="card">
    <div class="hrow"><strong class="grow">{{t('历史报告','History')}} · {{count}}</strong><button class="btn" :disabled="busy" @click="run(()=>list(1))">{{t('刷新','Refresh')}}</button></div>
    <p v-if="!count&&!busy" class="muted">{{t('还没有报告','No reports yet')}}</p>
    <button v-for="v in history" :key="v.id" :disabled="busy" class="entry" :class="{current:current?.id===v.id}" @click="open(v.id)">
     <b>{{title(v.kind)}}</b> · {{formatTime(v.created_at)}}<br>{{v.first_day}} — {{v.last_day}}
    </button>
    <div v-if="count>20" class="hrow"><button class="btn" :disabled="busy||page===1" @click="run(()=>list(page-1))">←</button>{{page}} / {{Math.ceil(count/20)}}<button class="btn" :disabled="busy||page*20>=count" @click="run(()=>list(page+1))">→</button></div>
   </aside>
  </div>
 </section>
</template>
<style scoped>
.digests{display:grid;gap:16px;min-width:0;grid-template-columns:minmax(0,1fr)}
.digests .hrow{flex-wrap:wrap;gap:10px}
h3{margin:0}
summary{cursor:pointer;margin-top:16px;color:#2158b7}
.sheet{display:grid;gap:16px;grid-template-columns:minmax(0,1fr) 292px;align-items:start}
textarea{display:block;width:100%;resize:vertical;margin:8px 0}
dl{display:grid;grid-template-columns:repeat(auto-fit,minmax(126px,1fr));gap:10px}
dl div{padding:12px;background:#f5f8fc;border-radius:7px}
dt{color:#53637a;font-size:13px}
dd{font-size:19px;margin:6px 0 0;font-weight:600}
.entry{display:block;width:100%;padding:12px 6px;text-align:left;border:0;border-top:1px solid #eef1f5;background:white;color:#475569;line-height:1.7}
.entry.current,.entry:hover,.topic{background:#eef5ff;color:#184fac}
.topic{display:inline-block;padding:3px 7px;border-radius:5px;margin:3px;overflow-wrap:anywhere;max-width:100%}
.empty{padding:36px 0;text-align:center;color:#607289}
.empty i{font-size:36px;display:block;color:#5083dd;margin-bottom:12px}
@media(max-width:1050px){.sheet{grid-template-columns:minmax(0,1fr)}}
</style>
