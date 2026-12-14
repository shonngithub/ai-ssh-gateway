# AI SSH Gateway Lite — 产品需求文档（PRD）

| 项目 | 内容 |
|---|---|
| 文档版本 | v1.1 |
| 产品名称 | AI SSH Gateway Lite |
| 仓库名称 | `ai-ssh-gateway` |
| 文档日期 | 2026-12-11 |
| 状态 | 需求已确认；作为 MVP 开发及验收依据 |
| 技术路线 | Go + React/TypeScript + Wails + MCP + SQLite |
| 交付平台 | Windows 桌面版、Docker Headless 版 |

> 本文整合已确认的 PRD v1.0 与 v1.1 架构决策。补充的安全实现细节及默认参数为建议开发基线，不代表功能已经实现或测试通过。仅允许使用测试环境和虚构凭据进行开发验证。

## 1. 产品定位与目标

AI SSH Gateway Lite 是轻量级、自托管的 AI SSH 凭据代理。管理员在独立管理界面配置目标设备的 SSH 账号、密码或私钥；AI 客户端通过 MCP 请求远程操作，不需要获得原始 SSH 凭据。系统默认锁定，管理员按 AI 客户端临时授权，普通查询自动执行，危险操作单独审批，到期或主动关闭后停止接受操作。

### 1.1 核心目标

- 安全托管多台设备的 SSH 凭据，不通过 AI 工具接口、日志或响应返回明文凭据。
- 默认 5 分钟授权，按 AI 客户端独立控制，并限制可访问设备。
- 混合权限模式：预定义安全查询自动执行；修改、删除、重启及未知命令须人工审批。
- 管理员可随时撤销授权，关闭网关后不继续提供服务。
- 同一套 Go 核心支持 Windows 桌面和 Docker，无需外部数据库、Redis 或消息队列。
- 管理界面简洁，最少操作即可添加设备、开启授权、处理审批和查看记录。

### 1.2 非目标（MVP 不做）

企业堡垒机、多租户、复杂 RBAC、Web Terminal、SFTP 文件管理、会话录像、设备自动发现、跳板机、批量执行、独立 Worker 集群、第三方通知、自动化工作流、独立 Windows Service。CLI 仅提供必要的 MCP 桥接和基础诊断，不扩展为运维平台。

## 2. 用户角色与使用流程

| 角色 | 能力 |
|---|---|
| 管理员 | 管理设备、凭据、AI Token、授权窗口、审批、操作记录及网络配置 |
| AI 客户端 | 查询可见设备与授权状态、发起 SSH 操作、读取自己的任务结果；不可自我授权、审批或读取凭据 |

典型流程：管理员添加服务器并核验 Host Key → 创建 AI 客户端及设备授权 → AI 配置 MCP → 网关默认锁定 → 管理员开启 5 分钟授权 → AI 查询自动执行或发起审批 → 管理员批准/拒绝具体操作 → 返回结果并记录 → 主动关闭或到期自动锁定。

## 3. 功能需求

### 3.1 服务器管理（DEV）

| ID | 需求 | 优先级 |
|---|---|---|
| DEV-01 | 新增、编辑、删除、启用、禁用服务器 | P0 |
| DEV-02 | 唯一别名、名称、IP/域名、端口（默认 22）、用户名、备注 | P0 |
| DEV-03 | 支持密码、SSH 私钥及私钥 Passphrase | P0 |
| DEV-04 | 手动连接测试；首次连接展示指纹，管理员核验并确认；后续指纹不一致则拒绝 | P0 |
| DEV-05 | 编辑凭据时允许保留原凭据或替换，不返回已保存明文 | P0 |
| DEV-06 | 禁用、删除或修改关键连接信息时撤销相关授权与待审批任务 | P0 |

支持 Linux、DSM、OpenWrt/iStoreOS、WSL、Windows OpenSSH 等兼容 SSH 的目标；命令模板按平台适配，不承诺所有系统具有相同命令。禁止 AI 提供任意连接地址或 SSH 凭据来绕过设备清单。

### 3.2 凭据保险库（VLT）

