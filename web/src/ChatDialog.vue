<script setup>
import { ref, onMounted, onBeforeUnmount } from 'vue'
import { t } from './client.js'

defineProps({ title: String })
const emit = defineEmits(['dismiss'])
const dialog = ref()
onMounted(() => dialog.value.showModal())
onBeforeUnmount(() => dialog.value.close())
</script>

<template>
  <dialog ref="dialog" :aria-label="title" class="chat-dialog"
          @click.self="emit('dismiss')" @cancel.prevent="emit('dismiss')">
    <div class="inner">
      <div class="dialog-bar">
        <strong>{{ title }}</strong>
        <button type="button" :aria-label="t('关闭', 'Close')" @click="emit('dismiss')"><i class="ri-close-line"></i></button>
      </div>
      <slot/>
    </div>
  </dialog>
</template>

<style scoped>
.chat-dialog{border:none;padding:0;border-radius:14px;margin:auto;width:min(450px,94vw);max-height:90dvh;color:#1e293b;box-shadow:0 12px 60px #0f172a25;font-size:14px}
.chat-dialog::backdrop{background:#0f172a5c}
.inner{padding:20px}
.dialog-bar{display:flex;align-items:center;justify-content:space-between;font-size:17px;line-height:28px;margin-bottom:18px;gap:12px}
.dialog-bar button{background:none;border:none;color:#64748b;padding:1px 4px;font-size:21px;cursor:pointer}
.dialog-bar button:hover{color:#2563eb}
</style>
