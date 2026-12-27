'use strict';
let D = null, tab = location.hash.slice(1) || 'nodes';
$('#themeBtn').onclick = toggleTheme;

function toast(msg) {
  const t = document.createElement('div'); t.className = 'toast'; t.textContent = msg;
  document.body.appendChild(t); setTimeout(() => t.remove(), 2200);
}
async function act(path, body, msg = '已保存') {
  try { await api(path, body); toast(msg); await load(); return true; } catch (e) { toast('失败：' + e.message); return false; }
}
function copy(text) {
  (navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject()).then(() => toast('已复制'), () => {
    const ta = document.createElement('textarea'); ta.value = text; document.body.appendChild(ta); ta.select(); document.execCommand('copy'); ta.remove(); toast('已复制');
  });
}

// ---- generic form helpers ----
// field: [key, label, type, options]; type: text|number|password|date|check|select|textarea|checks
function fieldHTML([k, label, type = 'text', opts], v) {
  if (type === 'check') return `<label class="chk"><input type="checkbox" name="${k}" ${v ? 'checked' : ''}>${label}</label>`;
  if (type === 'select') return `<div><label>${label}</label><select name="${k}">${opts.map(([ov, ol]) => `<option value="${esc(ov)}" ${String(v) === String(ov) ? 'selected' : ''}>${esc(ol)}</option>`).join('')}</select></div>`;
  if (type === 'checks') return `<div style="grid-column:1/-1"><label>${label}</label><div class="row">${opts.map(([ov, ol]) => `<label class="chk"><input type="checkbox" name="${k}" value="${esc(ov)}" ${(v || []).includes(ov) ? 'checked' : ''}>${esc(ol)}</label>`).join('')}</div></div>`;
  if (type === 'textarea') return `<div style="grid-column:1/-1"><label>${label}</label><textarea name="${k}" rows="3">${esc(v ?? '')}</textarea></div>`;
  return `<div><label>${label}</label><input name="${k}" type="${type}" value="${esc(v ?? '')}" ${type === 'number' ? 'step="any"' : ''} ${opts && opts.ph ? `placeholder="${esc(opts.ph)}"` : ''}></div>`;
}
function formHTML(fields, obj) { return `<div class="form">${fields.map(f => fieldHTML(f, obj[f[0]])).join('')}</div>`; }
function readForm(root, fields, base = {}) {
  const o = { ...base };
  for (const [k, , type = 'text'] of fields) {
    if (type === 'checks') { o[k] = $$(`[name="${k}"]:checked`, root).map(e => e.value); continue; }
    const el = $(`[name="${k}"]`, root); if (!el) continue;
    o[k] = type === 'check' ? el.checked : type === 'number' ? (el.value === '' ? 0 : +el.value) : el.value.trim();
  }
  return o;
}
function dialog(title, html, onOk, okText = '保存') {
  $('#dlgTitle').textContent = title; $('#dlgBody').innerHTML = html; $('#dlgOk').textContent = okText;
  const d = $('#dlg');
  d.onclose = async () => { if (d.returnValue === 'ok') await onOk($('#dlgBody')); };
  d.returnValue = ''; d.showModal();
}

// ---- auth ----
$('#loginForm').onsubmit = async e => {
  e.preventDefault();
  try { await api('/api/login', { password: $('#pw').value }); $('#pw').value = ''; await load(); }
  catch (err) { $('#loginErr').textContent = err.message; }
};
$('#logoutBtn').onclick = async () => { await api('/api/logout', {}); location.reload(); };

