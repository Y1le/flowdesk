import { t } from './client.js'

export function botStatus(status) {
  return ({
    manual: t('待手动生成', 'Ready to draft'),
    pending: t('排队中', 'Queued'),
    running: t('正在生成', 'Generating'),
    stale: t('会话或授权已变化', 'Chat or permission changed'),
    no_match: t('未命中知识，转人工', 'No matching knowledge, needs an agent'),
    handoff: t('本轮转人工', 'Agent needed this turn'),
    cap: t('预算不足', 'Budget reached'),
    insufficient: t('项目积分不足', 'Insufficient project credits'),
    unknown: t('结果待核对，保留冻结', 'Unknown outcome, credits held'),
    rejected: t('服务商拒绝，已解冻', 'Provider rejected, hold released'),
    invalid: t('答复格式无效，未发送', 'Invalid reply, withheld'),
    superseded: t('会话或资料已变化，未发送', 'Chat or sources changed, withheld'),
    candidate: t('候选待审核', 'Drafts ready for review'),
    sent: t('机器人已回复', 'Bot replied'),
  })[status] || ''
}
