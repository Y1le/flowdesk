<script setup>
import {computed,ref,watch,onMounted,onUnmounted} from 'vue'
import {state,t,toast,projectApi,go} from './client'

const managing=computed(()=>state.route==='/settings/shift-manage')
const owner=computed(()=>state.project?.role==='owner')
const roster=ref(null),busy=ref(false),pending=ref(false),modal=ref(''),draft=ref({}),error=ref('')
const weekly=ref(false),anchor=ref(''),paste=ref(''),search=ref('')
const weekday=computed(()=>t(['日','一','二','三','四','五','六'],['Sun','Mon','Tue','Wed','Thu','Fri','Sat']))
const date=d=>new Date(d+'T00:00:00Z')
const iso=d=>d.toISOString().slice(0,10)
const advance=(day,n)=>{const d=date(day);d.setUTCDate(d.getUTCDate()+n);return iso(d)}
function period(day){
 if(weekly.value){
  const start=advance(day,-((date(day).getUTCDay()+6)%7))
  return [start,advance(start,6)]
 }
 const start=day.slice(0,8)+'01',end=date(start)
 end.setUTCMonth(end.getUTCMonth()+1,0)
 return [start,iso(end)]
}
function range(start,end){
 const list=[]
 if(!start||!end||start.length!==10||end.length!==10)return list
 for(let d=start;d<=end&&list.length<=5000;d=advance(d,1))list.push(d)
 return list
}
const dates=computed(()=>range(roster.value.from,roster.value.to))
const definitions=computed(()=>new Map(roster.value.shifts.map(x=>[x.id,x])))
const cells=computed(()=>new Map(roster.value.slots.map(x=>[x.member_id+x.day,{...definitions.value.get(x.shift_id),zone:x.zone}])))
const members=computed(()=>roster.value.members.filter(m=>(m.name+' '+m.email).toLowerCase().includes(search.value.trim().toLowerCase())))
function hours(x){return x.start+' – '+x.end+(x.start>x.end?t(' 次日',' +1'):'')}
function message(e){
 const zh={'Roster changed':'排班已变化，请刷新后重新操作','Shift in use':'已使用的班次不能改时间或删除','Shifts overlap':'同一成员班次重叠，请调整相邻日期','Already exists':'班次名重复','Invalid shift boundary':'当地时间不存在或重复，请调整夏令时边界','Invalid shift':'请核对名称、颜色及起止时间','Invalid roster slot':'日期错误或同一天重复排班','Outside shift':'班次外禁止上线','Unknown member':'成员已变动，请刷新','Unknown shift':'班次已变动，请刷新'}
 return t(zh[e.message]||'操作失败，请重试',e.message)
}
let serial=0
async function load(day=anchor.value){
 if(!state.project)return
 const n=++serial
 pending.value=true
 error.value=''
 try{
 const [from,to]=day?period(day):[]
 const data=await projectApi('/roster'+(day?'?from='+from+'&to='+to:''))
 if(n!==serial)return
 roster.value=data
 anchor.value=day||data.today
 }catch(e){if(n===serial)error.value=message(e)}
 finally{if(n===serial)pending.value=false}
}
function step(n){
 const d=date(roster.value.from)
 if(weekly.value)d.setUTCDate(d.getUTCDate()+7*n)
 else d.setUTCMonth(d.getUTCMonth()+n)
 load(iso(d))
}
function show(mode,data={}){
 error.value=''
 draft.value={...data}
 modal.value=mode
 paste.value=''
}
function assign(member,day){
 if(!owner.value)return
 show('slots',{members:member?[member.id]:[],start:day||roster.value.from,end:day||roster.value.to,weekdays:[1,2,3,4,5,6,0],shift:cells.value.get(member?.id+day)?.id||roster.value.shifts[0]?.id||''})
}
const batch=computed(()=>{
 const d=draft.value,rows=[]
 if(modal.value==='import'){
  const lines=paste.value.trim().split(/\r?\n/).filter(x=>x.trim())
  if(lines.length>5000)return {error:t('每次最多 5000 条','Up to 5,000 rows')}
  for(const [index,line] of lines.entries()){
   const [email,day,name,...extra]=line.split(line.includes('\t')?'\t':',').map(v=>v.trim())
   const member=roster.value.members.find(m=>m.email.toLowerCase()===email.toLowerCase())
   const shift=roster.value.shifts.find(s=>s.name===name)
   if(!member||(!shift&&name!=='-')||!/^\d{4}-\d{2}-\d{2}$/.test(day)||extra.length)return {error:t('请检查第 '+(index+1)+' 行','Check row '+(index+1))}
   rows.push({member_id:member.id,day,shift_id:shift?.id||''})
  }
 }else if(modal.value==='slots'){
  const days=range(d.start,d.end)
  if(days.length>5000)return {error:t('日期跨度过大','Date range too long')}
  for(const day of days)if(d.weekdays.includes(date(day).getUTCDay()))for(const member_id of d.members){
   if(rows.length===5000)return {error:t('每次最多 5000 条','Up to 5,000 rows')}
   rows.push({member_id,day,shift_id:d.shift})
  }
 }
 return {rows}
})
async function save(path,method,data){
 if(busy.value||pending.value)return
 busy.value=true
 error.value=''
 try{
  await projectApi(path,method,data)
  modal.value=''
  toast(t('已保存','Saved'))
  await load()
 }catch(e){
  error.value=message(e)
  if(e.message==='Roster changed'){
   modal.value=''
   toast(error.value)
   await load()
  }
 }finally{busy.value=false}
}
function submit(){
 const d=draft.value,{version,zone}=roster.value
 if(modal.value==='shift'){
  const {name,color,start,end}=d
  return save('/shifts'+(d.id?'/'+d.id:''),d.id?'PATCH':'POST',{version,name,color,start,end})
 }
 if(modal.value==='delete')return save('/shifts/'+d.id+'?version='+version,'DELETE')
 if(batch.value.rows?.length&&confirm(t('将覆盖所选成员和日期的原排班，确认保存？','Replace the selected roster entries?')))save('/roster/assignments','PUT',{version,zone,slots:batch.value.rows})
}
watch(()=>[state.project?.id,state.route].join(':'),()=>{
 serial++
 roster.value=null
 modal.value=''
 weekly.value=false
 search.value=''
 load('')
},{immediate:true})
let timer
onMounted(()=>{timer=setInterval(()=>{if(!document.hidden&&!modal.value&&!busy.value&&!pending.value&&!error.value)load()},30000)})
onUnmounted(()=>{serial++;clearInterval(timer)})
</script>

