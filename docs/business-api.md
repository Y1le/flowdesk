# 业务 API 管理

项目管理员在 `/ai-agent/business-api` 定义工具、授权目标、测试调用和查阅记录。每次保存都会生成新版本。停用、修改或删除会使旧版本的未用批准失效。已发出的请求仍可能在目标系统完成。删除保留版本和历史记录。

## 目标与权限

| 目标 | 权限 | 发送内容 | 调用条件 |
| --- | --- | --- | --- |
| `mock.lookup` | `read` | 本地模拟，返回参数数量和请求号 | 工具已启用 |
| `mock.write` | `write` | 本地模拟，无外部写入 | 每次单独批准 |
| `https.read` | `read` | GET 查询参数 | 当前版本获授权，管理员明确确认真实测试 |
| `https.write` | `write` | POST JSON 对象 | 当前版本获授权，每次单独批准并明确确认真实测试 |

每个 HTTPS 工具单独配置 `endpoint`。允许公开 HTTPS 主机和路径，禁止账号、密码、查询串和片段。`publicEndpoint` 检查地址，`publicClient` 检查 DNS 解析结果并连接已核查的公网地址，不使用环境代理或跟随重定向。保存配置时不会发送测试请求。

启用 HTTPS 工具时，管理员须提交 `authorized: true`。停用时设为 `false`。模拟目标不接受地址或外部授权。填写地址和参数时避开密钥及敏感数据，地址会出现在历史版本中。GET 参数可能进入目标服务的日志。真实测试可能影响外部系统和产生费用。

## 项目接口

所有路径都以 `/api/projects/{project}/business-api` 为前缀。身份来自当前会话，操作前会在事务中复查成员权限。

| 请求 | 行为 |
| --- | --- |
| `GET ?page=1` | 返回工具 `items`、允许的 `targets`、本页执行记录 `runs` 和记录总数 `total`。每页 20 条 |
| `POST` | 创建工具，初始 `version` 为 1 |
| `PUT /{tool}` | 提交完整配置和当前版本，编辑或切换启用状态 |
| `DELETE /{tool}` | 提交 `request_id` 和当前 `version`，停用并移出工具列表 |
| `GET /{tool}/versions` | 返回该项目下此工具的版本快照和编辑人 |
| `POST /{tool}/approve` | 批准写入，提交 `request_id`、`version`、`arguments` 和 `confirmed: true` |
| `POST /{tool}/test` | 提交相同的请求号、版本和参数。真实目标另需 `live_confirmed: true`，此处不接受 `confirmed` |

创建本地模拟工具的请求示例如下。

```json
{
  "request_id": "fb4d4682b70746c7957ad70186a07553",
  "name": "模拟查询订单",
  "description": "检查订单参数",
  "destination": "mock.lookup",
  "access": "read",
  "enabled": true,
  "timeout_ms": 3000,
  "parameters": [
    {"name": "order_id", "type": "string", "required": true},
    {"name": "paid", "type": "boolean", "required": false}
  ]
}
```

名称限 64 字符，说明限 500 字符，超时范围 100 到 10000 毫秒。HTTPS 客户端另有 5 秒上限。请求体上限为 64 KiB。参数最多 24 个，名称为 1 到 48 个 ASCII 字符，以字母开头，只包含字母、数字、下划线。名称按大小写不敏感去重。调用时按定义的大小写精确匹配。

- `string` 接受非空文本，最多 2000 字符。
- `integer` 接受 JSON 整数字面量，绝对值不超过 9007199254740991。
- `number` 接受可用双精度浮点数表示的有限 JSON 数值。
- `boolean` 接受 `true` 或 `false`。

无参数时传 `arguments: {}`。选填参数可以省略。未知字段、重复键、空值、类型不符和缺少必填参数都会被拒绝。

## 批准与结果

每次新操作使用独立的 32 位小写十六进制 `request_id`。写入的批准和执行共用同一请求号。批准绑定项目、管理员、工具、版本和参数摘要，5 分钟内有效。不同内容复用请求号返回冲突。每次执行先在数据库登记，再调用适配器。并发重复请求只返回已登记的状态。真实请求将请求号放在 `Idempotency-Key` 头中。

| 状态 | 含义 |
| --- | --- |
| `approved`、`expired`、`revoked` | 待执行、批准过期、版本失效 |
| `running` | 已登记执行，尚未确认结果 |
| `succeeded` | 模拟成功、HTTP 204，或除 202 外带有效 JSON 回执的 2xx |
| `rejected` | 授权失败、明确拒绝，或除 408 外的 4xx |
| `unknown` | 超时、连接中断、202、重定向、服务端异常、无效回执，或登记执行后 30 秒仍无结果 |

遇到 `unknown` 时先凭请求号向目标服务核对。系统不会自动重发。相同请求在原权限和版本有效时只返回状态，不重放返回内容。JSON 回执限 16 KiB，仅首次响应可见。历史记录不保存参数原文、响应内容、请求头或供应商错误原文。审计事件使用 `business_api.create`、`update`、`delete`、`approve`、`start` 和 `finish` 的同一前缀。

## Go 调用边界

`(*App).ExecuteBusinessAPI(ctx context.Context, s Scope, in BusinessAPIRequest) (BusinessAPIResult, error)` 供内部应用调用。`BusinessAPIRequest` 包含 `ToolID`、`Version`、`RequestID` 和 `Arguments map[string]any`。调用方必须提供已认证的管理员身份。该入口检查权限和写入批准，当前仅可执行模拟目标。真实目标只向管理员明确确认的 HTTP 测试开放。

`BusinessAPIAdapter.Authorize` 负责检查项目及目标授权，`Execute` 负责带超时的单次调用。公开 HTTPS 适配器不转发登录凭据，不支持自定义认证头。第三方账户授权留在接口边界，未联调真实供应商。

在具备 `TEST_DATABASE_URL` 的环境执行 `go test -count=1 -run '^TestBusinessAPI' -v .`。测试使用隔离 PostgreSQL schema 和替身 HTTP 传输，不会向公网发出请求。
