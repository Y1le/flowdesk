<script setup>
import {computed,onMounted,ref} from 'vue'
import QRCode from 'qrcode'
import {t,projectApi,toast,failure,formatTime} from './client'

const links=ref([]), targets=ref([]), search=ref(''), selected=ref(''), draft=ref(null), qr=ref(''), loading=ref(true), saving=ref(false), failed=ref(false)
const visible=computed(()=>links.value.filter(l=>l.name.toLowerCase().includes(search.value.trim().toLowerCase())))
const current=computed(()=>links.value.find(l=>l.id===selected.value))
const link=computed(()=>current.value?location.origin+'/r/'+current.value.id:'')
const known=id=>targets.value.some(o=>o.id===id)
const label=id=>id==='website'?t('网站客服','Website chat'):targets.value.find(o=>o.id===id)?.name||id
const unavailable=computed(()=>draft.value?.targets.filter(id=>!known(id))||[])
const valid=computed(()=>draft.value?.name.trim()&&draft.value.targets.length&&(!draft.value.enabled||!unavailable.value.length))
async function refresh(){
 loading.value=true
 try{
  const data=await projectApi('/diversions')
  links.value=data.links
  targets.value=data.targets
  failed.value=false
  if(!draft.value)select(current.value||links.value[0])
 }catch(e){failed.value=true;failure(e)}
 finally{loading.value=false}
}
async function select(row){
 draft.value=null
 selected.value=row?.id||''
 qr.value=''
 if(!row)return
 try{
  const image=await QRCode.toDataURL(link.value,{width:400,margin:4,errorCorrectionLevel:'M'})
  if(row.id===selected.value)qr.value=image
 }catch{toast(t('生成二维码失败','QR code unavailable'))}
}
function edit(item){
 draft.value=item?{id:item.id,name:item.name,version:item.version,targets:[...item.targets],enabled:item.enabled}:{id:'',name:'',version:0,targets:targets.value.length===1?[targets.value[0].id]:[],enabled:false}
}
async function save(){
 if(saving.value||!valid.value)return
 const {id,...body}=draft.value
 saving.value=true
 try{
  const result=await projectApi('/diversions'+(id?'/'+id:''),id?'PATCH':'POST',body)
  selected.value=result.id
  draft.value=null
  search.value=''
  await refresh()
  toast(t('已保存分流链接','Link saved'))
 }catch(e){
  if(e.status===409)toast(t('链接已修改，请取消后刷新','Link changed. Cancel and refresh.'))
  else if(e.status===400)toast(t('目标已失效，请核实后重试','Check destination availability.'))
  else failure(e)
 }finally{saving.value=false}
}
async function copy(){
 try{await navigator.clipboard.writeText(link.value);toast(t('已复制','Copied'))}
 catch{toast(t('请选择链接手动复制','Select and copy the link manually'))}
}
onMounted(refresh)
</script>

