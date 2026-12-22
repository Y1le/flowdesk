# 客户字段

项目所有者在 `/settings/customer-fields` 管理字段。每个项目同时最多显示 50 个字段，可修改显示名称、排序和权限。标识以小写英文字母开头，后续可用小写字母、数字和下划线，最多 48 个字符。已保存的标识和类型固定，选项可以追加和调整顺序。删除字段会一并删除已填值，界面需要二次确认。只需暂时撤下时可取消显示。

## 读写规则

| 客服编辑 | SDK 写入 | 可修改主体 |
| --- | --- | --- |
| 关 | 关 | 均不可修改 |
| 开 | 关 | 项目成员 |
| 关 | 开 | 已认证访客本人 |
| 开 | 开 | 项目成员及已认证访客本人 |

资料栏只返回可见字段，隐藏时即使开启客服编辑，项目成员也无法通过该接口读写。隐藏不撤销 SDK 授权。关闭 SDK 写入、停用插件、访客凭证过期即时阻止后续访客写入。写入事件保留字段标识、来源及对象标识，审计不记录字段内容。

## 接口

管理端前缀为 `/api/projects/{project}`。所有者通过 `GET /customer-fields` 和 `POST /customer-fields` 查看或新增定义。修改用 `PATCH /customer-fields/{field}`，提交完整定义和版本号。删除用 `DELETE /customer-fields/{field}?version=…`。

聊天资料栏通过 `GET /contacts/{contact}/fields` 获取字段和当前值。保存到同一路径的 PATCH 请求应带上 `key`、`value`、定义的 `version` 与值的 `revision`。版本冲突返回 409，重读资料后再编辑。

访客端从现有访客会话取得令牌。请求仅绑定该凭证所属访客，禁止传入目标联系人的标识。首次发言前允许保存字段，在产生聊天联系人后自动关联。此接口只写入，不返回客服保存的字段内容。

```js
await fetch('/api/widget/' + encodeURIComponent(widgetKey) + '/fields', {
  method: 'PATCH',
  credentials: 'omit',
  headers: {
    Authorization: 'Bearer ' + visitorToken,
    'Content-Type': 'application/json'
  },
  body: JSON.stringify({key: 'order_level', value: 'VIP'})
})
```

成功响应包含新 `revision`。SDK 可传入上次修订号做并发控制。未传时覆盖本人该字段的最新值。示例用于插件同源运行环境，不通过宿主页面共享令牌，也未开放跨域消息写入。

字段值支持文本（最多 2000 字符）、数字、日期（YYYY-MM-DD）、布尔、单选（选项字符串）和多选（无重复的选项字符串数组）。用 JSON `null` 清空。每个选择字段最多 100 个选项。

配置测试数据库后运行 `go test -count=1 -run '^TestField' -v .`。存储测试需要 `TEST_DATABASE_URL`。原站的完整字段类型清单、标识约束与 SDK 兼容协议仍待比对。
