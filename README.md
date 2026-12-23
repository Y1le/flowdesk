# FlowDesk

**多租户客服与销售平台 · 开发版**

Go · Vue 3 · PostgreSQL · Redis · [Elastic License 2.0](LICENSE)

FlowDesk 将网站访客消息送到客服工作台。客服可接入或转接会话、写内部备注、使用话术，并关联客户订单和工单。企业可以建立多个项目，每个项目独立管理成员、访客、会话、时区和积分。工作台与访客窗口支持中文和英文。

> **源码公开，限制对外托管。** 允许个人和企业自用、修改和二次开发。未经另行授权，不能用本软件或其修改版向第三方提供开放本软件任何一组实质性功能的托管或代管服务。详见[许可说明](#许可说明)。

## 快速启动

在 Windows 上准备好 PowerShell 7、Git、Go 1.25 或更高版本、Node.js 22.16 与 npm，并启动支持 Linux 容器的 Docker Desktop。

```powershell
git clone https://github.com/Y1le/flowdesk.git
Set-Location flowdesk
.\dev.ps1
```

打开 [本机工作台](http://127.0.0.1:8318/chat)，点击 **进入本机体验** 创建两个项目。脚本会下载依赖和容器镜像、构建前端与 Go 程序，并在本机启动服务。PostgreSQL 和 Redis 的本机端口分别是 55542 和 6399。首次生成的开发凭据位于 `.local/runtime.env`，请与本地数据卷配套保管，切勿提交。

按 Ctrl+C 停止 Go 进程，执行 `.\dev.ps1 -Stop` 可以停止本机存储服务并保留数据卷。工程处于开发阶段，仅用于本机开发与测试，请勿直接对公网开放。

## 体验一次接待

1. 在 **集成 → 网站客服** 打开 **测试收发消息**。空白聊天页也可点 **测试收发消息 → 打开客户端**。
2. 访客输入昵称和消息。回到工作台，在 **聊天 → 未分配** 打开该会话，点 **接入**。
3. 添加内部备注，切回 **回复** 向访客发送文本。访客窗口只显示公开消息。
4. 切换到左下角另一个项目，核对会话、余额和时区。在 **设置** 修改项目时区。顶部按钮切换中文或英文。
5. 打开 **项目积分**。两个项目的基础接待均可在零积分时使用。没有订阅、席位费或自动续费。未接入支付前不能购买积分。

体验账号退出后无法重新登录。若要继续保存操作，请在本地注册普通测试账号。体验数据会保存在本机 PostgreSQL 数据卷中。勿录入真实客户资料或第三方凭据。

## 验证构建和测试

```powershell
.\dev.ps1 -VerifyOnly
```

校验脚本会安装前端依赖，执行 Vue 构建、中英文页面渲染测试、Go 集成测试、静态检查和编译。运行后 PostgreSQL 与 Redis 会留在本机，方便继续开发。

## 工程地图

| 范围 | 当前实现 | 契约和测试方法 |
| --- | --- | --- |
| 平台与身份 | 注册登录、企业与项目、所有者和客服、邀请码、项目时区、渠道访问、导出权限、审计、数据变更通知 | [账号和实时服务](docs/platform.md) |
| 网站客服 | 插件与访客端、文本消息、接入和转接、未读、内部备注、重开、标签、归档 | [收发和回聊](docs/chat.md) |
| 客服提效 | 项目话术，按关键词打标签、记备注和回复 | [话术](docs/replies.md) · [自动化](docs/automation.md) |
| 接待记录 | 独立接待段、转接留痕、回聊、会话视图、回复评分 | [接待段](docs/sessions.md) · [视图](docs/views.md) |
| 客户跟进 | 网站客户列表、手工登记订单、工单状态与跟进历史 | [订单与工单](docs/service.md) |
| 客户资料 | 客户标签、字段权限、日程与周期提醒、生命周期 | [标签](docs/tags.md) · [字段](docs/fields.md) · [日程](docs/schedule.md) · [阶段](docs/lifecycle.md) |
| 服务质量 | 内部评分、一次申诉、管理员复核、人工会话分析、网站风险规则和证据 | [质检](docs/quality.md) · [会话分析](docs/session-analysis.md) · [AI 授权](docs/analysis-ai.md) · [风险](docs/risk.md) |
| 营销 | 群发草稿、标签受众、多语言群发模板、消息模板预览、变量校验与社媒发帖草稿 | [草稿](docs/campaigns.md) · [群发模板](docs/broadcast-templates.md) · [消息模板](docs/message-templates.md) · [发帖](docs/social.md) · [短信营销](docs/sms.md) · [好友名单](docs/friend-import.md) · [分流链接](docs/diversion.md) |
| 资料与 AI | 素材分块上传、知识版本与复核、AI 员工及调试、授权后按预算识别阶段 | [素材](docs/materials.md) · [知识库](docs/knowledge.md) · [模型配置](docs/ai.md) · [AI 员工](docs/ai-staff.md) · [自动识别](docs/stage-ai.md) |
| 经营分析 | 看板、渠道回聊、客户、标签、转化、成员效率和工作量 | [看板](docs/dashboard.md) · [客户与标签](docs/customer-reports.md) · [漏斗](docs/funnel.md) · [服务](docs/service-reports.md) |
| 报表 | 跨日班次、响应分位数、Excel 工作簿、定时周报与历史快照 | [大报表](docs/bigtable.md) · [日报与周报](docs/digests.md) · [社媒 UTC 快照](docs/social-report.md) |
| 智能与告警 | 分类工时估算、逐批预览的 AI 问题分析、站内阈值告警与恢复 | [成本假设](docs/efficiency.md) · [问题分析](docs/issues.md) · [告警配置](docs/alerts.md) |
| 团队 | 跨日班次、日历排班、上下线、忙碌原因、状态时长与操作审计 | [渠道绑定](docs/bindings.md) · [角色](docs/roles.md) · [排班](docs/shifts.md) · [忙碌](docs/busy.md) · [在线](docs/online.md) · [登录](docs/loginlog.md) · [操作](docs/audit.md) |
| 项目积分 | 分项目账本、预占与结算、待支付订单逻辑、整笔退款冲正测试 | [计费规则](docs/billing.md) · [邀请与对账](docs/referrals.md) · [历史归档](docs/data-imports.md) |
| 开放平台 | 项目密钥、授权查询、12 类订阅与回调重试 | [配置与验证](docs/open-platform.md) |
| 业务 API 管理 | 公开 HTTPS 授权、参数校验、读写分离、逐笔批准、测试与调用记录 | [配置与验证](docs/business-api.md) |
| 应用商店 | 应用目录、权限分配、配置检查、版本控制、启停与卸载 | [配置与验证](docs/app-store.md) |
| AI 机器人 | 网站、WhatsApp 与 LINE 按账号独立授权、候选、自动回复、人工接管与恢复 | [网站](docs/bot.md) · [账号渠道](docs/channel-bot.md) |
| AI 工具 | 九类工具授权、人工选用候选、独立预算、图片与语音适配接口 | [配置与验证](docs/ai-tools.md) |
| WhatsApp 客户 | 按授权账号筛选客户、批量编辑、导出、回聊与送达回执接口 | [配置与验证](docs/whatsapp.md) |
| 托管中心 | 账号资格、按次确认额度、冻结、暂停恢复、停止、回执核对与按实结算 | [配置与验证](docs/hosting.md) |
| 托管效果 | 分账号费用、冻结与解冻、按日趋势、任务明细、回执与导出 | [配置与验证](docs/hosting-report.md) |
| 代理管理 | 代理维护、渠道绑定统计、授权服务商检测、绑定和回执核对 | [接口与验证](docs/proxies.md) |
| 我的账号 | 账号归属核对、授权与撤回、成员绑定、重连恢复、托管任务保护 | [配置与验证](docs/hosted-accounts.md) |
| 外部接入 | 32 个入口的分类、托管与支付 Go 接口、服务状态查询 | [联调样本与合作材料](docs/providers.md) |

### 进程与数据库

- `main.go` 默认以 `-mode all` 运行 API、WebSocket、Vue 静态页面和 Go 后台任务，也支持 `api`、`worker` 或 `migrate`。体验入口须显式启用 `-sandbox`，且只允许绑定 127.0.0.1。
- `DATABASE_URL` 指向 PostgreSQL，`REDIS_URL` 指向 Redis。启动时按文件名顺序运行 `migrations` 内的 SQL。已应用迁移带摘要校验，结构变化须追加新迁移。
- `web/src` 为 Vue 前端，`web/public/embed.js` 加载隔离的访客窗口。`web/dist` 由构建生成。Vite 开发服务器的 API 代理默认指向 8317，使用其他端口时可直接使用 Go 提供的静态页面。
- `go test -count=1 -v ./...` 使用 `TEST_DATABASE_URL` 逐例建立并清理测试 schema。Redis 集成用例另需 `TEST_REDIS_URL`。缺失这些变量会跳过相应用例，建议使用完整校验脚本。不要连接生产库做测试。

## 当前限制

网站客服支持文本消息。短信营销可导入整批授权的号码并排除退订，未配置授权服务商时不会投递。外部消息、个人账号托管和真实支付仍待服务商授权。设置页的接入教程可以记录准备进度。AI 支持 OpenAI、DeepSeek 与运营方配置的兼容接口，可选择项目密钥或平台积分。测试使用本地模拟服务，真实模型、费用与外发合规仍需联调。生命周期自动识别默认关闭，仅支持管理员设置上限后的平台积分模式。生产部署还需要细粒度权限、数据库行级策略、服务账号分权、访客防滥用、HTTPS、身份恢复、密钥托管、备份恢复验证和监控。

## 许可说明

Copyright © 2026 Y1le and FlowDesk contributors.

本仓库的原创代码按 [Elastic License 2.0](LICENSE)（SPDX 标识 `Elastic-2.0`）授权，属于源码可见软件（source-available）。第三方依赖各自遵循其原有许可证。

| 使用场景 | 许可边界 |
| --- | --- |
| 企业自行部署，供自己的客服团队接待客户 | 允许 |
| 根据内部需要二次开发、增加业务流程或对接自有系统 | 允许，修改副本须显著标明已修改 |
| 将原版或改版部署为面向其他企业的客服 SaaS，开放工作台、会话管理等实质性功能 | 需要另行获得授权。更换品牌或免费提供服务不会自动排除限制 |
| 复制、分发软件 | 遵循完整许可条款，包括随附许可、保留声明、遵守许可密钥相关限制 |

以上示例仅为说明。完整条件以仓库根目录的 [LICENSE](LICENSE) 为准。有关托管服务的解释可参考 [Elastic 官方 FAQ](https://www.elastic.co/licensing/elastic-license/faq)。

## 致谢

项目参考了 [Chatwoot](https://github.com/chatwoot/chatwoot/tree/d372548ec7fdbe71ca9a31fa50513a2578a28e39) 的客服业务流程及 [SaleWisely](https://app.salewisely.com/) 的工作台交互，使用独立的 Go 后端和数据库设计。FlowDesk 与这些产品没有官方隶属关系。
