# 更新日志

## v0.2.30 - 2027-01-02

English: Fixes flicker on the phone home page after scrolling: the node list is now patched in place instead of re-rendered every 2 seconds, so flag images are no longer recreated (iOS painted them blank for a frame); flags no longer lazy-load; the generic table row-hover tint now applies only on hover-capable devices, so a tapped row no longer stays tinted on iOS; SW cache v32.

- **首页滑动后闪烁**：节点网格/表格每 2 秒轮询后不再整块 innerHTML 重建，改为增量合并（只改变化的文字与属性，结构变了才替换该节点），国旗图片不再被反复重建，iOS Safari 不再出现国旗一闪而空；滑动结束 800ms 后补渲染时也不再整表闪
- **国旗图片**：去掉 loading="lazy"（内置 SVG 很小），滚动进入视口时不再先空白
- **iOS 点按残留高亮**：通用 `tbody tr:hover` 与后台 `.atable` 行悬停也只在 hover 设备生效，手机点过的行不再一直带青色底
- SW 缓存 v32

## v0.2.29 - 2026-12-30

English: Hardening release: HTTP server gets ReadTimeout 30s / IdleTimeout 120s (backup import extends its own read deadline; no WriteTimeout); CI adds go test -race, staticcheck and ShellCheck; concurrent DNS lookups of one host are merged and the DNS cache count can no longer exceed its cap; probe results carry a failure reason so a DNS failure shows as "DNS failed" instead of a timeout (still counted as loss, alerting unchanged, old agents/servers interoperate); alert deliveries are capped at 8 concurrent (queued, never dropped); install.sh takes a lock and checks free space; the agent rejects server addresses with an unknown scheme or a ?query/#fragment; docs explain TCP connect latency, the 2000-result offline buffer and DNS labelling; SW cache v31.

- **HTTP 服务端超时**：在 ReadHeaderTimeout 之外补 ReadTimeout 30s、IdleTimeout 120s，慢速/空闲连接不再长期占用；Agent WebSocket 升级后连接被接管（Go 会清除截止时间），不受影响；备份导入（最大数百 MB）单独把读取截止时间放宽到 30 分钟；不设 WriteTimeout，避免切断备份导出、二进制下载等长响应
- **CI 加严**：test 工作流新增 `go test -race ./...`（CGO_ENABLED=1）、staticcheck 2025.1.1、ShellCheck v0.10.0（检查仓库全部 .sh）；顺手修掉 staticcheck 报的问题（未用的类型/字段、可直接 append 的循环、测试里的魔数状态码）与 ShellCheck 报的问题（未加引号的路径、未用变量、`A && B || C`、用 ls 解析备份目录）
- **ICMP 回包校验**：匹配逻辑抽成 echoReplyMatches 并补测试；原始 socket（ip4:icmp / ip6:ipv6-icmp）要求 Echo ID 与本进程一致，非特权 udp4/udp6 模式下 ID 由内核改写，只校验序号与来源地址
- **DNS 合并解析与缓存计数**：同一域名的并发解析合并为一次查询（自写小型 singleflight，不引入新依赖）；DNS 缓存写入加锁，计数不再在并发写入时超过上限；补测试
- **DNS 失败单独标注**：Agent 上报的三网结果（NetStat.err）与延迟任务结果（TaskResult.err）带失败原因（dns / timeout / refused / unreachable / error），服务端只接受这几个代码；首页、节点页三网与延迟任务在域名解析失败时显示「DNS 失败」（中英文），其余失败仍显示「超时」；丢包率照旧计入、告警口径不变；新字段均 omitempty，旧 Agent 不带原因时按原逻辑显示，旧服务端忽略该字段
- **告警发送并发上限**：通知投递同时最多 8 个（只在发送时占用名额，重试等待不占），超出的排队等待，不丢弃；补测试
- **install.sh**：安装/升级/卸载加互斥锁（flock，最多等 300 秒；无 flock 时用 mkdir 锁并清理残留锁）；下载前检查安装目录与临时目录可用空间，不足 60MB 报错退出；通过 ShellCheck
- **Agent 服务器地址校验**：只接受 http/https/ws/wss，其他 scheme 或缺主机名直接报错（不再默认当 ws）；带 `?` 查询参数或 `#` 片段的地址报错并提示正确格式；启动时即校验，配置错误不再无限重连；补测试
- **文档**：README 中英说明 TCP 延迟为建连时间、Agent 离线缓存最多 2000 条（满了丢最旧、重启丢失）、DNS 失败标注；docs/API.md 补 `nets[].err` 与延迟任务 `err` 字段
- SW 缓存 v31

## v0.2.28 - 2026-12-30

English: Really fixes the see-through sticky name cell on phones: a later, higher-priority row-hover rule for clickable rows still painted it translucent; it now uses the opaque tint and only on hover-capable devices; SW cache v30.

- **手机表格名称格重叠（续）**：v0.2.27 没修到根上，可点击行另有一条优先级更高的悬停规则（#nodes tr[data-href]:hover td）把固定名称格刷成半透明；改为名称格用不透明色，且仅在有鼠标的设备生效
- SW 缓存 v30

## v0.2.27 - 2026-12-30

English: Phone table fix: the sticky name cell no longer turns see-through on a tapped/hovered row (single opaque color instead of a layered background), and row hover only applies on devices with a real pointer; SW cache v29.

- **手机表格名称格不再透出底下的列**：iOS 上点按或滑动时行会粘住悬停态，固定名称格的多层背景在 WebKit 下透明，横滑时 CPU/内存等列从名称下方透出、重绘后才恢复；改为单层不透明色（新增 --tint-solid，暗色同步），并且行悬停高亮只在有鼠标的设备生效
- SW 缓存 v29

## v0.2.26 - 2026-12-30

English: Fixes from the v0.2.25 review: task-result frames are rate limited by a token bucket (5/s, burst 12) and the agent paces backlog batches 250ms apart, so a reconnect replay is no longer silently dropped; the homepage table no longer repaints while a finger or scroll is moving it (repaint deferred until 800ms after, scroll position kept); the name column width is capped on an inner block (300px desktop, 150px phone) so long names and remarks truncate; alert retries only resend failed channels, skip when no channel exists and drop a firing notice whose alert already recovered; WeCom text is cut by bytes (≤2040, UTF-8 safe); the node page live view refreshes ping-task charts every 30s and reloads them on range switch; plus small fixes (offline-row hover color, dead sticky header rule removed, traceroute polling guard, backup "too many entries / too large" error codes, changelog heading).

- **任务结果限速改令牌桶**（审查高危）：单连接任务结果帧由「200ms 内只收一帧」改为令牌桶（持续约 5 帧/秒、突发 12），agent 重连回放积压时背靠背发出的批次不再被静默丢弃；agent 同一轮内批次间隔 250ms（随会话取消）；补测试：同连接背靠背 5 帧全部入库
- **首页横滑不再被重绘打断**（审查高危）：手机上手指按住、表格或页面滚动中及结束后 800ms 内，2 秒轮询推迟表格重绘，停下后补渲染并保留横向滚动位置；点排序/分组等主动操作仍立即重绘
- **名称列宽度真正生效**（审查中危）：宽度约束从单元格移到单元格内的块元素（桌面上限 300px、手机固定 150px），长节点名与公开备注出省略号，不再把整列撑宽
- **告警重试不重复发**（审查中危）：重试只发给上次失败的渠道，已成功的不再收到重复通知；没有可用渠道时不重试；重试前告警若已恢复，不再补发「告警/持续告警」；补测试
- **企业微信按字节截断**（审查中危）：企业微信文本按 UTF-8 字节截到 ≤2040 字节（不切断多字节字符），中文长消息不再超过 2048 字节上限被拒；补测试
- **节点页实时延迟图会刷新**（审查中危）：live 模式下延迟任务图每 30 秒刷新一次（此前从不刷新）；切换时间范围立即重新加载，7 天切实时不再残留 7 天数据；旧范围的慢请求不再覆盖新图
- **小修**（审查低危）：离线行悬停时固定的名称格与其余格同色（--tint 叠加卡片色，暗色一致）；删掉无效的表头 sticky top 规则；路由追踪连点只保留最新一次的轮询；备份导入「条目过多」「文件过大」有独立错误码与中英文案（解压超上限不再报成「备份文件损坏：unexpected EOF」）；更新日志 v0.2.21 标题更正；表格改 border-collapse:separate（视觉不变，iOS Safari 固定列边框更稳）；Service Worker 缓存 v28

