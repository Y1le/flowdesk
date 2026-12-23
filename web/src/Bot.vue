<script setup>
import { ref, watch } from 'vue'
import { state, projectApi, t } from './client'
import WebsiteBot from './WebsiteBot.vue'
import ChannelBot from './ChannelBot.vue'
const plugins = ref([])
const selected = ref('default')
const error = ref(false)
let request = 0
async function loadPlugins() {
  const n = ++request
  if (state.project?.role !== 'owner') return
  try {
    const data = await projectApi('/site-plugins')
    if (n !== request) return
    plugins.value = data.plugins
    error.value = false
    if (!plugins.value.some(p => p.id === selected.value)) selected.value = 'default'
  } catch {
    if (n === request) error.value = true
  }
}
watch(() => state.project?.id, () => {
  selected.value = 'default'
  plugins.value = []
  loadPlugins()
}, { immediate: true })
watch(() => state.version, loadPlugins)
</script>

<template>
 <div class="bot-channels">
  <template v-if="state.project?.role==='owner'">
   <div class="picker card" v-if="plugins.length>1 || error">
    <label>{{ t('网站插件','Website plugin') }}
     <select class="field" v-model="selected">
      <option v-for="p in plugins" :key="p.id" :value="p.id">{{ p.name }} {{ p.is_default ? t('（默认）','(default)') : p.site_url }}</option>
     </select>
    </label>
    <p>{{ t('每个插件单独授权并设置累计预算。新插件默认关闭，共用项目积分余额。','Authorize each plugin separately and set its own spending cap. New plugins start with the bot off. All use the project balance.') }}</p>
    <button v-if="error" class="btn" @click="loadPlugins">{{ t('重新加载插件','Reload plugins') }}</button>
   </div>
   <WebsiteBot :key="state.project.id+selected" :plugin="plugins.find(p => p.id === selected)" :plugin-id="selected"/>
  </template>
  <ChannelBot/>
 </div>
</template>

<style scoped>
.picker{display:flex;flex-wrap:wrap;align-items:center;gap:10px 20px}
.picker label{display:grid;gap:6px;max-width:100%;font-size:14px}
.picker select{width:min(100%,360px);min-width:0}
.picker p{flex:1 1 240px;margin:0;font-size:13px;line-height:1.6;color:#55657c}
.bot-channels{max-width:1190px;margin:0 auto}
.bot-channels>*{width:100%;min-width:0}
.bot-channels>*+*{margin-top:18px}
</style>
