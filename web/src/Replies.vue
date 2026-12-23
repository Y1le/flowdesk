<script setup>
import { ref, computed, watch } from 'vue'
import { state, t, projectApi, formatTime, toast } from './client.js'
import ChatDialog from './ChatDialog.vue'
import { chatError } from './chatCommon.js'

const rows = ref([])
const libraries = ref([])
const libraryID = ref('default')
const loading = ref(true)
const loadError = ref('')
const mode = ref('')
const selection = ref({})
const file = ref()
const busy = ref(false)
const query = ref('')
const category = ref('')
const error = ref('')
const page = ref(1)
const pageSize = ref(20)
const owner = computed(() => state.project?.role === 'owner')
const libraryName = lib => lib.id === 'default' ? t('默认话术库','Default library') : lib.name
const current = computed(() => libraries.value.find(lib => lib.id === libraryID.value))
const replies = computed(() => rows.value.filter(row => row.library_id === libraryID.value))
const categories = computed(() => [...new Set(replies.value.map(row => row.category).filter(Boolean))])
const visible = computed(() => {
  const term = query.value.trim().toLowerCase()
  return replies.value.filter(row => (!category.value || category.value === row.category)
    && [row.title,row.body].some(x => x.toLowerCase().includes(term)))
})
const pageCount = computed(() => Math.max(1, Math.ceil(visible.value.length / pageSize.value)))
const paged = computed(() => visible.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const titles = computed(() => ({
  view:selection.value.title, delete:t('删除话术','Delete reply'), edit:t('编辑话术','Edit reply'),
  create:t('添加话术','New reply'), library:t('添加话术库','New library'),
  transfer:t('导入/导出','Import/export'), sync:t('同步到知识库','Sync to knowledge base'),
  ai:t('AI智能导入','AI import')
}))
const labels = computed(() => ({
  ai:selection.value.items ? t('确认导入','Import reviewed replies') : t('生成预览','Preview'),
  delete:t('删除','Delete'), transfer:t('导入 CSV','Import CSV'), sync:t('确认同步','Sync now')
}))
let fetchNumber = 0

function failure(e) {
  const errors = {
    'AI reply import is not authorized':'项目未开通话术智能导入，未调用服务商。',
    'Invalid reply import text or consent':'请先确认授权，检查文字和敏感信息。',
    'Invalid reply candidates':'服务商未返回有效的话术，请检查来源内容。',
    'Duplicate library name':'已有同名话术库',
    'Invalid library name':'请输入 1 至 64 个字符的库名',
    'Reply library not found':'话术库不存在，请刷新',
    'Duplicate reply title':'当前话术库已有同名标题，请检查后重试',
    'Invalid reply CSV':'请检查 CSV 表头、行数和字段内容。未导入任何话术。',
    'Knowledge entry edited since last sync':'知识条目已被单独修改。此次同步已取消，请在知识库核对内容。'
  }
  return errors[e.message] ? t(errors[e.message],e.message) : chatError(e)
}

async function refresh() {
  const n = ++fetchNumber
  try {
    const [libs,data] = await Promise.all([projectApi('/replies/libraries'),projectApi('/replies')])
    if (fetchNumber !== n) return
    libraries.value = libs
    rows.value = data
    if (!current.value) libraryID.value = 'default'
    if (category.value && !categories.value.includes(category.value)) category.value = ''
    loadError.value = ''
  } catch (e) {
    if (fetchNumber === n) {
      rows.value = []
      libraries.value = []
      loadError.value = failure(e)
    }
  } finally {
    if (fetchNumber === n) loading.value = false
  }
}

function open(action, reply = {title:'',category:category.value,body:'',library_id:libraryID.value}) {
  selection.value = {...reply}
  file.value = null
  mode.value = action
  error.value = ''
}

function download(csv, filename) {
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob([csv], {type:'text/csv;charset=utf-8'}))
  link.download = filename + '.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href),5000)
}

