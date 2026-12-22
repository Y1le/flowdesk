import { reactive } from 'vue'

const query = new URLSearchParams(location.search)
let savedLanguage
try { savedLanguage = localStorage.getItem('flow.lang') } catch { /* storage blocked in embedded browsers */ }
export const state = reactive({
 lang: (query.get('lang') || savedLanguage) === 'en' ? 'en':'zh',
 project:null, user:null, projects:[], route:location.pathname==='/'?'/chat':location.pathname,
 version:0, scheduleFocus:'', selected:'', message:'', sandbox:false, busy:true, balance:0, synced:false
})
export function t(zh,en){return state.lang==='en'?en:zh}
export function lang(){
 state.lang=t('en','zh')
 localStorage.setItem('flow.lang',state.lang)
}
let timer
export function toast(message){
 state.message=message
 clearTimeout(timer)
 timer=setTimeout(()=>state.message='',3600)
}
export function go(path){
 if(location.pathname!==path)history.pushState({},'',path)
 state.route=path
}
window.addEventListener('popstate',()=>{state.route=location.pathname==='/'?'/chat':location.pathname})
export function formatTime(iso){
 if(!iso)return '–'
 return new Intl.DateTimeFormat(t('zh-CN','en-GB'),{timeZone:state.project?.timezone || 'UTC',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'}).format(new Date(iso))
}
export async function api(path,method='GET',data=undefined,headers={}){
 const res=await fetch(path,{method,credentials:path.startsWith('/api/widget/')?'omit':'same-origin',headers:{...(data!==undefined?{'Content-Type':'application/json'}:{}),...headers},body:data===undefined?undefined:JSON.stringify(data)})
 const v=await res.json().catch(()=>({error:'Request failed'}))
 if(!res.ok){
  const e=new Error(v.error || 'Request failed')
  e.status=res.status
  throw e
 }
 return v
}
export async function projectApi(path,method='GET',data=undefined){
 const scope=state.project?.id
 if(!scope) throw new Error('No project')
 try{
  const out=await api('/api/projects/'+scope+path,method,data)
  if(scope!==state.project?.id)throw new Error('Project changed')
  return out
 }catch(e){
  if(scope===state.project?.id&&(e.status===401||e.message==='Project access denied'))loadMe().catch(()=>{})
  throw e
 }
}
export async function loadMe(preferred=''){
 const me=await api('/api/me')
 state.sandbox=!!me.sandbox
 state.user=me.user
 state.projects=me.projects||[]
 const id=preferred||state.project?.id||localStorage.getItem('flow.last.'+me.user?.id)
 const next=state.projects.find(p=>p.id===id)||state.projects[0]||null
 if(state.project?.id!==next?.id){
  state.balance=0; state.scheduleFocus='';state.selected='';state.synced=false
 }
 state.project=next
 if(next)localStorage.setItem('flow.last.'+me.user.id,next.id)
 state.busy=false
}
const zhErrors={
 'Invalid name or timezone':'请检查名称或时区','Sign in required':'请先登录','Invalid invitation':'邀请码错误或已过期',
 'Project access denied':'项目访问权限已变更','Owner access required':'需要项目管理员权限','Already exists':'名称、账号或项目成员已存在',
 'Check email and password length (10-256)':'请检查邮箱格式和密码长度（10 至 256 位）','Invalid email or password':'邮箱或密码错误',
 'Please try again later':'操作频繁，请稍后重试','Failed to fetch':'网络连接失败，请稍后重试'
}
export function failure(e){toast(t(zhErrors[e.message]||'请求未完成，请重试',e.message))}
