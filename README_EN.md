# AI SSH Gateway Lite

A self-hosted SSH diagnostics and operations gateway. The Windows desktop app, Docker, and macOS share one Go Core and one React admin UI, giving AI clients a controlled SSH command channel: encrypted credential custody, temporary authorization, automatic execution of read-only commands, per-command approval for everything else, and full auditing.

[简体中文](README.md) | **English**

## Screenshots

| Clients & authorization | Servers |
| --- | --- |
| ![Clients and authorization](docs/images/preview-clients.png) | ![Servers](docs/images/preview-servers.png) |

![Audit log](docs/images/preview-audit.png)

## Features

- **Credentials never leave the gateway**: AI clients only submit a device alias. Hosts and passwords/private keys are registered by the administrator and stored with AES-256-GCM; the Windows desktop app protects the master key with the current user's DPAPI.
- **Locked by default with temporary grants**: authorizations are issued per AI client for 1/5/10/30 minutes and bound to a device set. Expiry or revocation rejects new requests and cancels pending approvals.
- **Hybrid approval mode**: common read-only commands (`ps`, `df`, `journalctl`, `docker ps`, Windows `type`/`ipconfig`, PowerShell `Get-*`, ...) run immediately. Commands containing pipes, redirections, command chains, command substitution, or not in the built-in read set require one-time administrator approval when the device enables approval; identical commands reuse an approval within the same grant window. The command scope is intentionally not predefined - the built-in classifier is a stopgap to be replaced by imported rules.
- **Two access paths**: MCP Streamable HTTP (`/mcp`) and an equivalent REST API (`/api/v1/`), plus an `asg.exe mcp stdio` STDIO bridge.
- **Auditable**: 30-day audit window, bounded task retention, output length limits, and redaction of registered secrets. Viewing or rotating client tokens is audited.
- **Token isolation**: the admin token and AI client tokens have separate privileges; AI tokens cannot call management, authorization, or approval endpoints.

## Quick Start

### Windows desktop

Double-click `bin/v<version>/x64/AI-SSH-Gateway-Lite-v<version>-x64.exe` to open the admin window. It embeds the Go service, listens on `127.0.0.1:18822`, and keeps data under the `AI-SSH-Gateway-Lite` folder in your Windows user config directory. Register servers and host-key fingerprints in the "Servers" tab, create an AI client in "Clients & Authorization", then view and copy the token from the client card. Everything starts locked; temporary grants default to 5 minutes.

Closing the window stops the service. "Hide to tray" keeps it running; restore from the tray or by launching the app again.

### Docker

[Initialize the data directory and two independent keys](docs/DEPLOYMENT.md), then run `docker compose up --build -d` and sign in at `http://127.0.0.1:18822/` with the admin token. The admin token and AI client tokens have independent privileges.

### macOS

Run in headless web mode. The first start initializes `~/Library/Application Support/AI-SSH-Gateway-Lite` (master key and admin token), prints the token, and opens `http://127.0.0.1:18822/`:

~~~sh
chmod +x deploy/macos/start.sh   # executable bit may be lost when copied from another OS
./deploy/macos/start.sh
~~~

The script prefers the prebuilt `bin/asg-server-darwin-<arch>` service and falls back to building with the local Go toolchain. The token is also stored in `admin.token` in the data directory.

## MCP Tools

| Tool | Input | Purpose |
| --- | --- | --- |
| `list_servers` | none | List enabled devices visible to this client |
| `get_authorization_status` | none | Read grant status and remaining time |
| `ssh_exec` | `device`, `command`, optional `timeout` | Submit a command; read-only commands execute immediately, others return `PENDING_APPROVAL` per policy |
| `get_task_result` | `task_id` | Poll a task owned by this client |

See [docs/MCP.md](docs/MCP.md) for setup and the approval flow.

## Headless Configuration

| Variable | Description |
| --- | --- |
| `ASG_DATA_DIR` | Private data directory (required) |
| `ASG_MASTER_KEY_FILE` | File containing 64 hex digits (master key, required) |
| `ASG_ADMIN_TOKEN` / `ASG_ADMIN_TOKEN_FILE` | Admin token, pick one |
| `ASG_LISTEN` | Listen address, default `127.0.0.1:18822` |
| `ASG_WEB_DIR` | Static directory for the admin UI |

## Build & Release

- Windows: `./deploy/windows/build.ps1 -Go <go path>`; add `-Msi` for the installer (requires WiX v4). The desktop exe embeds its icon resource (`cmd/desktop/rsrc.syso`, generated from `app.ico` via rsrc).
- Tests: `go test -tags desktop,production ./...`.
- Releases: pushing a `v*` tag triggers [GitHub Actions](.github/workflows/release.yml), which builds the Windows exe/MSI, macOS archives (arm64/amd64 with the start script), and Linux headless binaries, then creates a Release. The tag must match `Version` in `internal/gateway/gateway.go`.

## License

Licensed under the [PolyForm Noncommercial License 1.0.0](LICENSE): noncommercial use only; the software is provided as is, without any warranty, and the licensor accepts no liability; commercial use requires a separate license.

## Documentation

- [PRD (development & acceptance reference)](AI-SSH-Gateway-Lite-PRD-v1.1.md)
- [Deployment & recovery](docs/DEPLOYMENT.md)
- [MCP usage](docs/MCP.md)
- [Security boundaries](docs/SECURITY.md)
- [Architecture](docs/ARCHITECTURE.md)
