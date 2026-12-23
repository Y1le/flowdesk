<script setup>
import {ref,computed,watch} from 'vue'
import {state,t,toast,projectApi,go,formatTime} from './client'
import ChatDialog from './ChatDialog.vue'

const rows=ref([]),people=ref([]),search=ref(''),selected=ref([])
const draft=ref(null),error=ref(''),busy=ref(false),recipientSearch=ref('')
const owner=computed(()=>state.project?.role==='owner')
const agents=computed(()=>people.value.filter(m=>m.role==='agent'))
const recipients=computed(()=>agents.value.filter(m=>(m.name+' '+m.email).toLowerCase().includes(recipientSearch.value.toLowerCase().trim())))
const person=id=>people.value.find(m=>m.id===id)?.name||t('成员已移除','Former member')
const flags=computed(()=>({unread:t('未读','Unread'),read:t('已读','Read'),waiting:t('未回','Unreplied'),individual:t('单聊','Direct'),group:t('群组','Groups'),muted:t('免打扰','Muted')}))
const scope=computed(()=>({private:t('仅本人','Creator only'),selected:t('指定客服','Selected agents'),all:t('全部成员','All members')}))
const titles=computed(()=>({
  view:t('视图详情','View details'),edit:t('编辑视图','Edit view'),
  add:t('新增视图','New view'),batch:t('批量设置权限','Batch permissions')
}))
const filtered=computed(()=>rows.value.filter(v=>v.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const picked=computed(()=>filtered.value.filter(v=>selected.value.includes(v.id)))
const type=v=>v.visibility==='private'?t('个人','Personal'):t('团队','Team')
function audience(v){
  if(v.visibility==='all')return t('所有人','Everyone')
  if(v.visibility==='private')return v.creator
  return v.shares.map(person).join(t('、',', '))||'—'
}

let epoch=0, pending=false
async function refresh(){
  if(!owner.value||busy.value)return
  const n=epoch
  busy.value=true
  pending=false
  error.value=''
  selected.value=[]
  try{
    const [views,members]=await Promise.all([projectApi('/views'),projectApi('/members')])
    if(n!==epoch)return
    rows.value=views
    people.value=members
  }catch{
    if(n!==epoch)return
    rows.value=[]
    people.value=[]
    error.value=t('无法读取项目视图，请刷新重试。','Could not load project views. Refresh to try again.')
  }finally{if(n===epoch)busy.value=false}
}
watch([()=>state.project?.id,owner],()=>{
  epoch++
  rows.value=people.value=selected.value=[]
  draft.value=null
  busy.value=false
  search.value=error.value=''
  refresh()
},{immediate:true})
watch(search,()=>selected.value=[])
watch(()=>state.version,()=>{
  pending=!!(draft.value||selected.value.length)
  if(!pending)refresh()
})
function open(mode,row){
  error.value=recipientSearch.value=''
  draft.value=row?{...row,mode,flags:[...row.flags],shares:row.shares.filter(id=>agents.value.some(m=>m.id===id))}:{
    mode,name:'',flags:[],member:'',tag:'',query:'',archived:false,visibility:mode==='batch'?'':'private',shares:[]}
}
function close(){
  if(busy.value)return
  draft.value=null
  error.value=''
  if(pending&&!selected.value.length)refresh()
}
async function save(v,remove=false){
  if(busy.value)return
  if(remove&&!confirm(t('确定删除视图','Delete view')+' “'+v.name+'”?'))return
  const {name,flags,member,tag,query,archived,version,visibility}=v
  const grants={visibility,shares:visibility==='selected'?v.shares:[]}
  let body={name,flags,member,tag,query,archived,version,...grants}
  let path='/views'+(v.id?'/'+v.id:''),method=v.id?'PATCH':'POST'
  if(remove){path+='?version='+version;method='DELETE';body=undefined}
  if(v.mode==='batch'){
    const views=picked.value.map(({id,version})=>({id,version}))
    body={...grants,views}
    path='/views/permissions'
    method='PUT'
  }
  if(!remove&&visibility!=='private'&&!confirm(t('确认向所选范围共享筛选条件？','Share filter criteria with the selected audience?')))return
  const n=epoch
  busy.value=true
  try{
    const result=await projectApi(path,method,body)
    if(n!==epoch)return
    draft.value=null
    toast(v.mode==='batch'?t('已更新 '+result.updated+' 个视图的权限。','Permissions updated for '+result.updated+' views.'):t('已保存','Saved'))
    busy.value=false
    await refresh()
  }catch(e){
    if(n!==epoch)return
    busy.value=false
    if(e.status===409&&e.message!=='Already exists'){
      draft.value=null
      await refresh()
      if(n!==epoch)return
    }
    error.value=e.message==='View changed'?t('视图已更改，本次操作未生效，请重新选择。','View changed. No changes were saved. Select the views again.'):
      e.message==='Already exists'?t('视图名称已存在。','View name already exists.'):
      e.message==='Invalid view filters'?t('筛选条件互相冲突。','Incompatible filters.'):
      e.message==='Invalid view recipients'?t('请检查指定客服及接待成员。','Check the selected agents and assignee.'):
      t('操作失败，请刷新后重试。','Unable to save. Refresh and try again.')
  }
}
function apply(v){
  state.chatView={project:state.project.id,id:v.id}
  go('/chat')
}
</script>
<template>
<section class="views">
  <p v-if="!owner" role="alert">{{t('仅项目管理员可以管理团队视图。','Only project owners can manage team views.')}}</p>
  <template v-else>
    <div class="hrow tools">
      <label class="search"><i class="ri-search-line"></i><input class="field" type="search" v-model="search" :placeholder="t('搜索视图名称','Search views')" :aria-label="t('搜索视图名称','Search views')"></label>
      <button class="btn refresh" :disabled="busy" :aria-label="t('刷新','Refresh')" @click="refresh"><i class="ri-refresh-line"></i></button>
      <button class="btn" :disabled="!picked.length||picked.length>100||busy" @click="open('batch')">{{titles.batch}}<span v-if="picked.length">({{picked.length}})</span></button>
      <button class="btn primary" :disabled="busy" @click="open('add')"><i class="ri-add-line"></i>{{titles.add}}</button>
    </div>
    <p v-if="error&&!draft" role="alert">{{error}}</p>
    <p v-if="picked.length>100" role="alert">{{t('一次最多选择 100 个视图。','Select up to 100 views at a time.')}}</p>
    <div class="scroll">
      <table :aria-label="t('视图管理','View management')">
        <thead><tr>
          <th><label><input type="checkbox" :checked="!!picked.length&&picked.length===filtered.length" :indeterminate.prop="!!picked.length&&picked.length<filtered.length" :disabled="busy||!filtered.length" :aria-label="t('全选','Select all')" @change="selected=$event.target.checked?filtered.map(x=>x.id):[]"><span>{{t('全选','Select all')}}</span></label></th>
          <th>{{t('视图名称','View name')}}</th><th>{{t('类型','Type')}}</th><th>{{t('可见范围','Visibility')}}</th><th>{{t('可见客服','Visible to')}}</th><th>{{t('操作','Actions')}}</th>
        </tr></thead>
        <tbody>
          <tr v-for="v in filtered" :key="v.id" :class="{checked:selected.includes(v.id)}">
            <td><input type="checkbox" v-model="selected" :value="v.id" :aria-label="v.name" :disabled="busy"></td>
            <td><button class="blue name" @click="apply(v)">{{v.name}}</button></td>
            <td :data-label="t('类型','Type')">{{type(v)}}</td>
            <td :data-label="t('可见范围','Visibility')">{{scope[v.visibility]}}</td>
            <td :data-label="t('可见客服','Visible to')"><span class="audience" :title="audience(v)">{{audience(v)}}</span></td>
            <td>
              <div class="hrow actions">
                <button class="blue" :disabled="busy" @click="open('view',v)">{{t('查看','View')}}</button>
                <button class="blue" :disabled="busy" @click="open('edit',v)">{{t('编辑','Edit')}}</button>
                <button class="danger" :disabled="busy" @click="save(v,true)">{{t('删除','Delete')}}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="!filtered.length&&!busy&&!error" class="empty">{{t('暂无匹配视图','No matching views')}}</p>
    <ChatDialog v-if="draft" :title="titles[draft.mode]" @dismiss="close">
      <div v-if="draft.mode==='view'" class="stack">
        <dl>
          <dt>{{t('视图名称','View name')}}</dt><dd>{{draft.name}}</dd>
          <dt>{{t('创建人','Created by')}}</dt><dd>{{draft.creator}} · {{formatTime(draft.created_at)}}</dd>
          <dt>{{t('可见范围','Visibility')}}</dt><dd>{{scope[draft.visibility]}}</dd>
          <dt>{{t('可见客服','Visible to')}}</dt><dd>{{audience(draft)}}</dd>
          <dt>{{t('关键词','Keyword')}}</dt><dd>{{draft.query||'—'}}</dd>
          <dt>{{t('接待成员','Assignee')}}</dt><dd>{{draft.member?person(draft.member):t('全部','All')}}</dd>
          <dt>{{t('客户标签','Contact tag')}}</dt><dd>{{draft.tag||'—'}}</dd>
          <dt>{{t('筛选条件','Filters')}}</dt><dd>{{draft.flags.map(f=>flags[f]).join(t('、',', '))||'—'}}</dd>
          <dt>{{t('归档','Archived')}}</dt><dd>{{draft.archived?t('是','Yes'):t('否','No')}}</dd>
        </dl>
        <footer>
          <button class="btn" @click="draft.mode='edit'">{{t('编辑','Edit')}}</button>
          <button class="btn primary" @click="apply(draft)">{{t('打开会话列表','Open conversations')}}</button>
        </footer>
      </div>
      <form v-else class="stack" @submit.prevent="save(draft)">
        <p v-if="draft.mode==='batch'" class="summary">{{t('已选视图','Selected views')}} ({{picked.length}}) · {{picked.map(v=>v.name).join(t('、',', '))}}</p>
        <template v-else>
          <label>{{t('视图名称','View name')}}<input class="field wide" v-model.trim="draft.name" required maxlength="36" :disabled="busy"></label>
          <label>{{t('关键词','Keyword')}}<input class="field wide" v-model="draft.query" maxlength="160" :disabled="busy"></label>
          <label>{{t('接待成员','Assignee')}}
            <select class="field wide" v-model="draft.member" :disabled="busy">
              <option value="">{{t('全部','All')}}</option>
              <option v-if="draft.member&&!people.some(p=>p.id===draft.member)" :value="draft.member" disabled>{{t('成员已移除，请重新选择','Member removed. Choose again.')}}</option>
              <option v-for="p in people" :key="p.id" :value="p.id">{{p.name}}</option>
            </select>
          </label>
          <label>{{t('客户标签','Contact tag')}}<input class="field wide" v-model.trim="draft.tag" maxlength="64" :disabled="busy"></label>
          <div class="hrow">
            <label v-for="(text,key) in flags" :key="key"><input type="checkbox" :value="key" v-model="draft.flags" :disabled="busy">{{text}}</label>
            <label><input type="checkbox" v-model="draft.archived" :disabled="busy">{{t('归档','Archived')}}</label>
          </div>
        </template>
        <label>{{t('可见范围','Visibility')}}
          <select class="field wide" v-model="draft.visibility" required :disabled="busy">
            <option value="" disabled>{{t('选择权限','Choose visibility')}}</option>
            <option v-for="(label,key) in scope" :key="key" :value="key">{{key==='private'?t('个人','Personal'):t('团队','Team')}} · {{label}}</option>
          </select>
        </label>
        <div class="stack" v-if="draft.visibility==='selected'">
          <label>{{t('可见客服','Visible to')}} ({{draft.shares.length}})
            <input class="field wide" type="search" v-model="recipientSearch" :placeholder="t('搜索客服或邮箱','Search name or email')">
          </label>
          <div class="people">
            <label v-for="m in recipients" :key="m.id"><input type="checkbox" :value="m.id" v-model="draft.shares" :disabled="busy">{{m.name}} · {{m.email}}</label>
            <p v-if="!recipients.length">{{t('没有匹配的客服','No matching agents')}}</p>
          </div>
        </div>
        <p class="muted">{{draft.visibility==='private'?t('仅原创建者可见。','Only the original creator can see a private view.'):t('管理员可管理团队视图。共享筛选条件不会扩大会话权限。','Owners manage team views. Sharing filters does not grant access to conversations.')}}</p>
        <p v-if="error" role="alert">{{error}}</p>
        <footer>
          <button type="button" class="btn" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
          <button class="btn primary" :disabled="busy||!draft.visibility||(draft.visibility==='selected'&&!draft.shares.length)">{{t('保存','Save')}}</button>
        </footer>
      </form>
    </ChatDialog>
  </template>
</section>
</template>
<style scoped>
.views{min-width:0;color:#2e3b4e;font-size:14px;overflow-wrap:anywhere}

.tools{gap:8px;margin-bottom:16px}
.search{position:relative;width:240px;max-width:100%}
.search i{position:absolute;top:8px;left:10px;color:#8894a5;pointer-events:none;font-size:16px}
.search input{width:100%;padding-left:32px}
.field,.btn{border-radius:6px;min-height:32px;padding-block:4px}
.btn,input.field,select.field{height:32px}
.refresh{margin-left:auto;width:32px;padding:0}
.scroll{overflow:auto}
table{width:100%;border-collapse:collapse;table-layout:fixed;text-align:left}
th,td{padding:12px 16px;border-bottom:1px solid #edf0f4}
th{color:#566377;font-weight:500;background:#f6f8fb}
td{line-height:1.55}
tbody tr:hover{background:#fafcff}
.blue:hover{text-decoration:underline}
.empty{padding:50px;text-align:center;color:#77869a}
[role="alert"],.danger{color:#b52e3a}
[role="alert"]{margin-bottom:12px}
.stack{display:grid;gap:14px;min-width:0}
.stack>*{min-width:0}
input[type=checkbox]{accent-color:var(--blue);width:15px;height:15px;vertical-align:middle;margin:0 6px 0 0}
footer{display:flex;align-items:center;justify-content:flex-end;flex-wrap:wrap;gap:10px;padding-top:6px}
.danger{margin-right:auto}
dl{margin:0;display:grid;grid-template-columns:auto minmax(0,1fr);gap:14px 20px;line-height:1.55}
dt{color:#627187}
dd{margin:0;white-space:pre-wrap}
@media(max-width:700px){
 .search{width:calc(100% - 40px)}
 .tools{justify-content:flex-end}
 table,tbody,tr,td{display:block}
 tr{position:relative;padding:12px 0;border-top:1px solid #e7edf4}
 td{border:0;padding:4px 0}
 td[data-label]{display:grid;grid-template-columns:34% 1fr;gap:8px}
 td[data-label]::before{content:attr(data-label);color:#768497}
}
th:first-child{width:46px}
th:nth-child(3){width:13%}
th:nth-child(4){width:19%}
th:last-child{width:174px}
th span{display:none}
.checked{background:#f1f7ff}
.name{text-align:left;max-width:100%;overflow-wrap:anywhere}
.audience{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.wide{display:block;margin-top:6px}
.people,.summary{overflow:auto;max-height:150px;padding:12px;border-radius:6px;background:#f6f8fb}
.people{display:grid;gap:10px}
.people label{min-width:0}
@media(max-width:700px){
 thead,th:first-child{display:block;width:100%;background:white;padding:0;border:0}
 th:not(:first-child){display:none}
 th span{display:inline}
 td:first-child{position:absolute;top:12px;left:0}
 td:nth-child(2){padding-left:24px}
 .actions{margin-top:4px;gap:20px}
}
</style>
