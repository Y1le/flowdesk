<script setup>
import { computed, ref } from 'vue'
import { state, t, toast } from './client'
import { availableSections, titles, pages } from './nav'
import { defaultMenu, move, dropIndex, navigation, saveMenu, subpaths } from './menu'

const clone = m => JSON.parse(JSON.stringify(m))
const draft=ref(clone(state.menu || defaultMenu()))
const expanded=ref('')
const editing=computed(()=>navigation(availableSections(),draft.value,true))
const preview=computed(()=>navigation(availableSections(),draft.value))
const size=groups=>groups.reduce((n,g)=>n+g.items.length,0)
const dirty=computed(()=>JSON.stringify(draft.value)!==JSON.stringify(state.menu||defaultMenu()))
const caption=item=>item.promoted?titles()[item.path]:t(item.zh,item.en)
const children=item=>subpaths(item,draft.value,true)
const previewLang=ref(state.lang)
const previewLabel=item=>(item.promoted?pages[item.path]:item)[previewLang.value]
const dragging=ref(null)
const target=ref(-1)
function beginTouch(e,group,index,parent){
 if(e.pointerType==='mouse' || !e.isPrimary)return
 e.preventDefault()
 e.currentTarget.setPointerCapture(e.pointerId)
 dragging.value={group,index,parent:parent?.path,pointer:e.pointerId}
 target.value=index
}
function trackTouch(e){
 const drag=dragging.value
 if(!drag || drag.pointer!==e.pointerId)return
 const row=document.elementFromPoint(e.clientX,e.clientY)?.closest('[data-order]')
 target.value=dropIndex(drag,row?.dataset)
}
function finishTouch(e,parent){
 const drag=dragging.value
 if(!drag || drag.pointer!==e.pointerId)return
 if(e.type==='pointerup'){
   trackTouch(e)
   if(target.value>=0)drop(drag.group,target.value,parent)
 }
 dragging.value=null
 target.value=-1
}
function highlighted(group,index,parent){
 const drag=dragging.value
 return drag?.pointer!=null && drag.group===group && drag.parent===parent?.path && target.value===index
}
function reorder(group,from,to,parent) {
  if(parent) draft.value.children[parent.path]=move(children(parent),from,to)
  else {
    const groups=editing.value.map(g=>g.items.map(i=>i.id))
    groups[group]=move(groups[group],from,to)
    draft.value.order=groups.flat()
  }
}
function drop(group,to,parent) {
  const drag=dragging.value
  if(drag && drag.group===group && drag.parent===parent?.path) reorder(group,drag.index,to,parent)
  dragging.value=null
}
function toggle(key,id) {
  const values=draft.value[key]
  draft.value[key]=values.includes(id)?values.filter(v=>v!==id):[...values,id]
}
function pin(url) {
  toggle('pins',url)
  draft.value.hidden=draft.value.hidden.filter(id=>id!=='pin:'+url)
  draft.value.hiddenChildren=draft.value.hiddenChildren.filter(id=>id!==url)
}
function apply() {
  if(!saveMenu(state.user.id,state.project.id,draft.value)) {
    toast(t('浏览器无法保存设置，请检查存储权限','Browser storage is unavailable'))
    return
  }
  state.menu=clone(draft.value)
  toast(t('菜单设置已保存','Menu saved'))
}
</script>

