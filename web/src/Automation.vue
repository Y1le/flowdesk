<script setup>
import { computed, ref, watch, onMounted, onBeforeUnmount } from 'vue'
import { state, t, formatTime, projectApi, toast, go } from './client'
import { clientID } from './chatCommon'
import ChatDialog from './ChatDialog.vue'

const rows = ref([])
const plugins = ref([])
const pluginID = ref('default')
const plugin = computed(() => plugins.value.find(item => item.id === pluginID.value))
const rulesPath = computed(() => pluginID.value === 'default' ? '/automation' : '/site-plugins/' + pluginID.value + '/automation')
function pluginName(item) {
  return item.is_default ? item.name + t('（默认）', ' (default)') : item.name
}
const project = state.project.id
const allowed = computed(() => state.project?.role === 'owner')
const query = ref('')
const filter = ref('')
const dialog = ref('')
const target = ref(null)
const draft = ref({})
const saving = ref(false)
const loaded = ref(false)
const loadError = ref(false)
const formError = ref('')
const actions = computed(() => ({
  tag: t('添加客户标签', 'Add a contact tag'),
  note: t('添加内部备注', 'Add a private note'),
  reply: t('回复访客', 'Reply to visitor'),
}))
const matches = computed(() => {
  const search = query.value.trim().toLowerCase()
  return rows.value.filter(rule =>
    (!filter.value || (filter.value === 'on') === rule.enabled) &&
    [rule.name, rule.keyword, rule.value].some(s => s.toLowerCase().includes(search)))
})
let serial = 0
let disposed = false
let pending
const live = () => !disposed && state.project?.id === project

async function refresh() {
  if (!allowed.value || !live()) return
  const n = ++serial
  try {
    const [data, result] = await Promise.all([projectApi('/site-plugins'), projectApi(rulesPath.value)])
    if (!live() || !allowed.value || serial !== n) return
    plugins.value = data.plugins
    if (!plugin.value) throw new Error()
    rows.value = result
    loadError.value = false
  } catch {
    if (live() && serial === n) {
      rows.value = []
      loadError.value = true
    }
  } finally {
    if (live() && serial === n) loaded.value = true
  }
}

function show(mode, rule) {
  formError.value = ''
  target.value = rule && { ...rule, path: rulesPath.value, plugin: pluginName(plugin.value) }
  draft.value = { name: '', keyword: '', action: 'tag', value: '' }
  pending = null
  dialog.value = mode
}
function dismiss() { if (!saving.value) dialog.value = '' }

async function submit() {
  if (!allowed.value || !live() || saving.value) return
  const mode = dialog.value
  const row = target.value
  saving.value = true
  formError.value = ''
  try {
    if (mode === 'create') {
      const raw = JSON.stringify(draft.value)
      if (pending?.raw !== raw) pending = { raw, id: clientID() }
      await projectApi('/automation', 'POST', { ...draft.value, request_id: pending.id })
      query.value = filter.value = ''
    } else if (mode === 'delete') {
      await projectApi('/automation/' + row.id, 'DELETE')
    } else {
      await projectApi(row.path + '/' + row.id, 'PATCH', { enabled: !row.enabled })
    }
    if (!live()) return
    dialog.value = ''
    toast(mode === 'create'
      ? t('规则已保存，请手动启用', 'Rule saved. Enable it to start.')
      : mode === 'delete' ? t('规则已删除', 'Rule deleted') : t('规则状态已更新', 'Rule status updated'))
    await refresh()
  } catch (e) {
    if (!live()) return
    formError.value = e.status === 400
      ? t('请填写有效的名称、关键词和内容', 'Check the name, keyword and content.')
      : e.status === 404 ? t('插件或规则已被删除，请刷新', 'Plugin or rule no longer exists. Refresh the list.')
        : t('保存未完成，请重试', 'Could not save the change. Try again.')
  } finally { saving.value = false }
}

