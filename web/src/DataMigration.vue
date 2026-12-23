<script setup>
import {computed,ref,onMounted} from 'vue'
import {projectApi,t,toast,failure,formatTime} from './client'
const sources={salesmartly:'SaleSmartly',yingdiantong:'盈店通',chatwoot:'Chatwoot'}
const source=ref('salesmartly'),workspace=ref(''),file=ref(null),input=ref(null),parts=ref([]),reports=ref([]),client=ref(''),busy=ref(false),step=ref('idle'),count=ref(0),consent=ref(false)
const jobs=ref([]),detail=ref(null),page=ref(1),active=computed(()=>jobs.value.find(j=>j.id===detail.value?.id))
const api='/archive-imports'
const reasons=computed(()=>({json:t('格式错误或行过长','Malformed or oversized row'),contact:t('客户或字段格式','Contact or schema'),message:t('消息无效或重复','Invalid or duplicate message'),tag:t('标签无效或重复','Invalid or duplicate tag'),media:t('媒体链接不符合要求','Unsupported media URL'),duplicate:t('相同客户已存在','Unchanged record'),conflict:t('同一编号的内容不同','Conflicting record')}))
const sample=JSON.stringify({id:'demo-1',name:'Example',tags:['Sample'],messages:[{id:'m-1',direction:'in',at:'2025-01-01T08:00:00Z',body:'Hello'}]})
const totals=computed(()=>reports.value.reduce((n,r)=>({saved:n.saved+r.saved,rejected:n.rejected+r.rejected,duplicates:n.duplicates+r.duplicates}),{saved:0,rejected:0,duplicates:0}))
function clearPlan(){
 parts.value=[];reports.value=[];count.value=0;step.value='idle';client.value='';consent.value=false
}
function choose(event){
 clearPlan()
 file.value=event.target.files?.[0]||null
}
function reset(){
 clearPlan()
 file.value=null
 if(input.value)input.value.value=''
}
async function refresh(){
 try{jobs.value=await projectApi(api)}
 catch(e){failure(e)}
}
async function preview(){
 clearPlan()
 if(!file.value||!workspace.value.trim())return
 if(file.value.size>16*1024*1024){toast(t('文件最大 16 MiB','File limit is 16 MiB'));return}
 busy.value=true
 try{
  const text=await file.value.text()
  const lines=text.replace(/^\uFEFF/,'').trimEnd().split(/\r?\n/)
  let part=[],size=0
  for(const line of lines){
   const bytes=new Blob([JSON.stringify(line)]).size+1
   if(bytes>660000){toast(t('请拆分过长的客户记录','Split oversized customer records'));return}
   if(part.length>=100||size+bytes>660000){parts.value.push(part);part=[];size=0}
   part.push(line);size+=bytes
  }
  if(part.length)parts.value.push(part)
  if(!text.trim()||parts.value.length>1000){toast(t('文件为空或超过 1000 个分片','Empty file or over 1,000 parts'));return}
  client.value=crypto.randomUUID()
  await send(true)
 }catch(e){failure(e)}
 finally{busy.value=false}
}
async function send(check){
 busy.value=true
 reports.value=[];count.value=0
 step.value=check?'checking':'sending'
 try{
  for(const lines of parts.value){
   const data=await projectApi(api+(check?'/preview':''),'POST',{source:source.value,workspace:workspace.value.trim(),client_id:client.value,part:count.value+1,chunks:parts.value.length,lines,confirm:!check&&consent.value})
   reports.value.push(data)
   count.value++
  }
  step.value=check?'ready':'done'
  consent.value=false
 }catch(e){
  step.value=check?'idle':'retry'
  if(e.status===409)toast(t('任务状态已变化，请核对下方记录。','Job changed. Check the history below.'))
  else failure(e)
 }finally{if(!check){detail.value=null;await refresh()}busy.value=false}
}
async function open(job,n=1){
 busy.value=true
 try{detail.value=await projectApi(api+'/'+job.id+'?page='+n);page.value=n}
 catch(e){failure(e)}
 finally{busy.value=false}
}
async function rollback(job){
 if(!confirm(t('确认清除此任务已导入的客户和历史消息？保留任务计数及行号记录。','Remove this job’s imported contacts and messages? Counts and issue rows will remain.')))return
 busy.value=true
 try{
  await projectApi(api+'/'+job.id,'DELETE')
  detail.value=null
  reset()
  await refresh()
 }catch(e){failure(e)}
 finally{busy.value=false}
}
onMounted(refresh)
</script>

