# 账号、项目和实时服务

客服台和访客页共用站点，使用不同身份。客服会话 Cookie 默认七天有效，访客令牌由插件管理。接口接受 JSON，成功返回 200，错误正文带有 `error`。当前供本项目 Vue 前端使用。外部开放平台的版本、签名和兼容性要单独设计。

## 工作台

| 方法与路径 | 请求或权限 | 行为 |
| --- | --- | --- |
| POST `/api/auth/register` | name、email、password、project、timezone | 创建用户、企业、首个项目和项目所有者，建立登录会话 |
| POST `/api/auth/login` | email、password | 验证并更换浏览器会话 |
| POST `/api/auth/logout` | 当前登录 Cookie | 服务端注销并清除 Cookie |
| POST `/api/auth/sandbox` | 本机显式添加 -sandbox 参数 | 新建体验企业及两个项目，退出后不能重新登录 |
| GET `/api/me` | 当前会话 | 返回用户及有成员关系的项目、角色、时区和插件设置，未登录时 user 为空 |
| POST `/api/projects` | tenant_id、name、timezone | 需在同一企业内已拥有项目，新项目独立管理 |
| POST `/api/invites/accept` | token | 有效期内一次性加入项目，角色为 agent |
| GET `/api/health` | 无业务数据 | 检查 PostgreSQL 和 Redis，不可用返回 503 |

## 项目内

以下路径相对于 `/api/projects/{project}`。每次请求先核实登录用户和该项目的成员关系。owner 管理该项目，agent 使用项目内客服能力。在一个项目为 owner 不自动获得其他项目的查看权。

| 方法与路径 | 权限 | 行为 |
| --- | --- | --- |
| PATCH 根路径 | owner | name、timezone、可选 widget_enabled，同时校验名称和时区 |
| GET `/members` | 成员 | 客服看不到其他成员的邮箱 |
| POST `/invites` | owner | 生成一次性邀请码，有效期 24 小时，数据库仅存摘要 |
| DELETE `/members/{member}` | owner | 移除客服，将其未结束的接待退回待分配 |
| GET `/reports?days=7` | 成员 | 支持今天、7 天、30 天，按项目时区的自然日计算 |
| GET `/audit` | owner | 最近 100 条项目操作 |
| GET `/providers` | 成员 | 外部服务配置状态，见[接入清单](providers.md) |
| GET `/events` | 成员 | WebSocket 升级，授权变更后断开，载荷仅为 sync |

## 写入与恢复

- 登录 Cookie 缺失或过期返回 401，已登录但不是项目成员返回 403。业务数据以项目编号过滤。PostgreSQL 行级安全、最小权限运行账号及细分角色仍在目标架构中。
- 业务事务写入 `changes`。Go worker 每 500 毫秒领取至多 200 行，同一项目合并为一次 Redis 提示，发布失败回滚。重复提示只触发重读。该队列不能用于直接触发外部付款或消息投递。
- WebSocket 在收到项目提示或每 20 秒心跳时复核授权，前端按当前项目读取快照，切换时丢弃旧项目的结果。访客窗口独立轮询公开历史。
- 报表以接待开始日期筛选接待段，去重会话代表现阶段的网站客户数。首响取已产生人工首响的样本，处理时长中位数取已结束的样本。消息按各自发送日期归属，自动回复计入发出量，系统活动和内部备注排除。尚待业务确认多渠道联系人合并、跨日归因和转接后绩效口径。
