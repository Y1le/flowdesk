<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { t, state, projectApi, toast, go, formatTime } from './client.js'
import { botStatus } from './botStatus.js'

const props = defineProps({ pluginId: {type: String, default: 'default'}, plugin: Object })
const additional = props.pluginId !== 'default'
const path = additional ? '/site-plugins/' + props.pluginId + '/bot' : '/bot'
const config = ref(null)
const staff = ref('')
const mode = ref('manual')
const count = ref(1)
const cap = ref('')
const consent = ref(false)
const send = ref(false)
const saving = ref(false)
const loading = ref(false)
const error = ref('')
const question = ref('')
const preview = ref(null)
const previewing = ref(false)
const employee = computed(() => config.value?.employees.find(e => e.id === staff.value))
const used = computed(() => config.value.spent + config.value.frozen)
const enabled = computed(() => config.value.mode !== 'off')
const choices = computed(() => [
  ['manual', t('手动生成候选', 'Draft on request'), t('客服点击生成，编辑后发送。', 'An agent requests, edits and sends a draft.')],
  ['suggest', t('自动生成候选', 'Draft on arrival'), t('新来信自动生成，仅客服可见。', 'New messages get private drafts for agents.')],
  ['auto', t('自动回复访客', 'Auto-reply to visitors'), t('仅在无人接待时直接发送。', 'Send directly only when no agent is assigned.')],
])
const label = key => choices.value.find(x => x[0] === key)?.[1] || t('已关闭', 'Off')
const ready = computed(() => config.value?.widget && config.value.quote && employee.value?.libraries.length)
let alive = true
let request = 0
let check = 0
let active = false
function resetConsent() {
  consent.value = false
  send.value = false
}
watch([mode, staff, count, cap], resetConsent)
watch([staff, question], () => {
  check++
  preview.value = null
  previewing.value = false
})
async function load(reset = false) {
  if (!alive || (saving.value && !reset)) return
  const n = ++request
  if (reset) loading.value = true
  try {
    const value = await projectApi(path)
    if (!alive || n !== request) return
    const prior = config.value
    config.value = value
    if (reset || !prior || value.version !== prior.version) {
      mode.value = value.mode === 'off' ? 'manual' : value.mode
      staff.value = value.employees.find(e => e.id === value.staff_id)?.id || value.employees[0]?.id || ''
      cap.value = value.cap || ''
      count.value = value.candidates
      resetConsent()
      error.value = ''
    } else if (prior.quote !== value.quote || JSON.stringify(value.employees) !== JSON.stringify(prior.employees)) {
      resetConsent()
      preview.value = null
    }
  } catch (e) {
    if (alive && n === request) {
      if ([401, 403, 404].includes(e.status)) config.value = null
      error.value = t('无法读取机器人配置，请刷新。', 'Could not load settings. Refresh to retry.')
    }
  } finally {
    if (alive && n === request) loading.value = false
  }
}
async function save(off) {
  if (saving.value || loading.value || (!off && (!ready.value || !consent.value || (mode.value === 'auto' && !send.value)))) return
  saving.value = true
  request++
  error.value = ''
  const body = {version: config.value.version, mode: off ? 'off' : mode.value}
  if (!off) Object.assign(body, {
    staff_id: staff.value, staff_version: employee.value.version, candidates: mode.value === 'auto' ? 1 : count.value,
    cap: cap.value, quote: config.value.quote, consent: consent.value, auto_send: mode.value === 'auto' && send.value,
  })
  try {
    await projectApi(path, 'PUT', body)
    if (!alive) return
    toast(off ? t('网站机器人已关闭', 'Website bot disabled') : t('已保存，仅处理新来信', 'Saved for new messages only'))
    await load(true)
  } catch (e) {
    if (!alive) return
    resetConsent()
    await load(true)
    error.value = e.status === 409 ? t('配置已变更，请刷新并重新确认。', 'Settings changed. Refresh and confirm again.')
      : t('未能确认保存结果，请刷新核对设置与积分上限。', 'Save unconfirmed. Refresh and check the settings and cap.')
  } finally {
    saving.value = false
  }
}
async function testQuestion() {
  const n = ++check
  previewing.value = true
  preview.value = null
  try {
    const data = await projectApi('/bot/preview', 'POST', {staff_id: staff.value, question: question.value})
    if (alive && n === check) preview.value = data
  } catch {
    if (alive && n === check) toast(t('预览失败，请检查员工和问题。', 'Preview failed. Check the employee and question.'))
  } finally {
    if (alive && n === check) previewing.value = false
  }
}
function openChat(id) {
  state.pluginFocus = additional ? { id: props.pluginId, project: state.project.id, thread: id } : null
  state.selected = additional ? '' : id
  go('/chat')
}
watch(() => state.version, () => { if (!loading.value && active) load() })
onBeforeUnmount(() => { alive = false })
load(true).then(() => { active = true })
</script>

