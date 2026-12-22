// Website plugin. A public widget key identifies the project, never the visitor.
;(() => {
  const script=document.currentScript
  const key=script?.dataset.key
  if(!key||!/^[a-f0-9]{32}$/.test(key))return
  const lang=script.dataset.lang==='en'?'en':'zh'
  const url=new URL('/widget/'+key,script.src)
  url.searchParams.set('lang',lang)
  const button=document.createElement('button')
  button.type='button'
  button.setAttribute('aria-expanded','false')
  const title=lang==='en'?'Chat with us':'在线咨询'
  button.textContent=title
  button.style.cssText='position:fixed;bottom:18px;right:18px;z-index:2147483646;border:0;background:#2563eb;color:white;border-radius:24px;box-shadow:0 4px 20px #204da945;padding:14px 20px;cursor:pointer;font:600 15px system-ui'
  let frame
  button.addEventListener('click',()=>{
    if(!frame){
      frame=document.createElement('iframe')
      frame.title=title
      frame.src=url.href
      frame.referrerPolicy='no-referrer'
      frame.style.cssText='position:fixed;bottom:80px;right:14px;z-index:2147483645;border:0;background:white;border-radius:16px;width:min(384px,calc(100vw - 28px));height:min(610px,calc(100dvh - 94px));box-shadow:0 10px 48px #18244b38;display:none'
      document.body.append(frame)
    }
    const open=frame.style.display==='none'
    frame.style.display=open?'block':'none'
    button.textContent=open?(lang==='en'?'Close':'收起'):title
    button.setAttribute('aria-expanded',String(open))
  })
  const insert=()=>document.body.append(button)
  if(document.body)insert()
  else document.addEventListener('DOMContentLoaded',insert,{once:true})
})()