const TABS = [['nodes', '节点'], ['groups', '分组'], ['nets', '三网目标'], ['services', '服务监控'], ['pings', '延迟任务'], ['alerts', '告警'], ['settings', '设置']];
async function load() {
  try { D = await api('/api/admin/data'); } catch (e) {
    $('#login').hidden = false; $('#app').hidden = true; $('#logoutBtn').hidden = true; return;
  }
  $('#login').hidden = true; $('#app').hidden = false; $('#logoutBtn').hidden = false;
  $('#tabs').innerHTML = TABS.map(([k, v]) => `<span class="tab ${k === tab ? 'on' : ''}" data-t="${k}">${v}</span>`).join('') + `<span class="spacer"></span><span class="summary">v${esc(D.version)}</span>`;
  $$('#tabs .tab').forEach(t => t.onclick = () => { tab = t.dataset.t; location.hash = tab; load(); });
  ({ nodes, groups, nets, services, pings, alerts, settings })[tab]();
}
const groupName = id => (D.groups.find(g => g.id === id) || {}).name || '-';
const nodeName = id => (D.nodes.find(n => n.id === id) || {}).name || id;
const installCmd = tok => `curl -fsSL ${D.base_url}/install.sh | bash -s -- agent --server ${D.base_url} --token ${tok}`;

