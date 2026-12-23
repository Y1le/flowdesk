<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, projectApi, formatTime, go, toast } from './client'
import ChatDialog from './ChatDialog.vue'

const owner = computed(() => state.project?.role === 'owner')
const data = ref(null), search = ref(''), group = ref('all')
const busy = ref(false), failed = ref(false), error = ref(''), confirm = ref('')
const draft = ref(null)
const names = computed(() => ({
  all: t('全部应用','All apps'), installed: t('已安装','Installed'),
  model: t('模型','Models'), bot: t('机器人','Bots'), language: t('语言服务','Language')
}))
const scopes = computed(() => ({
  'bot.reply': t('为机器人生成回复','Generate bot replies'),
  'tool.text': t('处理工具提交的文字','Process text sent by a tool'),
  'tool.voice': t('转写工具提交的音频','Transcribe audio sent by a tool')
}))
const checks = computed(() => ({
  settings_missing: t('请先保存配置。','Save the settings first.'),
  grants_missing: t('尚未选择权限。','No permissions selected.'),
  provider_missing: t('配置已保存，服务端尚未接入此应用。','Settings saved. No adapter is connected for this app.'),
  model_changed: t('项目模型已变更，请重新绑定。','The project model changed. Link it again.'),
  reference_unavailable: t('无法解析凭据引用，请联系管理员。','Credential reference unavailable. Contact your administrator.'),
  local_ready: t('本地配置可用，尚未验证外部服务。','Local settings are available. The external service is unverified.')
}))
const descriptions = computed(() => ({
  platform: t('使用项目积分模式下的模型。','Use the project model billed in credits.'),
  byok: t('引用项目中已配置的自带密钥模型。','Use the model linked to your own provider key.'),
  'coze-cn': t('绑定扣子国内工作区的智能体。','Link a bot in a Coze China workspace.'),
  'coze-global': t('绑定 Coze 国际工作区的智能体。','Link a bot in a Coze Global workspace.'),
  dify: t('将已发布的对话应用用于回复或文本处理。','Use a published chat app for replies or text processing.'),
  gptbots: t('指定 GPTBots 工作区中的机器人。','Select an agent from your GPTBots workspace.'),
  'openai-responses': t('为回复或文本工具指定 Responses 模型。','Select a Responses model for replies or text tools.'),
  'google-text': t('为翻译工具指定文字处理项目。','Select a cloud project for text translation.'),
  'google-voice': t('为转写工具指定语音处理项目。','Select a cloud project for audio transcription.')
}))
const guides = {'coze-cn':'coze', 'coze-global':'coze-global', dify:'dify', gptbots:'gptbots', 'openai-responses':'openai-assistant'}
const icons = {model:'cpu',bot:'robot-2',language:'translate-2'}
const model = computed(() => data.value?.project?.model)
const apps = computed(() => (data.value?.catalog || []).map(spec => {
  const install = data.value.project.installed[spec.id] || {state:'absent', version:0, grants:[]}
  const linked = ['platform','byok'].includes(spec.id)
  const outdated = linked && install.model_version > 0 &&
    (model.value?.version !== install.model_version || model.value?.mode !== spec.id)
  return {...spec, ...install, linked, outdated, title:t(spec.name_zh,spec.name_en)}
}))
const counts = computed(() => apps.value.filter(a => a.state !== 'absent').length)
const matches = computed(() => apps.value.filter(a => {
  const category = group.value === 'installed' ? a.state !== 'absent' : group.value === 'all' || group.value === a.group
  const text = [a.id,a.name_zh,a.name_en,descriptions.value[a.id]].join(' ').toLowerCase()
  return category && search.value.trim().toLowerCase().split(/\s+/).every(word => text.includes(word))
}))
const current = computed(() => apps.value.find(a => a.id === draft.value?.id))
const stale = computed(() => current.value && (current.value.version !== draft.value.version ||
  current.value.linked && model.value?.version !== draft.value.modelVersion))
