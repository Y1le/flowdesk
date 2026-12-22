<script setup>
import {computed,ref,watch,onUnmounted} from 'vue'
import {state,t,projectApi,toast} from './client'
import ContactStage from './ContactStage.vue'
const props=defineProps({compact:Boolean})
const emit=defineEmits(['filter'])
const data=ref(null),busy=ref(false),loading=ref(false),error=ref('')
const filter=ref(''),query=ref(''),chosen=ref([]),target=ref(''),editing=ref(null),detail=ref(null)
const stages=computed(()=>data.value?.stages||[])
const enabled=computed(()=>stages.value.filter(x=>x.enabled))
const owner=computed(()=>state.project?.role==='owner')
const current=id=>stages.value.find(s=>s.id===id)
const title=s=>s?t(s.name,s.name_en||s.name):t('未设置','Unassigned')
let epoch=0
async function load(page=1){
 const n=++epoch
 if(!state.project)return
 loading.value=true
 if(props.compact)emit('filter',filter.value?new Set():null)
 try{
  const params=new URLSearchParams({stage:filter.value,page,q:query.value.trim(),compact:props.compact?'1':'0'})
  const out=await projectApi('/lifecycle?'+params)
  if(n!==epoch)return
  if(filter.value&&filter.value!=='none'&&!out.stages.some(x=>x.id===filter.value)){
   filter.value=''
   return load()
  }
  data.value=out
  chosen.value=[]
  target.value=''
  if(props.compact)emit('filter',filter.value?new Set(out.contact_ids):null)
 }catch(e){
  if(n!==epoch)return
  error.value=t('读取失败，请检查项目权限','Cannot load. Check project access.')
  data.value=null
 }finally{if(n===epoch)loading.value=false}
}
function reset(){
 filter.value=query.value=error.value=''
 data.value=editing.value=detail.value=null
 load()
}
function refresh(page=1){
 error.value=''
 load(page)
}
function edit(x){
 error.value=''
 editing.value=x?{...x}:{name:'',name_en:'',color:'#2563eb',sort:(stages.value.at(-1)?.sort||0)+1,enabled:true}
}
async function mutate(path,method,payload){
 if(busy.value||loading.value)return
 busy.value=true
 error.value=''
 try{
  await projectApi('/lifecycle'+path,method,payload)
  editing.value=null
  toast(t('已保存','Saved'))
  await load()
 }catch(e){
  const errors={'Lifecycle disabled':'项目的客户生命周期已关闭','Stage in use':'仍有客户使用，请先转移或停用阶段','Stage disabled':'此阶段已停用','Already exists':'阶段名称已存在','Invalid lifecycle stage':'请检查阶段名称、顺序和颜色'}
  if(e.status===409&&e.message!=='Already exists'){
   editing.value=null
   await load()
  }
  error.value=t(errors[e.message]||'操作失败，请核对最新数据后重试。',e.message)
 }finally{busy.value=false}
}
function save(x){
 const {id,name,name_en,color,enabled,version,sort}=x
 mutate(id?'/'+id:'',id?'PATCH':'POST',{name,name_en,color,enabled,version,sort})
}
function remove(s){
 if(confirm(t('确认删除阶段','Delete stage')+' “'+title(s)+'”?'))mutate('/'+s.id+'?version='+s.version,'DELETE')
}
function assign(){
 const contacts=data.value.contacts.filter(c=>chosen.value.includes(c.id)).map(({id,version})=>({id,version}))
 const s=current(target.value)
 if(!contacts.length||!target.value)return
 const msg=t('确认修改 '+contacts.length+' 位客户的阶段为 ','Change '+contacts.length+' contacts to ')+title(s)+'?'
 if(confirm(msg))mutate('/assign','PUT',{stage_id:s?.id||'',stage_version:s?.version||0,contacts})
}
watch(()=>[state.project?.id,state.project?.role].join('/'),reset,{immediate:true})
watch(()=>state.version,()=>{if(!busy.value&&!editing.value&&!chosen.value.length)load(data.value?.page)})
onUnmounted(()=>{epoch++;if(props.compact)emit('filter',null)})
</script>