<template>
<div class="menu-page">
  <header class="hrow">
    <div class="grow">
      <h2>{{t('菜单管理','Customize menu')}}</h2>
      <p>{{t('仅展示当前账号有权访问的菜单，右侧实时预览。','Preview the menus available to your account.')}}</p>
    </div>
    <button class="btn" @click="draft=defaultMenu()">{{t('恢复默认','Restore defaults')}}</button>
    <button class="btn primary" :disabled="!dirty" @click="apply">{{t('保存并应用','Save and apply')}}</button>
  </header>
  <div class="columns">
    <section class="editor card">
      <strong>{{t('主菜单','Main menu')}}</strong>
      <p>{{t('拖动或使用箭头排序。点击菜单名称展开子菜单。','Drag or use arrows to reorder. Select a menu to see its pages.')}}</p>
      <template v-for="(g,gi) in editing" :key="g.zh">
        <h4>{{t(g.zh,g.en)}}</h4>
        <div v-for="(item,i) in g.items" :key="item.id">
          <div class="line" :class="{target:highlighted(gi,i),dim:draft.hidden.includes(item.id)}" :data-group="gi" :data-order="i" data-parent="" draggable="true" @dragstart="dragging={group:gi,index:i}" @dragend="dragging=null" @dragover.prevent @drop.prevent="drop(gi,i)">
            <i class="ri-drag-move-2-line grip" aria-hidden="true" @pointerdown="beginTouch($event,gi,i)" @pointermove="trackTouch" @pointerup="finishTouch($event)" @lostpointercapture="finishTouch($event)"></i>
            <button class="label" @click="item.paths.length>1 && (expanded=expanded===item.id?'':item.id)" :aria-expanded="item.paths.length>1?expanded===item.id:undefined">
              <i :class="'ri-'+item.icon+'-line'"></i>{{caption(item)}}
              <small v-if="item.paths.length>1">({{item.paths.length}}) {{expanded===item.id?'−':'+'}}</small>
            </button>
            <button class="tool" v-for="step in [-1,1]" :key="step" :disabled="!g.items[i+step]" :aria-label="caption(item)+t(step<0?'上移':'下移',step<0?' up':' down')" @click="reorder(gi,i,i+step)">
              <i :class="step<0?'ri-arrow-up-s-line':'ri-arrow-down-s-line'"></i>
            </button>
            <button class="tool" @click="toggle('hidden',item.id)" :aria-label="caption(item)+t('切换可见性',' visibility')">
              <i :class="draft.hidden.includes(item.id)?'ri-eye-line':'ri-eye-off-line'"></i>
              {{draft.hidden.includes(item.id)?t('显示','Show'):t('隐藏','Hide')}}
            </button>
            <button v-if="item.promoted" class="tool" @click="pin(item.path)">{{t('移回','Demote')}}</button>
          </div>
          <div v-if="expanded===item.id" class="nested">
            <div v-for="(url,j) in children(item)" :key="url" class="line" draggable="true" @dragstart="dragging={group:gi,index:j,parent:item.path}" @dragend="dragging=null" @dragover.prevent @drop.prevent="drop(gi,j,item)" :data-group="gi" :data-order="j" :data-parent="item.path" :class="{target:highlighted(gi,j,item),dim:draft.hiddenChildren.includes(url)}">
              <i class="ri-drag-move-2-line grip" aria-hidden="true" @pointerdown="beginTouch($event,gi,j,item)" @pointermove="trackTouch" @pointerup="finishTouch($event,item)" @lostpointercapture="finishTouch($event,item)"></i><span class="grow">{{titles()[url]}}</span>
              <button v-for="step in [-1,1]" :key="step" class="tool" :disabled="!children(item)[j+step]" @click="reorder(gi,j,j+step,item)" :aria-label="titles()[url]+t(step<0?'上移':'下移',step<0?' up':' down')"><i :class="step<0?'ri-arrow-up-s-line':'ri-arrow-down-s-line'"></i></button>
              <button class="tool" :disabled="draft.pins.includes(url)" @click="toggle('hiddenChildren',url)">{{draft.hiddenChildren.includes(url)?t('显示','Show'):t('隐藏','Hide')}}</button>
              <button class="tool blue" @click="pin(url)">{{draft.pins.includes(url)?t('移回子菜单','Demote'):t('升为一级菜单','Promote')}}</button>
            </div>
          </div>
        </div>
      </template>
      <p>{{t('显示','Showing')}} {{size(preview)}} / {{size(editing)}} {{t('个主菜单','main items')}}</p>
    </section>
    <aside>
      <div class="card preview" aria-live="polite">
        <div class="preview-title"><strong>{{t('导航预览（实时）','Live preview')}}</strong>
          <select v-model="previewLang" :aria-label="t('预览语言','Preview language')"><option value="zh">中文</option><option value="en">English</option></select>
        </div>
        <div v-for="group in preview" :key="group.zh">
          <h4>{{group[previewLang]}}</h4>
          <div v-for="item in group.items" :key="item.id">
            <div class="line"><i :class="'ri-'+item.icon+'-line'"></i>{{previewLabel(item)}}</div>
            <ul v-if="expanded===item.id && item.paths.length>1"><li v-for="path in subpaths(item,draft)" :key="path">{{pages[path][previewLang]}}</li></ul>
          </div>
        </div>
        <div class="line"><i class="ri-settings-3-line"></i>{{pages['/menu-customization'][previewLang]}}</div>
      </div>
      <p class="card">{{t('配置按账号和项目保存在当前浏览器。隐藏、排序或提升子菜单后，右侧即时更新。保存后应用到导航。菜单管理入口始终保留。','Changes are stored for this account and project in this browser. Save to update navigation. Customize menu stays visible.')}}</p>
    </aside>
  </div>
