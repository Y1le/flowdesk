<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, projectApi, toast, formatTime, go } from './client.js'
import { chatError, messageText, saveCsv, statusName } from './chatCommon.js'
import ChatDialog from './ChatDialog.vue'

const props = defineProps({
  conversations: Array, members: Array, selected: String, loaded: Boolean, error: String,
})
const emit = defineEmits(['select', 'refresh', 'test'])
const pid = state.project.id
const viewKey = 'flowdesk.views.' + state.user.id + '.' + pid
const statuses = ['open','unassigned','closed','bot']
const nav = computed(() => [
  ['unread','mail-unread-line',t('未读','Unread')],
  ['read','check-double-line',t('已读','Read')],
  ['waiting','chat-off-line',t('未回','Unreplied')],
  ['individual','user-line',t('单聊','Direct')],
  ['group','group-line',t('群组','Groups')],
  ['muted','notification-off-line',t('免打扰','Muted')],
])

const tab = ref('open')
const dialog = ref('')
const viewSearch = ref('')
const contactSearch = ref('')
const defaultFilter = () => ({ query: '', flags: [], member: '', tag: '', archived: false })
const filters = ref(defaultFilter())
const pending = ref(defaultFilter())
const name = ref('')
const views = ref([])
const syncedViews = ref([])
const activeView = ref('')
const destination = ref('local')
const savingView = ref(false)
const syncError = ref(false)
const current = ref('')
const selectedIds = ref([])
const selecting = ref(false)
const busy = ref(false)
const aiExpanded = ref(false)
const botCount = computed(() => props.conversations.filter(item => item.status === 'bot').length)
const collapsed = ref(false)
const mobileViews = ref(false)
const widthViews = ref(140)
const widthInbox = ref(340)
const filterError = ref('')

try {
  const data = JSON.parse(localStorage.getItem(viewKey))
  if (Array.isArray(data)) views.value = data.filter(x => typeof x?.name === 'string' && Array.isArray(x.flags) && typeof x.query === 'string')
} catch { /* Views remain available in memory if storage is blocked. */ }

const lower = s => String(s || '').trim().toLocaleLowerCase()
const matchingViews = computed(() => views.value.filter(v => lower(v.name).includes(lower(viewSearch.value))))
const matchingSynced = computed(() => syncedViews.value.filter(v => lower(v.name+' '+v.creator).includes(lower(viewSearch.value))))
const matchingFlags = computed(() => nav.value.filter(v => lower(v[2]).includes(lower(viewSearch.value))))
const contacts = computed(() => props.conversations.filter(c => [c.name,c.email].some(x => lower(x).includes(lower(contactSearch.value)))))
const matched = computed(() => props.conversations.filter(c => {
  const f = filters.value
  if (f.archived !== !!c.archived || (f.member && f.member !== c.assignee_id)) return false
  if (f.tag && !c.tags?.includes(f.tag)) return false
  if (f.query && ![c.name, c.email, c.last_message, ...(c.tags || [])].some(x => lower(x).includes(lower(f.query)))) return false
  const rules = { unread:c.unread > 0, read:!c.unread, waiting:c.waiting, individual:true, group:false, muted:c.muted }
  return f.flags.every(flag => rules[flag])
}))
const counts = computed(() => {
  const result = Object.fromEntries(statuses.map(s => [s,0]))
  for (const c of matched.value) result[c.status]++
  return result
})
const visible = computed(() => matched.value.filter(c => c.status === tab.value))
const tags = computed(() => [...new Set(props.conversations.flatMap(c => c.tags || []))].sort())
const targetRows = computed(() => selecting.value ? visible.value.filter(c => selectedIds.value.includes(c.id)) : visible.value)
const hasFilter = computed(() => !!(filters.value.member || filters.value.tag || filters.value.flags.length || filters.value.query))
const owner = computed(() => state.project.role === 'owner')
const actions = computed(() => [
  ['filter','filter-line',t('更多筛选','More filters')],
  ['refresh','refresh-line',t('刷新','Refresh')],
  ['export','file-transfer-line',t('导出','Export list')],
  ['history','chat-download-line',t('导出聊天记录','Export transcripts')],
  ['contacts','user-add-line',t('发起聊天','Start chat')],
  ['line','chat-3-line',t('LINE 群聊需接入账号','LINE groups need an account')],
  ['batch','checkbox-multiple-line',t('批量选择','Bulk select')],
])
watch(visible, rows => { selectedIds.value = selectedIds.value.filter(id => rows.some(row => row.id === id)) })
watch(() => props.conversations.find(c => c.id === props.selected)?.status, (status, previous) => {
  if (previous && status && tab.value === previous) tab.value = status
})