## v0.2.25 - 2026-12-30

English: The homepage table view now shows every column at any screen width and scrolls horizontally instead of hiding columns on narrow screens; the node column stays pinned on the left while scrolling.

- **表格视图全列显示+横向滚动**（用户反馈）：去掉按屏宽逐级隐藏列（状态/价格/三网延迟/硬盘/本期流量此前在窄屏被藏、累计流量要 ≥1620px 才显示），全部列在任何屏宽都显示；表格设最小宽度，窄屏在表格容器内横向滑动看全部列，宽屏外观不变、无多余滚动条
- **节点列固定左侧**：横滑时节点列 sticky 固定在左边不跟着滑，背景不透明（浅色/深色、hover、离线行都不透出下层文字），左侧状态色条保留；手机上名称列固定 150px、标签仍显示（过长省略），行高与字号保持原样；Service Worker 缓存 v27

## v0.2.24 - 2026-12-29

English: Fourth (final) batch of the v0.2.16 code review, low-severity items: agent reconnect backoff gets ±25% jitter; numeric config values are clamped on both sides so Duration math cannot overflow; a failed public-IP detection keeps the last known address; CPU counter wrap yields 0 for that frame; the DNS cache is capped; the 60s periodic save is skipped when nothing changed; publicState builds views outside the locks from a snapshot; config pushes coalesce to the latest instead of being dropped on a full queue (other drops are logged); backup export/download are audited; geo lookups back off with a negative cache and no recursion; notifications are truncated to channel limits; X-Forwarded-Proto is only believed from trusted proxies; the public API docs cover the newer fields. Not done: frontend full re-render, dual DOM, uncompressed assets/API gzip — at 34 nodes performance is not the bottleneck and the refactor risk outweighs the gain.

- **重连退避加抖动**（审查低危）：agent 重连等待在指数退避基础上 ±25% 随机，全队同时掉线不再同一秒齐刷刷重连
- **配置数值上限防溢出**（审查低危）：agent 应用配置与 server 保存/加载/导入配置时，interval/超时/任务数/告警时长等数值统一钳制到合理范围（如上报间隔 ≤60s、三网间隔 ≤600s、每类任务 ≤256），`time.Duration` 乘法不再被天文数字溢出，任务数不再无界开 goroutine
- **IP 探测失败保留已知 IP**（审查低危）：公网 IPv4/IPv6 探测一轮失败不再把已知地址清零上报、来回闪烁，保留上次已知值
- **CPU 计数回绕记 0**（审查低危）：/proc/stat 计数回退/回绕（或 idle 增量大于 total）时该帧 CPU% 记 0 并以新计数为基线，不再算出负数或假 100%
- **DNS 缓存容量上限**（审查低危）：dnsCache 上限 1024 条，超限先清过期条目、仍满则全清，stale 宽限语义不变
- **无变化不落盘**（审查低危）：60 秒周期保存先比对内容哈希，与上次写入完全相同就跳过写盘；流量/LastSeen 等任何变化都会改变内容、照常保存，不丢数据。备份恢复后强制写一次
- **publicState 缩短持锁**（审查低危）：锁内只做快照拷贝（节点/服务/任务/运行时结果），排序、标签解析、视图构建全部移到锁外，不再长时间堵上报与后台写入
- **配置推送不静默丢**（审查低危）：agent 发送队列满时，配置推送合并为最新一份待发（旧的被新覆盖），不再丢新配置；其它消息丢弃时打日志
- **审计覆盖备份导出/下载**（审查低危）：备份导出（backup_export，含是否带历史）与本地备份下载（backup_download，含文件名）写入审计日志；导入（backup_restore）此前已覆盖
- **Geo 查询退避**（审查低危）：国家查询失败进负缓存，2 分钟起指数退避、上限 1 小时，2 分钟重试循环与重连不再反复打免费接口；IP 中途变化改有界循环（最多跟 3 次），不再递归
- **通知截断**（审查低危）：发送前标题截到 500 字符、正文 4000 字符（UTF-8 安全、企业微信 2000），模板写坏或错误信息超长不再被渠道整条拒收
- **X-Forwarded-Proto 只信可信代理**（审查低危）：仅当 TCP 对端在 --trusted-proxies 内才采信该头决定 https（Cookie Secure、分享链接、base_url 生成），与 CF-Connecting-IP/X-Real-IP/X-Forwarded-For 同口径；直连者伪造该头不再有效
- **API 文档补新字段**（审查低危）：docs/API.md 补 kernel、no_nets、hidden（仅登录态）、report.nets[].seq、服务 cert_days/runners 的 code/err/stale，以及 /api/state 的 title/version/admin/now/groups/pings 结构
- **前端性能三项未修**（审查低危）：前端全量 innerHTML 重绘、卡片/列表双份 DOM、静态资源未压缩/API 无 gzip 暂不改——34 台规模下性能不构成瓶颈，重构风险大于收益，规模明显变大后再评估

## v0.2.23 - 2026-12-29

English: Third batch of the v0.2.16 code review, part 3 (install script + frontend): install.sh downloads are https-only including redirects (unless --allow-http), and parameters interpolated into systemd units are validated against injection characters; frontend API calls time out after 15s instead of stalling forever on a half-open connection, traceroute polling is capped with error handling, and the node page live view throttles ping-task chart reloads and fetches them in parallel. SHA256SUMS remains same-origin unsigned: signing needs a key setup; https-only transport plus checksum verification is the current mitigation.

- **install.sh 下载防降级**（审查中危）：curl/wget 默认只走 https 且重定向不许降到 http（--allow-http 才放行），中间人无法把下载重定向到 http 替换二进制
- **install.sh 参数注入校验**（审查中危）：拼进 systemd unit 的参数（--listen/--trusted-proxies/--server/--token/--version 与目录环境变量）拒绝空白、引号、%、$、反引号、分号等字符，--version 须为合法版本号
- **SHA256SUMS 同源未签名未改**（审查中危）：签名需要先建密钥体系与发布流程，现靠 https-only 传输 + SHA256 校验兜底；残余风险是 GitHub 账号/仓库被攻陷时校验和与二进制可被一并替换
- **前端请求超时**（审查中危）：API 请求 15 秒超时，连接半开时轮询不再永久停摆、旧数据不再冒充实时
- **路由追踪轮询有上限**（审查中危）：最多轮询约 2 分钟，连续失败 5 次报错停止，不再无限轮询无提示
- **节点页 live 减负**（审查中危）：延迟任务图 live 模式 30 秒刷一次（原每 2 秒全量重建+串行 N 请求），且改为并行拉取；Service Worker 缓存 v26

## v0.2.22 - 2026-12-29

English: Third batch of the v0.2.16 code review, part 2 (server/agent robustness): agent WebSocket connections are capped and per-connection report/result/heartbeat rates limited; known-token auth no longer takes the global write lock; LastSeen only moves on reports so crash-looping agents still trigger offline alerts, and a stale report from a previous session no longer reads as online; password-verifying admin ops (change password, enable/disable TOTP) are rate-limited per IP; alert delivery retries instead of losing events on transient channel failure; agent Collector is mutex-guarded across overlapping sessions, all sends are connection-identity-checked, traceroutes are concurrency-capped, ICMP replies must come from the target (and carry our id on raw sockets), and self-update refuses non-newer versions. Self-update signature verification is not added: it needs a signing-key setup; the existing SHA-256 + trial/rollback remains, and the downgrade guard closes the loop-install path.

