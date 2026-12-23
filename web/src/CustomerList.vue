<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import { projectApi, t, state, go, toast } from './client'
import { saveCsv, statusName } from './chatCommon'
import ChatDialog from './ChatDialog.vue'

const root = '/customers'
const owner = computed(() => state.project?.role === 'owner')
const columns = [
 ['id','客户ID','Customer ID'],['name','姓名','Name'],['one_id','ONE ID','ONE ID'],
 ['external_id','社媒官方ID','Social ID'],['channel','社媒渠道','Channel'],['account','社媒账号信息','Account'],
 ['member','接待成员','Agent'],['email','邮箱','Email'],['phone','手机','Phone'],
 ['country','国家/地区','Country/region'],['city','城市','City'],['language','语言','Language'],
 ['tags','访客标签','Visitor tags'],['stage','生命周期','Lifecycle'],['group_name','群聊分组','Group category'],
 ['status','状态','Status'],['note','备注','Notes'],['created_at','创建时间','Created'],
 ['last_at','最后沟通时间','Last contact'],['reply_at','访客最后回复时间','Last visitor reply'],['tg_username','TG用户名','TG username']
]
const channelName = key => ({website:t('网站客服','Website'),whatsapp:'WhatsApp',whatsapp_api:'WhatsApp API',line:'LINE'})[key] || key
const status = key => ({
 received:t('已收信','Received'),accepted:t('已发送','Sent'),pending:t('待发送','Pending'),
 delivered:t('已送达','Delivered'),failed:t('发送失败','Failed'),unknown:t('待确认','Unconfirmed')
})[key] || statusName(key)
const dateFmt = computed(() => new Intl.DateTimeFormat(t('zh-CN','en-GB'),{
 timeZone:state.project?.timezone || 'UTC',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'
}))
function display(row,key) {
 const value = row[key]
 if (key === 'group_name') return value || (row.source_group ? t('未分组','Uncategorized') : '')
 if (!value) return ''
 if (key.endsWith('_at')) return dateFmt.value.format(new Date(value))
 if (key === 'channel') return channelName(value)
 if (key === 'account' && row.plugin_deleted) return value + t('（已删除）',' (deleted)')
 if (key === 'stage') return t(value,row.stage_en || value)
 if (key === 'status') return status(value)
 if (key === 'tags') return value.join(', ')
 return value
}

