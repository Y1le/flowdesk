<script setup>
import { computed, ref, watch } from 'vue'
import { state, projectApi, t, formatTime } from './client'

const root = '/message-templates'
const owner = computed(() => state.project?.role === 'owner')
const statuses = computed(() => ({
  draft:t('本地草稿','Local draft'), pending:t('审核中','In review'), approved:t('已通过','Approved'),
  rejected:t('已驳回','Rejected'), paused:t('暂停','Paused'), disabled:t('已停用','Disabled')
}))
const types = computed(() => ({marketing:t('市场营销','Marketing'),utility:t('交易','Utility')}))
const headers = computed(() => ({none:t('无','None'),text:t('文本','Text'),image:t('图片','Image'),video:t('视频','Video'),document:t('文档','Document')}))
const blank = () => ({provider:'',space_id:'',account:'',status:'',q:''})
const filters = ref(blank()), rows = ref([]), total = ref(0), page = ref(1), selected = ref([])
const draft = ref(null), tags = ref(''), step = ref(1), deleting = ref(false)
const busy = ref(false), error = ref(''), success = ref(false)
const editable = computed(() => rows.value.filter(r => r.status === 'draft'))
const token = n => '{{'+n+'}}'
const pattern = /\{\{([1-9][0-9]?)\}\}/g
const variables = computed(() => {
  const body = draft.value?.body || ''
  let count = 0
  for (const match of body.matchAll(pattern)) {
    const index = Number(match[1])
    if (index > count+1) return -1
    count = Math.max(count,index)
  }
  for (const line of body.split('\n')) {
    const rest = line.replace(pattern,'')
    if (/[{}]/.test(rest) || (line.trim() && !rest.trim())) return -1
  }
  return count
})
const preview = computed(() => draft.value?.body.replace(pattern,(s,n)=>draft.value.examples[n-1] || s))
let epoch = 0, applied = '', original, request
async function run(fn) {
  if (busy.value || !owner.value) return
  const id = epoch
  busy.value = true
  error.value = ''
  success.value = false
  try {
    await fn(() => id === epoch)
  } catch(e) {
    if (epoch!==id) return
    error.value = e.status===409 ? t('模板已更改或锁定，请刷新后重试。','Template changed or locked. Refresh and try again.') :
      e.status===400 ? t('请检查名称、语言、参数示例及按钮格式。','Check the name, language, examples and buttons.') :
      t('操作未完成，请检查权限或稍后重试。','Request failed. Check access or retry.')
  } finally {
    if (epoch===id) busy.value = false
  }
}
async function load(valid,next=1) {
  const res = await projectApi(root+'?'+applied+'&page='+next)
  if (!valid()) return
  rows.value = res.items
  total.value = res.total
  page.value = next
  selected.value = []
  deleting.value = false
}
function search() {
  applied = new URLSearchParams(filters.value).toString()
  run(load)
}
function reset() {
  epoch++
  draft.value = null
  filters.value = blank()
  rows.value = selected.value = []
  total.value = 0
  busy.value = deleting.value = false
  error.value = ''
  search()
}
function open(row,copy=false) {
  original = copy ? null : row
  request = crypto.randomUUID()
  step.value = 1
  success.value = deleting.value = false
  error.value = ''
  const d = row ? JSON.parse(JSON.stringify(row.template)) : {
    name:'',provider:'',space_id:'',account:'',phone:'',category:'marketing',language:t('zh_CN','en'),
    header_type:'none',header:'',body:'',footer:'',button_type:'none'
  }
  if (copy) d.name = d.name.slice(0,123)+'_copy'
  tags.value = (d.tags || []).join(', ')
  d.examples ||= []
  d.buttons ||= []
  draft.value = d
}
function addButton() {
  const d = draft.value
  const kind = d.button_type==='quick_reply' ? 'reply' : d.buttons.some(b=>b.kind==='url') ? 'phone' : 'url'
  d.buttons.push({kind,text:'',value:''})
}
function buttonsChanged() {
  draft.value.buttons = []
  if (draft.value.button_type!=='none') addButton()
}
function save() {
  if (step.value===1) { step.value=2; return }
  if (variables.value<0 || !draft.value.body.trim()) return
  const template = {...draft.value,
    examples:draft.value.examples.slice(0,variables.value),
    tags:[...new Set(tags.value.split(/[,，]/).map(v=>v.trim()).filter(Boolean))]
  }
  const edit = original
  run(async valid => {
    if (edit) await projectApi(root+'/'+edit.id,'PATCH',{version:edit.version,template})
    else await projectApi(root,'POST',{request_id:request,template})
    if (!valid()) return
    draft.value = null
    success.value = true
    filters.value = blank()
    applied = ''
    await load(valid)
  })
}
function remove() {
  const items = editable.value.filter(r=>selected.value.includes(r.id)).map(({id,version})=>({id,version}))
  if (!items.length) return
  run(async valid => {
    await projectApi(root,'DELETE',{items})
    if (valid()) await load(valid,rows.value.length===items.length ? Math.max(1,page.value-1):page.value)
  })
}
watch([()=>state.project?.id,owner],reset,{immediate:true})
</script>

