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
.bot-channels{max-width:1190px;margin:0 auto}
.bot-channels>*{width:100%;min-width:0}
.bot-channels>*+*{margin-top:18px}
</style>
