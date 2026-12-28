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
  if (type === 'check') return `<label class="chk"><input type="checkbox" name="${k}" ${v ? 'checked' : ''}><span>${label}</span></label>`;
  if (type === 'select') return `<div class="fld"><label>${label}</label><select name="${k}">${opts.map(([ov, ol]) => `<option value="${esc(ov)}" ${String(v) === String(ov) ? 'selected' : ''}>${esc(ol)}</option>`).join('')}</select></div>`;
  if (type === 'checks') return `<div class="fld wide"><label>${label}</label><div class="chks">${opts.map(([ov, ol]) => `<label class="chk"><input type="checkbox" name="${k}" value="${esc(ov)}" ${(v || []).includes(ov) ? 'checked' : ''}><span>${esc(ol)}</span></label>`).join('') || '<span class="muted">暂无可选项</span>'}</div></div>`;
  if (type === 'textarea') return `<div class="fld wide"><label>${label}</label><textarea name="${k}" rows="3">${esc(v ?? '')}</textarea></div>`;
  return `<div class="fld${type === 'number' || type === 'date' ? ' half' : ''}${opts && opts.wide ? ' wide' : ''}"><label>${label}</label><input name="${k}" type="${type}" value="${esc(v ?? '')}" ${type === 'number' ? 'step="any" inputmode="decimal"' : ''} ${opts && opts.ph ? `placeholder="${esc(opts.ph)}"` : ''} ${type === 'password' ? 'autocomplete="off"' : ''}></div>`;
}
function formHTML(fields, obj) {
  const checks = fields.filter(f => f[2] === 'check'), rest = fields.filter(f => f[2] !== 'check');
  return `<div class="form">${rest.map(f => fieldHTML(f, obj[f[0]])).join('')}</div>` +
    (checks.length ? `<div class="chks">${checks.map(f => fieldHTML(f, obj[f[0]])).join('')}</div>` : '');
}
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
  d.returnValue = ''; d.showModal(); $('#dlgBody').scrollTop = 0;
}
// page header: title, description, primary action
const pageHead = (title, desc, btn) => `<div class="phead"><div><h2>${title}</h2>${desc ? `<p class="muted">${desc}</p>` : ''}</div>${btn ? `<button class="btn primary" id="${btn[0]}">${btn[1]}</button>` : ''}</div>`;
// settings-style card with a section title
const sect = (title, desc, body, foot = '') => `<section class="card sect"><div class="sect-h"><h3>${title}</h3>${desc ? `<p class="muted">${desc}</p>` : ''}</div>${body}${foot ? `<div class="acts">${foot}</div>` : ''}</section>`;
const empty = text => `<div class="card empty muted">${text}</div>`;

// Responsive list: a table on wide screens, cards on narrow screens (both rendered, CSS picks one).
// cols: [label, row => html, className]; card: row => {title, sub, body}; acts: row => buttons html
function rlist(rows, cols, card, acts, emptyText = '暂无') {
  if (!rows.length) return empty(emptyText);
  const table = `<div class="tablewrap rl-table"><table class="atable"><thead><tr>${cols.map(c => `<th class="${c[2] || ''}">${c[0]}</th>`).join('')}<th class="c-act">操作</th></tr></thead><tbody>
    ${rows.map(r => `<tr>${cols.map(c => `<td class="${c[2] || ''}">${c[1](r)}</td>`).join('')}<td class="c-act"><div class="acts">${acts(r)}</div></td></tr>`).join('')}</tbody></table></div>`;
  const cards = `<div class="rl-cards">${rows.map(r => { const c = card(r); return `<div class="card icard"><div class="icard-h">${c.title}</div>${c.sub ? `<div class="icard-sub">${c.sub}</div>` : ''}${c.body || ''}<div class="acts">${acts(r)}</div></div>`; }).join('')}</div>`;
  return table + cards;
}