const freshFilters = () => ({from:'',to:'',q:'',tag:'',stage:'',chat:'',group:'',date:'created',account:'',member:'',country:'',city:'',language:'',status:'',channel:''})
const filter = ref(freshFilters()), applied = ref(''), advanced = ref(false), deleted = ref(false)
const empty = () => ({items:[],options:{accounts:[],members:[],groups:[],sources:[],stages:[],tags:[],statuses:[]},total:0,export:false})
const data = ref(empty()), options = computed(() => data.value.options)
const channels = computed(() => [...new Set(options.value.accounts.map(a => a.channel))])
const selected = ref([]), page = ref(1), size = ref(20), jump = ref(1)
const maxPage = computed(() => Math.max(1,Math.ceil(data.value.total / size.value)))
const pageNumbers = computed(() => {
 const start = Math.max(1,Math.min(page.value-2,maxPage.value-4))
 return Array.from({length:Math.min(5,maxPage.value)},(_,i)=>start+i)
})
const loading = ref(false), busy = ref(false), error = ref(''), locked = computed(() => loading.value || busy.value)
const manager = ref(false), groupName = ref(''), editing = ref(null), groupError = ref('')
const detail = ref(null), history = ref(null), historyLoading = ref(false)
const query = computed(() => new URLSearchParams(Object.entries({...filter.value,deleted:deleted.value?'1':''}).filter(([,v]) => v)).toString())
const dirty = computed(() => query.value !== applied.value)
let request = 0, generation = 0
function explain(e) {
 if (e.message === 'Narrow the selection') return t('最多导出 5000 条，请缩小筛选范围。','Filter to at most 5,000 customers.')
 if (e.message === 'Already exists') return t('分组名称已存在。','This group name is taken.')
 if (e.status === 403) return t('没有访问权限，请检查成员角色和渠道授权。','Access denied. Check your role and channel permissions.')
 if (e.status === 409) return t('记录已变更，请刷新后重试。','Records changed. Refresh and retry.')
 if (e.status === 400) return t('请检查日期和筛选条件。','Check dates and filters.')
 return t('请求失败，请重试。','Request failed. Please retry.')
}
function closeDetail() { detail.value = null; history.value = null; historyLoading.value = false }
async function load(index = page.value) {
 const seq = ++request
 loading.value = true
 error.value = ''
 try {
  const response = await projectApi(root+'?'+applied.value+'&size='+size.value+'&page='+index)
  if (seq !== request) return
  data.value = response
  if (index > maxPage.value) return load(maxPage.value)
  page.value = jump.value = index
  const keys = new Set(response.items.map(x=>x.key))
  selected.value = selected.value.filter(k=>keys.has(k))
  if (detail.value) {
   const row = response.items.find(x=>x.key===detail.value.key)
   if (row) detail.value = row
   else closeDetail()
  }
 } catch (e) {
  if (seq !== request) return
  data.value = empty()
  selected.value = []
  manager.value = false
  closeDetail()
  error.value = explain(e)
 } finally {
  if (seq === request) loading.value = false
 }
}
function search() {
 selected.value = []
 applied.value = query.value
 load(1)
}
function reset() {
 filter.value = freshFilters()
 advanced.value = false
 search()
}
function changeList() {
 deleted.value = !deleted.value
 data.value = empty()
 reset()
}
function move(index) {
 if (locked.value || !Number.isInteger(index) || index<1 || index>maxPage.value) return
 selected.value = []
 load(index)
}
function selectAll(on) { selected.value = on ? data.value.items.map(row=>row.key) : [] }
function openChat(row) {
 const plugin = row.account_id.startsWith('site:')
 state.selected = plugin ? '' : row.conversation_id
 state.pluginFocus = plugin
  ? { project: state.project.id, id: row.account_id.slice(5), thread: row.conversation_id, history: row.plugin_deleted }
  : null
 go('/chat')
}
async function messages() {
 const key = detail.value.key
 historyLoading.value = true
 try {
  const res = await projectApi('/whatsapp/'+encodeURIComponent(detail.value.id)+'/messages')
  if (detail.value?.key===key) history.value = res.items
 } catch(e) {
  if (detail.value?.key===key) { closeDetail(); toast(explain(e)) }
 } finally {
  if (detail.value?.key===key) historyLoading.value = false
 }
}
async function download() {
 const current = generation
 busy.value = true
 try {
  const payload = selected.value.length ? {keys:selected.value} : {}
  const result = await projectApi(root+'/export?'+applied.value,'POST',payload)
  if (current !== generation) return
  saveCsv('customers',[columns.map(([,zh,en])=>t(zh,en)),...result.items.map(row=>columns.map(([key])=>display(row,key)))])
 } catch(e) {
  if (current === generation) { toast(explain(e)); if (e.status===403 || e.status===409) await load() }
 } finally { if (current === generation) busy.value = false }
}
const confirmation=ref(null)
function confirmBatch() {
 const keys = [...selected.value], n = keys.length
 const prompt = deleted.value ? t('恢复选中的 '+n+' 条客户记录？','Restore '+n+' customers?') :
  t('删除选中的 '+n+' 条客户记录？可从回收站恢复，会话历史和统计将保留。','Move '+n+' customers to the recycle bin? Chat history and reports will be kept.')
 if(!n||!owner.value||locked.value)return
 confirmation.value={prompt,keys,restore:deleted.value}
}
async function batch() {
 const pending=confirmation.value
 confirmation.value=null
 if(!pending||!owner.value||busy.value||pending.restore!==deleted.value)return
 const {keys}=pending
 const current = generation
 busy.value = true
 try {
  await projectApi(root+'/batch','POST',{action:deleted.value?'restore':'delete',keys})
  if (current !== generation) return
  selected.value = []
  toast(deleted.value?t('已恢复','Restored'):t('已移至回收站','Moved to recycle bin'))
 } catch(e) { if (current === generation) toast(explain(e)) }
 finally {
  if (current === generation) { busy.value = false; await load() }
 }
}
function editGroup(group = null) {
 editing.value = group
 groupName.value = group?.name || ''
 groupError.value = ''
}
async function groupAction(action,group,source,confirmed=false) {
 if(action==='delete'&&!confirmed){
  confirmation.value={group,prompt:t('删除该分组？关联的来源群将移至未分组。','Delete this category and ungroup its source chats?')}
  return
 }
 confirmation.value=null
 const current = generation
 busy.value = true
 groupError.value = ''
 try {
  const payload = source ? {action,id:group,account_id:source.account_id,source_group:source.source_group,previous:source.group_id||''}
   : {action,id:group?.id||'',version:group?.version||0,name:groupName.value}
  await projectApi(root+'/groups','POST',payload)
  if (current !== generation) return
  editGroup()
  if (action==='delete' && (filter.value.group===group.id || new URLSearchParams(applied.value).get('group')===group.id)) {
   filter.value.group=''
   applied.value=query.value
  }
  await load()
 } catch(e) {
  if (current === generation) { groupError.value = explain(e); if (e.status===409 || e.status===403) await load() }
 } finally { if (current === generation) busy.value = false }
}
watch(()=>[state.project?.id,state.project?.role,state.project?.website_access].join('/'),()=>{
 generation++
 confirmation.value=null
 data.value = empty()
 deleted.value = manager.value = busy.value = false
 closeDetail()
 editGroup()
 reset()
},{immediate:true})
watch(()=>state.version,()=>{ if (!busy.value) load() })
onBeforeUnmount(()=>{ generation++; request++ })
</script>