| ID | 需求 | 优先级 |
|---|---|---|
| VLT-01 | AES-256-GCM 加密保存密码、私钥及 Passphrase | P0 |
| VLT-02 | 每次加密使用唯一随机 nonce，绑定记录标识及版本作为附加认证数据 | P0 |
| VLT-03 | 主密钥独立于 SQLite、镜像和源码，文件权限受限 | P0 |
| VLT-04 | 管理接口仅接收新增/替换凭据，不提供明文读取或导出接口 | P0 |
| VLT-05 | SSH 执行模块仅在需要认证时解密；不在日志、错误、任务结果中输出秘密 | P0 |
| VLT-06 | 提供备份和恢复说明，缺失主密钥时拒绝解密，不自动覆盖旧密钥 | P0 |

Windows 建议采用 DPAPI 或等效系统保护机制保护主密钥；Docker 使用独立受限挂载的密钥文件。密文数据库与主密钥不得放在可被 AI 任意读取的共享目录。Go 无法普遍保证内存中的秘密立即清零，不作此承诺。

### 3.3 AI 客户端（CLI）

- 每个 AI 客户端独立名称、随机 Token、启用状态、允许设备集合、创建时间、最后使用时间。
- Token 采用至少 256 位密码学随机数，服务端保存 SHA-256 摘要，创建时只展示一次。
- 支持吊销和重新生成 Token；禁用客户端或吊销 Token 时同步撤销授权、取消相关任务。
- 管理员认证与 AI Token 分离；AI Token 不得调用任何管理、授权或审批接口。
- 客户端只能访问自己的任务及结果，不能通过枚举任务 ID 越权访问其他客户端数据。

### 3.4 临时授权（AUTH）

| 参数 | 规则 |
|---|---|
| 初始状态 | LOCKED（默认关闭） |
| 默认时长 | 5 分钟 |
| 可选时长 | 1、5、10、30 分钟 |
| 授权对象 | 单个 AI 客户端 |
| 设备范围 | 管理员指定设备，或该客户端当前允许的全部设备（授权时固定集合） |
| 续期 | 必须管理员明确确认，不静默延长 |
| 手动关闭 | 立即撤销 |
| 自动关闭 | 服务端到期检查 |
| 重启/退出 | 不恢复临时授权 |

授权状态：`LOCKED`、`AUTHORIZED`、`EXPIRED`、`REVOKED`。后两种与未授权等效。

授权窗口保存在内存中，使用服务端单调时间判断；前端倒计时只作展示。每次请求及实际派发前都必须重新验证客户端、设备、授权窗口、审批状态。授权或审批不跨越窗口生效。到期或撤销时拒绝新请求、取消排队及待审批任务、关闭相关 SSH 通道并请求取消运行任务。无法确认远程进程已结束时标记 `UNKNOWN`；撤销不等于回滚已执行操作。

### 3.5 混合命令策略（POL）

| 类别 | 行为 | 示例 |
|---|---|---|
| SAFE_READ | 有效授权内自动执行 | 固定模板 `uptime`、`df -h`、`free -h`、`docker ps` |
| APPROVAL_REQUIRED | 有效授权内逐次人工审批 | 重启服务、修改文件、安装软件、未知命令、复杂 Shell |
| DENIED | 拒绝 | 网关凭据导出、网关管理接口越权、审计删除、未授权设备访问 |

实现要求：

- 只读自动放行采用精确的固定命令模板及严格参数约束，而非前缀、关键词或宽松正则匹配。
- 管道、重定向、命令链、子 Shell、命令替换、脚本、未知参数默认进入审批，不得按安全前缀放行。
- 不依赖 Shell 解析器证明任意命令安全；固定模板使用平台明确的命令、严格参数及安全引用，避免参数注入和隐式执行。
- `journalctl`、`ps`、配置读取、Docker 日志等可能暴露敏感信息，不默认开放任意参数或路径；仅在定义安全范围后加入模板。
- 对未知命令的人工审批只代表用户授权，不代表系统已验证其安全性。拥有远端 root/Docker 权限的命令可能读取远端秘密；不能保证通过字符串过滤阻止所有此类操作。
- 不允许在网关自身宿主机上给 AI 提供能够读取网关密钥的远端权限；这是部署安全边界，而非命令分类器可单独保证的能力。

### 3.6 人工审批（APR）