<template>
 <template v-if="compact">
  <select class="field inline-filter" v-model="filter" :aria-label="t('生命周期','Lifecycle')" @change="refresh()">
   <option value="">{{t('全部阶段','All stages')}}</option>
   <option value="none">{{title(null)}}</option>
   <option v-for="s in stages" :key="s.id" :value="s.id">{{title(s)}} {{s.enabled?'':t('（停用）','(disabled)')}}</option>
  </select>
  <button v-if="error" class="plain" @click="refresh()">{{t('重新加载阶段','Reload stages')}}</button>
 </template>
 <section v-else class="lifecycle card">
  <div class="bar">
   <h2 class="grow">{{t('客户生命周期','Customer lifecycle')}}</h2>
   <label v-if="data"><input type="checkbox" :checked="data.enabled" :disabled="!owner||busy||loading" @change="$event.target.checked=data.enabled;mutate('','PATCH',{enabled:!data.enabled,version:data.version})"> {{t('开启客户生命周期','Enable lifecycle')}}</label>
   <button class="btn" :disabled="busy||loading" @click="refresh()">{{t('刷新','Refresh')}}</button>
  </div>
  <div class="bar ai">
   <label><input type="checkbox" disabled> {{t('AI 自动识别','Automatic AI recognition')}}</label>
   <span class="muted">{{t('暂不可用。识别模型与费用未确定，历史消息范围为 0 至 50 条。','Unavailable. Model and pricing are pending. History range is 0 to 50 messages.')}}</span>
  </div>
  <div class="bar">
   <strong class="grow">{{t('阶段管理','Manage stages')}}</strong>
   <button class="btn primary" v-if="owner" @click="edit()">+ {{t('新增阶段','Add stage')}}</button>
  </div>
  <p class="muted">{{t('停用阶段保留已有客户。关闭项目开关后，不能修改客户的阶段。','Disabling a stage preserves existing assignments. Turning off lifecycle blocks stage changes for customers.')}}</p>
  <p v-if="!stages.length&&!loading&&!error">{{t('暂未设置生命周期阶段','No stages yet')}}</p>
  <div class="scroll">
   <table>
    <thead><tr><th>{{t('排序','Order')}}</th><th>{{t('阶段名称','Stage name')}}</th><th>{{t('客户数','Customers')}}</th><th>{{t('启用','Enabled')}}</th><th v-if="owner">{{t('操作','Actions')}}</th></tr></thead>
    <tbody><tr v-for="s in stages" :key="s.id">
     <td>{{s.sort}}</td><td><span :style="{color:s.color}">●</span> {{title(s)}}</td>
     <td><button class="blue plain" @click="filter=s.id;query='';refresh()">{{s.assigned}}</button></td>
     <td><input type="checkbox" :checked="s.enabled" :aria-label="title(s)" :disabled="!owner||busy||loading" @change="$event.target.checked=s.enabled;save({...s,enabled:!s.enabled})"></td>
     <td v-if="owner"><div class="tools">
      <button class="blue plain" @click="edit(s)">{{t('编辑','Edit')}}</button>
      <button class="plain" :disabled="s.assigned>0||busy||loading" @click="remove(s)">{{t('删除','Delete')}}</button>
     </div></td>
    </tr></tbody>
   </table>
  </div>
  <form class="bar" @submit.prevent="refresh()">
   <input class="field grow" type="search" v-model="query" maxlength="100" :placeholder="t('客户姓名、邮箱或 ID','Name, email or ID')">
   <select class="field" v-model="filter" @change="refresh()" :aria-label="t('筛选阶段','Filter stage')">
    <option value="">{{t('全部阶段','All stages')}}</option>
    <option value="none">{{title(null)}}</option>
    <option v-for="s in stages" :key="s.id" :value="s.id">{{title(s)}} {{s.enabled?'':t('（停用）','(disabled)')}}</option>
   </select>
   <button class="btn">{{t('查询','Search')}}</button>
  </form>
  <p class="warn" role="alert" v-if="error&&!editing">{{error}}</p>
  <template v-if="data">
   <div class="bar">
    <span>{{t('已选','Selected')}} {{chosen.length}} / {{data.total}}</span>
    <select class="field" v-model="target" :aria-label="t('目标阶段','Target stage')">
     <option value="" disabled>{{t('修改为…','Change to…')}}</option>
     <option value="none">{{t('清空阶段','Clear stage')}}</option>
     <option v-for="s in enabled" :key="s.id" :value="s.id">{{title(s)}}</option>
    </select>
    <button class="btn primary" :disabled="!data.enabled||!target||!chosen.length||busy||loading" @click="assign">{{t('批量修改','Apply')}}</button>
   </div>
   <div class="scroll">
    <table>
     <thead><tr>
      <th><input type="checkbox" :checked="chosen.length>0&&chosen.length===data.contacts.length" :aria-label="t('选择本页','Select page')" @change="chosen=$event.target.checked?data.contacts.map(c=>c.id):[]"></th>
      <th>{{t('客户','Customer')}}</th><th>{{t('邮箱','Email')}}</th><th>{{t('当前阶段','Current stage')}}</th><th>{{t('操作','Actions')}}</th>
     </tr></thead>
     <tbody><tr v-for="c in data.contacts" :key="c.id">
      <td><input type="checkbox" v-model="chosen" :value="c.id" :aria-label="c.name"></td>
      <td>{{c.name}}<small :title="c.id">{{c.id.slice(0,10)}}</small></td><td>{{c.email||'—'}}</td>
      <td><span :style="{color:current(c.stage_id)?.color}">●</span> {{title(current(c.stage_id))}}</td>
      <td><button class="plain blue" @click="detail=c">{{t('修改与历史','Edit & history')}}</button></td>
     </tr></tbody>
    </table>
   </div>
   <p v-if="!data.total">{{t('没有匹配的客户','No matching customers')}}</p>
   <div class="bar" v-if="data.total>data.page_size">
    <button class="btn" :disabled="loading||data.page<=1" @click="refresh(data.page-1)">{{t('上一页','Previous')}}</button>
    {{data.page}} / {{Math.ceil(data.total/data.page_size)}}
    <button class="btn" :disabled="loading||data.page*data.page_size>=data.total" @click="refresh(data.page+1)">{{t('下一页','Next')}}</button>
   </div>
  </template>
  <div v-if="detail" class="shade modal">
   <div class="sheet" role="dialog" aria-modal="true">
    <h3>{{detail.name}}</h3>
    <ContactStage :contact-id="detail.id" @changed="refresh()"/>
    <button class="btn" @click="detail=null">{{t('关闭','Close')}}</button>
   </div>
  </div>
  <div v-if="editing" class="shade modal">
   <form class="sheet" role="dialog" aria-modal="true" @submit.prevent="save(editing)">
    <h3>{{editing.id?t('编辑阶段','Edit stage'):t('新增阶段','New stage')}}</h3>
    <label>{{t('名称','Name')}}<input class="field" required v-model.trim="editing.name" maxlength="64"></label>
    <label>{{t('英文名称（选填）','English name (optional)')}}<input class="field" v-model.trim="editing.name_en" maxlength="64"></label>
    <label>{{t('排序（数字小的在前）','Order (ascending)')}}<input class="field" type="number" step="1" min="-2147483648" max="2147483647" required v-model.number="editing.sort"></label>
    <div class="bar">
     <label>{{t('颜色','Color')}} <input type="color" v-model="editing.color"></label>
     <label><input type="checkbox" v-model="editing.enabled">{{t('启用','Enabled')}}</label>
    </div>
    <p class="warn" role="alert" v-if="error">{{error}}</p>
    <div class="bar"><button class="btn" type="button" :disabled="busy" @click="editing=null;error=''">{{t('取消','Cancel')}}</button><button class="btn primary" :disabled="busy||loading">{{t('保存','Save')}}</button></div>
   </form>
  </div>
 </section>
</template>
<style scoped>
.lifecycle{max-width:100%;min-width:0;font-size:14px}
.inline-filter{width:auto;max-width:min(185px,100%)}
.bar,.tools{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.bar{margin-bottom:16px}
.ai{background:#f5f7fb;padding:12px;border-radius:8px}
small{display:block;font-size:12px;color:#748197;margin-top:6px}
.tools{font-size:13px}
h2{margin:0}
.field{max-width:100%;min-width:0;width:auto}
.scroll{overflow:auto;margin-bottom:14px}
table{width:100%;border-collapse:collapse;text-align:left;white-space:nowrap}
td,th{border-bottom:1px solid #e8edf4;padding:10px}
th{background:#f5f7fb}
.sheet{max-width:94vw;overflow-wrap:anywhere}
.sheet .field{display:block;width:100%;margin:5px 0 12px}
.warn{color:#b33945}
</style>
