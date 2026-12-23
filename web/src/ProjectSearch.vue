<script setup>
import {computed,onMounted,ref,watch} from 'vue'
import {t} from './client'
import {searchProject} from './nav'

const props=defineProps({contacts:{type:Array,required:true}})
const emit=defineEmits(['navigate','chat','usage'])
const input=ref(),list=ref(),query=ref(''),selected=ref(0)
const results=computed(()=>searchProject(query.value,props.contacts))
watch(results,()=>{selected.value=0;if(list.value)list.value.scrollTop=0})
function choose(result){
 if(!result)return
 if(result.contact)emit('chat',result.contact)
 else if(result.action)emit(result.action)
 else emit('navigate',result.path)
}
function keydown(event){
 if(event.isComposing||!results.value.length)return
 if(event.key==='Enter'){
  event.preventDefault()
  choose(results.value[selected.value])
 }else if(event.key==='ArrowDown'||event.key==='ArrowUp'){
  event.preventDefault()
  const size=results.value.length
  selected.value=(selected.value+(event.key==='ArrowDown'?1:-1)+size)%size
  list.value.children[selected.value].scrollIntoView({block:'nearest'})
 }
}
onMounted(()=>input.value.focus())
</script>

<template>
 <h3 id="search-title">{{t('搜索当前项目','Search project')}}</h3>
 <input ref="input" class="field wide" v-model="query" :placeholder="t('搜索菜单或联系人','Pages or contacts')" role="combobox" aria-autocomplete="list" aria-controls="search-results" aria-labelledby="search-title" aria-expanded="true" :aria-activedescendant="results.length?'result-'+selected:undefined" @keydown="keydown">
 <div id="search-results" class="results" ref="list" role="listbox" aria-labelledby="search-title">
  <button v-for="(result,index) in results" :key="result.path||result.action||result.contact.id" :id="'result-'+index" class="pick" role="option" tabindex="-1" :aria-selected="index===selected" @click="choose(result)" @mousemove="selected=index">
   <i :class="'ri-'+result.icon+'-line'"></i><span>{{result.label}}</span><small>{{result.hint}}</small>
  </button>
 </div>
 <p class="muted" v-if="!results.length" role="status">{{t('没有匹配结果','No results')}}</p>
</template>

<style scoped>
.results{overflow:auto;max-height:46dvh;overscroll-behavior:contain}
.pick[aria-selected="true"]{background:#e7efff;color:var(--blue)}
.pick small{white-space:nowrap}
</style>
