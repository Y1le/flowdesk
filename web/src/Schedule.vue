<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { failure, go, projectApi, state, t, toast } from './client'
import { clientID } from './chatCommon'

const view=ref('month'), filter=ref('all'), type=ref('all'), query=ref('')
const entries=ref([]), contacts=ref([]), now=ref(Date.now()), loaded=ref(false)
const selected=ref(null), form=ref(null), saving=ref(false), warning=ref('')
const timezone=computed(()=>state.project.timezone)
const today=computed(()=>new Intl.DateTimeFormat('sv-SE',{timeZone:timezone.value, year:'numeric',month:'2-digit',day:'2-digit'}).format(now.value))
const cursor=ref(today.value)
const dayKey=date=>date.toISOString().slice(0,10)
function shift(day,delta){
 const w=new Date(day+'T12:00:00Z')
 w.setUTCDate(w.getUTCDate()+delta)
 return dayKey(w)
}
const monday=day=>shift(day,-((new Date(day+'T12:00:00Z').getUTCDay()+6)%7))
const first=computed(()=>cursor.value.slice(0,7)+'-01')
const firstDay=computed(()=>monday(view.value==='month'?first.value:cursor.value))
const dates=computed(()=>Array.from({length:view.value==='week'?7:42},(_,i)=>shift(firstDay.value,i)))
const heading=computed(()=>{
 if(view.value==='week')return firstDay.value+' – '+dates.value.at(-1)
 return new Intl.DateTimeFormat(t('zh-CN','en-US'),{timeZone:'UTC',year:'numeric',month:'long'}).format(new Date(first.value+'T00:00:00Z'))
})
function move(n){
 if(view.value==='week'){cursor.value=shift(cursor.value,7*n);return}
 const date=new Date(first.value+'T00:00:00Z')
 date.setUTCMonth(date.getUTCMonth()+n)
 cursor.value=dayKey(date)
}
const types=computed(()=>({
 contract:t('合同跟进','Contract'), birthday:t('客户生日','Birthday'), visit:t('客户回访','Follow-up'),
 meeting:t('会议','Meeting'), renewal:t('续费提醒','Renewal'),other:t('其他','Other')
}))
const colors={contract:'#4b85f9',birthday:'#ff8e51',visit:'#22b183',meeting:'#8d6ee8',renewal:'#ec708c',other:'#8698b1'}
const repeats=computed(()=>({none:t('不重复','Never'),weekly:t('每周','Weekly'),monthly:t('每月','Monthly'),yearly:t('每年','Yearly')}))
const reminders=computed(()=>[
 [0,t('准时','On time')], ...[15,60,240,1440,4320,10080].map(n=>[n,t('提前 '+(n<60?n+' 分钟':n<1440?n/60+' 小时':n/1440+' 天'),(n<60?n+' min':n<1440?n/60+' h':n/1440+' d')+' before')])
])
const labels=computed(()=>({pending:t('待完成','Pending'),cancelled:t('已取消','Cancelled'),completed:t('已完成','Done')}))
const views=computed(()=>({month:t('月','Month'),week:t('周','Week'),list:t('列表','List')}))
const dayOf=x=>x.start_local.slice(0,10)
const clock=x=>x.start_local.slice(11)
const mine=x=>x.assignee_id===state.user.id||x.created_by===state.user.id
const overdue=x=>x.status==='pending'&&Date.parse(x.starts_at)<now.value
const scopes=computed(()=>[
 ['all',t('全部日程','All events'),()=>true],
 ['today',t('今天','Today'),x=>dayOf(x)===today.value],
 ['week',t('未来 7 天','Next 7 days'),x=>dayOf(x)>=today.value && dayOf(x)<shift(today.value,7)],
 ['late',t('已逾期','Overdue'),overdue]
])
const visible=computed(()=>{
 const match=scopes.value.find(([id])=>id===filter.value)[2], needle=query.value.trim().toLowerCase()
 return entries.value.filter(x=>match(x)&&(type.value==='all'||x.category===type.value)&&
 [x.title,x.note,x.customer,x.creator].join(' ').toLowerCase().includes(needle))
})
const dayEntries=computed(()=>{
 const grouped={}
 for(const event of visible.value)(grouped[dayOf(event)]??=[]).push(event)
 return grouped
})
const todayList=computed(()=>entries.value.filter(x=>dayOf(x)===today.value))
const upcoming=computed(()=>entries.value.filter(x=>x.assignee_id===state.user.id && x.status==='pending' &&
 x.remind_minutes>=0 && (x.due || Date.parse(x.starts_at)-x.remind_minutes*60000>now.value)).slice(0,8))
