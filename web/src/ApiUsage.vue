<script setup>
import {ref,onMounted} from 'vue'
import {projectApi,t} from './client'

const apps=ref([]),loading=ref(true),failed=ref(false)
async function refresh(){
 loading.value=true
 failed.value=false
 try{
  apps.value=(await projectApi('/open-platform')).items
 }catch{
  failed.value=true
 }finally{
  loading.value=false
 }
}
onMounted(refresh)
</script>

<template>
 <h3>{{t('API 调用上限','API usage limits')}}</h3>
 <p class="muted">{{t('每个应用每分钟最多查询 120 次。以下为最近一分钟的调用次数。','Each app can make up to 120 reads per minute. Counts cover the past minute.')}}</p>
 <p v-if="loading" class="muted" role="status">{{t('加载中…','Loading…')}}</p>
 <p v-else-if="failed" role="alert">{{t('无法读取用量，请重试。','Could not load usage. Try again.')}}</p>
 <p v-else-if="!apps.length" class="muted">{{t('此项目还没有开放平台应用。','This project has no open platform apps.')}}</p>
 <div v-else v-for="app in apps" :key="app.id" class="usage">
  <span>{{app.name}}</span><b>{{app.usage}} / 120</b>
  <progress :aria-label="app.name" :value="app.usage" max="120"></progress>
 </div>
 <button class="btn" :disabled="loading" @click="refresh">{{t('刷新','Refresh')}}</button>
</template>

<style scoped>
.usage{display:grid;grid-template-columns:1fr auto;gap:6px;margin-bottom:16px;overflow-wrap:anywhere}
progress{width:100%;grid-column:1/-1;accent-color:var(--blue)}
</style>
