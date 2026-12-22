<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,t,projectApi,formatTime,toast,go} from './client.js'

const owner=computed(()=>state.project.role==='owner')
const rows=ref([]),query=ref(''),loading=ref(false),failed=ref(false)
const editor=ref(null),mode=ref(''),busy=ref(false),error=ref('')
const category=ref(''),page=ref(1)
const categories=computed(()=>({marketing:t('营销转化','Conversion'),promotion:t('活动促销','Promotion'),return:t('回访唤醒','Re-engagement'),notice:t('通知提醒','Notification')}))
const languages='zh-Hans zh-Hant en ja ko th vi id ms hi ar es pt fr de ru it af am az be bg bn bs ca cs cy da el et eu fa fi fil fo gl gu he hr hu hy is ka kk km kn lo lt lv mk ml mn mr mt ne nl no pa pl ps ro si sk sl sq sr sv sw ta te tr uk ur uz xh yue zh-CN zh-HK zh-TW zu'.split(' ')
const languageNames=computed(()=>new Intl.DisplayNames([t('zh-CN','en')],{type:'language'}))
const fallback=body=>body.replace(/\{\{\s*(nickname|remarkName)\s*\|\|\s*"([^"{}]+)"\s*\}\}/g,'$2')
function insert(field){
 const text=field==='nickname'?t('亲','Friend'):t('顾客','Customer')
 const value='{{'+field+' || "'+text+'"}}'
 if(editor.value.body.length+value.length<=4096)editor.value.body+=value
}
const filtered=computed(()=>rows.value.filter(row=>!category.value||row.category===category.value).filter(row=>[row.title,row.body,row.author].some(v=>v.toLowerCase().includes(query.value.trim().toLowerCase()))))
watch([category,query],()=>page.value=1)
watch(filtered,next=>page.value=Math.min(page.value,Math.max(1,Math.ceil(next.length/20))))
let request=0,active=true
function close(){editor.value=null;error.value='';mode.value=''}
async function refresh(){
 const seq=++request
 if(!owner.value){close();rows.value=[];return}
 loading.value=true
 try{
  const data=await projectApi('/broadcast-templates')
  if(seq===request){rows.value=data;failed.value=false}
 }catch{
  if(seq===request){failed.value=true;rows.value=[];close()}
 }finally{if(seq===request)loading.value=false}
}
function open(action,row){
 mode.value=action
 error.value=''
 const fresh=action==='new'||action==='copy'
 editor.value={
  id:fresh?'':row.id,version:fresh?0:row.version,request_id:fresh?crypto.randomUUID():undefined,
  category:row?.category||category.value||'marketing',language:row?.language||t('zh-Hans','en'),disabled:row?.disabled||false,
  title:action==='copy'?row.title.slice(0,110)+t(' 副本',' copy'):row?.title||'',body:row?.body||''
 }
}
async function save(){
 if(busy.value||!editor.value||mode.value==='preview')return
 const {id,...payload}=editor.value
 const deleting=mode.value==='delete'
 const path='/broadcast-templates'
 busy.value=true;error.value=''
 try{
  if(deleting)await projectApi(path+'/'+id+'?version='+payload.version,'DELETE')
  else await projectApi(path+(id?'/'+id:''),id?'PATCH':'POST',payload)
  if(!active)return
  toast(deleting?t('模板已删除','Template deleted'):t('模板已保存','Template saved'))
  close();query.value='';await refresh()
 }catch(e){
  error.value=e.status===409?t('模板重名或记录已变更，请修改名称或关闭后刷新。','Name in use or record changed. Rename or close and refresh.'):t('操作失败，请检查内容并重试。','Check the fields and try again.')
 }finally{busy.value=false}
}
watch([owner,()=>state.version],refresh,{immediate:true})
onBeforeUnmount(()=>{active=false;request++})
</script>
<template>
 <section class="templates">
  <header>
   <h2>{{t('群发模板','Broadcast templates')}}</h2>
   <button class="btn" @click="go('/marketing/broadcast')"><i class="ri-arrow-left-line"></i>{{t('返回消息群发','Back to broadcasts')}}</button>
  </header>
  <p v-if="!owner" class="notice">{{t('仅项目所有者可管理群发模板。','Only the project owner can manage broadcast templates.')}}</p>
  <template v-else>
   <div class="toolbar">
    <input type="search" v-model="query" class="field" :placeholder="t('搜索模板名称、内容或创建人','Search name, text or creator')">
    <button class="btn" @click="query=''">{{t('重置','Reset')}}</button>
   </div>
   <div class="actions">
    <button class="btn" :class="{primary:!category}" @click="category=''">{{t('全部','All')}}</button>
    <button class="btn" v-for="(name,key) in categories" :key="key" :class="{primary:category===key}" @click="category=key">{{name}} · {{rows.filter(r=>r.category===key).length}}</button>
   </div>
   <div class="actions">
    <button class="btn primary" @click="open('new')"><i class="ri-add-line"></i>{{t('新建模板','New template')}}</button>
    <button class="btn" @click="refresh"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
    <small>{{t('共','Total')}} {{filtered.length}}</small>
   </div>
   <p class="notice" role="status">{{failed?t('读取失败，请刷新。','Unable to load. Refresh to retry.'):t('在群发草稿中选择模板即可复制内容。修改模板不会更新已有草稿。','Select a template in a broadcast draft to copy its text. Existing drafts stay unchanged.')}}</p>
   <div class="box">
    <table>
     <thead><tr><th>{{t('名称','Name')}}</th><th>{{t('分类','Category')}}</th><th>{{t('语言','Language')}}</th><th>{{t('正文','Message')}}</th><th>{{t('被引用','Drafts')}}</th><th>{{t('状态','Status')}}</th><th>{{t('更新时间','Updated')}}</th><th>{{t('操作','Actions')}}</th></tr></thead>
     <tbody><tr v-for="row in filtered.slice((page-1)*20,page*20)" :key="row.id">
      <td :title="row.title">{{row.title}}</td><td>{{categories[row.category]}}</td><td>{{languageNames.of(row.language)}}</td>
      <td :title="row.body">{{row.body}}</td><td>{{row.references}}</td><td>{{row.disabled?t('停用','Disabled'):t('启用','Enabled')}}</td><td>{{formatTime(row.updated_at)}}</td>
      <td>
       <button class="link" @click="open('preview',row)">{{t('预览','Preview')}}</button>
       <button class="link" @click="open('edit',row)">{{t('编辑','Edit')}}</button>
       <button class="link" @click="open('copy',row)">{{t('复制','Duplicate')}}</button>
       <button class="link danger" @click="open('delete',row)">{{t('删除','Delete')}}</button>
      </td>
     </tr></tbody>
    </table>
    <div v-if="!filtered.length&&!failed" class="empty">{{loading?t('读取中…','Loading…'):query?t('没有匹配的模板','No matching templates'):t('暂无模板','No templates')}}</div>
   </div>
   <footer v-if="filtered.length>20">
    <button class="btn" :disabled="page===1" @click="page--">{{t('上一页','Previous')}}</button>{{page}} / {{Math.ceil(filtered.length/20)}}
    <button class="btn" :disabled="page*20>=filtered.length" @click="page++">{{t('下一页','Next')}}</button>
   </footer>
   <div v-if="editor" class="mask" @click.self="!busy&&close()" @keydown.esc="!busy&&close()">
    <form @submit.prevent="save" role="dialog" aria-modal="true" aria-labelledby="template-heading">
     <template v-if="mode==='delete'">
      <h3 id="template-heading">{{t('确认删除模板？','Delete template?')}}</h3>
      <p>{{editor.title}}</p>
      <small>{{t('删除后无法恢复。已有草稿将保留原内容。','This cannot be undone. Existing drafts keep their text.')}}</small>
     </template>
     <template v-else>
      <h3 id="template-heading">{{mode==='preview'?editor.title:mode==='copy'?t('复制模板','Duplicate template'):editor.id?t('编辑模板','Edit template'):t('新建模板','New template')}}</h3>
      <template v-if="mode!=='preview'">
       <label>{{t('模板名称','Template name')}}<input class="field" required maxlength="128" v-model.trim="editor.title"></label>
       <div class="hrow">
        <label class="grow">{{t('分类','Category')}}<select v-model="editor.category" class="field"><option v-for="(name,key) in categories" :key="key" :value="key">{{name}}</option></select></label>
        <label class="grow">{{t('语言','Language')}}<select v-model="editor.language" class="field"><option v-for="lang in languages" :key="lang" :value="lang">{{languageNames.of(lang)}}</option></select></label>
       </div>
       <label>{{t('文案正文','Message')}}<textarea class="field" required maxlength="4096" v-model="editor.body"></textarea></label>
       <div class="hrow"><span>{{t('插入变量','Insert variable')}}</span>
        <button class="link" type="button" @click="insert('nickname')">{{t('昵称','Nickname')}}</button>
        <button class="link" type="button" @click="insert('remarkName')">{{t('备注名','Alias')}}</button>
       </div>
       <small>{{t('变量必须带默认值，预览使用默认值。','Variables require a fallback, shown in the preview.')}}</small>
       <label><span><input type="checkbox" v-model="editor.disabled"> {{t('停用模板','Disable template')}}</span></label>
      </template>
      <small>{{t('消息预览','Message preview')}} · {{editor.body.length}} / 4096</small>
      <p class="notice sample">{{fallback(editor.body.trim())||t('请填写模板内容','Enter a message')}}</p>
     </template>
     <p v-if="error" class="danger" role="alert">{{error}}</p>
     <footer>
      <button type="button" class="btn" :disabled="busy" @click="close">{{mode==='preview'?t('关闭','Close'):t('取消','Cancel')}}</button>
      <button v-if="mode!=='preview'" class="btn primary" :class="{red:mode==='delete'}" :disabled="busy">{{mode==='delete'?t('确认删除','Delete'):t('保存模板','Save template')}}</button>
     </footer>
    </form>
   </div>
  </template>
 </section>
</template>
<style scoped>
.templates{height:100%;min-width:0;padding:24px;overflow:auto;background:#f8fafd;border-radius:14px;color:#1e293b;font-size:14px}
h2,h3{margin:0;font-size:18px}
header,.toolbar,.actions,footer{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
header{justify-content:space-between;margin-bottom:16px}
.toolbar,.box{background:white;border-radius:10px;border:1px solid #e7ebf2}
.toolbar{padding:14px 16px}.toolbar input{flex:1 1 200px;max-width:380px;min-width:0}
.actions{margin:14px 0}
small,.empty{color:#64748b;font-size:13px}
.actions small{margin-left:auto}
.notice{background:#eef5ff;color:#315d9a;font-size:13px;padding:10px 14px;border-radius:8px}
.sample{white-space:pre-wrap;max-height:30dvh;overflow:auto}
.box{overflow:auto}
table{width:100%;font-size:13px;text-align:left;border-collapse:collapse}
th,td{padding:14px 12px;white-space:nowrap;max-width:200px;text-overflow:ellipsis;overflow:hidden}
td:last-child{max-width:none}
th{color:#475569;background:#f6f8fb;font-weight:500}td{border-top:1px solid #eef1f6}
.link{background:none;border:0;padding:0 8px 0 0;font:inherit;cursor:pointer;color:#2563eb}
.danger{color:#c42645}
.empty{text-align:center;padding:35px}
.mask{position:fixed;inset:0;z-index:80;background:#0f172a59;display:grid;place-items:center;padding:14px}
form{min-width:0;width:min(490px,100%);max-height:92dvh;overflow:auto;padding:22px;background:white;border-radius:16px;overflow-wrap:anywhere}
label{display:grid;gap:6px;margin:14px 0 6px;font-size:13px;font-weight:500}
.field{min-width:0;font-weight:400}
textarea.field{height:108px;padding:10px;resize:vertical}
footer{justify-content:flex-end;margin-top:18px}
.btn.red{background:#c42645;border-color:#c42645}
@media(max-width:680px){.templates{padding:15px}.toolbar{padding:10px}}
</style>
