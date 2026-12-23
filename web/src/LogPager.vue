<script setup>
import { t } from './client'

defineProps({ total:Number, page:Number, size:Number, busy:Boolean })
defineEmits(['load'])
</script>

<template>
  <footer class="hrow">
    <span>{{ t('共 ' + total + ' 条', total + ' records') }}</span>
    <select class="field" :aria-label="t('每页条数', 'Rows per page')" :value="size" :disabled="busy"
            @change="$emit('load', 1, Number($event.target.value))">
      <option v-for="n in [10,20,25,50,100]" :key="n" :value="n">{{n}} {{t('条/页','per page')}}</option>
    </select>
    <button class="btn" :disabled="busy || page <= 1" @click="$emit('load', page - 1, size)">{{ t('上一页', 'Previous') }}</button>
    <span>{{ page }} / {{ Math.ceil(total / size) }}</span>
    <button class="btn" :disabled="busy || page * size >= total" @click="$emit('load', page + 1, size)">{{ t('下一页', 'Next') }}</button>
  </footer>
</template>

<style scoped>
footer { justify-content:flex-end; margin-top:16px; font-size:13px }
@media(max-width:640px) { footer { justify-content:center } }
</style>