管理员可看到客户端、目标设备、账号标识、完整命令（对已知秘密脱敏）、请求时间、风险提示、有效期及当前状态。提供允许本次、拒绝本次两种操作。

审批必须绑定不可变的请求 ID、客户端、设备、连接配置版本、命令及参数摘要、授权窗口 ID；批准仅可消费一次。审批有效期不得超过授权剩余时间。执行前重新校验，撤销后不得执行已批准但尚未开始的任务。审批不允许批量通配，不允许 AI 代批。

### 3.7 SSH 执行与任务（SSH）

- 单次 SSH Exec，不提供交互式 Shell、端口转发或任意文件传输工具。
- 校验已登记 Host Key；连接、执行均设置超时；输出区分 stdout、stderr、exit code。
- 建议默认执行超时 30 秒、最大 120 秒，且不得超出有效授权窗口；默认最大返回输出 64 KiB（可配置）。
- 同时限制连接数、任务数、输出和请求体大小；首版目标至少 5 个并发任务，需实测。
- 不因断线自动重试可能具有副作用的命令；记录远端状态未知。
- 任务状态：`PENDING_APPROVAL`、`QUEUED`、`RUNNING`、`SUCCESS`、`FAILED`、`DENIED`、`EXPIRED`、`CANCELLED`、`TIMEOUT`、`UNKNOWN`。
- 返回内容按不可信数据处理，不能用远端文本自动修改网关策略或进行授权。已知秘密尽量脱敏；不得声称可识别全部敏感信息。

### 3.8 审计（AUD）

记录请求 ID、时间、客户端、设备别名、账号标识、命令摘要/脱敏内容、策略结果、授权及审批记录、执行状态、退出码和耗时。包括被拒绝、到期、撤销的请求。默认保留 30 天（可调整），限制任务输出持久化大小；AI 无删除审计权限。密码、私钥、Token、主密钥不得出现在日志中。

## 4. 管理界面需求

统一 React + TypeScript 前端，Windows 通过 Wails WebView2 展示，Docker 通过浏览器访问。建议支持中文和英文、浅色/深色模式；中文优先。页面保持三个主入口。

| 页面 | 内容 |
|---|---|
| 仪表盘 | AI 客户端列表、授权倒计时、1/5/10/30 分钟快捷授权、设备范围、立即关闭、待审批列表；内嵌客户端及 Token 管理 |
| 服务器 | 设备列表、新增/编辑/删除、启用/禁用、凭据替换、Host Key 核验、手动测试连接 |
| 操作记录 | 按时间、客户端、设备、结果筛选，查看授权/审批事件及任务结果 |

交互规范：默认展示锁定状态；授权前清楚展示客户端与设备范围；危险操作展示完整请求及剩余有效期；过期后审批按钮失效；撤销按钮醒目且无需再次复杂确认。管理界面必须有独立登录认证，Web 管理会话采用安全 Cookie 和 CSRF 防护；首次初始化管理员不得使用固定默认密码。

## 5. AI 接入设计

### 5.1 协议及传输

MCP 为主要 AI 接入协议，REST 为管理和第三方集成补充，所有入口共享一套权限检查和任务服务。使用官方 Go MCP SDK，支持 STDIO 与 Streamable HTTP。具体依赖版本在技术验证后锁定。

| 传输 | 使用场景 | 说明 |
|---|---|---|
| STDIO | 本机 Codex、Claude Code 等 | `asg mcp stdio` 作为桥接进程，只调用已运行网关的 MCP 接口，不读取凭据库 |
| Streamable HTTP | Docker、NAS、局域网及远程 AI | `/mcp`，Bearer Token，远程使用 HTTPS 或安全隧道 |
| REST | 管理界面、第三方集成 | 管理与 AI 接口分离，AI 路由执行相同授权策略 |

不承诺所有 AI 产品支持自定义 HTTP Header 或相同配置格式；在实际客户端验证。支持本地 MCP 的客户端可使用 STDIO Bridge，远程 MCP 客户端需满足其认证及网络访问要求；OAuth 不列为 MVP 必需项。

### 5.2 MCP 工具

