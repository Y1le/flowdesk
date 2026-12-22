<script setup>
import {computed,ref,watch,onUnmounted} from 'vue'
import {state,t,projectApi,formatTime} from './client'
const props=defineProps({contactId:{type:String,required:true}})
const emit=defineEmits(['changed'])
const data=ref(null),open=ref(false),draft=ref(null),busy=ref(false),error=ref('')
const current=computed(()=>data.value?.contacts[0])
const stage=computed(()=>data.value?.stages.find(x=>x.id===current.value.stage_id))
const title=x=>x?t(x.name,x.name_en||x.name):t('未设置','Unassigned')
let seq=0
async function load(page=1){
 const n=++seq
 if(!props.contactId||!state.project)return
 try{
 const out=await projectApi('/lifecycle?contact='+encodeURIComponent(props.contactId)+'&page='+page)
 if(seq===n)data.value=out
 }catch(e){
 if(seq===n){error.value=t('无法读取阶段记录','Cannot load stage history');data.value=null;draft.value=null}
 }
}
function change(){
 error.value=''
 draft.value={id:current.value.id,version:current.value.version,next:current.value.stage_id,choices:data.value.stages.filter(x=>x.enabled)}
}
async function save(){
 if(busy.value)return
 busy.value=true
 const d=draft.value
 try{
 await projectApi('/lifecycle/assign','PUT',{contacts:[{id:d.id,version:d.version}],stage_id:d.next,stage_version:d.choices.find(x=>x.id===d.next)?.version||0})
 draft.value=null
 emit('changed')
 await load()
 }catch(e){
 error.value=e.status===409?t('客户阶段已更新，请核对后重新选择。','Stage changed. Review the latest value and select again.'):t('无法保存阶段','Cannot save stage')
 draft.value=null
 await load()
 }finally{busy.value=false}
}
watch(()=>[state.project?.id,props.contactId].join('/'),()=>{data.value=null;draft.value=null;error.value='';open.value=false;load()},{immediate:true})
watch(()=>state.version,()=>{if(!busy.value)load(data.value?.page)})
onUnmounted(()=>seq++)
</script>
<template>
<section class="contact-stage">
 <strong>{{t('客户生命周期','Lifecycle')}}</strong>
 <p v-if="error" role="alert">{{error}}</p>
 <template v-if="current">
  <div class="current" :style="{borderColor:stage?.color||'#abb6cc'}">{{title(stage)}} {{stage&&!stage.enabled?t('（已停用）',' (disabled)'):''}}</div>
  <div v-if="draft&&data.enabled">
   <select class="field" v-model="draft.next" :aria-label="t('目标阶段','Target stage')">
    <option value="">{{title(null)}}</option>
    <option v-for="s in draft.choices" :key="s.id" :value="s.id">{{title(s)}}</option>
   </select>
   <div class="row">
    <button class="plain" :disabled="busy" @click="draft=null">{{t('取消','Cancel')}}</button>
    <button class="plain blue" :disabled="busy||draft.next===current.stage_id" @click="save">{{t('保存','Save')}}</button>
   </div>
  </div>
  <div class="row" v-else>
   <button v-if="data.enabled" class="plain blue" @click="change">{{t('修改阶段','Change')}}</button>
   <small v-else>{{t('项目未启用','Disabled for project')}}</small>
   <button class="plain" @click="open=!open">{{t('变更记录','History')}} ({{data.history_total}})</button>
  </div>
  <div v-if="open" class="timeline">
   <p v-if="!data.history.length">{{t('暂无变更记录','No changes yet')}}</p>
   <div v-for="h in data.history" :key="h.version" class="event">
    {{title(h.previous_stage)}} → {{title(h.next_stage)}}
    <small>{{formatTime(h.created_at)}} · {{h.actor_name||h.model}} · {{h.source==='manual'?t('人工','Manual'):h.credits+t(' 积分',' credits')}}</small>
   </div>
   <div class="row" v-if="data.history_total>data.page_size">
    <button class="plain" :disabled="data.page===1" @click="load(data.page-1)">{{t('上一页','Previous')}}</button>
    <button class="plain" :disabled="data.page*data.page_size>=data.history_total" @click="load(data.page+1)">{{t('下一页','Next')}}</button>
   </div>
  </div>
 </template>
</section>
</template>
<style scoped>
.contact-stage{margin:16px 0;font-size:13px;overflow-wrap:anywhere}
.row{display:flex;justify-content:space-between;flex-wrap:wrap;margin:8px 0}
.current{border-left:4px solid;background:#f5f7fc;padding:8px;margin-top:8px}
.field{width:100%;margin-top:6px}
.timeline{max-height:280px;overflow:auto}
.event{border-bottom:1px solid #eef1f7;padding:8px 0}
small{display:block;color:#6b7890;margin-top:5px}
[role=alert]{color:#b43d4e}
</style>
