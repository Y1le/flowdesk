<script setup>
import {ref,computed,watch,onBeforeUnmount} from 'vue'
import {state,projectApi,t,go,toast} from './client'
import {hosted,official} from './channels'
import ChatDialog from './ChatDialog.vue'

const usage=ref(null),pending=ref(false),error=ref(false),benefits=ref(false)
const owner=computed(()=>state.project.role==='owner')
const links=computed(()=>[
 [t('成员数','Team members'),'members','/settings/team/members'],
 [t('官方通道','Official channels'),'official','/channels/overview'],
 [t('云托管号','Hosted accounts'),'hosted',owner.value?'/nurture/accounts':'/channels/overview'],
 [t('月活联系人','Monthly active contacts'),'active','/customer/list']
])
const groups=computed(()=>[
 {name:t('连接客户消息渠道','Connect messaging channels'),icon:'chat-smile-3',channels:official},
 {name:t('云托管账号','Hosted accounts'),icon:'cloud',channels:hosted}
])
let seq=0
async function load(){
 const n=++seq
 pending.value=true
 try{
  const r=await projectApi('/home/usage')
  if(n===seq){usage.value=r;error.value=false}
 }catch{if(n===seq){error.value=true;usage.value=null}}
 finally{if(n===seq)pending.value=false}
}
function launch(channel){
 if(channel===official[0])return go('/channels/plugin')
 if([hosted[0],hosted[1]].includes(channel)&&owner.value)return go('/nurture/accounts')
 if(channel===official[5]&&owner.value)return go('/marketing/sms')
 state.channelFocus={project:state.project.id,name:channel[0]}
 go('/channels/overview')
}
async function copy(){
 try{await navigator.clipboard.writeText(state.project.id);toast(t('已复制项目编号','Project ID copied'))}
 catch{toast(state.project.id)}
}
watch(()=>[state.project.id,state.version],load,{immediate:true})
onBeforeUnmount(()=>seq++)
</script>
<template>
<div class="welcome-layout">
 <div class="guide-area">
  <header>
   <h2>👋 {{t('你好，欢迎使用','Welcome to')}} <span>FlowDesk</span></h2>
   <p>{{t('成员席位和渠道接入免费开放。把官网、WhatsApp、LINE 等渠道的客户消息汇集到同一个工作台。','Seats and channel setup are free. Bring website chat, WhatsApp and LINE conversations into one workspace.')}}</p>
   <div class="hrow">
    <button class="btn primary" @click="go('/channels/overview')">{{t('立即接入渠道','Connect a channel')}} <i class="ri-arrow-right-line"></i></button>
    <button class="btn" @click="go('/chat')">{{t('进入聊天','Open inbox')}}</button>
   </div>
  </header>
  <section v-for="group in groups" :key="group.name">
   <h3><i :class="'ri-'+group.icon+'-line'"></i>{{group.name}}</h3>
   <div class="directory">
    <button v-for="channel in group.channels" :key="channel[0]" @click="launch(channel)">
     <i :class="'ri-'+channel[2]+'-line'" :style="{color:channel[3],background:channel[3]+'12'}"></i>
     <span>{{t(channel[0],channel[1])}} <sup v-if="channel[5]">Beta</sup>
      <small>{{channel===official[0]?t('网站实时聊天插件','Web chat widget'):channel[4]||t('个人账号授权接入','Authorized personal account')}}</small>
     </span>
     <i class="ri-arrow-right-s-line"></i>
    </button>
   </div>
  </section>
  <section v-if="owner">
   <h3><i class="ri-apps-line"></i>{{t('配套增长工具','Growth tools')}}</h3>
   <div class="hrow">
    <button class="btn" @click="go('/channels/proxy_manage')">{{t('代理管理','Proxy management')}}</button>
    <button class="btn" @click="go('/settings/team/appstore')">{{t('应用商店','App store')}}</button>
    <button class="btn" @click="go('/marketing/diversion')">{{t('分流链接','Routing links')}}</button>
   </div>
  </section>
 </div>
 <aside>
  <section>
   <div class="hrow"><h3 class="grow">{{state.project.name}}</h3><button :aria-label="t('复制项目编号','Copy project ID')" @click="copy"><i class="ri-file-copy-line"></i></button></div>
   <p class="muted">{{state.project.timezone}}</p>
   <div class="plan"><i class="ri-vip-crown-2-line"></i> {{t('免费版','Free')}} · {{t('永久有效','No expiry')}}</div>
   <div class="hrow"><b class="grow">{{t('当前免费权益','Free benefits')}}</b><button class="blue" @click="benefits=true">{{t('查看免费权益','View details')}}</button></div>
   <button class="usage" v-for="[text,key,path] in links" :key="key" @click="go(path)">
    <span>{{text}}</span><span><strong>{{usage?.[key]??'—'}}</strong> / {{t('无限','Unlimited')}}</span>
   </button>
   <p v-if="error" role="alert">{{t('用量读取失败','Usage unavailable')}}</p>
   <button class="muted" :disabled="pending" @click="load"><i class="ri-refresh-line"></i> {{t('刷新用量','Refresh usage')}}</button>
  </section>
  <section>
   <h3>{{t('AI 助理积分','AI assistant credits')}}</h3>
   <div class="balance">{{state.balance.toLocaleString()}}</div>
   <button class="btn primary wide" @click="go('/settings/team/subscription')">{{owner?t('购买积分','Buy credits'):t('查看积分','View credits')}}</button>
  </section>
 </aside>
 <ChatDialog v-if="benefits" :title="t('当前免费权益','Free benefits')" @dismiss="benefits=false">
  <p>{{t('项目基础功能免费，成员数、渠道数和联系人不设套餐上限。第三方服务需另行授权，具体容量以服务商为准。','Core features are free. Plans do not cap team members, channels or contacts. Third-party capacity depends on each authorized provider.')}}</p>
  <p>{{t('月活按项目时区从本月 1 日起统计。每个渠道内对主动来信的客户去重，只统计可访问的渠道。','The project month starts at local midnight on the first day. Each accessible channel counts distinct contacts with inbound messages.')}}</p>
  <p>{{t('积分分项目计算。托管按实际用量每额度扣 1 积分，未使用额度按确认回执解冻。','Credits are project-specific. Hosting costs one credit per consumed unit. Unused credits are released when the receipt is confirmed.')}}</p>
 </ChatDialog>
