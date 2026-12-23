<script setup>
import ContactStage from './ContactStage.vue'
import ToolsAssistant from './ToolsAssistant.vue'
import BotAssistant from './BotAssistant.vue'
import ContactFields from './ContactFields.vue'
import { computed, ref, reactive, watch, nextTick, onMounted, onBeforeUnmount } from 'vue'
import { state, t, projectApi, toast, formatTime, go } from './client.js'
import { chatError, clientID, isSendKey, messageText, statusName } from './chatCommon.js'
import ChatDialog from './ChatDialog.vue'

const props = defineProps({item: Object, members: Array, drafts: Map, drawer: Boolean, preview: Boolean, plugin: Object})
const emit = defineEmits(['change','back','deselect'])
const path = (props.plugin?'/site-plugins/'+props.plugin.id:'')+'/conversations/' + props.item.id
const pid = state.project.id
const history = ref([])
const log = ref()
const editor = ref()
const details = ref(false)
const detailsMask = ref()
const hideDetails = ref(false)
const dialog = ref('')
const actionBusy = ref(false)
const feedback = ref('')
const failure = ref('')
const loadFailure = ref('')
const contact = ref({})
const savedReplies = ref([])
const replySearch = ref('')
const loadingReplies = ref(false)
const replyOptions = computed(() => savedReplies.value.filter(row =>
  [row.title,row.category,row.body].some(s => s.toLowerCase().includes(replySearch.value.trim().toLowerCase()))
))
const assignedElsewhere = computed(() => !!props.item.assignee_id && props.item.assignee_id !== state.user.id)
const canManage = computed(() => !assignedElsewhere.value || state.project.role === 'owner')
const assignee = computed(() => props.members.find(m => m.id === props.item.assignee_id))
const open = computed(() => props.item.status !== 'closed')
const draft = props.drafts.get(props.item.id) || reactive({kind:'outgoing', outgoing:'', note:'', pending:null, sending:false})
props.drafts.set(props.item.id,draft)
const locked = computed(() => draft.kind === 'outgoing' && (assignedElsewhere.value || !open.value))
const placeholder = computed(() => {
  if (draft.kind === 'note') return t('内部备注仅项目成员可见','Only project members can see this note')
  if (!open.value) return t('重新打开后可回复','Reopen this chat to reply')
  if (assignedElsewhere.value) return t('当前由其他客服接待','Another agent is handling this chat')
  return t('输入消息，Enter 发送，Shift + Enter 换行','Type a reply. Enter to send, Shift + Enter for a new line.')
})
let disposed = false
let requestId = 0
let seen = 0
const alive = () => !disposed && state.project?.id === pid
function nearEnd() {
  const el = log.value
  return el && el.scrollHeight - el.scrollTop - el.clientHeight < 65
}