- **agent 连接与上报限速**（审查中危）：同时在线的 agent WebSocket 上限 1024；单连接上报最快 500ms 一帧、任务结果 200ms、心跳 pong 1 秒，超速帧直接丢弃，单个失控 agent 刷不垮主控
- **已知令牌认证不再走全局写锁**（审查中危）：节点令牌命中走读锁快路径，只有注册/认领才取写锁，全队重连风暴不再串行堵住上报与 API
- **离线判定按最后上报算**（审查中危）：LastSeen 只在收到上报时更新，连接/断开不再刷新——崩溃循环的 agent 也能触发离线告警；新会话注册时清掉上一会话的残留上报，重连瞬间不再冒充在线
- **改密/开关 TOTP 限速**（审查中危）：与登录同口径按 IP 限速（10 分钟 5 次失败），会话被盗也无法无限猜旧密码；失败加 300ms 延迟
- **告警投递重试**（审查中危）：渠道瞬时故障时 30 秒、2 分钟后各重试一次，不再因状态已推进而永久丢失 firing 通知
- **agent 侧健壮性**（审查中危）：Collector 加锁，跨 session 并发采集不再竞态；所有发送都做连接身份校验，旧会话的 trace/IP 上报不会写到新连接上；traceroute 并发上限 2；ICMP 回包必须来自目标本身（raw socket 还须带本进程 id），伪造回包刷不了延迟/丢包数；自更新拒绝非更新版本，防降级循环安装。签名校验未做：需要先建签名密钥体系，现保留 SHA-256 校验+trial 回滚，残余风险是主控被攻陷时可推送任意新版本二进制

## v0.2.21 - 2026-12-29

English: The table view now shows a node's public remark (after the spec line), and the tag area is wider so two tags fit next to the name instead of the second being clipped.

- **列表视图显示公开备注**。此前公开备注只在卡片视图显示，列表视图只能悬停名字看 tooltip；现在列表名称第二行规格后跟「· 公开备注」，过长省略号、悬停看全文
- **列表标签区加宽**：标签容器上限 96px → 150px、名称列上限 230px → 300px，两个标签（如 Softbank路线 + 探针服务器）能并排完整显示，不再把第二个标签切掉一半；标签过长时省略号收尾；Service Worker 缓存 v25

## v0.2.20 - 2026-12-29

English: Third batch of the v0.2.16 code review, part 1 (data safety): transient zero/drop traffic counter readings no longer recount the whole counter; legacy traffic data without a settings key recomputes instead of zeroing; a "null" data.json falls back to .bak and the first save after recovery preserves .bak; backup restore rolls data.json back if the history write fails, no longer holds the store lock during file IO, and caps total decompressed size/entry count (gzip bomb); history encoding no longer holds the lock; agent report floats are sanitized (Inf/NaN/huge clamped) before entering history; Save failures are logged instead of swallowed.

- **流量计数瞬时归零/大幅回落不再整段重复计入**（审查中危）。此前 agent 读 /proc 失败上报 0,0 会把基线拉到 0，恢复时整个计数器再计一遍，可虚增数百 GB。现在 0,0 读数（基线非零、非重启）整帧忽略；非重启大幅回落（>50%）不移动基线，计数回来只计超出旧基线的部分；小幅回落（接口永久移除）仍移动基线、后续增长照常计
- **旧数据改重置日不再清零本期流量**（审查中危）。无周期设置标记的旧数据，第一次带标记对齐时按设置变更用历史曲线重算，不再直接清零
- **data.json 为 null 不再静默空配置启动**（审查中危）。此前 `null` 能解码成空配置且不报错，节点/设置全丢，首次保存还把损坏文件轮转覆盖完好的 .bak。现在非 JSON 对象一律按损坏处理、回退 .bak；从 .bak 恢复后的首次保存不触碰 .bak
- **备份恢复更稳**（审查中危）：history 写入失败时 data.json 回滚到导入前版本，不留新配置+旧历史；恢复的文件 IO 不再持数据锁（只持保存锁），全队上报/API 不再被全量 IO 阻塞；解压加总量上限与条目数上限，gzip 炸弹/海量条目直接拒绝；history 编码先快照再无锁编码，不再持锁做 gzip+gob
- **agent 上报数值校验**（审查中危）：CPU/负载/延迟/丢包等浮点入历史前钳制到合理范围，Inf/NaN/天文数字不再毒化历史与面板 JSON；history 写入层同样拒绝非有限值
- **保存失败不再被吞**（审查中危）：各处裸 Save() 改为失败打日志，磁盘满时能在日志里看到，不再以为已保存

## v0.2.19 - 2026-12-29

English: A custom site title no longer flashes the default "LiteProbe 探针" in the page header on refresh — the server now injects the custom title into the header brand text as well as the browser tab title.

- **自定义站点标题不再闪现默认名**。此前服务端只把自定义标题写进浏览器标签 `<title>`，页头品牌文字仍是写死的「LiteProbe 探针」，要等页面脚本拉到 `/api/state` 才改过来，刷新时先闪一下默认名（无痕模式同样）。现在服务端下发首页/节点页时把页头品牌文字一并替换为自定义标题，首屏即正确；节点页的 `<title>` 保持「节点详情」不再被站点标题覆盖；Service Worker 缓存 v24

## v0.2.18 - 2026-12-29

English: Second batch of fixes from the v0.2.16 code review (high-severity items 3, 4 and 5): a malformed history file in a backup is now rejected instead of crash-looping the server after import; agent handshakes racing node deletion or backup restore can no longer panic or leave zombie connections; and pending nodes can no longer be claimed with self-reported identity — claiming now requires the connection source IP to match, or --name plus the node's one-time claim code shown in the admin panel.

- **畸形 history 备份不再导入后崩溃循环**（审查高危3）。此前备份导入只验 history.gob 能解码：里面若有 nil 序列、nil 环、步长为 0、空环等畸形结构，文件照样落盘，之后每次启动加载历史都在 Resize 处 panic、崩溃循环。现在解码时逐项校验（序列/环非空、步长正确、环长有界、桶数值有限），畸形文件在导入时就被拒绝；启动加载遇到畸形文件也只报错并以空历史启动，不再崩
- **握手与删节点/恢复备份竞态**（审查高危4）。此前 agent 握手期间节点被删、或备份恢复换掉数据，服务端可能 nil panic；删节点/恢复清掉运行时状态之后，握手中的连接还可能注册成僵尸连接，继续给已删节点写历史、运行时条目永不清理。现在握手两处复查节点仍存在（注册运行时状态时持数据写锁，与删节点/恢复互斥），节点已不在就干净断开；已删节点的上报/结果直接丢弃、不重建历史
- **待接入节点认领不再认自报身份**（审查高危5）。此前持有共享注册令牌的人自报 MachineID、公网 IP 或节点名，就能冒领待接入节点并拿到它的专属令牌；分组注册令牌还能认领别组的待接入节点。现在认领只认两种证明：连接来源 IP 与认领 IP 相同（Agent 自报的 IP 不再参与），或 `--name 节点名` 加后台待接入列表里的一次性认领码 `--claim-code 认领码`（认领成功即作废）；MachineID 认领已取消；分组令牌只能认领本组待接入节点。已有待接入节点升级后自动生成认领码（后台可见，公开页不显示）。已接入节点与新节点自动注册不受影响；Service Worker 缓存 v23

## v0.2.17 - 2026-12-29

English: First batch of fixes from the v0.2.16 code review (high-severity items 1 and 2 only): a failed report write now tears the session down and reconnects instead of silently stopping reports forever, and agents self-heal half-open connections via an app-level heartbeat (ping every 20s; no server message for 60s means reconnect).

