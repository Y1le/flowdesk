# D08 项目模型设置

项目管理员可以关闭 AI、选用平台积分或自带服务商密钥。每个项目独立保存配置，初始状态为关闭。切换到平台或关闭时会删除项目表中的自带密钥。配置修改记录到项目操作日志，详情只含模式。

AI 员工、翻译和质检的后端可通过 `aiService.selectModel(ctx, scope)` 读取当前项目配置。它会重新核对项目成员身份，返回仅供服务端使用的模型和凭据。业务模块仍须检查自己的权限、授权数据范围及费用。这里实现了设置、选择和连接测试，尚未运行上述业务任务。

## 模型服务商

每项目选择一个服务商。兼容接口沿用原有 FLOWDESK_AI_ 配置。另两种服务商有固定的官方地址。三组配置可同时加载。按需设置各组 MODELS、PLATFORM_KEY、TEST_CREDITS 和 TEST_RATE，分别管理可选模型、运营密钥与连接测试积分。FLOWDESK_AI_MASTER_KEY 为全局加密密钥。未配置的模型或计费参数不会自动回退。项目切换服务商时必须重新选择模式，自带密钥需要重新输入。

| provider | 环境变量前缀 | 连接方式 |
| --- | --- | --- |
| compatible | FLOWDESK_AI_ | 运营方配置的完整 HTTPS Chat Completions 地址 |
| openai | FLOWDESK_OPENAI_ | [OpenAI Chat Completions](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/create/)，请求使用 max_completion_tokens |
| deepseek | FLOWDESK_DEEPSEEK_ | [DeepSeek Chat Completions](https://api-docs.deepseek.com/api/create-chat-completion)，连接测试关闭思考模式 |

设置读写包含 provider，省略时使用 compatible 以兼容已有部署。模型名相同的服务商也不会共用已存的项目密钥。连接测试只验证测试请求可返回文本，正式业务需要单独配置数据授权和定价。

## 配置模型服务

服务启动时从运行环境读取下列变量。所有实例使用相同的配置。只向服务进程注入密钥，不写入前端变量、仓库或访问日志。对外提供管理页面时必须启用 HTTPS。

| 变量 | 用途 |
| --- | --- |
| `FLOWDESK_AI_ENDPOINT` | 运营方授权的固定 HTTPS 请求地址，含完整路径。禁止 URL 用户凭据、查询参数、片段及重定向。前端仅显示主机名和端口。 |
| `FLOWDESK_AI_MODELS` | 逗号分隔的可选模型标识。未提供服务地址或模型时禁止发起测试。 |
| `FLOWDESK_AI_MASTER_KEY` | 自带密钥模式需要的服务端加密密钥。使用安全随机源生成 32 字节并按标准 Base64 编码。 |
| `FLOWDESK_AI_PLATFORM_KEY` | 平台模式使用的服务商密钥。 |
| `FLOWDESK_AI_TEST_CREDITS` | 每次成功连接测试消耗的正整数积分。无默认价格。 |
| `FLOWDESK_AI_TEST_RATE` | 测试费率版本。更改费用时更新版本。缺少费用或版本将禁用平台模式连接测试。 |

自带密钥使用 Go 标准库 [AES-GCM 随机 nonce](https://pkg.go.dev/crypto/cipher#NewGCMWithRandomNonce) 加密，关联数据包含项目 ID 和完整服务地址。跨项目复制密文、更换加密密钥或服务地址都会使旧密文无法使用。更换前应准备安全迁移，或由项目管理员重新录入密钥。平台密钥仅驻留服务端。两种模式不会自动互相回退。

## 接口及验收

路径前缀为 `/api/projects/{project}/ai`，仅项目管理员可访问。

- `GET /settings` 返回版本号、模式、模型列表、服务主机、能力状态、密钥存在标志、最近一次测试状态和报价标识。`ready` 表示本地配置可用，不代表服务商已验证凭据。
- `PUT /settings` 提交 `version`、`mode`、`model` 和可选的 `key`。`disabled` 模式下模型留空。`platform` 不接受自带密钥。`byok` 留空时复用原密钥，首次启用或无法解密时必须输入新密钥。版本冲突返回 409。
- `POST /test` 只接收 32 位小写十六进制 `request_id` 和最新 `quote`。每次确认测试生成新请求号，重放同一请求号不会再次调用。报价变更需刷新核对。服务地址、提示词和费用都由服务端决定。

连接测试只发送固定短句，不读取客户数据。接入的服务需支持 HTTPS POST、Bearer 认证、JSON 字段 `model`、`messages` 和 `max_tokens`。HTTP 200 且 `choices[0].message.content` 为非空文本才视为成功。响应正文、请求正文、密钥和提示词不写入测试记录或日志，也不通过接口返回。

平台测试先用 `ai-test-<request_id>` 预占项目积分。余额不足时不会调用服务商。自带密钥不占平台积分，服务商可能直接收费。

| 状态 | 操作 |
| --- | --- |
| `running` | 测试已登记。进程中断后如长期停留在此状态，需核对服务商记录和积分流水。 |
| `blocked` | 测试未发起。检查权限、项目余额和预占记录。 |
| `success` | 服务商返回有效响应，平台模式已按报价结算。 |
| `rejected` | 服务商明确拒绝，释放预占。接入前确认该服务对 HTTP 400、401、403、404、422、429 均拒绝执行且不计费。 |
| `unknown` | 超时、重定向、无有效响应或结算异常。保留未决预占，核对前不要重发。 |

未接入真实提供商，未设置实际价格，也未自动处理异常对账。测试在隔离的 PostgreSQL 和本地 TLS 模拟服务上运行。配置测试数据库后执行 `go test -count=1 -run '^TestAI' -v .`，覆盖项目隔离、加密与删除、费率、权限变化、并发重试、拒绝与不确定结果。