const dirty = computed(() => {
  const d = draft.value, app = current.value
  return !!d.ref || d.target !== app.target || app.linked && model.value?.mode === app.id && app.model_version !== d.modelVersion ||
    app.grants.length !== d.grants.length || app.grants.some(g => !d.grants.includes(g))
})
function label(app) {
  if (app.outdated) return t('需重新绑定','Relink needed')
  if (app.state === 'absent') return t('未安装','Not installed')
  return app.state === 'enabled' ? t('已启用授权','Grant enabled') : t('已停用','Disabled')
}
function targetLabel(app) {
  if (app.group === 'language') return t('云项目 ID','Cloud project ID')
  if (app.id === 'openai-responses') return t('模型名称','Model name')
  if (app.id === 'dify') return t('应用 ID','Application ID')
  return t('机器人 ID','Bot ID')
}
function edit(app) {
  draft.value = {id:app.id, version:app.version, target:app.target, ref:'', grants:[...app.grants], modelVersion:model.value?.version}
  error.value = confirm.value = ''
}
function close() {
  if (!busy.value) draft.value = null
}

let revision = 0
async function load() {
  if (!owner.value || busy.value) return
  const id = ++revision
  try {
    const result = await projectApi('/appstore')
    if (id !== revision) return
    data.value = result
    failed.value = false
  } catch {
    if (id === revision) failed.value = true
  }
}
async function change(action, app = current.value) {
  if (!app || !owner.value || busy.value) return
  const id = ++revision
  const body = {version:draft.value?.version ?? app.version}
  if (action === 'save') {
    body.grants = draft.value.grants
    if (app.linked) body.model_version = draft.value.modelVersion
    else {
      body.target = draft.value.target
      body.credential_ref = draft.value.ref
    }
  }
  busy.value = true
  error.value = ''
  try {
    const result = await projectApi('/appstore/'+app.id+'/'+action,'POST',body)
    if (id !== revision) return
    data.value = result
    failed.value = false
    if (action === 'uninstall') {
      draft.value = null
      toast(t('已卸载并撤销授权','Uninstalled and revoked'))
    } else {
      edit(apps.value.find(a => a.id === app.id))
    }
  } catch (e) {
    if (id !== revision) return
    error.value = e.status === 409 ? t('配置已变化，请刷新并核对授权。','Configuration changed. Refresh and review access.') :
      e.status === 400 ? t('检查目标标识、凭据引用和权限。','Check the target, reference and permissions.') :
      t('操作未完成，请刷新后重试。','Action incomplete. Refresh before retrying.')
    if (!draft.value) toast(error.value)
  } finally {
    if (id === revision) {
      busy.value = false
      if (error.value) load()
    }
  }
}

watch([() => state.project?.id,owner], () => {
  revision++
  draft.value = data.value = null
  failed.value = busy.value = false
  search.value = ''
  group.value = 'all'
  load()
}, {immediate:true})
watch(() => state.version,load)
</script>

