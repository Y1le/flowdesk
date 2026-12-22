<script setup>
import { computed, ref, watch } from 'vue'
import { state, projectApi, t, formatTime } from './client'

const queue = computed(() => state.route === '/ai-agent/questions')
const owner = computed(() => state.project?.role === 'owner')
const path = computed(() => queue.value ? '/knowledge/questions' : '/knowledge')
const rows = ref([]), total = ref(0), page = ref(1)
const status = ref(''), kind = ref(''), library = ref(''), query = ref('')
const draft = ref(null), history = ref([]), busy = ref(false), error = ref(''), deleting = ref('')
const labels = computed(() => ({
  document: t('文档', 'Document'), faq: t('常见问题', 'FAQ'), pending: t('待确认', 'Pending'),
  approved: t('已通过', 'Approved'), rejected: t('已驳回', 'Rejected'),
  enabled: t('已启用', 'Enabled'), disabled: t('已停用', 'Disabled')
}))
let generation = 0

function close() {
  draft.value = null
  history.value = []
  deleting.value = ''
}
function edit(row) {
  close()
  error.value = ''
  draft.value = row ? { ...row, decision: 'approve' } : {
    title: '', body: '', library: library.value.trim() || t('默认知识库', 'General'), kind: kind.value || 'document', enabled: true
  }
}
async function run(fn) {
  const id = ++generation
  busy.value = true
  error.value = ''
  try {
    await fn(() => id === generation)
  } catch (e) {
    if (id !== generation) return
    error.value = e.status === 409 ? t('内容已变更，请刷新后重试。', 'The record changed. Refresh before retrying.') :
      e.status === 400 ? t('请检查输入内容和长度。', 'Check your input and field lengths.') :
      t('操作失败，请检查权限或稍后重试。', 'Request failed. Check access or retry later.')
  } finally {
    if (id === generation) busy.value = false
  }
}
function search(next = 1) {
  close()
  page.value = next
  rows.value = []
  total.value = 0
  const params = new URLSearchParams({ status: status.value, page: next, q: query.value.trim() })
  if (!queue.value) {
    params.set('library', library.value.trim())
    params.set('kind', kind.value)
  }
  return run(async current => {
    const data = await projectApi(path.value + '?' + params)
    if (current()) { rows.value = data.items; total.value = data.total }
  })
}
function reset() {
  library.value = kind.value = query.value = ''
  status.value = queue.value ? 'pending' : 'enabled'
  search()
}
function save() {
  const d = draft.value
  const body = { title: d.title, library: d.library, body: d.body }
  let payload
  if (queue.value) payload = d.id ? { body: d.body, decision: d.decision, version: d.version } : body
  else payload = { ...body, kind: d.kind, enabled: d.enabled, version: d.version || 0 }
  return run(async current => {
    await projectApi(path.value + (d.id ? '/' + d.id : ''), d.id && !queue.value ? 'PUT' : 'POST', payload)
    if (!current()) return
    if (queue.value) status.value = d.id ? d.decision === 'approve' ? 'approved' : 'rejected' : 'pending'
    else status.value = d.enabled ? 'enabled' : 'disabled'
    query.value = kind.value = library.value = ''
    search()
  })
}
function versions(row) {
  edit(row)
  return run(async current => {
    const data = await projectApi('/knowledge/' + row.id + '/versions')
    if (current()) history.value = data
  })
}
function remove(row) {
  return run(async current => {
    await projectApi('/knowledge/' + row.id, 'DELETE', { version: row.version })
    if (current()) search(rows.value.length === 1 ? Math.max(1, page.value - 1) : page.value)
  })
}
watch([() => state.project?.id, queue, owner], reset, { immediate: true })
</script>

