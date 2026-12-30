# LiteProbe 公开只读 API

所有接口均为 `GET`，返回 JSON，允许跨域（`Access-Control-Allow-Origin: *`）。

- 不包含任何 IP 地址，不包含「隐藏」节点和「待接入」（导入后尚未有 Agent 连上）节点。
- 后台「设置 → 公开 API Token」留空时无需鉴权；填写后需携带 `?token=xxx` 或请求头 `Authorization: Bearer xxx`，否则返回 `401`。

## `GET /api/v1/nodes`

返回节点数组：

```json
[{
  "id": "5877a0ab", "name": "hk-1", "group": "default", "country": "HK",
  "os": "Debian GNU/Linux 12 (bookworm)", "arch": "amd64", "kernel": "6.1.0", "virt": "kvm",
  "cpu_model": "AMD EPYC 7B13", "cpu_cores": 2,
  "has_ipv4": true, "has_ipv6": false, "version": "0.1.0",
  "online": true, "last_seen": 1798372876,
  "report": {
    "uptime": 1569, "load1": 0.14, "load5": 0.19, "load15": 0.41, "cpu": 3.5,
    "mem_total": 2147483648, "mem_used": 812000000, "swap_total": 0, "swap_used": 0,
    "disk_total": 42949672960, "disk_used": 9663676416,
    "net_in_rate": 752, "net_out_rate": 764,
    "net_in_total": 257890500, "net_out_total": 495502813,
    "tcp": 23, "udp": 2, "procs": 118,
    "nets": [{"key": "ct", "ms": 184.7, "avg": 190.2, "loss": 0, "seq": 1024}, {"key": "cu", "ms": -1, "avg": -1, "loss": 100, "seq": 1024, "err": "dns"}]
  },
  "nets": [{"key": "ct", "name": "电信", "ms": 184.7, "avg": 190.2, "loss": 0, "spark": [182.1, 185.0]}],
  "traffic_used": 123456789, "traffic_in": 100000000, "traffic_out": 23456789,
  "period_up": 23456789, "period_down": 100000000,
  "traffic_quota": 1099511627776, "traffic_mode": "sum", "traffic_reset": 1798732800,
  "expire": "2027-06-01", "days_left": 156, "price": 5, "currency": "USD", "cycle": "月", "remain_value": 25.63, "labels": "2C2G",
  "tags": [{"text": "长期"}, {"text": "500 Mbps", "color": "red"}], "public_remark": "备注",
  "no_nets": true
}]
```

字段说明：

| 字段 | 说明 |
|---|---|
| `report` | 最新一次上报（离线时不返回） |
| `nets[].ms` / `avg` / `loss` | 三网当前延迟、近 100 次平均延迟（ms，`-1` 表示超时/无数据）、丢包率 % |
| `nets[].err` / `report.nets[].err` | 最近一次探测失败的原因：`dns`（域名解析失败）、`timeout`、`refused`、`unreachable`、`error`；最近一次成功或旧版 Agent 时省略。DNS 失败仍计入 `loss` |
| `nets[].spark` | 最近约 60 次探测的延迟（`-1` 为丢包），用于迷你走势图 |
| `traffic_*` | 本计费周期流量（字节），`traffic_reset` 为下次重置时间（Unix 秒） |
| `days_left` | 距到期天数（未设置到期日时不返回） |
| `cycle` | 计费周期：`月` `季` `半年` `年` `两年` `三年` `五年` `一次性`（旧数据的「永久」按一次性处理） |
| `remain_value` | 剩余价值 = 价格 × 剩余天数 ÷ 周期天数（一个月按 365.25/12 天），币种同 `currency`；已过期为 0；免费、一次性、未设到期日或未知周期时不返回 |
| `country` | ISO 国家/地区代码：后台手动填写优先，否则按 Agent 公网 IP 自动识别；国旗图片 `GET /flags/{cc}.svg` |
| `kernel` | 内核版本（Agent 上报，可能省略） |
| `no_nets` | `true` 表示该节点关闭了三网延迟探测（`nets` 为空、首页显示 —），未关闭时省略 |
| `hidden` | 仅登录后的 `/api/state` 会带（隐藏节点只对管理员可见）；`/api/v1/*` 永不返回隐藏节点，也就没有这个字段 |
| `report.nets[].seq` | 该目标累计探测次数（单调递增，可用来判断数据是否在更新） |
| `tags` / `public_remark` | 后台设置的公开标签（`color` 为 red/orange/yellow/green/teal/blue/indigo/purple/pink/gray，可省略）与公开备注。私有备注、IP、令牌永远不会出现在公开接口里 |

