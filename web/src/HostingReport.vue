<script>
export function accountName(row) {
  // Task rows have their own id alongside the account foreign key.
  const id = row.account_id ?? row.id
  return (row.channel === 'line' ? 'LINE' : 'WhatsApp') + ' · ' + row.name + ' · ' + id.slice(-6)
}
</script>
<script setup>
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {projectApi, state, t} from './client'
import {saveCsv} from './chatCommon'

const owner = computed(() => state.project?.role === 'owner')
const data = ref(null), busy = ref(false), error = ref(''), page = ref(1)
const from = ref(''), to = ref(''), account = ref(''), status = ref(''), basis = ref('settlement')
const metric = ref('cost')
const report = computed(() => data.value?.report)
const statuses = computed(() => ({
  pending:t('等待回执','Awaiting receipt'), unknown:t('待核对','Unconfirmed'),
  running:t('托管中','Running'), paused:t('已暂停','Paused'),
  stopped:t('已结束','Ended'), rejected:t('请求被拒','Rejected')
}))
const actions = computed(() => ({
  start:t('启动','Start'), pause:t('暂停','Pause'), resume:t('恢复','Resume'),
  stop:t('停止','Stop'), reconcile:t('查询回执','Check receipt')
}))
const measures = computed(() => ({
  cost:t('归属费用','Attributed cost'), started:t('新增任务','New tasks'),
  confirmed:t('首次确认运行','First confirmed runs'),
  stopped:t('已结束','Ended'), rejected:t('启动被拒','Rejected starts'),
  opening:t('期初冻结','Opening hold'), held:t('新增预占','New holds'),
  settled:t('实际扣款','Charged'), released:t('已释放','Released'), closing:t('期末冻结','Closing hold')
}))
const peak = computed(() => Math.max(1,...report.value.trend.map(d => Number(d[metric.value]))))
const locale = computed(() => t('zh-CN','en-GB'))
const number = value => value == null ? '—' : BigInt(value).toLocaleString(locale.value)
const clock = computed(() => new Intl.DateTimeFormat(locale.value,{
  timeZone:data.value.timezone,year:'numeric',month:'2-digit',day:'2-digit',
  hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23',timeZoneName:'shortOffset'
}))
const stamp = v => v ? clock.value.format(new Date(v)) : '—'
const names = computed(() => new Map(report.value.accounts.map(a => [a.id,accountName(a)])))
const dirty = computed(() => data.value && (from.value!==data.value.from || to.value!==data.value.to ||
  account.value!==data.value.account || status.value!==data.value.status || basis.value!==data.value.basis))
const feeDay = v => v==='start'?t('任务开始日','Task start date'):t('结算日','Settlement date')
const unit = v => v==='quota'?t('额度','quota'):v
let serial = 0
onBeforeUnmount(() => {serial++})
async function load(n=1, days=0, csv=''){
  if(!owner.value || busy.value)return
  const run = ++serial
  busy.value=true
  error.value=''
  try{
    const query = new URLSearchParams({account:account.value,status:status.value,basis:basis.value,page:n})
    if(csv)query.set('kind',csv)
    if(days)query.set('days',days)
    else if(from.value || to.value){query.set('from',from.value);query.set('to',to.value)}
    const res=await projectApi('/reports/hosting'+(csv?'/export':'')+'?'+query,csv?'POST':'GET')
    if(run!==serial)return
    if(csv){download(res,csv);return}
    data.value=res
    from.value=res.from
    to.value=res.to
    page.value=n
  }catch(e){
    if(run!==serial)return
    error.value=e.status===400?t('请检查起止日期，最多 366 天，截止到今天。','Choose up to 366 days ending no later than today.'):
      e.status===403?t('仅项目管理员可查看。','Project owners only.'):t('读取失败，请重试。','Could not load the report. Try again.')
    if(!csv && e.status!==400)data.value=null
  }finally{if(run===serial)busy.value=false}
}
onMounted(()=>watch(()=>[state.project?.id,state.project?.role,state.project?.timezone],()=>{
  serial++
  data.value=null
  busy.value=false
  from.value=to.value=account.value=status.value=error.value=''
  basis.value='settlement'
  load()
},{immediate:true}))