| 工具 | 参数 | 返回 |
|---|---|---|
| `list_servers` | 无 | 客户端可访问的设备别名、名称、平台，不返回 SSH 凭据 |
| `get_authorization_status` | 无 | 当前授权状态、设备范围、剩余秒数 |
| `ssh_exec` | `device`、`command`、可选 `timeout` | 任务 ID、状态及可用结果，审批时返回待审批状态 |
| `get_task_result` | `task_id` | 本客户端任务状态、脱敏输出及退出码 |

`ssh_exec` 请求示例：

```json
{"device":"nas","command":"df -h","timeout":30}
```

审批响应示例：

```json
{"task_id":"task_example","status":"PENDING_APPROVAL","expires_in":120}
```

执行结果示例：

```json
{"task_id":"task_example","status":"SUCCESS","exit_code":0,"stdout":"example output","stderr":"","truncated":false}
```

### 5.3 客户端配置示意

支持远程 HTTP 与 Header 的 MCP 客户端（具体语法按客户端调整）：

```json
{
  "mcpServers": {
    "ai-ssh-gateway": {
      "url": "https://gateway.example.com/mcp",
      "headers": {"Authorization": "Bearer ${ASG_TOKEN}"}
    }
  }
}
```

STDIO 桥接示意（Token 由本地客户端的安全配置注入；不在命令行参数中传递秘密）：

```json
{
  "mcpServers": {
    "ai-ssh-gateway": {
      "command": "asg.exe",
      "args": ["mcp", "stdio"],
      "env": {"ASG_URL": "http://127.0.0.1:18822"}
    }
  }
}
```

上述为通用配置示意，不是特定 Codex 配置文件。网关 Token 本身是可撤销的访问凭据，仍须避免进入对话和日志。STDIO 不应将调试日志写入协议 stdout。

## 6. 技术架构

```mermaid
flowchart TD
    A[AI 客户端] --> B[MCP STDIO Bridge / HTTP]
    C[管理员 Web / Wails] --> D[管理 REST API]
    B --> E[Go Core: 认证与授权]
    D --> E
    E --> F[混合策略与人工审批]
    F --> G[SSH 执行模块]
    H[加密凭据库 / 独立主密钥] --> G
    G --> I[目标 SSH 设备]
    E --> J[SQLite / 审计]
    G --> J
```

| 模块 | 选型 |
|---|---|
| 核心 | Go，标准 HTTP 服务 |
| 桌面 | Wails v3 目标版本，Windows WebView2 |
| 前端 | React + TypeScript + Vite + shadcn/ui |
| SSH | `golang.org/x/crypto/ssh` |
| MCP | 官方 Go SDK |
| 数据库 | SQLite，优先纯 Go 驱动以简化跨平台构建 |
| 加密 | AES-256-GCM；系统安全随机数 |
| 部署 | Windows 桌面程序、Docker 单容器 Headless |
| 默认端口 | 18822 |

Go Core 不依赖 Wails；Windows 与 Docker 采用独立程序入口，共享业务模块、前端源码和数据模型。Wails 及 SDK 具体版本和 Windows ARM64 兼容性需通过构建验证，不预先承诺。

### 6.1 Windows 桌面版

- 桌面主进程内启动 Go Core，不安装 Windows Service，不产生独立常驻后台服务。
- 默认只监听 loopback；外部 STDIO Bridge 经本机受认证 HTTP 访问运行中的 Core，桌面退出后 Bridge 不得自行启动持有凭据的后台实例。
- 最小化到托盘可保持运行；关闭窗口行为应明确提示，托盘显示当前授权；用户主动退出时撤销全部授权、停止 HTTP 监听、关闭 SSH 通道并释放数据库。
- 应用重启仅恢复配置，授权全部锁定；支持单实例运行，避免多个进程共享数据库及授权状态。
- Windows AMD64 为首版目标；ARM64 在实际依赖验证后发布。发布 EXE/安装包，检查 WebView2 运行环境。

**关键限制：** 单进程桌面应用与同一 Windows 用户身份下拥有任意文件、进程或管理员访问能力的 AI 无法形成强安全边界。DPAPI 通常也不能隔离同一用户权限下的进程。若要求防范此类 AI 主动读取本机凭据，应改用独立受限 OS 身份/虚拟机或独立 Docker 主机部署，并限制 AI 对该主机的访问；不应把桌面版描述为能抵御本机管理员。

### 6.2 Docker 版

