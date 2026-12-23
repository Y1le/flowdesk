# 在本地核对 FlowDesk 页面

每次运行创建独立的 PostgreSQL schema 和“云帆商店”项目。所有姓名、订单、联系方式、账号和积分均为测试数据。页面操作会写入这个项目，刷新页面后仍可查看。

## 验证数据

客户列表预置 11 个客户。选择网站客服后可见主站 8 人及海外站 1 人。按站点筛选“海外站”，选择“查看会话”会直接打开对应的站点和对话。仅创建访客令牌、尚未发送首条消息的访客不进入列表。客户移入回收站后，原插件下的会话与统计保持不变。删除插件后，只有项目管理员可以在客户列表查看该来源和历史消息。

在项目根目录打开 PowerShell，将 `TEST_DATABASE_URL` 设为允许创建和删除 schema 的测试 PostgreSQL 连接串。未配置时，数据库测试会跳过。

```powershell
go test -p=2 -count=1 -v -run '^TestSampleWorkspaceIntegrity$' .
```

检查输出中的 `PASS` 和接口检查条数。此测试通过真实项目路由读取数据，无需 Redis 或前端构建。

## 启动页面

1. 先构建前端，或将 `TEST_WORKSPACE_WEB` 设为已有前端构建目录的绝对路径。默认读取 `web/dist/index.html`。
2. 将 `TEST_REDIS_URL` 设为本机测试 Redis 的连接串。服务不会读取 `REDIS_URL`。
3. 在第一个窗口运行下面的命令。将输出的 `.stop` 路径留给第二个窗口。

```powershell
$run = Join-Path $env:TEMP ("flowdesk-" + [guid]::NewGuid())
$env:TEST_WORKSPACE_READY = "$run.url"
$env:TEST_WORKSPACE_STOP = "$run.stop"
Write-Output $env:TEST_WORKSPACE_STOP
go test -p=2 -count=1 -timeout=50m -v -run '^TestSampleWorkspaceServer$' .
```

4. 打开测试输出中的本机网址。`.url` 文件也只包含该网址。服务仅监听回环地址，自动使用示例所有者身份。不要转发端口或填写真实凭据。

| 页面 | 可核对的数据 |
| --- | --- |
| 聊天、会话记录 | 周雨已转交林夏，吴桐在历史列表，顾晓已结束，何安再次咨询 |
| 客户、订单、工单、日程 | 方禾的换色订单与回访日程，周雨的换货工单 |
| 质检、会话分析 | 顾晓的评分、发货时效分类和消息证据 |
| 知识库、营销 | 售后手册、寄回说明文件、会员回访草稿 |
| 账号、积分、托管报表 | WhatsApp 和 LINE 模拟授权。托管结算 48 积分，剩余 1152 积分 |

模拟代理 sample-local 只在本测试进程中生效。演示的协议、出口和 Telegram 绑定均为本地模拟结果。请勿填写真实凭据。

服务不启动后台任务。发送消息、授权和支付使用测试适配器，外部模型关闭，业务工具仅允许内置模拟目标。开放平台的示例应用初始停用。接口检查不验证真实渠道投递或浏览器交互。

## 停止和清理

在第二个 PowerShell 窗口中运行下列命令，再粘贴第一个窗口打印的 `.stop` 路径。

```powershell
$stop = Read-Host '输入 .stop 文件的绝对路径'
New-Item -Path $stop -ItemType File
```

等待第一个窗口显示 `PASS`。服务在正常退出时删除 `.url` 文件和本次测试的 schema，保留停止标记。最长运行 45 分钟。强行终止进程可能留下测试数据。
