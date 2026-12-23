<script setup>
import {computed,onMounted,ref} from 'vue'
import {t,projectApi,toast,failure,formatTime} from './client'
import {saveCsv} from './chatCommon'

const report=ref(null),busy=ref(false),page=ref(1),failed=ref(false)
const link=computed(()=>report.value?.code?location.origin+'/?ref='+report.value.code:'')
const headers=computed(()=>[t('时间','Time'),t('归因编号','Attribution'),t('对账编号','Reference'),t('类型','Type'),t('币种','Currency'),t('金额（最小单位）','Amount (minor units)')])
const kind=k=>k==='refund'?t('退款','Refund'):t('实付','Payment')
const short=id=>id.slice(0,10)
async function load(n=1){
 busy.value=true
 try{
  report.value=await projectApi('/referrals?page='+n)
  page.value=n
  failed.value=false
 }catch(e){report.value=null;failed.value=true;failure(e)}
 finally{busy.value=false}
}
async function change(enabled){
 if(busy.value)return
 if(report.value.enabled&&!confirm(t('当前链接将立即失效，已确认的归因会保留。继续吗？','The current link will stop working. Existing attributions remain. Continue?')))return
 busy.value=true
 try{
  await projectApi('/referrals','PUT',{version:report.value.version,enabled})
  await load()
 }catch(e){
  if(e.status===409){toast(t('链接已修改，已刷新','The link changed. Details refreshed.'));await load()}
  else failure(e)
 }finally{busy.value=false}
}
async function copy(){
 try{await navigator.clipboard.writeText(link.value);toast(t('邀请链接已复制','Invitation copied'))}
 catch{toast(t('请选择链接手动复制','Select and copy the link manually'))}
}
function download(){
 saveCsv('referrals-'+page.value,[headers.value,...report.value.entries.map(e=>[e.recorded,e.alias,e.reference,kind(e.kind),e.currency,e.amount])])
}
onMounted(()=>load())
</script>
<template>
<section class="card referral">
 <header><h2>{{t('分销','Referrals')}}</h2><button class="btn" :disabled="busy" @click="load(page)">{{t('刷新','Refresh')}}</button></header>
 <p class="muted">{{t('邀请新用户注册。对方确认后，首个项目计入邀请统计。这里只核对积分订单，暂不计算或支付佣金。','Invite new users. Their first project is attributed only with confirmation. Credit orders are reconciled without calculating or paying commissions.')}}</p>
 <p v-if="failed" role="alert">{{t('加载失败，请刷新重试','Unable to load. Please refresh.')}}</p>
 <p v-else-if="!report">{{t('正在加载…','Loading…')}}</p>
 <template v-else>
  <div class="panel">
   <div class="total"><span>{{t('已归因项目','Attributed projects')}}</span><strong>{{report.total}}</strong></div>
   <section>
    <h3>{{t('项目邀请链接','Project invitation')}}</h3>
    <p v-if="link" class="url">{{link}}</p>
    <p v-else>{{t('当前未开放新邀请。','New invitations are off.')}}</p>
    <div class="actions">
     <button class="btn primary" :disabled="busy" @click="link?copy():change(true)">{{link?t('复制链接','Copy link'):t('启用邀请','Enable invitations')}}</button>
     <button v-if="link" class="btn" :disabled="busy" @click="change(true)">{{t('更换链接','Rotate link')}}</button>
     <button v-if="link" class="btn" :disabled="busy" @click="change(false)">{{t('停用','Disable')}}</button>
    </div>
   </section>
  </div>
  <details v-if="report.recent.length"><summary>{{t('最近 20 个受邀项目','Latest 20 invited projects')}}</summary>
   <p v-for="r in report.recent" :key="r.alias"><code>{{r.alias}}</code> · {{formatTime(r.consent_at)}}</p>
  </details>
  <header><h3>{{t('积分订单对账','Credit reconciliation')}}</h3><button class="btn" :disabled="busy||!report.entries.length" @click="download">{{t('导出本页','Export page')}}</button></header>
  <p class="muted">{{t('只显示确认归因后已入账的实付与退款，使用各币种最小单位。同一订单的实付和退款共用对账编号。','Only posted payments and refunds after attribution are shown. Amounts are in currency minor units. A refund retains the original payment reference.')}}</p>
  <div v-for="r in report.currencies" :key="r.currency" class="line"><b>{{r.currency}}</b><span>{{t('实付','Paid')}} {{r.paid}}</span><span>{{t('退款','Refunded')}} {{r.refunded}}</span><b>{{t('净额','Net')}} {{r.net}}</b></div>
  <div class="tablewrap">
   <table><thead><tr><th v-for="h in headers" :key="h">{{h}}</th></tr></thead>
    <tbody><tr v-for="e in report.entries" :key="e.reference+e.kind"><td>{{formatTime(e.recorded)}}</td><td :title="e.alias">{{short(e.alias)}}</td><td>{{e.reference}}</td><td>{{kind(e.kind)}}</td><td>{{e.currency}}</td><td>{{e.amount}}</td></tr></tbody></table>
  </div>
  <p v-if="!report.entries.length" class="empty">{{t('暂无已入账记录','No posted transactions yet')}}</p>
  <div v-if="report.count>50" class="actions">
   <button class="btn" :disabled="busy||page<=1" @click="load(page-1)">{{t('上一页','Previous')}}</button>
   <span>{{page}} / {{Math.ceil(report.count/50)}}</span>
   <button class="btn" :disabled="busy||page*50>=report.count" @click="load(page+1)">{{t('下一页','Next')}}</button>
  </div>
 </template>
</section>
</template>
<style scoped>
.referral{height:100%;overflow:auto;font-size:14px;color:#293853;line-height:1.55;overflow-wrap:anywhere}
header,.actions,.line,.panel{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
h2,h3{margin:0 auto 0 0;font-size:19px}h3{font-size:16px}
.panel{background:#f1f6ff;border-radius:12px;padding:20px;margin:20px 0;gap:26px}.panel section{flex:1;min-width:min(220px,100%)}
.total{padding:8px 22px 8px 0;color:#3564b5}.total strong{display:block;font-size:32px}.url{user-select:all;color:#245fbc}
details{margin:20px 0}summary{cursor:pointer}.line{gap:24px;padding:10px 2px}.tablewrap{max-width:100%;overflow-x:auto;margin:12px 0}
table{width:100%;border-collapse:collapse;white-space:nowrap;text-align:left;font-size:13px}th,td{padding:11px;border-bottom:1px solid #e7edf3}th{background:#f6f8fb;color:#596d84}
.empty{text-align:center;color:#728198;padding:24px}
@media(max-width:650px){.referral{padding:14px}.panel{padding:14px;gap:10px}.actions .btn{white-space:normal;height:auto;min-height:32px}}
</style>
