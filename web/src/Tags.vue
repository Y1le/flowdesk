<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { state, t, formatTime, projectApi, toast, go } from './client.js'
import ChatDialog from './ChatDialog.vue'

const owner = computed(() => state.project?.role === 'owner')
const catalog = ref({groups:[], tags:[]})
const loading = ref(true)
const draftQuery = ref('')
const query = ref('')
const page = ref(1)
const size = ref(20)
const mode = ref('')
const edit = ref({})
const error = ref('')
const notice = ref('')
const saving = ref(false)
const people = ref([])
const customerQuery = ref('')
const selected = ref([])
const groups = computed(() => {
  const items = catalog.value.groups.map(g => ({...g, values:[]}))
  const byID = new Map(items.map(g => [g.id,g]))
  for (const tag of catalog.value.tags) {
    if (tag.group_id) byID.get(tag.group_id)?.values.push(tag)
    else items.push({...tag, single:true, values:[tag]})
  }
  return items.filter(row => [row.name, ...row.values.map(v=>v.name)].some(n => n.toLowerCase().includes(query.value)))
})
const pages = computed(() => Math.max(1,Math.ceil(groups.value.length/size.value)))
const visible = computed(() => groups.value.slice((page.value-1)*size.value,page.value*size.value))
const currentTag = computed(() => edit.value.values?.find(v=>v.id===selected.value))
const matches = computed(() => people.value.filter(c => [c.name,c.email].some(v=>v?.toLowerCase().includes(customerQuery.value.trim().toLowerCase()))))
const kinds = computed(() => ({general:t('通用标签','General'),ai:t('AI标签','AI'),manual:t('人工标签','Manual')}))
const title = computed(() => ({
  create:t('新增标签','New tag'), edit:t('编辑标签','Edit tag'),
  delete:t('删除标签','Delete tag'), customers:t('关联客户','Linked customers')
}[mode.value]))

function value() {return {name:'',sort:0,color:'#2563eb',kind:'general',ai_rule:''}}
function search(reset=false) {
  if (reset) draftQuery.value=''
  query.value=draftQuery.value.trim().toLowerCase()
  page.value=1
}
function message(e) {
  const errors = {
    'Tag in use':'该标签值仍被营销草稿或自动化规则引用，请先解除关联。',
    'Tag changed':'内容已更新，请关闭后重新打开。',
    'Tag not found':'标签已不存在，请刷新。',
    'Already exists':'标签名称或标签值已存在。',
    'Invalid tag':'请检查名称、标签值和排序。',
    'Tag limit':'每位客户最多可添加 20 个标签。'
  }
  return t(errors[e.message]||'操作失败，请重试。', e.message)
}
let sequence=0
async function refresh() {
  const n=++sequence
  try {
    const data=await projectApi('/tags')
    if(n===sequence){catalog.value=data; notice.value=''}
  } catch(e) {
    if(n===sequence){notice.value=message(e); catalog.value={groups:[],tags:[]}}
  } finally {if(n===sequence)loading.value=false}
}
function open(action,row) {
  const values=row ? row.values.map(v=>({...v})) : [value()]
  edit.value={...row, name:row?.name||'', sort:row?.sort||0, values, removed:[]}
  mode.value=action
  error.value=''
}
function remove(index) {
  const [item]=edit.value.values.splice(index,1)
  if(item.id) edit.value.removed.push({id:item.id,version:item.version})
}
function clean(v) {
  const {id,version,name,color,sort,kind,ai_rule,group_id}=v
  return {id,version,name,color,sort,kind,ai_rule,group_id}
}
async function save() {
  if(!owner.value||saving.value)return
  const g=edit.value
  const deleting=mode.value==='delete'
  const target='/tags'+(g.single?'':'/groups')+(g.id?'/'+g.id:'')
  const body=deleting?{version:g.version}:g.single?clean(g.values[0]):{
    name:g.name,sort:g.sort,version:g.version,values:g.values.map(clean),removed:g.removed
  }
  saving.value=true
  try{
    await projectApi(target,deleting?'DELETE':g.id?'PATCH':'POST',body)
    mode.value=''
    toast(deleting?t('已删除','Deleted'):t('保存成功','Saved'))
    await refresh()
  }catch(e){error.value=message(e);if(e.status===409)refresh()}
  finally{saving.value=false}
}
async function contacts(row,tag) {
  open('customers',row)
  selected.value=(tag||row.values[0]).id
  customerQuery.value=''
  people.value=[]
  try {
    people.value=await projectApi('/conversations')
  } catch(e) { error.value=message(e) }
}
async function toggle(c) {
  const v=currentTag.value
  if(!v||saving.value)return
  const add=!c.tags.includes(v.name)
  saving.value=true
  error.value=''
  try{
    await projectApi('/tags/'+v.id+'/contacts','POST',{version:v.version,contact_id:c.contact_id,add})
    c.tags=add?[...c.tags,v.name]:c.tags.filter(n=>n!==v.name)
    await refresh()
  }catch(e){error.value=message(e)}
  finally{saving.value=false}
}
function view(c) {state.selected=c.id;go('/chat')}
watch(() => state.version,refresh)
watch(pages,n=>{if(page.value>n) page.value=n})
onMounted(refresh)
</script>

