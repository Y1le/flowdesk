<script setup>
import {computed,ref,watch,onMounted} from 'vue'
import {state,t,projectApi,toast} from './client'

const owner=computed(()=>state.project?.role==='owner')
const snapshot=ref(null),members=ref([]),query=ref(''),busy=ref(false),error=ref('')
const filtered=computed(()=>{
 const q=query.value.trim().toLowerCase()
 return members.value.filter(m=>(m.name+' '+m.email).toLowerCase().includes(q))
})
const selected=computed(()=>members.value.filter(m=>m.bound))
const ready=computed(()=>selected.value.filter(m=>m.receiving && m.available))
const changes=computed(()=>members.value.filter((m,i)=>{
 const before=snapshot.value.members[i]
 return m.bound!==before.bound || m.receiving!==before.receiving
}))
let serial=0
function load(data){
 snapshot.value=data
 members.value=data.members.map(m=>({...m}))
}
function bind(m,value){
 m.bound=value
 if(!value)m.receiving=false
}
async function update(mode){
 if(!owner.value||busy.value)return
 if(mode==='save' && changes.value.some(m=>!m.bound) &&
  !confirm(t('解除绑定将撤销该客服的网站会话访问权限，当前接待中的会话将回到未分配。确定继续？',
   'Unbinding removes website chat access and returns the affected open conversations to the queue. Continue?')))return
 const seq=++serial
 busy.value=true
 error.value=''
 try{
  if(mode==='distribute'){
   const r=await projectApi('/bindings/distribute','POST',{version:snapshot.value.version})
   if(seq!==serial)return
   toast(t('已分配 '+r.assigned+' 个会话','Assigned conversations: '+r.assigned))
  }
  const data=mode==='save'
   ?await projectApi('/bindings','PUT',{version:snapshot.value.version,bindings:selected.value.map(m=>({user_id:m.id,receiving:m.receiving}))})
   :await projectApi('/bindings')
  if(seq!==serial)return
  load(data)
  if(mode==='save')toast(t('网站渠道绑定已更新','Website bindings updated'))
 }catch(e){
  if(seq!==serial)return
  error.value=e.status===409
   ?t('成员或绑定已有更改，请刷新后重新选择。','The member list or bindings changed. Refresh and select again.')
   :t('操作未完成，请刷新后检查。','Could not complete the request. Refresh to check the current state.')
 }finally{
  if(seq===serial)busy.value=false
 }
}
function refresh(){
 if(changes.value.length && !confirm(t('放弃尚未保存的修改？','Discard unsaved changes?')))return
 update('load')
}
onMounted(()=>watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{
 serial++
 query.value='';members.value=[];snapshot.value=null;error.value='';busy.value=false
 update('load')
},{immediate:true}))
</script>

