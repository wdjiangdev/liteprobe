#!/usr/bin/env bash
# LiteProbe 一键安装脚本
#   服务端: curl -fsSL https://raw.githubusercontent.com/wdjiangdev/liteprobe/main/install.sh | bash -s -- server --password 'xxx' [--listen 127.0.0.1:8090]
#   Agent : curl -fsSL https://你的面板/install.sh | bash -s -- agent --server https://你的面板 --token TOKEN [--name 名称]
#   卸载  : bash install.sh uninstall-agent | uninstall-server
#   升级  : bash install.sh upgrade-server [--version v0.1.0]
set -euo pipefail

REPO="wdjiangdev/liteprobe"
DEFAULT_VERSION="__LP_DEFAULT_VERSION__"   # 由服务端下发时替换为服务端版本
GH_MIRROR="${LP_GITHUB_MIRROR:-}"           # 可选 GitHub 加速前缀，如 https://ghproxy.example/
SERVER_DIR="/opt/liteprobe"
AGENT_DIR="/opt/liteprobe-agent"

if [ -t 1 ]; then # 无 TTY（如 komari 批量执行、cron）时不输出颜色码
  red() { printf '\033[31m%s\033[0m\n' "$*"; }
  green() { printf '\033[32m%s\033[0m\n' "$*"; }
else
  red() { printf '%s\n' "$*"; }
  green() { printf '%s\n' "$*"; }
fi
die() { red "错误: $*"; exit 1; }

[ "$(id -u)" = "0" ] || die "请使用 root 运行"
[ "$(uname -s)" = "Linux" ] || die "仅支持 Linux"
command -v systemctl >/dev/null || die "需要 systemd"

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) die "不支持的架构: $(uname -m)" ;;
esac

fetch() { # url dest
  if command -v curl >/dev/null; then curl -fsSL --connect-timeout 10 --max-time 180 --retry 2 -o "$2" "$1"
  elif command -v wget >/dev/null; then wget -q -T 15 -t 2 -O "$2" "$1"
  else die "需要 curl 或 wget"; fi
}

gh_url() { # version file
  local v="$1" f="$2"
  if [ -z "$v" ] || [ "$v" = "latest" ] || [ "$v" = "__LP_DEFAULT_VERSION__" ] || [ "$v" = "dev" ]; then
    echo "${GH_MIRROR}https://github.com/${REPO}/releases/latest/download/${f}"
  else
    case "$v" in v*) ;; *) v="v$v" ;; esac
    echo "${GH_MIRROR}https://github.com/${REPO}/releases/download/${v}/${f}"
  fi
}

check_bin() { chmod +x "$1"; "$1" version >/dev/null 2>&1; }

MODE="${1:-}"; shift || true
LISTEN="127.0.0.1:8090"; PASSWORD="${LP_ADMIN_PASSWORD:-}"; VERSION="$DEFAULT_VERSION"
SERVER=""; TOKEN=""; NO_UPDATE=0; FROM=""; NAME=""; TRUSTED=""
while [ $# -gt 0 ]; do
  case "$1" in
    --listen) LISTEN="$2"; shift 2 ;;
    --port) LISTEN="127.0.0.1:$2"; shift 2 ;;
    --password) PASSWORD="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --server) SERVER="${2%/}"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --name) NAME="$2"; shift 2 ;;     # 注册时的节点名；也用于按名称认领「待接入」节点
    --trusted-proxies) TRUSTED="$2"; shift 2 ;;   # 反代来源 IP/CIDR（逗号分隔），只信任它们传来的真实 IP 头
    --no-update) NO_UPDATE=1; shift ;;
    --from) FROM="$2"; shift 2 ;;   # github | server
    *) die "未知参数: $1" ;;
  esac
done

install_server() {
  mkdir -p "$SERVER_DIR/data" "$SERVER_DIR/dist"
  chmod 700 "$SERVER_DIR/data"
  local tmp; tmp="$(mktemp -d)"
  green "下载 LiteProbe ($VERSION, $ARCH)…"
  fetch "$(gh_url "$VERSION" "liteprobe-linux-$ARCH")" "$tmp/liteprobe" || die "下载失败，可设置 LP_GITHUB_MIRROR 加速"
  check_bin "$tmp/liteprobe" || die "二进制无法运行"
  # 供 Agent 从面板下载的双架构二进制
  for a in amd64 arm64; do
    if [ "$a" = "$ARCH" ]; then cp "$tmp/liteprobe" "$tmp/liteprobe-linux-$a"
    else fetch "$(gh_url "$VERSION" "liteprobe-linux-$a")" "$tmp/liteprobe-linux-$a" || red "警告: $a 二进制下载失败（该架构 Agent 将改从 GitHub 下载）"; fi
  done
  systemctl stop liteprobe 2>/dev/null || true
  install -m 755 "$tmp/liteprobe" "$SERVER_DIR/liteprobe"
  for a in amd64 arm64; do [ -f "$tmp/liteprobe-linux-$a" ] && install -m 755 "$tmp/liteprobe-linux-$a" "$SERVER_DIR/dist/liteprobe-linux-$a"; done
  rm -rf "$tmp"
  local gen=""
  if [ ! -f "$SERVER_DIR/data/data.json" ] || [ -n "$PASSWORD" ]; then
    if [ -z "$PASSWORD" ]; then PASSWORD="$(head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 16)"; gen=1; fi
    "$SERVER_DIR/liteprobe" passwd --data "$SERVER_DIR/data" --password "$PASSWORD" >/dev/null
  fi
  # 升级时没传 --trusted-proxies 就沿用旧服务里的设置
  if [ -z "$TRUSTED" ] && [ -f /etc/systemd/system/liteprobe.service ]; then
    TRUSTED="$(sed -n 's/.*--trusted-proxies \([^ ]*\).*/\1/p' /etc/systemd/system/liteprobe.service | head -n1)"
  fi
  local tp=""
  [ -n "$TRUSTED" ] && tp=" --trusted-proxies $TRUSTED"
  cat >/etc/systemd/system/liteprobe.service <<EOF
[Unit]
Description=LiteProbe server
After=network-online.target docker.service
Wants=network-online.target

[Service]
ExecStart=$SERVER_DIR/liteprobe server --listen $LISTEN --data $SERVER_DIR/data --dist $SERVER_DIR/dist$tp
Restart=always
RestartSec=3
NoNewPrivileges=true
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now liteprobe >/dev/null 2>&1
  sleep 1
  systemctl is-active --quiet liteprobe || die "服务启动失败: journalctl -u liteprobe -n 50"
  green "LiteProbe 服务端已启动: http://$LISTEN  （后台 /admin）"
  [ -n "$gen" ] && green "已生成管理员密码: $PASSWORD （仅显示这一次，请妥善保存）"
  echo "建议用 Nginx/Caddy/Cloudflare Tunnel 反代到 https 域名，并在 后台-设置 填写公开访问地址。"
}

