<script setup>
import { state } from './client'
import WebsiteBot from './WebsiteBot.vue'
import ChannelBot from './ChannelBot.vue'
</script>

<template>
 <div class="bot-channels">
  <WebsiteBot v-if="state.project?.role==='owner'"/>
  <ChannelBot/>
 </div>
</template>

<style scoped>
.bot-channels{display:grid;grid-template-columns:minmax(0,1fr);gap:18px;align-content:start}
</style>