- **上报写失败不再静默停报**（审查高危1）。此前 report 写失败时上报循环直接退出、会话不关闭：读侧还活着时 agent 自认已连接、永久停报且永不重连。现在写失败打日志并关连接，逼读侧报错走重连退避，积压结果仍留待下一会话回放
- **agent 半开连接自愈**（审查高危2）。此前 agent 只靠 120 秒读超时判断连接死活，且服务端 WebSocket Ping 帧会续期：主控重启后若路径半开（TCP 仍 ESTAB、数据发不出去、也读不到断开），中间层续发的 Ping 能让 agent 一直以为连接正常、永不重连（2026-12-29 线上实测一台卡住靠手动重启恢复）。现在 agent 每 20 秒发应用层 ping、主控立刻回 pong；超过 60 秒没收到任何服务端数据消息（pong/config 等都算，WebSocket Ping 帧不算）就主动断开走现有重连退避，日志打 `heartbeat timeout`
- **旧主控兼容**：主控在 welcome 里带心跳能力标记，agent 只对带标记的主控启用 60 秒判定。按主控先升、agent 后自更新的顺序全程生效；若主控回滚到旧版，新 agent 不会被误杀，半开自愈退回旧的 120 秒读超时行为
- **页头 logo 与文字对齐**：logo 由 22px 降到 19px，与 17px 标题字高视觉对齐（此前比字高出一截、偏大）；首页、节点页、后台三处一致；Service Worker 缓存 v22

## v0.2.16 - 2026-12-29

English: In the table view, tags now sit right next to short node names (the name no longer reserves a fixed 48px minimum width).

- **表格视图短名字与标签贴紧**。节点名原有 48px 最小宽度，像「HK」这样的短名字后面会空出一截再跟标签；去掉最小宽度后标签紧跟名字。长名字带多个标签时标签仍先收缩（已有 `flex-shrink:1000`），名字不会被标签挤掉；Service Worker 缓存 v21

## v0.2.15 - 2026-12-29

English: "Select all" switch next to multi-select node lists in admin dialogs (latency task sources, service monitor runners), with indeterminate state for partial selection.

- **新功能：多选节点「全选」开关**。「延迟任务」编辑框的「执行节点」标签旁新增「全选」复选框：勾上即全部节点勾选，取消即全部取消；手动勾满时自动变为勾选，只勾了一部分时显示半选
- 同一组件也用在「服务监控」的「检测点」多选上；选项少于 2 个时不显示
- 只改前端，不改变任何已有任务的勾选状态；Service Worker 缓存 v20

## v0.2.14 - 2026-12-29

English: Latency tasks can opt in to the dashboard line ranking (per-task switch, off by default, also for existing tasks); opted-in tasks become extra tabs after the carriers with the same best/worst rules.

- **新功能：仪表盘线路排行可加入自定义延迟任务**。「延迟任务」编辑框新增「显示在仪表盘线路排行」开关，默认关闭，已有任务升级后也保持关闭；列表里开启的任务带「仪表盘」标签
- 开启的任务按延迟任务列表的顺序，作为额外标签排在 电信 / 联通 / 移动 之后；有自定义标签时卡片标题显示「线路排行」，否则仍是「三网线路」
- 规则与三网一致：最优按延迟排（丢包低于 设置→仪表盘 的阈值，默认 10%），不足 5 台按丢包补齐并标「超阈值」。数据为各来源节点该任务最近窗口（约 100 次探测，10–60 分钟）的平均延迟与丢包；离线节点、待接入节点和过期结果（3 个间隔加 1 分钟无新结果）不计。「不测三网」只影响三网标签，自定义任务按该任务自己的来源节点计算
- **最差也按线路分标签**：「最差」改为每条线路（含自定义任务）各列 5 台，丢包优先、再看延迟（之前是三网混在一起的 8 条）。所选标签与最优/最差会记住，10 秒刷新后保持
- 标签多时桌面换行、手机单行横向滑动（选中的标签自动滚到可见），不挤压最优/最差按钮
- Service Worker 缓存 v19；新增测试：开关默认关闭/旧数据兼容、自定义标签顺序与门槛、离线与过期结果排除、不测三网节点只排除三网、最差分线路

## v0.2.13 - 2026-12-29

English: Small fixes: container/Docker/ZFS memory and disk figures, traffic quota beyond 100%, dialogs keep input on failed saves, no fake success toasts, Geo results for changed IPs, separate manual/auto backups, HTTP checks follow redirects (optional), stale DNS expires; new: clear the audit log, manual ordering of latency tasks.

- **新功能：清除操作日志**。「操作日志」页新增「清除」按钮：可清除 7 / 30 / 90 天前的记录或全部记录（全部需再次确认）；清除后会写入一条「清除了操作日志（N 条）」，清除动作本身可追溯。接口 `POST /api/admin/audit/clear`，仅管理员
- **新功能：延迟任务手动排序**。后台「延迟任务」列表可拖动排序（另有 ↑ ↓ ⤒ 按钮，方便手机），顺序保存在服务端；首页卡片/表格里的延迟任务小标签和节点详情页的延迟图表都按这个顺序显示。已有任务保持原顺序
- **Agent：容器内存统计**。只设置了 CPU 配额、没有内存限制的容器，内存改用主机的已用/总量（之前是容器用量对主机总量，比例偏低）；设置了内存限制时仍用 cgroup 的用量/限制
- **Agent：Docker 磁盘统计**。以 `--root /host` 方式挂载主机根目录运行时，读取主机的挂载表并统计所有真实分区（之前只算根分区）
- **Agent：ZFS 不再重复计算**。同一存储池的多个 dataset 共享剩余空间，剩余空间每个池只计一次（之前每个 dataset 都加一遍，总量虚高）
- **流量配额超过 100%**。首页和节点页显示真实百分比（如 112%）并注明超出多少，首页数字变红；进度条仍封顶
- **后台对话框**。保存失败时对话框不再关闭，已填写的内容保留并提示错误；保存中按钮暂时禁用防止重复提交
- **不再假提示成功**。撤销会话失败时只提示失败（之前会同时提示「已撤销」）；复制在剪贴板接口不可用、兜底复制也失败时提示「复制失败」
- **Geo：IP 变化**。国家查询完成时若节点 IP 已变，丢弃旧结果并按新 IP 重新查询（之前可能把旧 IP 的国家写到节点上，且新 IP 的查询会被正在进行的旧查询挡掉）
- **备份：手动与自动分开**。「立即备份」生成的文件名带 `-manual`，单独轮换；同一天的手动备份不再让当天的自动备份跳过，也不会挤掉自动备份
- **服务检测：HTTP 跟随跳转**。默认跟随最多 5 次跳转，按最终响应判断（之前 3xx 直接算正常）；每个监控可勾选「不跟随跳转（3xx 视为正常）」保持旧行为。旧版 Agent 在升级前仍按旧行为检测
- **DNS 解析失败**。解析失败时缓存的旧地址最多再用 30 分钟，之后报告解析失败（之前永久沿用旧 IP）
- Service Worker 缓存 v18；新增测试：ZFS/挂载统计、Geo IP 变化、手动/自动备份、HTTP 跳转、DNS 过期、清除操作日志、延迟任务排序

## v0.2.12 - 2026-12-29

English: Alert and data accuracy: online status needs fresh reports, stale service results become unknown, deleting a node clears its alerts; traffic periods split at the boundary and are recomputed (not zeroed) when the reset day or timezone changes, virtual interfaces excluded; agent data limits and server-side timestamps; bounded offline backlog replayed in batches; TOTP replay fix and password-protected 2FA binding; content-hashed assets, a stricter service worker and a Content-Security-Policy.

