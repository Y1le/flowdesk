<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,go,formatTime} from './client'
import {saveCsv} from './chatCommon'

const owner=computed(()=>state.project?.role==='owner')
const tags=computed(()=>state.route==='/reports/tag')
const payload=ref(null),loading=ref(false),exporting=ref(false),error=ref('')
const period=ref('7'),from=ref(''),to=ref(''),member=ref(''),channel=ref('')
const bucket=ref(''),segment=ref(''),search=ref(''),query=ref(''),page=ref(1)
const report=computed(()=>payload.value?.report)
const buckets=computed(()=>report.value?.buckets||[])
const total=computed(()=>buckets.value.find(b=>b.key===''))
const groups=computed(()=>buckets.value.filter(b=>b.kind==='group'||b.kind==='ungrouped'))
const values=computed(()=>buckets.value.filter(b=>b.key.startsWith('tag:')||b.kind==='untagged'))
const details=computed(()=>buckets.value.find(b=>b.key===bucket.value))
const metrics=computed(()=>[
 ['customers',t('去重客户','Customers')],['fresh',t('新客户','New customers')],
 ['returning',t('回访客户','Returning customers')],['repeated',t('期内多次接待客户','Repeat customers in range')],
 ['sessions',t('接待段','Sessions')],['answered',t('已人工回复段','Answered sessions')],['closed',t('已关闭段','Closed sessions')]
])
function label(row){
 if(!row)return '—'
 if(row.kind==='all')return t('全部客户','All customers')
 if(row.kind==='untagged')return t('无标签','Untagged')
 if(row.kind==='ungrouped')return t('未分组标签','Ungrouped tags')
 if(row.kind==='group')return t('分组 · ','Group · ')+row.name
 return [row.group_name,row.name].filter(Boolean).join(' / ')
}
function share(row){return total.value?.customers?(row.customers*100/total.value.customers).toFixed(1)+'%':'—'}
function url(all=false){
 const p=new URLSearchParams({channel:channel.value,member:member.value,bucket:bucket.value,segment:segment.value,q:query.value,page:String(page.value)})
 if(period.value==='custom'){p.set('from',from.value);p.set('to',to.value)}
 else p.set('days',period.value)
 if(all)p.set('export','1')
 return '/reports/customers?'+p
}
let seq=0
async function refresh(){
 const id=++seq
 if(!owner.value){payload.value=null;return}
 loading.value=true;error.value=''
 try{
  const data=await projectApi(url())
  if(id!==seq)return
  if(period.value!=='custom'){from.value=data.from;to.value=data.to}
  payload.value=data
  if(page.value>1&&(page.value-1)*25>=data.report.count){page.value=1;return refresh()}
 }catch(e){
  if(id===seq){payload.value=null;error.value=e.status===400?t('请检查日期，最多选择 366 天。','Check the date range. Select up to 366 days.'):t('加载失败，请重试。','Could not load. Try again.')}
 }finally{if(id===seq)loading.value=false}
}
function apply(){
 page.value=1;query.value=search.value.trim()
 refresh()
}
function choose(key){
 bucket.value=key;segment.value='';search.value='';apply()
}
function chat(id){state.selected=id;go('/chat')}
function file(kind,data){return kind+'-'+data.from+'-'+data.to}
function exportTags(){
 const header=[t('分组或标签','Group or tag'),t('客户占比','Customer share'),...metrics.value.map(([,v])=>v)]
 const lines=[total.value,...groups.value,...values.value].map(b=>[label(b),share(b),...metrics.value.map(([k])=>b[k])])
 saveCsv(file('tags',payload.value),[header,...lines])
}
async function exportCustomers(){
 const id=seq
 exporting.value=true;error.value=''
 try{
  const d=await projectApi(url(true))
  if(seq!==id)return
  const header=[t('客户 ID','Customer ID'),t('客户','Customer'),t('类型','Type'),t('首次接待','First session'),t('期内最后接待','Last in range'),t('接待段','Sessions'),t('已回复','Answered'),t('关闭','Closed'),t('标签','Tags')]
  const lines=d.report.items.map(r=>[r.contact_id,r.name,r.is_new?t('新客','New'):t('回访','Returning'),r.first_at,r.last_at,r.sessions,r.answered,r.closed,r.tags.join(' / ')])
  saveCsv(file('customers',d),[header,...lines])
 }catch{if(seq===id)error.value=t('明细导出失败，请重试。','Could not export details. Try again.')}
 finally{exporting.value=false}
}
watch([()=>state.route,()=>state.project?.id,owner],()=>{
 payload.value=null;member.value='';choose('')
},{immediate:true})
watch([()=>state.version,()=>state.project?.timezone],refresh)
onBeforeUnmount(()=>seq++)
</script>
<template>
 <section class="customer-report">
  <header>
   <h2>{{tags?t('标签报告','Tag report'):t('客户分析','Customer analysis')}}</h2>
   <small>{{state.project?.timezone}}</small>
  </header>
  <p class="panel" v-if="!owner">{{t('仅项目管理员可查看客户报表。','Only project owners can access customer reports.')}}</p>
  <template v-else>
   <div class="panel filters">
    <label>{{t('日期范围','Date range')}}
     <select class="field" v-model="period" @change="apply">
      <option value="1">{{t('今天','Today')}}</option><option value="7">{{t('近 7 天','Last 7 days')}}</option>
      <option value="30">{{t('近 30 天','Last 30 days')}}</option><option value="custom">{{t('自定义','Custom')}}</option>
     </select>
    </label>
    <template v-if="period==='custom'">
     <label>{{t('开始日期','From')}}<input class="field" type="date" v-model="from" @change="apply"></label>
     <label>{{t('结束日期','Through')}}<input class="field" type="date" v-model="to" @change="apply"></label>
    </template>
    <label>{{t('渠道','Channel')}}
     <select class="field" v-model="channel" @change="apply">
      <option value="">{{t('全部渠道','All channels')}}</option><option value="widget">{{t('网站插件','Website widget')}}</option>
     </select>
    </label>
    <label>{{t('接待负责人','Session assignee')}}
     <select class="field" v-model="member" @change="apply">
      <option value="">{{t('全部负责人','All assignees')}}</option>
      <option v-if="member&&!report?.members.some(m=>m.id===member)" :value="member">{{member.slice(0,6)}} · {{t('暂无记录','No activity')}}</option>
      <option v-for="m in report?.members" :key="m.id" :value="m.id">{{m.name}} · {{m.id.slice(0,6)}}</option>
     </select>
    </label>
    <button class="btn primary" :disabled="loading" @click="apply"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
   </div>
   <p class="error" v-if="error" role="alert">{{error}}</p>
   <p v-if="loading" role="status">{{t('读取中…','Loading…')}}</p>
   <template v-if="report&&total&&!loading">
    <p class="meta">{{payload.from}} — {{payload.to}} · {{t('数据截至','As of')}} {{formatTime(payload.as_of)}} · {{payload.timezone}}</p>
    <div class="metrics">
     <div v-for="[key,name] in metrics" :key="key" class="panel"><small>{{name}}</small><strong>{{total[key]}}</strong></div>
    </div>
    <p class="panel meta">{{t('按接待开始日和该段当前或最终负责人统计。期内客户按 ID 去重，首次接待在期内的算新客，之前已有接待的算回访客。期内多次接待可与两者重叠。','Uses session start dates and the current or final assignee. Each customer ID counts once. New customers first received service in this range. Returning customers had prior sessions. Either can have repeat sessions.')}}</p>
    <template v-if="tags">
     <div class="panel">
      <header>
       <h3>{{t('客户标签分布','Customer tags')}}</h3>
       <button class="btn" @click="exportTags"><i class="ri-download-line"></i>{{t('导出汇总 CSV','Export summary CSV')}}</button>
      </header>
      <p class="meta">{{t('使用当前客户标签。每组、每个标签内客户只计一次，同人可跨组出现。占比以筛选后的全部客户为分母。点击行首查看明细。','Uses current tags. Customers count once per group or tag and may appear in several groups. Share uses all filtered customers. Select a name to inspect its customers.')}}</p>
      <div class="scroll" v-for="(list,index) in [groups,values]" :key="index">
       <table>
        <thead><tr><th>{{index?t('标签','Tag'):t('标签组','Group')}}</th><th>{{t('客户占比','Share')}}</th><th v-for="[k,v] in metrics" :key="k">{{v}}</th></tr></thead>
        <tbody><tr v-for="b in list" :key="b.key" :class="{chosen:b.key===bucket}">
         <td><button class="blue" @click="choose(b.key)">{{label(b)}}</button></td><td>{{share(b)}}</td>
         <td v-for="[k] in metrics" :key="k">{{b[k]}}</td>
        </tr></tbody>
       </table>
      </div>
     </div>
    </template>
    <div class="panel">
     <header><h3>{{t('客户明细','Customer details')}} · {{report.count}}</h3>
      <button class="btn" :disabled="!report.count||exporting" @click="exportCustomers"><i class="ri-download-line"></i>{{t('导出明细 CSV','Export details CSV')}}</button>
     </header>
     <form class="filters" @submit.prevent="apply">
      <select class="field" :aria-label="t('标签','Tags')" v-model="bucket" @change="apply">
       <option value="">{{t('全部客户','All customers')}}</option>
       <option v-if="bucket&&!details" :value="bucket" disabled>{{t('标签已失效','Unavailable tag')}}</option>
       <option v-for="b in [...groups,...values]" :key="b.key" :value="b.key">{{label(b)}}</option>
      </select>
      <select class="field" :aria-label="t('客户类型','Segment')" v-model="segment" @change="apply">
       <option value="">{{t('全部类型','All segments')}}</option><option value="new">{{t('新客户','New')}}</option>
       <option value="returning">{{t('回访客户','Returning')}}</option><option value="repeat">{{t('期内多次接待','Multiple sessions')}}</option>
      </select>
      <input type="search" class="field" v-model="search" maxlength="120" :placeholder="t('姓名或客户 ID','Name or customer ID')">
      <button class="btn primary">{{t('查询','Search')}}</button>
      <button type="button" class="btn" @click="choose('')">{{t('重置','Reset')}}</button>
     </form>
     <div class="scroll">
      <table>
       <thead><tr>
        <th>{{t('客户','Customer')}}</th><th>{{t('类型','Type')}}</th><th>{{t('首次接待','First session')}}</th>
        <th>{{t('期内最后接待','Last in range')}}</th><th>{{t('接待段','Sessions')}}</th><th>{{t('已回复','Answered')}}</th>
        <th>{{t('已关闭','Closed')}}</th><th>{{t('当前标签','Current tags')}}</th>
       </tr></thead>
       <tbody><tr v-for="r in report.items" :key="r.contact_id">
        <td><button class="blue" :title="r.contact_id" @click="chat(r.conversation_id)">{{r.name}} · {{r.contact_id.slice(0,6)}}</button></td>
        <td>{{r.is_new?t('新客','New'):t('回访','Returning')}}</td>
        <td :title="r.first_at">{{formatTime(r.first_at)}}</td><td :title="r.last_at">{{formatTime(r.last_at)}}</td>
        <td>{{r.sessions}}</td><td>{{r.answered}}</td><td>{{r.closed}}</td><td>{{r.tags.join(' · ')||'—'}}</td>
       </tr></tbody>
      </table>
     </div>
     <p v-if="!report.count" class="meta">{{t('暂无匹配客户','No matching customers')}}</p>
     <footer v-if="report.count>25">
      <button class="btn" :disabled="page<=1" @click="page--;refresh()">{{t('上一页','Previous')}}</button>
      {{page}} / {{Math.ceil(report.count/25)}}
      <button class="btn" :disabled="page*25>=report.count" @click="page++;refresh()">{{t('下一页','Next')}}</button>
     </footer>
    </div>
   </template>
  </template>
 </section>
