<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { projectApi, state, t, toast, formatTime } from './client.js'
import { botStatus } from './botStatus.js'

const accounts = ref([])
const selected = ref('')
const page = ref(0)
const data = ref(null)
const history = ref(null)
const busy = ref(false)
const loading = ref(false)
const error = ref('')
const mode = ref('suggest')
const staff = ref('')
const cap = ref('')
const count = ref(1)
const consent = ref(false)
const send = ref(false)
const account = computed(() => accounts.value.find(a => a.id === selected.value))
const config = computed(() => data.value?.settings)
const employee = computed(() => config.value?.employees.find(s => s.id === staff.value))
const used = computed(() => config.value ? config.value.spent + config.value.frozen : 0)
const ready = computed(() => data.value?.active && config.value?.quote && employee.value?.libraries.length &&
  (mode.value === 'suggest' || data.value.can_send))
const path = () => '/channel-bot/' + encodeURIComponent(selected.value)
const thread = id => path() + '/threads/' + encodeURIComponent(id)
const name = ch => ({line:'LINE', whatsapp:'WhatsApp', whatsapp_api:'WhatsApp API'})[ch]
function label(status) {
  return botStatus(status) || ({
    dispatching: t('正在提交渠道', 'Submitting'),
    delivery_failed: t('渠道未发送，生成已计费', 'Send failed, generation charged'),
    delivery_unknown: t('发送待核对，保留冻结', 'Send uncertain, credits held'),
  })[status]
}
function resetConsent() { consent.value = false; send.value = false }
watch([mode, staff, count, cap], resetConsent)
let request = 0
let alive = true
async function load(reset = false) {
  const n = ++request
  loading.value = true
  error.value = ''
  try {
    const list = await projectApi('/channel-bot')
    if (!alive || request !== n) return
    accounts.value = list.accounts
    if (!account.value) {
      selected.value = list.accounts[0]?.id || ''
      data.value = history.value = null
      page.value = 0
      reset = true
    }
    if (!selected.value) return
    const view = await projectApi(path() + '?offset=' + page.value * 30)
    if (!alive || request !== n) return
    const prior = config.value
    data.value = view
    const cfg = view.settings
    if (cfg && (reset || !prior || prior.version !== cfg.version || prior.quote !== cfg.quote ||
        JSON.stringify(prior.employees) !== JSON.stringify(cfg.employees))) {
      staff.value = cfg.employees.find(s => s.id === cfg.staff_id)?.id || cfg.employees[0]?.id || ''
      cap.value = cfg.cap || ''
      count.value = cfg.candidates
      mode.value = view.mode === 'auto' ? 'auto' : 'suggest'
      resetConsent()
    }
    if (history.value && view.active) await showHistory(history.value)
    else history.value = null
  } catch {
    if (alive && n === request) {
      data.value = history.value = null
      error.value = t('无法读取渠道，请刷新或检查账号权限。','Could not load channels. Refresh or check access.')
    }
  } finally {
    if (alive && n === request) loading.value = false
  }
}
function select() {
  data.value = history.value = null
  page.value = 0
  resetConsent()
  load(true)
}
function move(delta) { page.value += delta; history.value = null; load() }
async function change(endpoint, method, body) {
  if (busy.value || loading.value) return
  busy.value = true
  resetConsent()
  try {
    await projectApi(endpoint,method,body)
    if (alive) toast(t('已更新，仅处理后续新消息','Updated for new messages only'))
  } catch {
    if (alive) toast(t('未确认操作结果，请核对当前状态。','Change unconfirmed. Check the current status.'))
  } finally {
    if (alive) await load(true)
    busy.value = false
  }
}
function save(off) {
  if (!off && (!ready.value || !consent.value || (mode.value === 'auto' && !send.value))) return
  const body = {version:config.value.version, mode:off ? 'off' : mode.value}
  if (!off) Object.assign(body,{staff_id:staff.value,staff_version:employee.value.version,cap:cap.value,
    candidates:mode.value === 'auto' ? 1 : count.value,quote:config.value.quote,consent:consent.value,auto_send:mode.value === 'auto' && send.value})
  change(path(),'PUT',body)
}
function takeover(c) { change(thread(c.id),'POST',{paused:!c.paused,revision:c.revision}) }
let viewing = 0
async function showHistory(c) {
  const n = ++viewing
  const id = c.id || c.contact_id
  const key = selected.value
  try {
    const view = await projectApi(thread(id))
    if (alive && n === viewing && selected.value === key) history.value = {id,name:c.name,...view}
  } catch {
    if (n === viewing) {
      history.value = null
      toast(t('会话不可用，请刷新','Thread unavailable. Refresh to check access.'))
    }
  }
}
async function copy(text) {
  try {
    await navigator.clipboard.writeText(text)
    toast(t('候选已复制，尚未发送','Draft copied. Nothing sent.'))
  } catch { toast(t('请选中候选文字复制','Select the draft text to copy it.')) }
}
watch(() => state.project?.id, () => { accounts.value = []; selected.value = ''; select() })
watch(() => state.version, () => { if (!busy.value && !loading.value) load() })
onBeforeUnmount(() => { alive = false })
load(true)
</script>