watch(() => state.version, refresh)
watch(pluginID, () => {
  rows.value = []
  loaded.value = loadError.value = false
  refresh()
})
watch(allowed, ok => { if (!ok) { ++serial; rows.value = []; plugins.value = []; dialog.value = '' } else refresh() })
onMounted(refresh)
onBeforeUnmount(() => { disposed = true })
</script>

<template>
  <section class="automation">
    <div class="heading">
      <h2>{{ t('自动化', 'Automation') }} <span>{{ t('网站客服', 'Website chat') }}</span></h2>
      <button v-if="allowed" class="btn primary" @click="show('create')">
        <i class="ri-add-line"></i> {{ t('创建规则', 'Create rule') }}
      </button>
    </div>
    <p v-if="!allowed" class="empty">{{ t('仅项目管理员可管理自动化规则。','Only project owners can manage automation rules.') }}</p>
    <template v-else>
      <div class="filters">
        <label class="plugin">{{ t('网站插件','Website plugin') }}
          <select v-model="pluginID" class="field" :disabled="!!dialog || !plugins.length">
            <option v-for="item in plugins" :key="item.id" :value="item.id">{{ pluginName(item) }}{{ item.enabled ? '' : t(' · 已停用',' · inactive') }}</option>
          </select>
        </label>
        <input class="field" v-model="query" type="search" :aria-label="t('搜索规则','Search rules')" :placeholder="t('规则名称、关键词或内容','Rule, keyword or content')">
        <select v-model="filter" class="field" :aria-label="t('筛选状态','Filter by status')">
          <option value="">{{ t('全部状态','All statuses') }}</option>
          <option value="on">{{ t('已启用','Enabled') }}</option>
          <option value="off">{{ t('未启用','Disabled') }}</option>
        </select>
        <button type="button" class="btn" @click="refresh"><i class="ri-refresh-line"></i> {{ t('刷新','Refresh') }}</button>
        <small>{{ matches.length }} {{ t('条规则','rules') }}</small>
      </div>
      <p class="hint">{{ t('项目内共享规则。开关和近 7 天统计仅对应所选插件，新插件默认关闭所有规则。','Rules are shared across the project. Switches and 7-day counts apply to the selected plugin. New plugins start with all rules off.') }}</p>
      <p v-if="plugin && !plugin.enabled" class="hint">{{ t('当前插件已停用。重新启用插件后，已选规则才会生效。','This plugin is inactive. Selected rules take effect when it is reactivated.') }}</p>
      <p class="hint">{{ t('关键词匹配不区分大小写。按创建顺序执行所有匹配的标签和备注，每条来信只发送首个匹配的自动回复。','Keywords are case-insensitive. All matching tags and notes run in creation order. Only the first matching reply is sent.') }}</p>
      <div class="grid-wrap">
        <p v-if="loadError" class="empty" role="alert">{{ t('加载失败，请刷新重试。','Could not load rules. Refresh to try again.') }}</p>
        <p v-else-if="!loaded" class="empty">{{ t('正在加载…','Loading…') }}</p>
        <table v-else-if="matches.length">
          <thead>
            <tr>
              <th>{{ t('状态','Status') }}</th>
              <th>{{ t('名称 / 关键词','Rule / keyword') }}</th>
              <th>{{ t('执行动作','Action') }}</th>
              <th>{{ t('近 7 天执行 / 跳过','7 days · run / skipped') }}</th>
              <th>{{ t('创建时间','Created') }}</th>
              <th>{{ t('操作','Actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in matches" :key="row.id">
              <td><button class="toggle" role="switch" :aria-checked="row.enabled" :aria-label="row.name" @click="show('toggle',row)"><i></i>{{ row.enabled ? t('已启用','Enabled') : t('未启用','Disabled') }}</button></td>
              <td><strong>{{ row.name }}</strong><small>{{ row.keyword }}</small></td>
              <td>{{ actions[row.action] }}<small class="preview" :title="row.value">{{ row.value }}</small></td>
              <td><span class="mobile-label">{{ t('近 7 天执行 / 跳过','7 days · run / skipped') }}</span>{{ row.runs }} / {{ row.skipped }}</td>
              <td><span class="mobile-label">{{ t('创建时间','Created') }}</span>{{ formatTime(row.created_at) }}</td>
              <td><button class="remove" @click="show('delete',row)">{{ t('删除','Delete') }}</button></td>
            </tr>
          </tbody>
        </table>
        <div v-else class="empty">
          <i class="ri-flow-chart"></i>
          <strong>{{ rows.length ? t('没有符合条件的规则','No matching rules') : t('暂无自动化规则','No automation rules yet') }}</strong>
          <p v-if="!rows.length">{{ t('例如，当访客提到“报价”时，给客户添加“询价”标签。','Try tagging a customer as “Pricing” when their message contains “quote”.') }}</p>
        </div>
      </div>
      <div class="foot">
        <small>{{ t('自动回复不计入人工首响，也不会改变接待人。','Automatic replies do not count as human responses or change assignments.') }}</small>
        <button class="btn" @click="go('/chat')">{{ t('前往聊天','Open inbox') }} <i class="ri-arrow-right-line"></i></button>
      </div>
    </template>
    <ChatDialog v-if="dialog" :title="dialog==='create' ? t('创建规则','Create rule') : dialog==='delete' ? t('删除规则','Delete rule') : target.enabled ? t('停用规则','Disable rule') : t('启用规则','Enable rule')" @dismiss="dismiss">
      <form @submit.prevent="submit">
        <template v-if="dialog==='create'">
          <label>{{ t('规则名称','Rule name') }}<input v-model.trim="draft.name" class="field" required maxlength="80" autofocus :placeholder="t('例如，询价跟进','For example, Pricing follow-up')"></label>
          <label>{{ t('访客消息包含','Visitor message contains') }}<input v-model.trim="draft.keyword" class="field" required maxlength="100" :placeholder="t('一个关键词或短语','A keyword or phrase')"></label>
          <label>{{ t('执行动作','Action') }}
            <select v-model="draft.action" class="field" @change="draft.value=''">
              <option v-for="(label,key) in actions" :key="key" :value="key">{{ label }}</option>
            </select>
          </label>
          <label>{{ draft.action==='tag' ? t('客户标签','Contact tag') : draft.action==='note' ? t('内部备注','Private note') : t('自动回复内容','Automatic reply') }}
            <input v-if="draft.action==='tag'" class="field" required maxlength="64" v-model.trim="draft.value">
            <textarea v-else class="field" required maxlength="5000" rows="4" v-model.trim="draft.value"></textarea>
          </label>
          <small>{{ t('新规则在所有插件上默认停用。保存后，请逐个选择要启用它的插件。','New rules start disabled on all plugins. After saving, enable the rule on each intended plugin.') }}</small>
        </template>
        <template v-else>
          <strong>{{ target.name }}</strong>
          <p class="summary">{{ target.keyword }} → {{ actions[target.action] }}<br>{{ target.value }}</p>
          <p v-if="dialog==='delete'" class="error">{{ t('此操作会从所有网站插件中永久删除这条规则。历史消息和已有标签将保留。','This permanently deletes the rule from every website plugin. Past messages and tags are kept.') }}</p>
          <template v-else>
            <p>{{ t('仅更改此插件的规则开关','Only this plugin will change') }} · <strong>{{ target.plugin }}</strong></p>
            <p v-if="target.enabled">{{ t('停用后，新消息将不再触发此规则。','New messages will no longer trigger this rule.') }}</p>
            <p v-else-if="target.action==='reply'">{{ t('启用后，匹配的消息将自动向网站访客发送上述回复。','This will send the reply above to website visitors when their message matches.') }}</p>
            <p v-else>{{ t('启用后，符合条件的新消息将自动执行此动作。','New matching messages will run this action automatically.') }}</p>
          </template>
        </template>
        <p class="error" v-if="formError" role="alert">{{ formError }}</p>
        <div class="controls">
          <button class="btn" type="button" @click="dismiss" :disabled="saving">{{ t('取消','Cancel') }}</button>
          <button class="btn primary" :class="{danger:dialog==='delete'}" :disabled="saving">{{ dialog==='create' ? t('保存规则','Save rule') : dialog==='delete' ? t('确认删除','Delete') : target.enabled ? t('确认停用','Disable') : t('确认启用','Enable') }}</button>
        </div>
      </form>
    </ChatDialog>
  </section>
</template>

<style scoped>
.automation{width:100%;height:100%;padding:24px;overflow:auto;border-radius:14px;background:#f8fafc;color:#1e293b;font-size:14px}
.heading,.filters,.foot,.controls,.toggle{display:flex;align-items:center;gap:10px}
.heading,.foot{justify-content:space-between;flex-wrap:wrap}
.heading h2{margin:0;font-size:19px;display:flex;align-items:center;gap:12px;flex-wrap:wrap}
.heading h2 span{font-size:12px;color:#2563eb;border-radius:5px;padding:4px 8px;background:#e6effd;font-weight:500}
.filters{margin-top:20px;background:white;border:1px solid #e5ebf3;padding:14px;border-radius:10px;flex-wrap:wrap}
.filters input{width:min(320px,100%)}
.filters select{width:auto}
.plugin{display:flex;align-items:center;gap:8px;max-width:100%;white-space:nowrap}
.plugin .field{min-width:0;max-width:240px}
.filters small{margin-left:auto}
.hint,.foot,small{font-size:13px;line-height:1.6;color:#64748b}
.hint,.foot{margin:14px 0}
.grid-wrap{border-radius:10px;border:1px solid #e5ebf3;background:white;overflow:auto}
table{border-collapse:collapse;width:100%;font-size:13px;text-align:left;min-width:780px}
td,th{padding:15px;border-bottom:1px solid #edf1f6;vertical-align:middle}
th{background:#f5f8fc;font-weight:500;color:#475569}
tr:last-child td{border-bottom:none}
td strong,td small{display:block;max-width:240px;overflow-wrap:anywhere}
.preview{overflow:hidden;display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;white-space:pre-line}
.toggle,.remove{border:0;background:none;padding:3px 0;color:#64748b;font-size:13px;cursor:pointer;white-space:nowrap}
.toggle i{display:block;width:30px;height:17px;background:#cbd5e1;border-radius:15px;padding:2px}
.toggle i:after{display:block;border-radius:50%;width:13px;height:13px;background:white;content:""}
.toggle[aria-checked=true] i{background:#2563eb}
.toggle[aria-checked=true] i:after{margin-left:auto}
.remove,.error{color:#b91c1c}
.empty{text-align:center;color:#64748b;padding:65px 10px}
.empty i{display:block;font-size:36px;margin-bottom:12px;color:#94a3b8}
.empty strong{color:#475569}
form{display:grid;gap:15px;overflow-wrap:anywhere}
form p{margin:0;line-height:1.6}
form label{display:grid;gap:6px}
form .field{width:100%}
form textarea{min-height:100px;resize:vertical}
.controls{justify-content:flex-end}
.controls .danger{background:#dc2626;border-color:#dc2626}
.summary{background:#f1f5f9;white-space:pre-wrap;padding:12px;border-radius:8px;max-height:220px;overflow:auto}
.mobile-label{display:none}
@media(max-width:900px){
  .automation{padding:15px}
  .filters{padding:10px}
  .filters input{width:100%}
  table,tbody,tr,td{display:block;min-width:0}
  thead{display:none}
  tr{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:8px;padding:14px;border-bottom:1px solid #e5ebf3}
  td{border:0;padding:0;grid-column:1 / -1}
  td:first-child{grid-column:1}
  td:last-child{grid-row:1;grid-column:2}
  td strong,td small{max-width:none}
  .mobile-label{display:inline-block;margin-right:8px;color:#64748b}
}
</style>