function download(res,kind){
  const events=kind==='events'
  const rows=[[t('账号','Account'),t('账号编号','Account ID'),t('任务编号','Task ID'),t('项目时区','Project time zone'),
    ...(events?[t('时间','Time'),t('操作人','Actor'),t('操作','Action'),t('结果','Outcome'),t('回执','Receipt'),t('回执扣款','Receipt charge')]:
    [t('当前状态','Current status'),t('开始','Start'),t('首次确认运行','First confirmed run'),t('结束','End'),t('费率版本','Rate version'),
      t('单位','Unit'),t('额度上限','Limit'),t('实际用量','Usage'),t('单价','Unit price'),
      t('预占时间','Hold time'),t('预占积分','Reserved'),t('结算时间','Settlement time'),t('实扣积分','Charged'),
      t('释放积分','Released'),measures.value.closing,t('费用归属','Cost basis'),t('归属日期','Cost date'),measures.value.cost])]]
  for(const i of res.report.items){
    const base=[accountName(i),i.account_id,i.id,res.timezone]
    if(events){
      for(const e of i.events)rows.push([...base,stamp(e.at),e.actor,actions.value[e.action],statuses.value[e.status],e.receipt,e.charged])
    }else rows.push([...base,statuses.value[i.status],stamp(i.created_at),stamp(i.first_run),stamp(i.finished_at),i.rate_version,
      unit(i.unit_name),i.max_units,i.actual_units,i.unit_price,stamp(i.held_at),i.reserved,stamp(i.settled_at),
      i.charged,i.released,i.closing,feeDay(res.basis),i.cost_day,i.period_cost])
  }
  saveCsv('hosting-'+kind+'-'+res.from+'-'+res.to,rows)
}
</script>

