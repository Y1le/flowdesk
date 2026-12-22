# P031 知识库与 P033 问题确认

`/ai-agent/knowledge` 管理项目文本资料。`/ai-agent/questions` 处理人工提交的问题。两页共用项目成员身份与权限。

- 项目管理员可以添加文档或 FAQ、修改、停用、查版本和删除。载入历史版本后需要再次保存，产生一个新版本。删除需要确认，会同时删除正文与历史版本。
- 成员可检索本项目已启用的当前版本，也可提交问题和建议答复。普通成员只能看自己的问题。管理员可查看全项目队列，填写最终答复或驳回原因。
- 审核通过时，在同一数据库事务中写入新 FAQ 和第一版记录，并更新问题状态。并发审批只允许一份最终答复入库。驳回、待确认问题及原始建议均不进入知识检索。删除 FAQ 后问题审核记录仍保留。
- 检索按知识库名称精确筛选。输入多个词时，标题或正文必须包含每个词。中文支持连续子串，英文忽略大小写，`%` 和 `_` 作为普通字符匹配。完整标题优先，随后按更新时间倒序。每页 20 条。当前使用 PostgreSQL 文本查询。

## 接口

基址为 `/api/projects/{project}/knowledge`。

| 方法和相对路径 | 行为 |
| --- | --- |
| GET 根路径 | 查询 `library`、`kind`、`q`、`page`、`status`。默认只返回启用项。仅管理员可查 `disabled`。 |
| POST 根路径 | 提交 `library`、`kind`、`title`、`body`、`enabled`。类型为 `document` 或 `faq`。 |
| PUT `/{entry}` | 提交完整内容和经过核对的当前 `version`，冲突返回 409。 |
| DELETE `/{entry}` | 请求正文提供当前 `version`。 |
| GET `/{entry}/versions` | 按版本倒序显示作者、更新时间和内容。 |
| GET `/questions` | 按 `pending`、`approved`、`rejected` 过滤，默认待确认。 |
| POST `/questions` | 提交 `library`、`title` 及可选的 `body` 建议答复。 |
| POST `/questions/{question}` | 管理员提交 `version`、`decision` 和 `body`。`approve` 填最终答复，`reject` 填驳回原因。 |

名称上限 64 个字符，标题 240 个字符，正文 16000 个字符。操作日志只记动作与记录编号。执行 `go test -count=1 -run '^TestKnowledge' -v .` 验证隔离、权限、版本、检索及并发审核。

目前支持录入纯文本。文件解析、素材及话术同步、多答复自动归纳、向量检索、员工按库授权和模型调用均需后续接入。知识库名称只是筛选条件，不能代替员工的授权范围。
