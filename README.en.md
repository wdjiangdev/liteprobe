# LiteProbe — a lightweight server monitor

A self-hosted server monitor that is one binary and one data directory. Written in Go and statically compiled (`CGO_ENABLED=0`); the server and the agent are two subcommands of the same file, and the web UI (plain HTML/CSS/vanilla JS, no build step) is embedded with `go:embed`.

![license](https://img.shields.io/badge/license-MIT-blue)

[中文](README.md) · [Changelog / 更新说明](CHANGELOG.md)

## Features

- **China carrier latency**: every node shows latency, loss (last 100 probes) and a sparkline to China Telecom / Unicom / Mobile, colour-graded. Targets are configured once in the admin panel and **pushed live to agents without a restart**; a node can override them.
- **Live status**: online state, flag, OS, uptime, CPU, memory, disk, network speed, traffic this period (↑/↓ and quota share), total since boot, load and public latency tasks, refreshed every 2 s; card and table views, mobile friendly.
- **History charts**: 1-minute resolution (1 day by default, 1–3 days) + 15-minute resolution (30 days by default, 7–180 days) for carrier latency/loss, CPU, memory, disk, network and load, drawn on canvas on the node page, cleaned up automatically.
- **Notifications**: per-event rules (online/offline, CPU/memory/disk, carrier loss/latency, traffic quota, expiry, services, SSL), each with its own switch, threshold, duration, channels and recovery message. Channels: Telegram, Webhook, Bark, SMTP e-mail, WeCom / DingTalk / Feishu bots; title/body templates with variables; each channel can be tested. Nodes can be muted or given an offline grace period. Restarts do not repeat alerts or lose recoveries. Notification text can be Chinese or English.
- **Admin dashboard**: online / offline / pending / total, expiring soon (7/30 days), 24 h traffic, CPU/memory top 5, **best lines per carrier** (the 5 nodes with the lowest latency and loss under 5 %) and worst lines (Best / Worst tabs), recent alerts.
- **Chinese / English UI**: home, node page, admin, login and share pages; one-click switch in the header that is remembered. The admin can set the default language (Chinese / English / follow the browser).
- **Account security**: session list (device / IP / time, revoke one or all others), TOTP two-factor authentication (QR code + 10 backup codes), change password (signs other devices out); an audit log of sign-ins, settings and node changes, imports/backups and bulk actions, kept 90 days.
- **Site**: private site mode (home, node page and public API need a sign-in) + revocable, time-limited share links; custom header/footer HTML, favicon, site description.
- **Node management**: drag, move up/down or pin to sort nodes and groups (works on touch screens; the home page follows this order); bulk move group / hide / mute / auto-renew / delete / export CSV; auto-renew moves the expiry date forward by one cycle and logs it.
- **Monthly traffic**: reset day, quota (GB) and metering (in / out / max / sum) per node; totals are kept on the server and survive agent and host restarts (counter resets).
- **Expiry and price**: renewal date, price, currency, cycle and labels; the home page shows days left and reminds before expiry.
- **Service monitoring**: HTTP(S) / TCP (including `tls://` certificate checks), run by the server or chosen agents, with status and latency history.
- **Groups and hiding**: group filter on the home page; hidden nodes are visible only when signed in; public pages and APIs never expose IPs.
- **Auto registration**: one install command per group; agents installed in bulk register themselves (named after the host, can be renamed); flag and IPv4/IPv6 detection.
- **Agent self-update**: after a server upgrade, agents download the new version from the panel, verify SHA-256 and replace themselves (can be turned off globally or per node).
- **Container friendly**: Docker image and compose; inside containers/LXC the agent respects cgroup CPU and memory limits, or reads the host's `/proc` when it is mounted.
- **Node-to-node ping / custom latency tasks** with charts; **on-demand traceroute** (built-in ICMP traceroute, falls back to system traceroute/mtr), admin only — **no arbitrary command execution**.
- **Public read-only JSON API** (optional token, see [docs/API.md](docs/API.md)), dark theme (follows the system or manual), PWA (add to home screen).

Not planned: web terminal, remote command execution, file manager, plugin/theme market, multiple databases, OAuth.

## Quick start

### 1. Install the server

```bash
curl -fsSL https://raw.githubusercontent.com/wdjiangdev/liteprobe/main/install.sh | bash -s -- server --password 'your-admin-password'
```

- Listens on `127.0.0.1:8090` by default (change with `--listen 0.0.0.0:8090` or `--port 8090`), installs to `/opt/liteprobe`, systemd service `liteprobe`.
- Without `--password` a random password is generated on first install and shown once.
- `--listen` accepts several comma-separated addresses. For example, when cloudflared runs in Docker, `--listen 127.0.0.1:8090,172.17.0.1:8090` lets the container reach the panel over the docker0 bridge (not exposed to the internet); use `http://172.17.0.1:8090` as the tunnel service.
- Real visitor IPs: `CF-Connecting-IP` / `X-Real-IP` / `X-Forwarded-For` are only read on connections from `--trusted-proxies` (default `127.0.0.1,::1`); every other peer is identified by its TCP address, so a forged header cannot dodge the login limit. When the proxy runs in Docker, list that container's IP (e.g. `--trusted-proxies 127.0.0.1,::1,172.17.0.2`, see `docker inspect`; a fixed container IP is best) rather than all of `172.17.0.0/16`. `upgrade-server` keeps the previous value when the flag is omitted.
- Put it behind Nginx / Caddy / Cloudflare Tunnel with an https domain (the WebSocket path `/ws/agent` shares the web port, so Cloudflare Tunnel works as is), then fill in the public URL under **Admin → Settings**.
- If GitHub is slow, set `LP_GITHUB_MIRROR=https://your-mirror-prefix/` (https only). Every download is verified against the release `SHA256SUMS` and the install stops on a mismatch; `--allow-http` permits an http mirror/panel (not recommended).

Upgrade: `bash install.sh upgrade-server [--version v0.1.0]` (no version = latest; `--listen`, `--trusted-proxies` etc. not given keep the current service settings; data/binary/unit are backed up to `/opt/liteprobe/upgrade-backups/` first (newest 5 kept), the new server is health-checked and rolled back automatically on failure); uninstall: `bash install.sh uninstall-server`.

### 2. Add nodes and install the agent

**Nodes → Add node → Install command**, then run it as root on the server to monitor:

```bash
curl -fsSL https://probe.example.com/install.sh | bash -s -- agent --server https://probe.example.com --token NODE_TOKEN
```

- Bulk install: **Nodes → Bulk install command** (global registration token) or the group's command on the **Groups** page; every machine runs the same command and registers itself; running it twice on one machine does not create a duplicate (matched by machine-id): a registration token only creates new nodes or claims pending ones and never hands out the token of a node that is already connected, so to reinstall a connected machine use that node's own install command (node token), or delete the node in the admin panel first. `--name NAME` sets the node name.
- The command needs no TTY or interaction (fine for other panels' bulk exec or SSH loops) and ends with `LiteProbe Agent 安装成功：node "NAME" (id)` or a clear failure reason.
- The agent binary comes from GitHub Releases first and falls back to the panel's own `/download/agent-linux-{amd64,arm64}` (`--from server` forces the panel).
- Installs to `/opt/liteprobe-agent`, service `liteprobe-agent`; it can run next to the server and next to other monitoring agents.
- Self-update: the new binary replaces the old one only after its SHA-256 matches and it reports the expected version; the old binary is kept as `liteprobe.prev`. If the new version cannot reach the panel within 120 s (`LP_UPDATE_TRIAL`) or keeps crashing, the agent rolls back and skips that build for 6 hours. `--no-update` disables self-update. Uninstall: `curl -fsSL https://probe.example.com/install.sh | bash -s -- uninstall-agent`.

### Docker

```bash
# server
docker run -d --name liteprobe --restart=always -p 127.0.0.1:8090:8090 -v $PWD/data:/data \
  -e LP_ADMIN_PASSWORD='your-admin-password' ghcr.io/wdjiangdev/liteprobe:latest
# agent (monitoring the host)
docker run -d --name liteprobe-agent --restart=always --net=host --pid=host \
  -v /proc:/host/proc:ro -v /:/host/root:ro -v $PWD/agent:/agent \
  -e LP_SERVER=https://probe.example.com -e LP_TOKEN=TOKEN \
  -e LP_PROC=/host/proc -e LP_ROOT=/host/root -e LP_CONFIG=/agent/agent.json \
  ghcr.io/wdjiangdev/liteprobe:latest agent
```

[docker-compose.yml](docker-compose.yml) is also provided. Without the host `/proc` mounted, the agent shows CPU and memory within the container's cgroup limits.

## Pending nodes and claiming by IP

Create nodes in the admin first (name, group, billing…), then connect all machines with the same bulk install command:

- **Pending** nodes are not shown on the home page or public API and do not alert; when editing one you can set "claim IPs" (admin only).
- When an agent connects: if its public IPv4/IPv6 matches a pending node's claim IP, it binds to that node and keeps its name, group, billing, expiry and tags; otherwise, if `--name` exactly matches a pending node, it claims it by name; otherwise a new node is created in the first group.
- IPs shared by several nodes, or already used by an online node, are never used for claiming (use IPv6 or `--name` behind NAT).

## Backup and restore

- **Admin → Settings → Backup & restore**: "Download backup" gives `liteprobe-backup-YYYYMMDD-HHMM.tar.gz` (`data.json`, optionally `history.gob`); "Import" validates, then replaces the data live without a restart, keeping the previous data as `data.json.pre-import-TIME` (last 5 kept); the current session stays signed in and the admin password comes from the backup.
- Daily automatic backups to `data/backups/` can be turned on (after 04:00, 7 kept by default), or run "Back up now" and download from the admin.
- CLI: `liteprobe backup --data /opt/liteprobe/data -o backup.tar.gz [--no-history]`; restore with `systemctl stop liteprobe && liteprobe restore --data /opt/liteprobe/data backup.tar.gz && systemctl start liteprobe` (stop the service first).

## About carrier latency

- Default targets (public probe points from ServerStatus-Rust: Guangdong Telecom / Unicom / Mobile IPv4, TCP port 80):
  - Telecom `gd-ct-v4.ip.zstaticcdn.com:80`
  - Unicom `gd-cu-v4.ip.zstaticcdn.com:80`
  - Mobile `gd-cm-v4.ip.zstaticcdn.com:80`
- Default method is **TCP connect time** (no root needed, unaffected by ICMP blocking), every 3 s with a 1 s timeout (a timeout means the SYN was lost and retransmitted, counted as loss); loss is over the last 100 probes.
- **Admin → Line targets** accepts any `host:port` or ICMP (ICMP needs root or `net.ipv4.ping_group_range`, otherwise it falls back to TCP). Changes are pushed to all agents live; a node can override them under "Edit node".
- **TCP latency is the TCP connect time** (SYN sent until the handshake completes, DNS excluded; lookups are cached for 5 minutes). It is close to, but not the same as, an ICMP round trip, and it is not an HTTP request time.
- **DNS failures are labelled**: when a target name does not resolve, the carrier columns and ping tasks show "DNS failed" instead of "Timeout". The probe still counts as loss (alerting is unchanged). Older agents do not report a reason and keep showing "Timeout".
- **Agent offline buffer**: while disconnected, an agent keeps up to 2000 ping-task / service-check results in memory (oldest dropped when full) and replays them on reconnect; restarting the agent process (including an upgrade) loses them. Carrier latency is a live window and is not back-filled.

## Country detection

The agent detects its public IPv4/IPv6 via `api.ipify.org` / `icanhazip.com` (for the IPv4/IPv6 badges); the server looks up the country with the free `ip-api.com` (falling back to `ipinfo.io`) for the flag, caches the result and only looks again when the IP changes. Turn it off under **Admin → Settings**, or set a country code on the node. IPs are visible only in the admin.

## Data and storage

- `data/data.json`: settings, nodes, groups, monitors, traffic totals (one JSON file, saved every minute and on exit).
- `data/history.gob`: history (in-memory ring buffers, by default 1440 one-minute points + 2880 fifteen-minute points per metric; retention adjustable under **Admin → Data**; saved every 5 minutes; deleted nodes and expired data are cleaned up, orphaned series can be removed in one click).
- `data/audit.log`: audit log (JSON Lines, 90 days); `data/alert_state.json`: active alerts (no repeats after a restart, recoveries still sent).
- Footprint: server binary about 7 MB; agent RSS about 10–15 MB.

## Security

- Admin password stored as bcrypt; sessions live on the server (the cookie holds only a random token, HttpOnly, SameSite=Strict, valid 7 days, viewable and revocable under "Security"; changing the password signs other devices out); optional TOTP (RFC 6238, replay-protected, 10 one-time backup codes); failed sign-ins are rate-limited and logged; admin write APIs require a custom header against CSRF.
- Reset the password: `systemctl stop liteprobe && /opt/liteprobe/liteprobe passwd --data /opt/liteprobe/data --password NEW && systemctl start liteprobe` (signs out all sessions); add `--reset-2fa` to turn off two-factor authentication if the authenticator is lost (can be used alone).
- In private site mode the home page, node page and `/api/state` need a sign-in or a share link, and `/api/v1` needs the API token; share links are read-only with visitor permissions and stop working on expiry or revocation.
- Traceroute accepts only domains/IPs, with fixed arguments and no shell; there is no remote command execution.

## Development

```bash
go test ./...
./build.sh v0.1.0          # cross-compile into dist/
go run . server --data ./data --password devpass123
go run . agent --server http://127.0.0.1:8090 --token <token>
```

Protocol: agents connect to the `/ws/agent` WebSocket with a JSON envelope `{"t": type, "d": data}`; see [internal/proto/proto.go](internal/proto/proto.go).

## Acknowledgements

LiteProbe borrows ideas (no code) from:

- [cppla/ServerStatus](https://github.com/cppla/ServerStatus) (MIT) — carrier TCP probing with a loss window, carrier columns on the home page
- [zdz/ServerStatus-Rust](https://github.com/zdz/ServerStatus-Rust) (Apache-2.0) — default carrier probe points, HTTP/WebSocket reporting through CF, one-touch install
- [komari-monitor/komari](https://github.com/komari-monitor/komari) and [komari-agent](https://github.com/komari-monitor/komari-agent) (MIT) — server-pushed probe tasks, single-file Go agent over WebSocket
- [Ethan2258/monitor-theme-Glyphscape](https://github.com/Ethan2258/monitor-theme-Glyphscape) (MIT) — information layout of the home table and cards, expiry and remaining value, status filters and Ctrl+K search (layout only; colours and code are our own)

Bundled assets:

- Flags from [Twemoji](https://github.com/jdecked/twemoji) (graphics CC-BY 4.0, © Twitter, Inc and contributors), with rounded coordinates
- OS icon paths from [Simple Icons](https://github.com/simple-icons/simple-icons) (CC0 1.0); trademarks belong to their owners
- Two-factor QR codes generated with [rsc.io/qr](https://github.com/rsc/qr) (BSD-3-Clause, pure Go); TOTP is implemented in-house

## License

[MIT](LICENSE)
