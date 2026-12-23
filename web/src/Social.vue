<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { state,t,projectApi,formatTime,go } from './client'
const root = '/social-posts'
const owner = computed(()=>state.project?.role==='owner')
const labels = computed(()=>({
  draft:t('草稿','Draft'),scheduled:t('待发布','Scheduled'),publishing:t('发布中','Publishing'),
  published:t('已发布','Published'),attention:t('需处理','Needs attention')
}))
const issues = computed(()=>({
  authorization:t('授权已失效','Authorization revoked'),attachment:t('附件已不可用','Attachment unavailable'),
  unknown:t('投递结果待核实，仅可查询回执','Outcome unknown. Check the receipt only.'),
  rejected:t('服务商已明确拒绝','Provider rejected the post')
}))
const empty=()=>({items:[],files:[],accounts:[],total:0,available:false})
const data=ref(empty()), draft=ref(null), selected=ref(null), account=ref(''), search=ref(''), status=ref('')
const busy=ref(false), error=ref(''), action=ref(''), page=ref(1), media=ref({})
const file=id=>data.value.files.find(f=>f.id===id)
const size=computed(()=>draft.value?.attachments.reduce((n,id)=>n+(file(id)?.size||0),0)||0)
let epoch=0, filters=''
async function run(fn){
  if (!owner.value || busy.value) return
  const id=epoch
  busy.value=true
  error.value=''
  try { await fn(()=>id===epoch) }
  catch(e) {
    if (id!==epoch) return
    error.value=e.status===409?t('帖子已变更或附件不可用，请刷新。','Post changed or attachment unavailable. Refresh to continue.'):
      e.status===400?t('请检查项目本地时间、内容或附件。','Check the local date, content and attachments.'):
      e.status===403?t('项目或账号权限不足。','Project or account access denied.'):
      t('请求未完成，请刷新查看最新状态。','Request incomplete. Refresh for the latest status.')
  } finally { if(id===epoch) busy.value=false }
}
function close(){
  selected.value=draft.value=null
  account.value=action.value=error.value=''
}
async function load(valid,next=1){
  const res=await projectApi(root+'?'+filters+'&page='+next)
  if(!valid()) return
  data.value=res
  page.value=next
  close()
}
function query(){
  filters=new URLSearchParams({q:search.value.trim(),status:status.value}).toString()
  run(load)
}
function reset(){
  epoch++
  close()
  busy.value=false
  data.value=empty()
  search.value=status.value=''
  query()
}
function edit(row,copy=false){
  close()
  draft.value={
    id:copy?'':row?.id,version:copy?0:row?.version,title:row?.title||'',body:row?.body||'',
    attachments:[...(row?.attachments||[])],planned_local:copy?'':row?.planned_local||'',request_id:crypto.randomUUID()
  }
}
function save(){
  const {id,version,request_id,...fields}=draft.value
  run(async valid=>{
    await projectApi(root+(id?'/'+id:''),id?'PATCH':'POST',{...fields,...(id?{version}:{request_id})})
    if (!valid()) return
    status.value='draft'
    search.value=''
    filters='status=draft'
    await load(valid)
  })
}
function ask(row,type){
  close()
  selected.value=row
  action.value=type
}
function confirm(){
  const {id,version}=selected.value
  run(async valid=>{
    const path=root+'/'+id
    if(action.value==='delete') await projectApi(path,'DELETE',{version})
    else await projectApi(path+'/'+action.value,'POST',{version,account:account.value})
    if(valid()){filters=search.value=status.value='';await load(valid)}
  })
}
const lookup=row=>row.status==='publishing'||row.issue==='unknown'
watch(()=>draft.value?.attachments.slice(),(ids,_,cleanup)=>{
  const ctrl=new AbortController()
  const urls={}
  media.value={}
  cleanup(()=>{ctrl.abort();Object.values(urls).forEach(url=>URL.revokeObjectURL(url))})
  if(!ids || size.value>20*1024*1024) return
  for(const id of ids){
    const f=file(id)
    if(f?.kind!=='image') continue
    fetch('/api/projects/'+state.project.id+'/materials/'+id+'/download',{signal:ctrl.signal,credentials:'same-origin'})
      .then(res=>res.ok?res.blob():null).then(blob=>{
        if(!blob||ctrl.signal.aborted) return
        urls[id]=URL.createObjectURL(new Blob([blob],{type:'image/'+(f.format==='jpg'?'jpeg':f.format)}))
        media.value={...urls}
      }).catch(()=>{})
  }
})
watch([()=>state.project?.id,owner,()=>state.project?.timezone],reset,{immediate:true})
onBeforeUnmount(()=>epoch++)
</script>
<template>
  <section class="card social">
    <header class="hrow">
      <h3>{{t('社媒发帖','Social posts')}}</h3>
      <template v-if="owner">
        <button class="btn" :disabled="busy" @click="reset">{{t('刷新','Refresh')}}</button>
        <button v-if="!draft" class="btn primary" :disabled="busy" @click="edit()"><i class="ri-add-line"></i>{{t('新建帖子','New post')}}</button>
      </template>
    </header>
    <p v-if="!owner" role="alert">{{t('仅项目管理员可管理帖子。','Only project owners can manage social posts.')}}</p>
    <template v-else>
      <p class="note" v-if="!data.accounts.length">{{t('当前没有可用的授权账号。计划时间仅保存在草稿中，不会自动发布。','No authorized account available. Planned times stay in drafts and do not schedule delivery.')}}</p>
      <p v-if="error" role="alert">{{error}}</p>
      <div v-if="draft" class="editor">
        <form @submit.prevent="save">
          <label>{{t('内部标题','Internal title')}}<input class="field" v-model="draft.title" maxlength="120" required></label>
          <label>{{t('帖子正文','Post content')}} · {{draft.body.length}} / 5000<textarea class="field" rows="7" v-model="draft.body" maxlength="5000" required></textarea></label>
          <label>{{t('计划时间','Planned time')}} · {{state.project.timezone}}<input type="datetime-local" class="field" v-model="draft.planned_local"></label>
          <div class="hrow">
            <b>{{t('素材库附件','Library attachments')}}</b>
            <small>{{draft.attachments.length}} / 4 · {{(size/1048576).toFixed(2)}} / 20 MiB</small>
          </div>
          <p v-if="!data.files.length">{{t('请先在公共素材库上传文件。','Upload files to the shared library first.')}}
            <button type="button" class="btn" @click="go('/knowledge/material')">{{t('素材库','Library')}}</button>
          </p>
          <div class="library">
            <label v-for="f in data.files" :key="f.id">
              <input type="checkbox" :value="f.id" v-model="draft.attachments" :disabled="draft.attachments.length>=4 && !draft.attachments.includes(f.id)">
              {{f.name}} · {{f.format.toUpperCase()}}
            </label>
          </div>
          <p v-if="size>20971520" role="alert">{{t('附件合计超出 20 MiB。','Attachments exceed 20 MiB.')}}</p>
          <footer class="hrow">
            <button class="btn" type="button" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
            <button class="btn primary" :disabled="busy || size>20971520 || draft.attachments.some(id=>!file(id))">{{t('保存草稿','Save draft')}}</button>
          </footer>
        </form>
        <aside>
          <b>{{t('手机预览','Mobile preview')}}</b>
          <div class="phone">
            <strong>{{state.project.name}}</strong>
            <p class="text">{{draft.body || t('在这里预览帖子正文','Post preview')}}</p>
            <div class="asset" v-for="id in draft.attachments" :key="id">
              <img v-if="media[id]" :src="media[id]" :alt="file(id)?.name">
              {{file(id)?.name || t('附件已失效','Missing file')}}
              <button type="button" class="btn" @click="draft.attachments=draft.attachments.filter(v=>v!==id)">{{t('移除','Remove')}}</button>
            </div>
          </div>
        </aside>
      </div>
      <form v-else-if="selected" @submit.prevent="confirm">
        <h4>{{selected.title}}</h4>
        <p class="text">{{selected.body}}</p>
        <p v-if="action==='delete'">{{t('确认删除此草稿？','Delete this draft?')}}</p>
        <template v-else-if="action==='queue'">
          <label>{{t('授权账号','Authorized account')}}<select class="field" v-model="account" required>
            <option value="">{{t('选择账号','Select account')}}</option>
            <option v-for="acc in data.accounts" :key="acc.id" :value="acc.id">{{acc.name}}</option>
          </select></label>
          <p>{{t('确认后按项目时间排队，若未指定时间或时间已过，将尽快执行。','Queues delivery in the project time zone. Posts with no time or a past time become due immediately.')}}</p>
          <b>{{selected.planned_local}} {{state.project.timezone}}</b>
        </template>
        <p v-else>{{lookup(selected)?t('仅向原服务商查询回执，不重新发布。','Check the receipt without republishing.'):t('使用原账号和相同请求号再次排队。','Requeue with the original account and request ID.')}}</p>
        <footer class="hrow">
          <button class="btn" type="button" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
          <button class="btn primary" :disabled="busy">{{t('确认','Confirm')}}</button>
        </footer>
      </form>
      <template v-else>
        <form class="hrow" @submit.prevent="query">
          <input class="field" v-model="search" maxlength="120" type="search" :placeholder="t('标题、正文或创建人','Title, body or author')">
          <select class="field" v-model="status" :aria-label="t('状态','Status')" @change="query" :disabled="busy">
            <option value="">{{t('全部状态','All statuses')}}</option>
            <option v-for="(label,k) in labels" :key="k" :value="k">{{label}}</option>
          </select>
          <button class="btn" :disabled="busy">{{t('搜索','Search')}}</button>
        </form>
        <p v-if="!data.items.length && !busy && !error" class="empty">{{t('暂无符合条件的帖子','No matching posts')}}</p>
        <article v-for="row in data.items" :key="row.id">
          <div class="hrow"><strong>{{row.title}}</strong><span class="status">{{labels[row.status]}}</span></div>
          <p class="text">{{row.body}}</p>
          <p v-if="row.issue" role="alert">{{issues[row.issue]}}</p>
          <small>{{row.author}} · {{formatTime(row.updated_at)}} · {{t('附件','Files')}} {{row.attachments.length}}</small>
          <p v-if="row.planned_local">{{t('计划时间','Planned')}} · {{row.planned_local.replace('T',' ')}} {{data.timezone}}</p>
          <div class="hrow actions">
            <button class="btn" :disabled="busy" @click="edit(row,true)">{{t('复制','Copy')}}</button>
            <template v-if="row.status==='draft'">
              <button class="btn" :disabled="busy" @click="edit(row)">{{t('编辑','Edit')}}</button>
              <button class="btn" :disabled="busy" @click="ask(row,'delete')">{{t('删除','Delete')}}</button>
              <button class="btn primary" :disabled="busy || !data.accounts.length" @click="ask(row,'queue')">{{t('加入待发布','Schedule')}}</button>
            </template>
            <button class="btn" v-if="row.status==='attention'||row.status==='publishing'" :disabled="busy || !data.accounts.some(a=>a.id===row.account)" @click="ask(row,'retry')">{{lookup(row)?t('查询回执','Check receipt'):t('重试','Retry')}}</button>
          </div>
        </article>
        <footer v-if="data.total>20" class="hrow">
          <button class="btn" :disabled="busy || page<=1" @click="run(valid=>load(valid,page-1))">{{t('上一页','Previous')}}</button>
          {{page}} / {{Math.ceil(data.total/20)}}
          <button class="btn" :disabled="busy || page*20>=data.total" @click="run(valid=>load(valid,page+1))">{{t('下一页','Next')}}</button>
        </footer>
      </template>
      <p v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
    </template>
  </section>
