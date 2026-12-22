<script setup>
import { ref, computed, watch, onMounted } from 'vue'
import { state, t, projectApi, formatTime, toast } from './client.js'
import ChatDialog from './ChatDialog.vue'
import { chatError } from './chatCommon.js'

const rows = ref([])
const loading = ref(true)
const loadError = ref('')
const mode = ref('')
const selection = ref({})
const busy = ref(false)
const query = ref('')
const category = ref('')
const error = ref('')
const categories = computed(() => [...new Set(rows.value.map(row => row.category).filter(Boolean))])
const owner = computed(() => state.project?.role === 'owner')
const visible = computed(() => rows.value.filter(row =>
  (!category.value || category.value === row.category)
  && [row.title,row.body,row.category].some(x => x.toLowerCase().includes(query.value.trim().toLowerCase()))
))
let fetchNumber = 0

async function refresh() {
  const n = ++fetchNumber
  try {
    const data = await projectApi('/replies')
    if (fetchNumber !== n) return
    rows.value = data
    if (category.value && !categories.value.includes(category.value)) category.value = ''
    loadError.value = ''
  } catch (e) {
    if (fetchNumber === n) {
      rows.value = []
      loadError.value = chatError(e)
    }
  } finally {
    if (fetchNumber === n) loading.value = false
  }
}

function open(action, reply = {id:'',title:'',category:category.value,body:''}) {
  selection.value = {...reply}
  mode.value = action
  error.value = ''
}

async function save() {
  if (!owner.value || busy.value) return
  busy.value = true
  const {id,title,body,category:group,version} = selection.value
  const remove = mode.value === 'delete'
  try {
    await projectApi('/replies' + (id ? '/' + id : ''),remove ? 'DELETE' : id ? 'PUT' : 'POST',
      remove ? {version} : {title,body,category:group,version})
    mode.value = ''
    toast(remove ? t('话术已删除','Reply deleted') : t('已保存话术','Reply saved'))
    await refresh()
  } catch (e) {
    error.value = chatError(e)
    if (e.status === 409) refresh()
  } finally {
    busy.value = false
  }
}
watch(() => state.version,refresh)
onMounted(refresh)
</script>

<template>
  <section class="reply-page">
    <div class="reply-title">
      <h2>{{ t('公共话术库','Shared replies') }}</h2>
      <button v-if="owner" class="btn primary" @click="open('create')"><i class="ri-add-line"></i> {{ t('添加话术','New reply') }}</button>
    </div>
    <div class="query-bar">
      <input v-model="query" type="search" class="field" :placeholder="t('搜索话术标题或内容','Search replies')">
      <select v-model="category" class="field" :aria-label="t('分类','Category')">
        <option value="">{{ t('全部分类','All categories') }}</option>
        <option v-for="group in categories" :key="group">{{ group }}</option>
      </select>
      <button class="btn" @click="refresh"><i class="ri-refresh-line"></i>{{ t('刷新','Refresh') }}</button>
    </div>
    <div class="library">
      <div class="reply-row heading">
        <span>{{ t('话术标题','Title') }}</span>
        <span>{{ t('话术内容','Reply') }}</span>
        <span>{{ t('分类','Category') }}</span>
        <span>{{ t('最近编辑人','Edited by') }}</span>
        <span>{{ t('操作','Actions') }}</span>
      </div>
      <div v-for="row in visible" :key="row.id" class="reply-row">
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
        <p>{{ loadError || (loading ? t('加载中','Loading') : rows.length ? t('没有匹配的话术','No matching replies') : t('暂无话术','No saved replies')) }}</p>
      </div>
    </div>
    <p class="help">{{ t('共 ','Total ') }}{{ visible.length }} · {{ t('全项目成员可在聊天中插入话术，确认后再发送。','Every member can insert a reply into a chat draft and review it before sending.') }}</p>
    <ChatDialog v-if="mode" :title="mode==='delete'? t('删除话术','Delete reply') : mode==='edit'? t('编辑话术','Edit reply') : mode==='create'?t('添加话术','New reply') : selection.title"
                @dismiss="!busy && (mode='')">
      <div v-if="mode==='view'" class="full-text">{{ selection.body }}</div>
      <form v-else class="reply-form" @submit.prevent="save">
        <p v-if="mode==='delete'">{{ t('确定删除这条共享话术吗？','Delete this reply for all members?') }} {{ selection.title }}</p>
        <template v-else>
          <label>{{ t('话术标题','Title') }}<input v-model.trim="selection.title" class="field" required maxlength="100"></label>
          <label>{{ t('分类','Category') }}<input v-model.trim="selection.category" list="reply-groups" class="field" maxlength="64" :placeholder="t('输入或选择分类','Type or choose a category')"></label>
          <datalist id="reply-groups"><option v-for="g in categories" :key="g">{{ g }}</option></datalist>
          <label>{{ t('话术内容','Reply') }}<textarea v-model="selection.body" rows="6" required maxlength="5000"></textarea></label>
        </template>
        <p v-if="error" class="danger" role="alert">{{ error }}</p>
        <div class="form-buttons">
          <button type="button" class="btn" :disabled="busy" @click="mode=''">{{ t('取消','Cancel') }}</button>
          <button type="submit" class="btn primary" :class="{deleting:mode==='delete'}" :disabled="busy">{{ mode==='delete'?t('删除','Delete'):t('保存','Save') }}</button>
        </div>
      </form>
    </ChatDialog>
  </section>
</template>

<style scoped>
.reply-page{height:100%;min-width:0;background:#fff;padding:20px 24px;border-radius:14px;color:#1e293b;overflow:auto;font-size:14px}
.reply-title,.query-bar,.form-buttons,.ops{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
.reply-title{justify-content:space-between}
.reply-title h2{font-size:18px;font-weight:600;margin:0}
.query-bar{margin:18px 0}
.query-bar input{width:min(280px,100%)}
.query-bar select{max-width:190px}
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
 .reply-page{padding:14px}
 .heading{display:none}
 .reply-row:not(.heading){grid-template-columns:1fr 1fr;gap:8px;padding:14px}
 .reply-row b,.body,.ops{grid-column:1/-1}
 .ops{gap:18px}
}
</style>
