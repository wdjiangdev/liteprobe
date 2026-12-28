# LiteProbe 轻量服务器探针

一个二进制、一个数据目录的自托管服务器探针。Go 编写，静态编译（`CGO_ENABLED=0`），服务端与 Agent 是同一个文件的两个子命令，前端用 `go:embed` 内嵌（纯 HTML/CSS/原生 JS，无构建步骤）。

![license](https://img.shields.io/badge/license-MIT-blue)

## 特性

- **三网延迟**：首页每个节点显示 电信 / 联通 / 移动 的延迟、丢包率（近 100 次）和迷你走势图，颜色分级；测速目标在后台统一配置、**实时下发，无需重启 Agent**，也可单节点覆盖。
- **实时状态**：在线状态、国旗、系统、在线时长、CPU、内存、硬盘、网速、本期流量（↑/↓ 与配额占比）、累计(开机以来)、负载、公开延迟任务，2 秒刷新；卡片 / 表格两种视图，手机适配。
- **历史图表**：1 分钟粒度（默认 1 天，可设 1–3 天）+ 15 分钟粒度（默认 30 天，可设 7–180 天）（三网延迟/丢包、CPU、内存、硬盘、网速、负载），节点详情页手写 canvas 图表，自动清理。
- **通知**：按事件的规则（上下线、CPU/内存/硬盘、三网丢包/延迟、流量配额、到期、服务、SSL），每条规则单独开关、阈值、持续时间、发送渠道与是否发恢复；渠道支持 Telegram、Webhook、Bark、邮件 SMTP、企业微信/钉钉/飞书机器人，标题/正文模板变量，每个渠道可单独测试；节点可单独静音或设置离线宽限秒数；重启不重复告警、不漏发恢复，节点离线又回来只发一条合并的「恢复上线」。
- **后台仪表盘**：在线/离线/待接入/总数、即将到期（7/30 天）、24 小时流量、CPU/内存 Top 5、三网最差线路、最近告警。
- **账号安全**：登录会话列表（设备/IP/时间，可撤销单个或其他全部）、TOTP 两步验证（扫码开启 + 10 个备用码）、后台修改密码（需原密码，其他设备自动退出）；操作日志记录登录、设置与节点改动、导入/备份、批量操作，保留 90 天。
- **站点**：私有站点（首页、节点页、公开接口需登录）+ 可撤销的限时分享链接；自定义 Header/Footer HTML、网站图标、站点描述。
- **节点管理**：拖动或上移/下移/置顶手动排序（节点与分组，手机触屏可用，首页默认按此顺序）；多选批量移动分组/隐藏/静音/自动续费/删除/导出 CSV；自动续费到期后按周期顺延到期日并记日志。
- **月流量统计**：每节点设置重置日、配额（GB）、计量方式（入/出/取大/合计）；服务端持久化累计，Agent 重启、主机重启（计数器归零）都不丢。
- **到期与价格**：续费日、价格、币种、周期、配置标签，首页显示剩余天数，到期前提醒。
- **服务监控**：HTTP(S) / TCP（含 `tls://` 证书检查），可由服务端或指定 Agent 执行，记录状态与延迟历史。
- **分组与隐藏**：节点分组，首页分组筛选；节点可隐藏（仅登录后可见）；公开页面和 API 从不暴露 IP。
- **自动注册**：每个分组一条注册命令，批量安装的 Agent 自动注册（以主机名命名，可后改）；自动识别国家旗帜与 IPv4/IPv6 可用性。
- **Agent 自更新**：服务端升级后，Agent 自动从面板下载新版本、校验 SHA-256 并替换自身（全局/单节点可关）。
- **容器友好**：Docker 镜像与 compose；容器/LXC 内自动感知 cgroup 内存与 CPU 限制，也可挂载宿主 `/proc` 采集宿主机数据。
- **节点互 ping / 自定义目标延迟任务**，结果图表化；**按需路由追踪**（内置 ICMP traceroute，回落系统 traceroute/mtr），仅管理员可用，**不提供任意命令执行**。
- **公开只读 JSON API**（可选 token，见 [docs/API.md](docs/API.md)）、深色主题（跟随系统 + 手动切换）、PWA（可添加到手机主屏）。

不做：网页终端、远程执行命令、文件管理、插件/主题市场、多数据库、OAuth。

## 快速开始

### 1. 安装服务端

```bash
curl -fsSL https://raw.githubusercontent.com/wdjiangdev/liteprobe/main/install.sh | bash -s -- server --password '你的后台密码'
```

- 默认监听 `127.0.0.1:8090`（`--listen 0.0.0.0:8090` 或 `--port 8090` 可改），安装到 `/opt/liteprobe`，systemd 服务名 `liteprobe`。
- 不传 `--password` 时首次安装会随机生成并只显示一次。
- `--listen` 支持逗号分隔多个地址。例如 cloudflared 跑在 Docker 里时，可用 `--listen 127.0.0.1:8090,172.17.0.1:8090` 让容器经 docker0 网桥访问（该地址不对公网开放），Tunnel 服务地址填 `http://172.17.0.1:8090`。
- 建议用 Nginx / Caddy / Cloudflare Tunnel 反代成 https 域名（WebSocket 路径 `/ws/agent` 与网页同端口，Cloudflare Tunnel 可直接用），然后在 **后台 → 设置** 填写「公开访问地址」。
- GitHub 访问慢可设置 `LP_GITHUB_MIRROR=https://你的加速前缀/`。

升级：`bash install.sh upgrade-server [--version v0.1.0]`；卸载：`bash install.sh uninstall-server`。

### 2. 添加节点并安装 Agent

后台 **节点 → 添加节点 → 安装命令**，复制后在被监控服务器上以 root 执行：

```bash
curl -fsSL https://probe.example.com/install.sh | bash -s -- agent --server https://probe.example.com --token 节点TOKEN
```

- 批量安装：**节点 → 批量安装命令**（全局注册令牌）或 **分组** 页面的注册命令（分组注册令牌），所有机器用同一条命令，自动注册；同一台机器重复执行不会重复创建（按 machine-id 识别）。`--name 名称` 可指定节点名。
- 安装命令无交互、无 TTY 也能跑（适合 komari 等面板的批量远程执行），结束时打印 `LiteProbe Agent 安装成功：node "名称" (id)` 或明确的失败原因。
- Agent 二进制优先从 GitHub Releases 下载，失败时从面板自身 `/download/agent-linux-{amd64,arm64}` 下载（`--from server` 可强制从面板下载）。
- 安装到 `/opt/liteprobe-agent`，服务名 `liteprobe-agent`，同一台机器可同时运行服务端和 Agent，也可与其他探针 Agent 共存。
- `--no-update` 禁止自更新。卸载：`curl -fsSL https://probe.example.com/install.sh | bash -s -- uninstall-agent`。

### Docker

```bash
# 服务端
docker run -d --name liteprobe --restart=always -p 127.0.0.1:8090:8090 -v $PWD/data:/data \
  -e LP_ADMIN_PASSWORD='你的后台密码' ghcr.io/wdjiangdev/liteprobe:latest
# Agent（采集宿主机）
docker run -d --name liteprobe-agent --restart=always --net=host --pid=host \
  -v /proc:/host/proc:ro -v /:/host/root:ro -v $PWD/agent:/agent \
  -e LP_SERVER=https://probe.example.com -e LP_TOKEN=TOKEN \
  -e LP_PROC=/host/proc -e LP_ROOT=/host/root -e LP_CONFIG=/agent/agent.json \
  ghcr.io/wdjiangdev/liteprobe:latest agent
```

也可以用仓库里的 [docker-compose.yml](docker-compose.yml)。不挂载宿主 `/proc` 时，Agent 会按容器的 cgroup 限制显示 CPU 和内存。

## 从 komari 迁移

1. **后台 → 设置 → 从 komari 导入**，填 komari 面板地址（读取公开接口 `/api/nodes`，服务器访问不到时可直接粘贴它的返回内容）。
2. 想让各机器自动认领节点，再粘贴 komari 后台客户端列表（登录 komari 后访问 `/api/admin/client/list`，复制全部 JSON）。公开接口不含 IP；粘贴的 IP 只保存在后台，不会出现在首页或公开 API。
3. 点「预览」检查映射，可取消勾选、改国家代码；与现有节点重名 / 同 IP / 已导入过的可选择跳过或合并。确认后节点以「**待接入**」状态出现在后台（不在首页显示、不告警）。
4. **节点 → 批量安装命令**，复制那一条命令，在所有机器上执行（如 komari 后台的批量执行，全选节点）。Agent 连上后：
   - 公网 IPv4/IPv6 与某个待接入节点的认领 IP 相同 → 绑定到该节点，保留名称、分组、计费、到期、标签；
   - 否则加了 `--name 节点名` 且与待接入节点名称完全一致 → 按名称认领；
   - 都不匹配 → 在第一个分组新建节点（以主机名命名）。
5. LiteProbe Agent 与 komari-agent 可以并存，确认无误后再自行卸载 komari。

字段映射：分组按名称创建（空分组 → 默认）；地区旗帜 emoji → 国家代码；`price` -1 → 免费，0（komari 的「未设置」）可选导入为免费或不设价格；`billing_cycle` 天数按 komari 的区间换算成 月/季/半年/年/两年/三年/五年，-1 → 一次性；`expired_at` 年份 ≥ 2200 视为长期（不设到期）；`tags` 原样作为首页标签（`文字<red>` 格式相同）；`public_remark` → 公开备注；`weight` → 排序；`hidden` → 隐藏；`traffic_limit` → 月流量配额 GB，`traffic_limit_type` sum/max/up/down → 入+出/取大/仅出站/仅入站（min 不支持，按取大）。

## 备份与恢复

- **后台 → 设置 → 备份与恢复**：「下载备份」得到 `liteprobe-backup-YYYYMMDD-HHMM.tar.gz`（内含 `data.json`，可选 `history.gob`）；「导入」先校验再替换，立即生效无需重启，原数据另存为 `data.json.pre-import-时间`（保留最近 5 份），当前登录不受影响，管理员密码以备份为准。
- 可开启每天自动备份到 `data/backups/`（凌晨 4 点后，默认保留 7 份），也可手动「立即备份」并在后台下载。
- 命令行：`liteprobe backup --data /opt/liteprobe/data -o backup.tar.gz [--no-history]`；恢复 `systemctl stop liteprobe && liteprobe restore --data /opt/liteprobe/data backup.tar.gz && systemctl start liteprobe`（恢复前必须停止服务）。

## 三网测速说明

- 默认目标（来自 ServerStatus-Rust 的公共测速点，广东电信/联通/移动 IPv4，TCP 80 端口）：
  - 电信 `gd-ct-v4.ip.zstaticcdn.com:80`
  - 联通 `gd-cu-v4.ip.zstaticcdn.com:80`
  - 移动 `gd-cm-v4.ip.zstaticcdn.com:80`
- 默认方式为 **TCP 建连测时**（不需要 root、不受 ICMP 屏蔽影响），每 3 秒一次，单次超时 1 秒（超时说明 SYN 丢失重传，计为丢包），丢包率按最近 100 次计算。
- 可在 **后台 → 三网目标** 改为任意 `host:port` 或 ICMP（ICMP 需要 root 或 `net.ipv4.ping_group_range` 权限，无权限时自动回退 TCP）。修改后实时下发到所有 Agent；单个节点可在「编辑节点」里单独覆盖。

## 国家识别

Agent 启动后通过 `api.ipify.org` / `icanhazip.com` 检测自身公网 IPv4、IPv6（据此显示 IPv4/IPv6 标记），服务端再用免费的 `ip-api.com`（回落 `ipinfo.io`）查询国家代码显示旗帜，结果缓存在数据文件中，IP 变化时才重新查询。可在 **后台 → 设置** 关闭，或在节点上手动填写国家代码。IP 只在后台可见。

## 数据与存储

- `data/data.json`：配置、节点、分组、监控、流量累计（单个 JSON 文件，每分钟及退出时保存）。
- `data/history.gob`：历史曲线（内存环形缓冲，默认每个指标 1440 个 1 分钟点 + 2880 个 15 分钟点，保留天数可在「后台 → 数据」调整，每 5 分钟落盘，删除节点或超出保留期无数据自动清理；可一键清理孤立曲线）。
- `data/audit.log`：操作日志（JSON Lines，保留 90 天）；`data/alert_state.json`：正在告警的状态（重启后不重复发送、恢复照常发送）。
- 资源占用：服务端二进制约 7 MB；Agent 常驻内存约 10–15 MB（RSS）。

## 安全

- 后台密码 bcrypt 哈希存储；登录会话保存在服务端（Cookie 只含随机令牌，HttpOnly、SameSite=Strict，7 天有效，可在「账号安全」查看与撤销；修改密码会退出其他设备）；可开启 TOTP 两步验证（RFC 6238，防重放，附 10 个一次性备用码）；登录失败限速并记入操作日志；后台写接口需自定义请求头防 CSRF。
- 重置密码：`systemctl stop liteprobe && /opt/liteprobe/liteprobe passwd --data /opt/liteprobe/data --password 新密码 && systemctl start liteprobe`（同时退出所有会话）；丢失验证器时加 `--reset-2fa` 关闭两步验证（可单独使用）。
- 私有站点模式下首页、节点页、`/api/state` 等需要登录或分享链接，`/api/v1` 需设置 API Token 后凭 Token 访问；分享链接只读、与公开访客权限相同，到期或撤销立即失效。
- 路由追踪只接受域名/IP，参数固定、不经过 shell，不提供任何远程执行命令的能力。

## 开发

```bash
go test ./...
./build.sh v0.1.0          # 交叉编译到 dist/
go run . server --data ./data --password devpass123
go run . agent --server http://127.0.0.1:8090 --token <token>
```

协议：Agent 通过 `/ws/agent` WebSocket 连接，JSON 信封 `{"t": 类型, "d": 数据}`，定义见 [internal/proto/proto.go](internal/proto/proto.go)。

## 致谢

LiteProbe 参考了以下优秀项目的思路（未复制其代码）：

- [cppla/ServerStatus](https://github.com/cppla/ServerStatus)（MIT）— 三网 TCP 测速与丢包窗口、首页三网列
- [zdz/ServerStatus-Rust](https://github.com/zdz/ServerStatus-Rust)（Apache-2.0）— 默认三网测速点、HTTP/WebSocket 上报可走 CF、one-touch 安装
- [komari-monitor/komari](https://github.com/komari-monitor/komari) 与 [komari-agent](https://github.com/komari-monitor/komari-agent)（MIT）— 服务端下发探测任务、Go 单文件 Agent + WebSocket
- [Ethan2258/monitor-theme-Glyphscape（字景）](https://github.com/Ethan2258/monitor-theme-Glyphscape)（MIT）— 首页表格两行单元格、卡片三网心跳条、到期与剩余价值、状态筛选与 Ctrl+K 搜索等信息布局思路（仅借鉴排版，配色与代码为自有）

内置素材：

- 国旗图片来自 [Twemoji](https://github.com/jdecked/twemoji)（图形 CC-BY 4.0，© Twitter, Inc 及贡献者），坐标做了取整压缩
- 操作系统图标路径来自 [Simple Icons](https://github.com/simple-icons/simple-icons)（CC0 1.0）；各商标归其所有者
- 两步验证二维码用 [rsc.io/qr](https://github.com/rsc/qr)（BSD-3-Clause，纯 Go）生成；TOTP 算法为自行实现

## 许可

[MIT](LICENSE)