- **告警：在线按上报新鲜度判断**。Agent 连着但超过 10 倍上报间隔（至少 30 秒）没有上报，就算离线：首页/详情/仪表盘显示离线并按离线规则告警（之前 WebSocket 不断就一直显示在线）
- **告警：服务检测结果过期**。某检测点 3 个检测间隔 + 1 分钟没有新结果（节点离线、Agent 停止或已不在检测点里），该检测点状态为「未知」（首页灰色，不计入正常/故障）；之前处于故障告警的会以「状态未知（已停止上报检测结果）」结束，不再一直卡在故障。过期按服务端收到时间判断，Agent 时钟偏差不影响
- **告警：删除节点清理干净**。删除（含批量删除）节点时一并清除它的告警状态、仪表盘/通知页里的相关事件、作为检测点的服务结果与历史、延迟任务结果，并把它从服务检测点和延迟任务来源里移除；alert_state.json 立即更新（之前服务故障告警会残留且一直显示）
- **流量：跨周期增量按时间拆分**。一次上报的增量跨过重置时刻（例如 Agent 离线多时后重连）时，只把重置之后那部分按时间比例计入新周期，不再整段算进新周期
- **流量：改重置日 / 时区不再清零**。修改节点重置日或站点时区后，按历史网速数据重算本期：新周期起点更晚就扣掉中间那段，更早就补上那段（精度取决于历史保留：1 天内按分钟，更早按 15 分钟）；自然到期重置仍从 0 开始。已有数据第一次运行时只记录当前设置，不做重算，本期数值保持不变
- **流量：默认排除更多虚拟网卡**。Agent 统计流量时额外跳过 bond/team、VLAN（vlan*、eth0.100 这类）、ppp、ifb、gre/sit/ipip/vxlan 等隧道、macvlan/ipvlan 等接口，避免与物理网卡重复计数；v0.2.5 的 fanout `fov*` 规则和「网卡消失不重复累加」逻辑保持不变。升级后若某台机器的汇总计数因此变小，服务端按「网卡变动」处理，不会多算也不会清零
- **Agent 数据限制**。服务端只接受节点被配置的三网 key（最多 16 个，同 key 只取一次）和分配给该节点的服务检测 / 延迟任务 ID，每帧最多 1000 条结果；结果时间戳以服务端为准：未来时间改为收到时间，超过 24 小时的丢弃，回放的旧结果不会覆盖较新的状态；历史里迟到的数据只会填补空白分钟，不会打乱正在汇总的那一分钟或覆盖已有数据
- **Agent 离线积压**。断线期间检测结果最多保留 2000 条（超出丢最旧），重连后按时间顺序分批回放（每帧 ≤200 条且 ≤256 KB，远低于 1 MB 读取上限，之前一次性发送可能超限导致断线并丢掉整批）；发送失败的批次放回队列不再丢失；修复旧会话的上报协程可能在新连接握手前抢先写入的竞争
- **安全：TOTP 防重放**。验证码校验与「已用时间步」更新改为同一把锁内完成，同一个验证码不能被两个并发登录同时使用；更早的时间步同样拒绝
- **安全：开启 / 重新绑定两步验证需要管理员密码**（与关闭一致），仅凭会话无法替换验证器；后台开启界面新增密码框
- **缓存：静态资源按内容哈希**。页面引用的 CSS/JS 地址带内容哈希（`/app.css?v=<hash>`），只有当前哈希才长期缓存，旧/未知参数一律需重新验证，新 HTML 不会再配上旧 JS
- **缓存：Service Worker v17**。不再缓存 `/admin`、带分享参数的链接、`/api`、`/sw.js`；首页和节点页网络优先、离线时回退（每页一条，忽略参数）；静态资源只按精确的哈希地址缓存；缓存最多 40 条，旧 v16 缓存激活时删除
- **安全：基础 CSP**。所有页面带 `Content-Security-Policy`（只允许本站脚本、无内联脚本/eval，允许内联样式，图片允许 https/data 以兼容自定义图标）；若在「站点」里设置了自定义页头/页脚 HTML，公开页面会放宽为允许内联和 https 脚本/样式/iframe，后台始终是严格策略。HSTS 交给 Cloudflare，未添加
- 测试里的 Docker 内网地址示例换成中性占位地址；新增测试：上报超时离线告警、服务结果过期、删除节点清理、流量拆分/重算/虚拟网卡、Agent 数据限制与时间戳、离线积压与分批、TOTP 并发重放与绑定密码、哈希资源/缓存头/CSP、历史迟到数据

## v0.2.11 - 2026-12-29

English: Safer installs and upgrades (SHA256SUMS verification, https-only mirrors, upgrade-server keeps settings with backup, health check and auto rollback), agent self-update with automatic rollback, no Docker `latest` for prereleases, configurable best-lines loss threshold, and an English home-card layout fix.

- **安全：安装脚本校验 SHA256**。`install.sh` 的所有下载（服务端、双架构 Agent 分发包、Agent 安装）都按 release 的 `SHA256SUMS` 校验，缺失或不匹配即中止（fail closed），并检查二进制版本号与所选版本一致；`latest` 先解析成具体标签再下载，避免中途发版导致不一致。`LP_GITHUB_MIRROR` 必须是 https；从面板下载 Agent 时面板地址也须是 https，并按面板新增的 `/download/SHA256SUMS` 校验；确需 http 可加 `--allow-http`（或 `LP_ALLOW_HTTP=1`）
- **升级：upgrade-server 沿用现有设置并可回滚**。未传的 `--listen`、`--trusted-proxies` 及服务单元里的 `Environment=` 都沿用当前 systemd 单元（之前不传 `--listen` 会被改回 `127.0.0.1:8090`）；面板下发的脚本不再锁定面板版本，`upgrade-server` 不带 `--version` 即升到最新。升级前自动备份 data（不含 data/backups）、二进制、dist、服务单元到 `/opt/liteprobe/upgrade-backups/<时间>/`（保留最近 5 次）；启动后做健康检查（服务 active 且返回新版本号），失败自动回滚并恢复运行
- 修复：面板下发的 `install.sh` 里版本占位符被一并替换，导致「是否具体版本」判断失效、Agent 实际总是装 latest
- **Agent 自更新更安全**：同一时间只允许一次更新（进程内互斥 + 文件锁），新二进制落盘 fsync、先运行 `version` 校验版本号再替换，旧版保留为 `liteprobe.prev`；新版本启动后进入试运行，120 秒内（`LP_UPDATE_TRIAL` 可调）没连上面板或试运行期间重启超过 3 次（崩溃循环），自动换回旧版并记录失败版本，6 小时内不再重试该构建。本次从 v0.2.10 升级仍由旧版更新逻辑完成，此后的升级才有自动回滚
- CI：只有正式版标签（不含 `-`）的推送才更新 Docker `latest`；手动触发和预发布标签（如 `v0.3.0-rc1`）只推自身版本标签，Release 标记为预发布
- **仪表盘三网最优线路**：丢包阈值改为后台设置（设置 → 仪表盘，默认 10%，卡片副标题显示当前阈值）；每个网络固定列出最多 5 台，先按延迟列丢包低于阈值的节点，不足 5 台时用其余在线节点按丢包（再按延迟，超时排最后）补齐，并标记「超阈值」；不测三网的节点仍不参与
- 修复：英文界面首页卡片「Period traffic」「Total (since boot)」标签与数字重叠；标签列按内容宽度，英文「Total / since boot」分两行（中文不变）
- Service Worker 缓存升至 v16；新增测试：面板 SHA256SUMS、安装脚本占位符、Agent 更新（校验/版本检查/锁/试运行回滚/确认/过期标记）、最优线路阈值与补齐、阈值设置

## v0.2.10 - 2026-12-29

English: Security fixes (trusted proxies for real client IPs, registration-token hardening, atomic login limit, data validation, open redirect and stored XSS fixes) and a per-node "Skip carrier latency" switch.