<template>
  <section class="card message-templates">
    <header class="hrow">
      <h3>{{t('WhatsApp 消息模板','WhatsApp message templates')}}</h3>
      <button v-if="owner && !draft" class="btn primary" :disabled="busy" @click="open()"><i class="ri-add-line"></i>{{t('新建模板','New template')}}</button>
    </header>
    <p v-if="!owner" role="alert">{{t('仅项目管理员可管理消息模板。','Only project owners can manage message templates.')}}</p>
    <template v-else>
      <p class="note">{{t('当前仅保存项目草稿。尚未接入授权服务商，无法提交审核、同步状态或发送消息。','Drafts stay in this project. Submission, review sync and sending require an authorized provider.')}}</p>
      <p v-if="error" role="alert">{{error}}</p>
      <p v-if="success" role="status">{{t('本地草稿已保存。','Local draft saved.')}}</p>
      <template v-if="!draft">
        <form class="hrow filters" @submit.prevent="search">
          <input class="field" v-model="filters.provider" :placeholder="t('服务商','Provider')" maxlength="80">
          <input class="field" v-model="filters.space_id" :placeholder="t('WABA / 空间 ID','WABA / space ID')" maxlength="80">
          <input class="field" v-model="filters.account" :placeholder="t('账号或电话','Account or phone')" maxlength="100">
          <select class="field" v-model="filters.status" :aria-label="t('审核状态','Review status')">
            <option value="">{{t('全部审核状态','All statuses')}}</option>
            <option v-for="(label,id) in statuses" :key="id" :value="id">{{label}}</option>
          </select>
          <input class="field" type="search" v-model="filters.q" :placeholder="t('名称、标签或正文','Name, tag or body')" maxlength="160">
          <button class="btn" :disabled="busy">{{t('搜索','Search')}}</button>
          <button type="button" class="btn" :disabled="busy" @click="reset">{{t('重置','Reset')}}</button>
        </form>
        <div class="hrow toolbar">
          <button type="button" v-if="!deleting" class="btn" :disabled="busy || !selected.length" @click="deleting=true">{{t('批量删除','Delete selected')}} ({{selected.length}})</button>
          <template v-else>
            <button class="btn danger" :disabled="busy || !selected.length" @click="remove">{{t('确认删除草稿','Confirm deletion')}} ({{selected.length}})</button>
            <button class="btn" :disabled="busy" @click="deleting=false">{{t('取消','Cancel')}}</button>
          </template>
          <span>{{t('共 '+total+' 条',total+' templates')}}</span>
        </div>
        <div class="scroll">
          <table>
            <thead><tr>
              <th><input type="checkbox" :aria-label="t('选中本页草稿','Select drafts on page')" :disabled="!editable.length || deleting" :checked="!!editable.length && selected.length===editable.length" @change="selected=$event.target.checked?editable.map(r=>r.id):[]"></th>
              <th>{{t('名称','Name')}}</th><th>{{t('服务商','Provider')}}</th><th>{{t('电话','Phone')}}</th><th>{{t('类型','Type')}}</th>
              <th>{{t('正文','Body')}}</th><th>{{t('语言','Language')}}</th><th>{{t('审核状态','Status')}}</th><th>{{t('创建人 / 时间','Created by / date')}}</th><th>{{t('操作','Actions')}}</th>
            </tr></thead>
            <tbody><tr v-for="row in rows" :key="row.id">
              <td><input type="checkbox" v-model="selected" :value="row.id" :aria-label="row.template.name" :disabled="row.status!=='draft' || deleting"></td>
              <td><b>{{row.template.name}}</b><small>{{row.template.tags?.join(' · ')}}</small></td>
              <td>{{row.template.provider || '—'}}<small>{{row.template.space_id}}</small></td>
              <td>{{row.template.phone || '—'}}<small>{{row.template.account}}</small></td>
              <td>{{types[row.template.category]}}</td><td class="body">{{row.template.body}}</td>
              <td>{{row.template.language}}</td><td>{{statuses[row.status]}}</td><td>{{row.author}}<small>{{formatTime(row.created_at)}}</small></td>
              <td><div class="hrow">
                <button class="btn" v-if="row.status==='draft'" :disabled="busy" @click="open(row)">{{t('编辑','Edit')}}</button>
                <button class="btn" :disabled="busy" @click="open(row,true)">{{t('复制','Copy')}}</button>
              </div></td>
            </tr></tbody>
          </table>
        </div>
        <p class="empty" v-if="!busy && !rows.length && !error">{{t('暂无符合条件的消息模板','No matching templates')}}</p>
        <footer v-if="total>20" class="hrow">
          <button class="btn" :disabled="busy||page<=1" @click="run(ok=>load(ok,page-1))">{{t('上一页','Previous')}}</button>
          {{page}} / {{Math.ceil(total/20)}}
          <button class="btn" :disabled="busy||page*20>=total" @click="run(ok=>load(ok,page+1))">{{t('下一页','Next')}}</button>
        </footer>
      </template>
      <div class="wizard" v-else>
        <form @submit.prevent="save">
          <div class="hrow steps"><b :class="{active:step===1}">1 · {{t('申请信息','Application')}}</b><i class="ri-arrow-right-s-line"></i><b :class="{active:step===2}">2 · {{t('模板内容','Content')}}</b></div>
          <template v-if="step===1">
            <label>{{t('模板名称','Template name')}}<input class="field" v-model="draft.name" required maxlength="128" pattern="[a-z0-9_]+" placeholder="order_ready"></label>
            <small>{{t('仅限小写英文字母、数字和下划线。','Use lowercase letters, numbers and underscores only.')}}</small>
            <label>{{t('标签（逗号分隔）','Tags, comma separated')}}<input class="field" v-model="tags"></label>
            <div class="grid">
              <label>{{t('服务商','Provider')}}<input class="field" v-model="draft.provider" maxlength="80"></label>
              <label>{{t('WABA / 空间 ID','WABA / space ID')}}<input class="field" v-model="draft.space_id" maxlength="80"></label>
              <label>{{t('申请账号','Account')}}<input class="field" v-model="draft.account" maxlength="100"></label>
              <label>{{t('电话号码','Phone number')}}<input type="tel" class="field" v-model="draft.phone" maxlength="16" placeholder="+12025550100"></label>
            </div>
            <small>{{t('账号信息可暂留空。仅填标识，不要填写密钥或令牌。','Account identifiers are optional. Never enter secrets or tokens.')}}</small>
            <label>{{t('模板类型','Category')}}<select v-model="draft.category" class="field"><option v-for="(label,key) in types" :key="key" :value="key">{{label}}</option></select></label>
          </template>
          <template v-else>
            <div class="grid">
              <label>{{t('页头','Header')}}<select class="field" v-model="draft.header_type" @change="draft.header=''"><option v-for="(label,key) in headers" :key="key" :value="key">{{label}}</option></select></label>
              <label>{{t('语言代码','Language code')}}<input class="field" v-model="draft.language" list="message-languages" required maxlength="7"></label>
            </div>
            <datalist id="message-languages"><option v-for="lang in ['zh_CN','zh_TW','en','en_US','es','pt_BR','fr','de','ar']" :key="lang" :value="lang"></option></datalist>
            <label v-if="draft.header_type==='text'">{{t('页头文字','Header text')}}<input class="field" v-model="draft.header" required maxlength="60"></label>
            <small v-else-if="draft.header_type!=='none'">{{t('草稿仅保留媒体类型，未上传媒体。','Only the media type is stored. No media has been uploaded.')}}</small>
            <label>{{t('正文','Body')}} · {{Array.from(draft.body).length}} / 1024<textarea class="field" rows="6" v-model="draft.body" maxlength="1024" required></textarea></label>
            <button class="btn" type="button" :disabled="variables<0 || variables>=99 || draft.body.length+6>1024" @click="draft.body+=token(variables+1)">{{t('添加参数','Add parameter')}}</button>
            <p role="alert" v-if="variables<0">{{t('参数从 1 开始连续编号，每行不能只有参数。','Number placeholders from 1 without gaps. Each parameter line needs other text.')}}</p>
            <label v-for="n in Math.max(0,variables)" :key="n">{{token(n)}} {{t('参数示例','Example')}}<input v-model="draft.examples[n-1]" class="field" maxlength="160" required></label>
            <label>{{t('页脚','Footer')}} · {{Array.from(draft.footer).length}} / 60<input class="field" v-model="draft.footer" maxlength="60"></label>
            <label>{{t('按钮','Buttons')}}<select class="field" v-model="draft.button_type" @change="buttonsChanged">
              <option value="none">{{t('无','None')}}</option><option value="cta">{{t('行动号召','Call to action')}}</option><option value="quick_reply">{{t('快速回复','Quick replies')}}</option>
            </select></label>
            <div class="hrow controls" v-for="(b,i) in draft.buttons" :key="i">
              <select class="field" v-if="b.kind!=='reply'" v-model="b.kind" @change="b.value=''"><option value="url">{{t('访问网站','Website')}}</option><option value="phone">{{t('拨打电话','Call')}}</option></select>
              <input class="field" v-model="b.text" maxlength="25" :placeholder="t('按钮名称','Button label')" required>
              <input class="field" v-if="b.kind!=='reply'" v-model="b.value" :type="b.kind==='url'?'url':'tel'" :placeholder="b.kind==='url'?'https://…':'+12025550100'" required>
              <button type="button" v-if="draft.buttons.length>1" class="btn" @click="draft.buttons.splice(i,1)">{{t('移除','Remove')}}</button>
            </div>
            <button type="button" class="btn" v-if="draft.button_type!=='none' && draft.buttons.length<(draft.button_type==='cta'?2:3)" @click="addButton">{{t('添加按钮','Add button')}}</button>
          </template>
          <footer class="hrow">
            <button type="button" class="btn" :disabled="busy" @click="draft=null;error=''">{{t('取消','Cancel')}}</button>
            <button type="button" class="btn" v-if="step===2" :disabled="busy" @click="step=1">{{t('上一步','Back')}}</button>
            <button class="btn primary" :disabled="busy || step===2 && variables<0">{{step===1?t('下一步','Next'):t('保存草稿','Save draft')}}</button>
          </footer>
        </form>
        <aside>
          <b>{{t('手机预览','Mobile preview')}}</b>
          <div class="phone">
            <div class="bubble">
              <strong v-if="draft.header_type==='text'">{{draft.header}}</strong>
              <div class="media" v-else-if="draft.header_type!=='none'">{{headers[draft.header_type]}}</div>
              <div class="body">{{preview || t('正文预览','Body preview')}}</div>
              <small>{{draft.footer}}</small>
              <div class="reply" v-for="(button,i) in draft.buttons" :key="i">{{button.text || t('按钮','Button')}}</div>
            </div>
          </div>
        </aside>
      </div>
      <p v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
    </template>
  </section>
