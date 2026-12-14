# MCP 使用

1. 在「客户端与授权」添加 AI 客户端，勾选服务器并复制新生成的 Token。服务器页面的「服务器标识」就是 AI 调用 `ssh_exec` 时的 `device` 参数。
2. 按下方的 HTTP 或 STDIO 方式配置 AI 客户端。可调用 `list_servers` 检查接入。
3. 回到管理界面点击「临时授权」，选择设备和时长后即可发起 SSH 命令。

每个客户端的 Token 长期有效，编辑客户端、授权到期或网关重启都可以继续使用原 Token。管理员可在客户端卡片点击「查看 Token」。旧版客户端可粘贴原 Token，校验后加密保存，AI 客户端的原配置继续有效。遗失或泄露时可手动重置，重置后需要更新 AI 客户端配置。

查看 Token 后，可以点击「生成 MCP 配置提示词」复制当前地址、认证请求头和配置步骤。提示词含真实 Token，请粘贴到要配置的受信 AI 客户端。

## Streamable HTTP

本机端点为 `http://127.0.0.1:18822/mcp`。在客户端设置 `Authorization: Bearer <客户端 Token>`。远程接入通过 HTTPS 或可信 VPN，客户端配置格式以实际软件为准。

## STDIO

客户端启动 `asg.exe mcp stdio`，通过环境注入 `ASG_TOKEN`。默认连接本机端点，其他端点通过 `ASG_URL` 配置。

## 工具

| 工具 | 输入和用途 |
| --- | --- |
| `list_servers` | 无参数，列出该客户端可见的启用设备 |
| `get_authorization_status` | 无参数，查看当前授权和剩余时间 |
| `ssh_exec` | `device`、`command`、可选 `timeout`，返回任务 ID 与状态 |
| `get_task_result` | `task_id`，轮询本客户端的任务 |

命令范围不预定义：常用读取命令（`cat`、`ls`、`ps`、`df`、`journalctl`、`docker ps` 等，以及 Windows 的 `type`、`dir`、`ipconfig` 等）自动执行；含管道、重定向、命令链、命令替换或未收录的命令视为非读取操作，在设备开启审批时逐次人工审批，设备关闭审批时直接执行。默认执行超时 30 秒，上限 120 秒。

`PENDING_APPROVAL` 表示该命令需要管理员批准（设备已开启审批的非读取操作）。Windows 桌面版发送系统通知，Docker 版在已登录的管理网页中弹出提醒并更新列表。管理员可在待审批列表核对设备和命令。请求等待最多 60 秒，超时自动拒绝。同一客户端在同一授权周期内对同一设备提交完全相同的命令，可沿用批准结果。批准后进入 `RUNNING`，再以 `get_task_result` 查询结果。

第三方程序也可使用相同的客户端 Bearer Token 调用 REST。支持 `GET /api/v1/servers`、`GET /api/v1/authorization`、`POST /api/v1/tasks` 和 `GET /api/v1/tasks/{id}`。任务参数、授权规则和所有权与 MCP 相同。