async function markViewed() {
  const seq = history.value.at(-1)?.seq
  if (!alive() || document.hidden || !props.item.unread || !seq || seq <= seen || !nearEnd()) return
  if (props.preview || dialog.value || detailsMask.value?.offsetHeight || (props.drawer && matchMedia('(max-width:860px)').matches)) return
  seen = seq
  try {
    await projectApi(path+'/action','POST',{action:'read',version:props.item.version,seen_seq:seq})
    if (alive()) emit('change')
  } catch (e) {
    if (seen === seq) seen = 0
    if (alive()) loadFailure.value = chatError(e)
  }
}
async function fetchMessages(forceScroll = false) {
  if (!alive()) return
  const request = ++requestId
  try {
    const messages = await projectApi(path+'/messages')
    if (!alive() || request !== requestId) return
    const stick = forceScroll || nearEnd() || !history.value.length
    history.value = messages || []
    loadFailure.value = ''
    await nextTick()
    if (!alive()) return
    if (stick) log.value.scrollTop = log.value.scrollHeight
    markViewed()
  } catch (err) {
    if (alive() && request === requestId) {
      loadFailure.value = chatError(err)
      if ([401,403,404].includes(err.status)) history.value = []
    }
  }
}
function chooseKind(kind) {
  draft.kind = kind
  failure.value = ''
  nextTick(() => editor.value?.focus())
}
function keyboard(event) {
  if (isSendKey(event)) {
    event.preventDefault()
    send()
  }
}
async function send() {
  const kind = draft.kind
  const body = draft[kind].trim()
  if (!alive() || draft.sending || !body || locked.value) return
  draft.sending = true
  failure.value = ''
  // Reuse the same request ID when a timeout leaves the send result unknown.
  if (draft.pending?.body !== body || draft.pending.kind !== kind)
    draft.pending = {kind,body,client_id:clientID()}
  try {
    await projectApi(path+'/messages', 'POST', draft.pending)
    draft[kind] = ''
    draft.pending = null
    if (alive()) {
      emit('change')
      await fetchMessages(true)
    }
  } catch (err) {
    if (alive()) {
      failure.value = chatError(err)
      emit('change')
    }
  } finally {
    draft.sending = false
    if (alive()) nextTick(() => editor.value?.focus())
  }
}
async function action(name, assigneeID) {
  if (actionBusy.value || !alive()) return
  actionBusy.value = true
  feedback.value = ''
  try {
    await projectApi(path+'/action','POST',{ action:name, version:props.item.version, assignee_id:assigneeID })
    if (alive()) {
      dialog.value = ''
      emit('change')
    }
  } catch (e) {
    if (alive()) {
      if (dialog.value) feedback.value = chatError(e)
      else toast(chatError(e))
      emit('change')
    }
  } finally {
    actionBusy.value = false
  }
}
const catalog = ref([]), newTag = ref('')
function addTag() {
  const tag = newTag.value.trim()
  if (!tag) return
  if (!contact.value.tags.includes(tag)) {
    if (contact.value.tags.length >= 20 || Array.from(tag).length > 64) {
      feedback.value = t('最多 20 个标签，每个最多 64 字','Up to 20 tags of 64 characters each')
      return
    }
    contact.value.tags.push(tag)
  }
  feedback.value = ''
  newTag.value = ''
}
async function editContact() {
  const {name,email,note,tags} = props.item
  contact.value = {name,email,note,tags:[...(tags || [])]}
  feedback.value = ''
  dialog.value = 'edit'
  newTag.value = ''
  catalog.value = []
  try {
    const data = await projectApi('/tags')
    if (alive()) catalog.value = data.tags
  } catch (e) { if (alive()) feedback.value = chatError(e) }
}
async function showReplies() {
  replySearch.value = ''
  feedback.value = ''
  savedReplies.value = []
  dialog.value = 'replies'
  loadingReplies.value = true
  try {
    savedReplies.value = await projectApi('/replies')
  } catch (e) {
    feedback.value = chatError(e)
  } finally {
    loadingReplies.value = false
  }
}
function insertReply(row) {
  if (!alive() || locked.value || draft.sending) return
  const text = [draft[draft.kind],row.body].filter(Boolean).join('\n')
  if (Array.from(text).length > 5000) {
    feedback.value = t('插入后将超过 5000 字，请先缩短草稿','This would exceed 5,000 characters. Shorten the draft first.')
    return
  }
  draft[draft.kind] = text
  dialog.value = ''
  nextTick(() => editor.value?.focus())
}
async function saveContact() {
  if (actionBusy.value || !alive()) return
  actionBusy.value = true
  try {
    addTag()
    if (newTag.value.trim()) return
    await projectApi(path+'/contact','PATCH',contact.value)
    if (alive()) {
      emit('change')
      dialog.value = ''
      toast(t('已保存客户资料','Contact saved'))
    }
  } catch (e) {
    feedback.value = chatError(e)
  } finally {
    actionBusy.value = false
  }
}
function visibleAgain() {
  if (!document.hidden) fetchMessages()
}
watch(() => props.item.version, () => fetchMessages())
watch([() => props.item.unread, () => props.drawer, () => props.preview, dialog, details], markViewed, {flush:'post'})
onMounted(() => {
  fetchMessages(true)
  document.addEventListener('visibilitychange', visibleAgain)
})
onBeforeUnmount(() => {
  disposed = true
  document.removeEventListener('visibilitychange', visibleAgain)
})
</script>

