<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, projectApi, formatTime, toast } from './client'

const root = '/knowledge/questions'
const owner = computed(() => state.project?.role === 'owner')
const labels = computed(() => ({
  pending:t('待填写答案','Awaiting answer'), approved:t('已入库','Published'),
  rejected:t('已拒绝','Rejected'), all:t('全部','All')
}))
const status = ref('pending'), staff = ref(''), flag = ref(''), query = ref('')
const page = ref(1), size = ref(20), total = ref(0), rows = ref([]), employees = ref([])
const selected = ref([]), dialog = ref(null), busy = ref(false), error = ref('')
const pending = computed(() => rows.value.filter(r => r.status === 'pending'))
const pages = computed(() => Math.max(1, Math.ceil(total.value / size.value)))
const activeStaff = computed(() => employees.value.filter(e => e.enabled && e.libraries.length))
const libraries = computed(() => activeStaff.value.find(e => e.id === dialog.value?.staff_id)?.libraries || [])
let generation = 0

async function run(fn) {
  const id = ++generation
  busy.value = true
  error.value = ''
  try {
    await fn(() => id === generation)
  } catch (e) {
    if (id !== generation) return
    error.value = e.status === 409 ? t('有问题已更新，请刷新后重新审核。','Questions changed. Refresh before reviewing again.') :
      e.status === 400 ? t('请核对内容及员工的知识库授权。','Check the content and staff library permissions.') :
      e.status === 413 ? t('内容过长，请分批提交。','Request too large. Submit fewer questions at a time.') :
      t('操作失败，请检查权限或重试。','Request failed. Check access or try again.')
  } finally {
    if (id === generation) busy.value = false
  }
}

function load(next = 1) {
  selected.value = []
  dialog.value = null
  rows.value = []
  page.value = next
  const params = new URLSearchParams({ status:status.value, staff_id:staff.value, flag:flag.value, q:query.value.trim(), page:next, size:size.value })
  return run(async valid => {
    const data = await projectApi(root + '?' + params)
    if (!valid()) return
    total.value = data.total
    employees.value = data.staff
    if (next > pages.value) return load(pages.value)
    rows.value = data.items
  })
}
function reset() {
  status.value = 'pending'
  flag.value = staff.value = query.value = ''
  employees.value = []
  total.value = 0
  load()
}
function create() {
  const employee = activeStaff.value.find(e => e.id === staff.value)
  dialog.value = { mode:'create', staff_id:employee?.id || '', title:'', body:'', library:employee?.libraries[0] || t('默认知识库','General') }
}
function review(mode, row) {
  const items = row ? [row] : pending.value.filter(r => selected.value.includes(r.id))
  dialog.value = { mode, reason:'', items:items.map(r => ({ ...r, answer:r.candidates.length === 1 || r.consensus ? r.body : '' })) }
}
function submit() {
  const d = dialog.value
  return run(async valid => {
    if (d.mode === 'create') {
      const { title, body, library, staff_id } = d
      await projectApi(root, 'POST', { title, body, library, staff_id })
      if (!valid()) return
      reset()
    } else {
      const items = d.items.map(r => ({ id:r.id, version:r.version, occurrences:r.occurrences, decision:d.mode, body:d.mode === 'reject' ? d.reason : r.answer }))
      const payload = { items }
      if (new Blob([JSON.stringify(payload)]).size > 1048576) throw Object.assign(new Error(), { status:413 })
      await projectApi(root + '/review', 'POST', payload)
      if (!valid()) return
      toast(d.mode === 'approve' ? t('已加入知识库','Added to library') : t('已拒绝','Rejected'))
      load(page.value)
    }
  })
}
function download() {
  run(async valid => {
    const response = await fetch('/api/projects/' + state.project.id + root + '/export?lang=' + state.lang)
    if (!response.ok || !response.headers.get('content-type')?.startsWith('text/csv')) throw new Error()
    const file = await response.blob()
    if (!valid()) return
    const link = document.createElement('a')
    link.href = URL.createObjectURL(file)
    link.download = 'pending-questions.csv'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 1000)
  })
}
watch([() => state.project?.id, owner], reset, { immediate:true })
</script>

