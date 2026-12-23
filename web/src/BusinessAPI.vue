<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, formatTime, projectApi, toast } from './client'

const root = '/business-api'
const owner = computed(() => state.project?.role === 'owner')
const page = ref(1), view = ref('tools'), filter = ref(''), query = ref('')
const data = ref({items:[], runs:[], total:0, targets:{}})
const busy = ref(false), loading = ref(false), error = ref('')
const tool = ref(null), draft = ref(null), revisions = ref([])
const values = ref({}), pending = ref(null), outcome = ref(null), confirmed = ref(false)
const isLive = row => row?.destination.startsWith('https.')
const needsConfirmation = computed(() => tool.value?.access==='write' || isLive(tool.value))
const types = computed(() => ({
  string:t('文本','Text'), integer:t('整数','Integer'), number:t('数字','Number'), boolean:t('布尔值','Boolean')
}))
const access = computed(() => ({read:t('只读','Read only'), write:t('写入','Write')}))
const statuses = computed(() => ({
  approved:t('已批准，等待执行','Approved, awaiting execution'), expired:t('批准已过期','Approval expired'),
  revoked:t('批准已撤销','Approval revoked'), running:t('执行中','Running'), succeeded:t('执行成功','Succeeded'),
  rejected:t('已拒绝','Rejected'), unknown:t('结果待核对','Outcome unknown')
}))
const reasons = computed(() => ({
  timeout:t('执行超时','Timed out'), interrupted:t('执行中断','Interrupted'),
  uncertain:t('未收到有效回执','No valid receipt'), cancelled:t('请求中断','Request cancelled'),
  authorization:t('目标服务未授权','Authorization denied'), declined:t('目标服务拒绝请求','Destination declined the request')
}))
const messages = {
  'Invalid tool definition':'检查名称、说明、超时时间和参数数量。',
  'Invalid tool destination or access':'调用目标与读写权限不匹配。',
  'Invalid HTTPS destination or missing authorization':'请输入公开 HTTPS 地址并授权启用。地址不得携带账号、查询串或片段。',
  'Confirm the destination before testing':'请先核对目标地址并确认试运行。',
  'Invalid or duplicate parameter name':'参数名重复、保留或格式错误。',
  'Unknown parameter type':'参数类型不受支持。',
  'Invalid request':'检查请求格式，参数不能重复或为空值。',
  'Already exists':'此名称已被其他工具使用。',
  'Tool changed or removed':'工具已变更、停用或删除，请返回列表刷新。',
  'Request ID reused':'该请求号已用于其他操作，请先核对执行记录。',
  'Approval expired or revoked':'批准已失效，请重新核对并批准。',
  'Invalid arguments':'请按参数类型填写，必填项不能为空。',
  'Destination unavailable':'该目标已不可用。',
  'Write approval required':'本次写入需要管理员批准。',
  'Owner access required':'需要项目管理员权限。'
}
const rows = computed(() => data.value.items.filter(row =>
  (!filter.value || row.access===filter.value) &&
  [row.name,row.description,row.destination].join(' ').toLowerCase().includes(query.value.toLowerCase().trim())
))
const aliases = computed(() => Object.keys(data.value.targets).sort((a,b)=>Number(a.startsWith('https.'))-Number(b.startsWith('https.')) || a.localeCompare(b)))
const requestID = () => Array.from(crypto.getRandomValues(new Uint8Array(16)),v=>v.toString(16).padStart(2,'0')).join('')
let generation = 0
let lastSave = {}
function report(e) {
  error.value = t(messages[e.message] || '请求未完成，请先刷新列表并核对执行记录。', e.status ? e.message : 'Request incomplete. Refresh and check the run history.')
}
async function load() {
  if (!owner.value) return
  const ticket = ++generation
  loading.value = true
  try {
    const res = await projectApi(root+'?page='+page.value)
    if (ticket===generation) data.value = res
  } catch(e) {
    if (ticket===generation) report(e)
  } finally {
    if (ticket===generation) loading.value = false
  }
}
watch([owner,()=>state.version],load,{immediate:true})
function open(tab,row=null) {
  view.value = tab
  tool.value = row
  error.value = ''
  pending.value = outcome.value = null
  values.value = {}
  confirmed.value = false
  revisions.value = []
  lastSave = {}
}
function edit(row, source=row) {
  open('edit',row)
  const destination = source?.destination || aliases.value[0]
  draft.value = {
    version:row?.version || 0, name:source?.name || '', description:source?.description || '',
    destination, access:data.value.targets[destination], timeout_ms:source?.timeout_ms || 3000,
    parameters:source?.parameters.map(p=>({...p})) || [], enabled:source?.enabled ?? false,
    endpoint:source?.endpoint || '', authorized:false
  }
}
async function run(fn) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try { await fn() } catch(e) { report(e) } finally { busy.value = false }
}
function save(row,body,method) {
  run(async()=>{
    const key = JSON.stringify([method,row?.id,body])
    if (lastSave.key!==key) lastSave = {key,id:requestID()}
    await projectApi(row ? root+'/'+row.id : root,method,{...body,request_id:lastSave.id})
    open('tools')
    toast(method==='DELETE'?t('已删除，历史记录已保留','Deleted. History retained.'):t('工具已保存','Tool saved'))
    await load()
  })
}
function toggle(row) {
  if (isLive(row) && !row.enabled) {
    edit(row)
    draft.value.enabled = true
    return
  }
  const {name,description,version,destination,endpoint,access,parameters,timeout_ms,enabled} = row
  save(row,{name,description,version,destination,endpoint,access,parameters,timeout_ms,enabled:!enabled,authorized:false},'PUT')
}
function switchTarget(event) {
  draft.value.access = data.value.targets[event.target.value]
  draft.value.endpoint = ''
  draft.value.authorized = false
}
function versions(row) {
  run(async()=>{
    const res = await projectApi(root+'/'+row.id+'/versions')
    open('versions',row)
    revisions.value = res
  })
}
function history(n=1) {
  page.value = n
  open('history')
  load()
}
function review() {
  error.value = ''
  const args = {}
  for (const p of tool.value.parameters) {
    const raw = values.value[p.name]?.trim() || ''
    if (!raw && !p.required) continue
    let value = raw
    if (p.type==='boolean') value = raw==='true'
    if (p.type==='integer' || p.type==='number') value = Number(raw)
    if (!raw || (p.type==='integer' && (!/^-?\d+$/.test(raw) || !Number.isSafeInteger(value))) ||
        (p.type==='number' && (!/^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(raw) || !Number.isFinite(value)))) {
      error.value = t('检查参数 '+p.name+'，类型应为'+types.value[p.type]+'。','Check '+p.name+'. Expected '+types.value[p.type]+'.')
      return
    }
    args[p.name] = value
  }
  pending.value = {request_id:requestID(),version:tool.value.version,arguments:args}
  if (!needsConfirmation.value) execute()
}
function execute() {
  const path = root+'/'+tool.value.id
  const write = tool.value.access==='write'
  if (needsConfirmation.value && !confirmed.value) return
  run(async()=>{
    if (write) await projectApi(path+'/approve','POST',{...pending.value,confirmed:true})
    outcome.value = await projectApi(path+'/test','POST',{...pending.value,live_confirmed:isLive(tool.value)})
    page.value = 1
    await load()
  })
}
</script>

