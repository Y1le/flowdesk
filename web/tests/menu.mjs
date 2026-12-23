import assert from 'node:assert/strict'
import {defaultMenu, readMenu, saveMenu, move, dropIndex, navigation, subpaths} from '../src/menu.js'
const data = new Map()
const storage = {getItem:key=>data.get(key), setItem:(key,value)=>data.set(key,value)}
const groups = [{items:[{path:'home',paths:['home']},{path:'crm',paths:['crm','orders','cases']}]}]
const items = m => navigation(groups,m).flatMap(g=>g.items).map(i=>i.id)
const pref=defaultMenu()
pref.hidden.push('home')
pref.pins.push('orders')
pref.children.crm=['cases','orders','crm']
pref.hiddenChildren.push('cases')
assert.deepEqual(items(pref),['crm','pin:orders'])
assert.deepEqual(subpaths(groups[0].items[1],pref),['crm'])
pref.order=move(['crm','pin:orders'],1,0)
assert.deepEqual(items(pref),['pin:orders','crm'])
assert.deepEqual(items(defaultMenu()),['home','crm'])
assert(saveMenu('member','one',pref,storage))
assert.deepEqual(items(readMenu('member','one',storage)),items(pref))
assert.deepEqual(items(readMenu('member','two',storage)),['home','crm'])
assert.deepEqual(items(readMenu('another','one',storage)),['home','crm'])
assert.deepEqual(items(readMenu('member','one',{getItem:()=>'{'})),['home','crm'])
assert.equal(saveMenu('member','one',pref,{setItem(){throw Error('full')}}),false)
const corrupt = readMenu('member','one',{getItem:()=>JSON.stringify({pins:['orders','orders','missing'],children:{crm:42},hidden:23})})
assert.deepEqual(items(corrupt),['home','crm','pin:orders'])
assert.deepEqual(items({...pref,pins:[]}),['crm'])
const drag={group:1,parent:'crm'}
assert.equal(dropIndex(drag,{group:'1',parent:'crm',order:'4'}),4)
assert.equal(dropIndex(drag,{group:'0',parent:'crm',order:'4'}),-1)
assert.equal(dropIndex(drag,{group:'1',parent:'',order:'0'}),-1)
assert.equal(dropIndex(drag,undefined),-1)
assert.equal(dropIndex({group:0},{group:'0',parent:'',order:'0'}),0)
assert.equal(dropIndex({group:0},{group:'0',parent:'',order:''}),-1)
console.log('Menu visibility, promotions, ordering, storage isolation and recovery passed')
