<script setup>
import {computed,ref,onMounted} from 'vue'
import {state,projectApi,t,formatTime,go,toast,loadMe} from './client'
import ChatDialog from './ChatDialog.vue'

const emit=defineEmits(['count'])
const api='/site-plugins'
const result=ref(null),query=ref(''),selected=ref([]),page=ref(1),size=ref(20),mode=ref(''),busy=ref(false),problem=ref(''),history=ref(false)
const focus=ref(null),form=ref({}),members=ref([]),receive=ref([]),scope=ref([])
const admin=computed(()=>result.value?.can_manage===true)
const staff=computed(()=>result.value?.members.filter(m=>m.role==='agent')||[])
const local=['localhost','127.0.0.1','[::1]'].includes(location.hostname)
const names=computed(()=>({
 create:t('添加插件','Add plugin'),edit:t('编辑插件','Edit plugin'),assign:t('分配客服','Assign agents'),
 remove:t('删除插件','Delete plugin'),code:t('站点集成','Website installation'),stats:t('插件统计','Plugin statistics'),preview:t('预览','Preview')
}))
const statKeys=computed(()=>({total:t('会话总数','Conversations'),queued:t('未分配','Unassigned'),open:t('接待中','Open'),closed:t('已结束','Closed'),waiting:t('待回复','Unreplied'),incoming:t('访客消息','Incoming'),outgoing:t('客服消息','Outgoing')}))
const visible=computed(()=>(result.value?.plugins||[]).filter(p=>p.deleted===history.value&&[p.name,p.title,p.site_url,p.note,p.enabled?t('启用','Enabled'):t('停用','Disabled'),bound(p)].join(' ').toLowerCase().includes(query.value.trim().toLowerCase())))
const maxPage=computed(()=>Math.max(1,Math.ceil(visible.value.length/size.value)))
const rows=computed(()=>visible.value.slice((page.value-1)*size.value,page.value*size.value))
const link=p=>location.origin+'/widget/'+p.widget_key+'?lang='+state.lang
const code=p=>'<script defer src="'+location.origin+'/embed.js" data-key="'+p.widget_key+'" data-lang="'+state.lang+'"><'+'/script>'
function bound(p){return staff.value.filter(m=>p.bindings.some(b=>b.user_id===m.id)).map(m=>m.name).join('、')||t('仅管理员','Owner only')}
function reset(){
 page.value=1;selected.value=[];query.value=''
}
function show(action,p){
 problem.value='';mode.value=action;focus.value=p
 scope.value=(p?[p]:result.value.plugins.filter(x=>selected.value.includes(x.id))).map(({id,version})=>({id,version}))
 form.value={name:p?.name||'',title:p?.title||'',site_url:p?.site_url||'',note:p?.note||'',enabled:p?.enabled??true}
 members.value=p?p.bindings.map(b=>b.user_id):[]
 receive.value=p?p.bindings.filter(b=>b.receiving).map(b=>b.user_id):staff.value.map(m=>m.id)
}
async function copy(text,p){
 try{await navigator.clipboard.writeText(text);toast(t('已复制','Copied'))}catch{show('code',p)}
}
function chat(p){
 state.pluginFocus={id:p.id,project:state.project.id,history:p.deleted}
 state.selected=''
 go('/chat')
}
async function refresh(){
 if(busy.value)return
 busy.value=true;problem.value=''
 try{await read()}catch(e){result.value=null;problem.value=t('无法加载插件，请刷新。',e.message)}
 finally{busy.value=false}
}
async function read(){
 result.value=await projectApi(api+(history.value?'?deleted=1':''))
 emit('count',result.value.plugins.filter(p=>!p.deleted).length)
 selected.value=[];page.value=Math.min(page.value,maxPage.value)
}
async function update(path,method,body){
 if(busy.value)return
 busy.value=true
 problem.value=''
 try{
  const r=await projectApi(api+path,method,body)
  mode.value=''
  toast(r?.assigned!=null?t('已分配 '+r.assigned+' 个会话',r.assigned+' chats assigned'):t('保存成功','Saved'))
  if(focus.value?.is_default)await loadMe(state.project.id)
  await read()
 }catch(e){
  problem.value=t(e.status===409?'插件已更新，请刷新后重试':e.status===400?'请检查名称、网址和客服名单':'操作失败，请刷新重试',e.message)
  if(e.status===403||e.status===409){mode.value='';result.value=null}
 }finally{busy.value=false}
}
function submit(){
 const p=focus.value
 const bindings=members.value.map(user_id=>({user_id,receiving:receive.value.includes(user_id)}))
 if(mode.value==='assign')return update('/bindings','PUT',{plugins:scope.value,bindings})
 if(mode.value==='create')return update('','POST',{...form.value,bindings})
 if(mode.value==='edit')return update('/'+p.id,'PATCH',{version:p.version,...form.value})
 if(mode.value==='remove')return update('/'+p.id+'?version='+p.version,'DELETE')
}
onMounted(refresh)
</script>