<template>
 <section v-if="owner" class="store">
  <div class="card tools">
   <header class="hrow">
    <h3 class="grow">{{ t('应用商店','App store') }}</h3>
    <label class="search"><i class="ri-search-line"></i>
     <input class="field" type="search" v-model="search" :aria-label="t('搜索应用','Search apps')" :placeholder="t('搜索应用','Search apps')">
    </label>
    <button class="btn" :disabled="busy" @click="load"><i class="ri-refresh-line"></i>{{ t('刷新','Refresh') }}</button>
   </header>
   <div class="filters">
    <button v-for="(name,key) in names" :key="key" :aria-pressed="group === key" @click="group=key">
     {{name}} <span v-if="key==='installed'">{{counts}}</span>
    </button>
   </div>
   <p class="muted">{{ t('启用只授予本项目所选权限。应用商店尚未接入外部服务，预检不会发送数据或产生费用。','Enabling grants selected permissions in this project. Store providers are offline. Local checks send no data and incur no fees.') }}</p>
  </div>
  <p v-if="failed" class="card danger" role="alert">{{t('读取失败，请刷新后重试。','Could not load the store. Refresh to retry.')}}</p>
  <p v-else-if="!data" class="card muted" role="status">{{t('加载中…','Loading…')}}</p>
  <div v-else-if="!matches.length" class="card empty">
   <p>{{ t('没有符合条件的应用','No matching apps') }}</p>
   <button class="btn" @click="search=''; group='all'">{{ t('显示全部应用','Show all apps') }}</button>
  </div>
  <div v-else class="catalog">
   <article class="card tile" v-for="app in matches" :key="app.id">
    <div class="hrow">
     <i :class="['icon',app.group,'ri-'+icons[app.group]+'-line']"></i>
     <div class="grow"><b>{{app.title}}</b><p class="muted">{{names[app.group]}}</p></div>
    </div>
    <p class="muted grow">{{descriptions[app.id]}}</p>
    <div class="hrow">
     <span class="status" :class="{enabled:app.state==='enabled' && !app.outdated}">{{ label(app) }}</span>
     <span class="muted grow" v-if="app.calls || app.state!=='absent'">{{t('调用','Calls')}} {{app.calls}}</span>
     <button v-if="app.state==='absent'" class="btn primary" :disabled="busy" @click="change('install',app)">{{t('安装','Install')}}</button>
     <button v-else class="btn" :disabled="busy" @click="edit(app)">{{t('管理','Manage')}}</button>
    </div>
   </article>
  </div>
  <ChatDialog v-if="current" :title="current.title" @dismiss="close">
   <div class="detail">
    <div class="hrow">
     <strong class="grow">{{ label(current) }}</strong>
     <button v-if="guides[current.id]" class="blue" :disabled="busy" @click="go('/settings/help/'+guides[current.id])">{{ t('接入教程','Setup guide') }} ↗</button>
    </div>
    <p class="muted">{{t('仅限项目','Project')}} · {{state.project.name}} · {{t('版本','Version')}} {{current.version}}</p>
    <div class="stats">
     <div><small>{{t('累计调用','Calls')}}</small><b>{{current.calls}}</b></div>
     <div><small>{{t('用量单位','Units')}}</small><b>{{current.units}}</b></div>
     <div><small>{{t('本地预检','Local checks')}}</small><b>{{current.checks}}</b></div>
    </div>
    <p v-if="current.last_used" class="muted">{{t('最近调用','Last used')}} · {{formatTime(current.last_used)}}</p>
    <p v-if="error" class="danger" role="alert">{{error}}</p>
    <div v-if="stale" class="notice">
     <p>{{t('其他人已更新设置。重新载入后再操作。','Settings changed. Reload before editing.')}}</p>
     <button class="btn" @click="current.state==='absent' ? close() : edit(current)">{{t('重新载入','Reload')}}</button>
    </div>
    <template v-else-if="confirm">
     <p class="notice">{{confirm==='uninstall' ? t('卸载会清除本项目的应用设置、授权和凭据引用。历史用量会保留。','Uninstalling clears settings, grants and credential references. Usage history is retained.') : t('撤销会停用应用并清除设置、权限和凭据引用。','Revoking disables the app and clears settings, grants and credential references.')}}</p>
     <div class="hrow">
      <button class="btn danger" :disabled="busy" @click="change(confirm)">{{confirm==='uninstall' ? t('确认卸载','Confirm uninstall') : t('确认撤销','Confirm revocation')}}</button>
      <button class="btn" :disabled="busy" @click="confirm=''">{{t('取消','Cancel')}}</button>
     </div>
    </template>
    <template v-else>
     <form class="detail" @submit.prevent="change('save')">
      <template v-if="current.linked">
       <p v-if="model?.mode===current.id" class="notice">{{t('项目模型','Project model')}} · {{model.provider}} · {{model.model}}</p>
       <p v-else class="notice">{{t('请先在 AI 员工页面设置对应的项目模型和付费方式。','Select the matching model and billing mode on the AI staff page first.')}}</p>
       <button type="button" class="btn" :disabled="busy" @click="go('/ai-agent/employee')">{{t('项目模型设置','Project model settings')}} ↗</button>
      </template>
      <template v-else>
       <label>{{targetLabel(current)}}
        <input class="field" v-model.trim="draft.target" required maxlength="64" autocomplete="off" :disabled="busy" :placeholder="t('只填标识，不填网址或密钥','ID only, no URL or key')">
       </label>
       <label>{{t('凭据引用','Credential reference')}}
        <input class="field" v-model.trim="draft.ref" autocomplete="off" :required="!current.has_ref" maxlength="35" :disabled="busy" :placeholder="current.has_ref?t('已保存，留空沿用','Saved. Leave blank to reuse'):'ref:sales'">
        <small class="muted">{{t('仅填服务端别名，如 ref:sales。请勿输入密钥。','Use a server alias such as ref:sales. Never enter a key.')}}</small>
       </label>
      </template>
      <fieldset :disabled="busy">
       <legend>{{t('允许的操作','Allowed actions')}}</legend>
       <label v-for="scope in current.scopes" :key="scope" class="hrow">
        <input type="checkbox" v-model="draft.grants" :value="scope">{{scopes[scope]}}
       </label>
      </fieldset>
      <p v-if="dirty && current.state==='enabled'" class="muted">{{t('保存后授权将暂停，需重新启用。','Saving will pause access until you enable it again.')}}</p>
      <div class="hrow">
       <button class="btn primary" :disabled="busy || !dirty || current.linked && model?.mode!==current.id">{{t('保存设置','Save settings')}}</button>
       <button type="button" class="btn" :disabled="busy || !!dirty" @click="change('check')">{{t('本地预检','Run local check')}}</button>
       <button v-if="current.state==='enabled'" type="button" class="btn" :disabled="busy" @click="change('disable')">{{t('停用','Disable')}}</button>
       <button v-else type="button" class="btn" :disabled="busy || !!dirty || current.outdated || !current.grants.length" @click="change('enable')">{{t('启用授权','Enable grant')}}</button>
      </div>
     </form>
     <p v-if="current.last_check" class="notice" role="status">{{formatTime(current.checked_at)}} · {{checks[current.last_check]}}</p>
     <p class="muted">{{t('启用授权不会连接服务商。预检仅检查本地配置。','Enabling a grant does not connect the provider. Checks run locally.')}}</p>
     <div class="hrow">
      <button v-if="current.target" class="btn danger" :disabled="busy" @click="confirm='revoke'">{{t('撤销授权','Revoke access')}}</button>
      <button class="btn danger" :disabled="busy" @click="confirm='uninstall'">{{t('卸载','Uninstall')}}</button>
     </div>
    </template>
   </div>
  </ChatDialog>
 </section>
 <div v-else class="card">{{t('仅项目管理员可访问','Project owners only')}}</div>
