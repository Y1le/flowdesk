<script setup>
import {ref,computed,watch} from 'vue'
import {state,t,projectApi,toast} from './client'
const owner=computed(()=>state.project?.role==='owner')
const rows=ref([]),edit=ref(null),options=ref(''),busy=ref(false),error=ref('')
const visible=computed(()=>rows.value.filter(x=>x.visible).length)
const kinds=computed(()=>({text:t('文本','Text'),number:t('数字','Number'),date:t('日期','Date'),boolean:t('是非','Boolean'),select:t('单选','Single choice'),multi:t('多选','Multiple choice')}))
const flags=computed(()=>({visible:t('资料栏显示','Show in profile'),agent_edit:t('客服编辑','Agent edit'),sdk_write:t('SDK 写入','SDK write')}))
let seq=0
async function load(){
 const n=++seq
 if(!owner.value)return
 try{
 const data=await projectApi('/customer-fields')
 if(n===seq)rows.value=data
 }catch(e){if(n===seq)error.value=t('无法读取字段','Unable to load fields')}
}
watch(()=>[state.project?.id,state.project?.role].join('/'),()=>{seq++;rows.value=[];edit.value=null;error.value='';load()},{immediate:true})
function open(x){
 error.value=''
 options.value=x?.options.join('\n')||''
 edit.value=x?{...x}:{key:'',name:'',kind:'text',visible:visible.value<50,agent_edit:false,sdk_write:false,sort:rows.value.length}
}
async function save(x,remove=false){
 if(busy.value)return
 if(remove&&!confirm(t('确认永久删除字段及全部已存值？','Permanently delete this field and all saved values?')+' '+x.name+' ('+x.used+')'))return
 const {key,name,kind,visible,agent_edit,sdk_write,sort,version}=x
 const values=['select','multi'].includes(kind)?options.value.split('\n').map(x=>x.trim()).filter(Boolean):[]
 busy.value=true
 error.value=''
 try{
 await projectApi('/customer-fields'+(version?'/'+key:'')+(remove?'?version='+version:''),remove?'DELETE':version?'PATCH':'POST',remove?undefined:{key,name,kind,visible,agent_edit,sdk_write,sort,version,options:values})
 edit.value=null
 toast(t('已保存','Saved'))
 await load()
 }catch(e){
 const errors={'Already exists':'字段名称或标识重复','Visible field limit':'最多同时显示 50 个字段','Field changed':'配置已变更，请刷新后重试','Keep existing options':'已有选项需保留，只可追加或排序'}
 error.value=t(errors[e.message]||'请检查字段名称、标识与选项',e.message)
 }finally{busy.value=false}
}
</script>
<template>
<section class="card field-settings">
 <div class="line">
  <h2 class="grow">{{t('客户字段','Customer fields')}}</h2>
  <template v-if="owner">
   <span>{{t('已显示','Visible')}} {{visible}} / 50</span>
   <button class="btn" @click="load">{{t('刷新','Refresh')}}</button>
   <button class="btn primary" @click="open()">+ {{t('新增字段','Add field')}}</button>
  </template>
 </div>
 <p v-if="!owner">{{t('仅项目所有者可管理字段','Only owners can manage fields')}}</p>
 <template v-else>
  <p class="muted">{{t('隐藏后，客服不能查看或编辑。SDK 写入单独授权，访客只能修改自己的数据。','Hidden fields cannot be viewed or edited by agents. SDK access is independent and limited to the visitor’s own data.')}}</p>
  <p v-if="error&&!edit" class="warn" role="alert">{{error}}</p>
  <div class="scroll">
   <table>
    <thead><tr>
     <th>{{t('顺序','Order')}}</th><th>{{t('字段名称 / 标识','Name / Key')}}</th><th>{{t('类型','Type')}}</th>
     <th v-for="(label,k) in flags" :key="k">{{label}}</th><th>{{t('已填数','Values')}}</th><th>{{t('操作','Actions')}}</th>
    </tr></thead>
    <tbody><tr v-for="x in rows" :key="x.key">
     <td>{{x.sort}}</td><td>{{x.name}}<small>{{x.key}}</small></td><td>{{kinds[x.kind]}}</td>
     <td v-for="(label,k) in flags" :key="k">{{x[k]?t('是','Yes'):t('否','No')}}</td><td>{{x.used}}</td>
     <td><button class="btn" @click="open(x)">{{t('编辑','Edit')}}</button> <button class="btn" @click="save(x,true)">{{t('删除','Delete')}}</button></td>
    </tr></tbody>
   </table>
  </div>
  <p v-if="!rows.length&&!error">{{t('暂无自定义字段','No custom fields yet')}}</p>
  <div class="shade modal" v-if="edit">
   <form class="sheet" role="dialog" aria-modal="true" @submit.prevent="save(edit)">
    <h3>{{edit.version?t('编辑字段','Edit field'):t('新增字段','Add field')}}</h3>
    <label>{{t('显示名称','Name')}}<input class="field" v-model.trim="edit.name" maxlength="64" required></label>
    <label>{{t('标识（小写字母开头）','Key (start with a lowercase letter)')}}<input class="field" v-model.trim="edit.key" :disabled="!!edit.version" pattern="[a-z][a-z0-9_]{0,47}" placeholder="order_level" required></label>
    <label>{{t('类型','Type')}}<select class="field" v-model="edit.kind" :disabled="!!edit.version"><option v-for="(label,k) in kinds" :key="k" :value="k">{{label}}</option></select></label>
    <label v-if="['select','multi'].includes(edit.kind)">{{t('每行一项，保留已有选项','One per line. Keep existing options.')}}<textarea class="field" rows="4" required v-model="options"></textarea></label>
    <label>{{t('排序','Order')}}<input class="field" type="number" step="1" v-model.number="edit.sort" required></label>
    <div class="line"><label v-for="(label,k) in flags" :key="k"><input type="checkbox" v-model="edit[k]"> {{label}}</label></div>
    <div class="warn" v-if="error" role="alert">{{error}}</div>
    <div class="line"><button class="btn" type="button" :disabled="busy" @click="edit=null;error=''">{{t('取消','Cancel')}}</button><button class="btn primary" :disabled="busy">{{t('保存','Save')}}</button></div>
   </form>
  </div>
 </template>
</section>
</template>
<style scoped>
.field-settings{max-width:100%;min-width:0;font-size:14px}
.line{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
h2{margin:0}
.scroll{overflow:auto}
table{width:100%;border-collapse:collapse;text-align:left;white-space:nowrap}
td,th{border-bottom:1px solid #e9edf3;padding:12px}
th{background:#f5f7fb}
small{display:block;color:#68788f;margin-top:3px}
.sheet{display:grid;gap:13px;max-width:94vw}
.sheet .field{display:block;margin-top:5px;width:100%}
.warn{color:#bc3535}
</style>