function setFilter(id){
 filter.value=id
 if(id==='late'||id==='week')view.value='list'
 if(id==='today')cursor.value=today.value
}
let serial=0,timer
async function refresh(){
 const request=++serial
 try{
  const [items,people]=await Promise.all([projectApi('/schedule'),projectApi('/conversations')])
  if(request!==serial)return
  entries.value=items
  contacts.value=people
  loaded.value=true
  now.value=Date.now()
  if(state.scheduleFocus){
   const item=entries.value.find(x=>x.id===state.scheduleFocus)
   state.scheduleFocus=''
   if(item)detail(item)
   else toast(t('日程已变更','Event changed'))
  } else if(selected.value&&!form.value)selected.value=items.find(x=>x.id===selected.value.id)||null
 }catch(err){
  if(request!==serial)return
  if([401,403].includes(err.status)){contacts.value=[];entries.value=[];close()}
  failure(err)
 }
}
watch(()=>[state.version,state.scheduleFocus,timezone.value],refresh)
onMounted(()=>{refresh();timer=setInterval(()=>{if(!document.hidden)refresh()},30000)})
onBeforeUnmount(()=>{serial++;clearInterval(timer)})
function close(){
 selected.value=null
 form.value=null
 warning.value=''
}
function detail(x){
 close()
 selected.value=x
 cursor.value=dayOf(x)
}
function edit(day,x=null){
 close()
 form.value={id:x?.id||'',request_id:x?'':clientID(),version:x?.version||0,title:x?.title||'',category:x?.category||(type.value==='all'?'':type.value),
  conversation_id:x?.conversation_id||'',assignee_id:x?.assignee_id||state.user.id,note:x?.note||'',
  day,time:x?clock(x):'09:00',remind_minutes:x?.remind_minutes??0,recurrence:x?.recurrence||'none',timezone:timezone.value}
}
function chat(x){state.selected=x.conversation_id;go('/chat')}
function explain(e){
 const errors={
 'Invalid local time':t('该时间不存在，请检查夏令时。','Missing local time. Check daylight saving time.'),
 'Ambiguous local time':t('夏令时切换导致该时刻重复，请改选其他时刻。','This time occurs twice. Pick a different time.'),
 'Project timezone changed':t('项目时区已变更，请关闭后重新填写。','Project time zone changed. Reopen the form.'),
 'Schedule changed':t('日程已被修改，请重新打开后操作。','This event changed. Reopen to continue.'),
 'Schedule not found':t('日程不存在或没有权限。','Event not found or not accessible.')
 }
 return errors[e.message]||t('无法保存，请检查输入或刷新后重试。',e.message)
}
async function submit(action='save'){
 if(saving.value)return
 const x=selected.value
 if(action==='delete'&&!window.confirm(t('确认删除此日程？','Delete this event?')))return
 saving.value=true
 warning.value=''
 try{
  if(action==='save'){
   const {id,day,time,...values}=form.value
   await projectApi('/schedule'+(id?'/'+id:''),id?'PATCH':'POST',{...values,start_local:day+'T'+time})
   cursor.value=day
   filter.value='all'
   type.value='all'
   query.value=''
  }else if(action==='delete'){
   await projectApi('/schedule/'+x.id+'?version='+x.version,'DELETE')
  }else{
   await projectApi('/schedule/'+x.id+'/action','POST',{version:x.version,action})
  }
  close()
  toast(t('日程已更新','Calendar updated'))
  await refresh()
 }catch(err){warning.value=explain(err)}
 finally{saving.value=false}
}
</script>

