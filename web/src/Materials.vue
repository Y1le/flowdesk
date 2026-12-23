<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { state, t, projectApi, formatTime, api } from './client'

const root = '/materials'
const owner = computed(() => state.project?.role === 'owner')
const data = ref({items:[],categories:[],libraries:[],total:0})
const category = ref(''), kind = ref(''), query = ref(''), page = ref(1)
const picked = ref([])
const selected = computed(() => data.value.items.filter(row => picked.value.includes(row.id)))
const all = computed(() => !!data.value.items.length && selected.value.length === data.value.items.length)
const action = ref(''), draft = ref({}), file = ref(null), busy = ref(false)
const progress = ref(0), error = ref(''), notice = ref('')
const types = computed(() => ({image:t('图片','Image'),video:t('视频','Video'),file:t('文件','File')}))
const formats = {image:'.jpg,.jpeg,.png,.gif',video:'.mp4',file:'.txt,.md,.pdf'}
const download = id => '/api/projects/'+state.project.id+root+'/'+id+'/download'
const bytes = n => n < 1024 ? n+' B' : n < 1048576 ? (n/1024).toFixed(1)+' KiB' : (n/1048576).toFixed(1)+' MiB'
let epoch = 0, applied = ''
function close() {
  action.value = ''
  file.value = null
  draft.value = {}
  error.value = ''
  progress.value = 0
}
async function run(fn) {
  if (busy.value) return
  const id = epoch
  busy.value = true
  error.value = notice.value = ''
  try {
    await fn(() => id === epoch)
  } catch (e) {
    if (id !== epoch) return
    error.value = e.message === 'Material storage full' ? t('项目素材存储已满。','Project storage is full.') :
      e.status === 409 ? t('素材或知识库版本已更新，请刷新。','The material or knowledge version changed. Refresh to continue.') :
      e.status === 415 ? t('内容与允许的文件格式不符，请检查文件。','The file content does not match an allowed format.') :
      e.status === 400 ? t('请检查文件名、字段长度和敏感信息。','Check filenames, field lengths and sensitive content.') :
      t('操作失败，请检查权限或稍后重试。','Request failed. Check permissions or retry.')
  } finally {
    if (id === epoch) busy.value = false
  }
}
async function load(valid,next=1) {
  const res = await projectApi(root+'?'+applied+'&page='+next)
  if (!valid()) return
  picked.value = []
  data.value = res
  page.value = next
}
function filters() {
  const params = new URLSearchParams({q:query.value.trim(),kind:kind.value})
  if (category.value === '-') params.set('uncategorized','true')
  else if (category.value) params.set('category',category.value.slice(1))
  applied = params.toString()
}
function search() {
  filters()
  run(load)
}
function reset() {
  epoch++
  picked.value = []
  close()
  busy.value = false
  data.value = {items:[],categories:[],libraries:[],total:0}
  query.value = kind.value = category.value = ''
  search()
}
function open(mode,row={}) {
  close()
  notice.value = ''
  action.value = mode
  draft.value = {name:'',description:'',category:category.value.slice(1),...row,delete_knowledge:false}
}
function batch(mode) {
  const rows = selected.value
  const shared = rows[0]?.library
  open(mode,{
    library:shared && rows.every(row => row.library === shared) ? shared : '',
    items:rows.map(({id,name,version,description,library}) => ({id,name,version,text:description,library}))
  })
}
function chooseFile(event) {
  const selected = event.target.files?.[0]
  if (!selected) return
  if (!selected.size || selected.size>20*1024*1024 || !formats[draft.value.kind].split(',').some(ext => selected.name.toLowerCase().endsWith(ext))) {
    error.value = t('请选择支持的非空文件，最大 20 MiB。','Select a supported nonempty file up to 20 MiB.')
    file.value = null
    event.target.value = ''
    return
  }
  error.value = ''
  file.value = selected
  draft.value.name = selected.name.replace(/\.[^.]+$/, '').slice(0,160)
}
function readChunk(blob) {
  return new Promise((resolve,reject) => {
    const reader = new FileReader()
    reader.onerror = () => reject(reader.error)
    reader.onload = () => resolve(reader.result.split(',')[1])
    reader.readAsDataURL(blob)
  })
}
async function upload(valid,fields) {
  const source = file.value
  const path = '/api/projects/'+state.project.id+root
  const upload = await projectApi(root,'POST',{...fields,filename:source.name,size:source.size})
  let offset = 0
  try {
    while (offset < source.size && valid()) {
      const data = await readChunk(source.slice(offset,offset+upload.chunk_size))
      if (!valid()) break
      const res = await projectApi(root+'/'+upload.id+'/chunk','PUT',{offset,data})
      offset = res.offset
      if (valid()) progress.value = Math.round(100*offset/source.size)
    }
  } finally {
    if (offset < source.size) await api(path+'/'+upload.id,'DELETE',{version:0}).catch(()=>{})
  }
}
function sync(row) {
  open('sync',row)
  draft.value.text = row.description
  draft.value.library = row.library || ''
  if (!['txt','md'].includes(row.format)) return
  run(async valid => {
    if (row.size>64000) {
      notice.value = t('文件较长，请手动填写需同步的内容。','Long file. Enter the text to publish manually.')
      return
    }
    const response = await fetch(download(row.id),{credentials:'same-origin'})
    if (!response.ok) throw new Error()
    const text = await response.text()
    if (!valid()) return
    if (text.length<=16000) draft.value.text = text
    else notice.value = t('文件较长，请手动填写需同步的内容。','Long file. Enter the text to publish manually.')
  })
}
function save() {
  run(async valid => {
    const {id,name,description,category:group,version,library,text,delete_knowledge} = draft.value
    const fields = {name,description,category:group}
    const endpoint = root+'/'+id
    switch(action.value) {
      case 'batchSync':
      case 'batchDelete': {
        const sync = action.value === 'batchSync'
        const items = draft.value.items.map(({id,version,text}) => sync ? {id,version,text} : {id,version})
        const payload = {action:sync ? 'sync' : 'delete',items,library}
        if (new Blob([JSON.stringify(payload)]).size > 1048576) {
          error.value = t('本批内容超过 1 MiB，请分批提交。','Batch exceeds 1 MiB. Split the selection.')
          return
        }
        await projectApi(root+'/batch','POST',payload)
        break
      }
      case 'upload': await upload(valid,fields); break
      case 'edit': await projectApi(endpoint,'PATCH',{...fields,version}); break
      case 'delete': await projectApi(endpoint,'DELETE',{version,delete_knowledge}); break
      case 'unlink': await projectApi(endpoint+'/unlink','POST',{version}); break
      case 'sync': await projectApi(endpoint+'/sync','POST',{version,library,text}); break
    }
    if (!valid()) return
    notice.value = action.value==='sync'?t('内容已同步至知识库。','Published to the knowledge base.'):t('操作已完成。','Changes saved.')
    close()
    query.value = kind.value = category.value = ''
    filters()
    await load(valid)
  })
}
watch([()=>state.project?.id,owner],reset,{immediate:true})
onBeforeUnmount(()=>epoch++)
</script>

