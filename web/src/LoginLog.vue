<script setup>
import { computed, ref, watch } from 'vue'
import { projectApi, state, t } from './client'
import LogPager from './LogPager.vue'
import './monitorLog.css'

const owner = computed(() => state.project?.role === 'owner')
const zone = computed(() => state.project?.timezone || 'UTC')
const formatter = computed(() => new Intl.DateTimeFormat(t('zh-CN', 'en-GB'), {
  timeZone: zone.value, year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23'
}))
const modes = computed(() => ({
  login: t('密码登录', 'Password sign-in'),
  register: t('注册登录', 'Registration'),
  sandbox: t('体验登录', 'Sandbox sign-in')
}))
const platforms = computed(() => ({
  desktop: t('电脑', 'Desktop'), mobile: t('移动设备', 'Mobile'), other: t('其他', 'Other')
}))
const outcomes = computed(() => ({ success: t('成功', 'Success'), failure: t('失败', 'Failed') }))
const blank = () => ({ from: '', to: '', mode: '', member: '', q: '', result: '', platform: '' })
const fields = ref(blank())
const rows = ref([]), members = ref([])
const page = ref(1), size = ref(20), total = ref(0)
const loading = ref(false), error = ref('')
let applied = blank(), request = 0

async function load(next = 1, pageSize = size.value) {
  const id = ++request
  rows.value = []
  total.value = 0
  error.value = ''
  loading.value = false
  if (!owner.value) return
  if (applied.from && applied.to && applied.from > applied.to) {
    error.value = 'range'
    return
  }
  loading.value = true
  const params = new URLSearchParams({ page: next, size: pageSize })
  for (const [key, value] of Object.entries(applied)) if (value) params.set(key, value)
  try {
    const data = await projectApi('/login-log?' + params)
    if (request !== id) return
    members.value = data.members
    rows.value = data.items
    total.value = data.total
    page.value = data.page
    size.value = data.size
  } catch (e) {
    if (request !== id) return
    if (e.status === 403 || e.status === 401) members.value = []
    error.value = e.status === 400 ? 'range' : e.status === 403 ? 'forbidden' : 'request'
  } finally {
    if (request === id) loading.value = false
  }
}

function search() {
  applied = { ...fields.value, q: fields.value.q.trim() }
  load()
}
function reset() {
  fields.value = blank()
  size.value = 20
  search()
}
watch([() => state.project?.id, owner, zone], () => {
  members.value = []
  reset()
}, { immediate: true })
</script>

<template>
  <section class="monitor-log login-log">
    <p v-if="!owner || error === 'forbidden'" role="alert">{{ t('仅项目管理员可以查看登录日志。', 'Only project owners can view login logs.') }}</p>
    <template v-else>
      <form class="filters" @submit.prevent="search">
        <label>{{ t('开始时间', 'Start time') }}<input v-model="fields.from" type="datetime-local" class="field"></label>
        <label>{{ t('结束时间', 'End time') }}<input v-model="fields.to" type="datetime-local" class="field"></label>
        <label>{{ t('类型', 'Type') }}
          <select v-model="fields.mode" class="field">
            <option value="">{{ t('全部类型', 'All types') }}</option>
            <option v-for="(label, value) in modes" :key="value" :value="value">{{ label }}</option>
          </select>
        </label>
        <label>{{ t('成员', 'Member') }}
          <select v-model="fields.member" class="field">
            <option value="">{{ t('全部成员', 'All members') }}</option>
            <option v-for="m in members" :key="m.id" :value="m.id">{{ m.name }}</option>
          </select>
        </label>
        <label>{{ t('搜索', 'Search') }}
          <input v-model="fields.q" type="search" class="field" maxlength="64" :placeholder="t('成员姓名', 'Member name')">
        </label>
        <label>{{ t('登录结果', 'Result') }}
          <select v-model="fields.result" class="field">
            <option value="">{{ t('全部', 'All') }}</option>
            <option v-for="(label, value) in outcomes" :key="value" :value="value">{{ label }}</option>
          </select>
        </label>
        <label>{{ t('设备', 'Device') }}
          <select v-model="fields.platform" class="field">
            <option value="">{{ t('全部设备', 'All devices') }}</option>
            <option v-for="(label, value) in platforms" :key="value" :value="value">{{ label }}</option>
          </select>
        </label>
        <div class="hrow">
          <button class="btn primary" :disabled="loading"><i class="ri-search-line"></i>{{ t('查询', 'Search') }}</button>
          <button class="btn" type="button" @click="reset">{{ t('重置', 'Reset') }}</button>
        </div>
      </form>
      <div class="note">
        {{ t('项目时区', 'Project time zone') }} · {{ zone }}
        <span>{{ t('位置仅显示连接来源的脱敏网段，可能为代理地址。', 'Location shows a masked network prefix and may reflect a proxy.') }}</span>
      </div>
      <div class="records" :aria-busy="loading">
        <table :aria-label="t('登录日志', 'Login log')">
          <thead><tr>
            <th>{{ t('类型', 'Type') }}</th><th>{{ t('成员', 'Member') }}</th><th>{{ t('位置', 'Location') }}</th>
            <th>{{ t('设备', 'Device') }}</th><th>{{ t('时间', 'Time') }}</th>
          </tr></thead>
          <tbody>
            <tr v-for="(row, i) in rows" :key="i">
              <td>{{ modes[row.mode] }} <span class="outcome" :class="{ failed: row.result === 'failure' }">{{ outcomes[row.result] }}</span></td>
              <td class="member">{{ row.name }}</td>
              <td>{{ row.network || t('未记录', 'Not recorded') }}</td>
              <td>{{ platforms[row.platform] }}<template v-if="row.browser !== 'other'"> · {{ row.browser }}</template></td>
              <td><time :datetime="row.created_at">{{ formatter.format(new Date(row.created_at)) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-if="loading" role="status" class="message">{{ t('正在加载…', 'Loading…') }}</div>
      <div v-else-if="error" role="alert" class="message">
        <template v-if="error === 'range'">{{ t('请检查项目时区内的开始和结束时间。', 'Check the start and end times in the project time zone.') }}</template>
        <template v-else>{{ t('登录日志加载失败。', 'Unable to load login logs.') }} <button class="btn" @click="search">{{ t('重试', 'Retry') }}</button></template>
      </div>
      <div v-else-if="!rows.length" role="status" class="message">{{ t('暂无符合条件的登录记录', 'No matching login events') }}</div>
      <LogPager v-if="!loading && !error && total" :total="total" :page="page" :size="size" @load="load" />
    </template>
  </section>
</template>

<style scoped>
.outcome { font-size: 12px; border-radius: 5px; padding: 3px 7px; margin-left: 5px; background: #e9f9f2; color: #137853 }
.failed { background: #ffefeb; color: #b42e21 }
</style>
