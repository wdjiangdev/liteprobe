#!/usr/bin/env bash
# LiteProbe 一键安装脚本
#   服务端: curl -fsSL https://raw.githubusercontent.com/wdjiangdev/liteprobe/main/install.sh | bash -s -- server --password 'xxx' [--listen 127.0.0.1:8090]
#   Agent : curl -fsSL https://你的面板/install.sh | bash -s -- agent --server https://你的面板 --token TOKEN [--name 名称]
#   卸载  : bash install.sh uninstall-agent | uninstall-server
#   升级  : bash install.sh upgrade-server [--version v0.1.0]   （不带 --version 升到最新；未传的参数沿用现有服务设置）
# 所有下载都按 release 的 SHA256SUMS 校验，校验不通过即中止；镜像/面板地址须为 https（--allow-http 可放行）
set -euo pipefail

REPO="wdjiangdev/liteprobe"
DEFAULT_VERSION="__LP_DEFAULT_VERSION__"   # 由服务端下发时替换为服务端版本
GH_MIRROR="${LP_GITHUB_MIRROR:-}"           # 可选 GitHub 加速前缀，如 https://ghproxy.example/（必须 https）
ALLOW_HTTP="${LP_ALLOW_HTTP:-0}"            # 1 = 允许 http 镜像 / http 面板下载（不推荐）
SERVER_DIR="${LP_SERVER_DIR:-/opt/liteprobe}"
AGENT_DIR="${LP_AGENT_DIR:-/opt/liteprobe-agent}"
UNIT_DIR="${LP_UNIT_DIR:-/etc/systemd/system}"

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

fetch() { # url dest —— 默认只走 https（含重定向），防降级到 http 被中间人替换
  if command -v curl >/dev/null; then
    if [ "$ALLOW_HTTP" = "1" ]; then curl -fsSL --proto '=https,http' --proto-redir '=https,http' --connect-timeout 10 --max-time 180 --retry 2 -o "$2" "$1"
    else curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 180 --retry 2 -o "$2" "$1"; fi
  elif command -v wget >/dev/null; then
    if [ "$ALLOW_HTTP" = "1" ]; then wget -q -T 15 -t 2 -O "$2" "$1"
    else wget -q --https-only -T 15 -t 2 -O "$2" "$1"; fi
  else die "需要 curl 或 wget"; fi
}

is_concrete() { # 具体版本号（非 latest/dev/占位符）
  case "$1" in ""|latest|dev|"__LP_DEFAULT""_VERSION__") return 1 ;; *) return 0 ;; esac
}

gh_url() { # version file
  local v="$1" f="$2"
  if ! is_concrete "$v"; then
    echo "${GH_MIRROR}https://github.com/${REPO}/releases/latest/download/${f}"
  else
    case "$v" in v*) ;; *) v="v$v" ;; esac
    echo "${GH_MIRROR}https://github.com/${REPO}/releases/download/${v}/${f}"
  fi
}

# latest → 具体标签（跟随 releases/latest 跳转），避免下载二进制与 SHA256SUMS 之间正好发布新版本；失败则保持 latest
resolve_version() {
  is_concrete "$1" && { echo "$1"; return; }
  local u=""
  if command -v curl >/dev/null; then
    u="$(curl -fsSIL -o /dev/null -w '%{url_effective}' --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 30 "${GH_MIRROR}https://github.com/${REPO}/releases/latest" 2>/dev/null || true)"
  fi
  case "$u" in */releases/tag/v[0-9]*) echo "${u##*/tag/}" ;; *) echo latest ;; esac
}

sha256_of() {
  if command -v sha256sum >/dev/null; then sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null; then shasum -a 256 "$1" | awk '{print $1}'
  elif command -v openssl >/dev/null; then openssl dgst -sha256 "$1" | awk '{print $NF}'
  else return 1; fi
}

verify_sum() { # file name sumsfile —— 失败即返回非 0（fail closed）
  local want got
  want="$(awk -v f="$2" '{n=$2; sub(/^\*/, "", n)} n==f {print tolower($1); exit}' "$3" 2>/dev/null || true)"
  [ -n "$want" ] || { red "SHA256SUMS 中没有 $2"; return 1; }
  got="$(sha256_of "$1")" || { red "缺少 sha256sum/shasum/openssl，无法校验"; return 1; }
  [ "$got" = "$want" ] || { red "$2 SHA256 不匹配（期望 $want，实际 $got）"; return 1; }
}