</template>
<style scoped>
.social { font-size:14px; color:#304158; overflow-wrap:anywhere; min-width:0 }
h3 { margin:0 auto 0 0 }
header { margin-bottom:16px }
p,small { color:#5b6d82; line-height:1.6 }
.note { padding:12px; background:#f1f6ff; border-radius:8px }
.editor { display:grid; grid-template-columns:minmax(0,1fr) minmax(240px,310px); gap:24px }
label { display:grid; gap:6px; margin:12px 0 }
.library { max-height:178px; overflow:auto; margin-top:12px }
.library label { display:flex; margin:6px 0 }
textarea { resize:vertical }
aside { text-align:center }
.phone { text-align:left; border:6px solid #263649; border-radius:25px; padding:20px 14px; min-height:360px; max-width:320px; margin:12px auto }
.text { white-space:pre-wrap; max-height:300px; overflow:auto; color:#28374d }
.asset { background:#f5f8fc; padding:8px; margin-top:8px; border-radius:8px }
.asset img { display:block; width:100%; max-height:200px; object-fit:contain; margin-bottom:8px }
article { padding:16px 0; border-bottom:1px solid #e7edf3 }
.status { color:#2557a8; background:#eef4ff; padding:4px 8px; border-radius:6px }
.actions { margin-top:10px }
footer { margin-top:16px; justify-content:flex-end }
.empty { padding:32px 0; text-align:center }
[role="alert"] { color:#a72d20 }
@media(max-width:850px){.editor {grid-template-columns:minmax(0,1fr)} .social {padding:13px}}
</style>
