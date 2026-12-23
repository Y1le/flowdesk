<script setup>
import {ref,computed} from 'vue'
import {state,t,go,toast} from './client'
import {subpaths} from './menu'
import ProxyManager from './ProxyManager.vue'
import {availableSections} from './nav'
import {official,hosted} from './channels'
const pages=computed(()=>subpaths(availableSections().flatMap(g=>g.items).find(i=>i.path==='/channels/overview'),state.menu))
const icons={'/channels/overview':['links','社媒','Social channels'],'/channels/plugin':['chat-3','网站客服','Website chat'],'/channels/proxy_manage':['global','代理管理','Proxy settings']}
const q=ref(''),selected=ref(null)
const localSite=['localhost','127.0.0.1','[::1]'].includes(location.hostname)
const widget=computed(()=>location.origin+'/widget/'+state.project.widget_key+'?lang='+state.lang)
const snippet=computed(()=>'<script defer src="'+location.origin+'/embed.js" data-key="'+state.project.widget_key+'" data-lang="'+state.lang+'"><'+'/script>')
const open=c=>{if(c===official[0])go('/channels/plugin');else selected.value=c}
const matches=items=>items.filter(c=>c.join(' ').toLowerCase().includes(q.value.trim().toLowerCase()))
async function copy(s){try{await navigator.clipboard.writeText(s);toast(t('已复制','Copied'))}catch{toast(t('请手动复制','Select and copy manually'))}}
</script>
<template>
<div class="channels">
 <aside class="channel-menu" v-if="pages.length">
  <h3>{{t('集成','Integrations')}}</h3>
  <template v-for="row in pages.filter(p=>p!=='/channels/proxy_manage').map(p=>[p,...icons[p]])" :key="row[0]">
  <p v-if="row[0]==='/channels/plugin'" class="group-title">{{t('已添加渠道','Connected channels')}}</p>
  <button :class="{chosen:state.route===row[0]}" @click="go(row[0])">
   <i :class="'ri-'+row[1]+'-line'"></i>{{t(row[2],row[3])}}<small v-if="row[0]==='/channels/plugin'">{{state.project.widget_enabled?1:0}}</small>
  </button>
  </template>
 </aside>
 <ProxyManager v-if="state.route==='/channels/proxy_manage'" :key="state.project.id"/>
 <section v-else class="bodypage">
  <template v-if="state.route==='/channels/overview'">
   <div class="banner">
    <div><h2>{{t('连接全球客户，从这里开始','Connect with customers everywhere')}}</h2>
    <p>{{t('将网站与社媒消息汇聚到同一个工作台。','Manage web and social conversations in one place.')}}</p>
    <button class="btn primary" @click="go('/channels/plugin')">{{t('接入网站客服','Set up website chat')}} <i class="ri-arrow-right-line"></i></button></div>
    <div class="orb"><img src="/brand.svg" width="90" alt=""><i class="ri-telegram-fill"></i><i class="ri-whatsapp-line"></i><i class="ri-mail-fill"></i></div>
   </div>
   <div class="hrow"><h3 class="grow">{{t('热门推荐','Recommended')}}</h3><button v-if="pages.includes('/channels/proxy_manage')" class="btn" @click="go('/channels/proxy_manage')"><i class="ri-global-line"></i>{{t('代理管理','Proxy management')}}</button><input v-model="q" class="field" :placeholder="t('搜索 32 个接入入口','Search 32 integrations')"></div>
   <div class="featured" v-if="!q">
    <button v-for="c in [hosted[0],hosted[1],official[0],official[1]]" :key="c[0]" @click="open(c)" :style="{'--hue':c[3]}">
     <i :class="'ri-'+c[2]+'-line'"></i><strong>{{t(c[0],c[1])}}</strong>
     <span>{{c===official[0]?t('嵌入网页的实时聊天客服插件','Live chat widget for your website'):c[4]||t('个人账号 · 授权托管','Authorized account hosting')}}</span>
     <em>{{c===official[0]?t('管理插件','Manage widget'):t('接入条件','Requirements')}} <i class="ri-arrow-right-s-line"></i></em>
    </button>
   </div>
   <template v-for="(list,i) of [official,hosted]" :key="i">
    <h3 class="hrow">{{i?t('云托管账号','Hosted accounts'):t('官方 API 渠道','Official API channels')}} · {{matches(list).length}}</h3>
    <p class="muted">{{i?t('仅通过授权服务商接入，当前尚未签约。','Available through authorized providers only. No provider configured.'):t('网站插件可测试。其他渠道待服务商配置及联调。','Website chat is available. Other channels await provider setup and validation.')}}</p>
    <div class="tiles">
     <button v-for="c in matches(list)" :key="c[0]" @click="open(c)">
      <i :class="'ri-'+c[2]+'-line'" :style="{color:c[3]}"></i>
      <span><strong>{{t(c[0],c[1])}} <small v-if="c[5]">Beta</small></strong><span class="muted">{{c===official[0]?state.project.widget_enabled?t('已启用','Enabled'):t('已关闭','Off'):t('待接入','Not connected')}}</span></span>
     </button>
    </div>
   </template>
  </template>
  <div v-else-if="state.route==='/channels/plugin'" class="card stacked">
   <h3>{{t('网站客服','Website chat')}} · {{state.project.name}}</h3>
   <p class="muted">{{state.project.widget_enabled?t('已启用。将代码放在网站页面的结束标签前。','Enabled. Place the script before the closing body tag.'):t('已关闭。请在系统设置中启用。','Disabled. Enable it in Settings.')}}</p>
   <label>{{t('访客链接','Visitor URL')}}<input class="field" readonly :value="widget" @click="$event.target.select()"></label>
   <div class="hrow"><button class="btn" @click="copy(widget)">{{t('复制链接','Copy link')}}</button><a v-if="state.project.widget_enabled" class="btn primary" target="_blank" rel="noopener" :href="widget">{{t('测试收发消息','Test chat')}}</a></div>
   <label>{{t('站点集成','Site installation')}}<textarea class="field" readonly rows="4" :value="snippet" @click="$event.target.select()"></textarea></label>
   <div class="hrow"><button class="btn" @click="copy(snippet)">{{t('复制代码','Copy script')}}</button><button class="btn" @click="go('/settings/team/system')">{{t('系统设置','Settings')}}</button></div>
   <p class="muted" v-if="localSite">{{t('当前地址仅限本机测试。对外嵌入需使用正式 HTTPS 域名。','This address is local. Use a public HTTPS domain for production.')}}</p>
  </div>

 </section>
 <div v-if="selected" class="shade modal" @click.self="selected=null">
  <div class="sheet">
   <button class="close-panel" @click="selected=null"><i class="ri-close-line"></i></button>
   <h3>{{t(selected[0],selected[1])}}</h3>
   <p>{{selected[4]||t('授权托管','Authorized hosting')}} · {{t('待接入','Not connected')}}</p>
   <p class="muted">{{t('需确认该地区的服务商授权、开发者应用、回调域名及测试账号。','Confirm provider authorization, a developer app, a callback domain and test accounts in the target region.')}}</p>
   <p class="muted">{{t('上线前需逐项验证账号归属、收发回执、权限撤销和重连。当前不会请求账号或发送消息。','Verify ownership, delivery, revocation and reconnection before launch. No external messages will be sent.')}}</p>
  </div>
 </div>