gh_get() { # version file dest sumsfile —— 从 GitHub Releases 下载并校验
  fetch "$(gh_url "$1" "$2")" "$3" && verify_sum "$3" "$2" "$4"
}

require_https() { # url what
  case "$1" in
    https://*) return 0 ;;
    "") return 0 ;;
  esac
  [ "$ALLOW_HTTP" = "1" ] && { red "警告: $2 不是 https（已用 --allow-http 放行）"; return 0; }
  die "$2 必须是 https 地址（$1）；确需使用请加 --allow-http"
}

check_bin() { # file [expected-version]
  chmod +x "$1"
  local out; out="$("$1" version 2>/dev/null)" || return 1
  if [ -n "${2:-}" ] && is_concrete "$2" && [ "$out" != "${2#v}" ]; then red "版本不符：期望 ${2#v}，实际 $out"; return 1; fi
}

MODE="${1:-}"; shift || true
LISTEN=""; PASSWORD="${LP_ADMIN_PASSWORD:-}"; VERSION=""
SERVER=""; TOKEN=""; NO_UPDATE=0; FROM=""; NAME=""; TRUSTED=""
while [ $# -gt 0 ]; do
  case "$1" in
    --listen) LISTEN="$2"; shift 2 ;;
    --port) LISTEN="127.0.0.1:$2"; shift 2 ;;
    --password) PASSWORD="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --allow-http) ALLOW_HTTP=1; shift ;;
    --server) SERVER="${2%/}"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --name) NAME="$2"; shift 2 ;;     # 注册时的节点名；也用于按名称认领「待接入」节点
    --trusted-proxies) TRUSTED="$2"; shift 2 ;;   # 反代来源 IP/CIDR（逗号分隔），只信任它们传来的真实 IP 头
    --no-update) NO_UPDATE=1; shift ;;
    --from) FROM="$2"; shift 2 ;;   # github | server
    *) die "未知参数: $1" ;;
  esac
done
# 面板下发的脚本把 DEFAULT_VERSION 换成面板版本：Agent 默认装同版本；upgrade-server 不锁版本，默认升到最新
if [ -z "$VERSION" ]; then
  if [ "$MODE" = "upgrade-server" ]; then VERSION=latest; else VERSION="$DEFAULT_VERSION"; fi
fi
case "$MODE" in server|upgrade-server|agent) require_https "$GH_MIRROR" "LP_GITHUB_MIRROR" ;; esac
# 参数会拼进 systemd unit（ExecStart/Environment）：拒绝空白、引号、%（specifier）、$、反引号、分号等注入字符
bad_unit_value() { case "$1" in *[!A-Za-z0-9._:/,@+=-]*) return 0 ;; *) return 1 ;; esac; }
for v in "$LISTEN" "$TRUSTED" "$SERVER" "$TOKEN" "$VERSION" "$SERVER_DIR" "$AGENT_DIR" "$UNIT_DIR"; do
  [ -z "$v" ] || ! bad_unit_value "$v" || die "参数含不允许的字符（空白/引号/%/\$ 等）: $v"
done
case "$VERSION" in ""|latest|dev|v[0-9]*.[0-9]*.[0-9]*|[0-9]*.[0-9]*.[0-9]*) ;; *) die "--version 格式不对: $VERSION" ;; esac
UNIT="$UNIT_DIR/liteprobe.service"
LP_TMP=""
LOCK_DIR=""   # mkdir 锁（无 flock 时）由本进程创建，退出时删除
cleanup() {
  if [ -n "$LP_TMP" ]; then rm -rf "$LP_TMP"; fi
  if [ -n "$LOCK_DIR" ]; then rm -rf "$LOCK_DIR"; fi
}
trap cleanup EXIT