</template>
<style scoped>
.customer-report{display:grid;grid-template-columns:minmax(0,1fr);gap:14px;font-size:14px;color:#253650}
header,footer,.filters{display:flex;align-items:center;gap:12px;flex-wrap:wrap}
header{justify-content:space-between}footer{justify-content:flex-end;margin-top:14px}
h2,h3,p{margin:0}h2{font-size:19px}h3{font-size:16px}
.panel{padding:16px;background:white;border:1px solid #e8edf4;border-radius:12px;min-width:0}
.filters{align-items:flex-end}
.filters label{display:grid;gap:5px;color:#53657b;font-size:12px;min-width:0}
.field{max-width:220px;min-width:0}
.metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(140px,1fr));gap:10px}
.metrics strong{display:block;font-size:22px;margin-top:8px}
small,.meta{font-size:13px;color:#607089;line-height:1.6}
.panel .meta,form,.scroll{margin-top:14px}
.scroll{overflow:auto;max-height:55vh}
table{border-spacing:0;min-width:100%;font-size:13px}
th,td{padding:12px;white-space:nowrap;border-bottom:1px solid #e8edf4;text-align:left}
th{background:#f7f9fc;position:sticky;top:0}
.chosen{background:#edf5ff}.blue{color:#245bc4}.error{color:#b52c45}
@media(max-width:680px){.panel{padding:12px}.metrics{grid-template-columns:repeat(2,minmax(0,1fr))}.filters label{flex:1 1 120px}.field{max-width:100%}}
</style>