- **安全：真实 IP 只信任反代**。新增 `--trusted-proxies`（环境变量 `LP_TRUSTED_PROXIES`，默认 `127.0.0.1,::1`，支持 IP/CIDR），只有来自这些地址的连接才读取 `CF-Connecting-IP` / `X-Real-IP` / `X-Forwarded-For`，否则一律用 TCP 对端地址，伪造请求头不能再绕过登录限速或伪造操作日志 IP；`install.sh server|upgrade-server` 支持同名参数，升级时不带则沿用原设置。反代在 Docker 里时请填该容器的 IP
- **安全：注册令牌不再交出已有节点的 token**。全局/分组注册令牌只能新建节点或认领「待接入」节点；machine-id 与已接入节点相同的注册会被拒绝，已接入机器重装需用节点自己的安装命令（节点 token）或先在后台删除节点。已连接的 Agent（用节点 token）不受影响
- **安全：登录限速原子化**。校验密码前先占用尝试名额（每 IP 10 分钟 5 次，含进行中的请求），并发请求不能同时绕过；失败记录定期清理并有上限；失败登录的操作日志按 IP 每 10 分钟合并为一条，另有全局每小时上限，超出部分汇总记录
- **安全：数据校验**。启动加载 `data.json` 与导入备份时做结构校验：丢弃 null 条目，补全并去重节点/分组/服务/延迟任务/通知渠道的 ID，节点 token 与注册令牌去重，规范币种/周期/到期日/国家代码，畸形数据不再导致崩溃
- **安全：密码长度**。超过 72 字节（bcrypt 上限）的密码直接拒绝并给出明确提示（后台改密、`server --password`、`passwd`），不再可能写入空哈希
- **安全：开放重定向**。登录后的 `next` 跳转改用 `new URL()` 校验同源（`/\evil.example` 这类地址不再放行）；分享链接的服务端跳转也只会跳到本站路径
- **安全：存储型 XSS**。币种只接受 3 位字母代码、计费周期只接受内置选项、到期日必须是有效日期、国家代码必须是 2 位字母；首页价格/剩余价值文本输出前转义
- 修复：时区设置读写并发（data race），改为原子指针；节点等 ID 改为 64 位随机并检查冲突（旧 ID 保持不变）
- 修复：Agent 握手时偶尔先收到配置再收到 welcome（另一台注册触发的全量下发抢先），现在 welcome 一定是第一条消息
- **新功能：节点「不测三网」**（后台节点编辑 + 批量操作）。开启后服务端不再下发三网目标（Agent 停止探测），首页网格/表格三网显示「—」，节点页标注「不测三网」并隐藏三网图表，仪表盘三网最优/最差线路不再包含该节点；适合 WARP、家宽等延迟无意义的机器
- Service Worker 缓存升至 v15；新增测试：可信反代与伪造请求头、注册令牌接管、并发登录限速与日志合并、畸形数据加载/导入、超长密码、重定向、文本白名单、时区并发（`go test -race`）、不测三网

## v0.2.9 - 2026-12-29

English: Chinese / English UI switch, English notifications, and best lines per carrier on the admin dashboard.

- **中英文界面**：首页、节点详情、后台、登录页、分享页全部可切换中文 / English，页头按钮一键切换并记住选择（localStorage `lp-lang`）；英文下日期与时长按英文格式显示
- 后台「设置 → 站点」新增默认语言（中文 / English / 跟随浏览器，默认中文），访客未手动切换时使用；PWA 名称随语言变化（`/manifest.json` 改为服务端按语言生成）
- 通知模板新增语言选项（中文 / 英文），告警与恢复消息、测试消息按所选语言发送；接口错误改为错误码，前端按当前语言显示
- **仪表盘三网最优线路**：每个网络列出近期平均延迟最低、丢包 < 5% 的前 5 台在线节点，与原「最差线路」用「最优 / 最差」标签切换
- Service Worker 缓存升至 v14 并缓存 `i18n.js`；新增英文 README（README.en.md），README 顶部链接更新说明
- 新增测试：界面文案中英对照完整性、最优线路排序与过滤、英文通知

## v0.2.8 - 2026-12-29

- 后台节点页「批量安装命令 / 添加节点」按钮靠右对齐（原浮在页面中部）

## v0.2.7 - 2026-12-29

- 首页分组标签数量改用与名称相同的字体，数字底部与英文名称下对齐

## v0.2.6 - 2026-12-29

- 首页分组标签的数量与分组名称同字号、同高度（原数量小一号）

## v0.2.5 - 2026-12-29

- 修复：Agent 每 120 秒断线重连。服务端每 30 秒发的 WebSocket Ping 不刷新 Agent 的读超时，连接在最后一条数据消息后 120 秒必断；现收到 Ping 时续期并回 Pong，连接可长期保持
- 修复：并发写盘可能写坏 `data.json`。周期存盘与登录/注册/后台写并发时共用同一临时文件，内容交错甚至变空文件；现存盘串行化、临时文件名唯一，备份恢复与在途存盘也不再互相覆盖（`history.gob` 同样处理，权限收紧为 0600）
- 修复：装有 fanout 的机器月流量虚增（实测一台本期上行虚增到 2.27 TB）。Agent 不再统计 fanout 的 `fov*` 虚拟口；服务端计数回退时先看主机 uptime，非重启（接口重建）不再把剩余累计整个重复计入

## v0.2.4 - 2026-12-28

- 修复：首页分组标签里的数量与文字上下不对齐

## v0.2.3 - 2026-12-28

- 首页：点击表格行或卡片的任意位置即可进入节点详情（链接、按钮、选中文字时除外；Ctrl/⌘+点击或中键在新标签打开）

## v0.2.2 - 2026-12-28

- **移除「从 komari 导入」**：删除后台「设置 → 从 komari 导入」及接口 `/api/admin/komari/preview`、`/api/admin/komari/import`，README 中的迁移说明一并移除
- 保留：待接入节点、按公网 IP / `--name` 认领、全局批量安装命令、备份与恢复；旧数据里的 `komari_uuid`、`claim_ips`、`pending` 字段照常读写，升级无需迁移（新增加载旧 data.json 的测试）；后台节点列表不再显示 komari 标签
- 修复：Agent 注册/认领节点后先同步写盘再下发令牌（原为异步写盘，可能与随后的写入竞争，测试偶发失败）

## v0.2.1 - 2026-12-28

后台功能补全（部分思路参考 komari 后台）。升级后旧的登录 Cookie 失效，需要重新登录一次；原告警设置自动迁移为通知规则，旧字段仍会同步写回，可回退到 v0.2.0。

- **仪表盘**：后台首页，在线/离线/待接入/总数、7 天与 30 天内到期、24 小时流量合计与 Top 5、CPU/内存 Top 5、三网丢包/延迟最差线路、最近告警，每 10 秒刷新
- **通知**：按事件的规则（上下线、CPU、内存、硬盘、三网丢包、三网延迟、流量配额、到期、服务、SSL），各自开关、阈值、持续时间、渠道、是否发送恢复；节点级离线宽限秒数；渠道新增 Bark、邮件 SMTP（SSL/STARTTLS）、企业微信、钉钉（加签）、飞书（签名），与 Telegram/Webhook 并列可多个；标题/正文模板变量 `{{title}} {{message}} {{node}} {{kind}} {{state}} {{site}} {{time}}` 带预览；每个渠道可单独测试（也可用未保存的填写测试）
- **告警可靠性**：正在告警的状态写入 `alert_state.json`，重启或升级后不重复发送、也不会漏发恢复；节点离线期间保留其 CPU/内存等告警状态，回来时只发一条合并的「恢复上线」消息；离线时长从服务启动时刻起算，升级重启不会群发离线；关闭的规则静默清除状态
- **账号安全**：登录会话列表（设备、IP、登录与最近活动时间），可撤销单个或退出其他所有设备；TOTP 两步验证（扫码或手输密钥开启，10 个一次性备用码，登录时必填，防重放）；后台修改密码需原密码，成功后退出其他设备；`liteprobe passwd` 会退出所有会话，新增 `--reset-2fa` 关闭两步验证
- **操作日志**：登录成功/失败、退出、修改设置/密码、节点与分组改动、排序、批量操作、导入/备份、两步验证、分享链接、自动续费等，按类型/时间/关键字筛选并分页，保留 90 天
- **站点**：私有站点（首页、节点页、公开状态与历史接口需登录或分享链接，`/api/v1` 需 API Token）；限时分享链接（1 小时到永久，可撤销，只读）；自定义 Header/Footer HTML、网站图标 URL、站点描述
- **数据**：历史保留天数可调（1 分钟精度 1–3 天、15 分钟精度 7–180 天，调整即时生效并保留最新数据），显示 data.json/history.gob/操作日志/备份占用与曲线条数，一键清理孤立曲线、导入前备份文件或全部历史
- **节点管理**：节点按分组显示，拖动（Pointer Events，鼠标与手机触屏通用，无依赖）或上移/下移/置顶手动排序，分组页可拖动调整分组顺序，一次提交保存；首页「默认排序」完全按后台顺序（分组 → 节点），表头/下拉排序仍可覆盖；多选批量移动分组、隐藏/取消隐藏、静音/取消静音、开关自动续费、删除、导出 CSV（不含 Agent token）；新增「自动续费」，到期后按计费周期顺延到期日（月末日期保持）并记操作日志
- **首页流量显示统一**：网速、本期流量、累计(开机以来) 三项在网格与表格视图、总览和节点页使用同一份定义（同一字段、同一标签、同一顺序 ↑ 上行在前 ↓ 下行在后、同一单位与两位小数）；表格「本期流量」显示 ↑/↓ 并保留按计量方式计算的配额百分比与进度条，卡片新增「本期流量」行、设了配额时显示「配额」进度条；可按本期上行/下行、累计上行/下行排序；公开接口新增 `period_up` / `period_down`
- **首页延迟任务**：公开的延迟任务（如「江苏电信」「江苏移动」）以小标签显示在执行节点的三网下方（表格与卡片）
- **修复**：komari 导入时同一批里共用一个 IPv4 的机器（NAT）不再被合并成一个节点；被多个节点共用、或已被在线节点使用的 IP 不再用于认领待接入节点（优先用 IPv6，仍可 `--name` 认领）；网格与表格视图的上传/下载数值不一致；登录会话与两步验证计数改为同步落盘
- 依赖：新增 `rsc.io/qr`（纯 Go）生成两步验证二维码

