<script setup>
import {computed,ref,watch} from 'vue'
import {state,t,go} from './client'
import {allowed,titles} from './nav'
import {guides} from './guides'

const catalog=computed(guides)
const topic=computed(()=>state.route.split('/').at(-1))
const item=computed(()=>catalog.value[topic.value])
const labels=computed(titles)
const paths=computed(()=>Object.keys(catalog.value).map(id=>'/settings/help/'+id))
const position=computed(()=>paths.value.indexOf(state.route))
const key=computed(()=>['flow.help.v1',state.user.id,state.project.id,topic.value].join('.'))
const saved=ref(true),done=ref([])
watch(key,k=>{
 done.value=[]
 saved.value=true
 try{
  const ids=JSON.parse(localStorage.getItem(k)||'[]')
  if(Array.isArray(ids)) done.value=item.value.steps.map((_,i)=>i).filter(i=>ids.includes(i))
 }catch{saved.value=false}
},{immediate:true})
function setDone(ids){
 done.value=ids
 try{localStorage.setItem(key.value,JSON.stringify(ids));saved.value=true}
 catch{saved.value=false}
}
</script>
<template>
 <article class="guide card" :key="topic">
  <div class="trail">
   <span>{{t('接入指南','Setup guides')}} · {{position+1}} / {{paths.length}}</span>
   <span class="flag">{{item.url?t('待接入','Integration pending'):t('可在项目内调试','Project testing')}}</span>
  </div>
  <h2>{{labels[state.route]}}</h2>
  <p>{{item.summary}}</p>
  <p v-if="item.url" class="notice">{{t('在服务商处完成以下检查。勾选步骤只会记录进度，FlowDesk 不会连接账号或发送消息。','Complete these checks with the provider. Checkboxes only record progress. FlowDesk will not connect accounts or send messages.')}}</p>
  <div class="meter"><progress :max="item.steps.length" :value="done.length" :aria-label="t('完成进度','Progress')"></progress><b>{{done.length}} / {{item.steps.length}}</b></div>
  <ol>
   <li v-for="([title,detail,route],i) in item.steps" :key="i">
    <label><input type="checkbox" :checked="done.includes(i)" @change="setDone($event.target.checked?[...done,i]:done.filter(n=>n!==i))"><strong>{{i+1}}. {{title}}</strong></label>
    <p>{{detail}}</p>
    <button v-if="route && allowed(route)" class="link" @click="go(route)">{{t('打开','Open')}} {{labels[route]}} →</button>
   </li>
  </ol>
  <a v-if="item.url" :href="item.url" target="_blank" rel="noopener noreferrer">{{t('查看服务商官方文档','Read the official documentation')}} ↗</a>
  <div class="notes">
   <span role="status">{{saved?t('进度按账号和项目保存在此浏览器。','Progress is per account and project in this browser.'):t('浏览器存储不可用，进度仅在本页有效。','Storage unavailable. Progress lasts only on this page.')}}</span>
   <button class="link" :disabled="!done.length" @click="setDone([])">{{t('重置进度','Reset progress')}}</button>
  </div>
  <footer>
   <button v-if="position>0" class="btn" @click="go(paths[position-1])">← {{labels[paths[position-1]]}}</button>
   <button v-if="position+1<paths.length" class="btn next" @click="go(paths[position+1])">{{labels[paths[position+1]]}} →</button>
  </footer>
 </article>
</template>
<style scoped>
.guide{max-width:830px;margin:auto;line-height:1.65;overflow-wrap:anywhere}
.trail,.meter,.notes,footer{display:flex;gap:12px;align-items:center;justify-content:space-between;flex-wrap:wrap}
.trail,.notes{font-size:13px;color:#536681}
.flag{background:#edf4ff;color:#2157b5;border-radius:5px;padding:3px 10px}
h2{margin:18px 0 6px;line-height:1.3}
p{margin:4px 0;color:#516077}
.notice{margin-top:12px;background:#fff7e7;color:#875216;padding:10px 14px;border-radius:6px}
.meter{margin:20px 0 8px;font-size:13px}
progress{accent-color:#2868e6;height:10px;flex:1;min-width:0}
ol{padding:0;margin:0 0 14px;list-style:none}
li{padding:15px 0;border-bottom:1px solid #e4eaf1}
label{display:flex;align-items:flex-start;gap:10px;cursor:pointer}
input{accent-color:#2868e6;width:17px;height:17px;margin:4px 0 0;flex:none}
li p,li button{margin-left:27px}
.link,a{color:#165ac7;border:0;background:none;padding:4px 0;cursor:pointer;font-weight:500}
.link:disabled{opacity:.5;cursor:default}
.notes{margin:16px 0}
footer{border-top:1px solid #e4eaf1;padding-top:16px}
.next{margin-left:auto}
footer .btn{white-space:normal;height:auto}
@media(max-width:600px){.guide{padding:16px}.notes,footer{gap:6px}}
</style>
