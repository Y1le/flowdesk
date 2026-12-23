import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import {createServer} from 'vite'
import {createSSRApp} from 'vue'
import {renderToString} from 'vue/server-renderer'

globalThis.location=new URL('http://127.0.0.1:8317/customer/list')
globalThis.window={addEventListener(){},removeEventListener(){}}
globalThis.document={documentElement:{}}
const storage=new Map()
Object.defineProperty(globalThis,'localStorage',{value:{getItem:key=>storage.get(key)},configurable:true})
globalThis.fetch=async()=>({ok:true,json:async()=>[]})
const server=await createServer({
 server:{middlewareMode:true,hmr:false},appType:'custom',
 optimizeDeps:{noDiscovery:true,include:[]}
})
try{
 const {state}=await server.ssrLoadModule('/src/client.js')
 const {availableSections,searchProject,titles,pages}=await server.ssrLoadModule('/src/nav.js')
 const {default:App}=await server.ssrLoadModule('/src/App.vue')
 Object.assign(state,{busy:false,user:{id:'tester',name:'Test'},project:{id:'one',role:'owner',name:'Desk',timezone:'UTC'}})
 async function render(path){
  state.route=path
  return renderToString(createSSRApp(App))
 }
 function submenu(html){
  const matches=[...html.matchAll(/<nav class="subnav"[^>]*>([\s\S]*?)<\/nav>/g)]
  assert.equal(matches.length,1,state.route)
  return matches[0][1]
 }
 const icons=readFileSync(new URL('../node_modules/remixicon/fonts/remixicon.css',import.meta.url),'utf8')
 const modules=availableSections().flatMap(section=>section.items)
 for(const item of [...modules,...Object.values(pages)])assert(icons.includes('.ri-'+item.icon+'-line:'),item.icon)
 const routes=modules.flatMap(item=>item.paths)
 assert.equal(new Set(routes).size,78)
 assert.equal(routes.length,78)
 assert.equal(Object.keys(titles()).length,79)
 assert(!routes.includes('/customer/signal'))
 for(const [path,headings,label] of [
  ['/customer/list',['客户管理','沟通与资源','服务与质检'],'客户列表'],
  ['/customer/orders',['客户管理','沟通与资源','服务与质检'],'订单管理'],
  ['/customer/tickets',['客户管理','沟通与资源','服务与质检'],'工单管理'],
  ['/knowledge/library',['客户管理','沟通与资源','服务与质检'],'话术库'],
  ['/marketing/broadcast',['群发触达','获客转化'],'消息群发'],
  ['/marketing/broadcast-template',['群发触达','获客转化'],'群发模板'],
  ['/automation',['AI客服','自动化','应用与托管'],'自动化'],
  ['/ai-agent/employee',['AI客服','自动化','应用与托管'],'AI员工'],
  ['/reports/overview',['经营分析','客服效能','智能与告警'],'经营总览'],
  ['/settings/team/members',['成员与排班','权限与视图','审计日志'],'客服管理'],
  ['/settings/team/system',['说明文档','养号指南'],'系统设置']
 ]){
  const html=await render(path)
  const menu=submenu(html)
  assert.deepEqual([...menu.matchAll(/<small[^>]*>(.*?)<\/small>/g)].map(m=>m[1]),headings,path)
  assert.equal(menu.match(/aria-current="page"/g)?.length,1,path)
  assert(menu.includes('aria-current="page" title="'+label+'"'),path)
  assert(html.includes('Ctrl+K'))
  assert(html.includes('永久有效'))
  if(path==='/automation')assert(menu.includes('测试版'))
  if(path==='/settings/team/system')assert(menu.includes('API调用上线'))
 }
 assert.deepEqual(searchProject(' 业务 api 管理 ',[]).map(r=>r.path),['/ai-agent/business-api'])
 assert.equal(searchProject('OrderS',[])[0].label,'订单管理')
 assert.equal(searchProject('营销',[])[0].path,'/marketing/broadcast')
 assert.equal(searchProject('API 调用上限',[])[0].action,'usage')
 assert.equal(searchProject('menu',[])[0].path,'/menu-customization')
 assert.equal(searchProject('order list',[]).length,0)
 assert.equal(searchProject('mia',[{name:'Mia',id:'sample'}])[0].contact.id,'sample')
 storage.set('flow.menu.tester.one',JSON.stringify({
  hiddenChildren:['/customer/whatsapp'],pins:['/customer/orders'],
  children:{'/customer/list':['/customer/tags','/customer/tickets','/customer/list']}
 }))
 const pinned=await render('/customer/orders')
 assert.match(pinned,/<button [^>]*aria-label="订单管理"[^>]*aria-current="page"/)
 const menu=submenu(pinned)
 assert(!menu.includes('WhatsApp客户')&&!menu.includes('订单管理'))
 assert(menu.indexOf('标签列表')<menu.indexOf('工单管理')&&menu.indexOf('工单管理')<menu.indexOf('客户列表'))
 assert.equal(searchProject('订单管理',[])[0].path,'/customer/orders')
 state.lang='en'
 state.project={...state.project,id:'two',role:'agent'}
 const agentMenu=submenu(await render('/customer/list'))
 assert(agentMenu.includes('WhatsApp customers')&&agentMenu.includes('Orders')&&agentMenu.includes('Customer lifecycle'))
 assert(!agentMenu.includes('Risk settings'))
 assert(!submenu(await render('/settings/team/system')).includes('API usage limits'))
 for(const term of ['批量添加好友','代理管理','开放平台','API usage limits','Marketing','Audit log','应用商店','风险中心']){
  assert.deepEqual(searchProject(term,[]),[],term)
 }
 assert.equal(searchProject('客户生命周期',[])[0].label,'Customer lifecycle')
 assert.equal(searchProject('客户生命周期',[])[0].hint,'Customers')
 console.log('Shell titles, grouped menus, route icons, personalization, permissions and bilingual search passed')
}finally{
 await server.close()
}
