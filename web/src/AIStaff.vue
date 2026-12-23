<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, projectApi, go, formatTime } from './client'

const debug = computed(() => state.route === '/ai-agent/debug')
const owner = computed(() => state.project?.role === 'owner')
const root = '/ai/staff'
const data = ref({items:[],libraries:[],runs:[]})
const draft = ref(null), staff = ref(''), removing = ref(''), problem = ref('')
const busy = ref(false), check = ref(null), question = ref(''), channel = ref(''), libraries = ref([])
const preview = ref(null), confirmed = ref(false), output = ref(null), sent = ref(false)
const current = computed(() => data.value.items.find(row => row.id === staff.value && row.enabled))
const statuses = computed(() => ({
  success:t('生成成功','Generated'), rejected:t('请求被拒，未扣积分','Rejected, no credit charge'),
  blocked:t('未执行','Blocked'), running:t('执行中','Running'), unknown:t('结果待核对，未决积分保持预占','Unconfirmed, pending credits stay on hold')
}))
let epoch = 0
function clearPreview() {
  preview.value = output.value = null
  sent.value = confirmed.value = false
}
function clear() {
  question.value = channel.value = problem.value = ''
  libraries.value = []
  clearPreview()
}
function select() {
  clear()
  check.value = null
}
async function run(fn) {
  if (busy.value) return
  const generation = epoch
  busy.value = true
  problem.value = ''
  try {
    await fn(() => epoch === generation)
  } catch (e) {
    if (generation !== epoch) return
    problem.value = e.message === 'Insufficient project credits' ? t('项目积分不足。','Insufficient project credits.') :
      e.status === 409 ? t('资料或设置已更新，请刷新后重试。','Settings or documents changed. Refresh to continue.') :
      e.status === 503 ? t('模型或调试费率不可用，请先自检。','Model or price unavailable. Run the configuration check.') :
      e.status === 400 ? t('请检查输入和知识库授权。','Check input and library permissions.') :
      t('请求未完成，调试结果请先核对执行记录。','Request incomplete. Review run history before retrying.')
  } finally {
    if (generation === epoch) busy.value = false
  }
}
async function load(valid) {
  const res = await projectApi(root)
  if (!valid()) return
  data.value = res
  if (!current.value) staff.value = ''
  draft.value = null
  removing.value = ''
}
function reset() {
  epoch++
  busy.value = false
  data.value = {items:[],libraries:[],runs:[]}
  draft.value = null
  staff.value = removing.value = ''
  select()
  if (owner.value) run(load)
}
function edit(row) {
  removing.value = ''
  draft.value = row ? {...row, libraries:[...row.libraries]} :
    {name:'',language:t('中文','English'),instructions:'',handoff:'',libraries:[],enabled:false,version:0}
}
function save(remove=false) {
  const {id,...payload} = draft.value
  return run(async valid => {
    await projectApi(root+(id?'/'+id:''),remove?'DELETE':id?'PUT':'POST',remove?{version:payload.version}:payload)
    if (valid()) await load(valid)
  })
}
function selfCheck() {
  run(async valid => {
    const res = await projectApi(root+'/check')
    if (valid()) check.value = res
  })
}
function input() {
  return { question:question.value.trim(),channel:channel.value,libraries:libraries.value }
}
function prepare() {
  clearPreview()
  run(async valid => {
    const res = await projectApi(root+'/'+staff.value+'/preview','POST',input())
    if (valid()) preview.value = { ...res, request: crypto.randomUUID().replaceAll('-','') }
  })
}
function generate() {
  if (!preview.value || !confirmed.value || output.value) return
  run(async valid => {
    const payload = {...input(),request_id:preview.value.request,quote:preview.value.quote,confirmed:true}
    confirmed.value = false
    const res = await projectApi(root+'/'+staff.value+'/debug','POST',payload)
    if (!valid()) return
    output.value = res
    check.value = null
    await load(valid)
  })
}
function submitQuestion() {
  run(async valid => {
    await projectApi('/knowledge/questions','POST',{title:question.value.trim(),staff_id:current.value.id,library:libraries.value[0] || current.value.libraries[0]})
    if (valid()) sent.value = true
  })
}
watch([() => state.project?.id,owner,debug],reset,{immediate:true})
</script>

