<script setup>
import { computed, onUnmounted, ref, watch } from 'vue'
import { state, t, projectApi } from './client'
import { downloadLog } from './downloadLog'
import LogPager from './LogPager.vue'
import './monitorLog.css'

const owner = computed(() => state.project?.role === 'owner')
const zone = computed(() => state.project?.timezone || 'UTC')
const formatter = computed(() => new Intl.DateTimeFormat(t('zh-CN','en-GB'), {
  year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23',timeZone:zone.value
}))
const blank = () => ({ from:'',to:'',member:'',category:'',q:'',result:'' })
const filters = ref(blank()), data = ref(null), size = ref(20), busy = ref(false), error = ref('')
let applied = blank(), epoch = 0
function params() {
  const q = new URLSearchParams({lang:state.lang})
  for (const [key,value] of Object.entries(applied)) if (value) q.set(key,value)
  return q
}
async function load(page = 1, pageSize = size.value) {
  const id = ++epoch
  busy.value = false
  error.value = ''
  if (!owner.value) return
  busy.value = true
  try {
    const result = await projectApi('/audit?' + params() + '&size=' + pageSize + '&page=' + page)
    if (id !== epoch) return
    data.value = result
    size.value = result.size
  } catch(e) {
    if (id !== epoch) return
    data.value = null
    error.value = e.status === 400 ? 'range' : e.status === 403 ? 'forbidden' : 'load'
  } finally {
    if (id === epoch) busy.value = false
  }
}
function search() {
  applied = {...filters.value,q:filters.value.q.trim()}
  load()
}
function reset() {
  filters.value = blank()
  data.value = null
  size.value = 20
  search()
}
async function download() {
  if (!owner.value || busy.value) return
  const id = ++epoch
  busy.value = true
  error.value = ''
  try {
    await downloadLog('audit', params(), () => id === epoch)
  } catch(e) {
    if (id !== epoch) return
    if (e.status === 401 || e.status === 403) {
      data.value = null
      error.value = 'forbidden'
    } else error.value = 'export'
  } finally {
    if (id === epoch) busy.value = false
  }
}
watch([() => state.project?.id,owner,zone,() => state.lang],reset,{immediate:true})
onUnmounted(() => epoch++)
</script>

<template>
  <section class="monitor-log audit">
    <p v-if="!owner || error==='forbidden'" role="alert">{{t('仅项目管理员可查看操作日志。','Only project owners can view operation logs.')}}</p>
    <template v-else>
      <form class="filters" @submit.prevent="search">
        <label>{{t('开始时间','Start time')}}<input class="field" type="datetime-local" v-model="filters.from"></label>
        <label>{{t('结束时间','End time')}}<input class="field" type="datetime-local" v-model="filters.to"></label>
        <label>{{t('成员','Member')}}<select class="field" v-model="filters.member">
          <option value="">{{t('全部成员','All members')}}</option>
          <option v-for="p in data?.actors" :key="p.id" :value="p.id">{{p.name}}</option>
        </select></label>
        <label>{{t('分类','Category')}}<select class="field" v-model="filters.category">
          <option value="">{{t('全部分类','All categories')}}</option>
          <option v-for="(title,key) in data?.categories" :key="key" :value="key">{{title}}</option>
        </select></label>
        <label>{{t('结果','Result')}}<select class="field" v-model="filters.result">
          <option value="">{{t('全部结果','All results')}}</option>
          <option value="success">{{t('已提交','Committed')}}</option>
          <option value="failure">{{t('失败（未记录）','Failed (not recorded)')}}</option>
        </select></label>
        <label>{{t('关键词','Keyword')}}<input class="field" type="search" v-model="filters.q" maxlength="120" :placeholder="t('成员或操作名称','Member or action')"></label>
        <div class="hrow">
          <button class="btn primary" :disabled="busy"><i class="ri-search-line"></i>{{t('查询','Search')}}</button>
          <button class="btn" type="button" @click="reset">{{t('重置','Reset')}}</button>
        </div>
      </form>
      <div class="note">
        <span>{{zone}} · {{t('仅显示已提交的操作。IP 为直连网段，可能指向代理。参数仅显示允许公开的值。','Committed changes only. Masked IPs may identify a proxy. Only approved parameters are shown.')}}</span>
        <button type="button" class="btn" :disabled="busy || !data?.total" @click="download"><i class="ri-download-line"></i>{{t('导出查询结果','Export results')}} CSV</button>
      </div>
      <p role="alert" v-if="error">{{error==='range'?t('请检查起止时间。','Check the date range.'):error==='export'?t('导出失败，请重试。','Export failed. Try again.'):t('无法读取日志，请重试。','Could not load the log. Try again.')}}</p>
      <div class="records" :aria-busy="busy">
        <table :aria-label="t('操作日志','Operation log')">
          <thead><tr>
            <th>{{t('成员','Member')}}</th><th>{{t('操作','Action')}}</th><th>{{t('请求','Request')}}</th>
            <th>IP</th><th>{{t('结果','Result')}}</th><th>{{t('参数','Parameters')}}</th><th>{{t('时间','Time')}}</th>
          </tr></thead>
          <tbody><tr v-for="(item,i) in data?.items" :key="i">
            <td class="member">{{item.name}}</td>
            <td>{{item.label}}<small>{{item.category}}<template v-if="item.detail && !item.params"> · {{item.detail}}</template></small></td>
            <td class="request" :class="{muted:!item.request}">{{item.request || t('未记录','Not recorded')}}</td>
            <td :class="{muted:!item.ip}">{{item.ip || t('未记录','Not recorded')}}</td>
            <td>{{t('已提交','Committed')}}</td>
            <td :class="{muted:!item.params}">{{item.params || (item.request ? t('已隐藏','Hidden') : t('未记录','Not recorded'))}}</td>
            <td><time :datetime="item.at">{{formatter.format(new Date(item.at))}}</time></td>
          </tr></tbody>
        </table>
      </div>
      <p role="status" v-if="busy">{{t('处理中…','Working…')}}</p>
      <p role="status" v-else-if="data && !data.total">{{t('暂无符合条件的日志','No matching records')}}</p>
      <LogPager v-if="data?.total" :total="data.total" :page="data.page" :size="data.size" :busy="busy" @load="load" />
    </template>
  </section>
</template>

<style scoped>
.request { white-space:normal; min-width:152px; max-width:285px; overflow-wrap:anywhere }
p { text-align:center; padding:24px; color:#637186 }
</style>