<template>
<section class="card migration">
 <header><h2>{{t('数据迁移服务','Data migration')}}</h2><button class="btn" :disabled="busy" @click="refresh">{{t('刷新','Refresh')}}</button></header>
 <p class="muted">{{t('将授权导出的历史客户、标签和消息导入项目归档。仅管理员可查看。不会创建活跃会话、触发 AI 或向客户发信。','Import exported contacts, tags and messages into an owner-only project archive. No active chats, AI tasks or outbound messages are created.')}}</p>
 <div class="importbox">
  <details><summary>{{t('查看统一 JSONL 格式和示例','Normalized JSONL format and sample')}}</summary>
   <p>{{t('每行一位客户，UTF-8，文件最大 16 MiB。各来源的原始文件必须先转换为下列格式。消息方向为 in 或 out，时间含时区。可选 media 仅接受无查询参数的 HTTPS 地址，保存链接，不下载文件。','One contact per UTF-8 line, up to 16 MiB. Convert source exports to this schema first. Direction is in or out. Use timestamps with a zone. Optional media must be HTTPS without query parameters. Only links are stored.')}}</p>
   <pre>{{sample}}</pre>
  </details>
  <div class="fields">
   <label>{{t('数据来源','Source')}}<select class="field" v-model="source" @change="clearPlan" :disabled="busy"><option :value="key" v-for="(label,key) in sources" :key="key">{{label}}</option></select></label>
   <label>{{t('来源工作区编号','Source workspace ID')}}<input class="field" v-model.trim="workspace" maxlength="64" @input="clearPlan" :disabled="busy"></label>
   <label>{{t('客户记录','Customer records')}}<input type="file" ref="input" accept=".jsonl,.ndjson,.txt" @change="choose" :disabled="busy"></label>
  </div>
  <div class="actions">
   <button class="btn" :disabled="busy||!file||!workspace" @click="preview">{{t('预检分片','Preview chunks')}}</button>
   <button v-if="file" class="btn" :disabled="busy" @click="reset">{{t('清空','Clear')}}</button>
   <span v-if="step!=='idle'">{{count}} / {{parts.length}} {{t('片','chunks')}}</span>
  </div>
  <template v-if="reports.length">
   <p>{{['checking','ready'].includes(step)?t('分片预估可导入','Estimated per part'):t('已写入','Imported')}} {{totals.saved}} · {{t('重复','Duplicates')}} {{totals.duplicates}} · {{t('失败','Invalid')}} {{totals.rejected}}</p>
   <details v-if="totals.duplicates||totals.rejected"><summary>{{t('查看问题行','View row issues')}}</summary>
    <template v-for="rep in reports" :key="rep.part"><div v-for="err in rep.issues" :key="err.line">{{t('分片','Part')}} {{rep.part}} · {{t('行','Row')}} {{err.line}} · {{reasons[err.reason]}}</div></template>
   </details>
  </template>
  <template v-if="step==='ready'||step==='retry'">
   <p class="muted">{{t('按来源、工作区和客户编号去重。跨片重复以实际写入为准。冲突和失败行不会覆盖已有数据。','Records are matched by source, workspace and customer ID. Cross-part duplicates are counted during import. Existing records are never overwritten.')}}</p>
   <label><input type="checkbox" v-model="consent">{{t('我确认有权导入这些数据，同意跳过错误行。','I am authorized to import these records and agree to skip invalid rows.')}}</label>
   <button class="btn primary" :disabled="busy||!consent" @click="send(false)">{{step==='retry'?t('继续原任务','Resume job'):t('导入历史归档','Import to archive')}}</button>
  </template>
 </div>
 <h3>{{t('最近 100 个任务','Latest 100 jobs')}}</h3>
 <p v-if="!jobs.length" class="muted">{{t('暂无导入任务','No imports yet')}}</p>
 <section v-for="job in jobs" :key="job.id" class="job">
  <div><b>{{sources[job.source]}} · {{job.workspace}}</b> · {{formatTime(job.created_at)}} · {{job.reverted?t('已回滚','Reverted'):job.accepted+'/'+job.chunks}}
   <p class="muted">{{t('归档客户','Contacts')}} {{job.saved}} · {{t('消息','Messages')}} {{job.messages}} · {{t('媒体链接','Media links')}} {{job.media}}</p>
  </div>
  <div class="actions">
   <button class="btn" :disabled="busy" @click="open(job)">{{t('核对','Inspect')}}</button>
   <button v-if="!job.reverted" class="btn" :disabled="busy" @click="rollback(job)">{{t('回滚','Roll back')}}</button>
  </div>
 </section>
 <article v-if="active">
  <header><h3>{{active.workspace}} · {{t('来源记录','Source records')}}</h3><button class="btn" @click="detail=null">{{t('关闭','Close')}}</button></header>
  <details v-for="r in detail.reports" :key="r.part"><summary>{{t('分片','Part')}} {{r.part}} · {{t('写入','Saved')}} {{r.saved}} · {{t('重复','Duplicates')}} {{r.duplicates}} · {{t('失败','Invalid')}} {{r.rejected}}</summary>
   <p v-for="e in r.issues" :key="e.line">{{t('行','Row')}} {{e.line}} · {{reasons[e.reason]}}</p>
  </details>
  <details v-for="c in detail.customers" :key="c.id"><summary>{{c.name}} · {{c.id}} · {{c.tags?.join(' / ')}}</summary>
   <p v-for="m in c.messages" :key="m.id"><b>{{m.at}} · {{m.direction}}</b> {{m.body}} <code v-if="m.media">{{m.media}}</code></p>
  </details>
  <div v-if="active.saved>10" class="actions"><button class="btn" :disabled="busy||page===1" @click="open(active,page-1)">{{t('上一页','Previous')}}</button>{{page}}<button class="btn" :disabled="busy||page*10>=active.saved" @click="open(active,page+1)">{{t('下一页','Next')}}</button></div>
 </article>
</section>
</template>
<style scoped>
.migration{height:100%;overflow:auto;overflow-wrap:anywhere;font-size:14px;line-height:1.6;color:#253952}
header,.actions,.job{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.job,header{justify-content:space-between}
h2,h3,p{margin:6px 0}h2{font-size:19px}h3{font-size:16px}
.importbox,article{padding:18px;background:#f5f8fd;border-radius:12px;margin:18px 0}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(210px,100%),1fr));gap:14px;margin:14px 0}
label{display:block;min-width:0;margin-bottom:10px}.field,input[type=file]{display:block;width:100%;margin-top:6px}input[type=file]{line-height:32px}
.job,details{padding:12px 0;border-bottom:1px solid #dbe5f2}.job>div{min-width:0}summary{cursor:pointer;color:#2865b1}pre{white-space:pre-wrap;word-break:break-all}
@media(max-width:620px){.migration{padding:14px}.importbox,article{padding:12px}}
</style>
