<script setup>
import { ref, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { state, t, api } from './client.js'
import { clientID, isSendKey, chatError } from './chatCommon.js'

const props = defineProps({widgetKey: {type:String, required:true}})
const key = 'flowdesk.visitor.' + props.widgetKey
const endpoint = '/api/widget/' + encodeURIComponent(props.widgetKey)
const project = ref(null)
const messages = ref([])
const identity = ref('')
const name = ref('')
const email = ref('')
const draft = ref('')
const warning = ref('')
const loading = ref(true)
const sending = ref(false)
const resetPrompt = ref(false)
const evaluation = ref(null)
const stars = ref(0)
const feedback = ref('')
const ratingBusy = ref(false)
const history = ref()
const input = ref()
let currentRequest = null
let stopped = false
let epoch = 0
let sequence = 0
let polling
let reading = false

function visitorTime(iso) {
  return new Intl.DateTimeFormat(t('zh-CN','en-GB'), {
    timeZone:project.value?.timezone || 'UTC', month:'2-digit', day:'2-digit',
    hour:'2-digit',minute:'2-digit',hourCycle:'h23',
  }).format(new Date(iso))
}
function saveToken(token) {
  identity.value = token
  try {
    if (token) localStorage.setItem(key,token)
    else localStorage.removeItem(key)
  } catch { /* Third-party storage may be disabled. Keep this tab usable. */ }
}
function reset(next = '') {
  ++epoch
  ++sequence
  reading = false
  currentRequest = null
  messages.value = []
  warning.value = ''
  name.value = email.value = draft.value = ''
  sending.value = resetPrompt.value = false
  identity.value = next
  evaluation.value = null
  stars.value = 0
  feedback.value = ''
  ratingBusy.value = false
}
function logout() {
  reset()
  saveToken('')
}
function storageUpdate(e) {
  if (e.key === key || e.key === null) {
    reset(e.newValue || '')
    if (identity.value) receive(true)
  }
}
async function load() {
  loading.value = true
  warning.value = ''
  try {
    project.value = await api(endpoint)
    try { identity.value = localStorage.getItem(key) || '' } catch { /* Session-only mode. */ }
    if (identity.value) await receive(true)
  } catch (err) {
    warning.value = chatError(err)
  } finally { loading.value = false }
}
function authHeader() {
  return { Authorization: 'Bearer ' + identity.value }
}
async function checkRating(req) {
  try {
    const result = await api(endpoint + '/rating','GET',undefined,authHeader())
    if (stopped || req !== sequence || ratingBusy.value) return
    if (evaluation.value?.id !== result.id) {
      feedback.value = ''
      stars.value = 0
    }
    if (evaluation.value?.id === result.id && evaluation.value.rating) return
    evaluation.value = result
  } catch {
    if (req === sequence) evaluation.value = null
  }
}
async function rate() {
  if (!evaluation.value?.id || !stars.value || ratingBusy.value) return
  const current = epoch
  const id = evaluation.value.id
  const rating = stars.value
  ratingBusy.value = true
  try {
    await api(endpoint + '/rating','POST',{id,rating,feedback:feedback.value},authHeader())
    if (current === epoch && !stopped) evaluation.value = {id,rating}
  } catch {
    if (current === epoch && !stopped) warning.value = t('评分未保存，请刷新后核对','Could not submit rating. Check again after refreshing.')
  } finally {
    if (current === epoch) ratingBusy.value = false
  }
}
async function receive(force = false) {
  if (!identity.value || stopped || (reading && !force)) return
  const req = ++sequence
  reading = true
  try {
    const rows = await api(endpoint + '/messages','GET', undefined,authHeader())
    if (req !== sequence || stopped) return
    if (warning.value?.source === 'network') warning.value = ''
    const el = history.value
    const follow = !el || force || el.scrollHeight - el.clientHeight - el.scrollTop < 60
    messages.value = (rows || []).filter(m => ['incoming','outgoing'].includes(m.kind))
    if (messages.value.length) checkRating(req)
    await nextTick()
    if (follow && history.value) history.value.scrollTop = history.value.scrollHeight
  } catch (err) {
    if (req !== sequence || stopped) return
    if (err.status === 401 || err.status === 404) {
      logout()
      if (err.status === 404) project.value = null
    }
    warning.value = {source:'network',message:chatError(err)}
  } finally {
    if (req === sequence) reading = false
  }
}
async function submit() {
  const body = draft.value.trim()
  if (!project.value || !body || sending.value || stopped) return
  const start = epoch
  sending.value = true
  warning.value = ''
  try {
    if (!identity.value) {
      const session = await api(endpoint + '/session','POST',{ name:name.value.trim(),email:email.value.trim() })
      if (start !== epoch || stopped) return
      saveToken(session.token)
    }
    if (currentRequest?.body !== body) currentRequest = {client_id:clientID(),body}
    await api(endpoint + '/messages','POST',currentRequest, authHeader())
    if (start !== epoch || stopped) return
    currentRequest = null
    draft.value = ''
    await receive(true)
  } catch (err) {
    if (start !== epoch || stopped) return
    if (err.status === 401) {
      logout()
      draft.value = body
    }
    warning.value = chatError(err)
  } finally {
    if (start === epoch && !stopped) {
      sending.value = false
      nextTick(() => input.value?.focus())
    }
  }
}
function keyDown(event) {
  if (isSendKey(event)) {
    event.preventDefault()
    event.target.form.requestSubmit()
  }
}
function checkVisible() {
  if (!document.hidden) receive()
}
onMounted(() => {
  load()
  polling = setInterval(checkVisible, 2000)
  document.addEventListener('visibilitychange',checkVisible)
  window.addEventListener('storage',storageUpdate)
})
onBeforeUnmount(() => {
  stopped = true
  clearInterval(polling)
  document.removeEventListener('visibilitychange',checkVisible)
  window.removeEventListener('storage',storageUpdate)
})
</script>

<template>
  <section class="widget">
    <form class="panel" @submit.prevent="submit">
      <div class="heading">
        <i class="ri-customer-service-2-line"></i>
        <div><strong>{{ project?.name || 'FlowDesk' }}</strong><small>{{ t('网站客服','Customer support') }}</small></div>
        <button type="button" :title="t('English','简体中文')" @click="state.lang=t('en','zh')">{{ t('EN','中文') }}</button>
        <button v-if="identity" type="button" :disabled="sending" :title="t('切换访客','Switch visitor')" @click="resetPrompt=!resetPrompt">
          <i class="ri-logout-box-r-line"></i>
        </button>
      </div>
      <div v-if="resetPrompt" class="ask">
        <span>{{ t('清除此浏览器的访客身份后，将无法在这里查看之前的对话。','Removing your visitor session will hide the previous chat in this browser.') }}</span>
        <div><button type="button" class="btn" @click="resetPrompt=false">{{ t('取消','Cancel') }}</button>
        <button type="button" class="btn primary" :disabled="sending" @click="logout">{{ t('切换访客','Switch visitor') }}</button></div>
      </div>
      <div ref="history" class="messages" role="log">
        <div v-if="loading" class="opening">{{ t('加载中','Loading') }}</div>
        <div v-else-if="project && !messages.length" class="opening">
          <i class="ri-chat-smile-2-line"></i>
          <h2>{{ t('你好，有什么可以帮你？','Hi! How can we help?') }}</h2>
          <p>{{ t('在下方发送消息，开始咨询。','Send a message below to start a chat.') }}</p>
          <div v-if="!identity" class="profile-fields">
            <label>{{ t('姓名（选填）','Name (optional)') }}
              <input v-model="name" :disabled="sending" autocomplete="name" maxlength="100">
            </label>
            <label>{{ t('邮箱（选填）','Email (optional)') }}
              <input v-model="email" :disabled="sending" type="email" autocomplete="email" maxlength="254">
            </label>
          </div>
        </div>
        <div v-for="m in messages" :key="m.id" class="bubble-row" :class="{mine:m.kind==='incoming'}">
          <span class="bubble">{{ m.body }}</span>
          <small>{{ m.kind==='incoming' ? t('我','You') : m.author || t('客服','Support') }} · {{ visitorTime(m.created_at) }}</small>
        </div>
      </div>
      <div v-if="evaluation?.id" class="rating">
        <span v-if="evaluation.rating">{{ t('感谢评价','Thank you') }} · {{ evaluation.rating }} / 5</span>
        <template v-else>
          <span>{{t('本次接待已结束，欢迎评分','Chat ended. Rate your experience')}}</span>
          <div>
            <button v-for="n in 5" :key="n" type="button" :aria-label="n+' / 5'" :class="{gold:n<=stars}" :disabled="ratingBusy" @click="stars=n">★</button>
          </div>
          <div v-if="stars" class="hrow">
            <input v-model.trim="feedback" class="field grow" maxlength="1000" :placeholder="t('反馈（选填）','Feedback (optional)')" @keydown.enter.prevent="rate">
            <button type="button" class="btn primary" :disabled="ratingBusy" @click="rate">{{t('提交','Submit')}}</button>
          </div>
        </template>
      </div>
      <div v-if="warning" class="warning" role="alert">
        {{ warning.message || warning }}
        <button v-if="!project" type="button" class="btn" @click="load">{{ t('重试','Retry') }}</button>
      </div>
      <div v-if="project" class="write">
        <textarea v-model="draft" ref="input" :disabled="sending" rows="2" maxlength="5000" :placeholder="t('请输入消息','Type a message')" @keydown="keyDown"></textarea>
        <button type="submit" :aria-label="t('发送','Send')" :disabled="sending || !draft.trim()"><i class="ri-send-plane-fill"></i></button>
      </div>
      <div class="foot">FlowDesk</div>
    </form>
  </section>
</template>

<style scoped>
.rating{margin:8px 14px;text-align:center;font-size:13px;color:#52647e}
.rating button:not(.btn){font-size:23px;padding:4px;color:#97a5b5}
.rating button.gold{color:#df890e}
.widget{background:#eff5fd;display:grid;place-items:center;height:100dvh;width:100%;padding:16px;color:#1e293b;font-size:14px}
.panel{display:flex;flex-direction:column;border-radius:18px;overflow:hidden;width:min(100%,460px);min-height:0;height:min(740px,calc(100dvh - 32px));background:#fff;box-shadow:0 18px 64px #1d4ed81a}
.heading,.write{display:flex;align-items:center;gap:11px;flex-shrink:0}
.heading{background:#2563eb;color:white;padding:16px 18px}
.heading>i{display:grid;place-items:center;width:40px;height:40px;background:#ffffff21;border-radius:14px;font-size:24px}
.heading div{flex:1;min-width:0}
.heading strong{display:block;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:16px}
.heading small{opacity:.9;margin-top:2px;display:block}
.heading button,.write button{border:0;border-radius:10px;background:#ffffff26;color:#fff;font-size:13px;cursor:pointer;padding:7px;white-space:nowrap}
.heading button i{font-size:16px}
.ask{background:#fffbeb;color:#92400e;padding:12px 16px;line-height:1.6;font-size:13px}
.ask div{display:flex;gap:8px;margin-top:8px;justify-content:flex-end}
.messages{overflow-y:auto;min-height:0;flex:1;padding:18px;background:linear-gradient(#f4f8ff,#fff);scrollbar-width:thin}
.opening{text-align:center;padding:clamp(0px,6vh,40px) 0;color:#64748b}
.opening i{font-size:38px;color:#3b82f6}
.opening h2{font-size:18px;font-weight:600;color:#1e293b;margin:12px 0 6px}
.opening p{margin:0 0 24px;font-size:13px}
.profile-fields{display:grid;gap:12px;text-align:left;width:min(100%,290px);margin:auto;font-size:13px}
.profile-fields input{display:block;width:100%;margin-top:5px;height:38px;border:1px solid #dbe3ee;border-radius:8px;padding:4px 12px;background:#fff;color:#1e293b;font-size:16px}
.bubble-row{display:flex;flex-direction:column;align-items:flex-start;margin-bottom:14px;gap:5px}
.bubble-row.mine{align-items:flex-end}
.bubble-row small{color:#64748b;font-size:11px;overflow-wrap:anywhere}
.bubble{border-radius:4px 14px 14px;background:#e8eef7;line-height:1.6;white-space:pre-wrap;overflow-wrap:anywhere;max-width:87%;padding:10px 14px}
.mine .bubble{border-radius:14px 4px 14px 14px;color:#fff;background:#2563eb}
.warning{display:flex;align-items:center;justify-content:space-between;color:#b91c1c;font-size:13px;padding:8px 16px}
.write{border:1px solid #dbe3ee;color:#1e293b;border-radius:14px;padding:8px 10px 8px 14px;margin:0 14px}
.write:focus-within{border-color:#60a5fa}
.write textarea{outline:none;resize:none;width:100%;padding:0;color:inherit;font-size:16px;line-height:1.45;border:none;background:none;font-family:inherit}
.write button{background:#2563eb;padding:9px;font-size:19px}
.write button:disabled{background:#adc5f6;cursor:default}
.foot{text-align:center;font-size:11px;color:#64748b;padding:9px 0 max(9px,env(safe-area-inset-bottom))}
@media(max-width:540px),(max-height:590px){
  .widget{padding:0;display:block}
  .panel{height:100%;width:100%;border-radius:0;box-shadow:none}
}
</style>