## v0.2.0 - 2026-12-28

迁移与备份。

- **备份与恢复**：后台「设置 → 备份与恢复」下载单个 `liteprobe-backup-YYYYMMDD-HHMM.tar.gz`（`data.json` + 可选 `history.gob`）；上传后先校验并显示节点/分组数，确认后原子写入并热加载，无需重启，原数据保存为 `data.json.pre-import-时间`（保留 5 份），当前管理员登录保持有效；Agent 会自动重连到恢复后的节点。命令行新增 `liteprobe backup --data DIR -o FILE [--no-history]` 与 `liteprobe restore --data DIR FILE`（需先停止服务）。可开启每天本地自动备份（`data/backups/`，默认保留 7 份）、手动立即备份并在后台下载
- **从 komari 导入**：后台「设置 → 从 komari 导入」，填面板地址读取公开 `/api/nodes`（或粘贴 JSON），可附 komari 客户端列表以获得 IP；预览表可逐个勾选、修改国家代码，重名/同 IP/已导入过可选跳过或合并；映射分组、地区旗帜、价格（-1 免费，0 可选免费或不设）、周期（按 komari 天数区间）、到期（≥2200 年视为长期）、标签、公开备注、排序、隐藏、流量配额与计量方式
- **待接入与按 IP 认领**：导入的节点为「待接入」，不出现在首页和公开 API、不触发告警；Agent 用注册令牌连接时，若公网 IPv4/IPv6（Agent 上报或连接来源）与待接入节点的认领 IP 相同，就绑定到该节点并保留名称/计费/标签，否则按 `--name` 精确匹配，再否则照常新建。认领 IP 仅后台可见，可在编辑节点时修改
- **批量安装命令**：新增全局注册令牌，后台「节点 → 批量安装命令」给出所有机器通用的一条命令（可重置令牌）；新机器进入第一个分组。`install.sh agent` 与 `liteprobe agent` 新增 `--name`；安装脚本在无 TTY 时不输出颜色码、下载限时，结束时等待连上面板并打印「安装成功：node …」或明确的失败原因，适合 komari 批量执行，可与 komari-agent 并存，重复执行不会产生重复节点
- 后台节点页：待接入节点单独分区显示（数量、认领 IP、可直接用节点安装命令绑定）
- 修复：搜索框占位文字不再被 Ctrl K 提示遮住


## v0.1.9 - 2026-12-28

