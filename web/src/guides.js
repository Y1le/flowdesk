import {t} from './client'

export function guides(){
 return {
  'ai-robot': {
   summary:t('用虚构问题测试 AI 员工。调试结果仅在工作台显示。网站机器人默认仅提供候选，自动回复须由项目管理员单独授权。','Test with fictional questions. Debug results stay in the console. Website bots default to drafts. Auto-replies require a separate owner grant.'),
   steps:[
    [t('确认项目和模型','Check the project and model'),t('请项目管理员在 AI 员工页核对服务商和模型。平台模式需要可用积分，自带密钥模式由服务商计费。连接测试也可能收费。','Ask the project owner to check the provider and model. Platform calls require credits. With a project key the provider bills directly. Connection tests may incur charges.'),'/ai-agent/employee'],
    [t('限定回答范围','Set a narrow scope'),t('在知识库添加一条测试问答，例如「测试商品何时发货」。只发布没有个人信息的测试答案。','Add a test question such as “When does the sample item ship?” Publish a fictional answer without personal data.'),'/ai-agent/knowledge'],
    [t('启用员工并设置网站机器人','Set up the employee and website bot'),t('在 AI 员工页填写身份、语言、业务范围和转人工条件。授权测试库并启用员工。管理员可在机器人页免费预览知识命中，选择平台模型和独立预算后再授权。','Set the role, language, scope and handoff rules on the employee page. Grant the test library and enable the employee. Owners can preview matched sources for free, then authorize a platform model and a separate bot budget.'),'/bot/config'],
    [t('先预览，再决定是否调用','Preview before running'),t('在调试台选择员工，输入测试问题，核对传给服务商的内容和费用。确认后才执行。检查答案与参考资料是否一致，再试一个库外问题。','Choose the employee and preview the test question. Review the data and cost before confirming a call. Compare the answer with your source and try an unrelated question.'),'/ai-agent/debug']
   ]
  },
  coze:{
   summary:t('使用扣子国内版工作区，在服务商侧核对机器人和会话。','Prepare a bot and test its conversation in a Coze China workspace.'),
   url:'https://docs.coze.cn/developer_guides_chat_v3',
   steps:[
    [t('选择国内工作区','Select the China workspace'),t('在扣子国内版打开已获授权的测试智能体，检查发布版本和 API 使用权限。','Open the authorized test bot in Coze China and check its published version and API access.')],
    [t('核对请求','Inspect the request'),t('在国内版调试工具选择目标 bot_id，用虚构的 user_id 发起测试。令牌只在服务端或官方调试工具内使用。','In the China playground, choose the bot_id and test with a fictional user_id. Keep tokens on the server or in the official playground.')],
    [t('验证上下文','Check conversation context'),t('同一测试会话追问上一条问题，然后新建会话并更换测试身份，确认上下文相互隔离。','Ask a follow-up in the same conversation. Start another with a different test identity and check isolation.')]
   ]
  },
  'coze-global':{
   summary:t('国际版账号、授权和机器人标识需在对应工作区逐项核对。','Verify the account, credentials and bot in the intended global workspace.'),
   url:'https://www.coze.com/open/docs/developer_guides/chat_v3',
   steps:[
    [t('确认数据范围','Check data boundaries'),t('使用 Coze 国际版账号打开测试机器人。核对工作区归属和允许处理的数据范围。','Open the test bot in Coze Global. Verify the workspace owner and the approved data scope.')],
    [t('准备独立授权','Prepare separate credentials'),t('使用该工作区的 bot_id 和受限授权，依据国际版 Chat 文档在官方工具中测试英文问候。','Use the workspace bot_id and limited permissions. Test an English greeting in the official tool using the Global Chat documentation.')],
    [t('检查异常响应','Check failures'),t('记录一次成功会话和一次无权限测试的结果。排障记录只保留时间和错误类型，移除令牌与正文。','Record the outcome of a success and a denied request. Keep timestamps and error categories only. Remove tokens and content.')]
   ]
  },
  dify:{
   summary:t('先确认是云端还是自建应用，再从目标应用获取 API 配置。','Identify the hosted or self-managed deployment before checking the app API.'),
   url:'https://docs.dify.ai/en/api-reference/guides/get-started',
   steps:[
    [t('定位应用','Find the app'),t('打开已发布的对话应用，从 API 访问页读取基础地址。自建环境由管理员核对 HTTPS 地址和网关前缀。','Open the published chat app and read the base URL from API Access. For a self-managed app confirm HTTPS and the gateway prefix with the operator.')],
    [t('设置测试输入','Prepare test inputs'),t('按应用文档核对必填输入、问题和用户标识。为这个应用单独签发测试密钥，放入后端密钥管理工具。','Check required inputs, the question and the user ID in the app docs. Issue a separate test key and keep it in a server-side secret store.')],
    [t('测试多轮对话','Test follow-ups'),t('先提问，再带回同一会话标识追问。清空标识后验证新会话。结束测试后撤销临时授权。','Send a question, then reuse the conversation ID for a follow-up. Omit it for a fresh chat. Revoke temporary access afterwards.')]
   ]
  },
  'openai-assistant':{
   summary:t('这里介绍 Responses 的接入准备。当前 AI 员工使用 Chat Completions，不能直接填入 Responses 地址。','Prepare for Responses. The current AI employee uses Chat Completions and cannot accept a Responses endpoint.'),
   url:'https://developers.openai.com/api/docs/guides/migrate-to-responses',
   steps:[
    [t('选择项目和模型','Choose a project and model'),t('在授权项目中选择支持 Responses 的模型，确认预算和数据留存要求，为测试单独准备服务端凭据。','Choose a model supporting Responses in the authorized project. Verify the budget and retention needs and prepare separate server credentials.')],
    [t('核对请求字段','Review the request'),t('在受控环境按官方示例向 /v1/responses 提交 model、instructions 和 input。用虚构信息，按项目要求设置 store。','In an approved environment follow the official /v1/responses example with model, instructions and input. Use fictional content and set store according to your policy.')],
    [t('检查输出和费用','Review output and cost'),t('核对文本、拒答和用量。多轮测试中重新核对每次请求的指令，并在服务商后台检查实际费用。','Inspect text, refusals and usage. Verify instructions on each turn and check actual charges with the provider.')]
   ]
  },
  gptbots:{
   summary:t('在 GPTBots 测试环境检查机器人权限、版本与消息返回。','Check permissions, versions and replies in a GPTBots test environment.'),
   url:'https://www.gptbots.ai/docs/api-reference/conversation-api/conversations/send-message-v2',
   steps:[
    [t('确认机器人','Verify the agent'),t('确认工作区、机器人版本和授权范围，准备仅用于测试的密钥。','Verify the workspace, agent version and permissions. Prepare a dedicated test key.')],
    [t('创建测试会话','Start a test conversation'),t('按所选版本的文档建立测试会话，将返回的会话标识与测试用户匹配。','Follow the selected API version to create a test conversation. Associate its ID with the test user.')],
    [t('核对消息结果','Verify the message result'),t('用该标识提交一条虚构问题，核对最终回复与错误提示。重复执行前先查消息状态，避免重复计费。','Submit a fictional question with that ID. Check the final reply or error. Inspect message status before retrying to avoid duplicate charges.')]
   ]
  },
  'whatsapp-warmup':{
   summary:t('仅面向有权管理的 WhatsApp 商业账号。准备好客户授权与退出流程，再开始测试。','For authorized WhatsApp business accounts. Prepare consent and opt-out handling before testing.'),
   url:'https://business.whatsapp.com/policy',
   steps:[
    [t('核对商业资料','Verify business details'),t('确认账号归属、对外名称和客服联系方式，检查平台提示的限制。','Check ownership, display name, support contacts and any restrictions shown by the platform.')],
    [t('检查同意记录','Review consent'),t('只选明确授权的测试联系人。记录同意时间、用途与退出方式，按平台要求检查可发送的消息类型。','Use consenting test contacts only. Record when and why consent was given and how to withdraw. Check permitted message types.')],
    [t('测试停止联系','Test opt-out'),t('用测试联系人发起对话并验证人工回复。模拟退订后，核对其已从后续主动联系名单中排除。','Have the test contact start a conversation and verify a human reply. Simulate an opt-out and confirm exclusion from future outreach.')]
   ]
  },
  'line-warmup':{
   summary:t('使用获授权的 LINE 官方账号，在测试环境核对消息和用户偏好。','Use an authorized LINE Official Account to check messages and preferences in a test environment.'),
   url:'https://developers.line.biz/en/docs/messaging-api/sending-messages/',
   steps:[
    [t('确认账号与渠道','Verify the account and channel'),t('在管理后台核对官方账号与 Messaging API 渠道，检查管理员权限和测试用量。','Verify the Official Account and Messaging API channel, administrator access and test quota.')],
    [t('测试用户发起的消息','Test an inbound message'),t('使用自己的测试账号添加好友并发送测试文字。检查测试服务收到的事件和回复，避免同时启用两套自动回复。','Add the account as a friend using your own test identity. Send a test message and verify the event and reply. Avoid duplicate auto-replies.')],
    [t('核对用户偏好','Check user preferences'),t('在测试环境模拟取消关注，确认后续联系被暂停，按需要保留最少的审计信息。','Simulate an unfollow and confirm that further outreach stops. Retain only necessary audit details.')]
   ]
  }
 }
}