<template>
<section class="planner">
 <aside class="railbox">
  <h4>{{t('我的日程','My schedule')}}</h4>
  <button v-for="[id,label,matches] in scopes" :key="id" :class="{chosen:filter===id}" @click="setFilter(id)">
   <i class="ri-calendar-line"></i>{{label}}<small>{{entries.filter(matches).length}}</small>
  </button>
  <h4>{{t('日程类型','Event types')}}</h4>
  <button :class="{chosen:type==='all'}" @click="type='all'"><i class="ri-apps-line"></i>{{t('全部类型','All types')}}</button>
  <button v-for="(label,id) in types" :key="id" :class="{chosen:type===id}" @click="type=id"><b :style="{background:colors[id]}"></b>{{label}}</button>
 </aside>
 <div class="center">
  <div class="hrow tools">
   <div class="segments"><button v-for="(label,id) in views" :key="id" :class="{active:view===id}" @click="view=id">{{label}}</button></div>
   <template v-if="view!=='list'">
    <button :aria-label="t('上一期','Previous')" @click="move(-1)"><i class="ri-arrow-left-s-line"></i></button>
    <strong>{{heading}}</strong>
    <button :aria-label="t('下一期','Next')" @click="move(1)"><i class="ri-arrow-right-s-line"></i></button>
    <button class="btn" @click="cursor=today">{{t('今天','Today')}}</button>
   </template>
   <input v-else class="field grow" type="search" :placeholder="t('标题、备注、客户或创建人','Title, notes, customer or author')" v-model="query">
   <span v-if="view!=='list'" class="grow"></span>
   <button class="btn primary" @click="edit(cursor)"><i class="ri-add-line"></i>{{t('新建日程','New event')}}</button>
  </div>
  <p class="muted">{{timezone}} <span v-if="query"> · {{query}} <button class="blue" @click="query=''">{{t('清除','Clear')}}</button></span></p>
  <div v-if="view==='list'" class="rows">
   <button v-for="x in visible" :key="x.id" @click="detail(x)">
    <time>{{dayOf(x)}} {{clock(x)}}</time>
    <small :style="{color:colors[x.category]}">{{types[x.category]}}</small>
    <strong>{{x.title}}</strong>
    <span>{{x.customer||t('私人日程','Private')}}</span>
    <span :class="{red:overdue(x)}">{{overdue(x)?t('已逾期','Overdue'):labels[x.status]}}</span>
   </button>
   <p v-if="loaded&&!visible.length" class="empty">{{t('暂无日程','No events')}}</p>
  </div>
  <div v-else class="calendar" :class="{week:view==='week'}">
   <strong v-for="label in t(['一','二','三','四','五','六','日'],['Mon','Tue','Wed','Thu','Fri','Sat','Sun'])" :key="label">{{t('周','')}}{{label}}</strong>
   <div v-for="day in dates" :key="day" :class="{outside:view==='month'&&day.slice(0,7)!==cursor.slice(0,7),current:day===today,selected:day===cursor}" @click="cursor=day" @dblclick="edit(day)">
    <button class="day" @click.stop="edit(day)" :aria-label="t('新建日程','New event')+' '+day">{{Number(day.slice(8))}}</button>
    <button v-for="x in dayEntries[day]" :key="x.id" class="chip" :class="{done:x.status!=='pending'}" :style="{'--color':colors[x.category]}" :title="x.title" @click.stop="detail(x)">{{clock(x)}} {{x.title}}</button>
   </div>
  </div>
 </div>
 <aside class="summary">
  <h4>{{t('今天日程','Today')}} <small>{{todayList.length}}</small></h4>
  <button class="summaryItem" v-for="x in todayList" :key="x.id" @click="detail(x)"><b :style="{background:colors[x.category]}"></b>{{clock(x)}} {{x.title}}</button>
  <p v-if="!todayList.length" class="empty">{{t('今天暂无日程','No events today')}}</p>
  <button class="btn wide blue" @click="edit(today)"><i class="ri-add-line"></i>{{t('快速新建','Quick add')}}</button>
  <h4>{{t('即将提醒','Upcoming reminders')}}</h4>
  <p v-if="!upcoming.length" class="empty">{{t('暂无提醒','No reminders')}}</p>
  <button v-for="x in upcoming" :key="x.id" class="summaryItem" @click="detail(x)"><small :class="{red:x.due}">{{dayOf(x)}} {{clock(x)}}</small><br>{{x.title}}</button>
 </aside>