<template>
  <section class="bot">
    <header class="bar">
      <div class="identity">
        <i class="ri-robot-2-line"></i>
        <div>
          <h2>{{ t('网站机器人', 'Website bot') }}</h2>
          <span v-if="config" class="muted">{{ plugin?.name || state.project.name }} · {{ enabled && !config.effective ? t('授权失效', 'Grant inactive') : label(config.mode) }}</span>
        </div>
      </div>
      <div class="actions">
        <button class="btn" :disabled="loading || saving" @click="load(true)"><i class="ri-refresh-line"></i>{{ t('刷新', 'Refresh') }}</button>
        <button class="btn stop" v-if="config && enabled" :disabled="loading || saving" @click="save(true)">{{ t('关闭机器人', 'Disable bot') }}</button>
      </div>
    </header>
    <p v-if="error" class="warning" role="alert">{{ error }}</p>
    <p v-if="!config && loading">{{ t('读取中…', 'Loading…') }}</p>
    <template v-if="config">
      <div class="stats">
        <div v-for="([title, value],i) in [[t('项目可用积分','Project balance'),config.balance],[t('机器人累计已用','Bot spend'),config.spent],[t('冻结中','On hold'),config.frozen],[t('机器人累计上限','Bot cap'),config.cap || '—']]" :key="i">
          <span>{{ title }}</span><b>{{ value }}</b>
        </div>
      </div>
      <div class="layout">
        <form class="card" @submit.prevent="save(false)">
          <div class="bar">
            <h3>{{ t('接待方式', 'Reply settings') }}</h3>
            <button type="button" class="link" @click="go('/ai-agent/employee')">{{ t('管理员工和模型', 'Manage employees and models') }} <i class="ri-arrow-right-up-line"></i></button>
          </div>
          <label class="field-label">{{ t('AI 员工', 'AI employee') }}
            <select class="field" v-model="staff" :disabled="!config.employees.length" required>
              <option value="" disabled>{{ t('先启用一位 AI 员工', 'Enable an AI employee first') }}</option>
              <option v-for="item in config.employees" :value="item.id" :key="item.id">{{ item.name }} · {{ item.language }}</option>
            </select>
          </label>
          <div v-if="employee" class="sources">
            <p>{{ t('授权知识库', 'Allowed libraries') }} · {{ employee.libraries.join(' / ') || t('未选择，请编辑员工', 'None. Edit the employee.') }}</p>
            <p v-if="employee.handoff">{{ t('转人工条件', 'Handoff rules') }} · {{ employee.handoff }}</p>
          </div>
          <div class="modes">
            <label v-for="[value, title, hint] in choices" :key="value" class="mode" :class="{selected:mode===value}">
              <input type="radio" name="mode" v-model="mode" :value="value">
              <span><b>{{ title }}</b><small>{{ hint }}</small></span>
            </label>
          </div>
          <div class="limits">
            <label v-if="mode!=='auto'" class="field-label">{{ t('每次候选条数', 'Drafts per call') }}
              <select class="field" v-model.number="count"><option v-for="n in 3" :key="n" :value="n">{{ n }}</option></select>
            </label>
            <label class="field-label">{{ t('独立累计上限（积分）', 'Cumulative bot cap in credits') }}
              <input class="field" type="number" v-model.number="cap" required :min="Math.max(1,used)" max="9007199254740991" step="1" :placeholder="t('输入积分上限', 'Enter cap')">
            </label>
          </div>
          <p>{{ t('停用、换模型或重新授权均不重置累计用量。上限包含已用与冻结积分。', 'The cap includes spent and held credits. Usage carries over when disabled, reauthorized or switched to another model.') }}</p>
          <div class="quote">
            <b>{{ config.provider || t('未配置模型','No model selected') }} · {{ config.model || '—' }}</b>
            <small>{{ config.host || '—' }} · {{ config.rate || '—' }}</small>
            <strong>{{ config.price || '—' }} {{ t('积分 / 次', 'credits per call') }}</strong>
          </div>
          <div class="warning" v-if="!config.widget">
            {{ t('网站客服尚未开启。', 'Website chat is disabled.') }}
            <button v-if="additional" type="button" class="link" @click="go('/channels/plugin')">{{ t('管理插件', 'Manage plugins') }}</button>
            <button v-else type="button" class="link" @click="go('/settings/team/system')">{{ t('项目设置', 'Project settings') }}</button>
          </div>
          <p v-if="!config.quote" class="warning">{{ t('需启用平台积分模型并配置机器人费率。自带密钥不支持独立积分上限。', 'Select a platform model and configure bot pricing. Personal keys cannot enforce this credit cap.') }}</p>
          <p v-else-if="Number(cap)-used < config.price || config.balance < config.price" class="warning">{{ t('可用余额或剩余预算不足一次调用。', 'The balance or remaining cap cannot cover one call.') }}</p>
          <p>{{ t('仅发送授权后的最新一条来信、员工指令与匹配的知识片段，可能含个人信息。模型完成后即使答复被人工打断或格式无效，仍会计费。结果不明时保留冻结，不自动重试。', 'The model receives only the latest new message, employee instructions and matched excerpts. These may contain personal data. Completed calls cost credits even if interrupted or invalid. Uncertain calls stay on hold and are never retried automatically.') }}</p>
          <label class="consent"><input type="checkbox" v-model="consent" required :disabled="!ready">{{ t('我授权所选插件按以上范围、模型、费率和预算生成回复。', 'I authorize generation for the selected plugin with this scope, model, rate and budget.') }}</label>
          <label class="consent" v-if="mode==='auto'"><input type="checkbox" v-model="send" required :disabled="!ready">{{ t('我另行授权机器人直接向网站访客发送回复，无需逐条审核。', 'I also authorize the bot to send directly to website visitors without individual review.') }}</label>
          <button class="btn primary" :disabled="loading || saving || !ready || !consent || (mode==='auto' && !send)">
            {{ mode==='auto' ? t('授权并开启自动回复', 'Authorize auto-replies') : t('保存并仅生成候选', 'Enable drafts only') }}
          </button>
        </form>

        <aside>
          <form class="card" @submit.prevent="testQuestion">
            <div class="bar"><h3>{{ t('知识命中预览', 'Knowledge preview') }}</h3><span class="tag">{{ t('免费', 'Free') }}</span></div>
            <p>{{ t('仅查询员工获准使用的知识，不调用模型，不发消息。', 'Search allowed sources without calling a model or sending a message.') }}</p>
            <textarea class="field" rows="3" maxlength="5000" v-model="question" :placeholder="t('输入访客可能会问的问题','Enter a sample visitor question')" :aria-label="t('测试问题','Sample question')"></textarea>
            <div class="bar">
              <button type="button" class="link" @click="go('/ai-agent/knowledge')">{{ t('管理知识库', 'Manage knowledge') }}</button>
              <button class="btn" :disabled="!employee || !question.trim() || previewing">{{ t('预览', 'Preview') }}</button>
            </div>
            <div v-if="preview" aria-live="polite">
              <strong>{{ preview.handoff ? t('本轮转人工', 'Agent needed') : t('已匹配，模型仍可转人工', 'Match found. The model can still hand off.') }}</strong>
              <details v-for="ref in preview.sources" :key="ref.id">
                <summary>{{ ref.library }} · {{ ref.title }} · v{{ ref.version }}</summary><p>{{ ref.excerpt }}</p>
              </details>
            </div>
          </form>
          <div class="card tips">
            <h3>{{ t('人工接管', 'Agent takeover') }}</h3>
            <p>{{ t('分配给客服或已有规则回复时，不再自动发信。未匹配知识、访客要求人工或模型建议转接时，本轮交给人工。', 'Assignments and rule replies take priority. Requests for an agent, missing evidence and model handoffs leave the turn to an agent.') }}</p>
            <p>{{ t('人工接管或公开回复后，机器人持续停发。恢复时请在会话中点击“恢复机器人”，并退回未分配。', 'Taking over or replying pauses automatic replies. To restart, resume the bot in the chat and return it to the unassigned queue.') }}</p>
            <p v-if="additional">{{ t('访客要求人工或模型建议转接后，此插件在该会话中暂停，直至客服恢复。','When a visitor or the model requests a handoff, this bot stays paused in the chat until an agent resumes it.') }}</p>
            <button class="link" @click="openChat('')">{{ t('查看会话', 'Open inbox') }} <i class="ri-arrow-right-line"></i></button>
          </div>
        </aside>
      </div>

      <section class="card log">
        <h3>{{ t('最近 30 条处理记录', 'Last 30 turns') }}</h3>
        <p v-if="!config.jobs.length">{{ t('暂无记录。启用后仅处理新来信。','No records. Only new messages qualify after activation.') }}</p>
        <div class="job" v-for="job in config.jobs" :key="job.seq">
          <div><button class="link" @click="openChat(job.conversation_id)">#{{ job.seq }} · {{ formatTime(job.updated_at) }}</button>
            <small>{{ label(job.mode) }} · {{ job.provider }} / {{ job.model }} · {{ job.rate }}</small>
            <details v-if="job.sources.length"><summary>{{ t('知识依据','Sources') }} · {{ job.sources.length }}</summary>
              <small v-for="src in job.sources" :key="src.id">{{ src.id }} · v{{ src.version }}</small>
            </details>
          </div>
          <span>{{ botStatus(job.status) }}</span>
          <b>{{ job.credits }} {{ ['unknown','running'].includes(job.status) ? t('积分冻结', 'credits held') : t('积分', 'credits') }}</b>
        </div>
      </section>
    </template>
  </section>
