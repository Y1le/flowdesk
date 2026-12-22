import { t } from './client.js'

export function chatError(error, translate = t) {
  const messages = {
    'Widget unavailable': '此网站客服暂不可用',
    'Visitor session expired': '访客身份已过期，请重新开始咨询',
    'Invalid contact details': '请检查姓名、邮箱、备注和标签',
    'Invalid message': '请输入 1 至 5000 个字符',
    'Request ID already used': '这次请求已处理，请刷新后检查记录',
    'Conversation not found': '找不到该会话，请刷新重试',
    'Conversation changed': '会话已更新，请检查最新状态后重试',
    'Reopen this conversation first': '请先重新打开会话',
    'Assigned to another agent': '已由其他客服接待，请先转接',
    'Invalid action': '当前状态不支持该操作',
    'Member not found': '找不到该成员',
    'Invalid reply': '请检查话术标题、内容和分类',
    'Duplicate reply title': '此项目已有同名话术',
    'Reply changed or removed': '话术已变更或已删除，请关闭窗口查看最新版本',
    'Owner access required': '仅项目管理员可维护话术',
    'Forbidden': '无权执行此操作',
    'Unauthorized': '请重新登录',
    'Failed to fetch': '网络连接中断，请检查后重试',
  }
  const message = error?.message || ''
  return messages[message]
    ? translate(messages[message], message)
    : translate('请求失败，请刷新后重试', 'Request failed. Refresh and try again.')
}

export function statusName(status) {
  return {
    open: t('已接入', 'Active'),
    unassigned: t('未分配', 'Unassigned'),
    closed: t('已结束', 'Closed'),
    bot: t('机器人', 'Bot'),
  }[status] || status
}

export function messageText(m) {
  if (m.kind !== 'activity') return m.body
  const actor = m.author || t('系统', 'System')
  return {
    claim: t(actor + ' 已接入会话', actor + ' joined the conversation'),
    close: t(actor + ' 已结束会话', actor + ' closed the conversation'),
    reopen: t(actor + ' 已重新打开会话', actor + ' reopened the conversation'),
    assign: t(actor + ' 将会话转给 ' + m.body, actor + ' assigned this chat to ' + m.body),
    unassign: t(actor + ' 将会话退回未分配', actor + ' returned this chat to the queue'),
    mute: t(actor + ' 已开启免打扰', actor + ' muted this chat'),
    unmute: t(actor + ' 已关闭免打扰', actor + ' unmuted this chat'),
    archive: t(actor + ' 已归档会话', actor + ' archived this chat'),
    unarchive: t(actor + ' 已移出归档', actor + ' restored this chat'),
  }[m.activity] || m.body
}

export function saveCsv(name, rows) {
  const csv = rows.map(row => row.map(value => {
    const text = String(value ?? '')
    const safe = /^[\s\u0000-\u001F]*[=+@-]/.test(text) ? "'" + text : text
    return '"' + safe.replaceAll('"', '""') + '"'
  }).join(',')).join('\r\n')
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob(['\uFEFF', csv], { type: 'text/csv;charset=utf-8' }))
  link.download = name + '.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 5000)
}

export function clientID() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join('')
}

export function isSendKey(event) {
  return event.key === 'Enter' && !event.isComposing && event.keyCode !== 229 && !event.shiftKey
}
