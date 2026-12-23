<script setup>
import {computed,ref,watchPostEffect} from 'vue'
import {state,t,go} from './client'
import {pages,usageLink} from './nav'
import {subpaths} from './menu'

const props=defineProps({item:{type:Object,required:true}})
defineEmits(['usage'])
const list=ref()
const links=computed(()=>subpaths(props.item,state.menu).map(path=>pages[path]))
watchPostEffect(()=>{
 const buttons=list.value?.querySelectorAll('button[data-route]')
 const index=links.value.findIndex(link=>link.path===state.route)
 buttons?.[index]?.scrollIntoView({block:'nearest',inline:'nearest'})
})
</script>

<template>
 <nav v-if="links.length" class="subnav" ref="list" :aria-label="t(item.zh,item.en)">
  <strong>{{t(item.zh,item.en)}}</strong>
  <template v-for="(link,index) in links" :key="link.path">
   <small v-if="link.group.zh && link.group!==links[index-1]?.group">{{t(link.group.zh,link.group.en)}}</small>
   <button :data-route="link.path" :class="{chosen:link.path===state.route}" :aria-current="link.path===state.route?'page':undefined" @click="go(link.path)" :title="t(link.zh,link.en)">
    <i :class="'ri-'+link.icon+'-line'"></i>
    <span>{{t(link.zh,link.en)}}</span>
    <em v-if="link.path==='/automation'">{{t('测试版','Beta')}}</em>
   </button>
   <button v-if="link.path==='/settings/openapi'" @click="$emit('usage')">
    <i :class="'ri-'+usageLink.icon+'-line'"></i><span>{{t(usageLink.zh,usageLink.en)}}</span>
   </button>
  </template>
 </nav>
</template>

<style scoped>
.subnav{flex:none;width:216px;border-radius:14px;background:#ffffffe3;padding:12px 10px;min-height:0;overflow:auto;overscroll-behavior:contain}
strong,small{display:block;padding:0 12px;color:#72829b;font-weight:500}
strong{font-size:13px;line-height:26px;margin-bottom:4px}
small{font-size:12px;line-height:28px;margin-top:10px;color:#8593a9}
strong+small{margin-top:0}
button{display:flex;align-items:center;gap:10px;width:100%;height:38px;border-radius:9px;padding:0 12px;color:#44546b;text-align:left}
button i{font-size:16px;line-height:1;color:#677992}
button span{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
button:hover{background:#f0f5fe;color:var(--blue)}
button.chosen{background:#e7efff;color:var(--blue);font-weight:500}
button:is(.chosen,:hover) i{color:inherit}
button em{font-size:10px;font-style:normal;padding:2px 5px;color:#2063cf;border-radius:5px;background:#dfeaff;white-space:nowrap}
@media(max-width:960px){
 .subnav{display:flex;padding:5px;gap:3px;width:100%;overflow-x:auto;scrollbar-width:none}
 strong,small{display:none}
 button{flex:none;width:auto;white-space:nowrap;gap:6px;padding:0 10px;height:35px;font-size:13px}
}
</style>