</template>

<style scoped>
.store,.catalog,.detail,.tools,.tile,.empty{display:grid;gap:14px;min-width:0;overflow-wrap:anywhere}
.catalog{grid-template-columns:repeat(auto-fit,minmax(min(100%,260px),1fr))}
.tools,.tile{padding:17px}
.tile{display:flex;flex-direction:column}
.tile b{font-size:16px}
.tile button{margin-left:auto}
.tile .grow,.detail .grow{min-width:0}
.search{position:relative;max-width:100%}
.search i{position:absolute;left:10px;top:9px;color:#64748b}
.search .field{width:240px;padding-left:32px}
.filters{display:flex;gap:6px;flex-wrap:wrap}
.filters button,.status{background:#f1f5f9;color:#475569;border-radius:8px;padding:6px 10px;font-size:13px}
.filters button[aria-pressed=true]{background:#e8f1ff;color:#174cb8;font-weight:600}
.filters span{margin-left:3px}
.status{font-size:12px;padding:4px 8px}
.icon{display:grid;place-items:center;border-radius:12px;width:44px;height:44px;background:#e9f1ff;color:#2563eb;font-size:23px}
.icon.bot{color:#7844ba;background:#f1ebfe}
.icon.language,.enabled{color:#087760;background:#e4f8f1}
.empty{justify-items:center;padding-block:44px}
.detail{gap:12px;line-height:1.5}
.detail form>label{display:grid;gap:5px;min-width:0}
fieldset{margin:0;padding:8px 12px;border:1px solid var(--line);border-radius:10px;min-width:0}
legend{padding:0 5px;font-weight:600}
fieldset label{min-height:32px}
fieldset input{accent-color:var(--blue);margin:0}
.stats{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}
.stats div,.notice{border-radius:9px;padding:9px;background:#f2f6fc;color:#475569;font-size:13px}
.stats b{display:block;color:#1e293b;font-size:17px}
.danger{color:#b42318}
@media(max-width:560px){
 .tools,.tile{padding:14px}
 .search{flex:1 0 100%;order:3}
 .search .field{width:100%}
 .btn{min-height:38px}
 .filters button{min-height:36px}
}
</style>
