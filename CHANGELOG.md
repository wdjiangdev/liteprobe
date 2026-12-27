# 更新日志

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
- 告警：Telegram + Webhook；离线、CPU/内存/硬盘、三网丢包/延迟、流量、续费、服务故障、SSL 到期；静音、冷却、测试发送
- 月流量：重置日、配额、计量方式，服务端持久化，处理计数器归零
- 服务监控：HTTP(S)/TCP，服务端或 Agent 执行，SSL 证书到期
- 自动注册（分组注册 token）、国家识别、IPv4/IPv6 检测
- Agent 自更新（SHA-256 校验）、cgroup 感知、宿主 /proc 挂载、Docker 镜像与 compose
- 节点互 ping / 自定义延迟任务、按需路由追踪（仅管理员）
- 公开只读 JSON API（可选 token）
- 一键安装脚本：server / agent / upgrade-server / uninstall