<template>
 <section class="customer-list" :class="{en:state.lang==='en'}" :aria-label="t('客户列表','Customers')" :aria-busy="loading">
  <form class="filters" @submit.prevent="search">
   <div class="filter-line">
    <div class="dates" :title="state.project?.timezone">
     <i class="ri-calendar-line"></i>
     <label v-for="key in ['from','to']" :key="key">
      <span v-if="!filter[key]">{{key==='from'?t('开始时间','Start date'):t('结束时间','End date')}}</span>
      <input type="date" v-model="filter[key]" :class="{unfilled:!filter[key]}"
       :min="key==='to'?filter.from:undefined" :max="key==='from'?filter.to:undefined"
       :aria-label="key==='from'?t('开始时间','Start date'):t('结束时间','End date')">
     </label>
    </div>
    <label class="search">
     <i class="ri-search-line"></i>
     <input class="field" type="search" v-model.trim="filter.q" maxlength="256" :aria-label="t('搜索客户','Search customers')"
      :placeholder="t('搜索客户姓名/备注/手机/邮箱/渠道/标签/ONE ID/社媒 ID…','Search name, notes, phone, email, channel, tags, ONE ID, social ID…')">
    </label>
    <input list="customer-tags" class="field" v-model.trim="filter.tag" maxlength="256" :placeholder="t('请选择或输入','Select or enter a tag')" :aria-label="t('访客标签','Visitor tags')" :title="t('访客标签','Visitor tags')">
    <datalist id="customer-tags"><option v-for="tag in options.tags" :key="tag" :value="tag"/></datalist>
    <select class="field" v-model="filter.stage" :aria-label="t('生命周期','Lifecycle')">
     <option value="">{{t('生命周期','Lifecycle')}}</option>
     <option value="none">{{t('未设置','Unset')}}</option>
     <option v-for="s in options.stages" :key="s.id" :value="s.id">{{t(s.name,s.name_en||s.name)}}</option>
    </select>
    <select class="field" v-model="filter.chat" :aria-label="t('群聊筛选','Chat type')" @change="filter.chat==='direct' && (filter.group='')">
     <option value="">{{t('群聊筛选','Chat type')}}</option>
     <option value="group">{{t('来自群聊','From a group')}}</option>
     <option value="direct">{{t('非群聊','Direct')}}</option>
    </select>
    <select class="field" v-model="filter.group" :aria-label="t('群聊分组','Group category')" @change="filter.group && (filter.chat='group')">
     <option value="">{{t('群聊分组','Group category')}}</option>
     <option value="none">{{t('未分组','Uncategorized')}}</option>
     <option v-for="g in options.groups" :key="g.id" :value="g.id">{{g.name}}</option>
    </select>
    <button v-if="owner && !deleted" type="button" class="blue manage" @click="editGroup();manager=true" :disabled="locked">{{t('分组管理','Manage groups')}}</button>
    <div class="query-actions">
     <button type="button" class="btn" @click="reset" :disabled="locked">{{t('重置','Reset')}}</button>
     <button type="button" class="btn" :aria-expanded="advanced" @click="advanced=!advanced">
      <i class="ri-filter-3-line"></i>{{t('高级筛选','Advanced')}}<i :class="advanced?'ri-arrow-up-s-line':'ri-arrow-down-s-line'"></i>
     </button>
     <button class="btn primary" :disabled="locked">{{t('查询','Search')}}</button>
    </div>
   </div>
   <div class="filter-line advanced" v-if="advanced">
    <label>{{t('时间类型','Date field')}}
     <select class="field" v-model="filter.date">
      <option v-for="[key,zh,en] in columns.filter(c=>c[0].endsWith('_at'))" :key="key" :value="key.slice(0,-3)">{{t(zh,en)}}</option>
     </select>
    </label>
    <label>{{t('社媒渠道','Channel')}}
     <select class="field" v-model="filter.channel" @change="filter.account=''">
      <option value="">{{t('全部','All')}}</option>
      <option v-for="c in channels" :key="c" :value="c">{{channelName(c)}}</option>
     </select>
    </label>
    <label>{{t('社媒账号信息','Account')}}
     <select class="field" v-model="filter.account">
      <option value="">{{t('全部','All')}}</option>
      <option v-for="a in options.accounts.filter(a=>!filter.channel || a.channel===filter.channel)" :key="a.id" :value="a.id">{{channelName(a.channel)}} · {{a.name}}</option>
     </select>
    </label>
    <label>{{t('接待成员','Agent')}}
     <select class="field" v-model="filter.member">
      <option value="">{{t('全部','All')}}</option>
      <option v-for="m in options.members" :key="m.id" :value="m.id">{{m.name}}</option>
     </select>
    </label>
    <label>{{t('状态','Status')}}
     <select class="field" v-model="filter.status">
      <option value="">{{t('全部','All')}}</option>
      <option v-for="s in options.statuses" :key="s" :value="s">{{status(s)}}</option>
     </select>
    </label>
    <label v-for="[key,zh,en] in columns.filter(c=>['country','city','language'].includes(c[0]))" :key="key">{{t(zh,en)}}
     <input class="field" maxlength="256" v-model.trim="filter[key]">
    </label>
    <small>{{t('项目时区','Project time zone')}} · {{state.project?.timezone}}</small>
   </div>
  </form>

  <div class="tools">
   <button v-if="data.export" class="btn" :disabled="locked || dirty || !data.total" @click="download"
    :title="selected.length?t('导出选中客户','Export selected customers'):t('导出全部查询结果','Export all matches')">
    <i class="ri-download-2-line"></i>{{t('导出','Export')}}
   </button>
   <template v-if="owner">
    <button class="btn" :class="{danger:!deleted}" :disabled="locked || dirty || !selected.length" @click="confirmBatch">
     <i :class="deleted?'ri-arrow-go-back-line':'ri-delete-bin-line'"></i>{{deleted?t('批量恢复','Restore'):t('批量删除','Delete selected')}}
    </button>
    <button class="blue" :disabled="locked" @click="changeList">{{deleted?t('返回客户列表','Back to customers'):t('回收站','Recycle bin')}}</button>
   </template>
   <small v-if="selected.length">{{t('已选 ','Selected ')}}{{selected.length}}</small>
   <span class="total" role="status">{{deleted?t('回收站 · ','Recycle bin · '):''}}{{t('共 '+data.total+' 条',data.total+' customers')}}</span>
  </div>
  <p v-if="dirty" class="hint">{{t('筛选条件已变更，请点击查询更新结果。','Filters changed. Search to update the results.')}}</p>
  <p v-if="error" role="alert">{{error}} <button class="blue" @click="load()">{{t('重试','Retry')}}</button></p>
  <div v-else class="frame" tabindex="0">
   <table>
    <thead>
     <tr>
      <th v-if="owner || data.export" class="check">
       <input type="checkbox" :disabled="!data.items.length || locked" :checked="!!selected.length && selected.length===data.items.length"
        :indeterminate="!!selected.length && selected.length<data.items.length" :aria-label="t('全选本页','Select page')" @change="selectAll($event.target.checked)">
      </th>
      <th v-for="[key,zh,en] in columns" :key="key">{{t(zh,en)}}</th>
      <th class="actions">{{t('操作','Actions')}}</th>
     </tr>
    </thead>
    <tbody>
     <tr v-for="row in data.items" :key="row.key" :class="{selected:selected.includes(row.key)}">
      <td v-if="owner || data.export" class="check">
       <input type="checkbox" v-model="selected" :value="row.key" :disabled="locked" :aria-label="t('选择 ','Select ')+row.name">
      </td>
      <td v-for="[key,zh,en] in columns" :key="key" :class="'cell-'+key" :data-label="t(zh,en)" :title="display(row,key)">
       <button v-if="key==='name'" class="blue" @click="detail=row">{{row.name}}</button>
       <template v-else-if="key==='tags' && row.tags?.length">
        <span class="pill" v-for="tag in row.tags" :key="tag">{{tag}}</span>
       </template>
       <template v-else>{{display(row,key) || '—'}}</template>
      </td>
      <td class="actions">
       <button class="blue" @click="detail=row">{{t('详情','Details')}}</button>
       <button class="blue" v-if="row.conversation_id" @click="openChat(row)">{{t('查看会话','Chat')}}</button>
      </td>
     </tr>
    </tbody>
   </table>
   <div v-if="!data.items.length" class="empty" role="status">
    <i :class="loading?'ri-loader-4-line':'ri-inbox-2-line'"></i>
    {{loading?t('正在加载…','Loading…'):t('暂无数据','No data')}}
   </div>
  </div>

  <form class="pagination" @submit.prevent="move(jump)">
   <select class="field" v-model.number="size" :aria-label="t('每页条数','Page size')" :disabled="locked" @change="move(1)">
    <option v-for="n in [20,50,100]" :key="n" :value="n">{{n}}{{t('条/页',' / page')}}</option>
   </select>
   <button type="button" :aria-label="t('上一页','Previous page')" :disabled="locked || page<=1" @click="move(page-1)"><i class="ri-arrow-left-s-line"></i></button>
   <button v-for="n in pageNumbers" :key="n" type="button" :aria-current="n===page?'page':undefined" :disabled="locked" @click="move(n)">{{n}}</button>
   <button type="button" :aria-label="t('下一页','Next page')" :disabled="locked || page>=maxPage" @click="move(page+1)"><i class="ri-arrow-right-s-line"></i></button>
   <label>{{t('前往','Go to')}} <input class="field" type="number" v-model.number="jump" min="1" :max="maxPage" :disabled="locked" required @change="move(jump)"> {{t('页','page')}}</label>
  </form>

  <ChatDialog v-if="detail" :title="t('客户详情','Customer details')" @dismiss="closeDetail">
   <dl>
    <template v-for="[key,zh,en] in columns" :key="key"><dt>{{t(zh,en)}}</dt><dd>{{display(detail,key)||'—'}}</dd></template>
    <template v-if="detail.source_group"><dt>{{t('来源群','Source group')}}</dt><dd>{{detail.source_group}}</dd></template>
    <template v-if="detail.deleted_at"><dt>{{t('删除时间','Deleted')}}</dt><dd>{{display(detail,'deleted_at')}}</dd></template>
   </dl>
   <button class="btn primary" v-if="detail.conversation_id" @click="openChat(detail)">{{t('查看会话','Open chat')}}</button>
   <button class="btn" v-else-if="detail.channel.startsWith('whatsapp')" @click="messages" :disabled="historyLoading">{{t('查看最近 100 条消息','View latest 100 messages')}}</button>
   <p v-if="history && !history.length" class="muted">{{t('暂无消息','No messages')}}</p>
   <p class="message" v-for="m in history" :key="m.id"><small>{{display(m,'created_at')}} · {{m.actor || (m.direction==='in'?detail.name:t('系统','System'))}}</small>{{m.body}}</p>
  </ChatDialog>

  <ChatDialog v-if="confirmation && owner" :title="confirmation.group?t('删除分组','Delete group'):confirmation.restore?t('批量恢复','Restore customers'):t('批量删除','Delete customers')" @dismiss="confirmation=null">
   <p>{{confirmation.prompt}}</p>
   <p class="muted">{{confirmation.group?.name || data.items.filter(row=>confirmation.keys.includes(row.key)).map(row=>row.name).join('、')}}</p>
   <div class="hrow"><span class="grow"></span>
    <button class="btn" @click="confirmation=null">{{t('取消','Cancel')}}</button>
    <button class="btn primary" :disabled="busy" @click="confirmation.group?groupAction('delete',confirmation.group,null,true):batch()">{{t('确定','Confirm')}}</button>
   </div>
  </ChatDialog>
  <ChatDialog v-if="manager && owner" :title="t('分组管理','Manage groups')" @dismiss="!busy && (manager=false)">
   <form class="group-form" @submit.prevent="groupAction(editing?'rename':'create',editing)">
    <input class="field" v-model.trim="groupName" maxlength="64" required :placeholder="t('分组名称','Group name')" :aria-label="t('分组名称','Group name')">
    <button class="btn primary" :disabled="locked || !groupName">{{editing?t('保存','Save'):t('新增','Create')}}</button>
    <button type="button" class="blue" v-if="editing" @click="editGroup()">{{t('取消','Cancel')}}</button>
   </form>
   <p v-if="groupError" role="alert">{{groupError}}</p>
   <div class="group-row" v-for="g in options.groups" :key="g.id">
    <span>{{g.name}}</span>
    <button class="blue" :disabled="locked" @click="editGroup(g)">{{t('重命名','Rename')}}</button>
    <button class="danger" :disabled="locked" @click="groupAction('delete',g)">{{t('删除','Delete')}}</button>
   </div>
   <h4>{{t('来源群','Source groups')}}</h4>
   <p v-if="!options.sources.length" class="muted">{{t('暂无渠道上报的来源群。','No source groups reported by your channels.')}}</p>
   <label class="group-row" v-for="s in options.sources" :key="s.account_id+':'+s.source_group">
    <span>{{s.account}} · {{s.source_group}}</span>
    <select class="field" :value="s.group_id||''" :disabled="locked" @change="groupAction('assign',$event.target.value,s)">
     <option value="">{{t('未分组','Uncategorized')}}</option>
     <option v-for="g in options.groups" :key="g.id" :value="g.id">{{g.name}}</option>
    </select>
   </label>
  </ChatDialog>
 </section>