</template>

<style scoped>
.message-templates { min-width:0; font-size:14px; color:#304158; overflow-wrap:anywhere }
header,.toolbar { justify-content:space-between }
h3 { margin:0 }
p,small { line-height:1.6; color:#65738b }
small { display:block }
.note { padding:10px 12px; background:#f2f6fd; border-radius:8px }
.toolbar { margin:14px 0 }
.filters .field { max-width:185px; flex:1 1 135px }
.scroll { overflow:auto }
table { border-collapse:collapse; width:100%; text-align:left; white-space:nowrap }
th,td { padding:13px 11px; border-bottom:1px solid #edf0f5 }
th { font-weight:500; background:#f5f8fc }
td:not(:first-child) { max-width:240px; min-width:95px; white-space:normal }
td.body { min-width:195px }
td:last-child { min-width:148px }
.body { white-space:pre-wrap; margin:8px 0 }
.empty { padding:36px 0; text-align:center }
footer { margin-top:18px; justify-content:flex-end }
.wizard { display:grid; grid-template-columns:minmax(0,1fr) minmax(235px,300px); gap:28px }
.steps { margin-bottom:18px; color:#77879e }
.active { color:var(--blue) }
label { display:grid; gap:6px; margin:12px 0 }
.grid { display:grid; gap:0 12px; grid-template-columns:repeat(auto-fit,minmax(min(175px,100%),1fr)) }
.controls { margin:10px 0 }
.controls .field { flex:1 1 115px }
textarea { resize:vertical }
aside { text-align:center }
.phone { text-align:left; background:#e7ede8; border:6px solid #344058; border-radius:24px; min-height:340px; max-width:300px; margin:14px auto; padding:23px 12px }
.bubble { background:white; padding:13px; border-radius:4px 14px 14px; box-shadow:0 1px 3px #28384d18 }
.media,.reply { text-align:center; padding:9px; margin-top:6px }
.media { background:#edf1f5; border-radius:8px }
.reply { color:#116f89; border-top:1px solid #e7ebf1 }
.danger,[role="alert"] { color:#ad3025 }
@media(max-width:850px){ .wizard { grid-template-columns:minmax(0,1fr) } .message-templates { padding:12px } }
</style>
