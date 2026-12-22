<script setup>
import {ref,computed,watch} from 'vue'
import {state,t,toast,projectApi,go} from './client'
const rows=ref([]),people=ref([]),search=ref(''),selected=ref([]),draft=ref(null),error=ref(''),busy=ref(false)
const owner=computed(()=>state.project?.role==='owner')
const agents=computed(()=>people.value.filter(m=>m.id!==state.user.id))
const person=id=>people.value.find(m=>m.id===id)?.name||t('成员已移除','Former member')
const flags=computed(()=>({unread:t('未读','Unread'),read:t('已读','Read'),waiting:t('未回','Unreplied'),individual:t('单聊','Direct'),group:t('群组','Groups'),muted:t('免打扰','Muted')}))
const scope=computed(()=>({private:t('仅本人','Creator only'),selected:t('指定客服','Selected agents'),all:t('全部成员','All members')}))
const filtered=computed(()=>rows.value.filter(v=>v.name.toLowerCase().includes(search.value.trim().toLowerCase())))
let seq=0
async function refresh(){
 const n=++seq
 if(!owner.value)return
 error.value=''
 try{
  const [views,members]=await Promise.all([projectApi('/views'),projectApi('/members')])
  if(n!==seq)return
  rows.value=views
  people.value=members
  selected.value=[]
 }catch{
  if(n===seq){rows.value=[];people.value=[];error.value=t('无法读取项目视图','Could not load project views')}
 }
}
watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{
 seq++;rows.value=[];people.value=[];draft.value=null;selected.value=[];refresh()
},{immediate:true})
watch(search,()=>selected.value=[])
function edit(x,batch=false){
 error.value=''
 draft.value=x?{...x,flags:[...x.flags],shares:[...x.shares]}:{
  batch,name:'',flags:[],member:'',tag:'',query:'',archived:false,visibility:batch?'':'private',shares:[]}
}
async function save(x,remove=false){
 if(busy.value)return
 if(remove&&!confirm(t('确定删除视图','Delete view')+' “'+x.name+'”?'))return
 const {name,flags,member,tag,query,archived,version,visibility}=x
 const grants={visibility,shares:visibility==='selected'?x.shares:[]}
 let body={name,flags,member,tag,query,archived,version,...grants}
 let path='/views'+(x.id?'/'+x.id:''),method=x.id?'PATCH':'POST'
 if(remove){path+='?version='+version;method='DELETE';body=undefined}
 if(x.batch){
  const views=rows.value.filter(v=>selected.value.includes(v.id)).map(({id,version})=>({id,version}))
  body={...grants,views};path='/views/permissions';method='PUT'
 }
 if(!remove&&visibility!=='private'&&!confirm(t('确认向所选范围共享筛选条件？','Share filter criteria with the selected audience?')))return
 busy.value=true
 try{
  await projectApi(path,method,body)
  draft.value=null
  await refresh()
  toast(t('已保存','Saved'))
 }catch(e){
  if(e.status===409&&e.message!=='Already exists'){draft.value=null;await refresh()}
  error.value=t(({'Already exists':'名称已存在','View changed':'记录已变化，请重新选择','Invalid view filters':'筛选条件互相冲突','Invalid view recipients':'请检查指定成员及接待成员'})[e.message]||'操作失败，请检查权限后重试',e.message)
 }finally{busy.value=false}
}
function apply(v){
 state.chatView={project:state.project.id,id:v.id}
 go('/chat')
}
</script>