<template>
<section class="shifts card">
 <div class="bar">
  <h2 class="grow">{{managing?t('班次管理','Shifts'):t('排班管理','Roster')}}</h2>
  <span class="muted">{{roster?.zone}}</span>
  <button class="btn" @click="go(managing?'/settings/schedule':'/settings/shift-manage')">{{managing?t('查看排班','Roster'):t('班次管理','Manage shifts')}}</button>
  <button class="btn" :disabled="busy||pending" @click="load()">{{t('刷新','Refresh')}}</button>
 </div>
 <p v-if="error&&!modal" class="warn" role="alert">{{error}}</p>
 <p v-if="!roster&&pending">{{t('正在加载…','Loading…')}}</p>
 <template v-if="roster">
 <template v-if="managing">
  <div class="bar"><span class="muted grow">{{t('跨日班次计入开始日。已排班的时间不可修改。','Overnight shifts count on their start date. Assigned hours are locked.')}}</span>
  <button v-if="owner" class="btn primary" @click="show('shift',{name:'',color:'#2467dc',start:'09:00',end:'18:00'})">+ {{t('新增班次','Add shift')}}</button></div>
  <div v-for="x in roster.shifts" :key="x.id" class="bar definition">
   <b class="chip" :style="{'--tone':x.color}">{{x.name}}</b>
   <span class="grow">{{hours(x)}}</span>
   <small v-if="x.assigned">{{t('已排班','Assigned')}}</small>
   <template v-if="owner">
    <button class="btn" @click="show('shift',x)">{{t('编辑','Edit')}}</button>
    <button class="btn" :disabled="x.assigned" @click="show('delete',x)">{{t('删除','Delete')}}</button>
   </template>
  </div>
  <p v-if="!roster.shifts.length">{{t('暂无班次','No shifts yet')}}</p>
 </template>
 <template v-else>
  <div class="bar status">
   <label><input type="checkbox" :disabled="!owner||busy||pending" :checked="roster.enforced" @change="$event.target.checked=roster.enforced;save('/roster','PATCH',{version:roster.version,enforced:!roster.enforced})"> {{t('排班控制','Enforce shifts')}}</label>
   <small class="muted grow">{{t('开启后只允许在班次内上线。','When enabled, only scheduled members can go online.')}}</small>
   <span>{{roster.on_duty?t('当班中','On duty'):t('非当班','Off duty')}}</span>
   <button class="btn" :disabled="busy||pending||(!roster.online&&!roster.can_go_online)" @click="save('/roster/availability','PUT',{online:!roster.online})">{{roster.online?t('下线','Go offline'):t('上线','Go online')}}</button>
  </div>
  <div class="bar">
   <button class="btn" @click="step(-1)" :aria-label="t('上一期','Previous')">‹</button>
   <b>{{weekly?roster.from+' – '+roster.to:roster.from.slice(0,7)}}</b>
   <button class="btn" @click="step(1)" :aria-label="t('下一期','Next')">›</button>
   <button class="btn" @click="load(roster.today)">{{t('今天','Today')}}</button>
   <button class="btn" @click="weekly=!weekly;load()">{{weekly?t('按月','Month'):t('按周','Week')}}</button>
   <input v-model="search" class="field grow" type="search" :placeholder="t('查找客服','Find agent')">
   <template v-if="owner">
    <button class="btn" @click="show('import')">{{t('Excel 导入','Import from Excel')}}</button>
    <button class="btn primary" @click="assign()">{{t('批量排班','Assign shifts')}}</button>
   </template>
  </div>
  <div class="scroll">
   <table>
    <thead><tr><th>{{t('成员','Agent')}}</th><th v-for="d in dates" :key="d" :class="{today:d===roster.today}">{{d.slice(5)}}<br>{{weekday[date(d).getUTCDay()]}}</th></tr></thead>
    <tbody><tr v-for="m in members" :key="m.id">
     <th><span :class="{live:m.online}">●</span> {{m.name}}<small>{{m.email}}</small></th>
     <td v-for="d in dates" :key="d" :class="{today:d===roster.today}">
      <button :disabled="!owner" :aria-label="m.email+' '+d+' '+(cells.get(m.id+d)?.name||'')" @click="assign(m,d)">
       <span v-if="cells.get(m.id+d)" class="chip" :style="{'--tone':cells.get(m.id+d).color}">
        {{cells.get(m.id+d).name}}<small>{{hours(cells.get(m.id+d))}}</small>
        <small v-if="cells.get(m.id+d).zone!==roster.zone">{{cells.get(m.id+d).zone}}</small>
       </span><span v-else class="muted">{{owner?'+':'–'}}</span>
      </button>
     </td>
    </tr></tbody>
   </table>
  </div>
  <p v-if="!members.length">{{t('没有匹配的成员','No matching members')}}</p>
  <div class="bar legend">
   <span class="chip" v-for="x in roster.shifts" :key="x.id" :style="{'--tone':x.color}">{{x.name}} · {{hours(x)}}</span>
   <span v-if="!roster.shifts.length">{{t('暂无班次，请先在班次管理中新增。','Create shifts before assigning them.')}}</span>
  </div>
 </template>

 <div v-if="modal" class="shade modal" @keydown.esc="modal=''">
  <form class="sheet" role="dialog" aria-modal="true" @submit.prevent="submit">
   <template v-if="modal==='shift'">
    <h3>{{draft.id?t('编辑班次','Edit shift'):t('新增班次','Add shift')}}</h3>
    <label>{{t('班次名称','Name')}}<input class="field" v-model.trim="draft.name" required maxlength="64"></label>
    <label>{{t('颜色','Color')}}<input type="color" v-model="draft.color"></label>
    <label>{{t('开始时间','Start')}}<input class="field" v-model="draft.start" type="time" required :disabled="draft.assigned"></label>
    <label>{{t('结束时间','End')}}<input class="field" v-model="draft.end" type="time" required :disabled="draft.assigned"></label>
    <b>{{hours(draft)}} · {{roster.zone}}</b>
   </template>
   <h3 v-else-if="modal==='delete'">{{t('确认删除班次','Delete shift')}} “{{draft.name}}”?</h3>
   <template v-else>
    <template v-if="modal==='import'">
     <h3>{{t('从 Excel 导入','Import from Excel')}}</h3>
     <p>{{t('粘贴三列，不含表头。依次为成员邮箱、日期（YYYY-MM-DD）、班次名称。填 - 清空当日排班。','Paste three columns without headers. Use email, YYYY-MM-DD and shift name. Use - to clear a day.')}}</p>
     <textarea class="field" v-model="paste" rows="7" placeholder="agent@example.org&#9;2026-05-12&#9;Day" required></textarea>
    </template>
    <template v-else>
     <h3>{{t('安排班次','Assign shifts')}} · {{roster.zone}}</h3>
     <select class="field" v-model="draft.shift">
      <option value="">{{t('清空排班','Clear assignments')}}</option>
      <option v-for="x in roster.shifts" :key="x.id" :value="x.id">{{x.name}} · {{hours(x)}}</option>
     </select>
     <div class="bar">
      <label>{{t('起始日','From')}}<input class="field" type="date" v-model="draft.start" required></label>
      <label>{{t('截止日','To')}}<input class="field" type="date" v-model="draft.end" :min="draft.start" required></label>
     </div>
     <div class="bar"><label v-for="i in [1,2,3,4,5,6,0]" :key="i"><input type="checkbox" v-model="draft.weekdays" :value="i">{{weekday[i]}}</label></div>
     <label><input type="checkbox" :checked="draft.members.length===roster.members.length" @change="draft.members=$event.target.checked?roster.members.map(m=>m.id):[]">{{t('全选成员','All members')}}</label>
     <div class="choices"><label v-for="m in roster.members" :key="m.id"><input type="checkbox" v-model="draft.members" :value="m.id">{{m.name}} · {{m.email}}</label></div>
    </template>
    <span v-if="batch.error" class="warn">{{batch.error}}</span>
    <b v-else>{{t('将更新的排班数','Assignments to update')}} · {{batch.rows.length}}</b>
   </template>
   <p v-if="error" class="warn" role="alert">{{error}}</p>
   <div class="bar">
    <button type="button" class="btn" :disabled="busy" @click="modal='';error=''">{{t('取消','Cancel')}}</button>
    <button class="btn primary" :disabled="busy||pending||(['slots','import'].includes(modal)&&!batch.rows?.length)">{{modal==='delete'?t('删除','Delete'):t('保存','Save')}}</button>
   </div>
  </form>
 </div>
 </template>