<template>
  <section class="card questions">
    <header class="hrow">
      <h3 class="grow">{{ t('问题确认','Question review') }}</h3>
      <template v-if="!dialog">
        <button class="btn" v-if="owner" :disabled="busy" @click="download"><i class="ri-download-line"></i>{{ t('导出所有待处理问题','Export all pending questions') }}</button>
        <button class="btn primary" :disabled="busy" @click="create"><i class="ri-add-line"></i>{{ t('提交问题','Submit question') }}</button>
      </template>
    </header>
    <p v-if="error" role="alert">{{ error }}</p>
    <form v-if="dialog" class="stacked editor" @submit.prevent="submit">
      <template v-if="dialog.mode==='create'">
        <label v-if="owner">{{ t('AI 员工','AI staff') }}
          <select class="field" v-model="dialog.staff_id" @change="dialog.library = libraries[0] || t('默认知识库','General')">
            <option value="">{{ t('未指定','Unassigned') }}</option>
            <option v-for="e in activeStaff" :key="e.id" :value="e.id">{{ e.name }}</option>
          </select>
        </label>
        <label>{{ t('知识库名称','Library') }}
          <select v-if="dialog.staff_id" class="field" v-model="dialog.library" required><option v-for="name in libraries" :key="name">{{ name }}</option></select>
          <input v-else class="field" v-model.trim="dialog.library" maxlength="64" required>
        </label>
        <label>{{ t('客户问题','Customer question') }}<input class="field" v-model.trim="dialog.title" maxlength="240" required></label>
        <label>{{ t('候选答案（可选）','Candidate answer (optional)') }}<textarea class="field" v-model="dialog.body" rows="6" maxlength="16000"></textarea></label>
      </template>
      <template v-else>
        <article v-for="r in dialog.items" :key="r.id">
          <div class="muted">{{ r.library }} · {{ r.staff_name || r.author }} · {{ r.occurrences }} {{ t('次提交','submissions') }}</div>
          <h4>{{ r.title }}</h4>
          <div v-for="(a,i) in r.candidates" :key="i" class="candidate">
            <div class="hrow"><b>{{ t('候选答案','Candidate') }} {{ i+1 }} · {{ a.votes }} {{ t('人支持','votes') }}</b>
              <button class="blue" type="button" v-if="dialog.mode==='approve'" @click="r.answer=a.body">{{ t('采用此答案','Use this answer') }}</button>
            </div>
            <p>{{ a.body }}</p>
          </div>
          <label v-if="dialog.mode==='approve'">{{ t('最终答复','Final answer') }}<textarea class="field" v-model.trim="r.answer" rows="4" maxlength="16000" required></textarea></label>
          <p v-else-if="dialog.mode==='view' && r.response"><b>{{ r.status==='approved' ? t('最终答复','Final answer') : t('拒绝原因','Reason for rejection') }}</b><br>{{ r.response }}</p>
        </article>
        <label v-if="dialog.mode==='reject'">{{ t('拒绝原因','Reason for rejection') }}<textarea class="field" v-model.trim="dialog.reason" maxlength="16000" rows="3" required></textarea></label>
      </template>
      <div class="hrow">
        <button v-if="dialog.mode!=='view'" class="btn primary" :disabled="busy">{{ dialog.mode==='create' ? t('提交','Submit') : dialog.mode==='approve' ? t('确认入库','Publish to library') : t('确认拒绝','Confirm rejection') }}</button>
        <button type="button" class="btn" :disabled="busy" @click="dialog=null;error=''">{{ dialog.mode==='view' ? t('返回','Back') : t('取消','Cancel') }}</button>
      </div>
    </form>
    <template v-else>
      <nav class="hrow">
        <button v-for="(name,key) in labels" :key="key" :aria-pressed="status===key" :disabled="busy" @click="status=key;load()">{{ name }}</button>
      </nav>
      <form class="hrow filters" @submit.prevent="load()">
        <label v-if="owner">{{ t('AI 员工','AI staff') }}
          <select class="field" v-model="staff" @change="load()"><option value="">{{ t('全部','All') }}</option><option v-for="e in employees" :key="e.id" :value="e.id">{{ e.name }}</option></select>
        </label>
        <select class="field" v-model="flag" :aria-label="t('筛选条件','Filter')" @change="load()">
          <option value="">{{ t('全部标记','All flags') }}</option><option value="attention">{{ t('需要留意','Needs attention') }}</option>
          <option value="consensus">{{ t('共识学习','Consensus') }}</option><option v-if="owner" value="handoff">{{ t('已转人工','Handed off') }}</option>
        </select>
        <input class="field" type="search" v-model="query" maxlength="240" :placeholder="t('搜索问题或答案','Search questions or answers')" @search="!query && load()">
        <button class="btn" :disabled="busy">{{ t('搜索','Search') }}</button>
        <button type="button" class="blue" :disabled="busy" @click="reset">{{ t('重置','Reset') }}</button>
      </form>
      <div v-if="owner" class="hrow bulk">
        <label><input type="checkbox" :checked="selected.length>0 && selected.length===pending.length" :indeterminate="selected.length>0 && selected.length<pending.length" :disabled="busy || !pending.length" @change="selected=$event.target.checked ? pending.map(r=>r.id) : []">{{ t('全选本页','Select page') }}</label>
        <template v-if="selected.length">
          <span>{{ t('已选','Selected') }} {{ selected.length }}</span>
          <button class="btn primary" @click="review('approve')">{{ t('批量入库','Publish selected') }}</button>
          <button class="btn" @click="review('reject')">{{ t('批量拒绝','Reject selected') }}</button>
        </template>
      </div>
      <p v-else class="muted">{{ t('此处仅显示你提交的问题。','Only your submissions appear here.') }}</p>
      <div class="scroll">
        <table>
          <thead><tr>
            <th v-if="owner"></th><th>{{ t('客户问题','Customer question') }}</th><th>{{ t('候选答案','Candidate answers') }}</th>
            <th>{{ t('AI 员工','AI staff') }}</th><th>{{ t('状态','Status') }}</th><th>{{ t('需要留意','Needs attention') }}</th>
            <th>{{ t('共识学习','Consensus') }}</th><th>{{ t('转人工次数','Handoffs') }}</th><th>{{ t('发现时间','Discovered') }}</th><th>{{ t('操作','Actions') }}</th>
          </tr></thead>
          <tbody>
            <tr v-if="!rows.length"><td colspan="10" class="empty" role="status">{{ busy ? t('正在加载…','Loading…') : error ? t('加载失败','Load failed') : t('暂无符合条件的问题','No matching questions') }}</td></tr>
            <tr v-for="r in rows" :key="r.id">
              <td v-if="owner"><input type="checkbox" v-model="selected" :value="r.id" :disabled="r.status!=='pending'" :aria-label="r.title"></td>
              <td class="question"><button @click="review('view',r)">{{ r.title }}</button><small>{{ r.library }} · {{ r.occurrences }} {{ t('次提交','submissions') }}</small></td>
              <td class="answer"><button @click="review('view',r)">{{ r.body || t('待填写','No answer yet') }}</button><small v-if="r.candidates.length>1">{{ r.candidates.length }} {{ t('个候选答案','answers') }}</small></td>
              <td>{{ r.staff_name || '—' }}</td><td><span class="tag" :class="r.status">{{ labels[r.status] }}</span></td>
              <td><span :class="{warn:r.attention}">{{ r.attention ? t('是','Yes') : t('否','No') }}</span></td>
              <td>{{ r.consensus ? t('已达成','Agreed') : t('未达成','No consensus') }}</td>
              <td>{{ r.transfers ?? '—' }}</td><td>{{ formatTime(r.discovered_at) }}</td>
              <td class="actions">
                <template v-if="owner && r.status==='pending'">
                  <button class="blue" @click="review('approve',r)">{{ r.body ? t('审核','Review') : t('填写答案','Answer') }}</button>
                  <button class="danger" @click="review('reject',r)">{{ t('拒绝','Reject') }}</button>
                </template>
                <button v-else class="blue" @click="review('view',r)">{{ t('查看','View') }}</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <footer class="hrow">
        <span>{{ t('共','Total') }} {{ total }}</span>
        <select class="field" v-model.number="size" :aria-label="t('每页条数','Page size')" @change="load()"><option v-for="n in [20,50,100]" :key="n" :value="n">{{ n }}{{ t('条/页',' per page') }}</option></select>
        <button class="btn" :aria-label="t('上一页','Previous')" :disabled="busy || page<=1" @click="load(page-1)"><i class="ri-arrow-left-s-line"></i></button>
        <span class="number">{{ page }}</span>
        <button class="btn" :aria-label="t('下一页','Next')" :disabled="busy || page>=pages" @click="load(page+1)"><i class="ri-arrow-right-s-line"></i></button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.questions { min-width:0; overflow-wrap:anywhere }