单容器、单进程，无 Wails、无独立数据库。默认端口仅发布到宿主机 loopback。容器内部通常监听 `0.0.0.0:18822`，宿主机端口映射负责限制对外范围；不要将容器内绑定 `127.0.0.1` 与宿主机端口发布混淆。

| 访问模式 | 配置 |
|---|---|
| 本机（默认） | `127.0.0.1:18822:18822` |
| 局域网 | 明确配置宿主机 LAN 地址或 `0.0.0.0:18822:18822`，同时启用认证及 TLS/可信安全隧道 |
| HTTPS 远程 | Caddy/Nginx/Traefik 反向代理；后端不直接暴露公网，转发 Authorization 并正确处理 MCP 流式响应 |

示意 Compose（镜像名称为占位，实际发布后替换）：

```yaml
services:
  gateway:
    image: ai-ssh-gateway:local
    ports:
      - "127.0.0.1:18822:18822"
    environment:
      ASG_LISTEN: "0.0.0.0:18822"
      ASG_DATA_DIR: /data
      ASG_MASTER_KEY_FILE: /run/secrets/master.key
    volumes:
      - ./data:/data
      - ./secrets/master.key:/run/secrets/master.key:ro
    read_only: true
    tmpfs:
      - /tmp
    cap_drop: [ALL]
    security_opt:
      - no-new-privileges:true
    restart: unless-stopped
```

实际镜像须以非 root 用户运行，确保数据目录和密钥文件权限匹配；部署说明提供安全的初始化步骤。禁止 privileged、Docker Socket、宿主机敏感目录挂载。镜像目标支持 Linux AMD64/ARM64；群晖/Ubuntu/Docker Desktop 是目标环境，实际兼容性需验证。

## 7. 数据模型及接口边界

| 数据表/存储 | 内容 |
|---|---|
| `devices` | 设备、连接配置版本、启用状态、Host Key |
| `credentials` | 加密载荷、nonce、密钥版本、设备引用 |
| `clients` | AI 客户端元数据及 Token 摘要 |
| `client_devices` | 客户端设备授权关系 |
| `tasks` | 请求摘要、状态、脱敏输出、时间 |
| `approvals` | 一次性审批及绑定数据 |
| `audit_logs` | 请求、授权、审批、执行事件 |
| `settings` | 管理员认证及非敏感配置 |
| 内存 | 临时授权窗口及运行中的任务取消句柄 |

凭据表可采用独立 `vault.db`；建议首版使用 `gateway.db` 和独立主密钥，是否分库由实现成本决定，但不能把分库当作 OS 级安全边界。数据库迁移须版本化。备份需记录密钥恢复要求。

管理 REST 路由建议：`/admin/v1/devices`、`/admin/v1/clients`、`/admin/v1/authorizations`、`/admin/v1/approvals`、`/admin/v1/audits`、`/admin/v1/settings`。AI API 若开放 REST，独立位于 `/api/v1`，不复用管理员会话授权。MCP 位于 `/mcp`。所有外部接口都必须认证（健康检查可只返回非敏感状态）；限制 Origin、请求大小、速率及并发，防范本机网页跨域攻击和 DNS rebinding。

## 8. 建议项目结构

```text
ai-ssh-gateway/
├── cmd/
│   ├── desktop/         # Wails 桌面入口
│   ├── server/          # Docker Headless 入口
│   └── asg/             # MCP STDIO Bridge / 基础 CLI
├── internal/
│   ├── core/
│   ├── device/
│   ├── vault/
│   ├── auth/
│   ├── authorization/
│   ├── policy/
│   ├── approval/
│   ├── ssh/
│   ├── mcp/
│   ├── api/
│   ├── audit/
│   └── storage/
├── frontend/
├── deploy/
│   ├── docker/
│   └── windows/
├── tests/
├── docs/
│   ├── PRD.md
│   ├── ARCHITECTURE.md
│   ├── SECURITY.md
│   ├── MCP.md
│   └── DEPLOYMENT.md
├── Dockerfile
├── docker-compose.yml
├── README.md
└── SECURITY.md
```

## 9. 安全边界与威胁模型

保护目标：不向 AI 工具暴露 SSH 原始凭据；未经授权不能执行命令；单客户端授权不会扩散；审批不可重放；日志不泄露已知秘密。

