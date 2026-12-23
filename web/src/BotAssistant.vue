<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { state, projectApi, t, toast } from './client.js'
import { botStatus } from './botStatus.js'

const props = defineProps({ item: Object, disabled: Boolean, plugin: Object })
const emit = defineEmits(['insert', 'change'])
const path = (props.plugin ? '/site-plugins/' + props.plugin.id : '') + '/conversations/' + props.item.id + '/bot'
const data = ref(null)
const busy = ref(false)
let request = 0
let timer
let alive = true
const description = computed(() => {
  const d = data.value
  if (d.paused) return t('已暂停，恢复后仅处理新来信', 'Paused. Resume for new messages only.')
  if (d.mode === 'auto' && props.item.assignee_id) return t('人工接待中，自动回复暂停', 'Assigned to an agent. Auto-reply is on hold.')
  if (d.status) return botStatus(d.status)
  return d.mode === 'auto' ? t('自动回复', 'Auto-reply') : t('仅生成候选', 'Drafts only')
})
async function refresh() {
  const n = ++request
  clearTimeout(timer)
  try {
    const current = await projectApi(path)
    if (!alive || n !== request) return
    data.value = current
    if (['pending', 'running'].includes(current.status)) timer = setTimeout(refresh, 3000)
  } catch {
    if (n === request) data.value = null
  }
}
async function action(type) {
  if (busy.value || props.disabled) return
  busy.value = true
  try {
    await projectApi(path, 'POST', { action: type, version: props.item.version, incoming_id: data.value.incoming_id })
    if (alive && type === 'pause') toast(t('已暂停。已提交的模型请求仍可能计费。', 'Paused. Calls already submitted may still be billed.'))
  } catch {
    if (alive) toast(t('会话已变化或操作未完成，请核对状态', 'The chat changed or the action failed. Check its status.'))
  } finally {
    if (alive) {
      emit('change')
      await refresh()
      busy.value = false
    }
  }
}
watch(() => [props.item.version, state.version], refresh, { immediate: true })
onBeforeUnmount(() => { alive = false; clearTimeout(timer) })
</script>

<template>
  <div class="assistant" v-if="data && data.mode !== 'off'">
    <div class="tools">
      <span aria-live="polite"><i class="ri-robot-2-line"></i> {{ description }}</span>
      <button v-if="data.status==='manual'" :disabled="busy || disabled" @click="action('generate')">
        {{ t('生成候选', 'Draft replies') }} · {{ data.price }} {{ t('积分', 'credits') }}
      </button>
      <button :disabled="busy || disabled" @click="action(data.paused ? 'resume' : 'pause')">
        {{ data.paused ? t('恢复机器人', 'Resume bot') : t('暂停机器人', 'Pause bot') }}
      </button>
    </div>
    <div v-if="data.replies.length" class="suggestions">
      <small>{{ t('点选后插入草稿，编辑确认后再发送。', 'Select a reply to edit it before sending.') }}</small>
      <button v-for="(body, i) in data.replies" :key="i" :disabled="busy || disabled" @click="emit('insert', { body })">
        <i class="ri-add-line"></i> {{ body }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.assistant{margin:5px 0;background:#f1f6ff;border-radius:8px;padding:6px 9px;font-size:12px;color:#365382;overflow-wrap:anywhere}
.tools{display:flex;align-items:center;flex-wrap:wrap;gap:5px 10px}
.tools span{margin-right:auto}
.tools i{color:#2563eb;font-size:14px}
button{color:#1556bf;font:inherit;padding:3px;background:none;border:0;cursor:pointer;text-align:left}
button:disabled{opacity:.6;cursor:wait}
.suggestions{display:grid;gap:5px;max-height:min(18dvh,160px);overflow:auto;margin-top:5px}
.suggestions small{font-size:12px}
.suggestions button{white-space:pre-wrap;background:white;color:#233e62;line-height:1.55;padding:6px 10px;border-radius:7px;overflow-wrap:anywhere;min-width:0}
.suggestions button:hover{color:#1255c0;box-shadow:inset 0 0 0 1px #93bffa}
</style>