function filterCopy(filter) {
  return {query:filter.query||'',flags:[...filter.flags],member:filter.member||'',tag:filter.tag||'',archived:!!filter.archived}
}
function useView(view) {
  activeView.value = view.id || ''
  current.value = view.name || ''
  filters.value = filterCopy(view)
  mobileViews.value = false
  dialog.value = ''
}
let syncSequence = 0
async function loadSynced() {
  const seq = ++syncSequence
  let rows = []
  try {
    rows = await projectApi('/views')
    if (seq !== syncSequence || state.project?.id !== pid) return
    syncError.value = false
  } catch {
    if (seq !== syncSequence || state.project?.id !== pid) return
    syncError.value = true
  }
  syncedViews.value = rows
  if (state.chatView?.project === pid) {
    const view = rows.find(v=>v.id===state.chatView.id)
    state.chatView = null
    if (view) useView(view)
  } else if (activeView.value) {
    const view = rows.find(v=>v.id===activeView.value)
    if (!view) {
      pending.value = defaultFilter()
      useView(defaultFilter())
    } else if (current.value) {
      filters.value = filterCopy(view)
      current.value = view.name
    }
  }
}
watch(()=>state.version,loadSynced,{immediate:true})
function flagChange(filter, key) {
  const opposites = { read:'unread', unread:'read', individual:'group', group:'individual' }
  filter.flags = filter.flags.includes(key)
    ? filter.flags.filter(x => x !== key)
    : filter.flags.filter(x => x !== opposites[key]).concat(key)
  if (filter === filters.value) current.value = ''
}
function persist(items) {
  try {
    localStorage.setItem(viewKey, JSON.stringify(items))
    views.value = items
    return true
  } catch {
    filterError.value = t('当前浏览器无法保存视图', 'Browser storage is unavailable')
    return false
  }
}
async function save() {
  const label = name.value.trim()
  if (!label) {
    filterError.value = t('请填写视图名称', 'Enter a view name')
    return
  }
  if (destination.value==='project') {
    if(savingView.value)return
    savingView.value=true
    try {
      const out=await projectApi('/views','POST',{...filterCopy(pending.value),name:label,shares:[]})
      await loadSynced()
      const saved=syncedViews.value.find(v=>v.id===out.id)
      if(saved)useView(saved)
      else dialog.value=''
      toast(t('已保存个人视图','Personal view saved'))
    }catch(e){filterError.value=e.status===409?t('视图名称已存在','This name is in use'):t('保存失败，请检查筛选条件','Cannot save. Check filters.')}
    finally{savingView.value=false}
    return
  }
  if (views.value.some(v => lower(v.name) === lower(label))) {
    filterError.value = t('视图名称已存在', 'This name is in use')
    return
  }
  const view = { ...filterCopy(pending.value), name: label }
  if (persist([...views.value,view])) useView(view)
}
function removeView(v) {
  if (persist(views.value.filter(x => x !== v)) && !activeView.value && current.value === v.name) current.value = ''
}
async function removePersonal(v){
  if(!confirm(t('删除个人视图','Delete personal view')+' “'+v.name+'”?'))return
  try{
    await projectApi('/views/'+v.id+'?version='+v.version,'DELETE')
    await loadSynced()
  }catch{filterError.value=t('删除失败，请刷新后重试','Could not delete. Refresh and retry.')}
}
function show(type) {
  destination.value='local'
  pending.value = filterCopy(filters.value)
  name.value = ''
  contactSearch.value = ''
  filterError.value = ''
  dialog.value = type
}
function locate(c) {
  useView({ ...defaultFilter(), archived: c.archived })
  tab.value = c.status
}
function pickContact(c) {
  locate(c)
  emit('select', c)
}
defineExpose({ openContacts: () => show('contacts'), locate })
function activate(key) {
  if (key === 'refresh') emit('refresh')
  else if (key === 'batch') {
    selecting.value = !selecting.value
    selectedIds.value = []
  } else if (key === 'line') go('/channels/overview')
  else if (key === 'export' || key === 'history') exportRows(key)
  else show(key)
}
function unavailable(key) {
  return ['history','export'].includes(key) && (!owner.value || !targetRows.value.length || busy.value)
}
function select(c) {
  if (selecting.value) {
    selectedIds.value = selectedIds.value.includes(c.id) ? selectedIds.value.filter(id => id !== c.id) : [...selectedIds.value,c.id]
    return
  }
  emit('select',c)
}
async function bulkArchive() {
  const chosen = targetRows.value
  if (busy.value || !chosen.length) return
  busy.value = true
  const failures = []
  for (const row of chosen) {
    if (pid !== state.project?.id) break
    try {
      await projectApi('/conversations/' + row.id + '/action', 'POST', {action: row.archived ? 'unarchive':'archive',version:row.version})
    } catch { failures.push(row.name) }
  }
  busy.value = false
  if (pid !== state.project?.id) return
  if (failures.length) toast(t('操作失败的联系人 ','Failed contacts ') + failures.join(', '))
  selectedIds.value = []
  selecting.value = false
  emit('refresh')
}
async function exportRows(key) {
  if (unavailable(key)) return
  busy.value = true
  try {
    // Fetch again before an export instead of relying on a stale permission snapshot.
    const rows = await projectApi('/conversations')
    if (pid !== state.project?.id) return
    const ids = new Set(targetRows.value.map(c => c.id))
    const chosen = rows.filter(c => ids.has(c.id))
    if (key === 'export') {
      saveCsv('conversations', [
        [t('客户','Customer'),t('邮箱','Email'),t('状态','Status'),t('标签','Tags'),t('最近消息','Last message'),t('时间','Time')],
        ...chosen.map(c => [c.name,c.email,statusName(c.status),c.tags?.join(', '),c.last_message,formatTime(c.updated_at)]),
      ])
    } else {
      const output = [[t('会话','Chat'),t('客户','Customer'),t('类型','Kind'),t('发送人','Author'),t('内容','Text'),t('时间','Time')]]
      for (const c of chosen) {
        if (pid !== state.project?.id) return
        const messages = await projectApi('/conversations/' + c.id + '/messages')
        for (const m of messages || []) {
          if (m.kind === 'incoming' || m.kind === 'outgoing')
            output.push([c.id,c.name,m.kind,m.author,messageText(m),formatTime(m.created_at)])
        }
      }
      if (pid === state.project?.id) saveCsv('messages',output)
    }
  } catch (err) {
    toast(chatError(err))
  } finally { busy.value = false }
}
function resize(event, view) {
  const el = event.currentTarget
  const x = event.clientX
  const size = view ? widthViews : widthInbox
  const initial = size.value
  const parentWidth = el.closest('.chat-room').clientWidth
  const max = Math.max(initial, Math.min(view ? 260 : 540, parentWidth - (view ? widthInbox.value : widthViews.value) - 370))
  el.setPointerCapture(event.pointerId)
  el.onpointermove = e => { size.value = Math.max(view ? 140 : 320, Math.min(max,initial + e.clientX - x)) }
  el.onlostpointercapture = () => { el.onpointermove = null }
}
</script>