<template>
<section class="plugins">
 <header><button @click="go('/channels/overview')"><i class="ri-arrow-left-s-line"></i> {{t('连接渠道','Connect channels')}}</button> / {{t('插件','Plugins')}}</header>
 <div class="area">
  <div class="hrow">
   <input class="field" type="search" v-model="query" @input="page=1;selected=[]" :placeholder="t('搜索账号、备注、状态','Search account, note or status')">
   <button class="btn" @click="reset">{{t('重置','Reset')}}</button>
   <button class="btn" :disabled="busy" @click="refresh"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
   <span class="grow"></span>
   <button class="btn" v-if="admin" :disabled="busy" @click="history=!history;reset();refresh()">{{history?t('返回列表','Back to plugins'):t('已删除','Deleted')}}</button>
   <template v-if="admin&&!history">
    <button class="btn primary" :disabled="busy" @click="show('create')">+ {{names.create}}</button>
    <button class="btn" :disabled="busy||!selected.length" @click="show('assign')">{{t('批量分配客服','Assign in bulk')}}</button>
   </template>
  </div>
  <p v-if="problem&&!mode" role="alert">{{problem}}</p>
  <div class="hrow page">
   <span class="grow">{{t('总计','Total')}} {{visible.length}}</span>
   <select class="field" v-model.number="size" @change="page=1"><option v-for="n in [20,50,100]" :key="n" :value="n">{{n}}{{t('条/页',' / page')}}</option></select>
   <button :disabled="page<=1" @click="page--" :aria-label="t('上一页','Previous')"><i class="ri-arrow-left-s-line"></i></button>
   <b>{{page}} / {{maxPage}}</b>
   <button :disabled="page>=maxPage" @click="page++" :aria-label="t('下一页','Next')"><i class="ri-arrow-right-s-line"></i></button>
  </div>
  <div class="table">
   <table><thead><tr>
    <th v-if="admin&&!history"><input type="checkbox" :aria-label="t('全选本页','Select page')" :disabled="!rows.length" :checked="!!rows.length&&rows.every(p=>selected.includes(p.id))" @change="selected=$event.target.checked?[...new Set([...selected,...rows.map(p=>p.id)])]:selected.filter(id=>!rows.some(p=>p.id===id))"></th>
    <th v-for="title in t(['启用','名称','窗口标题','复制代码','直用链接','站点集成','分配成员','备注','添加时间','操作'],['Enabled','Name','Window title','Code','Direct URL','Installation','Agents','Note','Created','Actions'])" :key="title">{{title}}</th>
   </tr></thead>
   <tbody>
    <tr v-for="p in rows" :key="p.id">
     <td v-if="admin&&!history"><input type="checkbox" v-model="selected" :value="p.id" :aria-label="p.name"></td>
     <td><button role="switch" class="switch" :aria-label="p.name" :aria-checked="p.enabled" :disabled="!admin||busy||p.deleted" @click="focus=p;update('/'+p.id,'PATCH',{version:p.version,enabled:!p.enabled})"><span/></button></td>
     <td><button class="blue" @click="chat(p)">{{p.name}}</button> <strong v-if="p.stats.queued">{{p.stats.queued}} {{t('未分配','waiting')}}</strong></td>
     <td>{{p.title}}</td>
     <td><button :disabled="history" @click="copy(code(p),p)">{{t('复制','Copy')}}</button></td>
     <td><button :disabled="history" @click="copy(link(p),p)">{{t('复制链接','Copy link')}}</button></td>
     <td><button :disabled="history" @click="show('code',p)">{{names.code}}</button></td>
     <td><button :disabled="!admin||history" @click="show('assign',p)">{{bound(p)}}</button></td>
     <td>{{p.note||'–'}}</td><td>{{formatTime(p.created_at)}}</td>
     <td><button v-if="!history" :disabled="!p.enabled" @click="show('preview',p)">{{names.preview}}</button>
      <button @click="show('stats',p)">{{t('统计','Stats')}}</button>
      <button v-if="admin&&!history" @click="show('edit',p)">{{t('编辑','Edit')}}</button>
      <button v-if="admin&&!history" :disabled="p.is_default" @click="show('remove',p)">{{t('删除','Delete')}}</button>
     </td>
    </tr>
    <tr v-if="!rows.length"><td colspan="11">{{busy?t('加载中…','Loading…'):t('暂无数据','No results')}}</td></tr>
   </tbody></table>
  </div>
  <p class="muted">{{t('共 '+visible.length+' 个，已勾选 '+selected.length+' 个',selected.length+' selected of '+visible.length)}}</p>
  <p v-if="local" class="muted">{{t('当前地址仅限本机测试。对外嵌入需使用正式 HTTPS 域名。','This address is local. Use a public HTTPS domain for production.')}}</p>
 </div>
 <ChatDialog v-if="mode" :title="names[mode]" @dismiss="!busy&&(mode='')">
  <p role="alert" v-if="problem">{{problem}}</p>
  <form v-if="['edit','create','assign','remove'].includes(mode)" class="stacked" @submit.prevent="submit">
   <template v-if="mode==='edit'||mode==='create'">
    <label>{{t('名称','Name')}}<input class="field" v-model.trim="form.name" required maxlength="100"></label>
    <label>{{t('窗口标题','Window title')}}<input class="field" v-model.trim="form.title" maxlength="120" :placeholder="form.name"></label>
    <label>{{t('网站地址','Website URL')}}<input class="field" type="url" v-model.trim="form.site_url" maxlength="2048" placeholder="https://example.com"></label>
    <label>{{t('备注','Note')}}<textarea class="field" v-model="form.note" maxlength="1000"/></label>
    <div><label class="check"><input type="checkbox" v-model="form.enabled">{{t('启用','Enabled')}}</label></div>
   </template>
   <template v-if="mode==='create'||mode==='assign'">
    <b v-if="mode==='assign'">{{focus?.name||t('已选 '+scope.length+' 个插件',scope.length+' plugins selected')}}</b>
    <p class="muted">{{t('管理员始终可见。勾选客服授予访问权限，开启自动分配后参与排队接待。保存会替换所选插件的客服名单。','Owners always have access. Check to grant access and enable auto-assignment to receive chats. Saving replaces the selected rosters.')}}</p>
    <div v-for="m in staff" :key="m.id" class="hrow">
     <label class="check grow"><input type="checkbox" v-model="members" :value="m.id">{{m.name}} · {{m.email}}</label>
     <label class="check"><input type="checkbox" v-model="receive" :value="m.id" :disabled="!members.includes(m.id)">{{t('自动分配','Auto-assign')}}</label>
    </div>
   </template>
   <p v-if="mode==='remove'">{{t('删除后将停用访客入口，管理员仍可查看历史会话。','Deleting disables visitor access. Owners can still review chat history.')}} {{focus.name}}</p>
   <div class="hrow"><span class="grow"></span><button type="button" class="btn" :disabled="busy" @click="mode=''">{{t('取消','Cancel')}}</button>
   <button class="btn primary" :disabled="busy">{{t('确定','Confirm')}}</button></div>
  </form>
  <div v-else-if="mode==='code'" class="stacked">
   <label>{{t('直用链接','Direct URL')}}<input class="field" readonly :value="link(focus)" @click="$event.target.select()"></label>
   <button class="btn" @click="copy(link(focus),focus)">{{t('复制链接','Copy link')}}</button>
   <p>{{t('把下面的代码放在网站页面结束的 body 标签前。','Paste the script before the closing body tag.')}}</p>
   <textarea class="field" rows="5" readonly :value="code(focus)" @click="$event.target.select()"></textarea>
   <button class="btn primary" @click="copy(code(focus),focus)">{{t('复制代码','Copy code')}}</button>
  </div>
  <div class="stacked" v-else-if="mode==='stats'">
   <strong>{{focus.name}}</strong>
   <div v-for="(text,key) in statKeys" :key="key" class="hrow"><span class="grow">{{text}}</span><b>{{focus.stats[key]}}</b></div>
   <button v-if="admin&&!history" :disabled="busy||!focus.stats.queued" class="btn" @click="update('/'+focus.id+'/distribute','POST',{})">{{t('分配排队会话','Distribute queue')}}</button>
   <button class="btn primary" @click="chat(focus)">{{t('查看会话','Open inbox')}}</button>
  </div>
  <div class="stacked" v-else-if="mode==='preview'">
   <iframe :title="focus.title" :src="link(focus)"></iframe>
   <a :href="link(focus)" target="_blank" rel="noopener">{{t('在新窗口测试收发消息','Test chat in a new tab')}} ↗</a>
  </div>
 </ChatDialog>
