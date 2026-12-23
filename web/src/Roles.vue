<script setup>
import { computed,ref,watch } from 'vue'
import { projectApi,state,t,toast } from './client'
import ChatDialog from './ChatDialog.vue'

const owner=computed(()=>state.project?.role==='owner')
const roles=ref([]), members=ref([]), picks=ref({}), created=ref(null)
const panel=ref(null), search=ref(''), memberSearch=ref(''), busy=ref(false), error=ref('')
const titles=computed(()=>({
  view:t('角色详情','Role details'),add:t('添加角色','Add role'),edit:t('编辑角色','Edit role'),
  delete:t('删除角色','Delete role'),members:t('分配角色','Assign roles')
}))
const displayed=computed(()=>[
  {id:'owner',type:'system',name:t('项目管理员','Project owner'),created_at:created.value,
    description:t('管理项目、角色和成员，可导出客户资料和会话。','Manages the project, roles and members. Can export contacts and sessions.'),
    export_contacts:true,export_sessions:true},
  {id:'agent',type:'system',name:t('普通客服','Default agent'),created_at:created.value,
    description:t('接待已绑定渠道的客户，默认无导出权限。','Handles chats in assigned channels. No export access by default.'),
    export_contacts:false,export_sessions:false},
  ...roles.value
].filter(row=>row.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const filteredMembers=computed(()=>members.value.filter(m=>m.name.toLowerCase().includes(memberSearch.value.trim().toLowerCase())))
const assigned=computed(()=>members.value.filter(m=>(m.role_id||m.role)===panel.value?.id))
const roleFor=id=>roles.value.find(v=>v.id===id)
const typeLabel=row=>row.type==='system'?t('系统角色','System'):t('自定义角色','Custom')
const allowed=on=>on?t('允许','Allowed'):t('禁止','Denied')
const timestamp=computed(()=>new Intl.DateTimeFormat(t('zh-CN','en-GB'),{
  timeZone:state.project?.timezone||'UTC',year:'numeric',month:'2-digit',day:'2-digit',
  hour:'2-digit',minute:'2-digit',hourCycle:'h23'
}))
const when=iso=>iso?timestamp.value.format(new Date(iso)):'—'
const dirty=computed(()=>members.value.some(m=>picks.value[m.id]!==m.role_id))
function effective(member,key){
  return member.website_access && (member.role==='owner'||!!roleFor(member.role_id)?.[key])
}

let epoch=0, refreshPending=false
async function run(fn){
  if(!owner.value||busy.value)return
  const id=epoch
  error.value=''
  busy.value=true
  try{
    await fn(()=>id===epoch)
  }catch(e){
    if(id!==epoch)return
    error.value=e.message==='Already exists'?t('角色名称已存在。','Role name already exists.'):
      e.status===409?t('角色或分配已更改，请刷新后重试。','Role or assignment changed. Refresh and try again.'):
      e.status===400?t('请检查名称和描述，不能使用内置角色名称。','Check the name and description. Built-in role names are reserved.'):
      e.status===403?t('需要项目管理员权限。','Project owner access required.'):
      t('请求失败，请刷新重试。','Request failed. Refresh to try again.')
  }finally{if(id===epoch)busy.value=false}
}
async function load(valid,keepOthers=false){
  const result=await projectApi('/roles')
  if(!valid())return
  const chosen={}
  for(const m of result.members){
    const prev=members.value.find(x=>x.id===m.id)
    const pick=picks.value[m.id]
    chosen[m.id]=keepOthers && prev?.version===m.version && pick!==undefined &&
      (!pick||result.roles.some(r=>r.id===pick && r.version===roleFor(pick)?.version)) ? pick : m.role_id
  }
  refreshPending=false
  created.value=result.project_created_at
  roles.value=result.roles
  members.value=result.members
  picks.value=chosen
}
function reset(){
  epoch++
  busy.value=false
  panel.value=created.value=null
  error.value=search.value=memberSearch.value=''
  members.value=roles.value=[]
  picks.value={}
  run(load)
}
function open(mode,row){
  error.value=memberSearch.value=''
  panel.value={name:'',description:'',version:0,export_contacts:false,export_sessions:false,...row,mode}
}
function close(){
  if(busy.value)return
  if(dirty.value&&!confirm(t('放弃未保存的角色分配？','Discard unsaved assignments?')))return
  panel.value=null
  error.value=''
  if(dirty.value){
    picks.value=Object.fromEntries(members.value.map(m=>[m.id,m.role_id]))
  }
  if(refreshPending)run(load)
}
function save(){
  const {id,mode,name,description,version,export_contacts,export_sessions}=panel.value
  const deleting=mode==='delete'
  run(async valid=>{
    await projectApi('/roles'+(id?'/'+id:''),deleting?'DELETE':id?'PATCH':'POST',
      deleting?{version}:{name,description,version,export_contacts,export_sessions})
    if(!valid())return
    panel.value=null
    toast(t('项目角色已更新。','Project roles updated.'))
    await load(valid)
  })
}
function assign(member){
  const picked=picks.value[member.id]
  run(async valid=>{
    await projectApi('/roles/members/'+member.id,'PUT',{
      role_id:picked,role_version:roleFor(picked)?.version||0,version:member.version
    })
    if(!valid())return
    await load(valid,true)
    if(valid())toast(t('已保存该成员的角色。','Member role saved.'))
  })
}
watch([()=>state.project?.id,owner],reset,{immediate:true})
watch(()=>state.version,()=>{
  refreshPending=!!panel.value
  if(!refreshPending)run(load)
})
</script>
<template>
<section class="roles">
  <p v-if="!owner" role="alert">{{t('仅项目管理员可以管理角色。','Only project owners can manage roles.')}}</p>
  <template v-else>
    <div class="hrow tools">
      <label class="search"><i class="ri-search-line"></i><input class="field" type="search" v-model="search" :placeholder="t('请输入名称搜索','Search by name')" :aria-label="t('角色名称','Role name')"></label>
      <button class="btn refresh" :disabled="busy" :aria-label="t('刷新','Refresh')" @click="run(load)"><i class="ri-refresh-line"></i></button>
      <button class="btn" :disabled="busy" @click="open('members')">{{titles.members}}</button>
      <button class="btn primary" :disabled="busy" @click="open('add')"><i class="ri-add-line"></i>{{titles.add}}</button>
    </div>
    <p v-if="error&&!panel" role="alert">{{error}}</p>
    <div class="scroll">
      <table :aria-label="t('角色管理','Role management')">
        <thead><tr>
          <th>{{t('角色名称','Role name')}}</th><th>{{t('角色类型','Role type')}}</th>
          <th>{{t('角色描述','Description')}}</th><th>{{t('创建时间','Created at')}}</th><th>{{t('操作','Actions')}}</th>
        </tr></thead>
        <tbody>
          <tr v-for="row in displayed" :key="row.id">
            <td>{{row.name}}</td>
            <td :data-label="t('角色类型','Role type')">{{typeLabel(row)}}</td>
            <td :data-label="t('角色描述','Description')"><span class="description" :title="row.description">{{row.description||'—'}}</span></td>
            <td :data-label="t('创建时间','Created at')">{{when(row.created_at)}}</td>
            <td><button class="blue" :disabled="busy" @click="open('view',row)">{{t('查看','View')}}</button></td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="!displayed.length&&!busy" class="empty">{{t('暂无匹配角色','No matching roles')}}</p>

    <ChatDialog v-if="panel" :title="titles[panel.mode]" @dismiss="close">
      <p v-if="error" role="alert">{{error}}</p>
      <div v-if="panel.mode==='members'" class="stack">
        <input type="search" class="field" v-model="memberSearch" :placeholder="t('搜索成员','Search members')" :aria-label="t('搜索成员','Search members')">
        <p class="muted">{{t('每位客服可分配一个角色。下方显示当前权限，未绑定网站渠道时无法导出。','Choose one role per agent. Current permissions are shown below. Exports require website access.')}}</p>
        <div v-for="member in filteredMembers" :key="member.id" class="person">
          <div><strong>{{member.name}}</strong> · {{member.website_access?t('已绑定网站渠道','Website access'):t('未绑定网站渠道','No website access')}}</div>
          <p class="muted">{{t('客户导出','Contacts')}} · {{allowed(effective(member,'export_contacts'))}}　{{t('会话导出','Sessions')}} · {{allowed(effective(member,'export_sessions'))}}</p>
          <span v-if="member.role==='owner'">{{t('项目管理员','Project owner')}}</span>
          <div v-else class="hrow">
            <select class="field grow" :aria-label="member.name" :disabled="busy" v-model="picks[member.id]">
              <option value="">{{t('普通客服','Default agent')}}</option>
              <option v-for="row in roles" :key="row.id" :value="row.id">{{row.name}}</option>
            </select>
            <button class="btn" :disabled="busy||member.role_id===picks[member.id]" @click="assign(member)">{{t('保存','Save')}}</button>
          </div>
        </div>
        <p v-if="!filteredMembers.length">{{t('没有匹配的成员','No matching members')}}</p>
        <p v-if="dirty" role="status">{{t('请逐行保存修改。','Save each changed row.')}}</p>
        <footer><button class="btn" :disabled="busy" @click="close">{{t('关闭','Close')}}</button></footer>
      </div>
      <div v-else-if="panel.mode==='view'" class="stack">
        <dl>
          <dt>{{t('角色名称','Role name')}}</dt><dd>{{panel.name}}</dd>
          <dt>{{t('角色类型','Role type')}}</dt><dd>{{typeLabel(panel)}}</dd>
          <dt>{{t('角色描述','Description')}}</dt><dd>{{panel.description||'—'}}</dd>
          <dt>{{t('创建时间','Created at')}}</dt><dd>{{when(panel.created_at)}}</dd>
          <dt>{{t('客户导出','Contacts export')}}</dt><dd>{{allowed(panel.export_contacts)}}</dd>
          <dt>{{t('会话导出','Sessions export')}}</dt><dd>{{allowed(panel.export_sessions)}}</dd>
          <dt>{{t('成员','Members')}} ({{assigned.length}})</dt><dd>{{assigned.map(m=>m.name).join(t('、',', '))||'—'}}</dd>
        </dl>
        <footer>
          <button v-if="panel.type==='custom'" class="danger" @click="panel.mode='delete'">{{t('删除','Delete')}}</button>
          <button class="btn" @click="open('members')">{{titles.members}}</button>
          <button v-if="panel.type==='custom'" class="btn primary" @click="panel.mode='edit'">{{t('编辑','Edit')}}</button>
        </footer>
      </div>
      <form v-else class="stack" @submit.prevent="save">
        <template v-if="panel.mode==='delete'">
          <strong>{{panel.name}}</strong>
          <p>{{t('将清除 '+assigned.length+' 名成员的角色并撤销相关导出权限。','This removes the role and its export rights from '+assigned.length+' members.')}}</p>
        </template>
        <template v-else>
          <label>{{t('角色名称','Role name')}}<input v-model.trim="panel.name" class="field wide" maxlength="64" required :disabled="busy"></label>
          <label>{{t('角色描述','Description')}}<textarea v-model="panel.description" class="field wide" maxlength="256" rows="3" :disabled="busy"></textarea></label>
          <label><input type="checkbox" v-model="panel.export_contacts" :disabled="busy">{{t('导出客户资料（含邮箱、标签和客户备注）','Export contacts including email, tags and notes')}}</label>
          <label><input type="checkbox" v-model="panel.export_sessions" :disabled="busy">{{t('导出会话公开消息（不含内部备注）','Export public messages without internal notes')}}</label>
          <p class="muted">{{t('角色仅控制导出，不改变渠道绑定或管理员身份。','Roles control exports only. They do not change channel access or grant ownership.')}}</p>
          <p v-if="panel.id">{{t('保存后立即影响 '+assigned.length+' 名成员。','Changes immediately affect '+assigned.length+' members.')}}</p>
        </template>
        <footer>
          <button class="btn" type="button" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
          <button class="btn primary" :disabled="busy||!panel.name.trim()">{{panel.mode==='delete'?t('确认删除','Confirm deletion'):t('保存角色','Save role')}}</button>
        </footer>
      </form>
    </ChatDialog>
  </template>
</section>
</template>
<style scoped>
.roles{min-width:0;color:#2e3b4e;font-size:14px;overflow-wrap:anywhere}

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
th:first-child{width:22%}
th:nth-child(2){width:17%}
th:nth-child(4){width:192px}
th:last-child{width:96px}
.description{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.person{display:grid;grid-template-columns:1fr;gap:6px;border-top:1px solid #e7edf4;padding-top:12px}
.person select{width:0}
.wide{display:block;margin-top:6px;resize:vertical}
@media(max-width:700px){
 thead{display:none}
 td:first-child{font-weight:600;padding-right:68px}
 td:last-child{position:absolute;top:12px;right:0}
}
</style>