<template>
  <section class="tags">
    <form class="hrow filters" @submit.prevent="search()">
      <input v-model="draftQuery" type="search" class="field" :placeholder="t('请输入标签名称或标签值','Tag name or value')">
      <button type="button" class="btn" @click="search(true)">{{ t('重置','Reset') }}</button>
      <button type="submit" class="btn primary">{{ t('查询','Search') }}</button>
      <span class="grow"></span>
      <button type="button" class="btn" :title="t('刷新','Refresh')" @click="refresh"><i class="ri-refresh-line"></i></button>
      <button type="button" class="btn primary" v-if="owner" @click="open('create')"><i class="ri-add-line"></i>{{ t('新增标签','New tag') }}</button>
    </form>
    <div class="tag-table">
      <table>
        <thead><tr><th>{{t('标签名称','Tag name')}}</th><th>{{t('标签值','Tag values')}}</th><th>{{t('创建时间','Created')}}</th><th>{{t('关联客户数','Linked customers')}}</th><th>{{t('操作','Actions')}}</th></tr></thead>
        <tbody>
          <tr v-for="g in visible" :key="g.id">
            <td>{{g.name}}<small v-if="g.single">{{t('未分组','Ungrouped')}}</small></td>
            <td><div class="values"><button v-for="v in g.values" :key="v.id" :style="{'--tag':v.color}" :title="kinds[v.kind]+' · '+v.count" @click="contacts(g,v)">{{v.name}}</button></div></td>
            <td>{{formatTime(g.created_at)}}</td>
            <td><button class="blue" :disabled="!g.values.length" @click="contacts(g)">{{g.count}}</button></td>
            <td><div class="hrow" v-if="owner"><button class="blue" @click="open('edit',g)">{{t('编辑','Edit')}}</button><button class="danger" @click="open('delete',g)">{{t('删除','Delete')}}</button></div><button v-else class="blue" :disabled="!g.values.length" @click="contacts(g)">{{t('查看','View')}}</button></td>
          </tr>
        </tbody>
      </table>
      <div v-if="!visible.length" class="empty">
        <i class="ri-price-tag-3-line"></i>
        {{notice||(loading?t('读取中…','Loading…'):t('暂无数据','No tags found'))}}
      </div>
    </div>
    <div class="hrow pagination">
      <span>{{t('共 ','Total ')}}{{groups.length}}{{t(' 条','')}}</span>
      <select v-model.number="size" class="field" @change="page=1" :aria-label="t('每页条数','Page size')">
        <option v-for="n in [20,50,100]" :key="n" :value="n">{{n}}{{t(' 条/页',' / page')}}</option>
      </select>
      <button class="btn" :disabled="page===1" @click="page--" :aria-label="t('上一页','Previous')">‹</button>
      <span class="blue">{{page}} / {{pages}}</span>
      <button class="btn" :disabled="page===pages" @click="page++" :aria-label="t('下一页','Next')">›</button>
    </div>
    <ChatDialog v-if="mode" :title="title" @dismiss="!saving && (mode='')">
      <div v-if="mode==='customers'" class="stacked">
        <select class="field" v-model="selected" :disabled="saving" :aria-label="t('标签值','Tag value')"><option v-for="v in edit.values" :value="v.id" :key="v.id">{{v.name}}</option></select>
        <input type="search" class="field" v-model="customerQuery" :placeholder="t('搜索客户昵称或邮箱','Customer name or email')">
        <div class="customers">
          <div class="hrow person" v-for="c in matches" :key="c.id">
            <button class="grow" @click="view(c)">{{c.name}}<small>{{c.email}}</small></button>
            <button class="btn" :disabled="saving" @click="toggle(c)">{{c.tags.includes(currentTag?.name)?t('移除','Remove'):t('关联','Add')}}</button>
          </div>
          <p class="muted" v-if="!matches.length">{{t('暂无匹配客户','No matching contacts')}}</p>
        </div>
        <p class="danger" role="alert" v-if="error">{{error}}</p>
      </div>
      <form v-else class="stacked" @submit.prevent="save">
        <div v-if="mode==='delete'">
          <p>{{t('确认删除','Delete')}} “{{edit.name}}”?</p>
          <p class="muted">{{edit.single?t('同时移除关联客户的此标签。','This also removes this tag from linked customers.'):t('保留标签值与客户关联，移至未分组。','Values and customer links will remain ungrouped.')}}</p>
        </div>
        <template v-else>
          <div class="hrow" v-if="!edit.single">
            <label class="grow">{{t('标签名称','Tag name')}} *
              <input class="field" v-model.trim="edit.name" required maxlength="150" :placeholder="t('请输入标签名称','Enter a tag name')">
            </label>
            <label>{{t('排序','Sort')}}<input class="field numeric" type="number" min="0" max="2147483647" v-model.number="edit.sort" required></label>
          </div>
          <label v-else>{{t('所属标签','Group')}}<select class="field" v-model="edit.values[0].group_id"><option value="">{{t('未分组','Ungrouped')}}</option><option v-for="g in catalog.groups" :value="g.id" :key="g.id">{{g.name}}</option></select></label>
          <fieldset v-for="(v,i) in edit.values" :key="v.id||i">
            <div class="hrow">
              <label class="grow">{{t('标签值','Tag value')}} *
                <input class="field" v-model.trim="v.name" maxlength="64" required :placeholder="t('请输入标签值','Enter a value')">
              </label>
              <label>{{t('颜色','Color')}}<input type="color" v-model="v.color"></label>
              <button v-if="edit.values.length>1" type="button" class="danger" :title="t('删除该标签值','Remove value')" @click="remove(i)"><i class="ri-delete-bin-line"></i></button>
            </div>
            <div class="hrow">
              <label class="grow">{{t('标签类型','Type')}}<select class="field" v-model="v.kind"><option v-for="(name,k) in kinds" :value="k" :key="k">{{name}}</option></select></label>
              <label>{{t('排序','Sort')}}<input class="field numeric" type="number" v-model.number="v.sort" min="0" max="2147483647" required></label>
            </div>
            <label v-if="v.kind!=='manual'">{{t('AI规则','AI rule')}}<textarea class="field" maxlength="2000" rows="2" v-model="v.ai_rule" :placeholder="t('可选，仅保存规则，AI 尚未接入','Optional. Rule storage only. AI is offline.')"></textarea></label>
            <small v-else>{{t('人工标签仅支持手动添加。','Manual tags can only be applied by people.')}}</small>
          </fieldset>
          <button type="button" class="blue" v-if="!edit.single" @click="edit.values.push(value())">+ {{t('添加标签值','Add value')}}</button>
          <p v-if="edit.removed?.length" class="danger">{{t('保存后将从关联客户移除已删除的标签值。','Saving also removes deleted values from linked customers.')}}</p>
        </template>
        <p class="danger" role="alert" v-if="error">{{error}}</p>
        <div class="hrow actions"><button type="button" class="btn" :disabled="saving" @click="mode=''">{{t('取消','Cancel')}}</button>
          <button class="btn primary" type="submit" :disabled="saving">{{mode==='delete'?t('删除','Delete'):t('保存','Save')}}</button></div>
      </form>
    </ChatDialog>
  </section>