</div>
</template>
<style scoped>
.menu-page{height:100%;min-height:0;overflow:auto;background:#f8fafc;border-radius:14px;padding:20px;display:flex;flex-direction:column;gap:21px}
h2{font-size:18px;line-height:30px}
p,h4,small{color:#64748b;font-size:12px;line-height:20px}
p{margin-top:16px}header p{margin-top:6px}
.columns{display:grid;grid-template-columns:minmax(0,1fr) 300px;gap:16px;min-height:0;flex:1}
.editor,.preview{overflow:auto}.card{padding:16px}
aside{display:flex;flex-direction:column;min-height:0}.preview{flex:1}
h4{margin:18px 0 10px;font-weight:500}
.line,.label,.tool{display:flex;align-items:center;gap:8px}
.line{min-height:46px;padding:5px;gap:6px;border-radius:8px}.line:hover{background:#f8fafc}
.preview-title{display:flex;align-items:center;justify-content:space-between;gap:6px;flex-wrap:wrap}
.preview-title select{background:#fff;border:1px solid #dce2eb;border-radius:6px;padding:4px}
.preview ul{padding:0 10px 6px 38px;line-height:2.1;color:#475569}
.line.target,.line.target:hover{box-shadow:inset 0 0 0 1px #538ded;background:#edf4ff}
.grip{color:#94a3b8;cursor:grab;touch-action:none;user-select:none;display:grid;place-items:center;width:26px;height:34px;flex:none}.label{flex:1;text-align:left;font-size:15px}
.dim .label,.dim span{opacity:.5;text-decoration:line-through}
.tool{font-size:12px;min-width:35px;height:25px;justify-content:center;padding:0 8px;border:1px solid #e5e7eb;border-radius:7px;gap:4px;background:white}
.tool i{font-size:13px}.tool:enabled:hover{color:#2563eb;border-color:#93c5fd}
.nested{margin-left:26px;padding:4px 8px;border-left:2px solid #e2e8f0}.nested .line{min-height:38px}
.preview .line{font-size:15px;gap:12px;padding:0 10px}
@media(max-width:1000px){.columns{grid-template-columns:minmax(0,1fr) 210px}}
@media(max-width:800px){.menu-page{display:block;padding:12px}.menu-page header{flex-wrap:wrap}.menu-page header .grow{min-width:100%}.line .label{min-width:90px}.grip{width:34px;height:38px}.columns{display:block;margin-top:12px}.card{margin-top:10px;padding:12px}.line{flex-wrap:wrap}.nested{margin-left:6px}.nested span{min-width:60%}.tool{height:32px;padding:0 6px}}
</style>