</div>
</template>
<style scoped>
.welcome-layout{display:grid;grid-template-columns:minmax(0,1fr) 282px;gap:14px;margin-bottom:14px}
.guide-area,aside{display:flex;flex-direction:column;gap:14px;min-width:0}
header,section{padding:20px;background:white;border-radius:14px}
header{padding:26px;background:radial-gradient(ellipse at 100% 110%,#e3e7ff,transparent 65%),linear-gradient(96deg,#fff,#eff7ff)}
header p{margin:11px 0 18px;max-width:720px;color:#64748b;line-height:1.75}h2{font-size:22px}h2 span,h3 i,.balance{color:#265bee}
h3{font-size:16px;overflow-wrap:anywhere}h3 i{margin-right:8px}h3+.hrow,.directory{margin-top:14px}
.directory{display:grid;grid-template-columns:repeat(auto-fill,minmax(min(204px,100%),1fr));gap:10px}
.directory button{display:flex;align-items:center;gap:10px;border:1px solid #e9eef6;border-radius:10px;padding:13px 10px;text-align:left;font-weight:500}
.directory button:hover{border-color:#9fc2ff;background:#f4f9ff}
.directory span{flex:1}.directory small{display:block;margin-top:4px;color:#8693a6;font-weight:400;font-size:12px}.directory sup{color:#cb761b;font-size:10px}
.directory i:first-child{border-radius:10px;font-size:23px;padding:8px}.directory i:last-child{color:#97a7b6}
aside section{font-size:13px}.plan{margin:16px 0;padding:14px;border-radius:9px;background:#edf3ff;color:#225ae7;font-weight:600}
.usage{display:flex;align-items:center;justify-content:space-between;width:100%;padding:14px 0;gap:8px;border-bottom:1px solid #eff3f7}
.usage:hover{color:#265bee}.usage span+span{color:#8792a2}.usage strong{font-size:17px;color:#162743}
aside .muted{margin-top:9px}.balance{margin:14px 0;font-weight:650;font-size:28px}
p+p{margin-top:12px}
@media(max-width:1100px){.welcome-layout{display:flex;flex-direction:column}aside{display:grid;grid-template-columns:1fr 1fr}}
@media(max-width:620px){aside{display:flex}header,section{padding:14px}.directory{grid-template-columns:1fr 1fr;gap:6px}.directory button{align-items:flex-start;flex-direction:column;gap:5px}.directory i:last-child{display:none}.directory span{font-size:13px}}
</style>