header,.filters,.editor { margin-bottom:16px }
nav { gap:24px; margin-bottom:18px; border-bottom:1px solid var(--line) }
nav button { padding:10px 0; border-bottom:2px solid transparent }
nav [aria-pressed=true] { color:var(--blue); font-weight:600; border-color:currentColor }
.filters label { display:flex; flex-wrap:wrap; align-items:center; gap:8px; min-width:0 }
.filters select { width:148px }
.filters input { width:260px }
.bulk { min-height:32px; margin-bottom:10px }
input[type=checkbox] { vertical-align:middle; accent-color:var(--blue); margin:0 6px 0 0 }
.scroll { overflow:auto }
table { width:100%; border-spacing:0; font-size:13px; color:#334155 }
th,td { padding:14px 10px; border-bottom:1px solid #edf0f5; text-align:left; white-space:nowrap }
th { color:#53647e; background:#f5f7fa; font-weight:500 }
tbody tr:hover { background:#f7faff }
td.question,td.answer { white-space:normal; min-width:148px; max-width:280px }
td.question button,td.answer button { text-align:left; overflow-wrap:anywhere; display:-webkit-box; -webkit-line-clamp:2; -webkit-box-orient:vertical; overflow:hidden }
td.question button:hover,td.answer button:hover { color:var(--blue) }
small { display:block; margin-top:4px; color:#758399 }
.empty { height:208px; text-align:center; color:#8292ab }
.actions button + button { margin-left:12px }
.tag { padding:3px 7px; border-radius:5px; background:#f1f5f9; font-size:12px }
.pending,.number { background:#edf4ff; color:var(--blue) }
.approved { background:#ecfdf5; color:#047857 }
.warn { color:#ac5408 }
.danger,[role=alert] { color:#b52721 }
footer { justify-content:flex-end; margin-top:16px; color:#64748b; font-size:13px }
.number { border:1px solid; border-radius:6px; padding:6px 11px }
.editor { max-width:800px }
article { border-top:1px solid var(--line); padding-top:12px }
h4 { margin:6px 0 12px }
.candidate { background:#f6f8fc; padding:12px; border-radius:8px; margin-bottom:12px }
article p { margin-top:8px; white-space:pre-wrap; max-height:220px; overflow:auto; line-height:1.7 }
textarea { resize:vertical }
</style>