</div>
</template>
<style scoped>
.channels{display:flex;min-height:0;height:100%;border-radius:14px;overflow:hidden;background:#eaf0f6}
.channel-menu{width:210px;background:white;border-right:1px solid #edf0f4;padding:21px 10px;flex:none}.channel-menu h3{margin:0 10px 18px}
.group-title{color:#8791a1;margin:20px 10px 6px;font-size:12px}.channel-menu button{width:100%;display:flex;align-items:center;gap:9px;padding:12px;border-radius:8px;color:#475569}.channel-menu button.chosen,.channel-menu button:hover{color:#2563eb;background:#eff6ff}
.channel-menu small{margin-left:auto;background:#eef9ea;color:#4b9050;padding:3px 6px;border-radius:4px}
.bodypage{flex:1;min-width:0;overflow:auto;padding:28px clamp(18px,3vw,46px)}
.banner{background:linear-gradient(105deg,#cce4ff,#e9f6ff 47%,#b7d9ff);padding:25px 34px;border-radius:14px;display:flex;align-items:center;justify-content:space-between;overflow:hidden;margin-bottom:26px}
.banner h2{font-size:clamp(21px,2vw,32px);letter-spacing:-.5px;color:#102d55}.banner p{color:#43648b;margin:9px 0 15px}.orb{flex:none;width:148px;height:148px;display:grid;place-items:center;border-radius:50%;background:radial-gradient(circle at 35% 25%,white,#aad8ff 50%,#557de3);box-shadow:0 0 0 1px #fff,0 0 0 16px #c8e9ff,0 0 0 17px #fff9,0 0 0 40px #d2edff66;position:relative;margin-right:9%;transform:rotate(-8deg)}
.orb img{filter:drop-shadow(0 6px 6px #1257c54a)}.orb i{position:absolute;font-size:26px;padding:7px;background:white;border-radius:14px;box-shadow:0 6px 11px #4375cb33;right:-40px;top:10%;color:#30abed}
.orb i:nth-of-type(2){top:5%;left:-37px;right:auto;color:#0ac67c}.orb i:last-child{top:auto;bottom:-6%;right:-12px;color:#2763e9}
.bodypage .hrow h3,.bodypage>h3{padding-left:11px;border-left:3px solid #2563eb}
.featured,.tiles{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(190px,100%),1fr));gap:13px;margin:14px 0 26px}
.featured button,.tiles button{background:white;border-radius:12px;text-align:left;padding:17px;display:flex;align-items:flex-start;gap:12px;box-shadow:0 3px 8px #233c6610}
.featured button:hover,.tiles button:hover{box-shadow:0 5px 16px #204b8233}
.featured button{flex-direction:column;background:linear-gradient(120deg,var(--hue),color-mix(in srgb,var(--hue) 70%,#6dfae2));color:white;min-height:185px}
.featured button>i,.tiles button>i{font-size:29px}.featured strong{font-size:16px}.featured span{font-size:13px}.featured em{display:flex;align-items:center;gap:6px;font-style:normal;color:#2563eb;background:white;padding:6px 14px;border-radius:20px;margin-top:auto;font-size:12px}
.tiles{grid-template-columns:repeat(auto-fill,minmax(min(212px,100%),1fr))}.tiles strong{display:block;margin-bottom:4px}.tiles small{font-size:10px;color:#b7791f}.bodypage>h3{margin-bottom:10px}
@media(max-width:800px){.channels{flex-direction:column}.channel-menu{display:flex;width:100%;padding:5px;overflow:auto}.channel-menu h3,.group-title,.orb{display:none}.channel-menu button{width:auto;white-space:nowrap;padding:10px}.bodypage{padding:14px}.banner{padding:20px}.featured,.tiles{grid-template-columns:1fr 1fr}.featured button,.tiles button{padding:11px}.tiles button{flex-direction:column;gap:6px}}
</style>
