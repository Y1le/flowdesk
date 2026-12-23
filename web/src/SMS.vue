<script setup>
import { computed,ref,watch } from 'vue'
import { state,t,projectApi,formatTime } from './client'

const owner=computed(()=>state.project?.role==='owner')
const providers=computed(()=>({twilio:'Twilio',messagebird:'MessageBird',vonage:'Vonage',telnyx:'Telnyx',custom:t('自定义短信渠道','Custom SMS channel')}))
const labels=computed(()=>({
  draft:t('可发送','Eligible'),suppressed:t('已退订','Opted out'),queued:t('待发送','Queued'),sending:t('发送中','Sending'),
  accepted:t('服务商已接收','Accepted'),delivered:t('送达','Delivered'),failed:t('失败','Failed'),unknown:t('待核对','Unknown')
}))
const reasons=computed(()=>({
  rejected:t('请求被拒','Rejected'),authorization:t('管理员授权失效','Authorization revoked'),
  invalid_number:t('号码无效','Invalid number'),unreachable:t('无法送达','Unreachable'),blocked:t('被拦截','Blocked'),provider:t('服务商返回失败','Provider failure')
}))
const empty=()=>({items:[],templates:[],available:false,total:0,suppressed:0})
const data=ref(empty()), draft=ref(null), detail=ref(null), page=ref(1), filter=ref(''), template=ref('')
const phone=ref(''), mode=ref(''), busy=ref(false), error=ref(''), notice=ref(''), confirmed=ref(false)
const numbers=computed(()=>draft.value?.list.split(/[\n,，;；]+/).map(v=>v.trim()).filter(Boolean)||[])
const normalized=computed(()=>numbers.value.map(n=>n.replace(/[ ()-]/g,'').replace(/^00/,'+')))
const invalid=computed(()=>normalized.value.filter(n=>!/^\+[1-9]\d{6,14}$/.test(n)).length)
const duplicates=computed(()=>normalized.value.length-new Set(normalized.value).size)
const matches=computed(()=>detail.value?.recipients.filter(row=>!filter.value||row.state===filter.value)||[])
const eligible=computed(()=>detail.value?.recipients.filter(row=>row.state==='draft').length||0)
let epoch=0
function close(){
  mode.value=phone.value=filter.value=template.value=error.value=''
  draft.value=detail.value=null
  confirmed.value=false
}
async function run(fn){
  if(!owner.value||busy.value)return
  const id=epoch
  busy.value=true
  error.value=notice.value=''
  try{await fn(()=>epoch===id)}
  catch(e){
    if(epoch!==id)return
    error.value=e.status===403?t('缺少项目或短信账号授权。','Project or sender access denied.'):
      e.status===409?t('草稿已变更或没有可发送的号码，请刷新。','Draft changed or no recipients eligible. Refresh and try again.'):
      e.status===503?t('服务商未接入。','Provider unavailable.'):
      e.status===400?t('请检查号码、授权确认和正文。','Check numbers, consent and message text.'):
      t('请求未完成，请刷新核对。','Request incomplete. Refresh to check the result.')
  }finally{if(id===epoch)busy.value=false}
}
async function load(valid,next=1){
  const res=await projectApi('/sms?page='+next)
  if(!valid())return
  data.value=res
  page.value=next
  close()
}
function reset(){
  epoch++
  busy.value=false
  data.value=empty()
  close()
  run(load)
}
function edit(row){
  close()
  notice.value=''
  draft.value=row?{id:row.id,version:row.version,title:row.title,body:row.body,provider:row.provider,list:row.recipients.map(r=>r.phone).join('\n')}:
    {request_id:crypto.randomUUID(),title:'',body:'',provider:'twilio',list:''}
  mode.value='edit'
}
function fill(){
  const preset=data.value.templates.find(v=>v.id===template.value)
  if(preset)draft.value.body=preset.body
}
function inspect(row,action='detail'){
  run(async valid=>{
    const res=await projectApi('/sms/'+row.id)
    if(!valid())return
    close()
    if(action==='edit'&&!res.submitted){edit(res);return}
    detail.value=res
    mode.value=action==='delete'&&!res.submitted?'delete':'detail'
  })
}
function save(){
  if(!confirmed.value||invalid.value||!numbers.value.length||numbers.value.length>500)return
  const {id,list,...body}=draft.value
  run(async valid=>{
    await projectApi('/sms'+(id?'/'+id:''),id?'PATCH':'POST',{...body,numbers:numbers.value,consent_confirmed:true})
    if(!valid())return
    notice.value=t('已保存草稿及批次授权，未发送短信。','Draft and consent saved. No messages sent.')
    await load(valid)
  })
}
function confirmAction(){
  run(async valid=>{
    if(mode.value==='stop'){
      await projectApi('/sms/suppress','POST',{phone:phone.value})
      if(valid())notice.value=t('已在本项目排除此号码。','Number suppressed in this project.')
    }else if(mode.value==='delete'){
      await projectApi('/sms/'+detail.value.id,'DELETE',{version:detail.value.version})
    }else if(mode.value==='detail'&&confirmed.value&&data.value.available){
      await projectApi('/sms/'+detail.value.id+'/submit','POST',{version:detail.value.version,confirmed:true})
    }
    if(valid())await load(valid)
  })
}
watch([()=>state.project?.id,owner],reset,{immediate:true})
</script>