<template>
  <section class="channels card">
    <header class="row">
      <div><h2>WhatsApp · LINE</h2>
        <p>{{ t('每个账号单独授权。默认关闭，首次设置仅生成候选。','Separate grants per account. Off by default. Setup starts with private drafts.') }}</p>
      </div>
      <button class="btn" :disabled="busy || loading" @click="load()"><i class="ri-refresh-line"></i>{{ t('刷新','Refresh') }}</button>
    </header>
    <p v-if="error" role="alert" class="warning">{{ error }}</p>
    <p v-else-if="!accounts.length">{{ loading ? t('正在读取…','Loading…') : t('暂无可用账号。仅支持已授权的服务商或客户自有账号。','No accessible accounts. Only authorized providers or customer-owned accounts are supported.') }}</p>
    <div v-if="accounts.length" class="row">
      <label>{{ t('渠道账号','Channel account') }}
        <select class="field" v-model="selected" @change="select" :disabled="busy || loading">
          <option v-for="a in accounts" :value="a.id" :key="a.id">{{ name(a.channel) }} · {{ a.name }} · {{ a.id.slice(-6) }}</option>
        </select>
      </label>
      <b v-if="data" class="badge">{{ !data.active ? t('连接不可用','Disconnected') : data.mode==='off' ? t('已关闭','Off') : !data.effective ? t('授权已失效','Grant inactive') : data.mode==='auto' ? t('自动回复','Auto-reply') : t('仅候选','Drafts only') }}</b>
    </div>
    <template v-if="data">
      <form v-if="config" class="settings" @submit.prevent="save(false)">
        <div class="row">
          <h3>{{ t('账号累计预算','Cumulative account budget') }}</h3>
          <button v-if="data.mode!=='off'" type="button" class="btn stop" :disabled="busy || loading" @click="save(true)">{{ t('关闭此账号机器人','Disable for this account') }}</button>
        </div>
        <p>{{ t('已用','Spent') }} {{ config.spent }} · {{ t('冻结','Held') }} {{ config.frozen }} · {{ t('上限','Cap') }} {{ config.cap || '—' }} · {{ t('项目余额','Project balance') }} {{ config.balance }}</p>
        <div class="fields">
          <label>{{ t('AI 员工','AI employee') }}
            <select class="field" v-model="staff" required>
              <option value="" disabled>{{ t('请先启用员工','Enable an employee first') }}</option>
              <option v-for="s in config.employees" :key="s.id" :value="s.id">{{ s.name }} · {{ s.language }}</option>
            </select>
          </label>
          <label>{{ t('处理方式','Reply mode') }}
            <select class="field" v-model="mode">
              <option value="suggest">{{ t('仅生成候选','Private drafts') }}</option>
              <option value="auto" :disabled="!data.can_send">{{ t('直接自动回复','Automatic replies') }}</option>
            </select>
          </label>
          <label>{{ t('累计积分上限','Credit cap') }}
            <input class="field" type="number" v-model.number="cap" :min="Math.max(used,1)" max="9007199254740991" step="1" required>
          </label>
          <label v-if="mode==='suggest'">{{ t('候选条数','Drafts per call') }}
            <select class="field" v-model.number="count"><option v-for="n in 3" :key="n" :value="n">{{ n }}</option></select>
          </label>
        </div>
        <p>{{ t('授权知识库','Allowed libraries') }} · {{ employee?.libraries.join(' / ') || t('请先设置员工知识库','Choose employee libraries first') }}</p>
        <p v-if="employee?.handoff">{{ t('转人工条件','Handoff rules') }} · {{ employee.handoff }}</p>
        <p v-if="config.quote">{{ config.provider }} · {{ config.model }} · {{ config.rate }} · <strong>{{ config.price }} {{ t('积分 / 次','credits per call') }}</strong></p>
        <p v-else class="warning">{{ t('需启用平台模型并设置机器人费率。','Enable a platform model with bot pricing.') }}</p>
        <p v-if="!data.can_send" class="warning">{{ t('该账号缺少可用的发送服务，自动回复不可用。','No sending provider is available for this account. Automatic replies are disabled.') }}</p>
        <p>{{ t('仅向模型提交授权后最新来信、员工指令与匹配知识，可能含个人信息。完成生成即计费，人工中断也计费。结果不明时冻结积分，不重试。停用和重新授权均不重置额度。','The model receives the latest new message, employee instructions and matching knowledge. These may contain personal data. Completed generations cost credits even after takeover. Uncertain calls retain holds without retries. Usage carries over across grants.') }}</p>
        <label class="check"><input type="checkbox" v-model="consent" required :disabled="!ready">{{ t('我授权此账号按上述范围、费率与预算生成回复。','I authorize generation for this account with this scope, rate and budget.') }}</label>
        <label v-if="mode==='auto'" class="check"><input type="checkbox" v-model="send" required :disabled="!ready">{{ t('我另行授权此账号自动发送回复，无需逐条审核。','I also authorize this account to send replies without individual review.') }}</label>
        <button class="btn primary" :disabled="!ready || busy || loading || !consent || (mode==='auto' && !send)">{{ mode==='auto' ? t('授权并开启自动回复','Authorize automatic replies') : t('授权并仅生成候选','Authorize drafts only') }}</button>
      </form>

      <div class="review">
        <section>
          <h3>{{ t('回复审核','Reply review') }}</h3>
          <p v-if="!data.jobs.length">{{ t('暂无处理记录','No turns on this page') }}</p>
          <article v-for="j in data.jobs" :key="j.seq">
            <div class="row">
              <button class="link" :disabled="!data.active" @click="showHistory(j)">{{ j.name }} · {{ formatTime(j.updated_at) }}</button>
              <small>{{ j.status==='candidate' && !j.replies.length ? t('候选已失效','Draft expired') : label(j.status) }} · {{ j.credits }} {{ t('积分','credits') }}</small>
            </div>
            <p class="message">{{ j.body }}</p>
            <div class="draft" v-for="reply in j.replies" :key="reply">
              <span class="message">{{ reply }}</span>
              <button class="link" @click="copy(reply)">{{ t('复制候选','Copy draft') }}</button>
            </div>
          </article>
        </section>
        <aside>
          <h3>{{ t('人工接管','Agent takeover') }}</h3>
          <p>{{ t('人工回复会持续暂停此会话。恢复后只处理新消息。','An agent reply pauses the thread. Resuming applies to new messages only.') }}</p>
          <details v-if="history" open class="history">
            <summary>{{ history.name }} · {{ t('最近 100 条','Latest 100 messages') }}</summary>
            <button class="link" :disabled="busy || loading" @click="takeover(history)">{{ history.paused ? t('恢复机器人','Resume bot') : t('立即接管','Take over') }}</button>
            <article v-for="msg in history.messages" :key="msg.id">
              <small>{{ msg.direction==='in' ? history.name : msg.bot ? 'AI' : t('客服','Agent') }} · {{ formatTime(msg.created_at) }}</small>
              <p class="message">{{ msg.body }}</p>
            </article>
          </details>
          <p v-if="!data.threads.length">{{ t('本页暂无会话','No threads on this page') }}</p>
          <article class="row" v-for="c in data.threads" :key="c.id">
            <button class="link" :disabled="!data.active" @click="showHistory(c)">{{ c.name }}</button>
            <button class="btn" :disabled="!data.active || busy || loading" @click="takeover(c)">{{ c.paused ? t('恢复机器人','Resume bot') : t('人工接管','Take over') }}</button>
          </article>
        </aside>
      </div>
      <nav class="row">
        <button class="btn" @click="move(-1)" :disabled="!page || busy || loading">{{ t('上一页','Previous') }}</button>
        <span>{{ page+1 }}</span>
        <button class="btn" @click="move(1)" :disabled="busy || loading || (data.jobs.length<30 && data.threads.length<30)">{{ t('下一页','Next') }}</button>
      </nav>
    </template>
  </section>
