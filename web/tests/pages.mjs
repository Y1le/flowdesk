import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createServer } from 'vite'
import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'

// Exercise template bindings, including routes that only appear after navigation.
// Browser acceptance still checks interactions and real requests.
globalThis.location = new URL('http://127.0.0.1:8317/chat')
globalThis.window = {addEventListener() {}, removeEventListener() {}}
globalThis.document = {documentElement: {}, hidden: false}
Object.defineProperty(globalThis,'localStorage',{value:{getItem(){return null},setItem(){}}, configurable:true})
globalThis.fetch = async () => ({ok:true, json:async()=>[]})
// A fixed-height shell toolbar must not clip wrapped permission controls in page forms.
const shellCSS = readFileSync(new URL('../src/style.css',import.meta.url),'utf8')
assert.doesNotMatch(shellCSS,/(^|[{},])\s*\.bar\b/m)
const server = await createServer({
  server:{middlewareMode:true,hmr:false},appType:'custom',
  optimizeDeps:{noDiscovery:true,include:[]}
})
try {
  const {accountName} = await server.ssrLoadModule('/src/HostingReport.vue')
  for (const channel of ['line','whatsapp']) {
    const account = {channel, id:'id-123456', name:'Support'}
    const task = {...account, account_id:account.id, id:'task-987654'}
    assert.equal(accountName(task),accountName(account))
    assert(accountName(task).endsWith('123456'))
  }
  const {state} = await server.ssrLoadModule('/src/client.js')
  const {titles} = await server.ssrLoadModule('/src/nav.js')
  const {default:App} = await server.ssrLoadModule('/src/App.vue')
  const {official,hosted} = await server.ssrLoadModule('/src/channels.js')
  assert.deepEqual([official.length,hosted.length],[13,19])
  assert(!hosted.some(row=>row[0]==='Signal'))
  Object.assign(state,{
    busy:false, user:{id:'staff',name:'Local QA'},
    project:{id:'test',name:'Example',timezone:'America/New_York',role:'owner',widget_enabled:true,widget_key:'a'.repeat(32)}
  })
  let count=0
  for (const lang of ['zh','en']) {
    state.lang=lang
    const routes=Object.keys(titles())
    assert(routes.includes('/channels/plugin'))
    for (const path of routes) {
      state.route=path
      const app=createSSRApp(App)
      const html=await renderToString(app)
      const body=html.match(/<main[^>]*>([\s\S]+)<\/main>/)?.[1] || ''
      assert(body.length>60,path+' empty')
      assert.doesNotMatch(body,/Could not load this page|页面加载失败/,path)
      assert.doesNotMatch(body,/Page unavailable|当前页面暂不可用/,path)
      if (path.startsWith('/settings/help/')) {
        assert(body.includes('<progress'),path)
        assert(body.includes(titles()[path]),path)
        assert.equal((body.match(/type="checkbox"/g)||[]).length,path.endsWith('ai-robot')?4:3,path)
        if(path.endsWith('ai-robot')) {
          assert(body.includes(lang==='zh'?'打开 调试台':'Open Debug console'))
        } else {
          assert.match(body,/href="https:\/\//)
          assert(body.includes(lang==='zh'?'待接入':'Integration pending'))
        }
      }
      if(path==='/home'){
        assert(body.includes(lang==='zh'?'月活联系人':'Monthly active contacts'))
        assert(body.includes('WhatsApp App')&&body.includes('LINE App'))
      }
      if (path==='/channels/proxy_manage') {
        assert(body.includes(lang==='zh'?'添加代理':'Add proxy'))
        assert.equal((body.match(/<th[ >]/g)||[]).length,12)
      }
      if (path==='/channels/plugin') {
        assert(body.includes(lang==='zh'?'搜索账号、备注、状态':'Search account, note or status'))
        assert(body.includes(lang==='zh'?'站点集成':'Installation'))
        assert(body.includes(lang==='zh'?'当前地址仅限本机测试':'This address is local'))
      }
      count++
    }
  }
  state.route='/settings/help/dify'
  const guideHTML=async()=> (await renderToString(createSSRApp(App))).match(/<article[^>]*>([\s\S]+)<\/article>/)?.[1] || ''
  Object.defineProperty(globalThis,'localStorage',{configurable:true,value:{
    getItem:key=>key==='flow.help.v1.staff.test.dify'?'[0,0,2,11]':null
  }})
  assert.match(await guideHTML(),/value="2"/)
  state.project.id='elsewhere'
  assert.match(await guideHTML(),/value="0"/)
  state.project.id='test'
  state.user.id='another'
  assert.match(await guideHTML(),/value="0"/)
  state.user.id='staff'
  state.project.role='agent'
  state.route='/settings/help/ai-robot'
  assert(!(await guideHTML()).includes('Open Debug console'))
  state.route='/menu-customization'
  const restricted=await renderToString(createSSRApp(App))
  assert(!restricted.includes('Marketing') && !restricted.includes('Audit log') && !restricted.includes('Automation'))
  const {availableSections} = await server.ssrLoadModule('/src/nav.js')
  const agentItems = availableSections().flatMap(group=>group.items)
  assert(agentItems.find(item=>item.path==='/customer/list').paths.includes('/settings/team/lifecycle'))
  assert(!agentItems.some(item=>item.paths.includes('/marketing/broadcast')))
  for(const route of ['/marketing/sms','/reports/social-accounts']){
    state.route=route
    assert.match(await renderToString(createSSRApp(App)),/Project owners only/,route)
    assert(!agentItems.some(item=>item.paths.includes(route)))
  }
  for (const path of ['/channels/proxy_manage','/nurture/accounts','/nurture/report','/nurture/overview','/settings/team/ai-qc','/settings/team/appstore','/ai-agent/business-api','/settings/openapi','/data-migration','/share','/marketing/diversion','/marketing/batch-add-friends','/settings/menu-permission','/settings/team/bind-agents','/reports/issue-analysis','/marketing/social-posts','/reports/alert-panel','/reports/ai-efficiency','/reports/digest','/marketing/template','/customer/session-qc/analysis','/reports/busy-stats','/reports/funnel','/reports/big-table','/customer/risk-center','/settings/team/risk-config','/settings/team/views','/settings/customer-fields','/ai-agent/debug','/reports/dashboard','/reports/channel','/reports/customer-analysis','/reports/tag','/automation','/marketing/broadcast-template','/settings/monitor/login-log','/settings/monitor/online-log','/reports/service-overview','/reports/member-efficiency','/reports/agent-workload']) {
    state.route=path
    assert.match(await renderToString(createSSRApp(App)),/Project owners only/, path)
  }
  state.project.website_access=false
  state.route='/customer/list'
  const channelCustomers=await renderToString(createSSRApp(App))
  assert(channelCustomers.includes('Select or enter a tag'))
  assert(!channelCustomers.includes('Ask your project owner for website channel access.'))
  assert(!channelCustomers.includes('Recycle bin'))
  for(const route of ['/bot/config','/customer/whatsapp']){
    state.route=route
    const html=await renderToString(createSSRApp(App))
    assert(!html.includes('Ask your project owner for website channel access.'),route)
    assert(!html.includes('Project owners only'),route)
    assert(!html.includes('Website bot'),route)
    assert(html.includes('WhatsApp'),route)
  }
  state.route='/channels/plugin'
  const plugins=await renderToString(createSSRApp(App))
  assert(!plugins.includes('embed.js')&&!plugins.includes(state.project.widget_key))
  for(const route of ['/chat','/customer/orders','/customer/sessions','/reports/overview']){
    state.route=route
    const page=await renderToString(createSSRApp(App))
    assert(page.includes('Ask your project owner for website channel access.'),route)
    assert(!page.includes('embed.js'),route)
  }
  console.log(count+' bilingual route renders passed')
} finally {
  await server.close()
}