# 安装/升级/卸载互斥：同一台机器上同时跑两份（如批量下发重复执行）会互相覆盖二进制和服务单元
LOCK_FILE="${LP_LOCK_FILE:-/run/lock/liteprobe-install.lock}"
acquire_lock() {
  mkdir -p "$(dirname "$LOCK_FILE")" 2>/dev/null || true
  if command -v flock >/dev/null; then
    exec 9>"$LOCK_FILE" || die "无法创建锁文件 $LOCK_FILE"
    flock -w 300 9 || die "另一个 LiteProbe 安装/升级正在进行（等待 300 秒仍未结束），请稍后再试"
    return 0
  fi
  local d="$LOCK_FILE.d" n=0 pid
  until mkdir "$d" 2>/dev/null; do
    pid="$(cat "$d/pid" 2>/dev/null || true)"
    if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then # 持锁进程已不在：清理残留锁
      rm -rf "$d"; continue
    fi
    n=$((n + 1))
    [ "$n" -le 300 ] || die "另一个 LiteProbe 安装/升级正在进行（$d），请稍后再试；确认没有在运行可删除该目录"
    sleep 1
  done
  LOCK_DIR="$d"
  echo $$ >"$d/pid"
}

# 下载前检查可用空间：二进制约 8MB，服务端还要放双架构副本和升级备份，按 ≥60MB（约 3 倍以上）要求
MIN_FREE_KB=61440
check_space() { # dir...
  local d avail
  for d in "$@"; do
    avail="$(df -Pk "$d" 2>/dev/null | awk 'NR==2 {print $4}')" || avail=""
    case "$avail" in ""|*[!0-9]*) red "警告: 无法读取 $d 的可用空间，跳过检查"; continue ;; esac
    [ "$avail" -ge "$MIN_FREE_KB" ] || die "$d 可用空间不足：剩余 $((avail / 1024))MB，至少需要 $((MIN_FREE_KB / 1024))MB"
  done
}

unit_flag() { # flag —— 从现有服务单元的 ExecStart 读取参数值
  [ -f "$UNIT" ] || return 0
  sed -n "s/^ExecStart=.* $1 \([^ ]*\).*/\1/p" "$UNIT" | head -n1
}

health_check() { # expected-version —— 服务 active 且 /install.sh 返回的版本号正确
  local addr hostport body
  addr="${LISTEN%%,*}"
  case "$addr" in
    :*) hostport="127.0.0.1$addr" ;;
    0.0.0.0:*) hostport="127.0.0.1:${addr##*:}" ;;
    "[::]":*) hostport="[::1]:${addr##*:}" ;;
    *) hostport="$addr" ;;
  esac
  for _ in $(seq 1 30); do
    sleep 1
    systemctl is-active --quiet liteprobe || continue
    if command -v curl >/dev/null; then body="$(curl -fsS --max-time 5 "http://$hostport/install.sh" 2>/dev/null || true)"
    else body="$(wget -q -T 5 -O - "http://$hostport/install.sh" 2>/dev/null || true)"; fi
    case "$body" in *"DEFAULT_VERSION=\"$1\""*) return 0 ;; esac
  done
  return 1
}