<template>
<section class="card business">
  <p v-if="!owner">{{t('仅项目管理员可用','Project owners only')}}</p>
  <template v-else>
    <header class="hrow">
      <div class="grow">
        <h3>{{t('业务 API 管理','Business APIs')}}</h3>
        <p class="muted">{{t('模拟工具在本地运行。公开 HTTPS 工具需逐项授权，确认测试后会发出真实请求。','Mock tools run locally. Authorize each public HTTPS tool separately. Confirming a live test sends a real request.')}}</p>
      </div>
      <template v-if="['tools','history'].includes(view)">
        <button class="btn" :disabled="busy || loading" @click="error='';load()"><i class="ri-refresh-line"></i>{{t('刷新','Refresh')}}</button>
        <button class="btn primary" :disabled="busy || !aliases.length" @click="edit(null)"><i class="ri-add-line"></i>{{t('新建工具','New tool')}}</button>
      </template>
      <button v-else class="btn" :disabled="busy" @click="open('tools');load()"><i class="ri-arrow-left-line"></i>{{t('返回列表','Back to tools')}}</button>
    </header>
    <nav v-if="['tools','history'].includes(view)" class="hrow">
      <button :class="{active:view==='tools'}" :disabled="busy" @click="open('tools')">{{t('工具列表','Tools')}} · {{data.items.length}}</button>
      <button :class="{active:view==='history'}" :disabled="busy" @click="history()">{{t('执行记录','Run history')}} · {{data.total}}</button>
    </nav>
    <p v-if="error" role="alert">{{error}}</p>
    <p v-if="busy || loading" class="muted" role="status">{{t('处理中…','Working…')}}</p>

    <template v-if="view==='tools'">
      <div class="hrow filters">
        <input class="field grow" type="search" v-model="query" :aria-label="t('查找工具','Find tools')" :placeholder="t('搜索名称、说明或调用目标','Search tools, descriptions or destinations')">
        <select class="field" v-model="filter" :aria-label="t('读写权限','Access')">
          <option value="">{{t('全部权限','All access levels')}}</option>
          <option v-for="(label,key) in access" :key="key" :value="key">{{label}}</option>
        </select>
      </div>
      <p v-if="!rows.length && !loading && !error" class="empty">
        {{data.items.length?t('没有匹配的工具','No matching tools'):t('还没有工具。新建工具后，可按参数定义测试调用。','No tools yet. Create a tool to test its parameters.')}}
      </p>
      <article v-for="row in rows" :key="row.id">
        <div class="hrow">
          <strong>{{row.name}}</strong><small>v{{row.version}}</small>
          <span class="pill" :class="{warn:row.access==='write'}">{{access[row.access]}}</span>
          <span class="pill" :class="{ok:row.enabled}">{{row.enabled?t('已启用','Enabled'):t('已停用','Disabled')}}</span>
        </div>
        <p v-if="row.description">{{row.description}}</p>
        <p v-if="isLive(row)">{{row.access==='read'?'GET':'POST'}} {{row.endpoint}} · {{row.authorized?t('已授权','Authorized'):t('未授权','Not authorized')}}</p>
        <small>{{row.destination}} · {{row.timeout_ms}} ms · {{row.parameters.length}} {{t('个参数','parameters')}} · {{formatTime(row.updated_at)}}</small>
        <div class="hrow">
          <button class="btn" :disabled="busy || !row.enabled" @click="open('test',row)"><i class="ri-play-line"></i>{{t('测试','Test')}}</button>
          <button class="btn" :disabled="busy" @click="edit(row)">{{t('编辑','Edit')}}</button>
          <button class="btn" :disabled="busy" @click="toggle(row)">{{row.enabled?t('停用','Disable'):t('启用','Enable')}}</button>
          <button class="btn" :disabled="busy" @click="versions(row)">{{t('版本记录','Versions')}}</button>
          <button class="btn danger" :disabled="busy" @click="open('delete',row)">{{t('删除','Delete')}}</button>
        </div>
      </article>
    </template>

    <template v-else-if="view==='delete'">
      <h4>{{t('删除工具','Delete tool')}} · {{tool.name}} · v{{tool.version}}</h4>
      <p>{{t('删除后无法继续调用，未使用的批准将失效。版本和执行记录会保留。','Deleting the tool prevents future calls and invalidates unused approvals. Versions and run history remain available.')}}</p>
      <div class="hrow">
        <button class="btn danger" :disabled="busy" @click="save(tool,{version:tool.version},'DELETE')">{{t('确认删除','Confirm delete')}}</button>
        <button class="btn" :disabled="busy" @click="open('tools')">{{t('取消','Cancel')}}</button>
      </div>
    </template>

    <form v-else-if="view==='edit'" @submit.prevent="save(tool,draft,tool?'PUT':'POST')">
      <h4>{{tool?t('编辑工具','Edit tool')+' · v'+tool.version:t('新建工具','New tool')}}</h4>
      <fieldset :disabled="busy">
        <div class="grid">
          <label>{{t('工具名称','Tool name')}}<input required class="field" maxlength="64" v-model.trim="draft.name"></label>
          <label>{{t('调用目标','Destination')}}
            <select required class="field" v-model="draft.destination" @change="switchTarget">
              <option v-for="name in aliases" :key="name" :value="name">{{name}} · {{access[data.targets[name]]}}</option>
            </select>
          </label>
          <label>{{t('超时时间（毫秒）','Timeout in ms')}}<input required class="field" type="number" min="100" max="10000" step="1" v-model.number="draft.timeout_ms"></label>
        </div>
        <label v-if="isLive(draft)">
          {{t('公开 HTTPS 地址','Public HTTPS URL')}} · {{draft.access==='read'?'GET':'POST'}}
          <input type="url" required maxlength="500" class="field" v-model.trim="draft.endpoint" placeholder="https://api.example.com/orders" autocomplete="off" @input="draft.authorized=false">
          <small>{{t('仅填写域名和路径，不要包含密钥、账号、查询串或片段。地址会保存在版本记录中。','Use only a public host and path. Omit credentials, queries and fragments. The URL stays in version history.')}}</small>
        </label>
        <label>{{t('用途说明','Description')}}<textarea rows="2" class="field" maxlength="500" v-model.trim="draft.description" :placeholder="t('不要填写密钥、网址或客户资料','Leave out credentials, URLs and customer data')"></textarea></label>
        <div class="hrow">
          <strong class="grow">{{t('参数定义','Parameters')}} · {{draft.parameters.length}} / 24</strong>
          <button class="btn" type="button" :disabled="draft.parameters.length>=24" @click="draft.parameters.push({name:'',type:'string',required:true})">{{t('添加参数','Add parameter')}}</button>
        </div>
        <p class="muted">{{t('参数名以英文字母开头，只能含字母、数字和下划线。不可重复或传递凭据。','Start each unique name with a letter. Use ASCII letters, numbers and underscores. Do not pass credentials.')}}</p>
        <div class="parameter" v-for="(p,i) in draft.parameters" :key="i">
          <input required class="field" v-model.trim="p.name" maxlength="48" pattern="[a-zA-Z][a-zA-Z0-9_]{0,47}" placeholder="order_id" :aria-label="t('参数名','Parameter name')+' '+(i+1)">
          <select class="field" v-model="p.type" :aria-label="t('参数类型','Parameter type')+' '+(i+1)">
            <option v-for="(name,key) in types" :key="key" :value="key">{{name}}</option>
          </select>
          <label class="tick"><input type="checkbox" v-model="p.required">{{t('必填','Required')}}</label>
          <button class="btn" type="button" @click="draft.parameters.splice(i,1)">{{t('移除','Remove')}}</button>
        </div>
        <label class="tick"><input type="checkbox" v-model="draft.enabled" @change="draft.authorized=false">{{t('保存后启用','Enable after saving')}}</label>
        <label v-if="isLive(draft) && draft.enabled" class="tick notice"><input required type="checkbox" v-model="draft.authorized">{{t('我授权此版本向该地址发送已确认的测试参数','I authorize this version to send confirmed test arguments to this URL')}}</label>
        <p class="notice" v-if="draft.access==='write'">{{t('写入工具每次调用前都需要管理员核对参数并单独批准。','An owner must review the arguments and approve each write.')}}</p>
        <div class="hrow">
          <button class="btn primary">{{t('保存工具','Save tool')}}</button>
          <button class="btn" type="button" @click="open('tools')">{{t('取消','Cancel')}}</button>
        </div>
      </fieldset>
    </form>

    <template v-else-if="view==='versions'">
      <h4>{{t('版本记录','Versions')}} · {{tool.name}}</h4>
      <article v-for="v in revisions" :key="v.version">
        <div class="hrow">
          <strong>v{{v.version}} · {{v.name}}</strong>
          <span class="pill">{{v.deleted?t('已删除','Deleted'):v.enabled?t('已启用','Enabled'):t('已停用','Disabled')}}</span>
          <small>{{v.editor}} · {{formatTime(v.updated_at)}}</small>
        </div>
        <p>{{access[v.access]}} · {{v.destination}} · {{v.timeout_ms}} ms</p>
        <small v-if="isLive(v)">{{v.endpoint}} · {{v.authorized?t('已授权','Authorized'):t('未授权','Not authorized')}}</small>
        <p v-if="v.description">{{v.description}}</p>
        <small v-for="p in v.parameters" :key="p.name">{{p.name}} · {{types[p.type]}} · {{p.required?t('必填','Required'):t('选填','Optional')}}</small>
        <button v-if="!tool.history && v.version!==tool.version" class="btn" @click="edit(tool,v)">{{t('用此版本编辑','Edit using this version')}}</button>
      </article>
    </template>

    <template v-else-if="view==='test'">
      <h4>{{t('测试工具','Test tool')}} · {{tool.name}} · v{{tool.version}}</h4>
      <p class="muted">{{access[tool.access]}} · {{tool.destination}} · {{tool.timeout_ms}} ms</p>
      <p class="notice" v-if="isLive(tool)">
        {{tool.access==='read'?'GET':'POST'}} {{tool.endpoint}}<br>
        {{tool.access==='read'?t('真实请求会在查询串中发送参数，目标服务可能记录它们。','The live request includes arguments in the URL query. The destination may log them.'):t('真实请求会发送 JSON，可能修改外部数据或产生费用。','The live request sends JSON and may change external data or incur charges.')}}
      </p>
      <form v-if="!pending" @submit.prevent="review">
        <p>{{t('仅使用模拟数据。参数值不会保存到执行记录。','Use test values only. Run history omits argument values.')}}</p>
        <p v-if="!tool.parameters.length" class="muted">{{t('此工具不需要参数','No parameters required')}}</p>
        <label v-for="p in tool.parameters" :key="p.name">
          {{p.name}} · {{types[p.type]}} · {{p.required?t('必填','Required'):t('选填','Optional')}}
          <select v-if="p.type==='boolean'" class="field" v-model="values[p.name]" :required="p.required">
            <option :value="undefined">{{t('未填写','Unset')}}</option>
            <option value="true">{{t('是','Yes')}} (true)</option>
            <option value="false">{{t('否','No')}} (false)</option>
          </select>
          <input v-else class="field" v-model="values[p.name]" maxlength="2000" :required="p.required" autocomplete="off" :inputmode="p.type==='string'?'text':'decimal'">
        </label>
        <button class="btn primary" :disabled="busy">{{needsConfirmation?t('核对参数','Review arguments'):t('运行测试','Run test')}}</button>
      </form>
      <template v-else>
        <small>{{t('请求号','Request ID')}} · {{pending.request_id}}</small>
        <template v-if="!outcome">
          <pre>{{JSON.stringify(pending.arguments,null,2)}}</pre>
          <template v-if="tool.access==='write'">
            <p class="notice">{{t('批准只适用于本次参数和当前版本，5 分钟内有效。','Approval applies only to these arguments and this version. It expires after five minutes.')}}</p>
          </template>
          <label v-if="needsConfirmation" class="tick"><input type="checkbox" :disabled="busy" v-model="confirmed">{{isLive(tool)?t('我已核对目标和参数，批准本次真实请求','I reviewed the destination and arguments and approve this live request'):t('我已核对参数，批准本次模拟写入','I reviewed these arguments and approve this simulated write')}}</label>
          <div class="hrow">
            <button class="btn primary" :disabled="busy || (needsConfirmation && !confirmed)" @click="execute">
              {{error?t('按原请求号重试','Retry with the same ID'):isLive(tool)?t('批准并发送真实请求','Approve and send live request'):t('批准并测试','Approve and test')}}
            </button>
            <button v-if="!error" class="btn" :disabled="busy" @click="pending=null;confirmed=false">{{t('修改参数','Edit arguments')}}</button>
            <button v-else class="btn" :disabled="busy" @click="history()">{{t('核对执行记录','Check history')}}</button>
          </div>
        </template>
        <div v-else role="status">
          <p>{{statuses[outcome.status]}} {{reasons[outcome.reason]}}</p>
          <p v-if="outcome.replay">{{t('同一请求已受理，未重复调用。','This request was already received. No additional call was made.')}}</p>
          <p class="notice" v-if="['unknown','running'].includes(outcome.status)">{{t('请凭请求号核对记录，不要重新发起写入。','Check the request ID in the history. Do not submit a new write.')}}</p>
          <pre v-if="outcome.data">{{JSON.stringify(outcome.data,null,2)}}</pre>
          <button class="btn" @click="history()">{{t('查看执行记录','View run history')}}</button>
        </div>
      </template>
    </template>

    <template v-else-if="view==='history'">
      <p class="muted">{{t('仅显示执行状态和请求号。遇到结果待核对，请先核查回执，避免重复写入。','History omits payloads. If the outcome is unknown, check the receipt before attempting another write.')}}</p>
      <p v-if="!loading && !data.runs.length" class="empty">{{t('暂无执行记录','No runs yet')}}</p>
      <article v-for="r in data.runs" :key="r.request_id">
        <div class="hrow">
          <strong>{{r.name}} · v{{r.version}}</strong>
          <span class="pill" :class="{ok:r.status==='succeeded',warn:['unknown','rejected'].includes(r.status)}">{{statuses[r.status]}}</span>
          <span v-if="r.reason">{{reasons[r.reason]}}</span>
        </div>
        <p>{{r.actor}} · {{access[r.access]}} · {{r.destination}}</p>
        <small>{{t('请求号','Request ID')}} · {{r.request_id}}</small>
        <small>
          {{formatTime(r.created_at)}}
          <template v-if="r.approved_at"> · {{t('批准','Approved')}} {{formatTime(r.approved_at)}}</template>
          <template v-if="r.finished_at"> · {{t('结束','Finished')}} {{formatTime(r.finished_at)}}</template>
        </small>
        <button class="btn" :disabled="busy" @click="versions({id:r.tool_id,name:r.name,version:r.version,history:true})">{{t('查看版本','View versions')}}</button>
      </article>
      <footer v-if="data.total>20" class="hrow">
        <button class="btn" :disabled="busy || loading || page===1" @click="history(page-1)">{{t('上一页','Previous')}}</button>
        {{page}} / {{Math.ceil(data.total/20)}}
        <button class="btn" :disabled="busy || loading || page*20>=data.total" @click="history(page+1)">{{t('下一页','Next')}}</button>
      </footer>
    </template>
  </template>