<template>
  <section class="card knowledge">
    <header class="hrow">
      <h3>{{ queue ? t('问题确认', 'Question review') : t('知识库', 'Knowledge base') }}</h3>
      <button v-if="(queue || owner) && !draft" type="button" class="btn primary" :disabled="busy" @click="edit()">
        <i class="ri-add-line"></i>{{ queue ? t('提交问题', 'Submit question') : t('新增资料', 'New entry') }}
      </button>
    </header>
    <p v-if="queue">{{ t('审核通过的最终答复会加入知识库。', 'Only the approved answer enters the knowledge base.') }}
      {{ owner ? '' : t('此处仅显示你提交的问题。', 'Only your submissions appear here.') }}</p>
    <p v-if="error" role="alert">{{ error }}</p>
    <form v-if="draft" class="editor" @submit.prevent="save">
      <label>{{ t('知识库名称', 'Library') }}<input class="field" v-model="draft.library" maxlength="64" required :readonly="queue && !!draft.id"></label>
      <label v-if="!queue">{{ t('类型', 'Type') }}
        <select class="field" v-model="draft.kind"><option value="document">{{ labels.document }}</option><option value="faq">{{ labels.faq }}</option></select>
      </label>
      <label class="full">{{ queue || draft.kind === 'faq' ? t('问题', 'Question') : t('标题', 'Title') }}
        <input class="field" v-model="draft.title" maxlength="240" required :readonly="queue && !!draft.id">
      </label>
      <template v-if="queue && draft.id">
        <label class="full">{{ t('处理方式', 'Decision') }}
          <select class="field" v-model="draft.decision" @change="draft.body = draft.decision === 'approve' ? rows.find(row => row.id === draft.id)?.body || '' : ''">
            <option value="approve">{{ t('通过并加入知识库', 'Approve and add to library') }}</option>
            <option value="reject">{{ t('驳回', 'Reject') }}</option>
          </select>
        </label>
      </template>
      <label class="full">{{ queue ? !draft.id ? t('建议答复（可选）', 'Suggested answer (optional)') : draft.decision === 'approve' ? t('最终答复', 'Final answer') : t('驳回原因', 'Reason for rejection') : draft.kind === 'faq' ? t('答复', 'Answer') : t('文档正文', 'Document text') }}
        <textarea class="field" v-model="draft.body" rows="9" maxlength="16000" :required="!queue || !!draft.id"></textarea>
      </label>
      <label v-if="!queue" class="full"><span><input type="checkbox" v-model="draft.enabled"> {{ t('允许检索', 'Include in search') }}</span></label>
      <div v-if="history.length" class="full">
        <b>{{ t('版本记录', 'Version history') }}</b>
        <details v-for="revision in history" :key="revision.version">
          <summary>v{{ revision.version }} · {{ revision.editor }} · {{ formatTime(revision.updated_at) }} · {{ revision.title }}</summary>
          <p class="text">{{ revision.body }}</p>
          <button class="btn" type="button" @click="draft = { ...revision, id: draft.id, version: draft.version }">
            {{ t('载入此版本后编辑', 'Load this version for editing') }}
          </button>
        </details>
      </div>
      <div class="hrow full">
        <button class="btn primary" :disabled="busy">{{ queue ? t('提交', 'Submit') : t('保存', 'Save') }}</button>
        <button type="button" class="btn" :disabled="busy" @click="close">{{ t('取消', 'Cancel') }}</button>
      </div>
    </form>
    <template v-else>
      <form class="hrow filters" @submit.prevent="search()">
        <input type="search" class="field" v-model="query" maxlength="240" :placeholder="t('搜索标题和正文', 'Search titles and content')">
        <input v-if="!queue" class="field" v-model="library" maxlength="64" :placeholder="t('精确知识库名称', 'Exact library name')">
        <select v-if="!queue" class="field" v-model="kind" :aria-label="t('类型', 'Type')" @change="search()">
          <option value="">{{ t('全部类型', 'All types') }}</option>
          <option value="document">{{ labels.document }}</option><option value="faq">{{ labels.faq }}</option>
        </select>
        <select v-if="queue || owner" class="field" v-model="status" :aria-label="t('状态', 'Status')" @change="search()">
          <option v-for="value in queue ? ['pending','approved','rejected'] : ['enabled','disabled']" :key="value" :value="value">{{ labels[value] }}</option>
        </select>
        <button class="btn" :disabled="busy">{{ t('搜索', 'Search') }}</button>
        <button type="button" class="btn" :disabled="busy" @click="reset">{{ t('重置', 'Reset') }}</button>
      </form>
      <p role="status" v-if="busy">{{ t('正在加载…', 'Loading…') }}</p>
      <p v-else-if="!rows.length && !error" class="empty">{{ t('暂无符合条件的记录', 'No matching records') }}</p>
      <article v-for="row in rows" :key="row.id">
        <small>{{ row.library }} · {{ labels[row.kind || row.status] }} · {{ row.editor || row.author }} · {{ formatTime(row.updated_at) }} · v{{ row.version }}</small>
        <h4>{{ row.title }}</h4>
        <details v-if="row.body" :open="queue || row.body.length < 240">
          <summary>{{ queue ? t('建议答复', 'Suggested answer') : t('正文', 'Content') }}</summary>
          <p class="text">{{ row.body }}</p>
        </details>
        <p v-if="row.response" class="text">{{ row.response }}</p>
        <div class="hrow" v-if="owner && (!queue || row.status === 'pending')">
          <button class="btn" :disabled="busy" @click="edit(row)">{{ queue ? t('审核', 'Review') : t('编辑', 'Edit') }}</button>
          <template v-if="!queue">
            <button class="btn" :disabled="busy" @click="versions(row)">{{ t('版本记录', 'Versions') }}</button>
            <button v-if="deleting !== row.id" type="button" class="btn" @click="deleting = row.id">{{ t('删除', 'Delete') }}</button>
            <template v-else>
              <span>{{ t('同时删除全部历史版本？', 'Also delete all versions?') }}</span>
              <button class="btn danger" :disabled="busy" @click="remove(row)">{{ t('确认删除', 'Confirm delete') }}</button>
              <button class="btn" :disabled="busy" @click="deleting = ''">{{ t('取消', 'Cancel') }}</button>
            </template>
          </template>
        </div>
      </article>
      <footer class="hrow" v-if="total > 20">
        <button class="btn" :disabled="page === 1" @click="search(page-1)">{{ t('上一页', 'Previous') }}</button>
        {{ page }} / {{ Math.ceil(total/20) }}
        <button class="btn" :disabled="page*20 >= total" @click="search(page+1)">{{ t('下一页', 'Next') }}</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.knowledge { font-size:14px; color:#28374c; overflow-wrap:anywhere }
header { justify-content:space-between; margin-bottom:16px }
h3,h4 { margin:0 }
h4 { margin-top:6px; font-size:15px }
p,small,summary { color:#617087; line-height:1.65 }
article { padding:18px 0; border-top:1px solid #edf0f5 }
article .hrow,details { margin-top:10px }
summary { cursor:pointer }
.filters,.editor { margin-bottom:18px }
.editor { display:grid; gap:14px; grid-template-columns:repeat(auto-fit,minmax(min(100%,220px),1fr)) }
.editor label { display:grid; gap:7px }
.full { grid-column:1/-1 }
textarea { resize:vertical }
.text { color:#334155; white-space:pre-wrap; max-height:320px; overflow:auto }
.danger,[role="alert"] { color:#b52721 }
.empty { text-align:center; padding:45px 0 }
footer { justify-content:flex-end }
</style>