<template>
  <section class="card staff-panel">
    <header class="hrow">
      <h3>{{ debug?t('调试台','Debug console'):t('AI 员工','AI staff') }}</h3>
      <template v-if="owner">
        <button class="btn" :disabled="busy" @click="reset">{{t('刷新','Refresh')}}</button>
        <button class="btn" :disabled="busy" @click="go(debug?'/ai-agent/employee':'/ai-agent/debug')">{{debug?t('管理员工','Manage staff'):t('调试台','Debug console')}}</button>
        <button v-if="!debug && !draft" class="btn primary" :disabled="busy" @click="edit()">{{t('创建员工','New AI staff')}}</button>
      </template>
    </header>
    <p v-if="!owner">{{t('仅项目管理员可操作。','Only project owners can access this page.')}}</p>
    <p v-if="problem" role="alert">{{problem}}</p>
    <template v-if="owner && !debug">
      <p>{{t('启用后可调试。客户会话不会自动接入。','Enable a profile to test it. This does not activate customer conversations.')}}</p>
      <form v-if="draft" @submit.prevent="save()">
        <div class="grid">
          <label>{{t('员工名称','Name')}}<input class="field" required maxlength="64" v-model="draft.name"></label>
          <label>{{t('回复语言','Reply language')}}<input class="field" required maxlength="64" v-model="draft.language"></label>
        </div>
        <label>{{t('身份与业务范围','Identity and business scope')}}<textarea class="field" required rows="4" maxlength="3000" v-model="draft.instructions"></textarea></label>
        <label>{{t('建议转人工的条件','When to suggest human assistance')}}<textarea class="field" rows="2" maxlength="480" v-model="draft.handoff"></textarea></label>
        <fieldset>
          <legend>{{t('授权知识库','Authorized libraries')}}</legend>
          <p>{{t('不勾选时不检索任何资料。按库名授权，包含该库后续启用的资料。','No selection means no retrieval. Access by library name includes future enabled entries.')}}</p>
          <div class="hrow">
            <label v-for="lib in new Set([...data.libraries,...draft.libraries])" :key="lib" class="tick">
              <input type="checkbox" v-model="draft.libraries" :value="lib">{{lib}}
              <span v-if="!data.libraries.includes(lib)">{{t('已不可用，请取消勾选','Unavailable, uncheck to save')}}</span>
            </label>
            <button class="btn" type="button" @click="go('/ai-agent/knowledge')">{{t('管理知识库','Manage libraries')}}</button>
          </div>
        </fieldset>
        <label class="tick"><input type="checkbox" v-model="draft.enabled">{{t('启用','Enabled')}}</label>
        <div class="hrow">
          <button class="btn primary" :disabled="busy">{{t('保存','Save')}}</button>
          <button type="button" class="btn" :disabled="busy" @click="draft=null">{{t('取消','Cancel')}}</button>
          <button type="button" v-if="draft.id && !removing" class="btn" :disabled="busy" @click="removing=draft.id">{{t('删除','Delete')}}</button>
          <button type="button" v-if="removing" class="btn danger" :disabled="busy" @click="save(true)">{{t('确认删除员工','Confirm deletion')}}</button>
        </div>
      </form>
      <template v-else>
        <p v-if="!data.items.length && !busy">{{t('尚未创建 AI 员工。','No AI staff profiles yet.')}}</p>
        <article v-for="row in data.items" :key="row.id" class="hrow">
          <div><b>{{row.name}}</b> · {{row.language}} · {{row.enabled?t('已启用','Enabled'):t('已停用','Disabled')}}
            <p>{{row.libraries.join(' / ') || t('未授权知识库','No library access')}}</p>
          </div>
          <button class="btn" :disabled="busy" @click="edit(row)">{{t('编辑','Edit')}}</button>
        </article>
      </template>
    </template>
    <template v-else-if="owner">
      <div class="hrow">
        <b>{{t('环境自检','Configuration check')}}</b>
        <button class="btn" :disabled="busy" @click="selfCheck">{{t('开始自检','Run checks')}}</button>
        <small>{{t('仅检查本地配置，不调用模型。','Checks local settings without contacting the model.')}}</small>
      </div>
      <p v-if="check">{{t('已启用','Enabled')}} {{check.enabled}} · {{check.provider}} / {{check.model || '—'}} ·
        {{!check.configured?t('模型或密钥不可用','Model or key unavailable'):!check.priced?t('缺少费率','Missing rate'):check.mode==='byok'?t('自带密钥','BYOK'):t('每次 '+check.credits+' 积分，可用 '+check.balance,check.credits+' credits per run, '+check.balance+' available')}}</p>
      <form @submit.prevent="prepare">
        <fieldset :disabled="busy">
          <div class="grid">
            <label>{{t('AI 员工','AI staff')}}
              <select class="field" v-model="staff" required @change="select">
                <option value="">{{t('选择 AI 员工','Select AI staff')}}</option>
                <option v-for="row in data.items" :key="row.id" :value="row.id" :disabled="!row.enabled">{{row.name}}</option>
              </select>
            </label>
            <label>{{t('模拟渠道','Simulated channel')}}
              <select class="field" v-model="channel" @change="clearPreview">
                <option value="">{{t('不限渠道','Any channel')}}</option><option value="website">{{t('网站插件','Website widget')}}</option>
              </select>
            </label>
          </div>
          <p>{{t('覆盖检索知识库。留空使用员工已绑定的知识库。','Restrict retrieval. Leave empty to use all assigned libraries.')}}</p>
          <div class="hrow">
            <label class="tick" v-for="lib in current?.libraries" :key="lib"><input type="checkbox" v-model="libraries" :value="lib" @change="clearPreview">{{lib}}</label>
          </div>
          <label>{{t('测试消息','Test message')}}<textarea class="field" required rows="3" maxlength="2000" v-model="question" @input="clearPreview"></textarea></label>
          <div class="hrow">
            <button class="btn" :disabled="!current || !question.trim()">{{t('预览检索与费用','Preview retrieval and cost')}}</button>
            <button type="button" class="btn" @click="clear">{{t('清空','Clear')}}</button>
          </div>
        </fieldset>
      </form>
      <h4>{{t('RAG 执行轨迹','Retrieval and generation trace')}}</h4>
      <p v-if="!preview">{{t('发送一条消息后查看检索、生成和计费轨迹。','Send a test message to see retrieval, generation and billing.')}}</p>
      <div v-else>
        <p>{{preview.provider}} · {{preview.host}} · {{preview.model}} · {{preview.mode==='byok'?t('自带密钥，服务商可能收费','Provider fees may apply'):t('成功扣除 '+preview.credits+' 积分',preview.credits+' credits on success')}} {{preview.rate}}</p>
        <p v-if="!preview.sources.length">{{t('未检索到已授权资料。','No matching authorized content.')}}</p>
        <details v-for="source in preview.sources" :key="source.id">
          <summary>{{source.library}} / {{source.title}} · v{{source.version}}</summary><p class="text">{{source.excerpt}}</p>
        </details>
        <details>
          <summary>{{t('查看将发送给模型的完整消息','Inspect the exact messages sent to the provider')}}</summary>
          <p v-for="message in preview.messages" :key="message.role" class="text">{{message.role}} · {{message.content}}</p>
        </details>
        <template v-if="!output">
          <label class="tick"><input type="checkbox" v-model="confirmed" :disabled="busy">{{t('确认真实调用并按上方方式计费。将发送员工指令、测试消息和命中片段，记录运行状态，不发送给客户。','I authorize a real, billable call with staff instructions, the question and matching excerpts. Run status is logged. Nothing is sent to customers.')}}</label>
          <button class="btn primary" :disabled="!confirmed || busy" @click="generate">{{t('发送','Send')}}</button>
        </template>
        <template v-else>
          <p>{{statuses[output.status]}}</p>
          <p class="text" v-if="output.answer">{{output.answer}}</p>
          <button class="btn" v-if="current?.libraries.length && question.trim().length<=240" :disabled="busy || sent" @click="submitQuestion">
            {{sent?t('已提交审核','Submitted'):t('提交问题确认','Submit for review')}} · {{libraries[0] || current.libraries[0]}}
          </button>
        </template>
      </div>
      <h4>{{t('最近执行记录','Recent runs')}}</h4>
      <article v-for="row in data.runs" :key="row.request_id">
        {{formatTime(row.created_at)}} · {{row.provider}} / {{row.model}} · {{statuses[row.status]}} · {{t('命中','Matches')}} {{row.sources.length}} · {{row.mode==='byok'?'BYOK':t('报价 '+row.credits+' 积分',row.credits+' credits quoted')}}
        <small>{{row.request_id}}</small>
        <details v-if="row.sources.length">
          <summary>{{t('检索版本','Retrieved versions')}}</summary>
          <small v-for="ref in row.sources" :key="ref.id">{{ref.id}} · v{{ref.version}}</small>
        </details>
      </article>
    </template>
    <p role="status" v-if="busy">{{t('处理中…','Working…')}}</p>
  </section>
</template>

<style scoped>
.staff-panel { font-size:14px; color:#273653; overflow-wrap:anywhere; margin-bottom:18px }
header { margin-bottom:16px }
h3 { margin:0 auto 0 0; font-size:17px }
h4 { margin:18px 0 8px }
p,small { color:#596b80; line-height:1.6; margin:8px 0 }
small { display:block }
article { border-top:1px solid #e7ebf2; padding:12px 0; justify-content:space-between }
label { display:grid; gap:6px; margin:12px 0 }
.grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,205px),1fr)); gap:12px }
.grid label { margin:0 }
fieldset { min-width:0; padding:14px; border:1px solid #e4e8ef; border-radius:9px; margin:14px 0 }
.tick { display:flex; align-items:baseline; line-height:1.6 }
textarea { width:100%; resize:vertical }
summary { cursor:pointer; color:#245cb7; padding:6px 0 }
.text { white-space:pre-wrap; color:#223350; max-height:260px; overflow:auto; background:#f5f8fd; padding:12px; border-radius:8px }
.danger,[role="alert"] { color:#ad2d22 }
</style>