<template>
<section class="card grants">
 <h2>{{t('绑定客服','Bind agents')}}</h2>
 <p v-if="!owner">{{t('仅项目管理员可以修改渠道绑定。','Only the project owner can manage channel access.')}}</p>
 <template v-else>
  <div class="bar">
   <strong>{{t('网站客服','Website chat')}}</strong>
   <span v-if="snapshot" class="muted">{{snapshot.widget_enabled?t('插件已启用','Widget enabled'):t('插件已停用','Widget disabled')}}</span>
   <button class="btn end" :disabled="busy" @click="refresh">{{t('刷新','Refresh')}}</button>
  </div>
  <p class="muted">{{t('绑定后可查看网站渠道内全部会话，管理员始终可见。另选自动接待后，系统会将新来信轮流分给在线、空闲且符合排班要求的客服。','Bound agents can see every website conversation. The owner always has access. Enable automatic routing to rotate new requests among online, available agents who meet roster rules.')}}</p>
  <p v-if="error" role="alert" class="issue">{{error}}</p>
  <p v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
  <template v-if="snapshot">
   <div class="bar queue">
    <div><strong>{{t('未分配','Unassigned')}} · {{snapshot.queued}}</strong>
     <small>{{t('无人可接待时保留在此队列。每次按等待顺序最多分配 100 个。','Requests stay here until someone is available. Assign up to 100 at a time, oldest first.')}}</small>
    </div>
    <button class="btn end" :disabled="busy||!snapshot.queued||!!changes.length" @click="update('distribute')">{{t('分配等待会话','Route queued chats')}}</button>
   </div>
   <div class="bar">
    <input type="search" class="field" v-model="query" :placeholder="t('搜索客服或邮箱','Search name or email')" :aria-label="t('搜索客服或邮箱','Search name or email')">
    <span class="muted">{{t('已选','Selected')}} {{selected.length}} / {{members.length}} · {{t('可自动接待','Ready for routing')}} {{ready.length}}</span>
   </div>
   <div v-if="filtered.length" class="scroll">
    <table>
     <thead><tr>
      <th>{{t('客服','Agent')}}</th>
      <th>{{t('状态','Availability')}}</th>
      <th>{{t('接待中','Open')}}</th>
      <th><label><input type="checkbox" :checked="filtered.every(m=>m.bound)" :indeterminate.prop="filtered.some(m=>m.bound)&&filtered.some(m=>!m.bound)" :disabled="busy" @change="filtered.forEach(m=>bind(m,$event.target.checked))">{{t('绑定所列','Bind listed')}}</label></th>
      <th>{{t('自动接待','Auto-route')}}</th>
     </tr></thead>
     <tbody>
      <tr v-for="m in filtered" :key="m.id">
       <td>{{m.name}}<small>{{m.email}}</small></td>
       <td :class="{ready:m.available}">{{m.available?t('空闲','Available'):t('不可接待','Unavailable')}}</td>
       <td>{{m.open}}</td>
       <td><input type="checkbox" :aria-label="t('绑定 ','Bind ')+m.email" :checked="m.bound" :disabled="busy" @change="bind(m,$event.target.checked)"></td>
       <td><input type="checkbox" :aria-label="t('自动接待 ','Auto-route ')+m.email" v-model="m.receiving" :disabled="busy||!m.bound"></td>
      </tr>
     </tbody>
    </table>
   </div>
   <p class="muted" v-else>{{members.length?t('无匹配客服','No matching agents'):t('请先邀请项目客服。','Invite agents to the project first.')}}</p>
   <div class="bar">
    <span class="muted" v-if="changes.length">{{t('有未保存的修改','Unsaved changes')}} · {{changes.length}}</span>
    <button class="btn end" :disabled="busy||!changes.length" @click="load(snapshot)">{{t('还原','Reset')}}</button>
    <button class="btn primary" :disabled="busy||!changes.length" @click="update('save')">{{t('保存绑定','Save bindings')}}</button>
   </div>
  </template>
 </template>
</section>
</template>

<style scoped>
.grants{min-width:0;max-width:100%;overflow-wrap:anywhere}.bar{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin:16px 0}.end{margin-left:auto}.queue{padding:14px;background:#f4f7fc;border-radius:9px}.queue>div{flex:1 1 240px}.field{max-width:100%;width:260px}.scroll{max-width:100%;overflow-x:auto}.grants table{width:100%;border-collapse:collapse}.grants th,.grants td{padding:12px 10px;white-space:nowrap;text-align:left;border-bottom:1px solid #e8edf2}.grants th{color:#56657b;font-size:13px}.grants td:first-child{min-width:150px;max-width:300px;white-space:normal}.grants small{display:block;margin-top:5px;color:#66778d;line-height:1.5}.grants input[type=checkbox]{width:16px;height:16px;vertical-align:middle;margin:0 6px 0 0;accent-color:#3167d5}.issue{color:#b33338}.ready{color:#097259}
@media(max-width:650px){.grants{padding:12px}.field{width:100%}.bar{gap:9px}.grants th,.grants td{padding:10px 7px}.queue .end{width:100%}}
</style>
