#!/bin/bash
# AI SSH Gateway Lite — macOS 启动脚本（Headless 网页模式）
# 首次运行初始化数据目录、主密钥和管理员 Token，之后直接复用。
# 管理界面默认 http://127.0.0.1:18822/ ，Ctrl+C 停止服务。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DATA_DIR="${ASG_DATA_DIR:-$HOME/Library/Application Support/AI-SSH-Gateway-Lite}"
KEY_FILE="$DATA_DIR/master.key"
TOKEN_FILE="$DATA_DIR/admin.token"
WEB_DIR="$ROOT/cmd/desktop/web"
LISTEN="${ASG_LISTEN:-127.0.0.1:18822}"

umask 077
mkdir -p "$DATA_DIR"
chmod 700 "$DATA_DIR"

if [ ! -f "$KEY_FILE" ]; then
  openssl rand -hex 32 > "$KEY_FILE"
  chmod 600 "$KEY_FILE"
  echo "已生成主密钥: $KEY_FILE"
fi
if [ ! -f "$TOKEN_FILE" ]; then
  openssl rand -hex 32 > "$TOKEN_FILE"
  chmod 600 "$TOKEN_FILE"
  echo "已生成管理员 Token: $TOKEN_FILE"
fi

case "$(uname -m)" in
  arm64) ARCH=arm64 ;;
  x86_64) ARCH=amd64 ;;
  *) echo "不支持的 CPU 架构: $(uname -m)" >&2; exit 1 ;;
esac

BIN="$ROOT/bin/asg-server-darwin-$ARCH"
if [ -f "$BIN" ] && [ ! -x "$BIN" ]; then
  chmod +x "$BIN" 2>/dev/null || true
fi
if [ ! -x "$BIN" ]; then
  if command -v go >/dev/null 2>&1; then
    echo "未找到预编译服务，正在用本机 Go 构建…"
    (cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$BIN" ./cmd/server)
    chmod +x "$BIN"
  else
    echo "错误: 缺少 $BIN，且本机没有安装 Go。请安装 Go 1.26+ 后重试，或在其他机器上执行:" >&2
    echo "  CGO_ENABLED=0 GOOS=darwin GOARCH=$ARCH go build -trimpath -o bin/asg-server-darwin-$ARCH ./cmd/server" >&2
    exit 1
  fi
fi

if [ ! -f "$WEB_DIR/index.html" ]; then
  echo "错误: 缺少 Web 管理界面资源 $WEB_DIR。请在有 Node.js 的机器上于 frontend/ 运行 npm ci && npm run build。" >&2
  exit 1
fi

ADMIN_TOKEN="$(tr -d '[:space:]' < "$TOKEN_FILE")"
URL="http://127.0.0.1:${LISTEN##*:}/"

printf '\n管理界面: %s\n管理员 Token: %s\n（Token 保存在 %s，可随时查看；稍后自动打开浏览器）\n\n' "$URL" "$ADMIN_TOKEN" "$TOKEN_FILE"
if command -v pbcopy >/dev/null 2>&1; then
  printf '%s' "$ADMIN_TOKEN" | pbcopy
fi
( sleep 1; open "$URL" ) &

exec env \
  ASG_DATA_DIR="$DATA_DIR" \
  ASG_MASTER_KEY_FILE="$KEY_FILE" \
  ASG_ADMIN_TOKEN_FILE="$TOKEN_FILE" \
  ASG_WEB_DIR="$WEB_DIR" \
  ASG_LISTEN="$LISTEN" \
  "$BIN"
