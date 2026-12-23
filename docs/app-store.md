# 应用商店

项目管理员在 **AI 中心 > 应用商店** 管理本项目的应用。页面路径为 `/settings/team/appstore`。支持按中英文名称搜索，按类别和安装状态筛选。

**启用授权** 只允许本项目在选定范围内使用应用。当前服务没有注册应用商店的外部适配器。本地预检不发起网络请求、不发送客户数据，也不扣费。

## 应用和权限

| 应用 ID | 配置来源 | 可选权限 |
| --- | --- | --- |
| `platform` | 项目模型的积分模式 | 机器人回复、文字处理 |
| `byok` | 项目模型的自带密钥模式 | 机器人回复、文字处理 |
| `coze-cn`、`coze-global` | 国内版或国际版的机器人 ID，分别授权 | 机器人回复 |
| `dify` | 已发布的应用 ID | 机器人回复、文字处理 |
| `gptbots` | 机器人 ID | 机器人回复 |
| `openai-responses` | Responses 模型名 | 机器人回复、文字处理 |
| `google-text` | 文字翻译项目 ID | 文字处理 |
| `google-voice` | 语音转写项目 ID | 音频转写 |

权限代码分别为 `bot.reply`、`tool.text` 和 `tool.voice`。生成回复不包含向客户发送消息的权限。

平台和自带密钥模式引用[项目模型设置](ai.md)的版本。模型设置变更会使原绑定失效。撤销应用授权保留项目模型和其他业务使用的密钥。

第三方应用只保存目标 ID 和服务端凭据别名，例如 `ref:sales`。别名格式为 `ref:` 加 1 至 31 个小写字母、数字、下划线或连字符，以小写字母开头。服务端按项目和应用隔离解析。接口只返回是否保存过别名。禁止提交密钥、网址或代码。

## 项目接口

前缀为 `/api/projects/{project}/appstore`。读取和修改都要求当前用户为项目管理员。

`GET` 返回 `catalog`、`project.model` 和按应用 ID 索引的 `project.installed`。未安装过的应用初始版本为 0。卸载后仍保留版本和累计用量，状态为 `absent`。

`POST /{app}/{action}` 提交当前 `version`，成功后返回最新目录和项目状态。版本冲突返回 409。除预检外，每次成功操作均增加版本号，旧任务无法使用新授权。

| 操作 | 数据与结果 |
| --- | --- |
| `install` | 安装后为 `disabled`，默认无权限 |
| `save` | 提交 `grants` 数组。项目模型另传 `model_version`，第三方应用另传 `target` 和 `credential_ref`。别名留空沿用本应用原引用。保存后停用授权 |
| `enable` | 至少选中一个允许的权限才能启用授权，状态为 `enabled` |
| `disable` | 停用授权，保留配置 |
| `check` | 检查本地配置、权限、模型版本和适配器。更新 `checks`、`checked_at` 和 `last_check`，不改变授权 |
| `revoke` | 停用并清空配置、权限和凭据引用 |
| `uninstall` | 清除安装信息并撤销授权，保留历史统计 |

`storeProvider.Check` 仅检查本地绑定。默认返回 `provider_missing`。适配器检查通过时的 `local_ready` 只表示本地引用可用。服务商侧令牌的吊销需由服务商另行执行。审计事件为 `appstore.<action>`，详情只记录应用 ID。

## 机器人和工具接入

使用商店应用的后端任务须携带项目 ID、应用 ID、权限和排队时的授权版本。每次实际执行或重试前，在业务事务中调用 `authorizeStoreApp(ctx, tx, project, appID, scope, version)`。校验失败立即停止。事务持有授权行的共享锁。卸载后无法发起后续调用，已经交给服务商的请求无法追回。

`recordStoreAppUse(ctx, tx, project, appID, scope, version, requestID, units)` 再次校验授权并登记一次已接受的操作。同一项目和应用下的请求号只能登记一次，重复登记返回 409。调用方负责实际派发、核价和结算。页面累计展示调用次数、用量单位和最近调用时间。本地预检单独统计。其他模块直接使用项目模型的调用不计入商店。

## 验证范围

设置隔离测试库的 `TEST_DATABASE_URL` 后执行 `go test -count=1 -run '^TestAppStore' -v .`。测试覆盖项目隔离、权限收回、凭据引用隔离、旧版本失效、重新安装、调用去重与本地适配器契约。未接入外部供应商或真实计费。
