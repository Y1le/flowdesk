<script setup>
import {computed,ref,onMounted,onBeforeUnmount,watch} from 'vue'
import {state,projectApi,t,go,formatTime} from './client'
import Chat from './Chat.vue'
import ChatThread from './ChatThread.vue'
import {statusName} from './chatCommon'

const requested=state.pluginFocus?.project===state.project.id?state.pluginFocus:null
const key=ref(requested?.id||(state.project.website_access!==false?'default':''))
const plugins=ref([]),members=ref([]),rows=ref([]),loading=ref(false),error=ref('')
const query=ref(''),status=ref(''),activeId=ref(requested?.thread||''),drafts=new Map()
const plugin=computed(()=>plugins.value.find(p=>p.id===key.value))
const targets=computed(()=>members.value.filter(m=>m.role==='owner'||plugin.value?.bindings.some(x=>x.user_id===m.id)))
const active=computed(()=>rows.value.find(x=>x.id===activeId.value))
const matches=computed(()=>rows.value.filter(x=>(!status.value||status.value===x.status)&&
 [x.name,x.email,x.last_message].join(' ').toLowerCase().includes(query.value.trim().toLowerCase())))
let seq=0,timer
function select(id){
 activeId.value='';query.value='';status.value='';rows.value=[];key.value=id
 refresh()
}
async function refresh(){
 const n=++seq
 loading.value=true
 try{
  const data=await projectApi('/site-plugins'+(requested?.history?'?deleted=1':''))
  if(n!==seq)return
  plugins.value=data.plugins
  members.value=data.members
  if(!plugin.value){
   activeId.value=''
   rows.value=[]
   drafts.clear()
   key.value=plugins.value[0]?.id||''
  }
  if(key.value&&!plugin.value.is_default){
   const items=await projectApi('/site-plugins/'+key.value+'/conversations')
   if(n!==seq)return
   rows.value=items
   if(!active.value)activeId.value=''
  }
  error.value=''
 }catch(e){
  if(n!==seq)return
  error.value=t('网站客服列表加载失败，请刷新',e.message)
  if([401,403,404].includes(e.status)){rows.value=[];members.value=[];plugins.value=[];key.value='';drafts.clear()}
 }finally{if(n===seq)loading.value=false}
}
watch(()=>state.version,refresh)
watch(()=>state.selected,id=>{if(id&&key.value!=='default')select('default')})
onMounted(()=>{
 state.pluginFocus=null
 refresh()
 timer=setInterval(()=>{if(!document.hidden)refresh()},12000)
})
onBeforeUnmount(()=>{seq++;clearInterval(timer);drafts.clear()})
</script>
<template>
<section class="site-desk">
 <div v-if="plugins.length>1||key&&key!=='default'" class="tabs">
  <button v-for="p in plugins" :key="p.id" :class="{current:p.id===key}" @click="select(p.id)">
   <i class="ri-global-line"></i> {{p.name}} <b v-if="p.stats.queued">{{p.stats.queued}}</b>
   <small v-if="p.deleted">{{t('已删除','Deleted')}}</small>
  </button>
  <button class="blue" @click="go('/channels/plugin')">{{t('管理插件','Plugins')}} ↗</button>
 </div>
 <div v-if="error" role="alert">{{error}} <button class="blue" @click="refresh">{{t('重试','Retry')}}</button></div>
 <div v-if="key==='default'&&state.project.website_access!==false" class="base"><Chat/></div>
 <div v-else-if="plugin" class="extra" :class="{viewing:!!active}">
  <aside>
   <div class="hrow">
    <input type="search" class="field grow" v-model="query" :placeholder="t('输入关键词搜索会话','Search conversations')">
    <button class="btn" :disabled="loading" :aria-label="t('刷新','Refresh')" @click="refresh"><i class="ri-refresh-line"></i></button>
   </div>
   <div class="tabs">
    <button v-for="s in ['','open','unassigned','closed']" :key="s" :class="{current:s===status}" @click="status=s">{{s?statusName(s):t('全部','All')}} {{rows.filter(r=>!s||r.status===s).length}}</button>
   </div>
   <button v-for="r in matches" :key="r.id" class="person" :class="{current:r.id===activeId}" @click="activeId=r.id">
    <span class="hrow"><strong class="grow">{{r.name}}</strong><small>{{formatTime(r.updated_at)}}</small><b v-if="r.unread">{{r.unread}}</b></span>
    <span class="muted">{{r.last_message}}</span>
   </button>
   <p v-if="!matches.length&&!loading" class="muted">{{t('当前视图暂无会话','No conversations in this view')}}</p>
  </aside>
  <ChatThread v-if="active" :key="key+active.id" :plugin="plugin" :item="active" :members="targets" :drafts="drafts"
    :preview="plugin.deleted" @change="refresh" @back="activeId=''" @deselect="activeId=''"/>
  <div v-else class="empty"><h3>{{t('在这里开始沟通','Start a conversation')}}</h3><p class="muted">{{plugin.name}}</p></div>
 </div>
 <p v-else class="card">{{loading?t('加载中…','Loading…'):t('尚未绑定网站客服渠道，请联系项目管理员。','Ask your project owner for website channel access.')}}</p>
</section>
</template>
<style scoped>
.site-desk{display:flex;flex-direction:column;height:100%;min-height:0;gap:6px}
.base,.extra{min-height:0;flex:1}
.tabs{display:flex;align-items:center;gap:5px;border-radius:12px;padding:5px;background:#fff;overflow:auto;flex:none}
.tabs button{border-radius:8px;padding:7px 12px;white-space:nowrap;font-size:13px}
.current,button:hover{background:#eaf2ff;color:#2563eb}b{padding:0 5px;color:white;background:#2563eb;border-radius:10px}
.extra{display:flex;gap:6px}.extra aside,.empty{background:white;border-radius:14px;padding:12px;overflow:auto}.extra aside{width:325px;flex:none}
.extra .tabs button{padding:6px}.extra .tabs{margin:8px 0}.person{width:100%;text-align:left;border-radius:9px;padding:12px}.person .muted{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.empty{flex:1;display:grid;place-content:center;text-align:center;background:#f8fafc}
@media(max-width:860px){.extra .empty,.extra.viewing aside{display:none}.extra aside{width:100%}}
</style>