</section>
<div v-if="form||selected" class="shade modal" @click.self="!saving&&close()" @keydown.esc="!saving&&close()">
 <section class="sheet" role="dialog" aria-modal="true">
  <button class="close-panel" :aria-label="t('关闭','Close')" :disabled="saving" @click="close"><i class="ri-close-line"></i></button>
  <form v-if="form" @submit.prevent="submit()" class="stacked">
   <h3>{{form.id?t('编辑日程','Edit event'):t('新建日程','New event')}}</h3>
   <label>* {{t('标题','Title')}}<input autofocus class="field" maxlength="150" required v-model.trim="form.title" :placeholder="t('请输入日程标题','Enter a title')"></label>
   <label>* {{t('类型','Type')}}<select class="field" v-model="form.category" required>
    <option disabled value="">{{t('请选择类型','Choose a type')}}</option>
    <option v-for="(label,id) in types" :key="id" :value="id">{{label}}</option>
   </select></label>
   <label>{{t('关联客户','Related customer')}}<select class="field" v-model="form.conversation_id">
    <option value="">{{t('不关联客户','No customer')}}</option>
    <option v-for="c in contacts" :key="c.id" :value="c.id">{{c.name}} · {{c.email||c.id.slice(0,8)}}</option>
   </select><small>{{t('留空为私人日程，关联后有客户查看权限的同事可只读查看。','Leave blank for a private event. Team members with customer access can view linked events.')}}</small></label>
   <div class="pair">
    <label>* {{t('日期','Date')}}<input class="field" type="date" required v-model="form.day"></label>
    <label>* {{t('时间','Time')}}<input class="field" type="time" required v-model="form.time"></label>
   </div>
   <small>{{form.timezone}}</small>
   <div class="pair">
    <label>{{t('提醒','Remind')}}<select class="field" v-model="form.remind_minutes">
      <option v-for="[n,label] in reminders" :key="n" :value="n">{{label}}</option>
    </select></label>
    <label>{{t('重复','Repeat')}}<select class="field" v-model="form.recurrence">
      <option v-for="(label,id) in repeats" :key="id" :value="id">{{label}}</option>
    </select></label>
   </div>
   <small v-if="form.recurrence!=='none'">{{t('完成本次日程后生成下一次。','Completing this event creates its next occurrence.')}}</small>
   <label>{{t('备注','Notes')}}<textarea class="field" v-model="form.note" maxlength="500" rows="3"></textarea><small>{{form.note.length}} / 500</small></label>
   <div class="hrow footer"><button type="button" class="btn" :disabled="saving" @click="close">{{t('取消','Cancel')}}</button><button class="btn primary" :disabled="saving||!form.title">{{t('保存','Save')}}</button></div>
  </form>
  <template v-else-if="selected">
   <h3>{{selected.title}}</h3>
   <p><b :style="{background:colors[selected.category]}"></b>{{types[selected.category]}} · {{labels[selected.status]}}</p>
   <p>{{dayOf(selected)}} {{clock(selected)}} · {{selected.timezone}}</p>
   <p>{{reminders.find(r=>r[0]===selected.remind_minutes)?.[1]}} · {{repeats[selected.recurrence]}}</p>
   <p>{{t('创建人','Creator')}} · {{selected.creator}}</p>
   <p><button class="blue" v-if="selected.conversation_id" @click="chat(selected)">{{selected.customer}} <i class="ri-chat-3-line"></i></button><span v-else>{{t('私人日程','Private event')}}</span></p>
   <p class="note">{{selected.note}}</p>
   <div class="hrow" v-if="mine(selected)">
    <button v-if="selected.created_by===state.user.id" class="red" :disabled="saving" @click="submit('delete')">{{t('删除','Delete')}}</button>
    <span class="grow"></span>
    <button v-if="selected.due" class="btn" :disabled="saving" @click="submit('dismiss')">{{t('关闭提醒','Dismiss')}}</button>
    <template v-if="selected.status==='pending'">
     <button v-if="selected.created_by===state.user.id" class="btn" :disabled="saving" @click="edit(dayOf(selected),selected)">{{t('编辑','Edit')}}</button>
     <button class="btn" :disabled="saving" @click="submit('cancel')">{{t('取消日程','Cancel event')}}</button>
     <button class="btn primary" :disabled="saving" @click="submit('complete')">{{t('完成','Complete')}}</button>
    </template>
    <button v-else class="btn" :disabled="saving" @click="submit('reopen')">{{t('重新打开','Reopen')}}</button>
   </div>
   <span v-else class="muted">{{t('仅可查看','View only')}}</span>
  </template>
  <p v-if="warning" class="red" role="alert">{{warning}}</p>
 </section>
</div>
</template>