<template>
<section class="diversion card">
 <header><h2>{{t('分流链接','Routing links')}}</h2>
  <button class="btn" :disabled="loading||saving||!!draft" @click="refresh">{{t('刷新','Refresh')}}</button>
  <button class="btn primary" :disabled="loading||saving||!!draft||failed||!targets.length" @click="edit()"><i class="ri-add-line"></i>{{t('创建链接','Create link')}}</button>
 </header>
 <p class="muted">{{t('同一浏览器再次扫码优先回到上次账号。新访客和目标失效的访客按顺序轮询可用账号。','Return visits prefer the previous account in this browser. New visits and expired destinations rotate among available accounts.')}}</p>
 <p v-if="failed" role="alert">{{t('无法加载，请重试','Could not load links. Retry.')}}</p>
 <p v-else-if="loading" class="muted">{{t('正在加载…','Loading…')}}</p>
 <p v-else-if="!targets.length" class="notice">{{t('暂无可用账号，请启用网站客服或接入授权账号。','Enable website chat or connect an authorized account.')}}</p>
 <div v-if="!failed&&!loading" class="layout">
  <aside>
   <input v-model="search" class="field" :placeholder="t('搜索链接名称','Find a link')" :aria-label="t('搜索链接名称','Find a link')">
   <button v-for="item in visible" :key="item.id" class="entry" :class="{active:item.id===selected&&!draft}" :disabled="!!draft||saving" @click="select(item)">
    <b>{{item.name}}</b>
    <span class="muted"><i :class="{live:item.enabled&&item.targets.some(known)}"></i>{{item.enabled?(item.targets.some(known)?t('生效中','Live'):t('目标失效','No destination')):t('已停用','Disabled')}} · {{item.clicks}} {{t('次点击','clicks')}}</span>
   </button>
   <p v-if="!visible.length" class="muted">{{search?t('无匹配链接','No matches'):t('暂无链接','No links yet')}}</p>
  </aside>
  <form v-if="draft" @submit.prevent="save">
   <h3>{{draft.id?t('编辑链接','Edit link'):t('新建分流链接','New routing link')}}</h3>
   <label>{{t('名称','Name')}}<input v-model.trim="draft.name" class="field" required maxlength="80" :disabled="saving"></label>
   <fieldset :disabled="saving"><legend>{{t('目标账号','Destinations')}}</legend>
    <label v-for="o in targets" :key="o.id"><input type="checkbox" v-model="draft.targets" :value="o.id"> {{label(o.id)}}</label>
    <label v-for="id in unavailable" :key="id"><input type="checkbox" v-model="draft.targets" :value="id"> {{label(id)}} · {{t('已失效','Unavailable')}}</label>
    <p class="muted">{{t('按勾选顺序轮询','Rotation order')}} · {{draft.targets.map(label).join(' → ')||'—'}}</p>
   </fieldset>
   <label><input v-model="draft.enabled" type="checkbox" :disabled="saving"> {{t('启用公开链接','Enable public link')}}</label>
   <div class="actions"><button type="button" class="btn" :disabled="saving" @click="draft=null">{{t('取消','Cancel')}}</button>
   <button class="btn primary" :disabled="saving||!valid">{{t('保存','Save')}}</button></div>
  </form>
  <article v-else-if="current">
   <header><h3>{{current.name}}</h3><button class="btn" @click="edit(current)">{{t('编辑','Edit')}}</button></header>
   <div class="share">
    <img v-if="qr" :src="qr" :alt="t('分流二维码','Routing QR code')" width="120" height="120">
    <div><p class="muted">{{current.targets.map(label).join(' → ')}}</p>
     <p class="url">{{link}}</p>
     <div class="actions"><button class="btn" @click="copy">{{t('复制链接','Copy link')}}</button><a class="btn" v-if="qr" :href="qr" download="routing.png">{{t('下载二维码','Download QR')}}</a></div>
    </div>
   </div>
   <p v-if="!current.enabled||!current.targets.some(known)" class="notice">{{t('链接当前不可访问。','The link is currently unavailable.')}}</p>
   <h3>{{t('点击分布','Clicks')}} · {{current.clicks}}</h3>
   <p class="muted">{{t('统计成功跳转次数。未提供可信地区信息时显示未知。','Successful redirects only. Missing region data appears as unknown.')}}</p>
   <div v-for="stat in current.stats" :key="stat.country+stat.target" class="stat"><span>{{label(stat.target)}}</span><span>{{stat.country==='ZZ'?t('未知','Unknown'):stat.country}}</span><b>{{stat.clicks}}</b></div>
   <details><summary>{{t('最近修改记录','Recent changes')}}</summary>
    <p v-for="rev in current.history" :key="rev.version">v{{rev.version}} · {{formatTime(rev.created_at)}} · {{rev.actor}} · {{rev.name}} · {{rev.enabled?t('启用','On'):t('停用','Off')}} · {{rev.targets.map(label).join(' → ')}}</p>
   </details>
  </article>
  <div v-else class="empty"><i class="ri-qr-code-line"></i><h3>{{t('用一个二维码连接多个账号','Connect accounts with one QR code')}}</h3><p class="muted">{{t('选择项目已有的可用目标，保存后即可下载二维码。','Choose an available destination, then save to download a QR code.')}}</p></div>
 </div>
</section>
</template>

<style scoped>
.diversion{height:100%;overflow:auto;overflow-wrap:anywhere;color:#263750;font-size:14px}
header,.actions,.share,.stat{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
h2,h3{margin:0 auto 0 0;font-size:18px}h3{font-size:16px}p{line-height:1.6}
.layout{display:grid;grid-template-columns:minmax(170px,25%) minmax(0,1fr);gap:24px;margin-top:20px}
aside{min-width:0}.field{width:100%}.entry{display:grid;gap:8px;border:1px solid #e5eaf1;text-align:left;background:white;width:100%;border-radius:9px;padding:13px;margin-top:9px;color:inherit;cursor:pointer;overflow-wrap:anywhere}
.entry.active{background:#f1f7ff;border-color:#5c95ef}
.entry i{display:inline-block;width:7px;height:7px;border-radius:50%;margin-right:6px;background:#94a3b8}.entry i.live{background:#13a879}
.share,.empty,fieldset{background:#f7f9fc;border:1px solid #e5ebf2;border-radius:12px;padding:16px;margin:15px 0}
.share div{min-width:0;flex:1}.share img{border:1px solid #e4eaf1;border-radius:8px}.url{user-select:all}
label{display:block;margin:12px 0}label .field{margin-top:8px}.empty{text-align:center;padding:44px 20px}.empty i{display:block;font-size:36px;margin-bottom:14px;color:#3579dc}
.stat,details{border-top:1px solid #e7ebf1;padding:12px 0}.stat span:first-child{flex:1}summary{cursor:pointer}.notice{color:#895313;background:#fff6e4;padding:10px}.actions a{text-decoration:none}
@media(max-width:720px){.layout{display:flex;flex-direction:column;gap:14px}.diversion{padding:14px}aside{max-height:210px;overflow:auto}.share{display:grid;justify-items:center}.share div{width:100%}.btn{height:auto;min-height:32px;white-space:normal}fieldset{min-width:0}}
</style>
