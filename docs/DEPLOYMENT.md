# 部署与恢复

## Windows

桌面 Wails 进程直接启动 Go Core，程序退出时撤销内存授权并关闭 SSH 连接。默认使用 `%APPDATA%\AI-SSH-Gateway-Lite`。保留该目录的访问权限为当前 Windows 用户。Headless 服务和桌面版默认使用相同的本机端口，应分别启动。

## Docker

准备两个独立的 256 位随机值。以下 Linux 示例要求在项目目录运行，按宿主机需要使用 sudo。两个文件不要放进源码或镜像。

~~~sh
set -C
umask 077
mkdir -p secrets
sudo install -d -o 65532 -g 65532 -m 0700 data
openssl rand -hex 32 > secrets/vault.key
openssl rand -hex 32 > secrets/admin.token
sudo chown 65532:65532 secrets/vault.key secrets/admin.token
sudo chmod 0400 secrets/vault.key secrets/admin.token
docker compose up --build -d
~~~

以上初始化只用于新部署。已有部署请保留原密钥文件，重新生成会导致原凭据无法解密。管理员可在宿主机安全地从 `secrets/admin.token` 取得管理 Token，打开 `http://127.0.0.1:18822/` 登录。Windows Docker Desktop 使用绑定挂载时，应检查容器的 UID 65532 可读密钥并可写数据目录，宿主机文件仍由当前可信用户保护。

| 模式 | 部署方式 |
| --- | --- |
| 本机 | 默认 `127.0.0.1:18822`，回环接入 |
| 局域网 | 设置 `ASG_PUBLISH_IP` 为宿主机指定 LAN 或可信 VPN 地址，并通过 TLS 或可信 VPN 传输 Token |
| HTTPS 远程 | 同一宿主机上的反向代理转发 `/mcp`，容器端口继续仅发布到宿主机回环地址 |

Caddy 示例，将域名替换为自己的域名。此路由将管理页面保留在本机，远端 MCP 客户端仍须发送独立 Token。

~~~caddyfile
gateway.example.com {
    @mcp path /mcp
    handle @mcp {
        reverse_proxy 127.0.0.1:18822
    }
    handle {
        respond 404
    }
}
~~~

代理须保留 `Authorization` 及 MCP 协议请求头。该配置假设 Caddy 直接运行在宿主机。Caddy 若运行在另一容器中，应使用独立共享网络，将上游地址改为服务名，保持网关端口的发布范围受限。

### 直接启动 Headless

| 变量 | 作用 |
| --- | --- |
| `ASG_DATA_DIR` | 私有数据目录，必填 |
| `ASG_MASTER_KEY_FILE` | 含 64 位十六进制字符的文件，必填 |
| `ASG_ADMIN_TOKEN_FILE` | 管理员 Token 文件，或设置 `ASG_ADMIN_TOKEN`，二选一 |
| `ASG_LISTEN` | 监听地址，缺省 `127.0.0.1:18822` |
| `ASG_WEB_DIR` | React 静态文件目录，Docker 已内置 |
| `ASG_PUBLISH_IP` / `ASG_PUBLISH_PORT` | Compose 的宿主机发布地址与端口 |
| `ASG_GOPROXY` | Compose 构建时的 Go 模块代理，默认使用官方代理 |

## macOS

以 Headless 网页模式运行，管理界面在浏览器中使用。数据目录缺省为 `~/Library/Application Support/AI-SSH-Gateway-Lite`（0700），首次运行自动生成 `master.key` 与 `admin.token`（0600）；已有部署请保留原文件，重新生成会导致原凭据无法解密。预编译服务为 `bin/asg-server-darwin-arm64` 与 `bin/asg-server-darwin-amd64`，可在任意装有 Go 1.26 的机器交叉编译：

~~~sh
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o bin/asg-server-darwin-arm64 ./cmd/server
~~~

启动脚本按 `uname -m` 选择二进制，缺失时尝试用本机 Go 构建，随后打开 `http://127.0.0.1:18822/`：

~~~sh
chmod +x deploy/macos/start.sh   # 从其他系统拷贝后可能丢失执行位
./deploy/macos/start.sh
~~~

管理员登录使用数据目录中的 `admin.token`，脚本启动时会打印并复制到剪贴板。环境变量与下方「直接启动 Headless」一节相同；监听地址可通过 `ASG_LISTEN` 覆盖。

## 备份和恢复

1. 正常退出桌面程序或停止容器。
2. 备份 `gateway.db`，并单独备份对应的 `vault.dpapi`、`master.key` 或 Docker `vault.key`。将每份备份分别限制访问。
3. 在停止状态下恢复同一对数据库和密钥，再启动。Windows DPAPI 恢复依赖原 Windows 用户及其 DPAPI 环境。
4. 核对设备和客户端，然后通过新授权窗口恢复使用。临时授权不会随备份恢复。

Docker 管理员 Token 可独立轮换，替换 `admin.token` 后重启。修改该文件不会重置客户端 Token 或解密密钥。

Windows 构建产物保存在 `bin/v<版本>/<架构>/`。EXE 和 MSI 文件名均包含版本号和架构。生成 MSI 需要 WiX v4，安装面向当前用户，并添加开始菜单入口。

~~~powershell
./deploy/windows/build.ps1 -Msi
~~~
