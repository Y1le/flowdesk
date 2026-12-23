<script setup>
import { ref, computed, watch, onMounted, onBeforeUnmount } from 'vue'
import { state, t, projectApi, toast } from './client.js'
import { chatError } from './chatCommon.js'
import ChatList from './ChatList.vue'
import ChatThread from './ChatThread.vue'
import ChatDialog from './ChatDialog.vue'

const conversations = ref([])
const members = ref([])
const selectedID = ref('')
const active = computed(() => conversations.value.find(c => c.id === selectedID.value))
const drafts = new Map()
const error = ref('')
const loaded = ref(false)
const list = ref()
const drawer = ref(!state.selected)
const dialog = ref('')
const copied = ref(false)
const projectID = state.project.id
const widgetLink = computed(() => location.origin + '/widget/' + encodeURIComponent(state.project.widget_key) + '?lang=' + state.lang)
const scopeIsActive = () => !disposed && state.project?.id === projectID
let disposed = false
let interval
let fetchNo = 0
const eligible=ref([])
const targets=computed(()=>members.value.filter(member=>eligible.value.includes(member.id)))

async function refresh(manual = false) {
  if (!scopeIsActive()) return
  const n = ++fetchNo
  try {
    const [rows, staff, ids] = await Promise.all([
      projectApi('/conversations'),
      projectApi('/members'),projectApi('/binding-targets'),
    ])
    if (!scopeIsActive() || n !== fetchNo) return
    conversations.value = rows || []
    if (staff) {
      members.value = staff
      eligible.value=ids
    }
    loaded.value = true
    error.value = ''
    if (state.selected) consumeSelection()
    if (selectedID.value && !active.value) selectedID.value = ''
    if (manual) toast(t('会话已刷新', 'Inbox refreshed'))
  } catch (err) {
    if (n === fetchNo && scopeIsActive()) {
      error.value = chatError(err)
      if ([401,403,404].includes(err.status)) {
        conversations.value = []
        selectedID.value = ''
        drafts.clear()
      }
    }
  }
}

function select(item) {
  selectedID.value = item.id
  drawer.value = false
}
function consumeSelection() {
  if (!state.selected || !loaded.value) return
  const item = conversations.value.find(c => c.id === state.selected)
  state.selected = ''
  if (item) {
    select(item)
    list.value?.locate(item)
  } else {
    toast(t('找不到该会话', 'Conversation not found'))
  }
}

async function copyLink(event) {
  const field = event.currentTarget.parentElement.querySelector('input')
  try {
    await navigator.clipboard.writeText(widgetLink.value)
    copied.value = true
  } catch {
    field.select()
  }
}

watch(() => state.version, () => refresh())
watch(() => state.selected, id => {
  if (id) refresh()
})
onMounted(() => {
  refresh()
  interval = setInterval(() => { if (!document.hidden) refresh() }, 12000)
})
onBeforeUnmount(() => {
  disposed = true
  clearInterval(interval)
})
</script>

<template>
  <section class="chat-room" :class="{drawer}">
    <button v-if="drawer" class="drawer-mask" :aria-label="t('收起会话列表','Hide inbox')" @click="drawer=false"></button>
    <ChatList ref="list" :conversations="conversations" :selected="selectedID" :members="members"
              :loaded="loaded" :error="error" @select="select" @refresh="refresh(true)"
              @test="dialog='test'; copied=false" />
    <ChatThread v-if="active" :key="active.id" :item="active" :members="targets" :drafts="drafts"
                :drawer="drawer" :preview="!!dialog"
                @change="refresh()" @back="drawer=true" @deselect="selectedID=''" />
    <div v-else class="welcome">
      <button class="btn mobile-entry" @click="drawer=true"><i class="ri-list-check"></i>{{ t('会话列表','Inbox') }}</button>
      <div class="welcome-content">
        <i class="ri-chat-3-line large"></i>
        <h2>{{ t('在这里开始沟通','Start a conversation') }}</h2>
        <p>{{ t('选择联系人查看历史会话或发起回聊，也可以先测试收发消息。','Choose a contact to review or resume a chat, or try sending a test message.') }}</p>
        <div class="choices">
          <button class="btn primary" @click="drawer=true; list.openContacts()">{{ t('选择联系人','Select contact') }}</button>
          <button class="btn" @click="dialog='test'; copied=false">{{ t('测试收发消息','Test chat') }}</button>
        </div>
      </div>
    </div>
    <ChatDialog v-if="dialog==='test'" :title="t('测试收发消息','Test chat')" @dismiss="dialog=''">
      <p class="hint">{{ t('打开访客窗口并发送一条消息，然后回到「未分配」接入会话。','Send a message from the visitor window. Return to Unassigned to pick it up.') }}</p>
      <div class="choices link">
        <input readonly class="field" :value="widgetLink" :aria-label="t('测试链接','Test link')" @click="$event.target.select()"/>
        <button class="btn" @click="copyLink">{{ copied ? t('已复制','Copied') : t('复制链接','Copy link') }}</button>
      </div>
      <div class="choices actions">
        <button class="btn" @click="dialog='preview'">{{ t('在此预览','Preview here') }}</button>
        <a class="btn primary" :href="widgetLink" target="_blank" rel="noopener" @click="dialog=''">
          {{ t('打开客户端','Open visitor window') }}<i class="ri-external-link-line"></i>
        </a>
      </div>
    </ChatDialog>
    <ChatDialog v-if="dialog==='preview'" :title="t('访客窗口','Visitor window')" @dismiss="dialog=''">
      <iframe :src="widgetLink" :title="t('访客窗口','Visitor window')"></iframe>
    </ChatDialog>
  </section>
</template>

<style scoped>
.chat-room{display:flex;gap:6px;min-width:0;width:100%;height:100%;color:#1e293b;font-size:14px;container-type:inline-size}
.welcome{flex:1;min-width:0;display:grid;place-items:center;border-radius:14px;background:#f8fafc;position:relative;overflow:auto}
.welcome-content{max-width:360px;text-align:center;padding-bottom:54px;width:calc(100% - 26px)}
.large{font-size:48px;color:#d9dde3;line-height:48px}
.welcome-content h2{font-size:18px;font-weight:500;line-height:30px;margin:23px 0 10px}
.welcome-content p,.hint{font-size:13px;color:#64748b;line-height:1.8;margin:0 0 20px}
.choices{display:flex;gap:12px;justify-content:center;flex-wrap:wrap}
.choices .btn{padding:0 15px;text-decoration:none;font-weight:500;white-space:nowrap;display:inline-flex;gap:5px;align-items:center}
.link{flex-wrap:nowrap;align-items:center;gap:8px}
.link input{flex:1;min-width:0}
.actions{margin-top:18px;justify-content:flex-end}
iframe{width:100%;height:min(62dvh,570px);display:block;border:1px solid #e2e8f0;border-radius:12px}
.mobile-entry,.drawer-mask{display:none}
@media(max-width:860px){
  .mobile-entry{display:flex;position:absolute;top:12px;left:12px;gap:6px}
  .drawer-mask{position:fixed;inset:0;z-index:35;background:#0f172a60;display:block;border:0}
  .chat-room:not(.drawer) :deep(.chat-list){display:none}
  .welcome-content{padding:60px 0 32px}
}
</style>
