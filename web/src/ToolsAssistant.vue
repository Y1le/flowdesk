<script>
import { t as tr } from './client'
export function toolNames(){
 return {
  candidates:tr('候选回复','Reply suggestions'),translate:tr('翻译','Translate'),rewrite:tr('改写','Rewrite'),
  correct:tr('纠错','Proofread'),summary:tr('会话摘要','Summary'),qc:tr('AI 质检','AI quality review'),
  tag:tr('客户标签建议','Tag suggestions'),image:tr('图片识别','Image recognition'),voice:tr('语音转写','Voice transcription')
 }
}
export function toolStates(){
 return {
  success:tr('已生成','Generated'),running:tr('处理中','Processing'),
  rejected:tr('服务拒绝，已解冻','Rejected, hold released'),
  unknown:tr('结果待核，保留冻结','Uncertain, hold retained'),
  superseded:tr('会话或授权已变更，已结算并丢弃结果','Context changed, charged and discarded')
 }
}
</script>
<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { state, t, projectApi, go } from './client'
import { clientID, chatError } from './chatCommon'
import ChatDialog from './ChatDialog.vue'

const props=defineProps({item:Object,history:Array,draft:String,locked:Boolean})
const emit=defineEmits(['insert'])
const names=computed(toolNames), statuses=computed(toolStates)
const config=ref(null),opened=ref(false),busy=ref(false),selected=ref(''),answer=ref(null),notice=ref(''),loadError=ref(false)
const language=ref(t('Chinese','English')),tone=ref('friendly'),fromDraft=ref(false),file=ref(null)
const path=computed(()=>'/conversations/'+props.item.id+'/ai-tools')
const latest=computed(()=>props.history.findLast(x=>x.kind==='incoming'||x.kind==='outgoing')?.id)
const needsDraft=computed(()=>['rewrite','correct'].includes(selected.value)||(selected.value==='translate'&&fromDraft.value))
const media=computed(()=>['image','voice'].includes(selected.value))
const cost=computed(()=>config.value?.mode==='byok'?t('自带密钥，供应商另计费','Own key, billed by provider'):config.value?.price+t(' 积分/次',' credits per call'))
const languages={English:'英语',Chinese:'中文',Spanish:'西班牙语',Japanese:'日语',French:'法语',German:'德语',Portuguese:'葡萄牙语',Arabic:'阿拉伯语',Korean:'韩语'}
let seq=0, attempted='',pending=null