</template>

<style scoped>
.customer-list{display:flex;flex-direction:column;min-width:0;min-height:100%;height:100%;padding:16px;background:#fff;border-radius:14px;color:#334155;font-size:13px;gap:14px}
.filter-line,.query-actions,.tools,.pagination,.dates,.group-form,.group-row{display:flex;align-items:center;gap:10px}
.filter-line,.tools,.pagination{flex-wrap:wrap}
.field,.btn,.dates{height:32px;min-height:32px;font-size:13px;border-radius:6px}
.field{width:146px;padding:4px 9px}
.btn{padding:4px 13px}
.filter-line>.field{flex:0 1 144px}
select.field{overflow:hidden;text-overflow:ellipsis}
.dates{position:relative;gap:0;width:275px;max-width:100%;padding:0 8px;border:1px solid #dbe1e9}
.dates i,.search i,.dates span{color:#8491a5}
.dates label{flex:1;position:relative;min-width:0;margin-left:6px}
.dates label+label{border-left:1px solid #dbe1e9;padding-left:8px}
.dates span{position:absolute;inset:0;display:grid;place-items:center;pointer-events:none}
.dates:focus-within{border-color:#5494ff}
.dates label:focus-within span{display:none}
.dates input{display:block;min-width:0;width:100%;padding:0;height:26px;font-size:12px;border:0;outline:none;background:transparent}
.dates input.unfilled:not(:focus){color:transparent}
.dates input::-webkit-calendar-picker-indicator{opacity:0;position:absolute;inset:0;width:100%;height:100%;padding:0;cursor:pointer}
.search{flex:1 1 380px;max-width:560px;position:relative;min-width:0}
.search i{position:absolute;top:7px;left:10px;font-size:15px}
.search .field{width:100%;padding-left:31px}
.manage{white-space:nowrap}
.query-actions{margin-left:auto}
.advanced{background:#f7f9fc;border:1px solid #edf1f6;margin-top:12px;border-radius:8px;padding:12px;gap:12px}
.advanced label{display:grid;gap:6px;font-size:12px;color:#53657b}
.advanced label .field{width:160px}
.tools small,.total,small{color:#64748b}
.total{margin-left:auto}
.danger,[role=alert]{color:#ba3648}
.hint{color:#996319}
.frame{position:relative;flex:1;min-height:240px;overflow:auto;border:1px solid #edf1f5;border-radius:8px}
table{text-align:left;border-spacing:0;white-space:nowrap;width:100%}
th,td{max-width:220px;padding:12px 15px;border-bottom:1px solid #edf1f5;overflow:hidden;text-overflow:ellipsis;background:white}
th{position:sticky;top:0;background:#f6f8fb;color:#4c5c73;font-weight:500;z-index:1}
td.cell-id{max-width:160px;color:#64748b}
.actions{position:sticky;right:0;box-shadow:-4px 0 6px #203c5a08;border-left:1px solid #edf1f5}
th.actions{z-index:2}
.actions button+button{margin-left:12px}
input[type=checkbox]{margin:0;width:15px;height:15px;accent-color:var(--blue);vertical-align:middle}
tbody tr:hover td,.selected td{background:#f5f9ff}
.pill{display:inline-block;background:#edf4ff;border-radius:4px;padding:2px 7px;color:#315fa7;margin-right:4px}
.empty{position:sticky;left:0;min-height:180px;height:calc(100% - 44px);color:#8796aa;display:flex;gap:9px;align-items:center;justify-content:center;flex-direction:column}
.empty i{font-size:42px;color:#bccbdd}
.pagination{justify-content:flex-end;gap:6px}
.pagination button{min-width:30px;height:30px;border-radius:6px}
.pagination button:hover:not(:disabled),.pagination [aria-current]{color:var(--blue);background:#edf4ff}
.pagination .field{width:auto}
.pagination label{display:flex;align-items:center;gap:7px}
.pagination input.field{width:62px;text-align:center}
dl{display:grid;grid-template-columns:auto minmax(0,1fr);gap:11px 16px;font-size:13px}
dt{color:#748299}
dd{margin:0;overflow-wrap:anywhere;white-space:pre-wrap}
.message{margin-top:12px;padding:10px;background:#f4f7fb;border-radius:8px;white-space:pre-wrap;overflow-wrap:anywhere}
.message small{display:block;margin-bottom:4px}
.group-form{margin-bottom:14px}
.group-form .field,.group-row span{flex:1;min-width:0;overflow-wrap:anywhere}
.group-row{padding:9px 0;border-bottom:1px solid #edf1f5}
.group-row .field{max-width:48%}
@media (max-height:650px){.customer-list{height:auto}.frame{max-height:65vh}}
@media (max-width:760px){
 .customer-list{padding:12px;height:auto;gap:12px}
 .filter-line{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}
 .dates,.search,.query-actions,.advanced small{grid-column:1/-1}
 .field,.btn,.dates,.advanced label .field{width:100%;height:36px}
 .search{max-width:none}
 .search i{top:9px}
 .query-actions{margin:0;gap:6px}
 .query-actions .btn{white-space:nowrap;flex:1;width:auto;padding:4px 7px}
 .tools{gap:8px}
 .tools .btn{width:auto;padding:4px 8px}
 .frame{border:none;overflow:visible;max-height:none}
 table,thead,tbody{display:block;white-space:normal}
 thead tr{display:flex}
 th,td{display:none;border:none}
 .check{display:flex;align-items:center;padding:6px 0;gap:6px}
 th.check:after{content:'本页全选';font-size:12px;color:#64748b}
 .customer-list.en th.check:after{content:'Select page'}
 th.check{background:transparent;position:static}
 tbody tr{display:grid;grid-template-columns:min-content minmax(0,1fr);gap:5px 9px;border:1px solid #e4eaf2;padding:12px;border-radius:10px;margin-bottom:10px}
 tbody tr.selected{background:#f5f9ff}
 tbody tr td{max-width:none;grid-column:1/-1;padding:0;text-overflow:ellipsis;background:transparent}
 td.check{grid-column:1;grid-row:1}
 td.cell-name{display:block;grid-column:2;grid-row:1;font-weight:600;font-size:15px;overflow-wrap:anywhere}
 td.cell-channel,td.cell-account,td.cell-last_at{display:flex;align-items:start;gap:12px;font-size:12px;overflow-wrap:anywhere}
 td.cell-channel:before,td.cell-account:before,td.cell-last_at:before{content:attr(data-label);color:#64748b;min-width:74px}
 td.actions{display:flex;justify-content:flex-end;gap:12px;margin-top:3px;padding-top:6px;border:0;border-top:1px solid #edf1f5;box-shadow:none;position:static}
 td.actions button{min-height:28px}
 .pagination{justify-content:center;gap:3px}
 .pagination .field{width:auto}
 .group-form .btn{width:auto}
}
</style>
