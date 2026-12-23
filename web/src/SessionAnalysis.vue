<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,toast} from './client'
import {saveCsv} from './chatCommon'
import AnalysisAI from './AnalysisAI.vue'

const root='/session-analysis'
const owner=computed(()=>state.project?.role==='owner')
const tab=ref('overview'),data=ref(null),from=ref(''),to=ref(''),filters=ref({}),page=ref(1)
const loading=ref(false),busy=ref(false),error=ref(''),detail=ref(null),form=ref({}),category=ref(null)
const tabs=computed(()=>({overview:t('会话分析','Session analysis'),details:t('会话明细','Sessions'),categories:t('分类管理','Categories'),ai:t('AI 分析设置','AI analysis settings')}))
const sources=computed(()=>({manual:t('人工','Manual'),ai:'AI'}))
const kinds=computed(()=>({app:'App',game:t('游戏','Game'),platform:t('平台','Platform')}))
const emotions=computed(()=>({positive:t('积极','Positive'),neutral:t('中性','Neutral'),negative:t('消极','Negative')}))
const choices=computed(()=>({analyzed:t('已分析','Analyzed'),pending:t('未分析','Not analyzed'),...emotions.value}))
const groups=computed(()=>({subjects:t('App / 游戏 / 平台 TOP 30','Apps / games / platforms · Top 30'),mains:t('主分类','Main categories'),subs:t('高频子分类 TOP 100','Frequent subcategories · Top 100')}))
const total=computed(()=>data.value?.summary)
const stamp=computed(()=>new Intl.DateTimeFormat('sv-SE',{timeZone:state.project.timezone,year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'}))
const when=v=>v?stamp.value.format(new Date(v)):'—'
const ratio=(n,d)=>d?(100*n/d).toFixed(1)+'%':'—'
const name=row=>row.subject?kinds.value[row.kind]+' / '+row.subject:[row.main,row.sub].filter(Boolean).join(' / ')
const amount=k=>k==='pending'?total.value.sessions-total.value.analyzed:total.value[k]
let serial=0,opening=0,range={}
function path(all=false){return root+'?'+new URLSearchParams({...range,...filters.value,page:String(page.value),export:all?'1':'0'})}
async function load(){
 const id=++serial
 if(!owner.value)return
 loading.value=true;error.value=''
 try{
  const d=await projectApi(path())
  if(id!==serial)return
  if(!d.summary)throw new Error()
  if(!range.from){range={from:d.from,to:d.to};from.value=d.from;to.value=d.to}
  data.value=d
  if(page.value>1&&!d.items.length){page.value=1;return load()}
 }catch(e){
  if(id===serial){data.value=null;error.value=e.status===400?t('日期范围应为 1 至 366 天。','Choose a range of 1 to 366 days.'):t('读取失败，请重试。','Could not load. Retry.')}
 }finally{if(id===serial)loading.value=false}
}
function recent(n){
 const today=when(new Date()).slice(0,10)
 const date=new Date(today+'T00:00:00Z')
 date.setUTCDate(date.getUTCDate()-n+1)
 from.value=date.toISOString().slice(0,10);to.value=today;apply()
}
function apply(){range={from:from.value,to:to.value};page.value=1;load()}
function inspect(row={},sentiment='',source=''){
 filters.value={sentiment,source}
 for(const k of ['kind','subject','main','sub'])if(row[k])filters.value[k]=row[k]
 page.value=1;tab.value='details';load()
}
function close(){opening++;detail.value=null;category.value=null;error.value=''}
async function open(row){
 const id=++opening
 try{
  const d=await projectApi(root+'/'+row.id)
  if(id!==opening)return
  const last=d.history.at(-1)
  form.value={kind:last?.kind||'app',subject:last?.subject||'',category_id:last?.category_id||'',sentiment:last?.sentiment||'',reason:last?.reason||'',evidence_id:last?.evidence_id||'',version:last?.version||0}
  detail.value=d;error.value=''
 }catch{if(id===opening)error.value=t('会话读取失败','Could not load session')}
}
function editCategory(row){
 category.value=row?{...row}:{id:'',main:'',sub:'',version:0,enabled:true}
 error.value=''
}
async function save(){
 if(busy.value)return
 const id=opening
 const selected=data.value.categories.find(c=>c.id===form.value.category_id&&c.enabled)
 const isCategory=!!category.value
 const payload=isCategory?category.value:{...form.value,category_version:selected?.version}
 busy.value=true;error.value=''
 try{
  await projectApi(root+'/'+(isCategory?'categories':detail.value.id),'POST',payload)
  if(id!==opening)return
  close();toast(t('已保存','Saved'));await load()
 }catch(e){
  if(id===opening)error.value=e.status===409?t('分类重复、已停用或记录已更新。请关闭并重新查询。','Category unavailable, duplicated or record changed. Close and refresh.'):t('保存失败，请检查填写内容和证据。','Check the fields and evidence.')
 }finally{busy.value=false}
}
function saveRanking(key){
 const rows=data.value[key]
 const head=[groups.value[key],t('接待段数','Sessions'),t('占已分析比例','Share of analyzed'),sources.value.manual,'AI',...Object.values(emotions.value),t('消极占比','Negative share')]
 saveCsv('analysis-'+key+'-'+data.value.from+'-'+data.value.to,[head,...rows.map(r=>[name(r),r.sessions,ratio(r.sessions,total.value.analyzed),r.manual,r.ai,r.positive,r.neutral,r.negative,ratio(r.negative,r.analyzed)])])
}
async function exportDetails(){
 busy.value=true
 const id=serial
 try{
  const d=await projectApi(path(true))
  if(id!==serial)return
  const head=[t('接待段 ID','Session ID'),t('客户','Customer'),t('客服','Agent'),d.timezone,t('主体','Subject'),t('主分类','Category'),t('子分类','Subcategory'),t('情绪','Sentiment'),t('说明','Notes'),t('证据消息 ID','Evidence ID'),t('来源','Source'),t('标注人或模型','Analyst or model')]
  saveCsv('session-analysis-'+d.from+'-'+d.to,[head,...d.items.map(r=>[r.id,r.customer,r.agent,when(r.started_at),r.subject?name(r):'',r.main,r.sub,emotions.value[r.sentiment]||choices.value.pending,r.reason,r.evidence_id,sources.value[r.source],r.reviewer])])
 }catch{if(id===serial)error.value=t('导出失败，请重试。','Export failed. Retry.')}
 finally{busy.value=false}
}
watch([owner,()=>state.project?.id,()=>state.project?.timezone],()=>{
 close();data.value=null;tab.value='overview';filters.value={sentiment:'',source:''};range={};page.value=1;load()
},{immediate:true})
watch(()=>state.version,()=>{if(!busy.value&&!detail.value&&!category.value)load()})
onBeforeUnmount(()=>{serial++;opening++})
</script>
<template>
 <section class="analysis">
  <header><h2>{{tabs.overview}}</h2><small>{{state.project.timezone}}</small></header>
  <p v-if="!owner">{{t('仅项目所有者可查看和标注会话。','Only project owners can view and annotate sessions.')}}</p>
  <template v-else>
   <div class="tools"><button v-for="(title,key) in tabs" :key="key" class="btn" :class="{primary:tab===key}" @click="tab=key">{{title}}</button></div>
   <AnalysisAI v-if="tab==='ai'"/>
   <template v-else>
   <form class="tools" @submit.prevent="apply">
    <button type="button" v-for="n in [1,7,30]" :key="n" class="btn" @click="recent(n)">{{n===1?t('今天','Today'):t('近 '+n+' 天','Last '+n+' days')}}</button>
    <label>{{t('开始日','From')}}<input type="date" class="field" v-model="from" required></label>
    <label>{{t('结束日','Through')}}<input type="date" class="field" v-model="to" required></label>
    <button class="btn primary" :disabled="loading">{{t('查询','Apply')}}</button>
    <button type="button" class="btn" @click="filters={sentiment:'',source:''};recent(7)">{{t('重置','Reset')}}</button>
   </form>
   <p class="hint">{{t('按接待开始日统计已结束段。每段只计最近一份有效分析，人工标注优先。AI 自动分析需独立授权，建议监控未接入。','Closed sessions by start date. Each counts once using the latest result, with manual annotations taking priority. AI requires separate consent. Suggestion monitoring is unavailable.')}}</p>
   <p v-if="error&&!detail&&!category" class="error" role="alert">{{error}}</p>
   <p v-if="loading" role="status">{{t('读取中…','Loading…')}}</p>
   <template v-if="total">
    <small>{{data.from}} — {{data.to}} · {{t('统计截至','As of')}} {{when(data.as_of)}} · {{t('接待段数','Sessions')}} {{total.sessions}}</small>
    <template v-if="tab==='overview'">
     <div class="cards">
      <button v-for="(v,k) in choices" :key="k" @click="inspect({},k)">
       {{v}}<strong>{{amount(k)}}</strong>{{ratio(amount(k),emotions[k]?total.analyzed:total.sessions)}}
      </button>
     </div>
     <div class="tools"><button class="btn" v-for="(v,k) in sources" :key="k" @click="inspect({},'',k)">{{v}} · {{total[k]}}</button></div>
     <h3>{{t('已分析会话情绪分布','Sentiment of analyzed sessions')}}</h3>
     <div class="distribution" v-if="total.analyzed">
      <button v-for="(v,k) in emotions" :key="k" :class="k" :style="{width:ratio(total[k],total.analyzed)}" :title="v+' '+ratio(total[k],total.analyzed)" :aria-label="v" @click="inspect({},k)"></button>
     </div>
     <p v-else>{{t('尚无分析记录。可在会话明细中标注。','No analyses yet. Start in Sessions.')}}</p>
     <div class="tools"><span v-for="(v,k) in emotions" :key="k"><i :class="k"></i> {{v}} {{ratio(total[k],total.analyzed)}}</span></div>
     <template v-for="(title,key) in groups" :key="key">
      <header><h3>{{title}}</h3><button class="btn" :disabled="!data[key].length" @click="saveRanking(key)">{{t('导出 CSV','Export CSV')}}</button></header>
      <div class="scroll"><table>
       <thead><tr><th>{{title}}</th><th>{{t('接待段数','Sessions')}}</th><th>{{t('占已分析比例','Share of analyzed')}}</th>
        <th v-for="v in sources" :key="v">{{v}}</th><th v-for="v in emotions" :key="v">{{v}}</th><th>{{t('消极占比','Negative share')}}</th><th>{{t('操作','Action')}}</th></tr></thead>
       <tbody><tr v-for="r in data[key]" :key="r.position">
        <td>{{name(r)}}</td><td>{{r.sessions}}</td><td>{{ratio(r.sessions,total.analyzed)}}</td>
        <td v-for="(v,k) in sources" :key="k"><button class="blue" @click="inspect(r,'',k)">{{r[k]}}</button></td>
        <td v-for="(v,k) in emotions" :key="k"><button class="blue" @click="inspect(r,k)">{{r[k]}}</button></td>
        <td>{{ratio(r.negative,r.analyzed)}}</td><td><button class="blue" @click="inspect(r)">{{t('查看明细','Details')}}</button></td>
       </tr></tbody>
      </table><p class="empty" v-if="!data[key].length">{{t('暂无已分析样本','No analyzed samples')}}</p></div>
     </template>
    </template>
    <template v-else-if="tab==='categories'">
     <header><h3>{{tabs.categories}}</h3><button class="btn primary" @click="editCategory()">{{t('新增分类','New category')}}</button></header>
     <p v-if="!data.categories.length">{{t('请先创建主分类与子分类。','Create a category and subcategory first.')}}</p>
     <div class="line" v-for="r in data.categories" :key="r.id">
      <strong>{{name(r)}}</strong><span>{{r.enabled?t('启用','Active'):t('已停用','Disabled')}}</span><button class="blue" @click="editCategory(r)">{{t('编辑','Edit')}}</button>
     </div>
    </template>
    <template v-else>
     <div class="tools">
      <strong>{{name(filters)}} · {{data.total}}</strong>
      <select class="field" v-model="filters.source" @change="page=1;load()">
       <option value="">{{t('全部来源','All sources')}}</option><option v-for="(v,k) in sources" :key="k" :value="k">{{v}}</option>
      </select>
      <select class="field" v-model="filters.sentiment" @change="page=1;load()">
       <option value="">{{t('全部情绪','All sentiments')}}</option><option v-for="(v,k) in choices" :key="k" :value="k">{{v}}</option>
      </select>
      <button class="btn" @click="inspect()">{{t('全部会话','All sessions')}}</button>
      <button class="btn" :disabled="busy||!data.total" @click="exportDetails">{{t('导出明细 CSV','Export CSV')}}</button>
     </div>
     <div class="scroll"><table>
      <thead><tr><th>{{t('接待段 ID','Session ID')}}</th><th>{{t('开始时间','Started')}}</th><th>{{t('客户','Customer')}}</th><th>{{t('客服','Agent')}}</th><th>{{t('主体','Subject')}}</th><th>{{t('分类','Category')}}</th><th>{{t('情绪','Sentiment')}}</th><th>{{t('来源','Source')}}</th><th>{{t('标注人或模型','Analyst or model')}}</th></tr></thead>
      <tbody><tr v-for="r in data.items" :key="r.id">
       <td><button class="blue" :title="r.id" @click="open(r)">{{r.id.slice(0,8)}} · {{r.version?t('复核','Review'):t('标注','Annotate')}}</button></td>
       <td>{{when(r.started_at)}}</td><td>{{r.customer}}</td><td>{{r.agent||'—'}}</td><td>{{r.subject?name(r):'—'}}</td>
       <td>{{r.main?r.main+' / '+r.sub:'—'}}</td><td>{{emotions[r.sentiment]||choices.pending}}</td><td>{{sources[r.source]||'—'}}</td><td>{{r.reviewer||'—'}}</td>
      </tr></tbody>
     </table><p v-if="!data.total" class="empty">{{t('暂无匹配会话','No matching sessions')}}</p></div>
     <footer v-if="data.total>25">
      <button class="btn" :disabled="page===1" @click="page--;load()">{{t('上一页','Previous')}}</button>
      {{page}} / {{Math.ceil(data.total/25)}}
      <button class="btn" :disabled="page*25>=data.total" @click="page++;load()">{{t('下一页','Next')}}</button>
     </footer>
    </template>
    <div v-if="detail||category" class="mask" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
     <form role="dialog" aria-modal="true" @submit.prevent="save">
      <template v-if="category">
       <h3>{{tabs.categories}}</h3>
       <label>{{t('主分类','Category')}}<input class="field" required maxlength="64" v-model.trim="category.main"></label>
       <label>{{t('子分类','Subcategory')}}<input class="field" required maxlength="64" v-model.trim="category.sub"></label>
       <label><span><input type="checkbox" v-model="category.enabled"> {{t('启用分类','Enable category')}}</span></label>
       <small>{{t('已有标注保留原分类名称。','Existing annotations retain their original category names.')}}</small>
      </template>
      <template v-else>
       <h3>{{detail.customer}} · {{t('人工会话分析','Manual analysis')}}</h3>
       <small>{{detail.id}} · {{when(detail.started_at)}}</small>
       <div class="messages">
        <div v-for="m in detail.messages" :key="m.id" :class="{chosen:m.id===form.evidence_id}">
         <small>{{when(m.created_at)}} · {{m.author}}</small><p>{{m.body}}</p>
         <button class="blue" v-if="m.kind==='incoming'" type="button" @click="form.evidence_id=m.id">{{m.id===form.evidence_id?t('已选证据','Selected'):t('选为证据','Use as evidence')}}</button>
        </div>
       </div>
       <small v-if="!form.evidence_id">{{t('请选择本段的一条访客来信作为证据。','Select an incoming visitor message as evidence.')}}</small>
       <details v-if="detail.history.length"><summary>{{t('历史标注','Annotation history')}}</summary>
        <div class="entry" v-for="r in detail.history" :key="r.version">
         <small>{{sources[r.source]}} · {{r.actor}} · {{when(r.created_at)}}</small>
         <p>{{name(r)}} · {{r.main}} / {{r.sub}} · {{emotions[r.sentiment]}}</p>
         <p>{{r.reason}}</p><blockquote>{{detail.messages.find(m=>m.id===r.evidence_id)?.body}}</blockquote>
        </div>
       </details>
       <label>{{t('主体类型','Type')}}<select class="field" v-model="form.kind"><option v-for="(v,k) in kinds" :key="k" :value="k">{{v}}</option></select></label>
       <label>{{t('主体名称','Subject name')}}<input class="field" required maxlength="120" v-model.trim="form.subject"></label>
       <label>{{t('分类','Category')}}
        <select required class="field" v-model="form.category_id"><option value="" disabled>{{t('选择分类','Choose category')}}</option>
         <option v-for="c in data.categories.filter(c=>c.enabled)" :key="c.id" :value="c.id">{{name(c)}}</option>
        </select>
       </label>
       <button v-if="!data.categories.some(c=>c.enabled)" type="button" class="blue" @click="close();tab='categories';editCategory()">{{t('先新增分类','Create a category first')}}</button>
       <label>{{t('情绪','Sentiment')}}<select required class="field" v-model="form.sentiment"><option value="" disabled>{{t('请选择','Choose')}}</option><option v-for="(v,k) in emotions" :key="k" :value="k">{{v}}</option></select></label>
       <label>{{t('标注依据','Analysis notes')}}<textarea required maxlength="2000" class="field" v-model.trim="form.reason"></textarea></label>
      </template>
      <p class="error" role="alert" v-if="error">{{error}}</p>
      <footer><button type="button" class="btn" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
       <button class="btn primary" :disabled="busy||(!category&&!form.evidence_id)">{{t('保存','Save')}}</button></footer>
     </form>
    </div>
   </template>
   </template>
  </template>
 </section>
</template>
<style scoped>
.analysis,.mask form,label{display:grid;grid-template-columns:minmax(0,1fr);gap:13px}
.analysis{font-size:14px;color:#253650}
header,.tools,.line,footer{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
header,.line{justify-content:space-between}.tools{align-items:flex-end}footer{justify-content:flex-end}
h2,h3,p{margin:0}h2{font-size:19px}h3{font-size:16px}
label,small,.empty{font-size:13px;color:#607089}label{gap:5px;min-width:0}
.field{max-width:100%;min-width:0}textarea.field{height:86px;padding:9px;resize:vertical}
.hint,.chosen{background:#edf5ff;color:#245293;border-radius:8px;padding:10px}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(130px,1fr));gap:10px}
.cards button{display:grid;gap:6px;background:#f7faff;border:1px solid #e4eaf5;border-radius:10px;text-align:left;padding:14px;color:#526480}
.cards strong{font-size:21px;color:#162d4f}
.distribution{display:flex;border-radius:8px;overflow:hidden}.distribution button{padding:0;height:22px}
.positive{background:#17a67c}.negative{background:#e76474}.neutral{background:#7299ec}
i{display:inline-block;width:10px;height:10px;border-radius:50%}
.scroll,.messages{overflow:auto;max-height:46vh;border:1px solid #e6ecf4;border-radius:9px}
table{min-width:100%;border-spacing:0;font-size:13px}
td,th,.line,.messages div,.entry{padding:12px;border-bottom:1px solid #e8edf4}
td,th{white-space:nowrap;text-align:left}th{position:sticky;top:0;background:#f7f9fc}
.blue,summary{color:#245bc4;cursor:pointer}.error{color:#b52c45}.empty{text-align:center;padding:18px}
.mask{position:fixed;inset:0;z-index:80;background:#0f172a59;display:grid;place-items:center;padding:14px}
.mask form{width:min(580px,100%);min-width:0;max-height:93dvh;overflow:auto;overflow-wrap:anywhere;background:white;border-radius:14px;padding:20px}
.messages{max-height:230px}.mask p,blockquote{white-space:pre-wrap;margin:6px 0}
blockquote{padding:8px;border-left:3px solid #98baf7;background:#f5f8fc}
@media(max-width:680px){.tools label{flex:1 1 130px}.cards{grid-template-columns:repeat(2,minmax(0,1fr))}.mask form{padding:14px}}
</style>