<template>
<section class="card hosting-report">
  <h2>{{t('托管效果','Hosting results')}}</h2>
  <p v-if="!owner">{{t('仅项目管理员可查看。','Project owners only.')}}</p>
  <template v-else>
    <p class="muted">{{t('每使用 1 额度扣 1 积分，结算后释放未用部分。等待回执和待核对的任务继续冻结积分。','Each quota unit costs 1 credit. Settlement releases unused credits. Pending and unconfirmed tasks keep their holds.')}}</p>
    <form @submit.prevent="load()">
      <label>{{t('开始日期','From')}}<input class="field" type="date" v-model="from" :max="to||data?.today" :disabled="busy" required></label>
      <label>{{t('结束日期','To')}}<input class="field" type="date" v-model="to" :min="from" :max="data?.today" :disabled="busy" required></label>
      <label>{{t('账号','Account')}}<select class="field" v-model="account" :disabled="busy">
        <option value="">{{t('全部账号','All accounts')}}</option>
        <option v-for="a in report?.accounts" :key="a.id" :value="a.id">{{accountName(a)}}</option>
      </select></label>
      <label>{{t('当前任务状态','Current task status')}}<select class="field" v-model="status" :disabled="busy">
        <option value="">{{t('全部状态','All statuses')}}</option>
        <option v-for="(v,k) in statuses" :key="k" :value="k">{{v}}</option>
      </select></label>
      <label>{{t('费用归属','Cost basis')}}<select class="field" v-model="basis" :disabled="busy">
        <option v-for="k in ['settlement','start']" :key="k" :value="k">{{feeDay(k)}}</option>
      </select></label>
      <button class="btn primary" :disabled="busy">{{t('查询','Apply')}}</button>
    </form>
    <div class="hrow">
      <button v-for="d in [7,30,90]" class="btn" :key="d" :disabled="busy" @click="load(1,d)">{{t('近 '+d+' 天','Last '+d+' days')}}</button>
      <span class="muted">{{data?.timezone||state.project?.timezone}}</span>
    </div>
    <p v-if="busy" role="status">{{t('加载中…','Loading…')}}</p>
    <p v-if="error" role="alert">{{error}}</p>
    <p v-if="dirty" class="muted">{{t('筛选已变更，请点击查询。','Apply the new filters to refresh results.')}}</p>
    <template v-else-if="report">
      <p v-if="!data.count" class="empty">{{t('所选时段没有匹配的托管任务。','No matching hosting tasks in this period.')}}</p>
      <template v-else>
        <div class="hrow">
          <h3>{{t('托管概览','Overview')}}</h3>
          <span>{{report.summary.accounts}} {{t('个账号','accounts')}} · {{data.count}} {{t('个任务','tasks')}} · {{report.summary.unknown}} {{t('待核对','unconfirmed')}}</span>
          <span class="muted">{{t('截至','As of')}} {{stamp(data.as_of)}}</span>
        </div>
        <div class="totals">
          <div v-for="(label,k) in measures" :key="k">{{label}}<strong>{{number(report.summary[k])}}</strong></div>
        </div>
        <p class="muted">{{t('费用按','Cost uses the ')}}{{feeDay(data.basis)}}{{t('归属。冻结、扣款和释放按实际入账日统计，单位为积分。',' basis. Holds, charges and releases use ledger dates. All amounts are credits.')}}</p>
        <div class="hrow">
          <h3>{{t('每日趋势','Daily trend')}}</h3>
          <select class="field" v-model="metric" :aria-label="t('趋势指标','Trend metric')">
            <option v-for="(v,k) in measures" :key="k" :value="k">{{v}}</option>
          </select>
        </div>
        <div class="trend" tabindex="0">
          <div v-for="d in report.trend" :key="d.day">
            <b>{{number(d[metric])}}</b><i :style="{height:100*Number(d[metric])/peak+'px'}"></i>
            <time :datetime="d.day">{{d.day}}</time>
          </div>
        </div>
        <h3>{{t('账号明细','By account')}}</h3>
        <div class="scroll" tabindex="0">
          <table>
            <thead><tr><th>{{t('账号','Account')}}</th><th v-for="(v,k) in measures" :key="k">{{v}}</th></tr></thead>
            <tbody><tr v-for="a in report.by_account" :key="a.account_id">
              <td><button class="blue" :disabled="busy" @click="account=a.account_id;load()">{{names.get(a.account_id)}}</button></td>
              <td v-for="(_,k) in measures" :key="k">{{number(a[k])}}</td>
            </tr></tbody>
          </table>
        </div>
        <div class="hrow">
          <h3 class="grow">{{t('任务明细','Task details')}}</h3>
          <button class="btn" :disabled="busy" @click="load(1,0,'tasks')">{{t('导出任务 CSV','Export tasks CSV')}}</button>
          <button class="btn" :disabled="busy" @click="load(1,0,'events')">{{t('导出事件 CSV','Export events CSV')}}</button>
        </div>
        <p class="muted">{{t('明细含时段内存续任务的完整历史。未结算的用量和费用留空，归属费用仅计所选日期。','Details include full histories of tasks overlapping the period. Unsettled usage and fees stay blank. Attributed cost covers the selected dates only.')}}</p>
        <article v-for="i in report.items" :key="i.id">
          <div class="hrow"><strong>{{accountName(i)}}</strong><span class="blue">{{statuses[i.status]}}</span><span class="muted">{{i.id}}</span></div>
          <p>{{t('开始','Started')}} {{stamp(i.created_at)}} · {{t('结束','Ended')}} {{stamp(i.finished_at)}}</p>
          <p v-if="i.first_run">{{t('首次确认运行','First confirmed run')}} {{stamp(i.first_run)}}</p>
          <p v-if="i.unit_name">{{t('实际用量 / 上限','Usage / limit')}} {{number(i.actual_units)}} / {{number(i.max_units)}} {{unit(i.unit_name)}} · {{t('单价','Unit price')}} {{number(i.unit_price)}} {{t('积分','credits')}} · {{i.rate_version}}</p>
          <div class="hrow">
            <span>{{t('预占','Reserved')}} {{number(i.reserved)}}</span>
            <span>{{t('实扣','Charged')}} {{number(i.charged)}}</span>
            <span>{{t('释放','Released')}} {{number(i.released)}}</span>
            <span>{{measures.closing}} {{number(i.closing)}}</span>
            <strong>{{measures.cost}} {{number(i.period_cost)}}</strong>
          </div>
          <details>
            <summary>{{t('入账时间与操作记录','Ledger times and activity')}} ({{i.events.length}})</summary>
            <p>{{t('预占','Reserved')}} {{stamp(i.held_at)}} · {{t('结算','Settled')}} {{stamp(i.settled_at)}}</p>
            <div v-for="(e,n) in i.events" :key="n" class="event">
              {{stamp(e.at)}} · {{e.actor}} · {{actions[e.action]}} · {{statuses[e.status]}}
              <span v-if="e.receipt">{{t('回执','Receipt')}} {{e.receipt}}</span>
              <span v-if="e.charged!=null">{{t('扣款','Charge')}} {{number(e.charged)}}</span>
            </div>
          </details>
        </article>
        <div class="hrow" v-if="data.count>25">
          <button class="btn" :disabled="busy||page===1" @click="load(page-1)">{{t('上一页','Previous')}}</button>
          {{page}} / {{Math.ceil(data.count/25)}}
          <button class="btn" :disabled="busy||page*25>=data.count" @click="load(page+1)">{{t('下一页','Next')}}</button>
        </div>
      </template>
    </template>
  </template>