// ---- auth ----
$('#loginForm').onsubmit = async e => {
  e.preventDefault();
  try { await api('/api/login', { password: $('#pw').value }); $('#pw').value = ''; await load(); }
  catch (err) { $('#loginErr').textContent = err.message; }
};
$('#logoutBtn').onclick = async () => { await api('/api/logout', {}); location.reload(); };

const TABS = [['nodes', '节点', '🖥'], ['groups', '分组', '🗂'], ['nets', '三网目标', '📶'], ['services', '服务监控', '🩺'], ['pings', '延迟任务', '⏱'], ['alerts', '告警', '🔔'], ['settings', '设置', '⚙️']];
function renderNav() {
  $('#tabs').innerHTML = TABS.map(([k, v, ic]) => `<a href="#${k}" class="nav-i ${k === tab ? 'on' : ''}" data-t="${k}"><span class="nav-ic" aria-hidden="true">${ic}</span>${v}</a>`).join('') +
    `<div class="nav-foot muted">LiteProbe v${esc(D.version)}</div>`;
  $$('#tabs .nav-i').forEach(t => t.onclick = e => {
    e.preventDefault(); if (tab === t.dataset.t) return;
    tab = t.dataset.t; history.replaceState(null, '', '#' + tab); renderNav(); render(); window.scrollTo(0, 0);
  });
  const on = $('#tabs .nav-i.on'); if (on && on.scrollIntoView) on.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}
function render() { ({ nodes, groups, nets, services, pings, alerts, settings })[tab](); }
async function load() {
  try { D = await api('/api/admin/data'); } catch (e) {
    $('#login').hidden = false; $('#app').hidden = true; $('#logoutBtn').hidden = true; return;
  }
  $('#login').hidden = true; $('#app').hidden = false; $('#logoutBtn').hidden = false;
  if (!TABS.some(t => t[0] === tab)) tab = 'nodes';
  $('#ver').textContent = 'v' + D.version;
  renderNav(); render();
}
const groupName = id => (D.groups.find(g => g.id === id) || {}).name || '-';
const nodeName = id => (D.nodes.find(n => n.id === id) || {}).name || id;
const installCmd = tok => `curl -fsSL ${D.base_url}/install.sh | bash -s -- agent --server ${D.base_url} --token ${tok}`;

// ---- nodes ----
function nodeTags(n) {
  let t = n.hidden ? '<span class="tag">隐藏</span>' : '';
  if (n.mute) t += '<span class="tag warn">静音</span>';
  if (n.no_update) t += '<span class="tag">禁止更新</span>';
  if (n.nets_override && n.nets_override.length) t += '<span class="tag">自定义三网</span>';
  if (n.tags) t += n.tags.split(/[;；,，\n]/).map(x => x.trim()).filter(Boolean).map(x => { const m = x.match(/^(.*?)\s*<([a-z]+)>$/i); return m ? tagHTML(m[1], m[2].toLowerCase()) : tagHTML(x, 'indigo'); }).join('');
  if (n.remark) t += `<span class="tag" title="${esc(n.remark)}">📝 私有备注</span>`;
  if (n.expire) {
    const d = Math.ceil((new Date(n.expire + 'T00:00:00') - Date.now()) / 864e5);
    if (!isNaN(d)) t += `<span class="tag ${d < 0 ? 'bad' : d <= 7 ? 'warn' : ''}">${d < 0 ? '已过期' : '剩 ' + d + ' 天'}</span>`;
  }
  return t;
}
const osText = n => [n.info.os, n.info.arch].filter(Boolean).join(' · ') || '-';
const seenText = n => D.online[n.id] ? '<span class="ok">在线</span>' : (n.info.last_seen ? fmtAgo(n.info.last_seen) : '从未连接');
const ipBtn = ip => ip ? `<button type="button" class="ip" data-copyip="${esc(ip)}" title="${esc(ip)}（点击复制）">${esc(ip)}</button>` : '';
const ipsHTML = n => (ipBtn(n.info.ipv4) + ipBtn(n.info.ipv6)) || '<span class="muted">-</span>';
const nodeActs = n => `<button class="btn sm" data-edit="${n.id}">编辑</button><button class="btn sm" data-cmd="${n.id}">安装命令</button>` +
  `<button class="btn sm" data-mute="${n.id}">${n.mute ? '取消静音' : '静音'}</button><button class="btn sm danger" data-del="${n.id}">删除</button>`;
