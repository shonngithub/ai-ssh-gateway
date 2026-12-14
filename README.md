# AI SSH Gateway Lite

自托管 SSH 诊断与操作网关。Windows 桌面版、Docker 与 macOS 共用同一个 Go Core 和 React 管理界面，为 AI 客户端提供受控的 SSH 命令通道：凭据加密托管、临时授权、读取自动放行、非读取逐次审批、全程审计。

**简体中文** | [English](README_EN.md)

## 预览

| 客户端与授权 | 服务器 |
| --- | --- |
| ![客户端与授权](docs/images/preview-clients.png) | ![服务器](docs/images/preview-servers.png) |

![操作记录](docs/images/preview-audit.png)

## 特性

- **凭据不离开网关**：AI 客户端只提交设备别名，地址与密码/私钥由管理员登记，AES-256-GCM 加密保存；Windows 桌面版用当前用户 DPAPI 保护主密钥。
- **默认锁定 + 临时授权**：按 AI 客户端发放 1/5/10/30 分钟授权窗口，窗口绑定设备集合；到期或撤销即拒绝新请求并取消待审批任务。
- **混合审批模式**：常用只读命令（`ps`、`df`、`journalctl`、`docker ps`、Windows 的 `type`/`ipconfig`、PowerShell `Get-*` 等）自动执行；含管道、重定向、命令链、命令替换或未收录的命令，在设备开启审批时逐次人工批准，同一命令在授权窗口内可沿用批准结果。命令范围不预定义，分类器为内置过渡实现，后续由导入规则替代。
- **两种接入**：MCP Streamable HTTP（`/mcp`）与等价 REST（`/api/v1/`），另附 `asg.exe mcp stdio` STDIO 桥接。
- **可审计**：30 天审计窗口、任务结果保留、输出限长与已登记凭据脱敏；查看/重置客户端 Token 均记入审计。
- **Token 隔离**：管理员 Token 与 AI 客户端 Token 权限独立，AI Token 不能调用任何管理、授权或审批接口。

## 快速开始

### Windows 桌面版

双击 `bin/v<版本>/x64/AI-SSH-Gateway-Lite-v<版本>-x64.exe` 打开管理窗口。它自带 Go 服务，默认监听 `127.0.0.1:18822`。在「服务器」登记目标和指纹，在「客户端与授权」创建 AI 客户端并分配设备，然后从客户端卡片查看和复制 Token。默认锁定，每次临时授权默认 5 分钟。

关闭窗口会停止服务。单击「隐藏到托盘」可保持服务运行，从托盘或者再次双击程序可恢复窗口。桌面数据存放在 Windows 用户配置目录下的 `AI-SSH-Gateway-Lite`。

### Docker

[初始化数据目录和两个独立密钥](docs/DEPLOYMENT.md)后运行 `docker compose up --build -d`，在 `http://127.0.0.1:18822/` 使用管理员 Token 登录。管理员 Token 与 AI 客户端 Token 权限独立。

### macOS

以 Headless 网页模式运行。首次启动初始化 `~/Library/Application Support/AI-SSH-Gateway-Lite`（主密钥与管理员 Token），打印管理员 Token 并自动打开 `http://127.0.0.1:18822/`：

~~~sh
chmod +x deploy/macos/start.sh   # 从其他系统拷贝后可能丢失执行位
./deploy/macos/start.sh
~~~

脚本优先使用 `bin/asg-server-darwin-<架构>` 预编译服务，不存在时用本机 Go 构建。Token 同时保存在数据目录的 `admin.token`。

## MCP 工具

| 工具 | 输入 | 用途 |
| --- | --- | --- |
| `list_servers` | 无 | 列出当前客户端可见的启用设备 |
| `get_authorization_status` | 无 | 查询授权状态与剩余时间 |
| `ssh_exec` | `device`、`command`、可选 `timeout` | 提交命令；读取命令直接执行，非读取命令按审批策略返回 `PENDING_APPROVAL` |
| `get_task_result` | `task_id` | 轮询本客户端任务结果 |

配置与审批流程详见 [docs/MCP.md](docs/MCP.md)。

## Headless 配置

| 变量 | 说明 |
| --- | --- |
| `ASG_DATA_DIR` | 私有数据目录，必填 |
| `ASG_MASTER_KEY_FILE` | 含 64 位十六进制字符的主密钥文件，必填 |
| `ASG_ADMIN_TOKEN` / `ASG_ADMIN_TOKEN_FILE` | 管理员 Token，二选一 |
| `ASG_LISTEN` | 监听地址，默认 `127.0.0.1:18822` |
| `ASG_WEB_DIR` | 管理界面静态文件目录 |

## 构建与发布

- Windows：`./deploy/windows/build.ps1 -Go <go 路径>`；追加 `-Msi` 生成安装包（需要 WiX v4）。桌面 exe 内嵌图标资源（`cmd/desktop/rsrc.syso`，由 `app.ico` 经 rsrc 生成）。
- 源码测试：`go test -tags desktop,production ./...`。
- 发布：推送 `v*` 标签触发 [GitHub Actions](.github/workflows/release.yml)，自动构建 Windows exe/MSI、macOS（arm64/amd64 含启动脚本的压缩包）与 Linux Headless 服务并创建 Release。标签需与 `internal/gateway/gateway.go` 中的 `Version` 一致。

## 开源协议

本项目采用 [PolyForm Noncommercial License 1.0.0](LICENSE)：仅允许非商业用途，软件按原样提供、不附带任何担保，许可方不承担任何责任；商业使用需另行获得授权。

## 文档

- [开发及验收依据（PRD）](AI-SSH-Gateway-Lite-PRD-v1.1.md)
- [部署与恢复](docs/DEPLOYMENT.md)
- [MCP 用法](docs/MCP.md)
- [安全边界](docs/SECURITY.md)
- [架构](docs/ARCHITECTURE.md)
