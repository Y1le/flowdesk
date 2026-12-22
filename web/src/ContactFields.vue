<script setup>
import {ref,watch,onUnmounted} from 'vue'
import {state,projectApi,t} from './client'
const props=defineProps({contactId:{type:String,required:true}})
const fields=ref([]),editing=ref(null),value=ref(null),error=ref(''),busy=ref(false)
const path=()=>'/contacts/'+encodeURIComponent(props.contactId)+'/fields'
let generation=0
async function load(){
 const n=++generation
 if(!props.contactId||!state.project)return
 try{
 const data=await projectApi(path())
 if(n!==generation)return
 fields.value=data
 if(editing.value&&!data.some(x=>x.key===editing.value.key&&x.agent_edit))editing.value=null
 }catch(e){
 if(n!==generation)return
 fields.value=[]
 editing.value=null
 error.value=t('客户字段读取失败','Cannot load fields')
 }
}
watch(()=>[state.project?.id,props.contactId].join('/'),()=>{
 fields.value=[];editing.value=null;error.value=''
 load()
},{immediate:true})
watch(()=>state.version,()=>{if(!busy.value)load()})
onUnmounted(()=>generation++)
function start(x){
 editing.value=x
 error.value=''
 value.value=Array.isArray(x.value)?[...x.value]:x.value??(x.kind==='multi'?[]:x.kind==='boolean'?false:'')
}
function show(v){
 if(v===null||v===''||(Array.isArray(v)&&!v.length))return '—'
 if(typeof v==='boolean')return v?t('是','Yes'):t('否','No')
 return Array.isArray(v)?v.join(', '):String(v)
}
async function save(clear=false){
 if(busy.value)return
 const {key,revision,version}=editing.value
 busy.value=true
 error.value=''
 try{
 await projectApi(path(),'PATCH',{key,version,revision,value:clear?null:value.value})
 editing.value=null
 await load()
 }catch(e){
 if(e.status===409||e.status===403){
  editing.value=null
  await load()
  error.value=t('字段或权限已变更，请核对后重试。','Field or permission changed. Review and retry.')
 }else error.value=t('请检查字段值','Check the field value')
 }finally{busy.value=false}
}
</script>
<template>
<section v-if="fields.length||error" class="profile-fields">
 <b>{{t('自定义字段','Custom fields')}}</b>
 <p v-if="error" role="alert">{{error}}</p>
 <div v-for="x of fields" :key="x.key" class="entry">
  <div class="caption">
   <span>{{x.name}}</span>
   <button v-if="x.agent_edit&&editing?.key!==x.key" class="blue plain" :disabled="busy" @click="start(x)">{{t('编辑','Edit')}}</button>
  </div>
  <form v-if="editing?.key===x.key" @submit.prevent="save()">
   <select v-if="x.kind==='boolean'" class="field" v-model="value" :aria-label="x.name">
    <option :value="true">{{t('是','Yes')}}</option>
    <option :value="false">{{t('否','No')}}</option>
   </select>
   <select v-else-if="x.kind==='select'" class="field" v-model="value" required :aria-label="x.name">
    <option value="" disabled>{{t('请选择','Select')}}</option>
    <option v-for="opt of x.options" :key="opt" :value="opt">{{opt}}</option>
   </select>
   <div v-else-if="x.kind==='multi'" class="choices"><label v-for="opt of x.options" :key="opt"><input type="checkbox" v-model="value" :value="opt"> {{opt}}</label></div>
   <input v-else-if="x.kind==='number'" class="field" type="number" step="any" required v-model.number="value" :aria-label="x.name">
   <input v-else-if="x.kind==='date'" class="field" type="date" required v-model="value" :aria-label="x.name">
   <textarea v-else class="field" v-model="value" maxlength="2000" rows="3" :aria-label="x.name"></textarea>
   <div class="caption">
    <button class="plain" type="button" :disabled="busy" @click="editing=null">{{t('取消','Cancel')}}</button>
    <button class="plain" type="button" :disabled="busy" @click="save(true)">{{t('清空','Clear')}}</button>
    <button class="plain blue" :disabled="busy">{{t('保存','Save')}}</button>
   </div>
  </form>
  <div class="value" v-else>{{show(x.value)}}</div>
 </div>
</section>
</template>
<style scoped>
.profile-fields{padding:16px 0;font-size:13px}
.entry{padding-top:12px}
.caption{display:flex;gap:6px;justify-content:space-between;align-items:center;color:#64748b;font-size:12px}
.value{white-space:pre-wrap;line-height:1.5;margin-top:4px}
.profile-fields .field{width:100%;max-width:100%;margin:5px 0}
.choices{display:grid;gap:5px;max-height:180px;overflow:auto}
[role=alert]{color:#bb3030}
</style>
