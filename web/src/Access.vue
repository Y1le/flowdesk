<script setup>
import {ref,reactive} from 'vue'
import {api,state,loadMe,t,lang,failure,go,toast} from './client'
const invitation=new URLSearchParams(location.search).get('ref')||''
const referral=/^[a-f0-9]{32}$/.test(invitation)?invitation:''
const confirmReferral=ref(false)
const mode=ref(referral?'register':'login'),busy=ref(false)
const form=reactive({email:'',password:'',name:'',project:'',timezone:Intl.DateTimeFormat().resolvedOptions().timeZone ||'UTC'})
async function submit(action){
 if(busy.value)return
 busy.value=true
 try{
  const body=action==='sandbox'?{}:action==='login'?{email:form.email,password:form.password}:{...form}
  if(action==='register'&&referral&&confirmReferral.value){
   body.referral=referral
   body.confirm_referral=true
  }
  await api('/api/auth/'+action,'POST',body)
  if(invitation)history.replaceState({},'',location.pathname)
  await loadMe()
  go('/chat')
 }catch(e){
  if(e.message==='Invitation no longer available'){
   confirmReferral.value=false
   toast(t('邀请链接已失效，未创建账号。可以不关联邀请重新注册。','Invitation expired. No account was created. You may register without linking it.'))
  }else failure(e)
 }finally{busy.value=false}
}
</script>
<template>
<div class="gate">
 <button class="language" style="position:absolute;right:18px;top:16px" @click="lang"><i class="ri-translate-2"></i> {{t('English','中文')}}</button>
 <div class="authbox">
  <div class="brand"><img src="/brand.svg" alt=""><span>Flow<b>Desk</b></span></div>
  <h1>{{mode==='login'?t('登录工作台','Sign in'):t('创建工作空间','Create a workspace')}}</h1>
  <form class="stacked" @submit.prevent="submit(mode)">
   <template v-if="mode==='register'"><label>{{t('你的姓名','Display name')}}<input v-model.trim="form.name" class="field" required maxlength="64" autocomplete="name"></label><label>{{t('项目名称','Project name')}}<input v-model.trim="form.project" class="field" maxlength="64" required></label></template>
   <label>{{t('邮箱','Email')}}<input v-model.trim="form.email" type="email" class="field" autocomplete="username" required></label>
   <label>{{t('密码','Password')}}<input v-model="form.password" class="field" type="password" minlength="10" maxlength="256" :autocomplete="mode==='login'?'current-password':'new-password'" :placeholder="t('至少 10 位','At least 10 characters')" required></label>
   <label v-if="mode==='register'&&referral" class="consent"><input type="checkbox" v-model="confirmReferral">
    {{t('可选。接受邀请，将首个项目与邀请方关联。对方可见匿名编号、注册时间和该项目后续积分实付与退款的时间、币种和金额。取消勾选也能注册。','Optional. Link your first project to the inviter. They can see a pseudonym, registration time and the dates, currencies and amounts of future credit payments and refunds. You can register without linking.')}}
   </label>
   <button class="btn primary" :disabled="busy">{{mode==='login'?t('登录','Sign in'):t('免费创建项目','Create free project')}}</button>
   <button type="button" class="blue" @click="mode=mode==='login'?'register':'login'">{{mode==='login'?t('创建新账号','Create account'):t('已有账号，返回登录','Back to sign in')}}</button>
  </form>
  <div v-if="state.sandbox" class="local"><button class="btn wide" :disabled="busy" @click="submit('sandbox')"><i class="ri-play-circle-line"></i>{{t('进入本机体验','Try local workspace')}}</button><small>{{t('每次创建两个独立项目。退出后无法再次登录体验账号。','Two new projects. Sandbox accounts cannot sign in again.')}}</small></div>
 </div>
</div>
</template>
<style scoped>
.consent{display:block;font-size:13px;line-height:1.55;padding:10px;background:#f3f7fe;border-radius:8px}.consent input{width:auto;vertical-align:middle}
.gate{background:linear-gradient(135deg,#cce3ff,#f2f6ff 50%,#d2efff);display:grid;place-items:center;min-height:100dvh;padding:45px 14px}
.authbox{width:min(410px,100%);padding:34px 36px;border:1px solid white;border-radius:22px;background:#ffffffed;box-shadow:0 18px 90px #30468215}
.authbox h1{font-size:23px;margin:26px 0 18px}.authbox .btn,.authbox .field{height:42px}.local{border-top:1px solid #e2e8f0;margin-top:20px;padding-top:18px}.local small{display:block;color:#64748b;margin-top:10px;line-height:1.6}
</style>
