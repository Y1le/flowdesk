export const defaultMenu = () => ({order:[], hidden:[], pins:[], hiddenChildren:[], children:{}})
const strings = value => Array.isArray(value) ? [...new Set(value.filter(v=>typeof v==='string'))] : []
const storageKey = (user,project) => 'flow.menu.'+user+'.'+project

export function readMenu(user,project,storage) {
  const pref=defaultMenu()
  try {
    const saved=JSON.parse((storage||localStorage).getItem(storageKey(user,project)) || 'null')
    if(!saved) {
      pref.hidden=strings(JSON.parse((storage||localStorage).getItem('flow.exclude.'+user) || '[]'))
      return pref
    }
    for(const key of ['order','hidden','pins','hiddenChildren']) pref[key]=strings(saved[key])
    pref.children=Object.fromEntries(Object.entries(saved.children||{}).map(([k,v])=>[k,strings(v)]))
  } catch {}
  return pref
}

export function saveMenu(user,project,pref,storage) {
  try {
    const store=storage||localStorage
    store.setItem(storageKey(user,project),JSON.stringify(pref))
    return true
  } catch {return false}
}

export function move(list,from,to) {
  const copy=list.slice()
  if(from>=0 && to>=0 && from<copy.length && to<copy.length) copy.splice(to,0,copy.splice(from,1)[0])
  return copy
}

// A handle can only move rows within its original section and submenu.
export function dropIndex(source,target) {
  if (!target || target.group!==String(source.group) || target.parent!==(source.parent||'')) return -1
  const index=Number(target.order)
  return Number.isSafeInteger(index) && index>=0 && String(index)===target.order ? index : -1
}

function ordered(list,keys,key) {
  const rank=new Map(keys.map((id,index)=>[id,index]))
  return list.slice().sort((a,b)=>(rank.get(key(a))??Infinity)-(rank.get(key(b))??Infinity))
}

export function subpaths(item,pref=defaultMenu(),editing=false) {
  return ordered(item.paths,pref.children[item.path]||[],v=>v)
    .filter(path=>editing || (!pref.hiddenChildren.includes(path)&&!pref.pins.includes(path)))
}

export function navigation(groups,pref=defaultMenu(),editing=false) {
  return groups.map(group=>{
    const entries=[]
    for(const item of group.items) {
      const many=item.paths.length>1
      const visible=many?subpaths(item,pref):item.paths
      if(editing || (visible.length && !pref.hidden.includes(item.path))) {
        entries.push({...item,id:item.path,target:visible[0]||item.path})
      }
      if(!many) continue
      for(const path of item.paths) {
        const id='pin:'+path
        if(pref.pins.includes(path) && (editing || !pref.hidden.includes(id))) {
          entries.push({...item,id,path,target:path,paths:[path],promoted:true})
        }
      }
    }
    return {...group,items:ordered(entries,pref.order,i=>i.id)}
  }).filter(g=>g.items.length)
}