async function save(action) {
  if (!owner.value || busy.value) return
  const project = state.project.id
  const {id,title,body,category:group,version,library_id} = selection.value
  const path = '/replies/libraries/' + libraryID.value + '/'
  busy.value = true
  error.value = ''
  try {
    let message
    if (action === 'library') {
      const lib = await projectApi('/replies/libraries','POST',{name:selection.value.name})
      libraryID.value = lib.id
      message = t('话术库已添加','Library created')
    } else if (action === 'export') {
      const data = await projectApi(path + 'export','POST',{})
      download(data.csv,libraryName(current.value))
      return
    } else if (action === 'ai') {
      if (!selection.value.items) {
        const data = await projectApi(path+'ai-import','POST',{text:body,consent:!!selection.value.consent})
        if (state.project?.id === project) selection.value.items = data.items
        return
      }
      const {count} = await projectApi(path+'reviewed','POST',{items:selection.value.items})
      message = t('已导入 '+count+' 条话术',count+' replies imported')
    } else if (action === 'transfer') {
      let csv
      try {
        if (!file.value || file.value.size > 256 * 1024) throw new Error()
        csv = new TextDecoder('utf-8',{fatal:true}).decode(await file.value.arrayBuffer())
      } catch {
        error.value = t('请选择不超过 256 KB 的 UTF-8 CSV 文件','Choose a UTF-8 CSV file up to 256 KB')
        return
      }
      if (state.project?.id !== project) return
      const {count} = await projectApi(path + 'import','POST',{csv})
      message = t('已导入 ' + count + ' 条话术',count + ' replies imported')
    } else if (action === 'sync') {
      const {count} = await projectApi(path + 'sync','POST',{enabled:!!selection.value.enabled})
      message = count ? t('已同步 ' + count + ' 条话术',count + ' replies synced') : t('没有需要同步的更改','No changes to sync')
    } else {
      const remove = action === 'delete'
      await projectApi('/replies' + (id ? '/' + id : ''),remove ? 'DELETE' : id ? 'PUT' : 'POST',
        remove ? {version} : {title,body,category:group,version,library_id})
      message = remove ? t('话术已删除','Reply deleted') : t('已保存话术','Reply saved')
      if (!remove) libraryID.value = library_id
    }
    mode.value = ''
    toast(message)
    await refresh()
  } catch (e) {
    error.value = failure(e)
    if (e.status === 409 || e.status === 403) refresh()
  } finally {
    busy.value = false
  }
}

watch(libraryID,() => { query.value = ''; category.value = ''; page.value = 1 })
watch([query,category,pageSize],() => { page.value = 1 })
watch(pageCount,n => { page.value = Math.min(page.value,n) })
watch(() => state.version,refresh)
watch(() => state.project?.id,() => {
  rows.value = []
  libraries.value = []
  mode.value = ''
  libraryID.value = 'default'
  query.value = category.value = ''
  loading.value = true
  refresh()
},{immediate:true})
</script>