## `GET /api/v1/nodes/{id}`

单个节点，结构同上。

## `GET /api/v1/nodes/{id}/history?range=24h`

`range` 可选 `1h` `4h` `6h` `24h`（1 分钟粒度）、`7d` `30d`（15 分钟粒度）。

```json
{
  "from": 1798369620, "step": 60,
  "times": [1798369620, 1798369680],
  "series": {
    "cpu": [3.2, null], "mem": [41.5, null], "disk": [22.0, null], "load": [0.1, null],
    "swap": [8.1, null], "in": [1024, null], "out": [2048, null],
    "tcp": [56, null], "udp": [4, null], "procs": [112, null],
    "lat_ct": [180.2, null], "loss_ct": [0, null],
    "lat_cu": [...], "loss_cu": [...], "lat_cm": [...], "loss_cm": [...]
  }
}
```

`null` 表示该时段无数据（`swap`/`tcp`/`udp`/`procs` 从 v0.1.8 开始记录）。`in`/`out` 为平均网速（字节/秒），乘以 `step` 即该时段流量。

## `GET /api/v1/services`

```json
[{"id": "722dcf2b", "name": "博客", "type": "http", "status": "up", "cert_days": 31,
  "runners": [{"runner": "服务端", "ok": true, "ms": 57.6, "code": 200, "at": 1798373206},
              {"runner": "hk-1", "ok": false, "ms": 0, "err": "timeout", "at": 1798373200, "stale": true}]}]
```

`status`：`up` / `down` / `unknown`。只返回设置为「首页公开显示」的监控（目标地址 `target` 只在登录后的 `/api/state` 里返回，公开接口不带）。

| 字段 | 说明 |
|---|---|
| `cert_days` | HTTPS/TLS 目标证书剩余天数（无证书信息时省略） |
| `runners[].runner` | 执行检测的一方：`服务端` 或节点名 |
| `runners[].code` / `err` | HTTP 状态码（HTTP 检测）/ 失败原因（失败时） |
| `runners[].at` | 最近一次检测时间（Unix 秒） |
| `runners[].stale` | `true` 表示该执行方已超过 3 个检测间隔没上报，结果过期、状态按未知处理（不计入 up/down） |

## 其他（前端使用，非稳定接口）

- `GET /api/state` — 首页数据，结构为 `{"title", "version", "admin", "now", "groups", "nodes", "services", "pings"}`：
  `title` 是后台设置的站点标题，`version` 是服务端版本，`admin` 表示当前请求是否已登录管理员，
  `now` 是服务端当前时间（Unix 秒）；`groups` 为 `[{"id", "name"}]`（按后台手动排序）；
  `nodes` / `services` 结构同上面的 `/api/v1/nodes`、`/api/v1/services`（登录后额外包含隐藏节点，
  节点带 `hidden` 标记、服务带 `target`）；`pings` 为设置为首页公开的延迟任务
  `[{"id", "name", "target", "results": [{"node_id", "node", "ms", "loss", "ok", "at", "err"}]}]`
  （`target` 为目标节点名或空，目标主机名只对管理员返回；`results` 无数据时只有 `node_id`/`node`；
  `err` 只在最近一次失败且 Agent 上报了原因时出现，取值同 `nets[].err`）。延迟均为 TCP 建连时间（ICMP 任务为回显往返时间）。
  待接入节点只在后台接口里
- `GET /api/history?node=ID&range=24h`、`/api/svc_history?id=ID`、`/api/ping_history?task=ID`
- 后台接口 `/api/admin/*` 需登录 Cookie + 请求头 `X-LP: 1`

> 私有站点模式下，`/api/v1/*` 需要设置 API Token 并携带；`/api/state`、`/api/history` 等前端接口需要登录或分享链接。

`period_up` / `period_down`：当前计费周期（按流量重置日）内的上行 / 下行字节数，与 `traffic_out` / `traffic_in` 相同；`traffic_used` 按 `traffic_mode` 计算，用于配额百分比。`report.net_out_total` / `net_in_total` 是本次开机以来网卡累计。