</template>

<style scoped>
.channels,.settings,.fields,.review,.draft,label{display:grid;gap:12px;grid-template-columns:minmax(0,1fr);align-content:start}
.channels{max-width:1190px;margin:20px auto;container-type:inline-size;overflow-wrap:anywhere;font-size:14px;color:#22324a}
.row,.check,.draft{display:flex;gap:10px;align-items:center;flex-wrap:wrap}
.row,.draft{justify-content:space-between}
label{min-width:0;max-width:100%;gap:5px}
.check{flex-wrap:nowrap;align-items:flex-start}
input[type=checkbox]{flex:none;margin:3px 4px 0 0;accent-color:#2563eb}
.field{width:100%;min-width:0}
h2,h3,p{margin:0}h2{font-size:20px}h3{font-size:16px}
small,p,label{font-size:13px;line-height:1.6;color:#52627a}
.badge,.settings,.history,.draft,.warning{background:#f4f7fc;border-radius:10px;padding:12px}
.badge,.link,summary{color:#185ac8;font-size:13px;cursor:pointer;text-align:left}
.warning{color:#824900;background:#fff7e8}.stop{color:#b33838}
.settings button{justify-self:start}
.review h3,.history summary{margin-bottom:10px}
.history{max-height:360px;overflow:auto;margin-top:12px}
article{border-top:1px solid #e5ebf4;padding:12px 0;margin-top:8px}
.message{white-space:pre-wrap;max-height:150px;overflow:auto;line-height:1.65;margin:6px 0}
.draft{margin-top:6px}.draft .message{flex:1 1 200px}
@container (min-width:540px){.fields{grid-template-columns:repeat(2,minmax(0,1fr))}}
@container (min-width:800px){.fields{grid-template-columns:repeat(4,minmax(0,1fr))}.review{grid-template-columns:minmax(0,1.6fr) minmax(0,1fr);gap:22px}}
@container (max-width:540px){.field{font-size:16px}.btn{max-width:100%;white-space:normal;height:auto;min-height:36px}}
</style>