<style scoped>
.planner{display:grid;grid-template-columns:148px minmax(0,1fr) 202px;gap:16px;color:#31435b;font-size:13px;min-height:100%}
.railbox,.summary{min-width:0}.railbox{padding-right:12px;border-right:1px solid #edf0f5}
.summary{padding-left:16px;border-left:1px solid #edf0f5}
h4{display:flex;align-items:center;justify-content:space-between;font-size:14px;margin:24px 8px 12px}
h4:first-child{margin-top:8px}.summary h4{margin-left:0}
.railbox button{display:flex;align-items:center;gap:9px;width:100%;padding:10px;border-radius:7px;white-space:nowrap}
.railbox button:hover,.railbox .chosen,.summaryItem:hover{background:#eef5ff;color:#2063eb}
.railbox small{margin-left:auto}.summaryItem{width:100%;text-align:left;padding:9px 4px;border-radius:6px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.summaryItem+.btn{margin-top:14px}b{display:inline-block;flex:none;width:9px;height:9px;border-radius:50%;margin-right:5px}
.center{min-width:0;display:flex;flex-direction:column}.center>p{font-size:11px;margin:5px 0 10px}
.segments{display:flex;align-items:center;gap:1px;border-radius:8px;padding:3px;background:#f3f5f9}
.segments button{border-radius:6px;height:27px;padding:0 13px}.segments .active{background:#fff;box-shadow:0 1px 5px #c2cfe77a;color:#2563eb}
.calendar{display:grid;grid-template-columns:repeat(7,minmax(0,1fr));border:1px solid #e7ebf3;border-radius:9px;overflow:hidden;flex:1;grid-template-rows:36px repeat(6,minmax(76px,1fr))}
.calendar.week{grid-template-rows:36px minmax(220px,1fr)}
.calendar strong{background:#f7f9fc;text-align:center;color:#63728a;font-weight:500;line-height:36px}
.calendar>div{padding:6px 4px;border-top:1px solid #e7ebf3;border-right:1px solid #e7ebf3;min-width:0;overflow:auto;cursor:pointer}
.calendar>div:nth-child(7n){border-right:none}.outside{color:#b3becd;background:#fbfcfe}
.calendar .current,.calendar>div:hover{background:#f5f9ff}.selected{box-shadow:inset 0 0 0 1px #b2ccff}
.day{border-radius:50%;display:block;margin:0 3px 3px auto;width:24px;height:24px}.current .day{background:#2563eb;color:white}
.chip{display:block;width:100%;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;text-align:left;padding:4px;border-radius:4px;border-left:3px solid var(--color);background:color-mix(in srgb,var(--color) 12%,white);font-size:12px;margin-bottom:3px;color:#1e354f}
.done{text-decoration:line-through;opacity:.65}
.empty{text-align:center;padding:32px 0;color:#94a3b8}.red{color:#d34c57}.sheet h3,.note{overflow-wrap:anywhere}
.sheet h3{margin-bottom:0}.sheet .note{white-space:pre-wrap}.pair{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}
.sheet small,.summaryItem small:not(.red){color:#8191a6}.stacked{gap:13px}.footer{justify-content:flex-end}.rows button{display:grid;grid-template-columns:125px 90px minmax(0,1fr) 20% 75px;width:100%;gap:12px;align-items:center;text-align:left;padding:14px 6px;border-bottom:1px solid #edf0f5}.rows button>*{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.rows button:hover{background:#f6f9ff}
@media(max-width:1320px){.planner{grid-template-columns:145px minmax(0,1fr)}.summary{grid-column:1/-1;border:none;display:flex;align-items:center;gap:10px;overflow:auto;padding:0}.summary>*{width:auto;white-space:nowrap;flex-shrink:0;margin:0}.summaryItem{max-width:200px}.summary .btn{margin:0}}
@media(max-width:1130px){.planner{display:flex;flex-direction:column;gap:8px}.railbox{display:flex;overflow:auto;gap:3px;border:none;padding:0}.railbox button{padding:7px 10px;width:auto}.railbox h4{display:none}.calendar{grid-template-rows:30px repeat(6,minmax(66px,1fr))}.calendar strong{line-height:30px}.day{margin:auto}.calendar>div{padding:4px 1px}.chip{padding:3px 1px;font-size:10px}.tools{gap:6px}.tools .btn,.segments button{padding:4px 8px;font-size:12px}.rows button{grid-template-columns:1fr 1fr;gap:4px}.rows strong{grid-column:1/-1}.summary{padding-top:10px}.empty{padding:14px 0}}
</style>
