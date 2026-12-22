<script setup>
import { computed, ref, watch } from 'vue'
import { state, t, projectApi } from './client'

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
async function load(page = 1) {
  const id = ++epoch
  busy.value = false
  error.value = ''
  if (!owner.value) return
  busy.value = true
  try {
    const result = await projectApi('/audit?' + params() + '&size=' + size.value + '&page=' + page)
    if (id === epoch) data.value = result
  } catch(e) {
    if (id !== epoch) return
    data.value = null
    error.value = e.status === 400 ? 'range' : 'load'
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
    const response = await fetch('/api/projects/'+state.project.id+'/audit/export?'+params(), {credentials:'same-origin'})
    if (!response.ok || !response.headers.get('Content-Type')?.startsWith('text/csv')) throw new Error()
    const blob = await response.blob()
    if (id !== epoch || !owner.value) return
    const link = document.createElement('a')
    link.download = 'audit.csv'
    link.href = URL.createObjectURL(blob)
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href),5000)
  } catch {
    if (id === epoch) error.value = 'export'
  } finally {
    if (id === epoch) busy.value = false
  }
}
watch([() => state.project?.id,owner,zone,() => state.lang],reset,{immediate:true})
</script>

<template>
  <section class="card audit">
    <p v-if="!owner" role="alert">{{t('仅项目管理员可查看操作日志。','Only project owners can view operation logs.')}}</p>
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
          <button class="btn primary" :disabled="busy">{{t('查询','Search')}}</button>
          <button class="btn" type="button" @click="reset">{{t('重置','Reset')}}</button>
        </div>
      </form>
      <div class="hrow summary">
        <span>{{zone}} · {{t('仅记录已提交的操作，未采集失败请求、IP 或原始参数。','Only committed changes are logged. Failed requests, IPs and raw parameters are unavailable.')}}</span>
        <button type="button" class="btn" :disabled="busy || !data?.total" @click="download"><i class="ri-download-line"></i>{{t('导出查询结果','Export results')}} CSV</button>
      </div>
      <p role="alert" v-if="error">{{error==='range'?t('请检查起止时间。','Check the date range.'):error==='export'?t('导出失败，请重试。','Export failed. Try again.'):t('无法读取日志，请重试。','Could not load the log. Try again.')}}</p>
      <div class="scroll" :aria-busy="busy">
        <table :aria-label="t('操作日志','Operation log')">
          <thead><tr>
            <th>{{t('操作人','Actor')}}</th><th>{{t('分类','Category')}}</th><th>{{t('操作','Action')}}</th>
            <th>{{t('详情','Details')}}</th><th>{{t('结果','Result')}}</th><th>{{t('时间','Time')}}</th>
          </tr></thead>
          <tbody><tr v-for="(item,i) in data?.items" :key="i">
            <td>{{item.name}}</td><td>{{item.category}}</td><td>{{item.label}}</td><td>{{item.detail || '—'}}</td>
            <td>{{t('已提交','Committed')}}</td><td>{{formatter.format(new Date(item.at))}}</td>
          </tr></tbody>
        </table>
      </div>
      <p role="status" v-if="busy">{{t('处理中…','Working…')}}</p>
      <p role="status" v-else-if="data && !data.total">{{t('暂无符合条件的日志','No matching records')}}</p>
      <footer v-if="data?.total" class="hrow">
        {{t('共 '+data.total+' 条',data.total+' records')}}
        <select class="field" :disabled="busy" :aria-label="t('每页条数','Rows per page')" v-model.number="size" @change="load(1)">
          <option v-for="n in [20,50,100]" :key="n" :value="n">{{n}} {{t('条/页','per page')}}</option>
        </select>
        <button class="btn" :disabled="busy || data.page===1" @click="load(data.page-1)">{{t('上一页','Previous')}}</button>
        {{data.page}} / {{Math.ceil(data.total/size)}}
        <button class="btn" :disabled="busy || data.page*size>=data.total" @click="load(data.page+1)">{{t('下一页','Next')}}</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.audit { min-width:0; color:#334155; font-size:14px }
.filters { display:flex; align-items:end; flex-wrap:wrap; gap:14px 12px }
label { display:grid; gap:6px; font-size:13px; color:#526279; max-width:100% }
label .field { min-width:120px; max-width:224px }
.summary { margin:18px 0 12px; justify-content:space-between; color:#637186; font-size:13px }
.scroll { overflow:auto }
table { width:100%; text-align:left; border-collapse:collapse; white-space:nowrap }
th,td { border-bottom:1px solid #edf0f5; padding:13px 12px }
th { font-weight:500; background:#f6f8fb; color:#5f6d80 }
td:first-child { white-space:normal; overflow-wrap:anywhere; min-width:120px; max-width:230px }
footer { justify-content:flex-end; margin-top:16px }
p { text-align:center; padding:24px; color:#637186 }
[role="alert"] { color:#b12723 }
@media(max-width:600px) {
 .audit { padding:12px }
 label { width:100% }
 label .field { width:100%; min-width:0; max-width:none }
}
</style>
