# AI SSH Gateway Lite · PRD v1.1

**版本状态**　已冻结  
**开发状态**　当前实现进度见 [项目说明](../README.md)。本文保留冻结时的需求。

v1.1 保留 v1.0 已确定的需求，并确认 Windows 桌面程序内置后台服务，Docker 支持本机、局域网和 HTTPS 远程访问，默认仅对本机开放。

## 1. 产品定位

AI SSH Gateway Lite 是跨平台、轻量级、自托管的 AI SSH 安全代理。

- 加密保存远程服务器账号密码和 SSH 私钥，AI 无法读取 SSH 凭据。
- 按 AI 客户端分别授权，默认关闭，开启后默认有效 5 分钟。
- 只读操作自动执行，修改操作人工审批，危险操作人工审批或禁止。
- 支持 Windows 桌面运行与 Docker 部署。
- 通过 MCP 接入 Codex、OpenClaw、Claude Code 等 AI 客户端。

## 2. 架构

| 形态 | 组成 |
| --- | --- |
| 统一 Go Core | SSH Engine、Credential Vault、MCP Server、REST API、临时授权、命令审批、SQLite、审计日志 |
| Windows 桌面版 | Wails v3 + React、进程内 Go Core、MCP STDIO Bridge、本地 SQLite、EXE / MSI |
| Docker 版 | Go Headless Server、Web 管理界面、MCP Streamable HTTP、REST API、持久化数据卷、Docker Compose |

### 2.1 Windows 桌面生命周期

Wails 桌面主进程启动和管理 Go Core。后台服务仅随桌面主进程运行，无需安装 Windows Service 或创建独立常驻进程。

| 操作 | 后台服务 |
| --- | --- |
| 最小化窗口，包括最小化到托盘 | 继续运行 |
| 关闭窗口并选择留在托盘 | 继续运行 |
| 退出程序 | 停止运行 |
| Windows 关机 | 停止运行 |

后台退出时停止监听、撤销授权并关闭 SSH 连接。下次启动恢复服务器配置，所有临时授权保持关闭。

### 2.2 Docker 网络访问

| 模式 | 初始状态 | 用途 |
| --- | --- | --- |
| 本机访问 | 默认开启 | 本机 AI |
| 局域网访问 | 手动开启 | 多设备 AI |
| HTTPS 远程访问 | 手动配置 | 异地 AI |

建议配置：

~~~yaml
environment:
  ASG_BIND_MODE: localhost
  ASG_PORT: 18822
~~~

| 监听模式 | 地址 |
| --- | --- |
| `localhost` | `127.0.0.1` |
| `lan` | `0.0.0.0` |
| `custom` | 自定义监听地址 |

Docker 默认发布端口须限定在宿主机回环地址。Go 进程在容器内的监听地址与 Docker 在宿主机的端口发布地址需要分别配置和验证。

- 默认禁止公网暴露，局域网访问必须使用独立 Token。
- 远程访问必须使用 HTTPS 或可信 VPN。
- 所有 MCP 请求均须认证，修改监听地址不得绕过认证。
- HTTPS 可经 Nginx、Caddy 或 Traefik 反向代理。代理须正确处理 MCP 会话和授权请求头，证书签发由代理或部署环境负责。

## 3. AI 接入

| 接入方式 | Windows | Docker | 用途 |
| --- | --- | --- | --- |
| MCP STDIO | 支持 | 通过桥接支持 | 本地 AI |
| MCP Streamable HTTP | 支持 | 支持 | 远程 AI |
| REST API | 支持 | 支持 | 第三方集成 |
| CLI | 支持 | 支持 | 命令行管理 |

所有入口共用 Go Core。MCP 工具固定为 `list_servers`、`get_authorization_status`、`ssh_exec`、`get_task_result`。授权和审批仅供管理端使用。

## 4. 安全规则

| 功能 | 规则 |
| --- | --- |
| 初始授权 | 关闭 |
| 授权时长 | 默认 5 分钟 |
| 授权对象 | 每个 AI 客户端独立授权 |
| 只读操作 | 授权有效时自动执行 |
| 修改操作 | 人工审批 |
| 危险操作 | 人工审批或禁止 |
| 手动撤销 | 立即失效 |
| 到期 | 自动失效 |
| 重启 | 所有授权关闭 |
| SSH 凭据 | 加密托管，永久禁止 AI 读取 |

## 5. 技术栈

| 模块 | 选型 |
| --- | --- |
| 后端与 HTTP | Go、Go HTTP |
| 桌面 | Wails v3、WebView2 |
| 前端 | React + TypeScript、shadcn/ui |
| SSH | `golang.org/x/crypto/ssh` |
| MCP | 官方 Go SDK |
| 数据库 | SQLite |
| 凭据加密 | AES-256-GCM |
| Token | 安全随机数生成，保存 SHA-256 摘要 |
| Windows IPC | 仅在桌面进程内通信，无需独立 Named Pipe 服务 |
| Docker | Headless Server |
| Linux 构建 | AMD64 / ARM64 |
| Windows 构建 | AMD64 / ARM64，须验证依赖兼容性 |

## 6. 规划目录

~~~text
ai-ssh-gateway/
├── cmd/
│   ├── desktop/
│   ├── server/
│   └── asg/
├── internal/
│   ├── core/
│   ├── ssh/
│   ├── vault/
│   ├── auth/
│   ├── authorization/
│   ├── policy/
│   ├── approval/
│   ├── mcp/
│   ├── api/
│   ├── audit/
│   └── storage/
├── frontend/
│   └── src/
├── desktop/
│   └── wails/
├── deploy/
│   ├── docker/
│   └── windows/
├── docs/
│   ├── PRD.md
│   ├── ARCHITECTURE.md
│   ├── SECURITY.md
│   ├── MCP.md
│   └── DEPLOYMENT.md
├── Dockerfile
├── docker-compose.yml
└── README.md
~~~

## 7. 交付规划

| 交付项 | 内容 |
| --- | --- |
| Windows 桌面版 | Wails 安装包、内置后台服务、WebView2 管理界面、托盘运行 |
| Docker 版 | 支持群晖 NAS、Ubuntu、Windows Docker Desktop，以及本机、局域网和 HTTPS 访问 |
| MCP Bridge / CLI | 为 AI 客户端提供本地 STDIO、远程 Streamable HTTP 接入以及命令行管理 |

实施启动后，优先验证同一个 Go Core 能否分别在 Windows 桌面入口和 Docker Headless 入口运行，并验证 MCP STDIO 和 Streamable HTTP 接入。通过后再开发完整管理界面。

## 8. 版本记录

| 版本 | 变更 |
| --- | --- |
| v1.0 | 确定轻量 MVP、5 分钟临时授权、混合审批、按 AI 客户端分别授权 |
| v1.1 | 确定 Go + Wails、Windows 内置后台服务、Docker 三种网络访问方式 |