BK=""
backup_server() { # 升级前备份 data（不含 data/backups）、二进制、dist、服务单元
  BK="$SERVER_DIR/upgrade-backups/$(date +%Y%m%d-%H%M%S)"
  mkdir -p "$BK/data"
  chmod 700 "$SERVER_DIR/upgrade-backups" "$BK"
  local f
  for f in "$SERVER_DIR/data"/* "$SERVER_DIR/data"/.[!.]*; do
    [ -e "$f" ] || continue
    [ "$(basename "$f")" = "backups" ] && continue
    cp -a "$f" "$BK/data/"
  done
  [ -f "$SERVER_DIR/liteprobe" ] && cp -a "$SERVER_DIR/liteprobe" "$BK/liteprobe"
  [ -d "$SERVER_DIR/dist" ] && cp -a "$SERVER_DIR/dist" "$BK/dist"
  [ -f "$UNIT" ] && cp -a "$UNIT" "$BK/liteprobe.service"
  green "已备份到 $BK"
  # 只保留最近 5 次升级备份
  find "$SERVER_DIR/upgrade-backups" -mindepth 1 -maxdepth 1 -type d -print0 2>/dev/null | sort -z | head -z -n -5 | xargs -0 -r rm -rf -- || true
}

rollback_server() {
  red "升级失败，回滚到升级前版本…"
  systemctl stop liteprobe 2>/dev/null || true
  local f
  for f in "$BK/data"/* "$BK/data"/.[!.]*; do
    [ -e "$f" ] || continue
    rm -rf "$SERVER_DIR/data/$(basename "$f")"
    cp -a "$f" "$SERVER_DIR/data/"
  done
  [ -f "$BK/liteprobe" ] && cp -a "$BK/liteprobe" "$SERVER_DIR/liteprobe"
  [ -d "$BK/dist" ] && { rm -rf "$SERVER_DIR/dist"; cp -a "$BK/dist" "$SERVER_DIR/dist"; }
  [ -f "$BK/liteprobe.service" ] && cp -a "$BK/liteprobe.service" "$UNIT"
  systemctl daemon-reload
  systemctl start liteprobe || true
  sleep 2
  if systemctl is-active --quiet liteprobe; then die "已回滚并恢复运行（备份保留在 $BK）。日志: journalctl -u liteprobe -n 50"
  else die "回滚后服务仍未运行，请手动检查（备份在 $BK）: journalctl -u liteprobe -n 50"; fi
}

install_server() {
  local existing=""
  [ -f "$SERVER_DIR/liteprobe" ] && [ -f "$UNIT" ] && existing=1
  # 未传的参数沿用现有服务单元（升级或重装都一样）
  [ -z "$LISTEN" ] && LISTEN="$(unit_flag --listen)"
  [ -z "$LISTEN" ] && LISTEN="127.0.0.1:8090"
  [ -z "$TRUSTED" ] && TRUSTED="$(unit_flag --trusted-proxies)"
  local envs=""
  [ -f "$UNIT" ] && envs="$(grep -E '^Environment=' "$UNIT" || true)"

  mkdir -p "$SERVER_DIR/data" "$SERVER_DIR/dist"
  chmod 700 "$SERVER_DIR/data"
  LP_TMP="$(mktemp -d)"; local tmp="$LP_TMP"
  check_space "$SERVER_DIR" "$tmp"
  VERSION="$(resolve_version "$VERSION")"
  green "下载 LiteProbe ($VERSION, $ARCH)…"
  fetch "$(gh_url "$VERSION" SHA256SUMS)" "$tmp/SHA256SUMS" || die "SHA256SUMS 下载失败，无法校验，已中止（可设置 LP_GITHUB_MIRROR 加速）"
  gh_get "$VERSION" "liteprobe-linux-$ARCH" "$tmp/liteprobe" "$tmp/SHA256SUMS" || die "下载或校验失败，已中止"
  check_bin "$tmp/liteprobe" "$VERSION" || die "二进制无法运行"
  local newver; newver="$("$tmp/liteprobe" version)"
  # 供 Agent 从面板下载的双架构二进制
  for a in amd64 arm64; do
    if [ "$a" = "$ARCH" ]; then cp "$tmp/liteprobe" "$tmp/liteprobe-linux-$a"
    else gh_get "$VERSION" "liteprobe-linux-$a" "$tmp/liteprobe-linux-$a" "$tmp/SHA256SUMS" || { rm -f "$tmp/liteprobe-linux-$a"; red "警告: $a 二进制下载/校验失败（该架构 Agent 将改从 GitHub 下载）"; }; fi
  done
  [ -n "$existing" ] && backup_server
  systemctl stop liteprobe 2>/dev/null || true
  install -m 755 "$tmp/liteprobe" "$SERVER_DIR/liteprobe"
  for a in amd64 arm64; do [ -f "$tmp/liteprobe-linux-$a" ] && install -m 755 "$tmp/liteprobe-linux-$a" "$SERVER_DIR/dist/liteprobe-linux-$a"; done
  local gen=""
  if [ ! -f "$SERVER_DIR/data/data.json" ] || [ -n "$PASSWORD" ]; then
    if [ -z "$PASSWORD" ]; then PASSWORD="$(head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 16)"; gen=1; fi
    "$SERVER_DIR/liteprobe" passwd --data "$SERVER_DIR/data" --password "$PASSWORD" >/dev/null || { [ -n "$existing" ] && rollback_server; die "设置密码失败"; }
  fi
  local tp=""
  [ -n "$TRUSTED" ] && tp=" --trusted-proxies $TRUSTED"
  cat >"$UNIT" <<EOF
[Unit]
Description=LiteProbe server
After=network-online.target docker.service
Wants=network-online.target

[Service]
${envs:+$envs
}ExecStart=$SERVER_DIR/liteprobe server --listen $LISTEN --data $SERVER_DIR/data --dist $SERVER_DIR/dist$tp
Restart=always
RestartSec=3
NoNewPrivileges=true
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable liteprobe >/dev/null 2>&1 || true
  systemctl restart liteprobe || true
  if ! health_check "$newver"; then
    [ -n "$existing" ] && rollback_server
    die "服务启动失败: journalctl -u liteprobe -n 50"
  fi
  green "LiteProbe 服务端 $newver 已启动: http://$LISTEN  （后台 /admin）"
  [ -n "$existing" ] && green "升级前备份: $BK（出问题可用它回滚）"
  [ -n "$gen" ] && green "已生成管理员密码: $PASSWORD （仅显示这一次，请妥善保存）"
  [ -n "$existing" ] || echo "建议用 Nginx/Caddy/Cloudflare Tunnel 反代到 https 域名，并在 后台-设置 填写公开访问地址。"
}

install_agent() {
  if [ -z "$SERVER" ] || [ -z "$TOKEN" ]; then die "需要 --server 和 --token"; fi
  case "$NAME" in *[\"\\%\$\`]*) die "--name 不能包含引号、反斜杠、% \$ 或反引号" ;; esac
  mkdir -p "$AGENT_DIR"
  LP_TMP="$(mktemp -d)"; local tmpd="$LP_TMP"
  check_space "$AGENT_DIR" "$tmpd"
  local tmp="$tmpd/liteprobe" ok=""
  if [ "$FROM" != "server" ]; then
    green "从 GitHub Releases 下载 Agent ($ARCH)…"
    if fetch "$(gh_url "$VERSION" SHA256SUMS)" "$tmpd/SHA256SUMS" 2>/dev/null \
      && gh_get "$VERSION" "liteprobe-linux-$ARCH" "$tmp" "$tmpd/SHA256SUMS" 2>/dev/null && check_bin "$tmp"; then ok=1; fi
  fi
  if [ -z "$ok" ]; then
    green "从面板下载 Agent ($ARCH)…"
    require_https "$SERVER" "面板地址（下载 Agent）"
    if fetch "$SERVER/download/SHA256SUMS" "$tmpd/PANEL_SUMS" && fetch "$SERVER/download/agent-linux-$ARCH" "$tmp" \
      && verify_sum "$tmp" "liteprobe-linux-$ARCH" "$tmpd/PANEL_SUMS" && check_bin "$tmp"; then ok=1; fi
  fi
  [ -n "$ok" ] || die "Agent 下载或 SHA256 校验失败，已中止"
  systemctl stop liteprobe-agent 2>/dev/null || true
  install -m 755 "$tmp" "$AGENT_DIR/liteprobe"
  rm -f "$AGENT_DIR/agent.json"   # 新 token 生效（自动注册的节点 token 会重新写入）
  local extra=""
  [ "$NO_UPDATE" = "1" ] && extra=" --no-update"
  local name_line=""
  [ -n "$NAME" ] && name_line="Environment=\"LP_NAME=$NAME\""
  cat >"$UNIT_DIR/liteprobe-agent.service" <<EOF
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
  chmod 600 "$UNIT_DIR/liteprobe-agent.service"
  systemctl daemon-reload
  systemctl enable --now liteprobe-agent >/dev/null 2>&1
  sleep 1
  systemctl is-active --quiet liteprobe-agent || die "Agent 启动失败: journalctl -u liteprobe-agent -n 50"
  # 等待最多 30 秒确认已连上面板（Agent 先探测公网 IP，再注册/认领节点）
  local since line=""
  since="$(date '+%Y-%m-%d %H:%M:%S' -d '-5 sec' 2>/dev/null || true)"
  for _ in $(seq 1 30); do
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
  rm -f "$UNIT_DIR/$1.service"
  systemctl daemon-reload
  rm -rf "$2"
  green "$1 已卸载"
}

case "$MODE" in server|upgrade-server|agent|uninstall-agent|uninstall-server) acquire_lock ;; esac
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