<template>
  <section class="reply-page">
    <aside class="libraries">
      <div class="reply-title"><h2>{{ t('公共话术库','Shared replies') }}</h2></div>
      <nav :aria-label="t('话术库','Libraries')">
        <button v-for="lib in libraries" :key="lib.id" type="button" :aria-pressed="lib.id===libraryID" @click="libraryID=lib.id">
          <i class="ri-folder-2-line"></i>{{ libraryName(lib) }}
        </button>
        <button v-if="owner" type="button" class="new-library" @click="open('library')">
          <i class="ri-add-line"></i>{{ titles.library }}
        </button>
      </nav>
    </aside>
    <div class="content">
      <div class="query-bar">
        <select v-model="category" class="field" :aria-label="t('分类','Category')">
          <option value="">{{ t('全部分类','All categories') }}</option>
          <option v-for="group in categories" :key="group">{{ group }}</option>
        </select>
        <input v-model="query" type="search" class="field" :placeholder="t('搜索话术标题/内容','Search title or content')">
        <button class="btn" :aria-label="t('刷新','Refresh')" @click="refresh"><i class="ri-refresh-line"></i></button>
        <div v-if="owner" class="actions">
          <button class="btn" :disabled="!replies.length" @click="open('sync')"><i class="ri-book-open-line"></i>{{ titles.sync }}</button>
          <button class="btn primary" :disabled="!current" @click="open('create')"><i class="ri-add-line"></i>{{ titles.create }}</button>
          <button class="btn" :disabled="!current" @click="open('transfer')"><i class="ri-arrow-up-down-line"></i>{{ titles.transfer }}</button>
          <button class="btn" @click="open('ai')"><i class="ri-sparkling-line"></i>{{ titles.ai }}</button>
        </div>
      </div>
      <div class="library">
        <div class="reply-row heading">
          <span>{{ t('话术标题','Title') }}</span>
          <span>{{ t('话术内容','Reply') }}</span>
          <span>{{ t('分类','Category') }}</span>
          <span>{{ t('最近编辑人','Edited by') }}</span>
          <span>{{ t('操作','Actions') }}</span>
        </div>
        <div v-for="row in paged" :key="row.id" class="reply-row">
          <b>{{ row.title }}</b>
          <span class="body">{{ row.body }}</span>
          <span>{{ row.category || '—' }}</span>
          <span>{{ row.editor }}<small>{{ formatTime(row.updated_at) }}</small></span>
          <span class="ops">
            <button class="link" @click="open('view',row)">{{ t('查看','View') }}</button>
            <template v-if="owner">
              <button class="link" @click="open('edit',row)">{{ t('编辑','Edit') }}</button>
              <button class="link danger" @click="open('delete',row)">{{ t('删除','Delete') }}</button>
            </template>
          </span>
        </div>
        <div v-if="!visible.length" class="blank">
          <i class="ri-bookmark-3-line"></i>
          <p>{{ loadError || (loading ? t('加载中','Loading') : replies.length ? t('没有匹配的话术','No matching replies') : t('暂无数据','No data')) }}</p>
        </div>
      </div>
      <div class="pagination">
        <span>{{ t('总数: ','Total: ') }}{{ visible.length }}</span>
        <button class="btn" :disabled="page<=1" :aria-label="t('上一页','Previous page')" @click="page--"><i class="ri-arrow-left-s-line"></i></button>
        <span class="page-number" aria-current="page">{{ page }}</span>
        <button class="btn" :disabled="page>=pageCount" :aria-label="t('下一页','Next page')" @click="page++"><i class="ri-arrow-right-s-line"></i></button>
        <select v-model.number="pageSize" class="field" :aria-label="t('每页条数','Page size')">
          <option v-for="n in [20,50,100]" :key="n" :value="n">{{ n }}{{ t('条/页',' / page') }}</option>
        </select>
      </div>
      <p class="help">{{ t('全项目成员可在聊天中插入话术，确认后再发送。','Every member can insert a reply into a chat draft and review it before sending.') }}</p>
    </div>
    <ChatDialog v-if="mode" :title="titles[mode]" @dismiss="!busy && (mode='')">
      <div v-if="mode==='view'" class="full-text">{{ selection.body }}</div>
      <form v-else class="reply-form" @submit.prevent="save(mode)">
        <label v-if="mode==='library'">{{ t('话术库名称','Library name') }}
          <input v-model.trim="selection.name" class="field" required maxlength="64">
        </label>
        <template v-else-if="mode==='ai'">
          <div class="help">{{current && libraryName(current)}}</div>
          <template v-if="!selection.items">
            <label>{{t('粘贴需要整理的公开话术','Paste approved public text')}}
              <textarea v-model.trim="selection.body" :disabled="busy" rows="7" required maxlength="16000"></textarea>
            </label>
            <label class="inline"><input type="checkbox" v-model="selection.consent" required :disabled="busy">{{t('同意将上述文字发给项目已授权的服务商生成预览，已移除个人信息和密钥。','Allow the authorized provider to process this text. I removed personal data and secrets.')}}</label>
          </template>
          <template v-else>
            <div class="help">{{t('核对标题、分类和正文后确认导入。','Review titles, categories and reply text before importing.')}}</div>
            <fieldset v-for="(item,i) in selection.items" :key="i" :disabled="busy">
              <legend>{{i+1}} / {{selection.items.length}}</legend>
              <label>{{t('话术标题','Title')}}<input class="field" required maxlength="100" v-model.trim="item.title"></label>
              <label>{{t('分类','Category')}}<input class="field" maxlength="64" v-model.trim="item.category"></label>
              <label>{{t('话术内容','Reply')}}<textarea rows="3" required maxlength="5000" v-model.trim="item.body"></textarea></label>
              <button class="link" type="button" @click="selection.items.splice(i,1)">{{t('移除','Remove')}}</button>
            </fieldset>
            <button type="button" class="link" :disabled="busy" @click="selection.items=null">{{t('返回原文','Back to source')}}</button>
          </template>
        </template>
        <template v-else-if="mode==='transfer'">
          <div class="transfer-line">
            <strong>{{ current && libraryName(current) }}</strong>
            <button type="button" class="btn" :disabled="busy || !replies.length" @click="save('export')">
              <i class="ri-download-2-line"></i>{{ t('导出全库 CSV','Export library CSV') }}
            </button>
          </div>
          <label>{{ t('导入 UTF-8 CSV 文件','Import a UTF-8 CSV file') }}
            <input type="file" accept=".csv,text/csv" required :disabled="busy" @change="file=$event.target.files[0]">
          </label>
          <div class="help">
            {{ t('每次最多 500 条、256 KB。遇到同名标题或格式错误将取消整批导入。','Up to 500 replies and 256 KB. A duplicate title or invalid row cancels the entire import.') }}
            <button type="button" class="link" @click="download('\uFEFF'+t('话术标题,话术内容,分类','title,body,category')+'\r\n','replies-template')">{{ t('下载模板','Download template') }}</button>
          </div>
        </template>
        <template v-else-if="mode==='sync'">
          <div>{{ t('将当前话术库的全部话术同步到同名知识库','Sync the entire library to FAQs in the knowledge base named') }}「{{ current?.name }}」</div>
          <div class="help">{{ t('新条目默认停用。已有条目保持启用状态不变。若知识条目已被单独编辑，将取消本次同步。删除话术会保留已同步的知识条目。','New FAQs start disabled. Existing FAQs keep their status. Separate edits in the knowledge base cancel this sync. Deleting a reply keeps its FAQ.') }}</div>
          <label class="inline"><input v-model="selection.enabled" type="checkbox">{{ t('立即启用新增条目','Enable new FAQs immediately') }}</label>
        </template>
        <p v-else-if="mode==='delete'">{{ t('确定删除这条共享话术吗？','Delete this reply for all members?') }} {{ selection.title }}</p>
        <template v-else>
          <label v-if="libraries.length>1">{{ t('话术库','Library') }}
            <select v-model="selection.library_id" class="field"><option v-for="lib in libraries" :key="lib.id" :value="lib.id">{{ libraryName(lib) }}</option></select>
          </label>
          <label>{{ t('话术标题','Title') }}<input v-model.trim="selection.title" class="field" required maxlength="100"></label>
          <label>{{ t('分类','Category') }}<input v-model.trim="selection.category" list="reply-groups" class="field" maxlength="64" :placeholder="t('输入或选择分类','Type or choose a category')"></label>
          <datalist id="reply-groups"><option v-for="g in categories" :key="g">{{ g }}</option></datalist>
          <label>{{ t('话术内容','Reply') }}<textarea v-model="selection.body" rows="6" required maxlength="5000"></textarea></label>
        </template>
        <p v-if="error" class="danger" role="alert">{{ error }}</p>
        <div class="form-buttons">
          <button type="button" class="btn" :disabled="busy" @click="mode=''">{{ t('取消','Cancel') }}</button>
          <button type="submit" class="btn primary" :class="{deleting:mode==='delete'}" :disabled="busy || (mode==='transfer' && !file) || (mode==='ai' && selection.items?.length===0)">{{ labels[mode] || t('保存','Save') }}</button>
        </div>
      </form>
    </ChatDialog>
  </section>
