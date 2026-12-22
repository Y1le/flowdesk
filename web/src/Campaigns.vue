<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,formatTime,toast,go} from './client.js'
const owner=computed(()=>state.project.role==='owner')
const templates=ref([]),preview=ref(0)
const available=computed(()=>(templates.value||[]).filter(row=>!row.disabled))
const sample=computed(()=>editor.value?.variants[preview.value]?.body.replace(/\{\{\s*(nickname|remarkName)\s*\|\|\s*"([^"{}]+)"\s*\}\}/g,'$2'))
function choose(row,checked){
 if(checked) editor.value.variants.push({id:row.id,version:row.version,title:row.title,body:row.body})
 else editor.value.variants=editor.value.variants.filter(v=>v.id!==row.id)
 preview.value=0
}
const data=ref({counts:{'':0},drafts:[],timezone:''})
const editor=ref(null),remove=ref(null),query=ref(''),error=ref(''),busy=ref(false),loading=ref(false),failed=ref(false)
const tags=computed(()=>Object.keys(data.value.counts).filter(Boolean).sort())
const visible=computed(()=>data.value.drafts.filter(d=>[d.title,d.tag,d.author,d.body].join(' ').toLowerCase().includes(query.value.trim().toLowerCase())))
let request=0, active=true
function close(){editor.value=null;remove.value=null;error.value='';preview.value=0}
async function refresh(){
 const seq=++request
 if(!owner.value){close();return}
 loading.value=true
 try{
  const [next,rows]=await Promise.all([projectApi('/campaigns'),projectApi('/broadcast-templates').catch(()=>null)])
  if(seq!==request)return
  data.value=next
  templates.value=rows
  failed.value=false
 }catch{
  if(seq===request){failed.value=true;close();data.value={counts:{'':0},drafts:[]}}
 }finally{if(seq===request)loading.value=false}
}
function edit(row){
 error.value=''
 editor.value={
  id:row?.id||'',version:row?.version||0,title:row?.title||'',body:row?.body||'',tag:row?.tag||'',
  variants:[...(row?.variants||[])],planned_local:row?.planned_local||'',request_id:crypto.randomUUID(),zone:data.value.timezone
 }
}
async function save(){
 if(busy.value)return
 busy.value=true;error.value=''
 try{
  if(remove.value){
   await projectApi('/campaigns/'+remove.value.id+'?version='+remove.value.version,'DELETE')
  }else{
   const {id,zone,...payload}=editor.value
   payload.variants=payload.variants.map(({id,version})=>({id,version}))
   if(zone!==data.value.timezone){error.value=t('项目时区已修改，请重新打开草稿。','The time zone changed. Reopen the draft.');return}
   await projectApi('/campaigns'+(id?'/'+id:''),id?'PATCH':'POST',payload)
  }
  if(!active)return
  toast(remove.value?t('草稿已删除','Draft deleted'):t('草稿已保存','Draft saved'))
  close();query.value='';await refresh()
 }catch(e){
  error.value=e.status===409?t('记录或标签已变化。关闭后刷新列表。','Draft or tag changed. Close and refresh.'):t('操作失败，请检查时间和填写内容。','Check the time and required fields.')
 }finally{busy.value=false}
}
watch([owner,()=>state.version],refresh,{immediate:true})
onBeforeUnmount(()=>{active=false;request++})
</script>
<template>
 <section class="campaigns">
  <h2>{{t('消息群发','Broadcasts')}}</h2>
  <p v-if="!owner" class="notice">{{t('仅项目所有者可管理群发草稿。','Only the project owner can manage broadcast drafts.')}}</p>
  <template v-else>
   <div class="toolbar">
    <input class="field" v-model="query" :placeholder="t('搜索计划、标签、创建人或内容','Search title, tag, creator or text')">
    <button type="button" class="btn" @click="query=''">{{t('重置','Reset')}}</button>
   </div>
   <div class="actions">
    <button type="button" class="btn primary" :disabled="failed||!data.timezone" @click="edit()"><i class="ri-add-line"></i>{{t('新建草稿','New draft')}}</button>
    <button type="button" class="btn" @click="go('/marketing/broadcast-template')"><i class="ri-file-list-line"></i>{{t('群发模板','Broadcast templates')}}</button>
    <button type="button" class="btn" @click="refresh"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
    <small>{{t('共','Total')}} {{visible.length}}</small>
   </div>
   <p class="notice" role="status"><i class="ri-information-line"></i>
    {{failed?t('读取失败，请刷新。','Unable to load. Refresh to retry.'):t('渠道服务商尚未接入。计划时间仅供记录，不会排期或发送消息。','No provider connected. A planned time is for reference only. Nothing is scheduled or sent.')}}
   </p>
   <div class="box">
    <div class="scroll">
     <table>
      <thead><tr>
       <th>{{t('计划','Title')}}</th><th>{{t('状态','Status')}}</th><th>{{t('目标客户','Audience')}}</th>
       <th>{{t('匹配数','Matches')}}</th><th>{{t('计划时间','Planned time')}} · {{data.timezone}}</th><th>{{t('内容','Message')}}</th>
       <th>{{t('创建人','Created by')}}</th><th>{{t('更新时间','Updated')}}</th><th>{{t('操作','Actions')}}</th>
      </tr></thead>
      <tbody><tr v-for="d in visible" :key="d.id">
       <td :title="d.title">{{d.title}}</td><td><span>{{t('草稿','Draft')}}</span></td>
       <td>{{d.tag||t('全部客户','All customers')}}</td><td>{{d.recipients}}</td>
       <td>{{d.planned_local?.replace('T',' ')||'–'}}</td><td :title="d.body">{{d.body}}</td><td>{{d.author}}</td><td>{{formatTime(d.updated_at)}}</td>
       <td><button class="link" @click="edit(d)">{{t('编辑','Edit')}}</button><button class="link danger" @click="remove=d">{{t('删除','Delete')}}</button></td>
      </tr></tbody>
     </table>
    </div>
    <div class="empty" v-if="!visible.length&&!failed">{{loading?t('读取中…','Loading…'):t('暂无草稿','No drafts')}}</div>
   </div>
   <div v-if="editor||remove" class="mask" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
    <form @submit.prevent="save" role="dialog" aria-modal="true">
      <template v-if="editor">
       <h3>{{editor.id?t('编辑草稿','Edit draft'):t('新建草稿','New draft')}}</h3>
       <label>{{t('计划名称','Title')}}<input required class="field" maxlength="120" v-model.trim="editor.title"></label>
       <label>{{t('目标客户','Audience')}}
        <select class="field" v-model="editor.tag">
         <option value="">{{t('全部客户','All customers')}}</option>
         <option v-if="editor.tag&&!tags.includes(editor.tag)" :value="editor.tag" disabled>{{editor.tag}} · {{t('标签已失效','Unavailable')}}</option>
         <option v-for="tag in tags" :key="tag" :value="tag">{{tag}}</option>
        </select>
       </label>
       <small>{{t('当前匹配客户数','Matching customers')}} · {{Object.hasOwn(data.counts,editor.tag)?data.counts[editor.tag]:0}}</small>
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
       <label>{{t('计划时间（可选）','Planned time (optional)')}} · {{editor.zone}}
        <input class="field" type="datetime-local" v-model="editor.planned_local">
       </label>
       <p class="notice">{{t('仅保存草稿，不会发送。','Saving does not send this draft.')}}</p>
      </template>
      <template v-else>
       <h3>{{t('确认删除草稿？','Delete draft?')}}</h3>
       <p>{{remove.title}}</p>
       <small>{{t('删除后无法恢复。','This cannot be undone.')}}</small>
      </template>
      <p class="danger" v-if="error" role="alert">{{error}}</p>
      <footer>
       <button type="button" :disabled="busy" class="btn" @click="close">{{t('取消','Cancel')}}</button>
       <button class="btn primary" :class="{red:remove}" :disabled="busy">{{remove?t('确认删除','Delete'):t('保存草稿','Save draft')}}</button>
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
</style>
