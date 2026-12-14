# AI SSH Gateway Lite

自托管 SSH 诊断与操作网关。Windows 桌面版和 Docker 使用同一个 Go Core，支持密码或私钥、Host Key 指纹、独立客户端 Token、临时授权、逐次审批和审计。读取命令自动执行，非读取命令按设备开关逐次人工审批。

- [开发及验收依据](AI-SSH-Gateway-Lite-PRD-v1.1.md)
- [部署与恢复](docs/DEPLOYMENT.md)
- [MCP 用法](docs/MCP.md)
- [安全边界](docs/SECURITY.md)

## Windows

双击 `bin/v<版本>/x64/AI-SSH-Gateway-Lite-v<版本>-x64.exe` 打开管理窗口。它自带 Go 服务，默认监听 `127.0.0.1:18822`。在「服务器」登记目标和指纹，在「客户端与授权」创建 AI 客户端并分配设备，然后从客户端卡片查看和复制 Token。默认锁定，每次临时授权默认 5 分钟。

关闭窗口会停止服务。单击「隐藏到托盘」可保持服务运行，从托盘或者再次双击程序可恢复窗口。桌面数据存放在 Windows 用户配置目录下的 `AI-SSH-Gateway-Lite`。

从源码构建需要 Windows、WebView2、Go 1.26、Node.js 22.12+。在项目根目录运行：

~~~powershell
./deploy/windows/build.ps1
go test -tags desktop,production ./...
~~~

## Docker

[初始化数据目录和两个独立密钥](docs/DEPLOYMENT.md)后运行 `docker compose up --build -d`，在 `http://127.0.0.1:18822/` 使用管理员 Token 登录。管理员 Token 与 AI 客户端 Token 权限独立。

## macOS

在没有桌面版的 Mac 上以 Headless 网页模式运行。首次启动初始化 `~/Library/Application Support/AI-SSH-Gateway-Lite`（主密钥与管理员 Token），打印管理员 Token 并自动打开 `http://127.0.0.1:18822/`：

~~~sh
./deploy/macos/start.sh
~~~

脚本优先使用 `bin/asg-server-darwin-<架构>` 预编译服务，不存在时用本机 Go 构建。Token 同时保存在数据目录的 `admin.token`。