信息布局参考 [字景 Glyphscape](https://github.com/Ethan2258/monitor-theme-Glyphscape) 主题（MIT）的排版思路重排，配色与代码沿用 LiteProbe 自有「信号塔」视觉，未复制其代码。

- 首页工具栏：「节点 N」标题、分组胶囊标签带数量、状态筛选（离线 N / 即将到期 N，7 天内到期或已过期，再点取消）、搜索框支持 Ctrl/⌘ + K 聚焦（Esc 清空）、排序下拉在网格与列表视图都可用、网格/列表图标切换
- 列表（表格）视图改为两行单元格，1440 宽下不隐藏任何关键列：节点（国旗 + 名称 + 标签 / 系统图标 + 虚拟化 · 架构 · 核数）、状态（在线 / 运行「30 天 2 小时」，离线显示离线时长）、CPU（% / 细进度条 / 负载 1·5·15）、内存与硬盘（% / 进度条 / 已用）、网速（↓ ↑ 上下两行）、延迟（三网各一小列：当前 ms 按等级着色，下面线路名 + 丢包率；表头「∿」可切换成每网小折线）、本期流量（配额百分比 / 进度条 / 已用 / 配额，未设配额显示已用 + 不限）、价格 · 剩余（「¥29.90 / 月付」/「剩余 ¥11.79 · 12 天后到期」，今天到期琥珀、已过期红色）；1620px 以上再显示累计 ↓↑。行高固定 58px（手机 52px），表头点击排序保留，并新增本期流量、剩余价值排序；窄屏逐级隐藏次要列，390px 不横向滚动
- 网格（卡片）视图：名称右侧显示在线时长或「离线 N 小时」；第二行系统图标 + 虚拟化 · 架构，右侧到期提示；CPU/内存/硬盘/流量每行「进度条 + 百分比 + 核数/容量」；网速与累计 ↓↑；三网每行一条心跳条（最近 30 次检测，每格按延迟等级着色，超时为红）+ 当前延迟与丢包；底部「费用 ¥29.90 / 月付 · 剩余 ¥11.79」；离线卡片整体淡红底色
- 计费：后台周期新增「五年付」「一次性」（旧数据「永久」按一次性处理），币种新增 TWD/SGD/KRW/CAD/AUD/RUB/INR/CHF；公开状态新增 `remain_value`，按「价格 × 剩余天数 ÷ 周期天数」折算剩余价值（含单元测试）
- 节点详情：顶部显示当前三网延迟；新增「在线率」格子条（按所选范围切成 60 格，悬停看每段在线比例）；账单改为「费用」：续费、到期（几天后到期/今天到期/已过期）、剩余价值、流量重置日与剩余天数
- 修复：延迟图在点很密时丢包红点糊成一片，现在会按点距自动缩小并调淡

## v0.1.8 - 2026-12-28

- 全站换成自有视觉（不再沿用 mochi 配色）：深色为墨蓝底、浅色为暖白纸色底，唯一强调色为信号青，警告琥珀、异常珊瑚红；所有数值（百分比、速率、延迟、流量）用等宽字体；状态改为卡片/行左侧细色条 + 小圆点；进度条 4px，按阈值变色（<70 青、<90 琥珀、≥90 红），磁盘同一套颜色；新的波形 Logo 与图标；后台同步换色
- 首页总览：五个指标改为紧凑数字块（大号等宽数字 + 小标签），网络速率改为细面积图（上传青、下载琥珀）；分组改为下划线标签并显示节点数；视图切换改为分段按钮
- 表格视图：每行固定高度（桌面 52px、手机 48px），所有单元格垂直居中、左右内边距统一；文字左对齐、数字右对齐等宽、进度条居中百分比在旁；名称列不再把行撑高；价格/标签单行超出省略
- 三网延迟恢复为「每个网络一列」：当前延迟（按等级着色）+ 丢包率，下方一条小折线
- 表头点击排序：名称、系统、状态、CPU、内存、磁盘、价格/到期（按剩余天数）、各网络延迟与丢包（超时排最后）、上传/下载速度、总上传/总下载；再点切换升/降序，第三次恢复默认；显示 ▲/▼；离线节点始终排在在线之后；选择记在浏览器里，2 秒刷新后保持顺序与滚动位置。网格视图提供同样键的排序下拉框
- 节点详情页重做：顶部概要（国旗、名称、在线状态、运行时间、标签、最后上报、Agent 版本）；CPU/内存/磁盘/网络/本月流量/负载指标块；系统、硬件、网络、账单信息分区（内核、虚拟化、交换分区、IPv4/IPv6 是否可用（不显示 IP）、连接数、进程数、开机以来与本月流量、价格、到期、备注）；时间范围 实时 / 1 小时 / 4 小时 / 1 天 / 7 天 / 30 天；三网延迟图可逐条开关，并给出所选范围的 平均/最小/最大/丢包率，丢包时刻用红点标出；CPU、内存（含交换）、磁盘、网络速率、负载、连接数（TCP/UDP）、进程数图表；图表悬停显示十字准线与精确数值，点多时按像素合并更清楚，手机单列
- 服务端历史记录新增交换分区占用、TCP/UDP 连接数、进程数（Agent 原本就上报，无需升级 Agent），新增 `4h` 范围；公开状态带内核版本
- 修复：1 天范围的历史查询误用 15 分钟精度数据，图表只剩零星的点

## v0.1.7 - 2026-12-28

- 修复：升级后浏览器或 CDN（如 Cloudflare）缓存了旧的 CSS/JS，与新页面不匹配，页面只显示一个大图标。页面引用的 CSS/JS 现在带版本号（`/app.css?v=0.1.7`），HTML 与未带版本号的静态文件一律 `no-cache`，Service Worker 也绕过 HTTP 缓存取最新文件

## v0.1.6 - 2026-12-28

- 首页改版（布局参考 komari 的 mochi 主题，代码自写、无框架无构建）：
  - 顶部总览：当前时间、当前在线（x/y + 进度条）、点亮地区（国家数 + 小国旗）、资产概览（CPU 核数/内存/磁盘合计）、流量概览（总 ↑/↓）、全站网络速率折线
  - 搜索框（节点名称、地区中文名/代码、系统、标签）+ 网格/表格视图下拉；有分组时始终显示「分组」标签（所有 + 各分组），下方显示「共 N 个服务器，M 个在线」
  - 网格视图：国旗 + 粗体名称 + 在线标签；OS 图标、CPU/内存/磁盘百分比与细进度条（含已用/总量）、总流量（设了配额时显示百分比与「已用/配额」）、网络速率、运行时间、三网延迟小卡；底部价格/剩余天数/自定义标签与公开备注；1800px 以上一行 5 张，手机一列
  - 表格视图：名称下显示运行时间，操作系统列改为图标（悬停看全名），状态标签，CPU/内存/磁盘进度条，价格标签（含流量配额百分比），三网延迟，上传速度/下载速度/总上传/总下载分列；窄屏逐级隐藏次要列，390px 手机不横向滚动
- 国旗改为内置 SVG 图片（Twemoji 精简版，约 100KB），Windows 桌面也能正常显示
- 国旗自动识别默认开启：设置被重置或手工重建 data.json 后也会自动识别（旧的 `geo_lookup:false` 不再生效，如需关闭请在后台设置里重新关闭）；支持只有 IPv6 的节点；识别失败每 2 分钟重试，依次尝试 ip-api.com / country.is / ipinfo.io；后台手动填写的国家代码仍然优先
- 操作系统显示改为图标 + 简称（Debian、Ubuntu、CentOS、Rocky、Alma、Alpine、Arch、Fedora、Armbian、OpenWrt、Windows、macOS 等，其余显示 Linux 企鹅），全名在悬停提示里
- 节点新增「首页标签」（分号分隔，末尾 `<red>` 等可设颜色）、「公开备注」和「私有备注」（仅后台可见）；价格与剩余天数自动生成标签；公开接口不包含私有备注与 IP（新增测试）

## v0.1.5 - 2026-12-28

- 修复：主机断电/非正常重启后 data.json 可能变成空文件，导致服务端反复启动失败（502）。现在所有落盘（data.json、history.gob、Agent 令牌）都先 fsync 再原子替换并同步目录
- data.json 每次保存保留上一版 data.json.bak；启动时若文件为空或损坏会自动从备份恢复；连备份也没有时把坏文件移到 data.json.corrupt-* 并以默认配置启动，不再崩溃循环

## v0.1.4 - 2026-12-27

- 后台重新设计，手机（约 390px 宽，浅色/深色）和桌面都好用，布局思路参考 komari：
  - 导航：桌面左侧侧边栏（底部显示版本），手机改为单行可左右滑动的标签栏，不再折成两行
  - 节点：手机端每台一张卡片（在线圆点、国旗+名称、分组、系统/架构、版本、最后在线、标记、IP 折叠后点按复制），编辑/安装命令/静音/删除按钮常显；桌面表格操作列固定在右侧，常见宽度不需横向滚动；新增一键静音/取消静音
  - 分组、三网目标、服务监控、延迟任务、告警、设置：表单按分区放进卡片，三网目标在手机端每条线路一张小卡；告警记录改为列表
  - 对话框：手机端从底部全宽弹出，底部按钮固定，输入框 16px 防止 iOS 自动放大
- 修复：后台节点表格里在线状态圆点不显示
- 修复：首页卡片视图和节点详情页，节点名很长时会把手机页面撑宽

## v0.1.3 - 2026-12-27

- 条形视图改为自适应：不再需要左右滑动，窄屏自动隐藏系统/在线时长/负载/流量/到期/小曲线等次要列，CPU/内存/硬盘改为带百分比的小进度条（参考 ServerStatus-Rust）
- 修复：条形视图滑到右侧后每 2 秒刷新会跳回最左侧；现在内容未变化时不重绘，并保留滚动位置

## v0.1.2 - 2026-12-27

- 修复：TCP 测速超时改为 1 秒（与 ServerStatus 一致）。超过 1 秒说明首个 SYN 丢失后重传，计为丢包，不再把约 1 秒/2 秒的重传耗时算进平均延迟

## v0.1.1 - 2026-12-27

- 修复：TCP 测速包含了 DNS 解析时间，导致平均延迟偏高；现在解析结果缓存 5 分钟，只测建连耗时
- 修复：Agent 首次连接时公网 IP 尚未检测完，IPv4/IPv6 标记和国旗可能不准；现在先检测再连接，IP 变化时实时上报（新增 `info` 消息）
- 服务端用连接来源地址补全 Agent 未检测到的地址族
- 安装脚本下载时不再刷进度条
- 图表坐标轴、孤立数据点显示优化；告警类型中文显示

## v0.1.0 - 2026-12-27

首个版本。

- 单二进制 `liteprobe server` / `liteprobe agent`，CGO_ENABLED=0，linux amd64/arm64
- 服务端：go:embed 内嵌前端、单 JSON 文件存储、WebSocket `/ws/agent`（可走 Cloudflare Tunnel）
- 首页：节点状态、资源、网速、本月流量、负载、到期天数；三网（电信/联通/移动）延迟 + 丢包 + 迷你走势图；分组筛选；卡片/表格视图；深色主题；PWA
- 三网目标后台统一配置、实时下发、单节点覆盖；默认 TCP 建连测时，ICMP 可选
- 历史：24h@1min + 30d@15min 环形缓冲，节点详情页 canvas 图表
- 服务端 `--listen` 支持逗号分隔多个监听地址（如本机 + Docker 网桥，供容器里的 cloudflared 访问）
- 告警：Telegram + Webhook；离线、CPU/内存/硬盘、三网丢包/延迟、流量、续费、服务故障、SSL 到期；静音、冷却、测试发送
- 月流量：重置日、配额、计量方式，服务端持久化，处理计数器归零
- 服务监控：HTTP(S)/TCP，服务端或 Agent 执行，SSL 证书到期
- 自动注册（分组注册 token）、国家识别、IPv4/IPv6 检测
- Agent 自更新（SHA-256 校验）、cgroup 感知、宿主 /proc 挂载、Docker 镜像与 compose
- 节点互 ping / 自定义延迟任务、按需路由追踪（仅管理员）
- 公开只读 JSON API（可选 token）
- 一键安装脚本：server / agent / upgrade-server / uninstall