<template>
  <div class="chat-list" :class="{collapsed, mobileViews}" :style="{'--viewer': widthViews + 'px', '--inbox': widthInbox + 'px'}">
    <aside class="views">
      <div class="view-head">
        <strong>{{ t('视图','Views') }}</strong>
        <button class="tool" :title="t('创建视图','New view')" @click="show('new')"><i class="ri-add-line"></i></button>
        <button class="tool" :title="t('管理视图','Manage views')" @click="show('manager')"><i class="ri-menu-2-line"></i></button>
        <button class="tool" :title="t('收起视图','Hide views')" @click="collapsed=true; mobileViews=false"><i class="ri-arrow-left-double-line"></i></button>
      </div>
      <label class="search nav-search">
        <i class="ri-search-line"></i>
        <input v-model="viewSearch" type="search" :placeholder="t('搜索视图和账号','Search views')">
      </label>
      <div class="view-links">
        <button v-if="lower(t('全部','All')).includes(lower(viewSearch))" :class="{active: !current && !filters.archived}" @click="useView(defaultFilter())">
          <i class="ri-inbox-line"></i>{{ t('全部','All') }}
        </button>
        <button v-if="lower(t('归档','Archived')).includes(lower(viewSearch))" :class="{active: !current && filters.archived}" @click="useView({...defaultFilter(), archived:true})">
          <i class="ri-archive-fill"></i>{{ t('归档','Archived') }}
        </button>
        <button v-for="v in matchingViews" :key="'local-'+v.name" :class="{active:!activeView&&current === v.name}" @click="useView(v)">
          <i class="ri-bookmark-line"></i><span>{{ v.name }}</span>
        </button>
        <div v-if="matchingSynced.length" class="field-label">{{t('项目视图','Project views')}}</div>
        <button v-for="v in matchingSynced" :key="v.id" :title="v.name+' · '+v.creator" :class="{active:current&&activeView===v.id}" @click="useView(v)">
          <i :class="v.mine?'ri-cloud-line':'ri-group-line'"></i><span>{{v.name}}</span>
        </button>
        <button v-if="syncError" @click="loadSynced">{{t('重试同步','Retry sync')}}</button>
        <div v-if="matchingFlags.length" class="field-label" :title="t('消息状态与会话类型','Message status and type')">{{ t('消息状态与会话类型','Message status and type') }}</div>
        <button v-for="[key,icon,text] of matchingFlags" :key="key" :aria-pressed="filters.flags.includes(key)" :class="{checked:filters.flags.includes(key)}" @click="flagChange(filters,key)">
          <i :class="'ri-' + icon"></i>{{ text }}
          <i v-if="filters.flags.includes(key)" class="ri-check-line tick"></i>
        </button>
      </div>
      <div class="resizer" @pointerdown="resize($event,true)"></div>
    </aside>
    <aside class="inbox">
      <div class="toolbar">
        <button class="tool show-views" :title="t('显示视图','Show views')" @click="collapsed=false;mobileViews=true"><i class="ri-sidebar-unfold-line"></i></button>
        <label class="search query"><i class="ri-search-line"></i><input v-model="filters.query" type="search" :placeholder="t('输入关键词搜索会话','Search chats')" @input="current=''"></label>
        <button v-for="[key,icon,text] of actions" :key="key" class="tool" :class="{highlight:key==='batch' && selecting || key==='filter' && hasFilter}"
                :title="text" :aria-label="text" :disabled="unavailable(key)" @click="activate(key)"><i :class="'ri-'+icon"></i></button>
      </div>
      <div class="ai-strip">
        <div class="ai-top">
          <strong><i :class="{online:botCount}"></i>{{ t('网站机器人','Website bot') }}</strong>
          <small>{{ t('接待中','Handling') }} {{ botCount }}</small>
          <button v-if="state.project.role==='owner'" class="ai-link" @click="go('/bot/config')">{{ t('配置','Setup') }}</button>
          <button class="ai-toggle" :aria-expanded="aiExpanded" :aria-label="t('展开 AI 工作台','Toggle AI details')" @click="aiExpanded=!aiExpanded">
            <i :class="aiExpanded?'ri-subtract-line':'ri-add-line'"></i>
          </button>
        </div>
        <p v-if="aiExpanded">{{ t('在「机器人」页签查看自动接待的会话。人工接管后会持续暂停自动回复。','Open the Bot tab to see automated conversations. Taking over pauses automatic replies until you resume them.') }}</p>
      </div>
      <div class="chat-tabs" role="tablist">
        <button v-for="s in statuses" :key="s" role="tab" :aria-selected="tab===s" :class="{active:tab===s}" @click="tab=s">
          {{ statusName(s) }}<span v-if="s !== 'closed' || counts[s]">{{ counts[s] }}</span>
        </button>
      </div>
      <div v-if="selecting" class="bulk">
        <label><input type="checkbox" :checked="!!visible.length && selectedIds.length === visible.length"
          @change="selectedIds=$event.target.checked ? visible.map(c=>c.id) : []">{{ t('全选','All') }} ({{ selectedIds.length }})</label>
        <button class="btn" :disabled="!targetRows.length||busy" @click="bulkArchive">{{ filters.archived ? t('移出归档','Restore') : t('归档','Archive') }}</button>
        <button class="btn" @click="selecting=false">{{ t('取消','Cancel') }}</button>
      </div>
      <div v-if="error" class="failure">{{ error }} <button class="ai-link" @click="emit('refresh')">{{ t('重试','Retry') }}</button></div>
      <div class="threads">
        <div v-if="!visible.length && !error" class="empty">
          <i :class="loaded?'ri-chat-3-line':'ri-loader-4-line'"></i>
          <span>{{ !loaded ? t('加载中','Loading') : filters.flags.includes('group') ? t('网站客服仅支持单聊','Website chat supports direct messages only') : t('当前视图暂无会话','No chats in this view') }}</span>
          <button v-if="hasFilter" class="ai-link" @click="useView(defaultFilter())">{{ t('清空筛选','Clear filters') }}</button>
        </div>
        <button v-for="c in visible" :key="c.id" class="thread" :class="{chosen:c.id===selected}" @click="select(c)">
          <i v-if="selecting" :class="selectedIds.includes(c.id)?'ri-checkbox-fill':'ri-checkbox-blank-line'"></i>
          <span class="badge">
            {{ Array.from(c.name)[0]?.toUpperCase() }}<i class="ri-chat-3-fill"></i>
          </span>
          <span class="preview">
            <span class="topic"><b>{{ c.name }}</b><i v-if="c.muted" class="ri-notification-off-line"></i><time>{{ formatTime(c.updated_at) }}</time></span>
            <span class="line"><span>{{ c.last_message }}</span><em v-if="c.unread">{{ c.unread }}</em></span>
          </span>
        </button>
      </div>
      <div class="resizer" @pointerdown="resize($event,false)"></div>
    </aside>

    <ChatDialog v-if="dialog==='contacts'" :title="t('选择联系人','Select contact')" @dismiss="dialog=''">
      <input v-model="contactSearch" type="search" class="field dialog-input" :placeholder="t('搜索姓名或邮箱','Search by name or email')">
      <button v-for="c in contacts" :key="c.id" class="contact" @click="pickContact(c)">
        <span class="badge">{{ Array.from(c.name)[0] }}</span><span>{{ c.name }}<small>{{ c.email || t('网站客服','Web chat') }}</small></span><i class="ri-arrow-right-s-line"></i>
      </button>
      <div v-if="!contacts.length" class="empty">
        <i class="ri-contacts-book-line"></i>{{ t('暂无符合条件的联系人','No matching contacts') }}
        <button class="btn primary" @click="dialog='';emit('test')">{{ t('测试收发消息','Test chat') }}</button>
      </div>
    </ChatDialog>
    <ChatDialog v-if="dialog==='manager'" :title="t('管理视图','Manage views')" @dismiss="dialog=''">
      <button v-if="owner" class="btn primary" @click="go('/settings/team/views')">{{t('管理团队视图','Manage team views')}}</button>
      <div v-for="v in syncedViews" :key="v.id" class="saved">
        <button class="ai-link" @click="useView(v)">{{v.name}} · {{v.visibility==='private'?t('个人','Personal'):t('团队','Team')}}</button>
        <button v-if="v.mine&&v.visibility==='private'" class="tool" :title="t('删除','Delete')" @click="removePersonal(v)"><i class="ri-delete-bin-line"></i></button>
      </div>
      <p class="sub">{{ t('本地视图只保存在此浏览器。选中视图后可另存到项目。','Local views stay in this browser. Select one to save a copy to the project.') }}</p>
      <div v-for="v in views" :key="v.name" class="saved">
        <button class="ai-link" @click="useView(v)">{{ v.name }}</button>
        <button class="tool" :title="t('删除','Delete')" @click="removeView(v)"><i class="ri-delete-bin-line"></i></button>
      </div>
      <p v-if="filterError" class="failure">{{ filterError }}</p>
      <div class="buttons"><button class="btn primary" @click="show('new')">{{ t('创建视图','New view') }}</button></div>
    </ChatDialog>
    <ChatDialog v-if="dialog==='new' || dialog==='filter'" :title="dialog==='new'?t('创建视图','New view'):t('更多筛选','More filters')" @dismiss="dialog=''">
      <form class="filter-form" @submit.prevent="dialog==='new' ? save() : useView({...pending,name:''})">
        <label v-if="dialog==='new'">{{ t('视图名称','View name') }}<input v-model="name" required class="field" maxlength="36"></label>
        <label v-if="dialog==='new'">{{t('保存位置','Save to')}}<select class="field" v-model="destination">
          <option value="local">{{t('仅此浏览器','This browser only')}}</option>
          <option value="project">{{t('当前项目 · 仅自己','Project · private')}}</option>
        </select></label>
        <label>{{ t('关键词','Keyword') }}<input v-model="pending.query" class="field" type="search" maxlength="160"></label>
        <label>{{ t('接待成员','Agent') }}
          <select v-model="pending.member" class="field"><option value="">{{ t('全部','All') }}</option><option v-for="m in members" :key="m.id" :value="m.id">{{ m.name }}</option></select>
        </label>
        <label>{{ t('客户标签','Contact tag') }}
          <select v-model="pending.tag" class="field"><option value="">{{ t('全部','All') }}</option><option v-for="tag in tags" :key="tag">{{ tag }}</option></select>
        </label>
        <div class="chips">
          <button v-for="[key,,text] of nav" :key="key" type="button" class="btn" :class="{primary:pending.flags.includes(key)}" @click="flagChange(pending,key)">{{ text }}</button>
          <button type="button" class="btn" :class="{primary:pending.archived}" @click="pending.archived=!pending.archived">{{ t('归档','Archived') }}</button>
        </div>
        <p v-if="filterError" class="failure">{{ filterError }}</p>
        <div class="buttons">
          <button type="button" class="btn" @click="pending=defaultFilter()">{{ t('重置','Reset') }}</button>
          <button v-if="dialog==='filter'" type="button" class="btn" @click="dialog='new'">{{ t('保存为新视图','Save as view') }}</button>
          <button type="submit" class="btn primary" :disabled="savingView">{{ dialog==='new'?t('保存','Save'):t('筛选','Apply') }}</button>
        </div>
      </form>
    </ChatDialog>
  </div>