</template>

<style scoped>
.tags{display:flex;flex-direction:column;gap:16px;height:100%;color:#29394e}
.filters input{width:min(270px,100%)}
.tag-table{flex:1;min-height:180px;overflow:auto}
table{border-collapse:collapse;width:100%;min-width:720px;font-size:14px}
th,td{padding:14px;text-align:left;border-bottom:1px solid #edf0f5}
th{background:#f6f8fc;color:#53657b;position:sticky;top:0;font-weight:500}
th:nth-child(2){width:32%}
td{max-width:310px;overflow-wrap:anywhere}
.values{display:flex;gap:6px;flex-wrap:wrap}
.values button{padding:4px 8px;border-radius:6px;background:color-mix(in srgb,var(--tag) 10%,white);border:1px solid color-mix(in srgb,var(--tag) 24%,white);color:color-mix(in srgb,var(--tag) 80%,#112244);font-size:13px;overflow-wrap:anywhere}
small{display:block;color:#8492a6;font-size:12px;margin-top:4px}
.empty{display:grid;justify-items:center;align-content:center;gap:12px;min-height:225px;color:#94a3b8}
.empty i{font-size:42px;color:#cbd5e1}
.pagination,.actions{justify-content:flex-end;font-size:13px}
.danger{color:#dc3545}
fieldset{border:1px solid #e6ecf4;border-radius:9px;display:grid;gap:12px;padding:13px;min-width:0;margin:0}
.grow{min-width:0}
.numeric{width:86px}
input[type=color]{width:48px;height:34px;border:1px solid #dbe1e9;border-radius:6px;background:white}
.customers{max-height:45vh;overflow:auto}
.person{padding:8px;border-bottom:1px solid #edf2f7}
.person .grow{text-align:left;overflow-wrap:anywhere}
@media(max-width:640px){.filters input{width:100%}.pagination{justify-content:flex-start;gap:6px}.pagination .btn{padding:4px 9px}.filters{gap:5px}}
</style>
