# LiteProbe 待办清单

完成一项就在同一个提交里勾掉。

## MVP
- [x] 通信协议（WebSocket `/ws/agent`，JSON 信封）
- [x] 探测基础：TCP 建连测时 / ICMP（无权限回退 TCP）/ 丢包滑动窗口（100 次）
- [x] 单二进制 `server` / `agent` 子命令，CGO_ENABLED=0，linux amd64 + arm64
- [x] 服务端：go:embed 内嵌前端（纯 HTML/CSS/原生 JS）、单 JSON 文件存储、默认 127.0.0.1:8090
- [x] 首页（公开只读）：在线状态、国旗/名称、系统、在线时长、CPU、内存、硬盘、网速、总流量、负载
- [x] 首页三网延迟列（电信/联通/移动）：ms + 丢包率、颜色分级、迷你走势图；2 秒刷新；手机适配
- [x] 后台 `/admin`：密码登录（哈希存储）、会话 Cookie
- [x] 后台节点管理：增删改名、每节点 token、一键安装命令复制
- [x] 后台三网目标：全局 CT/CU/CM（host:port、tcp/icmp、间隔）+ 单节点覆盖，实时下发无需重启 Agent
- [x] Agent：/proc 采集、1–2 秒上报、断线指数退避重连、三网 TCP ping
- [x] 安装脚本 install.sh：server / agent / uninstall，systemd；Agent 可从服务端自身下载二进制
- [x] 单元测试 + 本地端到端（1 服务端 + 2 Agent、改目标后生效）
- [x] README（中文）、CHANGELOG、MIT 许可与致谢
- [x] GitHub Release v0.1.0（附二进制，CI 自动构建 + ghcr.io 镜像）

## 二期
- [x] 1. 告警：Telegram + Webhook；离线/上线、CPU/内存/硬盘超阈值 N 分钟、三网丢包/延迟超阈值、月流量将满、续费将到期、服务监控故障、SSL 将过期；单节点静音、冷却去重、测试发送
  - [x] 规则引擎 + 单元测试、Telegram/Webhook 发送、后台配置与测试按钮
  - [x] Webhook 实测（测试通知、离线、CPU、线路告警均送达）
  - [ ] Telegram 实测（需用户提供 Bot Token / Chat ID）
- [x] 2. 月流量：每节点重置日、配额(GB)、计量方式（入/出/取大/合计）；服务端持久化，处理计数器归零
- [x] 3. 到期与价格：续费日、价格+币种+周期、配置标签；首页显示剩余天数，到期提醒
- [x] 4. 历史图表：24 小时 1 分钟粒度 + 30 天 15 分钟粒度（三网延迟/丢包/CPU/内存/网速/流量）；节点详情页手写 canvas 图表；自动清理
  - [x] 历史存储环形缓冲与降采样（含测试）
  - [x] 节点详情页 canvas 图表（1h/6h/24h/7d/30d）
- [x] 5. 服务监控：HTTP(S)/TCP，服务端或指定 Agent 执行，状态/延迟历史，SSL 证书到期检查
- [x] 6. 分组与隐藏：节点分组、首页分组标签筛选；单节点隐藏（登录后可见）；公开页不暴露 IP
- [x] 7. 自动注册：分组注册 token，一条命令批量安装、主机名自动命名；自动识别国家旗帜与 IPv4/IPv6
- [x] 8. Agent 自更新（服务端提供新版本，校验后替换自身，可开关）；Docker 镜像/compose；容器/LXC 内准确采集（cgroup 感知、可挂载宿主 /proc）
  - [x] 自更新（SHA-256 校验、原子替换、全局/单节点开关）
  - [x] cgroup v1/v2 感知、--proc/--root 宿主挂载
  - [x] Dockerfile / docker-compose

## 三期
- [x] 9. 节点互 ping / 自定义目标延迟任务（后台定义、图表）；按需路由追踪（内置 ICMP traceroute，回落系统 traceroute），仅管理员，不执行任意命令
- [x] 10. 公开只读 JSON API（文档、可选 token）、深色主题（跟随系统 + 切换）、PWA（manifest + service worker）
  - [x] /api/v1 只读接口 + 可选 token、深色主题、PWA
  - [x] API 文档

## 体验优化
- [x] 后台手机适配（参考 komari 后台布局）：桌面侧边栏 / 手机单行可滑动标签栏；节点、服务、延迟任务手机端卡片化（操作按钮常显、IP 折叠点按复制），桌面表格操作列固定不需横向滚动；各页表单分区卡片；对话框手机端底部全宽弹出；修复状态圆点在表格里不显示
- [x] 首页卡片视图/详情页长节点名撑破手机屏幕

## 明确不做
- 网页终端
- 远程执行命令
- 文件管理
- 插件/主题市场
- 多数据库后端
- OAuth 登录
