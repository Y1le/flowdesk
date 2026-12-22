<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, projectApi, formatTime } from './client'

const owner = computed(() => state.project?.role === 'owner')
const saved = ref(null), mode = ref('disabled'), model = ref(''), key = ref('')
const provider = ref('compatible')
const active = computed(() => saved.value?.providers?.find(p=>p.id===provider.value) || saved.value)
const providerName = id => ({openai:'OpenAI',deepseek:'DeepSeek',compatible:t('兼容接口','Compatible endpoint')})[id]
const reuse = computed(()=>saved.value?.has_key && saved.value.provider===provider.value)
function switchProvider(){
  key.value=''
  notice.value=''
  mode.value='disabled'
  model.value=''
}
const busy = ref(false), notice = ref(''), testing = ref(false)
const options = computed(() => [
  { id: 'disabled', title: t('关闭', 'Off'), text: t('停用项目模型', 'Disable the project model'), available: true },
  { id: 'platform', title: t('平台积分', 'Project credits'), text: t('从本项目扣除积分', 'Use this project’s balance'), available: active.value?.platform },
  { id: 'byok', title: t('自带密钥', 'Your API key'), text: t('由模型服务商计费', 'Billed by your provider'), available: active.value?.byok }
])
const messages = computed(() => ({
  load: t('读取失败，请刷新。', 'Could not load settings. Refresh to retry.'),
  save: t('保存失败，请检查配置和密钥。', 'Could not save. Check the configuration and key.'),
  saved: t('项目模型设置已保存。', 'Project model settings saved.'),
  conflict: t('设置或报价已更新，请刷新后核对。', 'Settings or pricing changed. Refresh to review.'),
  balance: t('项目可用积分不足。', 'Insufficient project credits.'),
  blocked: t('测试未能发起，请检查项目配置和积分。', 'The test could not start. Check project settings and credits.'),
  unknown: t('结果待核对，请勿重复发起。若已预占积分，核对前会保持预占。', 'Outcome unknown. Check before retrying. Any reserved credits remain on hold pending review.'),
  running: t('测试处理中，刷新可查看结果。', 'Test in progress. Refresh for the result.'),
  rejected: t('服务商拒绝请求，请检查模型和权限。', 'The provider rejected the request. Check the model and permissions.'),
  success: t('已收到模型响应。', 'The model responded.')
}))
const dirty = computed(() => provider.value!==saved.value?.provider || mode.value !== saved.value?.mode || model.value !== saved.value?.model || !!key.value)
const usable = computed(() => options.value.find(item => item.id === mode.value)?.available)
const removing = computed(() => saved.value?.has_key && (mode.value !== 'byok' || provider.value!==saved.value.provider))
const canSave = computed(() => dirty.value && usable.value && (mode.value === 'disabled' ||
  (active.value.models.includes(model.value) && (mode.value !== 'byok' || key.value || reuse.value))))
let seq = 0

function adopt(data) {
  saved.value = data
  provider.value = data.provider
  mode.value = data.mode
  model.value = data.model
  key.value = ''
}
function choose(value) {
  if (value === mode.value) return
  mode.value = value
  model.value = value === 'disabled' ? '' : model.value || active.value.models[0] || ''
  key.value = ''
  notice.value = ''
}
async function refresh() {
  const id = ++seq
  notice.value = ''
  key.value = ''
  saved.value = null
  testing.value = false
  busy.value = false
  if (!owner.value) return
  busy.value = true
  try {
    const data = await projectApi('/ai/settings')
    if (seq === id) adopt(data)
  } catch {
    if (seq === id) notice.value = 'load'
  } finally {
    if (seq === id) busy.value = false
  }
}
async function save() {
  if (!canSave.value || busy.value) return
  const id = ++seq
  busy.value = true
  notice.value = ''
  const body = { version: saved.value.version, provider: provider.value, mode: mode.value, model: model.value }
  if (key.value) body.key = key.value
  key.value = ''
  try {
    const data = await projectApi('/ai/settings', 'PUT', body)
    if (id !== seq) return
    adopt(data)
    notice.value = 'saved'
  } catch (e) {
    if (id === seq) notice.value = e.status === 409 ? 'conflict' : 'save'
  } finally {
    if (id === seq) busy.value = false
  }
}
async function test() {
  if (dirty.value || !saved.value?.quote || busy.value) return
  const id = ++seq
  busy.value = true
  testing.value = true
  notice.value = ''
  try {
    const data = await projectApi('/ai/test', 'POST', {
      request_id: crypto.randomUUID().replaceAll('-', ''), quote: saved.value.quote
    })
    if (id !== seq) return
    notice.value = data.status
    const updated = await projectApi('/ai/settings').catch(() => null)
    if (id === seq && updated) adopt(updated)
  } catch (e) {
    if (id !== seq) return
    notice.value = e.message === 'Insufficient project credits' ? 'balance' :
      e.status === 409 ? 'conflict' : e.status === 403 || e.status === 503 ? 'blocked' : 'unknown'
  } finally {
    if (id === seq) { busy.value = false; testing.value = false }
  }
}
watch([() => state.project?.id, owner], refresh, { immediate: true })
</script>