可信边界：管理员、网关执行环境及主密钥存储受信；AI 请求、远端输出、HTTP 请求均不可信。宿主机 root、Windows 管理员、可读取进程内存或密钥文件的主体，以及已攻陷网关的攻击者不在轻量架构可抵御范围内。若 AI 可 SSH 登录网关宿主机且拥有 root/Docker 权限，不得宣称凭据隔离有效。

参考项目： [classfang/ssh-mcp-server](https://github.com/classfang/ssh-mcp-server)、[xiongjiwei/mcp-ssh](https://github.com/xiongjiwei/mcp-ssh)、[MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)、[Wails](https://wails.io/)。这些是设计参考，未在本次文档生成中进行源码审计或重新核验依赖版本。

## 10. 开发与验收计划

| 阶段 | 交付物 |
|---|---|
| P1 技术验证 | Go Core、Windows/Wails 构建、Docker 构建、MCP 两种传输最小验证 |
| P2 凭据与设备 | SQLite、加密、主密钥、Host Key 核验、设备 CRUD |
| P3 MCP 与授权 | 独立 Token、设备范围、5 分钟授权、SSH Exec |
| P4 安全审批 | 精确安全模板、一次性审批、撤销、超时、审计 |
| P5 UI | 三页管理界面、倒计时、托盘及退出生命周期 |
| P6 发布 | Docker Compose、Windows 安装包、测试、部署与安全文档 |

### 10.1 验收清单

- [ ] 能新增多台 SSH 设备，测试密码和私钥认证，Host Key 变化后拒绝连接。
- [ ] 数据库中无明文凭据；管理及 AI 接口均不返回保存后的明文；日志无测试秘密。
- [ ] 客户端 A 的 Token 不可访问客户端 B 的任务、设备、授权或管理接口。
- [ ] 默认锁定；授权 5 分钟后安全模板可执行；其他客户端保持锁定。
- [ ] 使用可控测试时钟验证到期边界；待审批、排队任务过期后不能派发。
- [ ] 手动撤销立即拒绝新请求，运行任务进入取消流程，远端未知状态准确记录。
- [ ] 重启、桌面退出、Token 吊销及设备禁用后不存在旧授权复用。
- [ ] 命令链、管道、重定向、命令替换和危险参数不能通过安全模板绕过审批。
- [ ] 审批内容不可替换、跨客户端使用或重放；并发审批只允许一次派发。
- [ ] 输出限长、超时、并发限制有效；断线后不会重复执行副作用命令。
- [ ] MCP STDIO 与 Streamable HTTP 均可调用统一 Core；至少验证一个真实兼容客户端，记录版本。
- [ ] Windows 桌面退出后不残留监听服务；托盘行为与界面提示一致。
- [ ] Docker 默认仅宿主机 loopback 可访问；LAN 及 HTTPS 配置经过验证。
- [ ] Docker 镜像无真实凭据、不以 root 运行、不挂载 Docker Socket。
- [ ] README、SECURITY、部署及恢复说明完整，明确同用户/宿主机高权限风险。

测试应使用本地临时 OpenSSH 容器或测试 fixture、虚构账号及测试密钥，不连接用户真实设备。发布前执行 Go 单元/集成测试、竞态测试、前端构建及必要端到端测试；Windows 和 Docker 构建结果需分别记录，不能以未验证的目标替代实测结果。

## 11. 版本记录与待验证事项

| 版本 | 变更 |
|---|---|
| v1.0 | 轻量 MVP、5 分钟授权、按客户端授权、混合审批、加密托管 |
| v1.1 | Go + Wails + React；Windows 桌面内置后台；Docker 默认本机、可配置 LAN/HTTPS；MCP STDIO + HTTP |

本次文档补充的建议实现细节包括：本机桥接使用受认证 HTTP、固定授权设备快照、主密钥保护策略、任务超时及输出上限、Docker 端口绑定方式、审批绑定字段、同用户攻击边界。具体 Wails/Go/MCP 依赖版本、Windows ARM64 构建、实际客户端兼容性及性能均需在开发中验证。

本文档不包含真实服务器信息或真实 Token；生成文档本身不创建仓库、不执行 SSH、不修改 Work 任务状态。此前已确认启动开发的授权不因本文档生成而变更。
