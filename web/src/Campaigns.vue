<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,formatTime,toast,go} from './client.js'
const owner=computed(()=>state.project?.role==='owner')
const templates=ref([]),preview=ref(0)
const available=computed(()=>(templates.value||[]).filter(row=>!row.disabled))
const sample=computed(()=>editor.value?.variants[preview.value]?.body.replace(/\{\{\s*(nickname|remarkName)\s*\|\|\s*"([^"{}]+)"\s*\}\}/g,'$2'))
function choose(row,checked){
 if(checked) editor.value.variants.push({id:row.id,version:row.version,title:row.title,body:row.body})
 else editor.value.variants=editor.value.variants.filter(v=>v.id!==row.id)
 preview.value=0
}
const data=ref({counts:{'':0},drafts:[],timezone:''})
const editor=ref(null),action=ref(null),query=ref(''),error=ref(''),busy=ref(false),loading=ref(false),failed=ref(false)
const view=ref('broadcasts'),status=ref(''),filterAccount=ref('*'),selected=ref([]),history=ref(null)
const tabs=computed(()=>({broadcasts:t('消息群发','Broadcasts'),recurring:t('周期任务','Recurring tasks'),trash:t('回收站','Recycle bin')}))
const modes=computed(()=>({once:t('单次','Once'),daily:t('每天','Daily'),weekly:t('每周','Weekly'),monthly:t('每月','Monthly')}))
const states=computed(()=>({draft:t('草稿','Draft'),scheduled:t('已排期','Scheduled'),paused:t('已暂停','Paused'),completed:t('已结束','Ended')}))
const verbs=computed(()=>({schedule:t('启用排期','Schedule'),pause:t('暂停','Pause'),delete:t('移入回收站','Move to recycle bin'),restore:t('恢复','Restore')}))
const outcomes=computed(()=>({
 delivery_disabled:t('渠道未接入，未发送','Delivery disabled'),owner_revoked:t('管理员权限已撤销','Owner access revoked'),
 account_unavailable:t('账号不可用','Account unavailable'),stage_disabled:t('阶段已停用','Stage disabled'),
 no_matches:t('无匹配客户','No matches'),authorization_required:t('未授权自动发送','Auto-send not authorized'),submitted:t('已提交，详见逐人结果','Submitted, see individual results'),
 no_consent:t('授权未核实','No verified consent'),verification_failed:t('授权核验失败','Verification failed'),
 unsubscribed:t('已退订','Unsubscribed'),blocked:t('已拦截','Blocked'),duplicate:t('重复客户','Duplicate contact'),
 accepted:t('服务商已受理','Provider accepted'),unknown:t('结果待核对','Outcome unknown')
}))
const accounts=computed(()=>data.value.options?.accounts||[])
const stages=computed(()=>data.value.options?.stages||[])
const audiences=computed(()=>data.value.options?.audiences||[])
const tags=computed(()=>[...new Set(audiences.value.filter(x=>x.account_id===editor.value?.account_id&&x.tag).map(x=>x.tag))].sort())
const audience=computed(()=>audiences.value.filter(x=>x.account_id===editor.value?.account_id&&x.tag===editor.value?.tag&&(!editor.value.stage_id||x.stage_id===editor.value.stage_id)))
const matches=computed(()=>audience.value.reduce((n,x)=>n+x.total,0))
const blocked=computed(()=>audience.value.reduce((n,x)=>n+x.blocked,0))
const accountName=id=>id?accounts.value.find(x=>x.id===id)?.name||id:t('网站客户','Website contacts')
const stageName=id=>{const row=stages.value.find(x=>x.id===id);return row?t(row.name,row.name_en||row.name):id}
const visible=computed(()=>data.value.drafts.filter(d=>
 (!status.value||d.status===status.value)&&(filterAccount.value==='*'||filterAccount.value===d.account_id)&&
 [d.title,d.tag,d.author,d.body,accountName(d.account_id),stageName(d.stage_id),...d.variants.map(x=>x.body)].join(' ').toLowerCase().includes(query.value.trim().toLowerCase())))
const checked=computed(()=>visible.value.filter(x=>selected.value.includes(x.id)))
function reset(){query.value='';status.value='';filterAccount.value='*';selected.value=[]}
function changeTab(tab){view.value=tab;reset();data.value.drafts=[];refresh()}
function ask(verb,items){action.value={verb,items,authorize:false,timezone:data.value.timezone};error.value=''}
let request=0, active=true
function close(){editor.value=null;action.value=null;history.value=null;error.value='';preview.value=0}
async function refresh(){
 const seq=++request
 if(!owner.value){close();return}
 loading.value=true
 try{
  const [next,rows]=await Promise.all([projectApi('/campaigns?view='+view.value),projectApi('/broadcast-templates').catch(()=>null)])
  if(seq!==request)return
  data.value=next
  templates.value=rows
  failed.value=false
 }catch{
  if(seq===request){failed.value=true;close();data.value={counts:{'':0},drafts:[]}}
 }finally{if(seq===request)loading.value=false}
}
async function showHistory(row){
 const dialog={row,runs:null}
 history.value=dialog
 try{
  dialog.runs=await projectApi('/campaigns/'+row.id+'/occurrences')
  if(history.value?.row.id===row.id)history.value={...dialog}
 }catch{close();toast(t('读取记录失败','Unable to load history'))}
}
function edit(row,copy=false){
 error.value=''
 editor.value={
  id:copy?'':row?.id||'',version:copy?0:row?.version||0,title:row?.title||'',body:row?.body||'',tag:row?.tag||'',
  account_id:row?.account_id||'',stage_id:row?.stage_id||'',recurrence:row?.recurrence||(view.value==='recurring'?'daily':'once'),
  variants:[...(row?.variants||[])],planned_local:row?.planned_local||'',request_id:crypto.randomUUID(),timezone:data.value.timezone
 }
}
async function save(){
 if(busy.value)return
 busy.value=true;error.value=''
 try{
  let tab=view.value
  if(action.value){
   const {verb,items,authorize,timezone}=action.value
   await projectApi('/campaigns/batch','POST',{action:verb,timezone,authorize,items:items.map(({id,version})=>({id,version}))})
  }else{
   const {id,...payload}=editor.value
   payload.variants=payload.variants.map(({id,version})=>({id,version}))
   await projectApi('/campaigns'+(id?'/'+id:''),id?'PATCH':'POST',payload)
   tab=payload.recurrence==='once'?'broadcasts':'recurring'
  }
  if(!active)return
  toast(action.value?t('操作已完成','Updated'):t('草稿已保存','Draft saved'))
  close();changeTab(tab)
 }catch(e){
  error.value=e.status===409?t('任务、模板、时区或客户范围已变化，请刷新。','Task, template, time zone or audience changed. Refresh.'):e.status===503?t('无法核验发送授权，未提交。','Unable to verify permissions. No submission.'):t('请检查时间、周期和必填内容。单次定时任务需要未来时间。','Check time, recurrence and required fields. Schedule one-time tasks in the future.')
 }finally{busy.value=false}
}
watch([()=>state.project?.id,owner],()=>{close();reset();data.value={drafts:[]};refresh()},{immediate:true})
watch(()=>state.version,refresh)
onBeforeUnmount(()=>{active=false;request++})
</script>
<template>
 <section class="campaigns">
  <h2>{{t('消息群发','Broadcasts')}}</h2>
  <p v-if="!owner" class="notice">{{t('仅项目所有者可管理群发任务。','Only the project owner can manage broadcasts.')}}</p>
  <template v-else>
   <nav>
    <button v-for="(name,key) in tabs" :key="key" type="button" :aria-pressed="view===key" @click="changeTab(key)">{{name}}</button>
   </nav>
   <div class="toolbar">
    <input class="field" type="search" v-model="query" :placeholder="t('搜索计划、标签、创建人或内容','Search title, tag, creator or text')">
    <select class="field" v-if="view!=='trash'" v-model="status" :aria-label="t('状态','Status')">
     <option value="">{{t('全部状态','All statuses')}}</option><option v-for="(name,key) in states" :key="key" :value="key">{{name}}</option>
    </select>
    <select class="field" v-model="filterAccount" :aria-label="t('发件账号','Sender')">
     <option value="*">{{t('全部账号','All accounts')}}</option><option value="">{{accountName('')}}</option>
     <option v-for="a in accounts" :value="a.id" :key="a.id">{{a.name}}</option>
    </select>
    <button type="button" class="btn" @click="reset">{{t('重置','Reset')}}</button>
   </div>
   <div class="actions">
    <button type="button" v-if="view!=='trash'" class="btn primary" :disabled="failed||!data.timezone" @click="edit()"><i class="ri-add-line"></i>{{view==='recurring'?t('新建周期任务','New recurring task'):t('新建草稿','New draft')}}</button>
    <button type="button" class="btn" @click="go('/marketing/broadcast-template')"><i class="ri-file-list-line"></i>{{t('群发模板','Broadcast templates')}}</button>
    <button type="button" class="btn" @click="refresh"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
    <template v-if="checked.length">
     <button class="btn" :disabled="checked.length>100" @click="ask(view==='trash'?'restore':'delete',checked)">{{view==='trash'?verbs.restore:verbs.delete}} · {{checked.length}}</button>
     <button class="btn" v-if="view!=='trash'&&checked.every(x=>x.status==='scheduled')" :disabled="checked.length>100" @click="ask('pause',checked)">{{verbs.pause}} · {{checked.length}}</button>
     <small v-if="checked.length>100">{{t('每次最多选择 100 项','Select up to 100 items')}}</small>
    </template>
    <small>{{t('共','Total')}} {{visible.length}}</small>
   </div>
   <p class="notice" role="status"><i class="ri-information-line"></i>
    {{failed?t('读取失败，请刷新。','Unable to load. Refresh to retry.'):data.delivery_enabled?t('首次授权后自动发送，每次重新检查客户授权、退订和重复项。','Authorize once. Each run checks consent, opt-outs and duplicates.'):t('排期到期后仅记录本地核验结果。未接入授权渠道，不发送、不扣费。','Scheduled tasks record local checks. No authorized provider, no delivery or charges.')}}
   </p>
   <div class="box">
    <div class="scroll">
     <table>
      <thead><tr>
       <th><input type="checkbox" :aria-label="t('选择全部','Select all')" :checked="visible.length>0&&checked.length===visible.length" @change="selected=$event.target.checked?visible.map(x=>x.id):[]"></th>
       <th>{{t('计划','Title')}}</th><th>{{t('状态','Status')}}</th><th>{{t('发件账号','Sender')}}</th><th>{{t('目标客户','Audience')}}</th>
       <th>{{t('匹配数','Matches')}}</th><th>{{t('周期','Frequency')}}</th><th>{{t('计划时间','Scheduled time')}} · {{data.timezone}}</th><th>{{t('内容','Message')}}</th>
       <th>{{t('创建人','Created by')}}</th><th>{{view==='trash'?t('删除时间','Deleted'):t('更新时间','Updated')}}</th><th>{{t('操作','Actions')}}</th>
      </tr></thead>
      <tbody><tr v-for="d in visible" :key="d.id">
       <td><input type="checkbox" :value="d.id" v-model="selected" :aria-label="d.title"></td>
       <td :title="d.title">{{d.title}}</td>
       <td><span :class="{scheduled:d.status==='scheduled'}">{{d.deleted_at?t('已删除','Deleted'):d.authorized?t('已授权自动发送','Auto-send authorized'):states[d.status]}}</span></td>
       <td>{{accountName(d.account_id)}}</td>
       <td>{{[d.tag,stageName(d.stage_id)].filter(Boolean).join(' · ')||t('全部客户','All customers')}}</td><td>{{d.recipients}}</td>
       <td>{{modes[d.recurrence]}}</td>
       <td>{{d.next_run_at?formatTime(d.next_run_at):d.planned_local?.replace('T',' ')||'–'}}</td>
       <td :title="d.body">{{d.body}}</td><td>{{d.author}}</td><td>{{formatTime(d.deleted_at||d.updated_at)}}</td>
       <td>
        <button class="link" v-if="d.occurrences" @click="showHistory(d)">{{t('记录','History')}} ({{d.occurrences}})</button>
        <button class="link" v-if="d.deleted_at" @click="ask('restore',[d])">{{verbs.restore}}</button>
        <template v-else>
         <button class="link" v-if="d.status==='scheduled'" @click="ask('pause',[d])">{{verbs.pause}}</button>
         <template v-else>
          <button class="link" v-if="d.status!=='completed'" @click="ask('schedule',[d])">{{verbs.schedule}}</button>
          <button class="link" @click="edit(d)">{{t('编辑','Edit')}}</button>
         </template>
         <button class="link" @click="edit(d,true)">{{t('复制','Copy')}}</button>
         <button class="link danger" @click="ask('delete',[d])">{{t('删除','Delete')}}</button>
        </template>
       </td>
      </tr></tbody>
     </table>
    </div>
    <div class="empty" v-if="!visible.length&&!failed">{{loading?t('读取中…','Loading…'):t('暂无记录','No results')}}</div>
   </div>
   <div v-if="editor||action||history" class="mask" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
    <form @submit.prevent="history?close():save()" role="dialog" aria-modal="true">
      <template v-if="history">
       <h3>{{history.row.title}} · {{t('最近 100 次记录','Latest 100 runs')}}</h3>
       <p v-if="!history.runs">{{t('读取中…','Loading…')}}</p>
       <details v-for="(r,index) in history.runs" :key="r.id" :open="index===0">
        <summary>{{formatTime(r.due_at)}} · {{outcomes[r.reason]}} · {{t('匹配','Matches')}} {{r.matched}}</summary>
        <div class="sample">{{r.body}}</div>
        <p v-for="p in r.recipients" :key="p.contact_id">{{p.contact_id}} · {{outcomes[p.state]}} {{p.receipt}}</p>
       </details>
      </template>
      <template v-else-if="editor">
       <h3>{{editor.id?t('编辑草稿','Edit draft'):t('新建草稿','New draft')}}</h3>
       <label>{{t('计划名称','Title')}}<input required class="field" maxlength="120" v-model.trim="editor.title"></label>
       <label>{{t('发件账号','Sender account')}}
        <select class="field" v-model="editor.account_id" @change="editor.tag=''">
         <option value="">{{t('网站客户（仅本地核验）','Website contacts (local only)')}}</option>
         <option v-for="a in accounts" :key="a.id" :value="a.id">{{a.name}} · {{a.channel}}{{a.active?'':t(' · 不可用',' · Unavailable')}}</option>
        </select>
       </label>
       <label>{{t('生命周期','Lifecycle stage')}}
        <select class="field" v-model="editor.stage_id">
         <option value="">{{t('全部阶段','All stages')}}</option>
         <option v-if="editor.stage_id&&!stages.some(x=>x.id===editor.stage_id)" disabled :value="editor.stage_id">{{t('阶段已停用','Stage disabled')}}</option>
         <option v-for="stage in stages" :key="stage.id" :value="stage.id">{{stageName(stage.id)}}</option>
        </select>
       </label>
       <label>{{t('目标客户','Audience')}}
        <select class="field" v-model="editor.tag">
         <option value="">{{t('全部客户','All customers')}}</option>
         <option v-if="editor.tag&&!tags.includes(editor.tag)" :value="editor.tag" disabled>{{editor.tag}} · {{t('标签已失效','Unavailable')}}</option>
         <option v-for="tag in tags" :key="tag" :value="tag">{{tag}}</option>
        </select>
       </label>
       <small>{{t('当前匹配客户数','Matching customers')}} · {{matches}} · {{t('风控拦截','Blocked')}} {{blocked}}</small>
       <p v-if="!templates" role="alert" class="danger">{{t('模板读取失败，可手动填写消息或关闭后刷新。','Templates unavailable. Enter a message or close and refresh.')}}</p>
       <fieldset v-else>
        <legend>{{t('选择群发模板（可多选）','Select one or more templates')}}</legend>
        <div class="choices">
         <p v-if="!available.length">{{t('暂无可用模板','No active templates')}}</p>
         <label v-for="row in available" :key="row.id"><span>
          <input type="checkbox" :checked="editor.variants.some(v=>v.id===row.id)" @change="choose(row,$event.target.checked)"> {{row.title}} · {{row.language}}
         </span></label>
        </div>
       </fieldset>
       <div v-if="editor.variants.length" class="notice">
        <strong>{{t('文案预览','Template preview')}} {{preview+1}} / {{editor.variants.length}}</strong>
        <p class="sample">{{sample}}</p>
        <button type="button" class="btn" v-if="editor.variants.length>1" @click="preview=(preview+1)%editor.variants.length">{{t('下一篇','Next variant')}}</button>
        <button type="button" class="btn" @click="editor.body=editor.variants[preview].body;editor.variants=[];preview=0">{{t('改为单篇编辑','Edit as a single message')}}</button>
        <button type="button" class="btn" @click="editor.variants=[];preview=0">{{t('取消选择','Clear selection')}}</button>
       </div>
       <label v-else>{{t('消息内容','Message')}}<textarea required maxlength="5000" class="field" v-model="editor.body"></textarea></label>
       <label>{{t('周期','Frequency')}}
        <select class="field" v-model="editor.recurrence"><option v-for="(name,key) in modes" :key="key" :value="key">{{name}}</option></select>
       </label>
       <label>{{editor.recurrence==='once'?t('计划时间（留空表示启用后立即执行）','Scheduled time (blank for immediate)'):t('首次执行时间','First run')}} · {{editor.timezone}}
        <input class="field" type="datetime-local" :required="editor.recurrence!=='once'" v-model="editor.planned_local">
       </label>
       <p class="notice">{{t('保存仅创建草稿，修改内容需重新授权。','Saving creates a draft. Changes require fresh authorization.')}}</p>
      </template>
      <template v-else>
       <h3>{{verbs[action.verb]}} · {{action.items.length}}</h3>
       <p v-for="d in action.items" :key="d.id">{{d.title}}</p>
       <template v-if="action.verb==='schedule'">
        <p>{{accountName(action.items[0].account_id)}} · {{modes[action.items[0].recurrence]}} · {{action.items[0].planned_local?.replace('T',' ')||t('立即','Immediately')}} · {{action.timezone}}</p>
        <p>{{t('当前匹配','Current matches')}} {{action.items[0].recipients}} · {{t('每次排除无授权、退订和重复客户','Each run excludes unverified, unsubscribed and duplicate contacts')}}</p>
        <div class="notice sample">{{action.items[0].body}}</div>
        <label v-if="data.delivery_enabled&&accounts.some(x=>x.id===action.items[0].account_id&&x.active)"><span><input type="checkbox" v-model="action.authorize"> {{t('授权此任务自动发送。周期任务将在每次到期时发送，暂停后需重新授权。','Authorize automatic delivery on each run. Pausing revokes authorization.')}}</span></label>
        <p>{{action.authorize?t('预计费用暂不可用。','Cost estimate unavailable.'):t('仅作本地核验，不发送，费用为 0。','Local check only. No delivery or charges.')}}</p>
       </template>
       <p v-else-if="action.verb==='restore'">{{t('恢复为草稿，需要重新启用排期。','Restored drafts need a new schedule.')}}</p>
       <p v-else>{{t('将停止排期并撤销自动发送授权，执行记录保留。','Scheduling stops and authorization is revoked. History is retained.')}}</p>
      </template>
      <p class="danger" v-if="error" role="alert">{{error}}</p>
      <footer>
       <button type="button" :disabled="busy" class="btn" @click="close">{{history?t('关闭','Close'):t('取消','Cancel')}}</button>
       <button v-if="!history" class="btn primary" :class="{red:action?.verb==='delete'}" :disabled="busy">{{action?(action.authorize?t('授权并启用','Authorize and schedule'):verbs[action.verb]):t('保存草稿','Save draft')}}</button>
      </footer>
    </form>
   </div>
  </template>
 </section>
</template>
<style scoped>
fieldset{border:1px solid #e0e5ef;border-radius:8px;margin:12px 0}.choices{max-height:170px;overflow:auto}
.campaigns{height:100%;min-width:0;padding:24px;overflow:auto;background:#f8fafd;border-radius:14px;color:#1e293b;font-size:14px}
h2,h3{margin:0 0 16px;font-size:18px}
.toolbar,.actions,footer{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.toolbar,.box{background:white;border-radius:10px;border:1px solid #e7ebf2}
.toolbar{padding:14px 16px}.toolbar input{flex:1 1 200px;max-width:380px;min-width:0}
.actions{margin:14px 0}
small,.empty{color:#64748b;font-size:13px}
.actions small{margin-left:auto}
.notice{background:#eef5ff;color:#315d9a;font-size:13px;padding:10px 14px;border-radius:8px}
.scroll{overflow:auto}
table{border-collapse:collapse;width:100%;font-size:13px;text-align:left}
th,td{padding:14px 12px;white-space:nowrap;max-width:190px;text-overflow:ellipsis;overflow:hidden}
th{color:#475569;background:#f6f8fb;font-weight:500}td{border-top:1px solid #eef1f6}
.link{background:none;border:0;padding:0 8px 0 0;font:inherit;cursor:pointer;color:#2563eb}
.danger{color:#c42645}
td span{color:#64748b;background:#f1f5f9;padding:3px 8px;border-radius:6px}
.empty{text-align:center;padding:35px}
.mask{position:fixed;inset:0;z-index:80;background:#0f172a59;display:grid;place-items:center;padding:14px}
form{width:min(490px,100%);max-height:92dvh;overflow:auto;padding:22px;background:white;border-radius:16px;overflow-wrap:anywhere}
label{display:grid;gap:6px;margin:14px 0 6px;font-size:13px;font-weight:500}
.field{min-width:0;font-weight:400}
textarea.field{height:108px;padding:10px;resize:vertical}
.sample{white-space:pre-wrap;overflow-wrap:anywhere;max-height:150px;overflow:auto}
footer{justify-content:flex-end;margin-top:18px}
.btn.red{background:#c42645;border-color:#c42645}
@media(max-width:680px){.campaigns{padding:15px}.toolbar{padding:10px}}
nav{display:flex;gap:22px;overflow:auto;margin-bottom:14px;border-bottom:1px solid #e2e8f0}
nav button{white-space:nowrap;color:#64748b;background:none;font:inherit;cursor:pointer;border:0;border-bottom:2px solid transparent;padding:10px 1px}
nav button[aria-pressed=true]{color:#2563eb;border-color:#2563eb;font-weight:600}
.toolbar select{width:auto;max-width:100%}
th:last-child,td:last-child{position:sticky;right:0;max-width:280px;white-space:normal}
td:last-child{background:white}
td span.scheduled{color:#08764d;background:#e7faf2}
details{padding:12px 0;border-top:1px solid #e2e8f0;font-size:13px}
summary{cursor:pointer;color:#275994}
@media(max-width:680px){th:last-child,td:last-child{position:static;min-width:135px}}
</style>
