# 托管中心 P038

项目管理员在 `/nurture/overview` 管理 WhatsApp 和 LINE 账号的托管任务。AI 聊天接待与账号托管分别授权。WhatsApp Business API 账号不在此页范围内。

## 授权与报价

项目接口的前缀为 `/api/projects/{project}`。

| 请求 | 行为 |
| --- | --- |
| `GET /hosting` | 返回可用积分、每个账号的授权状态、托管服务商可用性和最近任务。 |
| `POST /hosting/quote` | 接收 `account_id`。检查账号状态、凭据引用和到期时间，再向服务商查询资格和报价。此操作不冻结积分。 |
| `POST /hosting/{id}/start` | 报价人提交 `request_id`、`confirm_hosting=true`、`limit` 和 `expires_at`。同时确认报价中的 `unit_name`、`max_units` 和 `unit_price`。额度上限与服务截止时间须与报价一致。 |
| `POST /hosting/{id}/pause`、`resume`、`stop` | 每次新操作提交独立的 `request_id`。恢复前重新核对账号与授权期。 |
| `POST /hosting/{id}/reconcile` | 提交空对象 `{}`。仅查询已记录的服务商请求。 |
| `GET /hosting/{id}/events` | 返回最近 100 条操作记录，含操作人、操作时间、结果、回执编号和已结算费用。 |

报价编号在确认后成为任务编号。`valid_until` 是报价有效期，`expires_at` 是服务授权截止时间。服务期限不能超过账号授权期限。

## 费用和恢复

每消耗 1 个额度扣 1 积分。服务商须明确提供 `unit_name=quota`、`unit_price=1` 和正整数 `max_units`。冻结积分 `limit` 必须等于额度上限 `max_units`。其他倍率和计量单位会被拒绝。最终回执中的实际用量 `ActualUnits` 必须在上限内，且等于实扣积分 `Actual`。

项目额度锁保护任务、冻结记录和操作记录。启动事务提交后才调用服务商。同一账号只能有一个未结算任务。相同请求编号的重试返回当前状态。同一编号用于不同任务、操作或操作者会返回冲突。

- `pending` 和 `unknown` 表示结果待核对。刷新页面或重启进程不会重发操作。管理员可以查询回执。
- `running` 和 `paused` 保留全部冻结积分。启动被明确拒绝并确认零费用后全额释放。暂停、恢复或停止被拒时保持上次确认的状态和冻结积分。
- `stopped` 按最终回执中的实际用量扣分，未用部分退回。未验签、身份不符、费用缺失或费用超出冻结范围的回执不能结算。
- 账号过期、离线或被撤销后不能启动或恢复任务。管理员仍可停止和查单。页面标明上次确认的状态，授权失效本身不证明服务商已停止或已完成结算。

`hosting_tasks.finished_at` 记录本地结算时间。`charged` 为空表示仍在冻结。报表按项目和任务编号连接 `hosting_events` 与 `hosting_tasks`，按 `hold_ref` 追溯额度流水。`hosting_events.status` 表示该次操作的结果，`hosting_tasks.status` 表示任务状态。

## 服务商边界

默认没有托管服务商。仅允许经授权的第三方 `authorized_third_party` 或客户自有账号 `customer_owned`。不使用平台自有资质或凭据。账号连接本身不启用托管。未配置时页面禁用收费操作，直接请求报价返回 HTTP 503。

`hostingAdapter` 负责无扣费资格检查、服务授权、按项目与任务隔离请求编号、执行截止时间与费用上限、核验回执及按原请求查单。`Quote` 只返回已确认资格的报价。`Apply` 和 `Lookup` 返回的回执必须匹配项目、外部账号、服务商、任务、请求和操作。无可验证结果时保留冻结记录。真实服务商的鉴权、期限执行、撤销响应及结算仍需联调。

`go test -count=1 -p=2 -v -run '^TestHosting' .` 通过 `TEST_DATABASE_URL` 指定测试用 PostgreSQL。用例使用独立 schema 和内存中的模拟服务商。