</section>
</template>

<style scoped>
.hosting-report{display:grid;grid-template-columns:minmax(0,1fr);gap:14px;min-width:0;overflow-wrap:anywhere;font-variant-numeric:tabular-nums}
form{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(155px,100%),1fr));gap:10px;align-items:end}
label{display:grid;gap:6px;min-width:0;font-size:13px}
.field{width:100%}.hrow select{width:auto}
.totals{display:grid;grid-template-columns:repeat(auto-fit,minmax(125px,1fr));gap:8px}
.totals>div,.empty{background:#f7f9fc;border-radius:10px;padding:12px;color:#475569}
.totals>div:first-child{color:#1d4ed8;background:#eff6ff}
.totals strong{display:block;margin-top:6px;font-size:20px}
.trend,.scroll{overflow-x:auto;max-width:100%}
.trend{display:flex;gap:4px;background:linear-gradient(#fff,#f8fafc);border-bottom:1px solid var(--line)}
.trend div{display:flex;flex:1 0 auto;align-items:center;justify-content:flex-end;flex-direction:column;gap:6px;min-width:90px;padding:8px 4px;font-size:12px;color:#475569}
.trend i{background:#3b82f6;border-radius:5px 5px 0 0;width:32px}
table{border-collapse:collapse;white-space:nowrap;width:100%}
th,td{padding:10px;text-align:right;border-bottom:1px solid var(--line)}
th{background:#f8fafc}td:first-child,th:first-child{text-align:left}
article{border:1px solid var(--line);padding:14px;border-radius:10px;display:grid;gap:8px;line-height:1.6;min-width:0}
summary{cursor:pointer;color:var(--blue)}details p,.event{margin-top:8px;font-size:13px}
.event{border-top:1px solid var(--line);padding-top:8px}.event span{display:block}
[role=alert]{color:#b91c1c}
@media(max-width:600px){.hosting-report{padding:12px}form,.totals{grid-template-columns:repeat(2,minmax(0,1fr))}article{padding:10px}.field{padding:6px;min-height:40px}}
@media(max-width:375px){form{grid-template-columns:minmax(0,1fr)}}
</style>