</template>

<style scoped>
fieldset { border:1px solid #dfE6ef; border-radius:8px; min-width:0; display:grid; gap:10px }
fieldset .link { justify-self:end }
.reply-page{height:100%;display:grid;grid-template-columns:190px minmax(0,1fr);min-width:0;background:#fff;border-radius:14px;color:#1e293b;overflow:auto;font-size:14px}
.reply-title,.query-bar,.form-buttons,.ops,.pagination,.transfer-line,.actions,.reply-form label.inline{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.libraries{border-right:1px solid #e6ebf2;padding:20px 12px;min-width:0}
.reply-title{padding:0 8px 18px}
.libraries nav{display:grid;gap:4px}
.libraries button{font:inherit;display:flex;align-items:center;gap:8px;padding:10px 8px;text-align:left;color:#475569;border:0;border-radius:8px;background:none;cursor:pointer;overflow-wrap:anywhere}
.libraries button:hover{background:#f8fafc}
.libraries button[aria-pressed=true]{color:#1d4ed8;background:#eff6ff}
.libraries button.new-library{color:#2563eb}
.content{padding:20px;min-width:0}
.actions{margin-left:auto}
.pagination{justify-content:flex-end;margin-top:18px}
.pagination .field{width:auto}
.pagination .btn,.page-number{padding:0 7px;min-width:32px;line-height:30px;text-align:center}
.page-number{border:1px solid #2563eb;color:#2563eb;border-radius:6px}
.transfer-line{justify-content:space-between;border-bottom:1px solid #e6ebf2;padding-bottom:14px}
.reply-form input[type=file],.reply-form .field{max-width:100%}
.reply-form label{min-width:0}
.reply-title h2{font-size:18px;font-weight:600;margin:0}
.query-bar{margin:0 0 18px}
.query-bar input{width:min(220px,100%)}
.query-bar select{max-width:160px;width:auto}
.library{border:1px solid #e6ebf2;border-radius:10px;overflow:hidden}
.reply-row{display:grid;grid-template-columns:1.1fr 2fr 1fr 1.15fr minmax(116px,.9fr);gap:16px;align-items:center;padding:14px 18px;line-height:1.6;border-bottom:1px solid #ecf0f5;font-size:13px;overflow-wrap:anywhere}
.reply-row:last-child{border-bottom:none}
.reply-row small{color:#64748b;display:block}
.heading{background:#f8fafc;color:#475569;font-weight:600}
.body{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;overflow:hidden}
.full-text,.reply-form{white-space:pre-wrap;overflow-wrap:anywhere;line-height:1.6}
.link{font:inherit;color:#2563eb;border:0;padding:0;cursor:pointer;background:none}
.link:hover{text-decoration:underline}
.danger{color:#dc2626}
.form-buttons .deleting{background:#dc2626;border-color:#dc2626}
.blank{color:#64748b;text-align:center;padding:60px 0}
.blank i{font-size:30px;color:#aebacf}
.help{color:#64748b;font-size:13px}
.reply-form,.reply-form label{display:grid;gap:8px}
.reply-form{gap:15px;white-space:normal}
.reply-form textarea{border-radius:8px;padding:10px 12px;border:1px solid #dce2ed;resize:vertical;font:inherit}
.form-buttons{justify-content:flex-end}
@media(max-width:1024px){
 .reply-page{display:block}
 .libraries{padding:14px;border:0;border-bottom:1px solid #e6ebf2}
 .libraries nav{display:flex;overflow-x:auto}
 .libraries button{white-space:nowrap}
 .reply-title{padding:0 0 8px}
 .content{padding:14px}
 .actions{margin-left:0}
 .query-bar input{flex:1;min-width:120px}
 .heading{display:none}
 .reply-row:not(.heading){grid-template-columns:1fr 1fr;gap:8px;padding:14px}
 .reply-row b,.body,.ops{grid-column:1/-1}
 .ops{gap:18px}
}
</style>