<template>
<section class="card management">
 <h2>{{t('管理团队视图','Manage team views')}}</h2>
 <p v-if="!owner">{{t('仅项目管理员可以管理团队视图。','Only project owners can manage team views.')}}</p>
 <template v-else>
  <p class="muted">{{t('批量更改视图类型，或把视图分配给指定客服。共享筛选条件不会扩大会话权限。','Change several views at once or assign them to specific agents. Sharing a filter does not expand chat access.')}}</p>
  <div class="bar">
   <input class="field grow" type="search" v-model="search" :placeholder="t('搜索视图名称','Search views')">
   <button class="btn" @click="refresh">{{t('刷新','Refresh')}}</button>
   <button class="btn" :disabled="!selected.length||selected.length>100||busy" @click="edit(null,true)">{{t('批量设置权限','Batch permissions')}} ({{selected.length}})</button>
   <button class="btn primary" @click="edit()">{{t('新增视图','New view')}}</button>
  </div>
  <p v-if="error&&!draft" class="warn" role="alert">{{error}}</p>
  <div class="scroll">
   <table><thead><tr>
    <th><input type="checkbox" :checked="!!selected.length&&selected.length===filtered.length" :aria-label="t('全选','Select all')" @change="selected=$event.target.checked?filtered.map(x=>x.id):[]"></th>
    <th>{{t('视图名称','View name')}}</th><th>{{t('类型','Type')}}</th><th>{{t('可见范围','Visibility')}}</th><th>{{t('可见客服','Visible to')}}</th><th>{{t('操作','Actions')}}</th>
   </tr></thead>
   <tbody><tr v-for="v in filtered" :key="v.id">
    <td><input type="checkbox" v-model="selected" :value="v.id" :aria-label="v.name"></td>
    <td><button class="blue" @click="apply(v)">{{v.name}}</button><small>{{v.creator}}</small></td>
    <td>{{v.visibility==='private'?t('个人','Personal'):t('团队','Team')}}</td>
    <td>{{scope[v.visibility]}}</td>
    <td>{{v.visibility==='all'?t('所有人','Everyone'):v.visibility==='private'?v.creator:v.shares.map(person).join(', ')||'—'}}</td>
    <td><button class="btn" @click="edit(v)">{{t('编辑','Edit')}}</button> <button class="btn" :disabled="busy" @click="save(v,true)">{{t('删除','Delete')}}</button></td>
   </tr></tbody></table>
  </div>
  <p v-if="!filtered.length">{{t('暂无匹配视图','No matching views')}}</p>
  <div class="shade modal" v-if="draft">
   <form class="sheet" role="dialog" aria-modal="true" @submit.prevent="save(draft)">
    <h3>{{draft.batch?t('批量设置权限','Batch permissions'):draft.id?t('编辑视图','Edit view'):t('新增视图','New view')}}</h3>
    <template v-if="!draft.batch">
     <label>{{t('视图名称','View name')}}<input class="field" v-model.trim="draft.name" required maxlength="36"></label>
     <label>{{t('关键词','Search term')}}<input class="field" v-model="draft.query" maxlength="160"></label>
     <label>{{t('接待成员','Agent')}}
      <select class="field" v-model="draft.member"><option value="">{{t('全部','All')}}</option><option v-for="p in people" :key="p.id" :value="p.id">{{p.name}}</option></select>
     </label>
     <label>{{t('客户标签','Contact tag')}}<input class="field" v-model.trim="draft.tag" maxlength="64"></label>
     <div class="bar">
      <label v-for="(text,key) in flags" :key="key"><input type="checkbox" :value="key" v-model="draft.flags">{{text}}</label>
      <label><input type="checkbox" v-model="draft.archived">{{t('归档','Archived')}}</label>
     </div>
    </template>
    <label>{{t('类型与可见范围','Type and visibility')}}
     <select class="field" v-model="draft.visibility" required>
      <option value="" disabled>{{t('选择权限','Choose visibility')}}</option>
      <option v-for="(label,key) of scope" :key="key" :value="key">{{key==='private'?t('个人','Personal'):t('团队','Team')}} · {{label}}</option>
     </select>
    </label>
    <div class="people" v-if="draft.visibility==='selected'">
     <label v-for="m in agents" :key="m.id"><input type="checkbox" :value="m.id" v-model="draft.shares">{{m.name}} · {{m.email}}</label>
     <p v-if="!agents.length">{{t('暂无可指定的其他成员','No other members yet')}}</p>
    </div>
    <span class="muted">{{t('管理员可管理所有团队视图。每次最多选择 100 个视图。','Owners manage all team views. Select up to 100 views per batch.')}}</span>
    <p v-if="error" class="warn" role="alert">{{error}}</p>
    <div class="bar">
     <button type="button" class="btn" :disabled="busy" @click="draft=null;error=''">{{t('取消','Cancel')}}</button>
     <button class="btn primary" :disabled="busy||(draft.visibility==='selected'&&!draft.shares.length)">{{t('保存','Save')}}</button>
    </div>
   </form>
  </div>
 </template>
</section>
</template>
<style scoped>
.management{max-width:100%;min-width:0;font-size:14px}
.bar{display:flex;flex-wrap:wrap;align-items:center;gap:10px}
.scroll{overflow:auto;margin:16px 0}
table{width:100%;border-collapse:collapse;text-align:left;white-space:nowrap}
td,th{padding:10px;border-bottom:1px solid #e6ebf2}
th,.people{background:#f5f7fc}
small{color:#718097;display:block;margin-top:5px}
.sheet,.people{display:grid;gap:10px}
.sheet{max-width:94vw;overflow-wrap:anywhere}
.field{max-width:100%;min-width:0}
.sheet .field{width:100%;display:block;margin-top:4px}
.people{overflow:auto;max-height:150px;padding:12px}
.warn{color:#b53645}
</style>