function choose(k){
 selected.value=k
 answer.value=null
 notice.value=''
 file.value=null
}
async function refresh(){
 const token=++seq
 busy.value=false
 loadError.value=false
 try{
  const d=await projectApi(path.value)
  if(token!==seq)return
  if(d.version!==config.value?.version||d.latest!==config.value?.latest||d.session!==config.value?.session||!d.tools.includes(selected.value)){
   choose(d.tools[0]||'')
   pending=null
  }
  config.value=d
  if(!d.tools.length){opened.value=false;return}
  if(d.auto&&d.latest===latest.value&&attempted!==d.latest&&!opened.value&&!props.locked){
   attempted=d.latest
   choose('candidates')
   await generate(true)
  }
 }catch{
  if(token!==seq)return
  config.value=null
  opened.value=false
  loadError.value=true
 }
}
function onFile(e){
 const next=e.target.files[0]
 notice.value=''
 file.value=null
 if(!next)return
 if(!next.size||next.size>700*1024){notice.value=t('请选择不超过 700 KB 的文件。','Choose a file up to 700 KB.');return}
 file.value=next
}
async function generate(auto){
 if(busy.value||!config.value)return
 const token=seq,d=config.value,k=selected.value
 busy.value=true
 answer.value=null
 notice.value=''
 try{
  const input={version:d.version,tool:k,latest:d.latest,automatic:auto,confirmed:!auto}
  if(needsDraft.value)input.draft=props.draft
  if(k==='translate')input.language=language.value
  if(k==='rewrite')input.tone=tone.value
  if(media.value){
   const bytes=new Uint8Array(await file.value.arrayBuffer())
   if(token!==seq)return
   let raw=''
   for(let i=0;i<bytes.length;i+=8192)raw+=String.fromCharCode(...bytes.subarray(i,i+8192))
   input.media=btoa(raw)
  }
  const signature=JSON.stringify(input)
  if(pending?.signature!==signature)pending={signature,id:clientID()}
  const v=await projectApi(path.value,'POST',{...input,request_id:pending.id})
  if(token!==seq)return
  pending=null
  if(v.answer)answer.value=v.answer
  else notice.value=v.replayed&&v.status==='success'?t('已处理，结果未留存。再次手动生成将重新计费。','Already processed. Results are not stored. A new manual request costs another call.'):statuses.value[v.status]
 }catch(e){
  if(token!==seq)return
  const messages={
   'AI tools budget reached':'工具预算或调用次数已用完',
   'Insufficient project credits':'项目积分不足',
   'No eligible messages':'当前接待段没有可用的消息，请检查授权的消息范围',
   'Tool settings or conversation changed':'会话或设置已变化，请刷新',
   'Invalid media format':'文件格式有误',
   'Tool access denied':'无权使用此工具'
  }
  notice.value=messages[e.message]?t(messages[e.message],e.message):chatError(e)
 }finally{if(token===seq)busy.value=false}
}
function insert(text){
 if(props.locked||!text||!answer.value?.texts.includes(text))return
 emit('insert',text)
 opened.value=false
}
watch([()=>state.project?.id,()=>props.item.id,()=>props.item.version,latest],refresh,{immediate:true})
onBeforeUnmount(()=>seq++)
</script>
<template>
 <button v-if="config?.tools.length||loadError" type="button" class="trigger" :class="{ready:answer}" :title="loadError?t('重新加载','Retry'):t('AI 工具','AI tools')" @click="loadError?refresh():opened=true">
  <i class="ri-sparkling-line"></i> AI {{busy?'…':answer?'✓':notice||loadError?'!':''}}
 </button>
 <Teleport to="body">
  <ChatDialog v-if="opened&&config" :title="t('AI 工具','AI tools')" @dismiss="opened=false">
   <div class="assistant">
    <div class="options">
     <button v-for="k in config.tools" :key="k" type="button" class="btn" :class="{primary:k===selected}" :disabled="busy" @click="choose(k)">{{names[k]}}</button>
    </div>
    <small>{{config.host}} · {{config.model}} · {{cost}}</small>
    <template v-if="selected==='translate'">
     <select v-model="language" :disabled="busy" :aria-label="t('译为','Translate to')"><option v-for="(zh,en) in languages" :key="en" :value="en">{{t(zh,en)}}</option></select>
     <label><input type="checkbox" v-model="fromDraft" :disabled="busy">{{t('翻译回复草稿，取消则翻译本段最后一条来信','Translate draft instead of the last incoming message')}}</label>
    </template>
    <select v-if="selected==='rewrite'" v-model="tone" :disabled="busy" :aria-label="t('语气','Tone')">
     <option value="friendly">{{t('友好','Friendly')}}</option><option value="professional">{{t('专业','Professional')}}</option><option value="concise">{{t('精简','Concise')}}</option>
    </select>
    <p v-if="needsDraft" class="sample">{{draft||t('请先输入回复草稿。','Enter a reply draft first.')}}</p>
    <input v-else-if="media" :key="selected" type="file" :disabled="busy" :accept="selected==='image'?'image/jpeg,image/png':'audio/wav,audio/mpeg,audio/ogg'" @change="onFile">
    <small v-else-if="selected!=='translate'">{{t('仅使用本段最近的公开消息，最多 ','Only recent public session messages, up to ')}}{{config.history}}{{t(' 条。','.')}}
     <template v-if="selected==='candidates'">{{t('候选条数 ','Suggestions ')}}{{config.candidates}}</template>
    </small>
    <button type="button" class="btn primary" :disabled="busy||(media&&!file)||(needsDraft&&!draft.trim())" @click="generate(false)">
     {{busy?t('生成中…','Generating…'):t('确认生成','Confirm generation')}} · {{cost}}
    </button>
    <div v-if="notice" role="status">{{notice}} <button type="button" class="btn" :disabled="busy" @click="refresh">{{t('刷新','Refresh')}}</button></div>
    <template v-if="answer">
     <small v-if="answer.sources?.length">{{t('参考知识','References')}} · {{answer.sources.join(' · ')}}</small>
     <article v-for="(text,i) in answer.texts" :key="i">
      <p>{{text}}</p>
      <button v-if="!locked&&selected!=='summary'" type="button" class="btn" @click="insert(text)">{{draft?t('替换草稿，不发送','Replace draft without sending'):t('填入草稿，不发送','Insert draft without sending')}}</button>
     </article>
     <article v-if="answer.review">
      <b v-if="selected==='qc'">{{answer.review.score}} / 100 · {{answer.review.score>=80?t('建议通过','Suggested pass'):t('建议不通过','Suggested fail')}}</b>
      <p>{{answer.review.labels.join(' · ')||t('无匹配标签','No matching labels')}}</p>
      <p>{{answer.review.reason}}</p>
      <blockquote>{{answer.evidence}}</blockquote>
      <small>{{t('建议未写入。请人工核对。','Suggestion only. Review before applying manually.')}} · {{config.session}}</small>
      <button v-if="selected==='qc'" type="button" class="btn" @click="go('/customer/session-qc')">{{t('前往人工质检','Review manually')}}</button>
     </article>
    </template>
   </div>
  </ChatDialog>
 </Teleport>
</template>
<style scoped>
.trigger{background:none;border:0;cursor:pointer;color:#52647c;padding:5px 8px;border-radius:7px}
.trigger.ready{color:#1d4ed8;background:#eff6ff}
.assistant{display:grid;grid-template-columns:minmax(0,1fr);gap:12px;line-height:1.6;overflow-wrap:anywhere}
.options{display:flex;flex-wrap:wrap;gap:6px}
.assistant .btn{height:auto;white-space:normal;min-height:34px}
select{width:100%;border:1px solid #d6dfeb;border-radius:8px;background:white;padding:9px;font-size:16px}
input[type=checkbox]{width:16px;height:16px;margin-right:8px;vertical-align:middle}
article,.sample{border-radius:9px;padding:12px;background:#f4f7fb}
small{color:#65758b}p,blockquote{white-space:pre-wrap;margin:0 0 8px}blockquote{padding-left:9px;border-left:3px solid #aec4ef}
</style>