</section>
</template>

<style scoped>
.business { font-size:14px; color:#273653; overflow-wrap:anywhere; min-width:0 }
header { margin-bottom:16px }
h4 { font-size:16px; margin:18px 0 10px }
nav { border-bottom:1px solid var(--line); margin-bottom:16px }
nav button { padding:9px 4px; border-bottom:2px solid transparent; color:#586780 }
nav .active { color:var(--blue); border-color:var(--blue); font-weight:600 }
article { display:grid; gap:9px; padding:16px 0; border-top:1px solid #e9edf3 }
p,small { line-height:1.65 }
small { color:#5b6b84; display:block; font-size:13px }
fieldset { margin:0; border:0; padding:0; min-width:0 }
form,fieldset { display:grid; gap:14px }
.grid { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,200px),1fr)); gap:12px }
label { display:grid; gap:6px; min-width:0 }
.tick { display:flex; align-items:baseline; gap:6px }
textarea { resize:vertical }
.parameter { display:grid; grid-template-columns:minmax(0,2fr) minmax(100px,1fr) auto auto; gap:9px; align-items:center }
.field { width:100% }
.filters { margin:12px 0 }
.filters select { width:auto }
.filters input { flex-basis:240px }
.pill { color:#485f80; background:#eef3fb; font-size:12px; border-radius:5px; padding:3px 8px }
.pill.ok { color:#067354; background:#e5f8ef }
.pill.warn,.notice { color:#944d06; background:#fff4dc }
.notice,pre { border-radius:8px; padding:12px; margin:12px 0 }
pre { background:#f1f5fb; white-space:pre-wrap; max-height:260px; overflow:auto }
.empty { text-align:center; color:#64748b; padding:42px 0 }
.danger,[role="alert"] { color:#ae2e22 }
[role="alert"],p + .hrow,.tick + .hrow,pre + .hrow { margin:12px 0 }
article>.btn { justify-self:start }
footer { justify-content:flex-end }
@media(max-width:800px) {
  .business { padding:14px }
  .parameter { grid-template-columns:1fr minmax(0,1fr); padding:10px 0; border-top:1px solid #e2e8f0 }
  .filters select { width:100% }
  .btn { min-height:38px; padding:6px 10px }
}
</style>