<template>
  <section class="thread-room" :class="{showDetails:details,hideDetails}">
    <div class="chat-center">
      <div class="room-head">
        <button class="plain back" :title="t('会话列表','Inbox')" @click="emit('back')"><i class="ri-arrow-left-line"></i></button>
        <button class="identity" @click="plugin?(details=true,hideDetails=false):editContact()">
          <b>{{ item.name }}</b>
          <small><i class="ri-chat-3-line"></i> {{ t('网站客服','Web chat') }} · {{ statusName(item.status) }} {{ assignee?.name }}</small>
        </button>
        <template v-if="!plugin?.deleted">
        <button v-if="item.status==='unassigned' || item.status==='bot'" class="btn primary" :disabled="actionBusy" @click="action('claim')">{{ item.status==='bot'? t('人工接管','Take over') : t('接入','Pick up') }}</button>
        <button v-if="open && canManage" class="plain" :title="t('转接','Transfer')" @click="dialog='transfer';feedback=''">
          <i class="ri-user-shared-line"></i>
        </button>
        <button v-if="open && canManage" class="btn" :disabled="actionBusy" @click="action('close')">{{ t('结束','Close') }}</button>
        <button v-if="!open && canManage" class="btn primary" :disabled="actionBusy" @click="action('reopen')">{{ t('重新打开','Reopen') }}</button>
        </template>
        <button class="plain profile" :title="t('客户资料','Contact details')" @click="details=true;hideDetails=false"><i class="ri-contacts-book-line"></i></button>
        <button class="plain" :title="t('更多操作','More actions')" @click="dialog='more';feedback=''"><i class="ri-more-2-fill"></i></button>
      </div>
      <div ref="log" class="history" role="log" @scroll.passive="markViewed">
        <div v-for="m in history" :key="m.id" class="msg" :class="m.kind">
          <template v-if="m.kind==='activity'">{{ messageText(m) }} · {{ formatTime(m.created_at) }}</template>
          <template v-else>
            <span class="bubble"><b v-if="m.kind==='note'"><i class="ri-lock-line"></i> {{ t('内部备注','Internal note') }}</b>{{ m.body }}</span>
            <span class="info">{{ m.author }} · {{ formatTime(m.created_at) }}</span>
          </template>
        </div>
        <div v-if="loadFailure" class="error">{{ loadFailure }} <button class="btn" @click="fetchMessages()">{{ t('重试','Retry') }}</button></div>
      </div>
      <div v-if="!plugin?.deleted" class="compose" :class="{private:draft.kind==='note'}">
        <div class="modes">
          <button :class="{active:draft.kind==='outgoing'}" @click="chooseKind('outgoing')"><i class="ri-reply-line"></i> {{ t('回复','Reply') }}</button>
          <button :class="{active:draft.kind==='note'}" @click="chooseKind('note')"><i class="ri-lock-line"></i> {{ t('内部备注','Internal note') }}</button>
          <ToolsAssistant v-if="!plugin && draft.kind==='outgoing' && !preview" :item="item" :history="history" :draft="draft.outgoing" :locked="locked || draft.sending" @insert="draft.outgoing=$event;nextTick(() => editor?.focus())"/>
          <button class="shortcut" :disabled="draft.sending || locked" @click="showReplies"><i class="ri-bookmark-3-line"></i> {{ t('话术','Saved replies') }}</button>
        </div>
        <BotAssistant v-if="open && draft.kind==='outgoing' && !assignedElsewhere" :plugin="plugin" :item="item" :disabled="draft.sending"
                      @insert="insertReply" @change="emit('change')" />
        <textarea ref="editor" v-model="draft[draft.kind]" :disabled="draft.sending || locked" rows="3" maxlength="5000" :placeholder="placeholder" @keydown="keyboard"></textarea>
        <div class="sendrow">
          <small v-if="failure" class="error" role="alert">{{ failure }}</small>
          <small v-else-if="draft.kind==='note'">{{ t('客户不可见','Hidden from visitor') }}</small>
          <small v-else-if="item.status==='unassigned'">{{ t('回复即接入','Reply to pick up') }}</small>
          <button class="btn primary" :disabled="locked || draft.sending || !draft[draft.kind].trim()" @click="send">
            {{ draft.kind==='note'? t('添加备注','Add note') : t('发送','Send') }} <i class="ri-send-plane-fill"></i>
          </button>
        </div>
      </div>
    </div>

    <button v-if="details" ref="detailsMask" class="details-mask" :aria-label="t('关闭','Close')" @click="details=false"></button>
    <aside class="sidebar-info">
      <div class="side-header">
        <strong>{{ t('客户资料','Contact details') }}</strong>
        <button v-if="!plugin" class="plain" :title="t('编辑','Edit')" @click="editContact"><i class="ri-edit-line"></i></button>
        <button class="plain" :title="t('收起','Hide')" @click="details=false;hideDetails=true"><i class="ri-arrow-right-double-line"></i></button>
      </div>
      <div class="contact-initial">{{ Array.from(item.name)[0]?.toUpperCase() }}</div>
      <h3>{{ item.name }}</h3>
      <dl>
        <dt>{{ t('邮箱','Email') }}</dt><dd>{{ item.email || '—' }}</dd>
        <dt>{{ t('所属项目','Project') }}</dt><dd>{{ state.project.name }}</dd>
        <dt>{{ t('来源渠道','Channel') }}</dt><dd>{{ t('网站客服','Web chat') }}</dd>
        <dt>{{ t('客户标签','Contact tags') }}</dt>
        <dd><span v-for="tag in item.tags" :key="tag">{{ tag }}</span>{{ !item.tags?.length ? '—' : '' }}</dd>
        <dt>{{ t('备注','Notes') }}</dt><dd>{{ item.note || '—' }}</dd>
      </dl>
      <button v-if="!plugin" class="btn" @click="editContact">{{ t('编辑资料','Edit profile') }}</button>
      <ContactStage v-if="!plugin" :key="item.contact_id" :contact-id="item.contact_id" />
      <ContactFields v-if="!plugin" :key="item.contact_id" :contact-id="item.contact_id" />
    </aside>

    <ChatDialog v-if="dialog==='replies'" :title="t('插入话术','Insert saved reply')" @dismiss="dialog=''">
      <div class="actions">
        <input v-model="replySearch" class="field" type="search" :placeholder="t('搜索话术标题、分类或内容','Search title, category or text')">
        <p v-if="feedback" class="error" role="alert">{{ feedback }}</p>
        <p v-if="loadingReplies">{{ t('加载中','Loading') }}</p>
        <p v-else-if="!savedReplies.length && !feedback">{{ t('项目尚无公共话术','No replies have been saved yet.') }}</p>
        <p v-else-if="!replyOptions.length && !feedback">{{ t('没有匹配的话术','No matching replies') }}</p>
        <button v-for="row in replyOptions" :key="row.id" class="reply-choice" @click="insertReply(row)">
          <strong>{{ row.title }}</strong><small>{{ row.category }}</small><span>{{ row.body }}</span>
        </button>
        <button v-if="!draft.outgoing && !draft.note" class="btn" @click="go('/knowledge/library')">{{ t('打开话术库','Open library') }}</button>
      </div>
    </ChatDialog>
    <ChatDialog v-if="dialog==='more'" :title="t('会话操作','Chat actions')" @dismiss="dialog=''">
      <div class="actions">
        <button v-if="!plugin" class="btn" @click="editContact">{{ t('编辑客户资料','Edit contact') }}</button>
        <button v-if="!plugin" class="btn" :disabled="actionBusy" @click="action(item.muted?'unmute':'mute')">{{ item.muted ? t('关闭免打扰','Unmute') : t('免打扰','Mute') }}</button>
        <button v-if="!plugin && canManage" class="btn" :disabled="actionBusy" @click="action(item.archived?'unarchive':'archive')">{{ item.archived?t('移出归档','Unarchive'):t('归档','Archive') }}</button>
        <button class="btn" @click="emit('deselect')">{{ t('关闭聊天窗口','Dismiss window') }}</button>
      </div>
      <p v-if="feedback" class="error">{{ feedback }}</p>
    </ChatDialog>
    <ChatDialog v-if="dialog==='transfer'" :title="t('转接会话','Transfer chat')" @dismiss="dialog=''">
      <div class="actions">
        <button v-if="item.assignee_id" class="btn" :disabled="actionBusy" @click="action('unassign')">{{ t('退回未分配','Return to queue') }}</button>
        <button v-for="a in members" :key="a.id" class="btn" :disabled="actionBusy || a.id===item.assignee_id" @click="action('assign',a.id)">
          {{ a.name }} {{ a.id===state.user.id?t('（我）','(Me)'):'' }}
        </button>
      </div>
      <p v-if="feedback" class="error">{{ feedback }}</p>
    </ChatDialog>
    <ChatDialog v-if="dialog==='edit'" :title="t('编辑客户资料','Edit contact')" @dismiss="dialog=''">
      <form class="edit-contact" @submit.prevent="saveContact">
        <label>{{ t('姓名','Name') }}<input v-model.trim="contact.name" class="field" maxlength="100" required></label>
        <label>{{ t('邮箱','Email') }}<input v-model.trim="contact.email" class="field" type="email" maxlength="254"></label>
        <label>{{ t('客户标签（最多 20 个）','Contact tags (up to 20)') }}
          <input v-model="newTag" class="field" list="contact-tag-catalog" :placeholder="t('选择或输入标签，回车添加','Choose or enter a tag, then press Enter')" @keydown.enter.prevent="!$event.isComposing && addTag()">
          <datalist id="contact-tag-catalog"><option v-for="tag in catalog" :key="tag.id" :value="tag.name"/></datalist>
        </label>
        <div class="hrow" style="flex-wrap:wrap">
          <button type="button" class="btn" v-for="(tag,index) in contact.tags" :key="tag" @click="contact.tags.splice(index,1)">{{ tag }} ×</button>
          <button type="button" class="btn" :disabled="!newTag.trim()" @click="addTag">{{ t('添加标签','Add tag') }}</button>
        </div>
        <label>{{ t('备注','Notes') }}<textarea v-model="contact.note" rows="4" maxlength="2000"></textarea></label>
        <p v-if="feedback" class="error">{{ feedback }}</p>
        <button type="submit" class="btn primary" :disabled="actionBusy">{{ t('保存','Save') }}</button>
      </form>
    </ChatDialog>
  </section>