const nameHTML = n => `<span class="dot ${D.online[n.id] ? 'on' : ''}" title="${D.online[n.id] ? '在线' : '离线'}"></span><span class="flag">${flag(n.country || n.info.country)}</span><a class="nm" href="/node?id=${n.id}" title="${esc(n.name)}">${esc(n.name)}</a>`;
function nodes() {
  const list = (D.nodes || []).slice().sort((a, b) => a.sort - b.sort);
  const on = list.filter(n => D.online[n.id]).length;
  $('#pane').innerHTML = pageHead('节点', `共 ${list.length} 台，在线 ${on} 台。批量安装用「分组」里的注册命令，Agent 自动注册并以主机名命名。`, ['addNode', '+ 添加节点']) +
    rlist(list, [
      ['名称', n => `<div class="cell-name">${nameHTML(n)}</div><div class="tags">${nodeTags(n)}</div>`, 'c-name'],
      ['分组', n => `<span class="tag">${esc(groupName(n.group_id))}</span>`, 'c-grp'],
      ['系统', n => `<span class="osv" title="${esc(osText(n))}">${osIcon(n.info.os)}<span>${esc(osInfo(n.info.os).short)}${n.info.arch ? ' · ' + esc(n.info.arch) : ''}</span></span>`, 'c-os'],
      ['版本', n => n.info.version ? 'v' + esc(n.info.version) : '-', 'c-ver'],
      ['IP', ipsHTML, 'c-ip'],
      ['状态', seenText, 'c-seen'],
    ], n => ({
      title: `${nameHTML(n)}<span class="tag">${esc(groupName(n.group_id))}</span>`,
      sub: (n.info.os || n.info.arch ? `<span>${esc(osText(n))}</span>` : '') + (n.info.version ? `<span>v${esc(n.info.version)}</span>` : '') + `<span>${seenText(n)}</span>`,
      body: `<div class="tags">${nodeTags(n)}</div>` + (n.info.ipv4 || n.info.ipv6 ? `<details class="ips"><summary>IP 地址</summary>${ipsHTML(n)}</details>` : ''),
    }), nodeActs, '还没有节点，点「添加节点」生成安装命令');
  $('#addNode').onclick = () => editNode({ group_id: D.groups[0].id, reset_day: 1, mode: 'sum', currency: 'CNY' });
  $$('[data-edit]').forEach(b => b.onclick = () => editNode(D.nodes.find(n => n.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm('确定删除节点「' + nodeName(b.dataset.del) + '」？历史数据也会删除。') && act('/api/admin/node/delete', { id: b.dataset.del }, '已删除'));
  $$('[data-cmd]').forEach(b => b.onclick = () => showCmd(D.nodes.find(n => n.id === b.dataset.cmd)));
  $$('[data-mute]').forEach(b => b.onclick = () => {
    const n = D.nodes.find(x => x.id === b.dataset.mute);
    act('/api/admin/node', { ...n, mute: !n.mute, traffic: {} }, n.mute ? '已取消静音' : '已静音');
  });
  $$('[data-copyip]').forEach(b => b.onclick = () => copy(b.dataset.copyip));
}

function showCmd(n) {
  const cmd = installCmd(n.token);
  dialog('安装 Agent：' + n.name, `<p class="muted">在目标服务器上以 root 执行：</p><pre id="cmdText">${esc(cmd)}</pre>
    <p class="muted">卸载：</p><pre>curl -fsSL ${esc(D.base_url)}/install.sh | bash -s -- uninstall-agent</pre>
    <p class="muted">Docker：</p><pre>docker run -d --name liteprobe-agent --restart=always --net=host --pid=host -v /proc:/host/proc:ro -v /:/host/root:ro -e LP_SERVER=${esc(D.base_url)} -e LP_TOKEN=${esc(n.token)} -e LP_PROC=/host/proc -e LP_ROOT=/host/root ghcr.io/wdjiangdev/liteprobe agent</pre>`,
    () => copy(cmd), '复制命令');
}

const NODE_FIELDS = () => [
  ['name', '名称'], ['group_id', '分组', 'select', D.groups.map(g => [g.id, g.name])], ['sort', '排序（小在前）', 'number'],
  ['country', '国家代码覆盖（如 HK，留空自动）'],
  ['expire', '到期日', 'date'], ['price', '价格', 'number'], ['currency', '币种', 'select', [['CNY', 'CNY ¥'], ['USD', 'USD $'], ['EUR', 'EUR €'], ['HKD', 'HKD'], ['JPY', 'JPY'], ['GBP', 'GBP']]],
  ['cycle', '周期', 'select', [['', '-'], ['月', '月付'], ['季', '季付'], ['半年', '半年付'], ['年', '年付'], ['两年', '两年付'], ['三年', '三年付'], ['永久', '永久']]],
  ['labels', '配置标签（如 2C2G 40G）'],
  ['tags', '首页标签（分号分隔；末尾加 &lt;red&gt; &lt;green&gt; &lt;blue&gt; &lt;orange&gt; &lt;purple&gt; &lt;gray&gt; 等可设颜色；价格与剩余天数会自动显示）', 'text', { ph: '长期;免费/月<green>;500 Mbps<red>', wide: true }],
  ['public_remark', '公开备注（首页显示）', 'textarea'],
  ['remark', '私有备注（仅后台可见，不会公开）', 'textarea'],
  ['reset_day', '流量重置日（1-31）', 'number'], ['quota_gb', '月流量配额 GB（0=不限）', 'number'],
  ['mode', '流量计量', 'select', [['sum', '入+出'], ['max', '取大'], ['out', '仅出站'], ['in', '仅入站']]],
  ['hidden', '隐藏（仅登录可见）', 'check'], ['mute', '告警静音', 'check'], ['no_update', '禁止自动更新', 'check'],
];
// three-network targets editor: one row per line, stacks into a small card on phones
function netRows(list) {
  return `<div class="nets-ed"><div class="netrow nethead"><span>线路</span><span>名称</span><span>主机</span><span>端口</span><span>方式</span><span>间隔(秒)</span></div>
  ${list.map(t => `<div class="netrow"><div class="nk"><span class="tag">${esc(t.key)}</span><input type="hidden" name="key" value="${esc(t.key)}"></div>
    <div class="fld"><label>名称</label><input name="name" value="${esc(t.name)}"></div>
    <div class="fld nhost"><label>主机</label><input name="host" value="${esc(t.host)}" autocapitalize="off" spellcheck="false"></div>
    <div class="fld"><label>端口</label><input name="port" type="number" inputmode="numeric" value="${t.port}"></div>
    <div class="fld"><label>方式</label><select name="method"><option value="tcp" ${t.method !== 'icmp' ? 'selected' : ''}>TCP</option><option value="icmp" ${t.method === 'icmp' ? 'selected' : ''}>ICMP</option></select></div>
    <div class="fld"><label>间隔(秒)</label><input name="interval" type="number" inputmode="numeric" value="${t.interval}"></div></div>`).join('')}</div>`;
}
function readNets(root) {
  return $$('.netrow:not(.nethead)', root).map(tr => ({ key: $('[name=key]', tr).value, name: $('[name=name]', tr).value.trim(), host: $('[name=host]', tr).value.trim(), port: +$('[name=port]', tr).value, method: $('[name=method]', tr).value, interval: +$('[name=interval]', tr).value }));
}
function editNode(n) {
  const ov = n.nets_override && n.nets_override.length;
  const nets = ov ? n.nets_override : D.settings.nets;
  dialog(n.id ? '编辑节点：' + n.name : '添加节点', formHTML(NODE_FIELDS(), n) +
    `<div class="dsect"><label class="chk"><input type="checkbox" id="ovChk" ${ov ? 'checked' : ''}><span>为此节点单独设置三网目标</span></label><div id="ovBox" ${ov ? '' : 'hidden'}>${netRows(nets)}</div>` +
    (n.id ? `<label class="chk"><input type="checkbox" id="resetTraffic"><span>清零本月流量（当前 ↓${fmtBytes(n.traffic.in, 2)} ↑${fmtBytes(n.traffic.out, 2)}）</span></label>` : '') + '</div>',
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
  $('#pane').innerHTML = pageHead('分组', '首页按分组筛选；每个分组有一条注册命令，可批量安装 Agent。', ['addGroup', '+ 添加分组']) +
    D.groups.map(g => sect(`${esc(g.name)} <span class="tag">${D.nodes.filter(n => n.group_id === g.id).length} 个节点</span>`, `排序 ${g.sort}`,
      `<label>批量安装（自动注册到此分组，节点名取主机名）</label><pre>${esc(installCmd(g.reg_token))}</pre>`,
      `<button class="btn sm primary" data-copy="${esc(installCmd(g.reg_token))}">复制命令</button><button class="btn sm" data-edit="${g.id}">编辑</button><button class="btn sm" data-reset="${g.id}">重置注册 token</button><button class="btn sm danger" data-del="${g.id}">删除</button>`)).join('');
  const F = [['name', '名称'], ['sort', '排序', 'number']];
  $('#addGroup').onclick = () => dialog('添加分组', formHTML(F, {}), r => act('/api/admin/group', readForm(r, F)));
  $$('[data-edit]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.edit); dialog('编辑分组', formHTML(F, g), r => act('/api/admin/group', readForm(r, F, { id: g.id }))); });
  $$('[data-reset]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.reset); confirm('重置后旧的注册命令失效（已注册节点不受影响），继续？') && act('/api/admin/group', { ...g, reg_token: 'reset' }); });
  $$('[data-del]').forEach(b => b.onclick = () => confirm('删除分组？其中节点会移到第一个分组。') && act('/api/admin/group/delete', { id: b.dataset.del }, '已删除'));
  $$('[data-copy]').forEach(b => b.onclick = () => copy(b.dataset.copy));
}

// ---- nets ----
function nets() {
  $('#pane').innerHTML = pageHead('三网目标', '全局三网测速目标，保存后实时下发到所有 Agent，无需重启；节点可在「编辑」里单独覆盖。') +
    sect('测速目标', '默认 TCP 建连测时；ICMP 需要 root 或 ping_group_range 权限（无权限时自动回退 TCP）。',
      `<div id="netBox">${netRows(D.settings.nets)}</div>`,
      '<button class="btn primary" id="saveNets">保存并下发</button><button class="btn" id="defNets">恢复默认</button>');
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
const runnersText = s => s.runners.map(r => esc(r === 'server' ? '服务端' : nodeName(r))).join('、') || '-';
function services() {
  const svcActs = s => `<button class="btn sm" data-edit="${s.id}">编辑</button><button class="btn sm danger" data-del="${s.id}">删除</button>`;
  $('#pane').innerHTML = pageHead('服务监控', 'HTTP(S)/TCP 可用性检测；HTTPS 和 tls:// 目标会自动检查证书到期。状态与延迟见首页「服务监控」。', ['addSvc', '+ 添加监控']) +
    rlist(D.services || [], [
      ['名称', s => `<b>${esc(s.name)}</b>`, 'c-name'],
      ['类型', s => `<span class="tag">${s.type.toUpperCase()}</span>`],
      ['目标', s => `<code class="trunc" title="${esc(s.target)}">${esc(s.target)}</code>`, 'c-target'],
      ['间隔', s => s.interval + 's'],
      ['检测点', runnersText, 'c-wrap'],
      ['公开', s => s.public ? '是' : '否'],
    ], s => ({
      title: `<b class="nm">${esc(s.name)}</b><span class="tag">${s.type.toUpperCase()}</span>${s.public ? '<span class="tag">公开</span>' : ''}`,
      sub: `<span>每 ${s.interval}s</span><span>检测点：${runnersText(s)}</span>`,
      body: `<code class="trunc block" title="${esc(s.target)}">${esc(s.target)}</code>`,
    }), svcActs, '暂无服务监控');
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
  const tgt = p => p.target_node ? '节点 ' + esc(nodeName(p.target_node)) : `<code class="trunc" title="${esc(p.host)}">${esc(p.host)}</code>`;
  const how = p => `${p.method.toUpperCase()}${p.method === 'tcp' ? ':' + p.port : ''} / ${p.interval}s`;
  const srcs = p => p.sources.map(s => `<a href="/node?id=${s}">${esc(nodeName(s))}</a>`).join('、') || '-';
  $('#pane').innerHTML = pageHead('延迟任务', '节点互 ping 或测自定义目标；图表在执行节点的详情页。', ['addPing', '+ 添加延迟任务']) +
    rlist(D.ping_tasks || [], [
      ['名称', p => `<b>${esc(p.name)}</b>${p.public ? ' <span class="tag">公开</span>' : ''}`, 'c-name'],
      ['目标', tgt, 'c-target'], ['方式', how], ['执行节点', srcs, 'c-wrap'],
    ], p => ({
      title: `<b class="nm">${esc(p.name)}</b><span class="tag">${how(p)}</span>${p.public ? '<span class="tag">公开</span>' : ''}`,
      sub: `<span>目标：${tgt(p)}</span>`, body: `<div class="icard-sub"><span>执行：${srcs(p)}</span></div>`,
    }), p => `<button class="btn sm" data-edit="${p.id}">编辑</button><button class="btn sm danger" data-del="${p.id}">删除</button>`, '暂无延迟任务');
  const ed = p => dialog(p.id ? '编辑任务' : '添加任务', formHTML(PING_FIELDS(), p), r => act('/api/admin/pingtask', readForm(r, PING_FIELDS(), { id: p.id })));
  $('#addPing').onclick = () => ed({ method: 'tcp', port: 22, interval: 30, sources: [] });
  $$('[data-edit]').forEach(b => b.onclick = () => ed(D.ping_tasks.find(p => p.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm('删除该任务？') && act('/api/admin/pingtask/delete', { id: b.dataset.del }, '已删除'));
}

// ---- alerts ----
const ALERT_SECTIONS = [
  ['通知渠道', '至少填一个渠道；保存后可发送测试通知。', [['telegram_token', 'Telegram Bot Token', 'password'], ['telegram_chat', 'Telegram Chat ID'], ['webhook_url', 'Webhook URL（POST JSON）'], ['enabled', '启用告警', 'check']]],
  ['离线与资源', '阈值填 0 关闭对应告警。', [['offline_sec', '离线判定（秒）', 'number'], ['cpu', 'CPU 阈值 %（0 关闭）', 'number'], ['mem', '内存阈值 %', 'number'], ['disk', '硬盘阈值 %', 'number'], ['res_minutes', '资源持续（分钟）', 'number']]],
  ['三网线路', '', [['loss', '三网丢包阈值 %', 'number'], ['latency', '三网延迟阈值 ms', 'number'], ['net_minutes', '线路持续（分钟）', 'number']]],
  ['流量、续费与证书', '', [['traffic_pct', '流量达配额 %', 'number'], ['renew_days', '到期前提醒（天）', 'number'], ['ssl_days', 'SSL 到期前提醒（天）', 'number'], ['cooldown_min', '持续告警重复间隔（分钟，0=不重复）', 'number']]],
];
const ALERT_FIELDS = ALERT_SECTIONS.flatMap(s => s[2]);
const KINDS = { offline: '离线', cpu: 'CPU', mem: '内存', disk: '硬盘', net: '线路', traffic: '流量', renew: '续费', service: '服务', ssl: '证书', test: '测试' };
function alerts() {
  const a = D.settings.alert;
  const evs = (D.events || []).slice().reverse();
  const tm = e => new Date(e.time * 1000).toLocaleString('zh-CN', { hour12: false });
  $('#pane').innerHTML = pageHead('告警', '单节点静音在「节点」里设置。') +
    `<div id="alertForm">${ALERT_SECTIONS.map(([t, d, f]) => sect(t, d, formHTML(f, a))).join('')}</div>
    <div class="savebar"><button class="btn primary" id="saveAlert">保存</button><button class="btn" id="testAlert">发送测试通知</button></div>
    <div class="section"><h3 class="stitle">最近告警</h3>${evs.length ? `<div class="evs">${evs.map(e => `<div class="ev"><div class="ev-h"><span class="tag">${esc(KINDS[e.kind] || e.kind)}</span><b>${esc(e.title)}</b><span class="spacer"></span><span class="muted">${tm(e)}</span></div>${e.message ? `<div class="ev-m">${esc(e.message)}</div>` : ''}</div>`).join('')}</div>` : empty('暂无告警')}</div>`;
  $('#saveAlert').onclick = () => act('/api/admin/settings', { alert: readForm($('#alertForm'), ALERT_FIELDS, D.settings.alert) });
  $('#testAlert').onclick = async () => {
    await api('/api/admin/settings', { alert: readForm($('#alertForm'), ALERT_FIELDS, D.settings.alert) }).catch(() => { });
    act('/api/admin/alert/test', {}, '测试通知已发送');
  };
}

// ---- settings ----
const SET_SECTIONS = [
  ['站点', '', [['site_title', '站点标题'], ['base_url', '公开访问地址（用于安装命令，留空自动识别）', 'text', { ph: 'https://probe.example.com' }], ['timezone', '时区（流量重置/到期计算）']]],
  ['Agent', '', [['report_interval', 'Agent 上报间隔（秒）', 'number'], ['auto_update', 'Agent 自动更新', 'check'], ['geo_lookup', '自动识别国家/地区并显示国旗（调用 ip-api.com / country.is / ipinfo.io；节点里手动填写的国家代码优先）', 'check']]],
  ['公开 API', '只读 JSON：<code>/api/v1/nodes</code>、<code>/api/v1/nodes/{id}</code>、<code>/api/v1/nodes/{id}/history?range=24h|7d|30d</code>、<code>/api/v1/services</code>。设置了 Token 时需带 <code>?token=</code> 或 <code>Authorization: Bearer</code>。不包含 IP 与隐藏节点。', [['api_token', '公开 API Token（留空则 /api/v1 无需 token）']]],
];
const SET_FIELDS = SET_SECTIONS.flatMap(s => s[2]);
function settings() {
  $('#pane').innerHTML = pageHead('设置', `当前版本 v${esc(D.version)}`) +
    `<div id="setForm">${SET_SECTIONS.map(([t, d, f]) => sect(t, d, formHTML(f, D.settings))).join('')}</div>
    <div class="savebar"><button class="btn primary" id="saveSet">保存设置</button></div>` +
    sect('修改密码', '修改后需要重新登录。', `<div class="form" id="pwForm">
      <div class="fld"><label>原密码</label><input type="password" name="old" autocomplete="current-password"></div><div class="fld"><label>新密码（≥8 位）</label><input type="password" name="new" autocomplete="new-password"></div></div>`,
      '<button class="btn primary" id="savePw">修改密码</button>');
  $('#saveSet').onclick = () => act('/api/admin/settings', readForm($('#setForm'), SET_FIELDS));
  $('#savePw').onclick = () => act('/api/admin/password', { old: $('[name=old]').value, new: $('[name=new]').value }, '密码已修改，请重新登录').then(ok => ok && location.reload());
}

window.addEventListener('hashchange', () => { const t = location.hash.slice(1); if (D && t !== tab && TABS.some(x => x[0] === t)) { tab = t; renderNav(); render(); } });
load();
// refresh the node list (online state) every 10s, but never while a dialog is open or a form field has focus
setInterval(() => {
  const f = document.activeElement;
  if (tab === 'nodes' && !$('#dlg').open && !(f && f.matches && f.matches('input,select,textarea')) && !$('details.ips[open]')) load();
}, 10000);