</section>
</template>

<style scoped>
.plugins{display:flex;flex:1;flex-direction:column;background:#f1f2f5;min-height:0;min-width:0}
header{background:#fff;padding:0 16px;display:flex;align-items:center;gap:14px;min-height:46px}header button{color:#64748b}
.area{background:#fff;margin:16px;padding:16px;flex:1;overflow:auto;border-radius:10px;display:flex;flex-direction:column;gap:12px}
.page{font-size:13px;color:#5f6979}.field{min-height:32px}.table{border:1px solid #e6e9ef;border-radius:10px;overflow:auto;flex-shrink:0}
table{width:100%;border-collapse:collapse;font-size:13px;white-space:nowrap}th,td{padding:11px 12px;text-align:center;max-width:215px;overflow:auto}
th{background:#f7f8fc;color:#626b79;font-weight:500}td{border-top:1px solid #e6e9ef}td button{margin:0 4px;color:var(--blue)}
td:last-child,th:last-child{position:sticky;right:0;background:#fff;box-shadow:-3px 0 5px #37445408}
.switch{width:34px;padding:2px;border-radius:20px;background:#c1c8d0}.switch span{display:block;width:16px;height:16px;background:white;border-radius:50%}.switch[aria-checked=true]{background:#2762fa}.switch[aria-checked=true] span{margin-left:auto}
label.check{display:flex;flex-direction:row;align-items:center;gap:6px;overflow-wrap:anywhere}
iframe{width:100%;height:min(510px,62dvh);border:1px solid #edf0f4;border-radius:10px}
[role=alert]{color:#c33542;margin-bottom:10px}
@media(max-width:800px){.area{padding:10px;margin:8px}td:last-child,th:last-child{position:static}.hrow input[type=search]{width:100%}}
</style>