</template>
<style scoped>
.thread-room,.chat-center{display:flex;min-width:0;min-height:0;flex:1;gap:6px}
.thread-room{container-type:inline-size;position:relative}
.chat-center,.sidebar-info{background:#f8fafc;border-radius:14px;overflow:hidden}
.chat-center{flex-direction:column;gap:0}
.room-head,.side-header,.modes,.sendrow{display:flex;align-items:center;gap:6px}
.room-head{border-bottom:1px solid #e9edf4;background:#fff;padding:12px 14px;min-height:68px}
.plain,.identity,.modes button{border:none;background:none;padding:0;color:#475569;cursor:pointer;font:inherit}
.plain{padding:5px;display:inline-flex;align-items:center;justify-content:center;font-size:17px;border-radius:6px;flex:none}
.plain:hover,.modes button:hover{background:#f1f5f9;color:#2563eb}
.identity{flex:1;min-width:0;text-align:left}
.identity b,.identity small{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.identity b{color:#1e293b;font-size:15px}
.identity small,.sendrow small,.info,.activity{font-size:12px;color:#64748b}
.identity small{margin-top:4px}
.room-head .btn{white-space:nowrap}
.history{overflow:auto;min-height:0;flex:1;padding:18px;scrollbar-width:thin}
.msg{display:flex;flex-direction:column;align-items:flex-start;gap:5px;margin-bottom:18px}
.msg:last-child{margin:0}
.bubble,.info{max-width:83%;overflow-wrap:anywhere;white-space:pre-wrap}
.bubble{padding:10px 14px;line-height:1.65;border:1px solid #e5ebf4;background:#fff;border-radius:2px 12px 12px}
.msg.outgoing,.msg.note{align-items:flex-end}
.outgoing .bubble,.note .bubble{border-radius:12px 2px 12px 12px}
.outgoing .bubble{background:#2563eb;border-color:#2563eb;color:#fff}
.note .bubble,.compose.private{background:#fffbeb;border-color:#fde68a;color:#854d0e}
.note .bubble b{display:block;font-size:12px;margin-bottom:5px}
.activity{display:block;text-align:center;overflow-wrap:anywhere;color:#8493a6}
.compose{margin:0 13px 13px;border:1px solid #e0e7ef;border-radius:12px;background:#fff;padding:10px 12px;flex:none}
.compose:focus-within{border-color:#93baff}
.compose.private:focus-within{border-color:#eab308}
.modes button{padding:4px 8px;font-size:13px;border-radius:6px}
.modes .active{background:#eff6ff;color:#2563eb}
.modes{flex-wrap:wrap}
.modes .shortcut{margin-left:auto}
.reply-choice{background:white;border:1px solid #e2e8f0;color:#1e293b;text-align:left;border-radius:9px;cursor:pointer;font:inherit;padding:10px 12px;overflow-wrap:anywhere}
.reply-choice:hover{border-color:#93c5fd;background:#eff6ff}
.reply-choice small{color:#64748b;margin-left:8px}
.reply-choice span{display:block;line-height:1.6;color:#475569;white-space:pre-wrap;margin-top:6px}
.private .modes .active{background:#fef3c7;color:#92400e}
.compose textarea,.edit-contact textarea{width:100%;resize:none;padding:8px;outline:none;border:none;background:transparent;color:inherit;font:inherit;line-height:1.5}
.sendrow{justify-content:flex-end}
.sendrow small{margin-right:auto}
.private .sendrow .btn{background:#a16207;border-color:#a16207}
.actions,.edit-contact,.edit-contact label{display:grid;gap:9px}
.edit-contact{gap:14px}
.edit-contact textarea{border-radius:8px;background:white;border:1px solid #dce2ed}
.edit-contact textarea:focus{border-color:#60a5fa}
.sidebar-info{width:250px;padding:12px 16px 20px;background:white;overflow:auto;overflow-wrap:anywhere}
.side-header{padding-bottom:12px;border-bottom:1px solid #eef2f6}
.side-header strong{margin-right:auto}
.sidebar-info h3{text-align:center;font-size:16px;margin:8px 0 22px}
.contact-initial{display:grid;place-items:center;width:50px;height:50px;background:#dbeafe;color:#1d4ed8;border-radius:50%;font-size:19px;margin:20px auto 0}
.sidebar-info dt{color:#64748b;font-size:12px}
.sidebar-info dd{margin:5px 0 16px;font-size:13px;line-height:1.5;white-space:pre-wrap}
.sidebar-info dd span{display:inline-block;padding:3px 8px;font-size:12px;background:#eff6ff;color:#2563eb;border-radius:5px;margin:0 3px 4px 0}
.sidebar-info .btn{width:100%}
.error,.sendrow small.error{color:#b91c1c;font-size:13px}
.back,.profile,.details-mask,.hideDetails .sidebar-info{display:none}
.hideDetails .profile{display:inline-flex}
@container (max-width:735px){
  .sidebar-info{display:none}
  .profile{display:inline-flex}
  .showDetails .sidebar-info{display:block;position:absolute;right:0;top:0;height:100%;z-index:8;width:min(298px,94%)}
  .showDetails .details-mask{display:block;position:absolute;inset:0;border:none;border-radius:14px;background:#0f172a4d;z-index:7}
}
@container (max-width:435px){
  .room-head{padding:8px;gap:2px;flex-wrap:wrap}
  .room-head .btn{font-size:12px;padding:0 7px}
  .identity{min-width:60px}
  .compose{margin:0 7px 7px;padding:7px}
  .compose textarea{font-size:16px}
  .history{padding:12px}
  .plain{padding:4px}
}
@media(max-width:860px){
  .back{display:inline-flex}
}
@media(max-height:530px){
  .compose textarea{height:47px}
  .room-head{min-height:50px}
}
</style>