// ---- nodes ----
function nodes() {
  $('#pane').innerHTML = `<div class="row" style="margin-bottom:10px"><button class="btn primary" id="addNode">+ 添加节点</button>
    <span class="muted">批量安装可用「分组」里的注册命令，Agent 会自动注册（以主机名命名）。</span></div>
  <div class="tablewrap"><table><thead><tr><th>状态</th><th>名称</th><th>分组</th><th>IP</th><th>系统</th><th>版本</th><th>到期</th><th>标记</th><th>操作</th></tr></thead><tbody>
  ${(D.nodes || []).map(n => `<tr><td><span class="dot ${D.online[n.id] ? 'on' : ''}"></span></td>
    <td>${flag(n.country || n.info.country)} ${esc(n.name)}</td><td>${esc(groupName(n.group_id))}</td>
    <td><code>${esc(n.info.ipv4 || '')}</code>${n.info.ipv6 ? '<br><code>' + esc(n.info.ipv6) + '</code>' : ''}</td>
    <td>${esc(n.info.os || '-')}</td><td>${esc(n.info.version || '-')}</td><td>${esc(n.expire || '-')}</td>
    <td>${n.hidden ? '<span class="tag">隐藏</span>' : ''}${n.mute ? '<span class="tag">静音</span>' : ''}${n.nets_override && n.nets_override.length ? '<span class="tag">自定义三网</span>' : ''}</td>
    <td><button class="btn sm" data-cmd="${n.id}">安装命令</button> <button class="btn sm" data-edit="${n.id}">编辑</button> <button class="btn sm danger" data-del="${n.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="9" class="muted">暂无节点</td></tr>'}
  </tbody></table></div>`;
  $('#addNode').onclick = () => editNode({ group_id: D.groups[0].id, reset_day: 1, mode: 'sum', currency: 'CNY' });
  $$('[data-edit]').forEach(b => b.onclick = () => editNode(D.nodes.find(n => n.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm('确定删除节点「' + nodeName(b.dataset.del) + '」？历史数据也会删除。') && act('/api/admin/node/delete', { id: b.dataset.del }, '已删除'));
  $$('[data-cmd]').forEach(b => b.onclick = () => showCmd(D.nodes.find(n => n.id === b.dataset.cmd)));
}

function showCmd(n) {
  const cmd = installCmd(n.token);
  dialog('安装 Agent：' + n.name, `<p class="muted">在目标服务器上以 root 执行：</p><pre id="cmdText">${esc(cmd)}</pre>
    <p class="muted">卸载：<code>curl -fsSL ${esc(D.base_url)}/install.sh | bash -s -- uninstall-agent</code></p>
    <p class="muted">Docker：<code>docker run -d --name liteprobe-agent --restart=always --net=host --pid=host -v /proc:/host/proc:ro -v /:/host/root:ro -e LP_SERVER=${esc(D.base_url)} -e LP_TOKEN=${esc(n.token)} -e LP_PROC=/host/proc -e LP_ROOT=/host/root ghcr.io/wdjiangdev/liteprobe agent</code></p>`,
    () => copy(cmd), '复制命令');
}

const NODE_FIELDS = () => [
  ['name', '名称'], ['group_id', '分组', 'select', D.groups.map(g => [g.id, g.name])], ['sort', '排序（小在前）', 'number'],
  ['country', '国家代码覆盖（如 HK，留空自动）'],
  ['expire', '到期日', 'date'], ['price', '价格', 'number'], ['currency', '币种', 'select', [['CNY', 'CNY ¥'], ['USD', 'USD $'], ['EUR', 'EUR €'], ['HKD', 'HKD'], ['JPY', 'JPY'], ['GBP', 'GBP']]],
  ['cycle', '周期', 'select', [['', '-'], ['月', '月付'], ['季', '季付'], ['半年', '半年付'], ['年', '年付'], ['两年', '两年付'], ['三年', '三年付'], ['永久', '永久']]],
  ['labels', '配置标签（如 2C2G 40G）'],
  ['reset_day', '流量重置日（1-31）', 'number'], ['quota_gb', '月流量配额 GB（0=不限）', 'number'],
  ['mode', '流量计量', 'select', [['sum', '入+出'], ['max', '取大'], ['out', '仅出站'], ['in', '仅入站']]],
  ['hidden', '隐藏（仅登录可见）', 'check'], ['mute', '告警静音', 'check'], ['no_update', '禁止自动更新', 'check'],
];
function netRows(list) {
  return `<table><thead><tr><th>线路</th><th>名称</th><th>主机</th><th>端口</th><th>方式</th><th>间隔(秒)</th></tr></thead><tbody>
  ${list.map((t, i) => `<tr data-i="${i}"><td>${esc(t.key)}<input type="hidden" name="key" value="${esc(t.key)}"></td><td><input name="name" value="${esc(t.name)}"></td><td><input name="host" value="${esc(t.host)}"></td>
    <td><input name="port" type="number" value="${t.port}" style="width:80px"></td><td><select name="method"><option value="tcp" ${t.method !== 'icmp' ? 'selected' : ''}>TCP</option><option value="icmp" ${t.method === 'icmp' ? 'selected' : ''}>ICMP</option></select></td>
    <td><input name="interval" type="number" value="${t.interval}" style="width:70px"></td></tr>`).join('')}</tbody></table>`;
}
function readNets(root) {
  return $$('tbody tr', root).map(tr => ({ key: $('[name=key]', tr).value, name: $('[name=name]', tr).value.trim(), host: $('[name=host]', tr).value.trim(), port: +$('[name=port]', tr).value, method: $('[name=method]', tr).value, interval: +$('[name=interval]', tr).value }));
}
function editNode(n) {
  const ov = n.nets_override && n.nets_override.length;
  const nets = ov ? n.nets_override : D.settings.nets;
  dialog(n.id ? '编辑节点' : '添加节点', formHTML(NODE_FIELDS(), n) +
    `<label class="chk"><input type="checkbox" id="ovChk" ${ov ? 'checked' : ''}>为此节点单独设置三网目标</label><div id="ovBox" ${ov ? '' : 'hidden'}>${netRows(nets)}</div>` +
    (n.id ? `<label class="chk"><input type="checkbox" id="resetTraffic">清零本月流量（当前 ↓${fmtBytes(n.traffic.in, 2)} ↑${fmtBytes(n.traffic.out, 2)}）</label>` : ''),
    async root => {
      const o = readForm(root, NODE_FIELDS(), { id: n.id });
      o.nets_override = $('#ovChk', root).checked ? readNets($('#ovBox', root)) : [];
      if ($('#resetTraffic', root) && $('#resetTraffic', root).checked) o.traffic = { period_start: -1 };
      await act('/api/admin/node', o);
    });
  $('#ovChk').onchange = e => $('#ovBox').hidden = !e.target.checked;
}

// ---- groups ----
function groups() {
  $('#pane').innerHTML = `<div class="row" style="margin-bottom:10px"><button class="btn primary" id="addGroup">+ 添加分组</button></div>
  ${D.groups.map(g => `<div class="card" style="margin-bottom:10px"><div class="row"><b>${esc(g.name)}</b><span class="muted">排序 ${g.sort} · ${D.nodes.filter(n => n.group_id === g.id).length} 个节点</span><span class="spacer"></span>
    <button class="btn sm" data-edit="${g.id}">编辑</button><button class="btn sm" data-reset="${g.id}">重置注册 token</button><button class="btn sm danger" data-del="${g.id}">删除</button></div>
    <label>批量安装（自动注册到此分组，节点名取主机名）</label><pre>${esc(installCmd(g.reg_token))}</pre><button class="btn sm" data-copy="${esc(installCmd(g.reg_token))}">复制</button></div>`).join('')}`;
  const F = [['name', '名称'], ['sort', '排序', 'number']];
  $('#addGroup').onclick = () => dialog('添加分组', formHTML(F, {}), r => act('/api/admin/group', readForm(r, F)));
  $$('[data-edit]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.edit); dialog('编辑分组', formHTML(F, g), r => act('/api/admin/group', readForm(r, F, { id: g.id }))); });
  $$('[data-reset]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.reset); confirm('重置后旧的注册命令失效（已注册节点不受影响），继续？') && act('/api/admin/group', { ...g, reg_token: 'reset' }); });
  $$('[data-del]').forEach(b => b.onclick = () => confirm('删除分组？其中节点会移到第一个分组。') && act('/api/admin/group/delete', { id: b.dataset.del }, '已删除'));
  $$('[data-copy]').forEach(b => b.onclick = () => copy(b.dataset.copy));
}

// ---- nets ----
function nets() {
  $('#pane').innerHTML = `<div class="card"><p class="muted" style="margin-top:0">全局三网测速目标。保存后实时下发到所有 Agent，无需重启；节点可在「编辑」里单独覆盖。默认 TCP 建连测时，ICMP 需要 root 或 ping_group_range 权限（无权限时自动回退 TCP）。</p>
    <div class="tablewrap" id="netBox">${netRows(D.settings.nets)}</div>
    <div class="row" style="margin-top:10px"><button class="btn primary" id="saveNets">保存并下发</button><button class="btn" id="defNets">恢复默认</button></div></div>`;
  $('#saveNets').onclick = () => act('/api/admin/settings', { nets: readNets($('#netBox')) }, '已保存并下发');
  $('#defNets').onclick = () => { $('#netBox').innerHTML = netRows(DEFAULT_NETS); };
}
const DEFAULT_NETS = [
  { key: 'ct', name: '电信', host: 'gd-ct-v4.ip.zstaticcdn.com', port: 80, method: 'tcp', interval: 3 },
  { key: 'cu', name: '联通', host: 'gd-cu-v4.ip.zstaticcdn.com', port: 80, method: 'tcp', interval: 3 },
  { key: 'cm', name: '移动', host: 'gd-cm-v4.ip.zstaticcdn.com', port: 80, method: 'tcp', interval: 3 }];

// ---- services ----
const runnerOpts = () => [['server', '服务端'], ...D.nodes.map(n => [n.id, n.name])];
const SVC_FIELDS = () => [['name', '名称'], ['type', '类型', 'select', [['http', 'HTTP(S)'], ['tcp', 'TCP']]],
  ['target', '目标（https://example.com 或 host:port，TCP 加 tls:// 前缀检查证书）'], ['interval', '间隔(秒)', 'number'], ['timeout', '超时(秒)', 'number'],
  ['keyword', '页面关键字（可选）'], ['insecure', '忽略证书错误', 'check'], ['public', '首页公开显示', 'check'], ['runners', '检测点', 'checks', runnerOpts()]];
function services() {
  const st = {}; (D.events || []);
  $('#pane').innerHTML = `<div class="row" style="margin-bottom:10px"><button class="btn primary" id="addSvc">+ 添加监控</button><span class="muted">HTTPS 和 tls:// 目标会自动检查证书到期。</span></div>
  <div class="tablewrap"><table><thead><tr><th>名称</th><th>类型</th><th>目标</th><th>间隔</th><th>检测点</th><th>公开</th><th>操作</th></tr></thead><tbody>
  ${(D.services || []).map(s => `<tr><td>${esc(s.name)}</td><td>${s.type.toUpperCase()}</td><td><code>${esc(s.target)}</code></td><td>${s.interval}s</td>
    <td>${s.runners.map(r => esc(r === 'server' ? '服务端' : nodeName(r))).join('、')}</td><td>${s.public ? '是' : '否'}</td>
    <td><button class="btn sm" data-edit="${s.id}">编辑</button> <button class="btn sm danger" data-del="${s.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="7" class="muted">暂无</td></tr>'}
  </tbody></table></div><p class="muted">状态与延迟见首页「服务监控」。</p>`;
  const ed = s => dialog(s.id ? '编辑监控' : '添加监控', formHTML(SVC_FIELDS(), s), r => act('/api/admin/service', readForm(r, SVC_FIELDS(), { id: s.id })));
  $('#addSvc').onclick = () => ed({ type: 'http', interval: 60, timeout: 10, runners: ['server'], public: true });
  $$('[data-edit]').forEach(b => b.onclick = () => ed(D.services.find(s => s.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm('删除该监控？') && act('/api/admin/service/delete', { id: b.dataset.del }, '已删除'));
}

// ---- ping tasks ----
const PING_FIELDS = () => [['name', '名称'], ['target_node', '目标节点（选节点则用其公网 IP）', 'select', [['', '— 自定义主机 —'], ...D.nodes.map(n => [n.id, n.name])]],
  ['host', '自定义主机（域名或 IP）'], ['port', 'TCP 端口', 'number'], ['method', '方式', 'select', [['tcp', 'TCP'], ['icmp', 'ICMP']]],
  ['interval', '间隔(秒)', 'number'], ['public', '公开显示', 'check'], ['sources', '执行节点', 'checks', D.nodes.map(n => [n.id, n.name])]];
function pings() {
  $('#pane').innerHTML = `<div class="row" style="margin-bottom:10px"><button class="btn primary" id="addPing">+ 添加延迟任务</button><span class="muted">节点互 ping 或测自定义目标；图表在执行节点的详情页。</span></div>
  <div class="tablewrap"><table><thead><tr><th>名称</th><th>目标</th><th>方式</th><th>执行节点</th><th>操作</th></tr></thead><tbody>
  ${(D.ping_tasks || []).map(p => `<tr><td>${esc(p.name)}</td><td>${p.target_node ? '节点 ' + esc(nodeName(p.target_node)) : '<code>' + esc(p.host) + '</code>'}</td>
    <td>${p.method.toUpperCase()}${p.method === 'tcp' ? ':' + p.port : ''} / ${p.interval}s</td><td>${p.sources.map(s => `<a href="/node?id=${s}">${esc(nodeName(s))}</a>`).join('、')}</td>
    <td><button class="btn sm" data-edit="${p.id}">编辑</button> <button class="btn sm danger" data-del="${p.id}">删除</button></td></tr>`).join('') || '<tr><td colspan="5" class="muted">暂无</td></tr>'}
  </tbody></table></div>`;
  const ed = p => dialog(p.id ? '编辑任务' : '添加任务', formHTML(PING_FIELDS(), p), r => act('/api/admin/pingtask', readForm(r, PING_FIELDS(), { id: p.id })));
  $('#addPing').onclick = () => ed({ method: 'tcp', port: 22, interval: 30, sources: [] });
  $$('[data-edit]').forEach(b => b.onclick = () => ed(D.ping_tasks.find(p => p.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm('删除该任务？') && act('/api/admin/pingtask/delete', { id: b.dataset.del }, '已删除'));
}

// ---- alerts ----
const ALERT_FIELDS = [['enabled', '启用告警', 'check'], ['telegram_token', 'Telegram Bot Token', 'password'], ['telegram_chat', 'Telegram Chat ID'],
  ['webhook_url', 'Webhook URL（POST JSON）'], ['offline_sec', '离线判定（秒）', 'number'],
  ['cpu', 'CPU 阈值 %（0 关闭）', 'number'], ['mem', '内存阈值 %', 'number'], ['disk', '硬盘阈值 %', 'number'], ['res_minutes', '资源持续（分钟）', 'number'],
  ['loss', '三网丢包阈值 %', 'number'], ['latency', '三网延迟阈值 ms', 'number'], ['net_minutes', '线路持续（分钟）', 'number'],
  ['traffic_pct', '流量达配额 %', 'number'], ['renew_days', '到期前提醒（天）', 'number'], ['ssl_days', 'SSL 到期前提醒（天）', 'number'],
  ['cooldown_min', '持续告警重复间隔（分钟，0=不重复）', 'number']];
const KINDS = { offline: '离线', cpu: 'CPU', mem: '内存', disk: '硬盘', net: '线路', traffic: '流量', renew: '续费', service: '服务', ssl: '证书', test: '测试' };
function alerts() {
  $('#pane').innerHTML = `<div class="card"><div id="alertForm">${formHTML(ALERT_FIELDS, D.settings.alert)}</div>
    <div class="row" style="margin-top:10px"><button class="btn primary" id="saveAlert">保存</button><button class="btn" id="testAlert">发送测试通知</button>
    <span class="muted">单节点静音在节点「编辑」里设置。</span></div></div>
    <div class="section"><h2>最近告警</h2><div class="tablewrap"><table><thead><tr><th>时间</th><th>类型</th><th>状态</th><th>内容</th></tr></thead><tbody>
    ${(D.events || []).slice().reverse().map(e => `<tr><td>${new Date(e.time * 1000).toLocaleString('zh-CN', { hour12: false })}</td><td>${esc(KINDS[e.kind] || e.kind)}</td><td>${esc(e.title)}</td><td style="white-space:normal">${esc(e.message)}</td></tr>`).join('') || '<tr><td colspan="4" class="muted">暂无</td></tr>'}
    </tbody></table></div></div>`;
  $('#saveAlert').onclick = () => act('/api/admin/settings', { alert: readForm($('#alertForm'), ALERT_FIELDS, D.settings.alert) });
  $('#testAlert').onclick = async () => {
    await api('/api/admin/settings', { alert: readForm($('#alertForm'), ALERT_FIELDS, D.settings.alert) }).catch(() => { });
    act('/api/admin/alert/test', {}, '测试通知已发送');
  };
}

// ---- settings ----
const SET_FIELDS = [['site_title', '站点标题'], ['base_url', '公开访问地址（用于安装命令，留空自动识别）', 'text', { ph: 'https://probe.example.com' }],
  ['timezone', '时区（流量重置/到期计算）'], ['report_interval', 'Agent 上报间隔（秒）', 'number'],
  ['api_token', '公开 API Token（留空则 /api/v1 无需 token）'], ['auto_update', 'Agent 自动更新', 'check'], ['geo_lookup', '自动识别国家（调用 ip-api.com / ipinfo.io）', 'check']];
function settings() {
  $('#pane').innerHTML = `<div class="card"><div id="setForm">${formHTML(SET_FIELDS, D.settings)}</div>
    <div class="row" style="margin-top:10px"><button class="btn primary" id="saveSet">保存</button></div></div>
    <div class="card section"><h2 style="margin-top:0">修改密码</h2><div class="form" id="pwForm">
      <div><label>原密码</label><input type="password" name="old" autocomplete="current-password"></div><div><label>新密码（≥8 位）</label><input type="password" name="new" autocomplete="new-password"></div></div>
      <div class="row" style="margin-top:10px"><button class="btn primary" id="savePw">修改</button></div></div>
    <div class="card section"><h2 style="margin-top:0">公开 API</h2><p class="muted">只读 JSON：<code>/api/v1/nodes</code>、<code>/api/v1/nodes/{id}</code>、<code>/api/v1/nodes/{id}/history?range=24h|7d|30d</code>、<code>/api/v1/services</code>。设置了 Token 时需带 <code>?token=</code> 或 <code>Authorization: Bearer</code>。不包含 IP 与隐藏节点。</p></div>`;
  $('#saveSet').onclick = () => act('/api/admin/settings', readForm($('#setForm'), SET_FIELDS));
  $('#savePw').onclick = () => act('/api/admin/password', { old: $('[name=old]').value, new: $('[name=new]').value }, '密码已修改，请重新登录').then(ok => ok && location.reload());
}

load();
setInterval(() => { if (tab === 'nodes' && !$('#dlg').open) load(); }, 10000);