<template>
  <section class="card ai-settings">
    <header class="hrow">
      <h3>{{ t('项目模型设置', 'Project AI model') }}</h3>
      <button v-if="owner" class="btn" type="button" :disabled="busy" @click="refresh">
        <i class="ri-refresh-line"></i>{{ t('刷新', 'Refresh') }}
      </button>
    </header>
    <p v-if="!owner">{{ t('仅项目管理员可管理模型和密钥。', 'Only project owners can manage models and keys.') }}</p>
    <p v-else-if="!saved && busy" role="status">{{ t('正在加载…', 'Loading…') }}</p>
    <template v-else-if="saved">
      <p>{{ t('此配置用于本项目的模型调用。切换服务商需重新选择付费方式。', 'Select a billing mode again when changing provider.') }}</p>
      <form @submit.prevent="save">
        <label>{{t('模型服务商','Model provider')}}
          <select class="field" v-model="provider" :disabled="busy" @change="switchProvider">
            <option v-for="p in saved.providers" :key="p.id" :value="p.id">{{providerName(p.id)}}</option>
          </select>
        </label>
        <div class="choices">
          <label v-for="opt in options" :key="opt.id" :class="{ active: mode === opt.id, unavailable: !opt.available }">
            <input type="radio" name="ai-mode" :value="opt.id" :checked="mode === opt.id" :disabled="busy || !opt.available" @change="choose(opt.id)">
            <span><b>{{ opt.title }}</b><small>{{ opt.available ? opt.text : t('服务端未配置', 'Unavailable on server') }}</small></span>
          </label>
        </div>
        <p v-if="!active.models.length">{{ t('运营方尚未配置模型服务和可选模型。', 'The operator has not configured a provider and model list.') }}</p>
        <div v-if="mode !== 'disabled'" class="fields">
          <label>{{ t('模型', 'Model') }}
            <select class="field" v-model="model" :disabled="busy || !usable" required>
              <option v-if="model && !active.models.includes(model)" :value="model" disabled>{{ model }} · {{ t('不可用', 'Unavailable') }}</option>
              <option v-for="name in active.models" :key="name" :value="name">{{ name }}</option>
            </select>
          </label>
          <label v-if="mode === 'byok'">{{ t('服务商 API 密钥', 'Provider API key') }}
            <input class="field" type="password" v-model="key" :disabled="busy || !usable" :required="!reuse" maxlength="4096" autocomplete="new-password" spellcheck="false"
              :placeholder="reuse ? t('已保存，留空保留原密钥', 'Saved. Leave blank to keep it') : t('输入新密钥', 'Enter a new key')">
          </label>
        </div>
        <p v-if="mode !== 'disabled' && active.host">{{ t('服务商地址', 'Provider host') }} · {{ active.host }}</p>
        <p v-if="removing" role="alert">{{ t('保存后将删除本项目已存的 API 密钥。', 'Saving will remove the stored API key from this project.') }}</p>
        <p v-else-if="saved.mode !== 'disabled' && !saved.ready && !dirty" role="alert">{{ t('当前模型或密钥不可用，请重新配置。', 'The current model or key is unavailable. Update the settings.') }}</p>
        <div class="hrow">
          <button type="submit" class="btn primary" :disabled="busy || !canSave">{{ t('保存设置', 'Save settings') }}</button>
          <button type="button" class="btn" v-if="dirty" :disabled="busy" @click="adopt(saved)">{{ t('取消', 'Cancel') }}</button>
        </div>
      </form>
      <div v-if="saved.mode !== 'disabled' && !dirty" class="probe">
        <b>{{ t('连接测试', 'Connection test') }}</b>
        <p>{{ t('仅发送固定测试文本。不会发送客户对话。', 'Only a fixed test message is sent. Customer conversations stay private.') }}</p>
        <p v-if="saved.mode === 'platform' && !saved.test_credits">{{ t('运营方尚未设置测试费率。', 'The operator has not configured a test rate.') }}</p>
        <button v-else type="button" class="btn" :disabled="busy || !saved.quote" @click="test">
          {{ testing ? t('测试中…', 'Testing…') : saved.mode === 'platform' ? t('发起测试 · ' + saved.test_credits + ' 积分', 'Run test · ' + saved.test_credits + ' credits') : t('发起测试 · 服务商可能收费', 'Run test · Provider fees may apply') }}
        </button>
      </div>
      <p v-if="saved.last_test" class="last">{{ t('上次测试', 'Last test') }} · {{ saved.last_test.model }} · {{ formatTime(saved.last_test.created_at) }} · {{ messages[saved.last_test.status] }}</p>
    </template>
    <p v-if="owner && notice" role="status" class="feedback">{{ messages[notice] }}</p>
  </section>
</template>

<style scoped>
.ai-settings { color: #24324a; font-size: 14px; overflow-wrap: anywhere }
header { justify-content: space-between }
h3 { margin: 0; font-size: 17px }
p,small { color: #5a697e; line-height: 1.6 }
p { margin: 10px 0 16px }
.choices,.fields { display: grid; gap: 12px; margin: 16px 0; grid-template-columns: repeat(auto-fit,minmax(min(100%,195px),1fr)) }
.choices label { display: flex; align-items: start; gap: 9px; border: 1px solid #dbe2ef; padding: 14px; border-radius: 9px; cursor: pointer }
.choices .active { border-color: var(--blue); background: #f3f7ff }
.choices .unavailable { cursor: default; background: #f7f8fb; color: #63728a }
input[type="radio"] { margin: 3px 0 0; accent-color: var(--blue) }
small { display: block; margin-top: 5px }
.fields label { display: grid; gap: 7px }
.fields .field { min-width: 0; width: 100% }
.probe { border-top: 1px solid #e9edf4; margin-top: 20px; padding-top: 18px }
.last { font-size: 13px }
[role="alert"] { color: #a43b19 }
.feedback { margin-bottom: 0; padding: 10px 12px; background: #f2f6fd; border-radius: 8px }
</style>