<template>
  <section class="card materials">
    <header class="hrow">
      <h3>{{t('公共素材库','Shared materials')}}</h3>
      <button class="btn" :disabled="busy" @click="reset">{{t('刷新','Refresh')}}</button>
      <template v-if="owner && !action">
        <button v-for="(label,key) in types" :key="key" class="btn" :class="{primary:key==='image'}" :disabled="busy" @click="open('upload',{kind:key})">
          <i class="ri-upload-2-line"></i>{{t('上传'+label,'Upload '+label.toLowerCase())}}
        </button>
      </template>
    </header>
    <p v-if="error" role="alert">{{error}}</p>
    <p v-if="notice" role="status">{{notice}}</p>
    <form v-if="action && owner" class="editor" @submit.prevent="save">
      <template v-if="action==='upload' || action==='edit'">
        <label v-if="action==='upload'">{{formats[draft.kind]}} · {{t('最大 20 MiB','Up to 20 MiB')}}
          <input class="field" type="file" :accept="formats[draft.kind]" :disabled="busy" required @change="chooseFile">
        </label>
        <strong v-else>{{draft.filename}}</strong>
        <label>{{t('名称','Name')}}<input class="field" v-model="draft.name" maxlength="160" required></label>
        <label>{{t('分类','Category')}}<input class="field" list="material-categories" v-model="draft.category" maxlength="64" :placeholder="t('输入新分类或留空','Type a category or leave blank')"></label>
        <datalist id="material-categories"><option v-for="c in data.categories" :key="c" :value="c"></option></datalist>
        <label>{{t('描述','Description')}}<textarea class="field" v-model="draft.description" maxlength="1000" rows="4"></textarea></label>
        <small>{{t('所有项目成员都可下载。请勿上传密钥、凭证或客户隐私数据。','All project members can download these files. Exclude keys, credentials and personal data.')}}</small>
        <progress v-if="busy && action==='upload'" :value="progress" max="100"></progress>
      </template>
      <template v-else-if="action==='batchSync'">
        <b>{{t('批量同步到知识库','Publish selected materials')}} · {{draft.items.length}}</b>
        <p>{{t('请逐项核对文本。仅发布下方文字，关联的文档会更新到所选知识库。任一版本冲突则整批取消。','Review each text. Only this text will be published. Linked documents move to the chosen library. A conflict cancels the entire batch.')}}</p>
        <label>{{t('知识库名称','Library')}}<input class="field" list="material-libraries" v-model.trim="draft.library" maxlength="64" required></label>
        <datalist id="material-libraries"><option v-for="lib in data.libraries" :key="lib" :value="lib"></option></datalist>
        <label v-for="item in draft.items" :key="item.id">
          <span>{{item.name}} <small v-if="item.library">{{t('当前知识库','Current library')}} · {{item.library}}</small></span>
          <textarea class="field" v-model.trim="item.text" :disabled="busy" maxlength="16000" rows="3" required></textarea>
        </label>
      </template>
      <template v-else-if="action==='batchDelete'">
        <b>{{t('确认批量删除素材','Delete selected materials')}} · {{draft.items.length}}</b>
        <ul><li v-for="item in draft.items" :key="item.id">{{item.name}}</li></ul>
        <p>{{t('删除不可撤销。已同步的知识库文档和历史版本将保留。','Deletion is permanent. Published documents and their versions will be kept.')}}</p>
      </template>
      <template v-else-if="action==='sync'">
        <b>{{t('同步到知识库','Publish to knowledge base')}} · {{draft.name}}</b>
        <p>{{t('只发布下方确认的文本，保存后立即可检索。图片、视频和 PDF 需手动整理内容。','Only the approved text below becomes searchable. Enter summaries manually for images, videos and PDFs.')}}</p>
        <label>{{t('知识库名称','Library')}}<input class="field" list="material-libraries" v-model="draft.library" maxlength="64" required></label>
        <datalist id="material-libraries"><option v-for="lib in data.libraries" :key="lib" :value="lib"></option></datalist>
        <label>{{t('确认发布的内容','Text to publish')}}<textarea class="field" v-model="draft.text" :disabled="busy" maxlength="16000" rows="9" required></textarea></label>
      </template>
      <template v-else-if="action==='delete'">
        <b>{{t('确认删除素材','Delete material')}} · {{draft.name}}</b>
        <label v-if="draft.knowledge_id && !draft.conflict" class="tick"><input type="checkbox" v-model="draft.delete_knowledge">{{t('同时删除已同步的知识文档及全部版本','Also delete the linked document and all its versions')}}</label>
        <p v-if="draft.knowledge_id && !draft.delete_knowledge">{{t('知识库文档将保留。','The linked document will be kept.')}}</p>
      </template>
      <p v-else>{{t('解除关联会保留知识库文档。下次同步将新建文档。','Unlinking keeps the knowledge document. The next sync creates a new one.')}}</p>
      <div class="hrow">
        <button class="btn primary" :disabled="busy || action==='upload' && !file">{{['delete','batchDelete'].includes(action)?t('确认删除','Confirm delete'):['sync','batchSync'].includes(action)?t('确认发布','Publish'):t('确认','Confirm')}}</button>
        <button type="button" class="btn" :disabled="busy" @click="close">{{t('取消','Cancel')}}</button>
      </div>
    </form>
    <template v-else>
      <form class="hrow filters" @submit.prevent="search">
        <select class="field" v-model="category" :disabled="busy" :aria-label="t('分类','Category')" @change="search">
          <option value="">{{t('全部分类','All categories')}}</option><option value="-">{{t('未分类','Uncategorized')}}</option>
          <option v-for="c in data.categories" :key="c" :value="'+'+c">{{c}}</option>
        </select>
        <select class="field" v-model="kind" :disabled="busy" :aria-label="t('文件类型','File type')" @change="search">
          <option value="">{{t('选择文件类型','All file types')}}</option>
          <option v-for="(label,key) in types" :key="key" :value="key">{{label}}</option>
        </select>
        <input type="search" v-model="query" class="field" maxlength="160" :placeholder="t('搜索名称或描述','Name or description')">
        <button class="btn" :disabled="busy">{{t('查询','Search')}}</button>
      </form>
      <div class="hrow batch" v-if="owner">
        <label class="tick"><input type="checkbox" :checked="all" :indeterminate="!!selected.length && !all" :disabled="busy || !data.items.length" @change="picked=$event.target.checked ? data.items.map(row=>row.id) : []">{{t('全选本页','Select page')}}</label>
        <span>{{t('已选','Selected')}} {{selected.length}} / {{data.total}}</span>
        <button class="btn" :disabled="busy || !selected.length || selected.some(row=>row.conflict)" @click="batch('batchSync')">{{t('同步到知识库','Sync to library')}}</button>
        <button class="btn danger" :disabled="busy || !selected.length" @click="batch('batchDelete')">{{t('批量删除','Delete selected')}}</button>
        <small v-if="selected.some(row=>row.conflict)">{{t('请先处理已变更的知识文档。','Resolve changed documents first.')}}</small>
      </div>
      <div class="scroll">
        <table>
          <thead><tr>
            <th>{{t('名称','Name')}}</th><th>{{t('分类','Category')}}</th><th>{{t('类型','Type')}}</th><th>{{t('格式','Format')}}</th>
            <th>{{t('大小','Size')}}</th><th>{{t('描述','Description')}}</th><th>{{t('编辑时间','Updated')}}</th><th>{{t('操作','Actions')}}</th>
          </tr></thead>
          <tbody>
            <tr v-for="row in data.items" :key="row.id">
              <td><label class="tick"><input v-if="owner" type="checkbox" :disabled="busy" v-model="picked" :value="row.id"><strong>{{row.name}}</strong></label><small>{{row.filename}}</small>
                <small v-if="row.knowledge_id">{{row.conflict?t('知识文档已变更','Linked document changed'):row.library}}</small>
              </td>
              <td>{{row.category || t('未分类','Uncategorized')}}</td><td>{{types[row.kind]}}</td><td>{{row.format.toUpperCase()}}</td>
              <td>{{bytes(row.size)}}</td><td>{{row.description || '—'}}</td><td>{{formatTime(row.updated_at)}}</td>
              <td><div class="hrow actions">
                <a class="btn" :href="download(row.id)" :download="row.filename">{{t('下载','Download')}}</a>
                <template v-if="owner">
                  <button class="btn" :disabled="busy" @click="open('edit',row)">{{t('编辑','Edit')}}</button>
                  <button class="btn" :disabled="busy || row.conflict" @click="sync(row)">{{t('同步到知识库','Sync to library')}}</button>
                  <button v-if="row.knowledge_id" class="btn" :disabled="busy" @click="open('unlink',row)">{{t('解除关联','Unlink')}}</button>
                  <button class="btn danger" :disabled="busy" @click="open('delete',row)">{{t('删除','Delete')}}</button>
                </template>
              </div></td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-if="busy">{{t('正在加载…','Loading…')}}</p>
      <p v-else-if="!data.items.length && !error" class="empty">{{t('暂无符合条件的素材','No matching materials')}}</p>
      <footer class="hrow" v-if="data.total>20">
        <button class="btn" :disabled="busy || page===1" @click="run(valid=>load(valid,page-1))">{{t('上一页','Previous')}}</button>
        {{page}} / {{Math.ceil(data.total/20)}}
        <button class="btn" :disabled="busy || page*20>=data.total" @click="run(valid=>load(valid,page+1))">{{t('下一页','Next')}}</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.materials { min-width:0; font-size:14px; color:#32435b; overflow-wrap:anywhere }
h3 { margin:0 auto 0 0 }
header,.filters,.batch { margin-bottom:16px; flex-wrap:wrap }
.batch { color:#52647d; font-size:13px }
.tick input { accent-color:#2563eb }
.editor { display:grid; max-width:720px; gap:14px }
label { display:grid; gap:6px; min-width:0 }
.tick { display:flex; align-items:center }
small,p { display:block; color:#64748b; line-height:1.6 }
textarea { resize:vertical }
progress { width:100% }
.scroll { overflow:auto }
table { width:100%; text-align:left; border-collapse:collapse; white-space:nowrap }
th,td { padding:13px 12px; border-bottom:1px solid #e7edf4 }
th { background:#f5f8fc; font-weight:500 }
td:first-child,td:nth-child(2),td:nth-child(6) { white-space:normal; min-width:120px; max-width:240px }
.actions { min-width:215px; gap:6px }
.actions .btn { font-size:13px; text-decoration:none; padding:4px 8px }
.empty { padding:42px 0; text-align:center }
.danger,[role="alert"] { color:#a32b21 }
footer { margin-top:16px; justify-content:flex-end }
</style>