install_agent() {
  [ -n "$SERVER" ] && [ -n "$TOKEN" ] || die "需要 --server 和 --token"
  case "$NAME" in *[\"\\%\$\`]*) die "--name 不能包含引号、反斜杠、% \$ 或反引号" ;; esac
  mkdir -p "$AGENT_DIR"
  local tmp; tmp="$(mktemp)"
  local ok=""
  if [ "$FROM" != "server" ]; then
    green "从 GitHub Releases 下载 Agent ($ARCH)…"
    if fetch "$(gh_url "$VERSION" "liteprobe-linux-$ARCH")" "$tmp" 2>/dev/null && check_bin "$tmp"; then ok=1; fi
  fi
  if [ -z "$ok" ]; then
    green "从面板下载 Agent ($ARCH)…"
    fetch "$SERVER/download/agent-linux-$ARCH" "$tmp" && check_bin "$tmp" && ok=1 || true
  fi
  [ -n "$ok" ] || die "Agent 下载失败"
  systemctl stop liteprobe-agent 2>/dev/null || true
  install -m 755 "$tmp" "$AGENT_DIR/liteprobe"
  rm -f "$tmp"
  rm -f "$AGENT_DIR/agent.json"   # 新 token 生效（自动注册的节点 token 会重新写入）
  local extra=""
  [ "$NO_UPDATE" = "1" ] && extra=" --no-update"
  local name_line=""
  [ -n "$NAME" ] && name_line="Environment=\"LP_NAME=$NAME\""
  cat >/etc/systemd/system/liteprobe-agent.service <<EOF
[Unit]
Description=LiteProbe agent
After=network-online.target
Wants=network-online.target

[Service]
Environment=LP_TOKEN=$TOKEN
$name_line
ExecStart=$AGENT_DIR/liteprobe agent --server $SERVER --config $AGENT_DIR/agent.json$extra
Restart=always
RestartSec=5
MemoryMax=64M

[Install]
WantedBy=multi-user.target
EOF
  chmod 600 /etc/systemd/system/liteprobe-agent.service
  systemctl daemon-reload
  systemctl enable --now liteprobe-agent >/dev/null 2>&1
  sleep 1
  systemctl is-active --quiet liteprobe-agent || die "Agent 启动失败: journalctl -u liteprobe-agent -n 50"
  # 等待最多 30 秒确认已连上面板（Agent 先探测公网 IP，再注册/认领节点）
  local since line="" i
  since="$(date '+%Y-%m-%d %H:%M:%S' -d '-5 sec' 2>/dev/null || true)"
  for i in $(seq 1 30); do
    line="$(journalctl -u liteprobe-agent --no-pager -o cat ${since:+--since "$since"} 2>/dev/null | grep -E 'connected as node|server: ' | tail -n 1 || true)"
    [ -n "$line" ] && break
    sleep 1
  done
  case "$line" in
    *"connected as node"*) green "LiteProbe Agent 安装成功：${line#*connected as }" ;;
    *"server: "*) die "Agent 已启动但面板拒绝连接（${line#*server: }），请检查 --token" ;;
    *) green "LiteProbe Agent 已启动（30 秒内未确认连接，稍后在面板查看；日志: journalctl -u liteprobe-agent -n 50）" ;;
  esac
}

uninstall_unit() { # name dir
  systemctl disable --now "$1" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/$1.service"
  systemctl daemon-reload
  rm -rf "$2"
  green "$1 已卸载"
}

case "$MODE" in
  server) install_server ;;
  upgrade-server)
    [ -f "$SERVER_DIR/liteprobe" ] || die "未安装服务端"
    install_server ;;
  agent) install_agent ;;
  uninstall-agent) uninstall_unit liteprobe-agent "$AGENT_DIR" ;;
  uninstall-server)
    read -r -p "将删除 $SERVER_DIR（含数据），确认？[y/N] " a </dev/tty || a=n
    [ "$a" = "y" ] || [ "$a" = "Y" ] || exit 0
    uninstall_unit liteprobe "$SERVER_DIR" ;;
  *) sed -n '2,6p' "$0" 2>/dev/null || true; die "用法: install.sh server|agent|upgrade-server|uninstall-agent|uninstall-server [参数]" ;;
esac
