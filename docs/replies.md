# 项目公共话术

客服台的 **话术** 按钮读取所在项目的文本模板。选中条目后，正文追加到当前回复或内部备注的草稿中，客服仍需手动发送。标题和分类只用于检索。项目管理员可在 **客户 → 话术库** 新建、修改和删除。客服可查阅和插入。

## 接口

所有请求都需要有效的员工登录会话和当前项目成员权限。以下路径相对于 `/api/projects/{project}`。POST、PUT 和 DELETE 使用 JSON 请求体。

| 方法和路径 | 访问角色 | 输入 | 成功结果 |
| --- | --- | --- | --- |
| GET `/replies` | 项目成员 | 无 | 按最后编辑时间倒排，包含 id、title、category、body、editor、updated_at 和 version |
| POST `/replies` | 项目管理员 | title、body、可选 category | id 和初始 version 1 |
| PUT `/replies/{reply}` | 项目管理员 | 完整正文、标题、分类、最新 version | id 和递增后的 version |
| DELETE `/replies/{reply}` | 项目管理员 | 最新 version | id 和删除前的 version |

标题和正文去除首尾空白后必填，最多分别 100、5000 个字符。分类可空，最多 64 个字符。标题在每个项目的话术库内唯一，大小写比较遵循数据库 lower 函数。其他项目可以使用同名条目。

未登录返回 401。权限不足返回 403。无效内容返回 400。标题冲突、过期版本或在当前项目找不到目标条目时返回 409。写入与审计、项目变更通知记录在同一事务中完成。操作日志仅记录条目编号与操作，不复制正文。

## 与参考实现的关系

Chatwoot 的 [CannedResponse](https://github.com/chatwoot/chatwoot/blob/d372548ec7fdbe71ca9a31fa50513a2578a28e39/app/models/canned_response.rb) 按账户限制快捷代码唯一性。本项目按话术库管理标题、分类与共享文本。个人话术和附件尚未实现。

## 公共话术库

所有成员都可在 `GET /replies/libraries` 查看本项目的库。管理员可创建话术库。原有话术迁入默认库。以下操作仅限项目管理员，使用 `POST /replies/libraries/{library}/` 下的接口。

- `import` 与 `export` 支持 UTF-8 CSV，表头按话术标题、话术内容、分类排列。一次最多导入 500 行及 256 KiB，标题冲突或内容无效则整批回滚。导出会转义公式前缀。
- `sync` 按话术与知识文档的版本关联到同名知识库。新建 FAQ 默认停用。勾选立即启用只影响新条目。再次同步保留已有启用状态，人工编辑冲突终止本次同步。删除话术时保留已发布的 FAQ。
- `ai-import` 仅接受管理员确认过的文本。服务端通过 `ReplyImportProvider` 校验项目授权，默认未连接返回 503。可注入已授权的免费预览服务，每次最多返回 50 条候选，预览不写入话术。付费模型需要另行接入预算与结算。管理员复核后通过 `reviewed` 入库。

## 回归测试

配置隔离测试数据库的 `TEST_DATABASE_URL` 后执行 `go test -run '^TestRepl' -count=1 -v`。测试使用临时 schema，覆盖跨项目、客服拒写、同名冲突、并发编辑的过期版本和审计记录。