</section>
</template>

<style scoped>
.shifts{min-width:0;max-width:100%;font-size:14px}
.bar,.sheet label{display:flex;align-items:center;gap:9px;flex-wrap:wrap}
.bar{margin-bottom:15px}
h2,h3{margin:0}
.status,.choices{background:#f5f7fc;padding:12px;border-radius:10px}
.definition{border-top:1px solid #e8ebf2;padding-top:14px}
.scroll{overflow:auto;max-height:60vh;border-radius:10px;border:1px solid #e0e5ef}
table{width:100%;border-collapse:separate;border-spacing:0}
th,td{padding:5px;border-right:1px solid #e9edf3;border-bottom:1px solid #e9edf3;text-align:center;background:white}
th{background:#f6f8fb;font-weight:500;min-width:96px}
thead th{position:sticky;top:0;z-index:2}
th:first-child{position:sticky;left:0;text-align:left;max-width:150px;min-width:120px;overflow-wrap:anywhere;z-index:1;padding:10px}
thead th:first-child{z-index:3}
th span{color:#b2bac7}
.live{color:#1bb275}
.today{background:#ebf2ff}
td button{width:100%;min-height:48px;padding:0;border:0;background:transparent;color:inherit}
td button:disabled{opacity:1;cursor:default}
td button:enabled:hover{background:#e4ecfe}
.chip{display:block;border-left:3px solid var(--tone);background:color-mix(in srgb,var(--tone) 14%,white);padding:7px;border-radius:5px;font-size:13px;overflow-wrap:anywhere;min-width:104px}
small{display:block;font-weight:400;font-size:11px;margin-top:3px}
.legend{margin-top:14px}
.sheet{display:grid;gap:15px;max-width:min(460px,94vw);max-height:90vh;overflow:auto}
.sheet .field{min-width:0;flex:1}
.sheet .bar{margin-bottom:0}
.choices{display:grid;gap:9px;max-height:165px;overflow:auto;overflow-wrap:anywhere}
.warn{color:#b43535}
</style>
