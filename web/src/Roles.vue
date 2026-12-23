<script setup>
import { computed,ref,watch } from 'vue'
import { projectApi,state,t } from './client'

const owner=computed(()=>state.project?.role==='owner')
const roles=ref([]), members=ref([]), picks=ref({})
const draft=ref(null), deleting=ref(false), search=ref(''), busy=ref(false)
const error=ref(''), notice=ref('')
const filtered=computed(()=>members.value.filter(m=>m.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const roleFor=id=>roles.value.find(v=>v.id===id)
const assigned=id=>members.value.filter(m=>m.role_id===id).length
const dirty=computed(()=>members.value.some(m=>picks.value[m.id]!==m.role_id))
function effective(member,key){
  return member.website_access && (member.role==='owner'||!!roleFor(member.role_id)?.[key])
}

let epoch=0
async function run(fn){
  if(!owner.value||busy.value)return
  const id=epoch
  error.value=notice.value=''
  busy.value=true
  try{
    await fn(()=>id===epoch)
  }catch(e){
    if(id!==epoch)return
    error.value=e.message==='Already exists'?t('角色名称已存在。','Role name already exists.'):
      e.status===409?t('角色或分配已更改，请刷新后重试。','Role or assignment changed. Refresh and try again.'):
      e.status===400?t('请检查名称，不能使用内置角色名称。','Check the name. Built-in role names are reserved.'):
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
  roles.value=result.roles
  members.value=result.members
  picks.value=chosen
  draft.value=null
  deleting.value=false
}
function reset(){
  epoch++
  busy.value=deleting.value=false
  draft.value=null
  error.value=notice.value=search.value=''
  members.value=roles.value=[]
  picks.value={}
  run(load)
}
function edit(row,remove=false){
  error.value=notice.value=''
  deleting.value=remove
  draft.value=row?{...row}:{name:'',version:0,export_contacts:false,export_sessions:false}
}
function save(){
  const {id,...payload}=draft.value
  run(async valid=>{
    await projectApi('/roles'+(id?'/'+id:''),deleting.value?'DELETE':id?'PATCH':'POST',deleting.value?{version:payload.version}:payload)
    if(!valid())return
    await load(valid)
    if(valid())notice.value=t('项目角色已更新。','Project roles updated.')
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
    if(valid())notice.value=t('已保存该成员的角色。','Member role saved.')
  })
}
watch([()=>state.project?.id,owner],reset,{immediate:true})
watch(()=>state.version,()=>{
  if(!draft.value&&!dirty.value&&!busy.value)run(load)
})
</script>

<template>
  <section class="roles">
    <div class="card">
      <header class="hrow">
        <h3>{{t('角色权限','Roles and permissions')}}</h3>
        <button v-if="owner" class="btn" :disabled="busy" @click="reset">{{t('刷新','Refresh')}}</button>
        <button v-if="owner&&!draft" class="btn primary" :disabled="busy||dirty" @click="edit()"><i class="ri-add-line"></i>{{t('新增角色','New role')}}</button>
      </header>
      <p v-if="!owner" role="alert">{{t('仅项目管理员可以管理角色。','Only project owners can manage roles.')}}</p>
      <p v-if="error" role="alert">{{error}}</p>
      <p v-if="notice" role="status">{{notice}}</p>
      <template v-if="owner">
        <p>{{t('项目管理员拥有两项导出权限。普通客服默认不能导出。角色只控制导出，不改变渠道绑定或管理员身份。','Owners can export contacts and sessions. Agents have neither permission by default. Roles do not change channel access or grant ownership.')}}</p>
        <form v-if="draft" @submit.prevent="save">
          <template v-if="deleting">
            <h4>{{t('删除角色','Delete role')}} · {{draft.name}}</h4>
            <p>{{t('将清除 '+assigned(draft.id)+' 名成员的角色并撤销相关导出权限。','This removes the role and its export rights from '+assigned(draft.id)+' members.')}}</p>
          </template>
          <template v-else>
            <label class="name">{{t('角色名称','Role name')}}<input v-model="draft.name" class="field" maxlength="64" required :placeholder="t('例如，售后主管','For example, support lead')"></label>
            <label class="permission"><input type="checkbox" v-model="draft.export_contacts">{{t('导出客户资料（含邮箱、标签和客户备注）','Export contacts including email, tags and contact notes')}}</label>
            <label class="permission"><input type="checkbox" v-model="draft.export_sessions">{{t('导出会话公开消息（不含内部备注）','Export public session messages without internal notes')}}</label>
            <p v-if="draft.id">{{t('保存后立即影响 '+assigned(draft.id)+' 名成员。','Changes immediately affect '+assigned(draft.id)+' members.')}}</p>
          </template>
          <div class="hrow">
            <button class="btn" type="button" :disabled="busy" @click="draft=null;error=''">{{t('取消','Cancel')}}</button>
            <button class="btn primary" :disabled="busy||!draft.name.trim()">{{deleting?t('确认删除','Confirm deletion'):t('保存角色','Save role')}}</button>
          </div>
        </form>
        <template v-else>
          <p v-if="!busy&&!roles.length&&!error">{{t('尚未创建自定义角色。','No custom roles yet.')}}</p>
          <article v-for="row in roles" :key="row.id">
            <div>
              <strong>{{row.name}}</strong> · {{t(assigned(row.id)+' 人',assigned(row.id)+' members')}}
              <div class="hrow rights">
                <span :class="{on:row.export_contacts}">{{t('客户导出','Contacts')}} · {{row.export_contacts?t('允许','Allowed'):t('禁止','Denied')}}</span>
                <span :class="{on:row.export_sessions}">{{t('会话导出','Sessions')}} · {{row.export_sessions?t('允许','Allowed'):t('禁止','Denied')}}</span>
              </div>
            </div>
            <div class="hrow">
              <button class="btn" :disabled="busy||dirty" @click="edit(row)">{{t('编辑','Edit')}}</button>
              <button class="btn danger" :disabled="busy||dirty" @click="edit(row,true)">{{t('删除','Delete')}}</button>
            </div>
          </article>
        </template>
      </template>
    </div>
    <div class="card" v-if="owner&&!draft">
      <header class="hrow">
        <h3>{{t('成员角色','Member roles')}}</h3>
        <input type="search" class="field" v-model="search" :placeholder="t('搜索成员','Search members')">
      </header>
      <p>{{t('每名客服可选一个角色。下方显示已生效的权限，未绑定渠道时即使分配角色也无法导出。','Select one role per agent. The badges show current access. Channel access is required for either export.')}}</p>
      <p v-if="dirty" class="pending">{{t('请逐行保存角色分配，或刷新以取消更改。','Save changes per member or refresh to discard them.')}}</p>
      <article v-for="member in filtered" :key="member.id">
        <div>
          <strong>{{member.name}}</strong> · {{member.website_access?t('网站渠道可用','Website access'):t('未绑定网站渠道','No website access')}}
          <div class="hrow rights">
            <span :class="{on:effective(member,'export_contacts')}">{{t('客户导出','Contacts')}} · {{effective(member,'export_contacts')?t('允许','Allowed'):t('禁止','Denied')}}</span>
            <span :class="{on:effective(member,'export_sessions')}">{{t('会话导出','Sessions')}} · {{effective(member,'export_sessions')?t('允许','Allowed'):t('禁止','Denied')}}</span>
          </div>
        </div>
        <span v-if="member.role==='owner'">{{t('项目管理员','Project owner')}}</span>
        <div v-else class="hrow assign">
          <select class="field" :aria-label="member.name" :disabled="busy" v-model="picks[member.id]">
            <option value="">{{t('普通客服','Default agent')}}</option>
            <option v-for="row in roles" :key="row.id" :value="row.id">{{row.name}}</option>
          </select>
          <button class="btn" :disabled="busy||member.role_id===picks[member.id]" @click="assign(member)">{{t('保存','Save')}}</button>
        </div>
      </article>
      <p v-if="!busy&&!filtered.length">{{t('没有匹配的成员','No matching members')}}</p>
      <p role="status" v-if="busy">{{t('处理中…','Working…')}}</p>
    </div>
  </section>
</template>
<style scoped>
.roles { display:grid; gap:16px; font-size:14px; color:#35445b; overflow-wrap:anywhere }
.card { min-width:0 }
h3 { margin:0 auto 0 0 }
p { color:#5e6f85; line-height:1.6 }
article { display:flex; justify-content:space-between; align-items:center; flex-wrap:wrap; gap:12px; padding:15px 0; border-top:1px solid #e9edf4 }
article:last-of-type { padding-bottom:0 }
.rights { margin-top:8px; font-size:13px }
.rights span { padding:3px 8px; color:#657288; border-radius:6px; background:#f0f3f8 }
.rights .on { color:#12684a; background:#e6f8ef }
[role="alert"],.danger { color:#ac3024 }
[role="status"] { color:#12684a }
.pending { color:#945419 }
.name { display:grid; gap:8px; max-width:380px }
.permission { display:flex; align-items:baseline; gap:8px; margin:16px 0 }
.assign select { width:180px }
@media(max-width:660px){
 .card { padding:14px }
 article,.assign { width:100% }
 .assign select { flex:1; min-width:0 }
}
</style>