</template>

<style scoped>
.bot,.layout,aside,form,.tips,.log,.field-label,.modes{display:grid;grid-template-columns:minmax(0,1fr);gap:14px;align-content:start}
.bot{max-width:1190px;margin:auto;overflow-wrap:anywhere;color:#1e293b;container-type:inline-size}
.bar,.identity,.actions,.consent,.mode{display:flex;align-items:center;gap:10px}
.bar,.actions{flex-wrap:wrap}
.bar{justify-content:space-between}
.identity>i{display:grid;place-items:center;width:42px;height:42px;flex:none;background:#e2edff;color:#195fda;border-radius:12px;font-size:24px}
.identity span{font-size:13px}
h2,h3,p{margin:0}h2{font-size:20px}h3{font-size:16px}p,small,.stats span,.consent,details{font-size:13px;color:#55657c;line-height:1.6}
small{display:block}
.link{color:#185ac8;font-size:13px;text-align:left}
.link:hover{text-decoration:underline}
.stop{color:#bc3737}
.stats,.limits{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
.stats div{background:white;border-radius:12px;padding:14px 16px;border:1px solid #e6eaf0}
.stats b{display:block;font-size:22px;margin-top:4px}
.field-label{gap:6px;font-size:13px;font-weight:500}
.field{min-width:0;width:100%;font-size:14px}
textarea.field{height:auto;resize:vertical;padding:10px;line-height:1.6}
.limits label:only-child{grid-column:1/-1}
.mode,.consent{align-items:flex-start;font-size:13px;cursor:pointer}
.modes{gap:7px}
.mode{border:1px solid #dce4ee;border-radius:10px;padding:11px}
.mode.selected{background:#f2f7ff;border-color:#619bf3;color:#1558bf}
.mode input,.consent input{margin:3px 0 0;flex:none;accent-color:#2563eb}
.mode small,.sources p+p{margin-top:3px}
.quote{border-radius:9px;background:#f5f8fd;display:grid;gap:4px;padding:12px;font-size:14px}
.quote strong{color:#1d56b6}
.warning{font-size:13px;color:#844205;padding:10px 13px;background:#fff7e8;border-radius:9px;line-height:1.65}
.tag{border-radius:5px;background:#e7f8f3;color:#087453;padding:4px 8px;font-size:12px}
summary{cursor:pointer;color:#36639f;margin-top:6px}
details p{white-space:pre-wrap;max-height:200px;overflow:auto}
.tips{justify-items:start}
.job{padding-top:12px;display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) auto;gap:8px;align-items:center;font-size:13px;border-top:1px solid #e6edf4}
.job b{white-space:nowrap}
@container (min-width:740px){.layout{grid-template-columns:minmax(0,1.56fr) minmax(270px,1fr);align-items:start}.stats{grid-template-columns:repeat(4,minmax(0,1fr))}}
@container (max-width:530px){.card{padding:15px}.stats div{padding:10px}.stats b{font-size:19px}.limits,.job{grid-template-columns:minmax(0,1fr)}.job b{white-space:normal}.field{font-size:16px}}
</style>