<template>
  <section class="card sms">
    <header class="hrow">
      <h3>{{t('短信营销','SMS marketing')}}</h3>
      <template v-if="owner">
        <button class="btn" :disabled="busy" @click="reset">{{t('刷新','Refresh')}}</button>
        <template v-if="!mode">
          <button class="btn" :disabled="busy" @click="mode='stop';notice=''">{{t('登记退订','Record opt-out')}} · {{data.suppressed}}</button>
          <button class="btn primary" :disabled="busy" @click="edit()"><i class="ri-add-line"></i>{{t('新建短信','New campaign')}}</button>
        </template>
      </template>
    </header>
    <p v-if="!owner" role="alert">{{t('仅项目管理员可管理短信营销。','Only project owners can manage SMS campaigns.')}}</p>
    <template v-else>
      <p v-if="!data.available" class="note">{{t('短信服务尚未接入。可管理草稿和退订记录，不会发送短信或扣费。','No provider connected. Manage drafts and opt-outs without sending messages or incurring charges.')}}</p>
      <p role="alert" v-if="error">{{error}}</p>
      <p role="status" v-if="notice">{{notice}}</p>
      <form v-if="mode==='edit'" @submit.prevent="save">
        <fieldset :disabled="busy">
          <div class="grid">
            <label>{{t('活动名称','Campaign name')}}<input class="field" v-model="draft.title" required maxlength="120"></label>
            <label>{{t('服务商','Provider')}}<select class="field" v-model="draft.provider">
              <option v-for="(title,key) in providers" :key="key" :value="key">{{title}}</option>
            </select></label>
          </div>
          <label>{{t('从项目群发模板复制正文','Copy from a project broadcast template')}}
            <select class="field" v-model="template" @change="fill">
              <option value="">{{t('直接输入','Write a message')}}</option>
              <option v-for="v in data.templates" :key="v.id" :value="v.id">{{v.title}}</option>
            </select>
          </label>
          <label>{{t('短信正文','Message')}} · {{Array.from(draft.body).length}} / 1600
            <textarea class="field" v-model="draft.body" rows="5" maxlength="1600" required></textarea>
          </label>
          <small>{{t('请将模板变量替换为固定文本，不要输入验证码或密钥。','Replace placeholders with plain text. Do not include access codes or secrets.')}}</small>
          <label>{{t('导入号码，每行一个，含国际区号','Phone numbers, one per line with country code')}}
            <textarea class="field" v-model="draft.list" rows="6" placeholder="+12025550101" required @input="confirmed=false"></textarea>
          </label>
          <div class="hrow">
            <span>{{t('输入','Entered')}} {{numbers.length}} / 500</span>
            <span>{{t('重复','Duplicates')}} {{duplicates}}</span>
            <span :class="{danger:invalid}">{{t('格式错误','Invalid')}} {{invalid}}</span>
          </div>
          <label class="tick"><input type="checkbox" v-model="confirmed" required>
            {{t('我确认本批次所有号码已授权接收营销短信。系统记录确认人和时间，自动去重并排除已退订号码。','I confirm marketing consent for this entire batch. My identity and confirmation time will be recorded. Duplicates and opted-out numbers are excluded.')}}
          </label>
          <footer class="hrow">
            <button class="btn" type="button" @click="close">{{t('取消','Cancel')}}</button>
            <button class="btn primary" :disabled="invalid>0 || !confirmed || !numbers.length || numbers.length>500 || Array.from(draft.body).length>1600">{{t('确认导入并保存草稿','Confirm import and save draft')}}</button>
          </footer>
        </fieldset>
      </form>
      <form v-else-if="mode" @submit.prevent="confirmAction">
        <template v-if="mode==='stop'">
          <label>{{t('退订号码','Opt-out number')}}<input type="tel" v-model="phone" required class="field" placeholder="+12025550101"></label>
          <p>{{t('此操作会排除本项目所有服务商中尚未投递的该号码。此处不能撤销。','This number will be excluded from pending and future sends across all project providers. This cannot be undone here.')}}</p>
        </template>
        <template v-else-if="mode==='delete'">
          <b>{{t('确认删除草稿','Delete draft')}} · {{detail.title}}</b>
          <p>{{t('清除草稿正文及号码，保留批次授权记录。','Message and numbers will be removed. Batch confirmation history is retained.')}}</p>
        </template>
        <template v-else>
          <b>{{detail.title}} · {{providers[detail.provider]}}</b>
          <p class="body">{{detail.body}}</p>
          <p>{{t('确认人','Confirmed by')}} {{detail.batch.confirmed_by}} · {{formatTime(detail.batch.confirmed_at)}} · {{state.project.timezone}}</p>
          <small>{{t('批次','Batch')}} {{detail.batch.id}} · {{t('导入','Imported')}} {{detail.batch.imported_count}} · {{t('去重后','Unique')}} {{detail.batch.unique_count}}</small>
          <label>{{t('按结果筛选','Filter recipients')}}
            <select class="field" v-model="filter"><option value="">{{t('全部号码','All numbers')}}</option>
              <option v-for="(label,key) in labels" :key="key" :value="key">{{label}}</option>
            </select>
          </label>
          <div class="records">
            <article v-for="row in matches" :key="row.id">
              <span>{{row.phone}}</span><span>{{labels[row.state]}} {{reasons[row.reason] || ''}}</span>
            </article>
          </div>
          <p v-if="!detail.submitted">{{t('可入队','Eligible')}} {{eligible}} · {{t('已排除','Excluded')}} {{detail.recipients.length-eligible}}</p>
          <label class="tick" v-if="!detail.submitted && data.available && eligible"><input type="checkbox" v-model="confirmed" required>{{t('确认提交上述号码，执行前将再次核对授权和退订状态。','Confirm submission. Authorization and opt-outs will be checked again before sending.')}}</label>
        </template>
        <footer class="hrow">
          <button class="btn" type="button" :disabled="busy" @click="close">{{t('返回','Back')}}</button>
          <button v-if="mode!=='detail'" class="btn primary" :disabled="busy">{{t('确认','Confirm')}}</button>
          <button v-else-if="!detail.submitted" class="btn primary" :disabled="!data.available || !confirmed || !eligible || busy">{{t('提交发送','Submit')}}</button>
        </footer>
      </form>
      <template v-else>
        <p v-if="!data.items.length && !busy && !error" class="empty">{{t('暂无短信活动','No SMS campaigns yet')}}</p>
        <article v-for="row in data.items" :key="row.id">
          <div>
            <b>{{row.title}}</b> · {{providers[row.provider]}} · {{row.submitted?t('已入队','Submitted'):t('草稿','Draft')}}
            <p>{{t('总数','Total')}} {{row.total}} · {{t('退订排除','Opted out')}} {{row.suppressed}}
              <template v-if="row.submitted"> · {{t('待发送','Queued')}} {{row.queued}} · {{t('已接收','Accepted')}} {{row.accepted}} · {{t('已送达','Delivered')}} {{row.delivered}} · {{t('失败','Failed')}} {{row.failed}} · {{t('待核对','Unconfirmed')}} {{row.uncertain}}</template>
              <template v-else> · {{t('可发送','Eligible')}} {{row.eligible}}</template>
            </p>
            <small>{{formatTime(row.updated_at)}}</small>
          </div>
          <div class="hrow">
            <button class="btn" :disabled="busy" @click="inspect(row)">{{t('详情','Details')}}</button>
            <template v-if="!row.submitted">
              <button class="btn" :disabled="busy" @click="inspect(row,'edit')">{{t('编辑','Edit')}}</button>
              <button class="btn danger" :disabled="busy" @click="inspect(row,'delete')">{{t('删除','Delete')}}</button>
            </template>
          </div>
        </article>
        <footer class="hrow" v-if="data.total>20">
          <button class="btn" :disabled="busy||page===1" @click="run(ok=>load(ok,page-1))">{{t('上一页','Previous')}}</button>
          {{page}} / {{Math.ceil(data.total/20)}}
          <button class="btn" :disabled="busy||page*20>=data.total" @click="run(ok=>load(ok,page+1))">{{t('下一页','Next')}}</button>
        </footer>
      </template>
      <p v-if="busy" role="status">{{t('处理中…','Working…')}}</p>
    </template>
  </section>
</template>
<style scoped>
.sms { font-size:14px; color:#34455d; overflow-wrap:anywhere; min-width:0 }
h3 { margin:0 auto 0 0 }
header { margin-bottom:16px }
p,small { color:#5c6d82; line-height:1.6 }
.note { padding:12px; background:#f2f6fd; border-radius:9px }
form { max-width:800px }
fieldset { margin:0; padding:0; border:0; min-width:0 }
.grid { display:grid; gap:0 14px; grid-template-columns:repeat(auto-fit,minmax(min(220px,100%),1fr)) }
label { display:grid; gap:6px; margin:14px 0; min-width:0 }
.tick { display:flex; align-items:baseline; line-height:1.6 }
textarea { resize:vertical }
article { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; padding:14px 0; border-top:1px solid #e8edf4 }
.records,.body { max-height:300px; overflow:auto }
.body { white-space:pre-wrap; color:#273855 }
.records article { padding:9px }
.empty { padding:36px 0; text-align:center }
footer { margin-top:18px; justify-content:flex-end }
.danger,[role="alert"] { color:#a42822 }
@media(max-width:640px){.sms{padding:13px}}
</style>