</template>
<style scoped>
.chat-list{display:flex;min-width:0;flex:0 0 auto;height:100%;border-radius:14px}
.chat-list :where(button:not(.btn)){border:none;cursor:pointer;color:inherit;background:none;padding:0}
.chat-list button:disabled{opacity:.55;cursor:not-allowed}
.views,.inbox{position:relative;display:flex;flex-direction:column;min-height:0}
.views{width:var(--viewer);background:#f2f7fe;border-radius:14px 0 0 14px}
.view-head,.toolbar,.ai-top,.chat-tabs,.bulk,.topic,.line,.search,.saved,.buttons,.chips,.contact{display:flex;align-items:center}
.view-head,.toolbar{height:48px;flex-shrink:0;padding:0 8px 0 12px}
.view-head strong{margin-right:auto;font-size:14px}
.chat-list .tool{color:#53647a;font-size:17px;display:grid;place-items:center;width:28px;height:30px;border-radius:6px;flex-shrink:0}
.chat-list .tool.highlight,.chat-list .tool:not(:disabled):hover{color:#2563eb;background:#dbeafe}
.search{background:#fff;color:#9ca3af;border-radius:10px;gap:7px;padding:0 9px;height:34px;min-width:0;flex-shrink:0}
.nav-search{margin:5px 10px 10px}
.search input{font-size:12px;border:0;background:none;color:#1e293b;outline:none;flex:1;min-width:0;padding:0;width:100%}
.search input::placeholder{color:#9ca3af}
.search:focus-within{box-shadow:0 0 0 1px #2563eb}
.view-links,.threads{overflow:auto;scrollbar-width:thin;flex:1}
.view-links{padding:0 8px}
.view-links button{width:100%;display:flex;align-items:center;gap:8px;min-height:36px;line-height:18px;font-size:14px;padding:4px 9px!important;color:#475569!important;border-radius:6px;margin-bottom:2px;position:relative}
.view-links button:hover,.thread:hover,.contact:hover{background:#eaf2ff!important}
.view-links button:is(.active,.checked){background:#dbeafe;color:#2563eb!important;font-weight:600}
.view-links button.active::before{content:'';position:absolute;left:0;width:2px;height:16px;background:#2563eb;border-radius:2px}
.view-links button i{font-size:15px;font-weight:400}
.tick,.contact>i{margin-left:auto}
.field-label,.view-links button span,.topic b,.line span{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
.field-label{font-size:12px;color:#94a3b8;padding:12px 12px 8px}
.resizer{position:absolute;z-index:3;right:-3px;top:0;width:6px;height:100%;cursor:ew-resize;touch-action:none}
.resizer:hover{background:#60a5fa4d}
.inbox{width:var(--inbox);min-width:0;background:linear-gradient(145deg,#fff,#f4f8fd);border-radius:0 14px 14px 0}
.toolbar{border-bottom:1px solid #eef2f6;padding:0 8px 0 10px}
.query{border:1px solid #dcdfe6;flex:1;border-radius:9px;margin-right:2px;height:32px}
.ai-strip{border:1px solid #eaeef3;border-radius:8px;background:#f8fafc;margin:7px 8px 2px;color:#64748b;font-size:12px}
.ai-strip p{margin:0;padding:4px 8px 10px;line-height:1.6}
.ai-top{height:32px;padding:0 8px;gap:8px}
.ai-top strong{color:#1e293b;margin-right:auto;font-weight:600;display:flex;align-items:center;gap:5px}
.ai-top strong i{background:#94a3b8;width:7px;height:7px;border-radius:50%}
.ai-top strong i.online{background:#16a34a}
.ai-top small,.chat-list .ai-toggle{border:1px solid #e5e7eb;background:white;border-radius:5px;padding:2px 5px;color:#64748b;font-size:11px}
.chat-list .ai-link{color:#2563eb;font-size:inherit}
.chat-tabs{padding:0 8px;justify-content:space-between;flex-shrink:0;height:44px;border-bottom:1px solid #dcdfe6}
.chat-tabs button{display:flex;align-items:center;height:100%;gap:4px;color:#475569!important;font-size:12px;position:relative}
.chat-tabs .active{color:#2563eb!important}
.chat-tabs .active::after{position:absolute;content:'';width:100%;bottom:-1px;left:0;height:2px;background:#2563eb}
.chat-tabs span,.line em{padding:0 4px;min-width:16px;height:16px;font-size:11px;line-height:16px;border-radius:10px;font-style:normal}
.chat-tabs .active span{background:#2563eb;color:#fff}
.empty{padding:37px 8px 12px;display:flex;align-items:center;flex-direction:column;gap:14px;color:#64748b;font-size:12px;text-align:center}
.empty>i{color:#d9dde3;font-size:28px}
.threads{padding:0 7px}
.chat-list .thread,.chat-list .contact{display:flex;align-items:center;text-align:left;width:100%;border-radius:9px;gap:9px;padding:11px 9px;margin:3px 0}
.chat-list .thread.chosen{background:#e1edff}
.badge{position:relative;flex:none;display:grid;place-items:center;background:#dbeafe;color:#1d4ed8;width:38px;height:38px;border-radius:50%;font-size:16px;font-weight:600}
.badge i{position:absolute;bottom:-1px;right:-3px;background:#fff;border-radius:50%;font-size:15px;color:#3b82f6}
.preview{flex:1;min-width:0}
.topic,.line{gap:6px}
.topic b{font-weight:600;font-size:14px}
.topic time,.line em{margin-left:auto;flex:none;font-size:11px}
.topic time,.line,.contact small,.sub{color:#64748b}
.line{font-size:12px;margin-top:7px}
.line em{background:#ef4444;color:#fff;text-align:center}
.contact span{overflow-wrap:anywhere}
.contact small{display:block;font-size:12px;margin-top:4px}
.bulk{justify-content:space-between;padding:6px 10px;gap:6px;font-size:12px;background:#eff6ff}
.bulk label{margin-right:auto}
.bulk .btn{padding:0 8px!important;font-size:12px}
.sub{font-size:13px;line-height:1.7}
.filter-form,.filter-form label{display:grid;gap:8px}
.filter-form{gap:16px}
.filter-form label{font-size:13px;color:#475569}
.dialog-input,.filter-form .field{width:100%}
.saved{justify-content:space-between;gap:6px;margin:8px 0;overflow-wrap:anywhere}
.buttons,.chips{justify-content:flex-end;flex-wrap:wrap;gap:8px;margin-top:12px}
.chips{justify-content:flex-start;margin:0}
.chips .btn{padding:0 8px;font-size:13px}
.failure{margin:8px;color:#b91c1c;font-size:12px}
.chat-list .show-views,.collapsed .views{display:none}
.collapsed .inbox{border-radius:14px}
.collapsed .show-views{display:grid}
@container (max-width:890px){
  .chat-list:not(.mobileViews) .views{display:none}
  .inbox{border-radius:14px;width:320px}
  .chat-list .show-views{display:grid}
  .chat-list .toolbar .tool{width:24px}
  .chat-list .resizer{display:none}
  .chat-list.mobileViews .views{position:absolute;z-index:6;height:100%;width:220px;box-shadow:8px 0 26px #1e293b22}
}
@media(max-width:860px){
  .chat-list{position:fixed;left:0;top:0;z-index:36;width:min(86vw,390px);box-shadow:6px 0 30px #0f172a1f}
  .chat-list .inbox{background:#fff;width:100%;border-radius:0}
  .chat-list .toolbar .tool{width:clamp(21px,6.3vw,28px);font-size:16px}
  .chat-list.mobileViews .views{border-radius:0}
  .ai-top{gap:5px}
}
</style>
