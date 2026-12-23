<script setup>
import { computed, onUnmounted, ref, watch } from 'vue'
import { projectApi, state, t } from './client'
import { downloadLog } from './downloadLog'
import LogPager from './LogPager.vue'
import './monitorLog.css'

const owner = computed(() => state.project?.role === 'owner')
const blank = () => ({ from:'', to:'', member_id:'', status:'' })
const filters = ref(blank()), members = ref([]), report = ref(null)
const busy = ref(false), error = ref(''), summary = ref(false)
const events = computed(() => ({ online:t('在线中','Online'), offline:t('已下线','Offline') }))
const methods = computed(() => ({
  manual:t('手动','Manual'), expiry:t('自动到期','Expired'),
  shift_changed:t('排班调整','Roster changed'), removed:t('成员移除','Member removed')
}))
const statuses = computed(() => ({
  ...events.value, ...methods.value, manual:t('手动下线','Manual sign-out')
}))
let applied = blank(), sequence = 0

function duration(seconds) {
  return [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
    .map(x => String(x).padStart(2, '0')).join(':')
}
function timestamp(value, zone) {
  if (!value) return t('未记录','Not recorded')
  return new Date(value).toLocaleString(t('zh-CN','en-GB'), {
    timeZone:zone, year:'numeric', month:'2-digit', day:'2-digit',
    hour:'2-digit', minute:'2-digit', second:'2-digit', hourCycle:'h23'
  })
}
function failed(e, fallback) {
  if (e.status === 401 || e.status === 403) {
    report.value = null
    members.value = []
    error.value = 'forbidden'
  } else error.value = e.status === 400 ? 'range' : fallback
}
async function load(page = 1, size = report.value?.page_size || 25) {
  const current = ++sequence
  busy.value = false
  error.value = ''
  if (!owner.value) return
  busy.value = true
  try {
    const out = await projectApi('/online-log?' + new URLSearchParams({...applied, page, size}))
    if (current !== sequence) return
    report.value = out
    if (!applied.from && !applied.to) {
      applied.from = out.from + 'T00:00'
      applied.to = out.to + 'T23:59'
      filters.value = {...applied}
    }
    const selected = members.value.find(m => m.member_id === applied.member_id)
    members.value = out.members
    if (selected && !out.members.some(m => m.member_id === selected.member_id)) members.value.push(selected)
  } catch(e) {
    if (current !== sequence) return
    report.value = null
    failed(e, 'load')
  } finally {
    if (current === sequence) busy.value = false
  }
}
function search() {
  applied = {...filters.value}
  load()
}
function reset() {
  report.value = null
  filters.value = blank()
  members.value = []
  summary.value = false
  search()
}
function inspect(id) {
  filters.value = {...applied, member_id:id}
  summary.value = false
  search()
}
async function download() {
  if (busy.value || !owner.value || !report.value?.total) return
  const current = ++sequence
  busy.value = true
  error.value = ''
  try {
    await downloadLog('online-log', new URLSearchParams({...applied, lang:state.lang}), () => current === sequence)
  } catch(e) {
    if (current === sequence) failed(e, 'export')
  } finally {
    if (current === sequence) busy.value = false
  }
}
watch([() => state.project?.id, owner, () => state.project?.timezone], reset, {immediate:true})
onUnmounted(() => sequence++)
</script>

<template>
  <section class="monitor-log presence">
    <p v-if="!owner || error === 'forbidden'" role="alert">{{t('仅项目管理员可查看在线日志。','Only project owners can view the online log.')}}</p>
    <template v-else>
      <form class="filters" @submit.prevent="search">
        <label>{{t('开始时间','Start time')}}<input class="field" v-model="filters.from" type="datetime-local" :disabled="busy" required></label>
        <label>{{t('结束时间','End time')}}<input class="field" v-model="filters.to" type="datetime-local" :min="filters.from" :disabled="busy" required></label>
        <label>{{t('成员','Member')}}<select class="field" v-model="filters.member_id" :disabled="busy">
          <option value="">{{t('所有成员','All members')}}</option>
          <option v-for="m in members" :key="m.member_id" :value="m.member_id">{{m.name}}</option>
        </select></label>
        <label>{{t('事件','Event')}}<select class="field" v-model="filters.status" :disabled="busy">
          <option value="">{{t('全部事件','All events')}}</option>
          <option v-for="(name,key) in statuses" :key="key" :value="key">{{name}}</option>
        </select></label>
        <div class="hrow">
          <button class="btn primary" :disabled="busy"><i class="ri-search-line"></i>{{t('查询','Search')}}</button>
          <button class="btn" type="button" @click="reset">{{t('重置','Reset')}}</button>
          <button class="btn" type="button" :disabled="busy || !report?.total" @click="download"
                  :title="t('导出上次查询的全部在线明细','Export all details from the last search')">
            <i class="ri-download-line"></i>{{t('导出','Export')}}
          </button>
        </div>
      </form>
      <div class="note">
        <span>{{t('按上线时的本地时间筛选，每行显示该次接待的最近变更和在线时长。','Filtered by local start time. Each row shows the latest change and online duration of a session.')}}</span>
        <span v-if="report">{{t('统计截至','As of')}} {{timestamp(report.as_of,report.zone)}} · {{report.zone}}</span>
      </div>
      <p v-if="error" class="message" role="alert">
        {{error === 'range' ? t('请选择不超过 366 天的有效时间范围。','Choose a valid range up to 366 days.') :
          error === 'export' ? t('导出失败，请重试。','Export failed. Try again.') : t('无法读取日志，请重试。','Could not load the log. Try again.')}}
      </p>
      <div v-if="report?.total" class="hrow stats">
        <span>{{t('成员','Members')}} {{report.summary.length}} · {{t('在线次数','Sessions')}} {{report.total}} · {{t('在线中','Active')}} {{report.active}} · {{t('总时长','Duration')}} {{duration(report.seconds)}}</span>
        <button class="btn" type="button" :disabled="busy" @click="summary=!summary">
          {{summary ? t('上下线明细','Session details') : t('成员汇总','Member summary')}}
        </button>
      </div>
      <div class="records" :aria-busy="busy">
        <table v-if="summary && report?.total" :aria-label="t('成员汇总','Member summary')">
          <thead><tr><th>{{t('成员','Member')}}</th><th>{{t('上线次数','Sessions')}}</th><th>{{t('进行中','Active')}}</th><th>{{t('总时长','Duration')}}</th><th></th></tr></thead>
          <tbody><tr v-for="x in report.summary" :key="x.member_id">
            <td class="member">{{x.name}}</td><td>{{x.sessions}}</td><td>{{x.active}}</td><td>{{duration(x.seconds)}}</td>
            <td><button class="btn" @click="inspect(x.member_id)" :disabled="busy">{{t('明细','Details')}}</button></td>
          </tr></tbody>
        </table>
        <table v-else :aria-label="t('在线日志','Online log')">
          <thead><tr>
            <th>{{t('成员','Member')}}</th><th>{{t('事件','Event')}}</th><th>{{t('更新方式','Update method')}}</th>
            <th>{{t('更新时间','Updated at')}}</th><th>{{t('状态持续时长','Status duration')}}</th>
          </tr></thead>
          <tbody><tr v-for="x in report?.items" :key="x.id">
            <td class="member">{{x.member_name}}</td>
            <td :class="{online:x.event === 'online'}">{{events[x.event]}}</td>
            <td>{{methods[x.update_method] || t('未记录','Not recorded')}}</td>
            <td>{{timestamp(x.updated_at,x.zone)}}<small>{{x.zone}}</small></td>
            <td>{{duration(x.seconds)}}<small>
              {{x.partial_start ? t('仅统计迁移后','Tracked since migration') : t('上线','Started')}} · {{timestamp(x.started_at,x.zone)}}
            </small></td>
          </tr></tbody>
        </table>
      </div>
      <p class="message" v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
      <p class="message" v-else-if="report && !report.total" role="status">{{t('未找到符合条件的在线记录','No matching sessions')}}</p>
      <LogPager v-if="!summary && report?.total" :total="report.total" :page="report.page" :size="report.page_size" :busy="busy" @load="load" />
    </template>
  </section>
</template>

<style scoped>
.stats { justify-content:space-between; margin:0 0 12px; font-size:13px; color:#526279 }
.online { color:#087d52 }
</style>
