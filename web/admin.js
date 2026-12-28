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
  let t = n.pending ? '<span class="tag warn">待接入</span>' : '';
  if (n.komari_uuid) t += '<span class="tag" title="从 komari 导入">komari</span>';
  if (n.hidden) t += '<span class="tag">隐藏</span>';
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
const seenText = n => n.pending ? '<span class="warn">待接入</span>' : D.online[n.id] ? '<span class="ok">在线</span>' : (n.info.last_seen ? fmtAgo(n.info.last_seen) : '从未连接');
const ipBtn = ip => ip ? `<button type="button" class="ip" data-copyip="${esc(ip)}" title="${esc(ip)}（点击复制）">${esc(ip)}</button>` : '';
const ipsHTML = n => (ipBtn(n.info.ipv4) + ipBtn(n.info.ipv6)) || '<span class="muted">-</span>';
const nodeActs = n => `<button class="btn sm" data-edit="${n.id}">编辑</button><button class="btn sm" data-cmd="${n.id}">安装命令</button>` +
  (n.pending ? '' : `<button class="btn sm" data-mute="${n.id}">${n.mute ? '取消静音' : '静音'}</button>`) + `<button class="btn sm danger" data-del="${n.id}">删除</button>`;
const nameHTML = n => `<span class="dot ${n.pending ? 'pend' : D.online[n.id] ? 'on' : ''}" title="${n.pending ? '待接入' : D.online[n.id] ? '在线' : '离线'}"></span><span class="flag">${flag(n.country || n.info.country)}</span><a class="nm" href="/node?id=${n.id}" title="${esc(n.name)}">${esc(n.name)}</a>`;
function nodes() {
  const all = (D.nodes || []).slice().sort((a, b) => a.sort - b.sort);
  const list = all.filter(n => !n.pending), pend = all.filter(n => n.pending);
  const on = list.filter(n => D.online[n.id]).length;
  const cols = [
    ['名称', n => `<div class="cell-name">${nameHTML(n)}</div><div class="tags">${nodeTags(n)}</div>`, 'c-name'],
    ['分组', n => `<span class="tag">${esc(groupName(n.group_id))}</span>`, 'c-grp'],
    ['系统', n => `<span class="osv" title="${esc(osText(n))}">${osIcon(n.info.os)}<span>${esc(osInfo(n.info.os).short)}${n.info.arch ? ' · ' + esc(n.info.arch) : ''}</span></span>`, 'c-os'],
    ['版本', n => n.info.version ? 'v' + esc(n.info.version) : '-', 'c-ver'],
    ['IP', ipsHTML, 'c-ip'],
    ['状态', seenText, 'c-seen'],
  ];
  const card = n => ({
    title: `${nameHTML(n)}<span class="tag">${esc(groupName(n.group_id))}</span>`,
    sub: (n.info.os || n.info.arch ? `<span>${esc(osText(n))}</span>` : '') + (n.info.version ? `<span>v${esc(n.info.version)}</span>` : '') + `<span>${seenText(n)}</span>`,
    body: `<div class="tags">${nodeTags(n)}</div>` + (n.info.ipv4 || n.info.ipv6 ? `<details class="ips"><summary>IP 地址</summary>${ipsHTML(n)}</details>` : ''),
  });
  $('#pane').innerHTML = `<div class="phead"><div><h2>节点</h2><p class="muted">共 ${list.length} 台，在线 ${on} 台${pend.length ? `，<b class="warn">待接入 ${pend.length} 台</b>` : ''}。所有机器可以跑同一条「批量安装命令」：公网 IP 匹配到待接入节点就自动认领，否则按主机名新建。</p></div>
    <div class="phead-acts"><button class="btn" id="batchCmd">批量安装命令</button><button class="btn primary" id="addNode">+ 添加节点</button></div></div>` +
    rlist(list, cols, card, nodeActs, pend.length ? '还没有已接入的节点，在待接入节点的机器上运行批量安装命令' : '还没有节点，点「添加节点」生成安装命令') +
    (pend.length ? `<div class="section pend-sec"><div class="phead"><div><h3 class="stitle">待接入 <span class="tag warn">${pend.length}</span></h3>
      <p class="muted">从其他面板导入、还没有 Agent 连上的节点：不在首页显示、不告警。机器跑批量安装命令后按公网 IP（或 <code>--name 节点名</code>）自动认领，保留名称、计费和标签；也可以用节点自己的「安装命令」直接绑定。</p></div></div>` +
      rlist(pend, [
        ['名称', n => `<div class="cell-name">${nameHTML(n)}</div><div class="tags">${nodeTags(n)}</div>`, 'c-name'],
        ['分组', n => `<span class="tag">${esc(groupName(n.group_id))}</span>`, 'c-grp'],
        ['系统', n => esc(osText(n)), 'c-os'],
        ['认领 IP', claimHTML, 'c-ip'],
        ['状态', seenText, 'c-seen'],
      ], n => ({ title: nameHTML(n) + `<span class="tag">${esc(groupName(n.group_id))}</span>`, sub: `<span>${seenText(n)}</span><span>${esc(osText(n))}</span>`,
        body: `<div class="tags">${nodeTags(n)}</div><div class="icard-sub"><span>认领 IP：${claimHTML(n)}</span></div>` }), nodeActs) + '</div>' : '');
  $('#addNode').onclick = () => editNode({ group_id: D.groups[0].id, reset_day: 1, mode: 'sum', currency: 'CNY' });
  $('#batchCmd').onclick = showBatchCmd;
  $$('[data-edit]').forEach(b => b.onclick = () => editNode(D.nodes.find(n => n.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm('确定删除节点「' + nodeName(b.dataset.del) + '」？历史数据也会删除。') && act('/api/admin/node/delete', { id: b.dataset.del }, '已删除'));
  $$('[data-cmd]').forEach(b => b.onclick = () => showCmd(D.nodes.find(n => n.id === b.dataset.cmd)));
  $$('[data-mute]').forEach(b => b.onclick = () => {
    const n = D.nodes.find(x => x.id === b.dataset.mute);
    act('/api/admin/node', { ...n, mute: !n.mute, traffic: {} }, n.mute ? '已取消静音' : '已静音');
  });
  $$('[data-copyip]').forEach(b => b.onclick = () => copy(b.dataset.copyip));
}
const claimHTML = n => (n.claim_ips || []).length ? (n.claim_ips.length === 1 ? `<code>${esc(n.claim_ips[0])}</code>` : `<code>${esc(n.claim_ips[0])}</code> <span class="muted">等 ${n.claim_ips.length} 个</span>`) : '<span class="muted">未知（可用 --name 认领）</span>';

function showBatchCmd() {
  const tok = D.settings.reg_token;
  const cmd = installCmd(tok);
  const pend = (D.nodes || []).filter(n => n.pending);
  const noIP = pend.filter(n => !(n.claim_ips || []).length).length;
  dialog('批量安装命令', `<p class="muted">同一条命令可在所有机器上执行（例如用 komari 的批量远程执行，或 SSH 批量下发），以 root 运行：</p><pre id="cmdText">${esc(cmd)}</pre>
    <ul class="muted tight"><li>公网 IPv4/IPv6 与某个<b>待接入</b>节点的认领 IP 相同 → 绑定到该节点，保留名称、分组、计费和标签</li>
    <li>否则在第一个分组「${esc(D.groups[0].name)}」新建节点，以主机名命名；同一台机器重复执行不会重复创建</li>
    <li>没有 IP 的待接入节点：在命令末尾加 <code>--name '节点名'</code>（与后台名称完全一致）按名称认领</li></ul>
    ${pend.length ? `<p class="${noIP ? 'warn' : 'muted'}">当前待接入 ${pend.length} 台${noIP ? `，其中 ${noIP} 台没有已知 IP（只能按 --name 或单独的安装命令接入；也可在「设置 → 从 komari 导入」粘贴 komari 客户端列表补充 IP，重复项选「合并」）` : ''}。</p>` : ''}
    <p class="muted">Docker：</p><pre>docker run -d --name liteprobe-agent --restart=always --net=host --pid=host -v /proc:/host/proc:ro -v /:/host/root:ro -v liteprobe-agent:/data -e LP_SERVER=${esc(D.base_url)} -e LP_TOKEN=${esc(tok)} -e LP_CONFIG=/data/agent.json -e LP_PROC=/host/proc -e LP_ROOT=/host/root ghcr.io/wdjiangdev/liteprobe agent</pre>
    <div class="acts"><button type="button" class="btn sm" id="resetReg">重置全局注册令牌</button><span class="muted">重置后旧命令失效，已接入的节点不受影响。</span></div>`,
    () => copy(cmd), '复制命令');
  $('#resetReg').onclick = async () => {
    if (!confirm('重置全局注册令牌？旧的批量安装命令将失效。')) return;
    $('#dlg').close(); await act('/api/admin/settings', { reg_token: 'reset' }, '已重置'); showBatchCmd();
  };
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
  ['expire', '到期日', 'date'], ['price', '价格（-1 = 免费）', 'number'], ['currency', '币种', 'select', Object.keys(CUR).map(k => [k, `${k} ${CUR[k]}`])],
  ['cycle', '计费周期（用于折算剩余价值）', 'select', [['', '-'], ...CYCLES.map(c => [c, cycleLabel(c)])]],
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
  n = { ...n, cycle: normCycle(n.cycle), claim_ips_text: (n.claim_ips || []).join(', ') };
  const claimF = [['claim_ips_text', '认领 IP（逗号分隔；Agent 公网 IP 与其一相同时自动绑定到此节点；仅后台可见）', 'text', { wide: true, ph: '例如 IPv4, IPv6' }]];
  const ov = n.nets_override && n.nets_override.length;
  const nets = ov ? n.nets_override : D.settings.nets;
  dialog(n.id ? '编辑节点：' + n.name : '添加节点', formHTML(NODE_FIELDS(), n) + (n.pending ? formHTML(claimF, n) : '') +
    `<div class="dsect"><label class="chk"><input type="checkbox" id="ovChk" ${ov ? 'checked' : ''}><span>为此节点单独设置三网目标</span></label><div id="ovBox" ${ov ? '' : 'hidden'}>${netRows(nets)}</div>` +
    (n.id ? `<label class="chk"><input type="checkbox" id="resetTraffic"><span>清零本月流量（当前 ↓${fmtBytes(n.traffic.in, 2)} ↑${fmtBytes(n.traffic.out, 2)}）</span></label>` : '') + '</div>',
    async root => {
      const o = readForm(root, NODE_FIELDS(), { id: n.id });
      if (n.pending) o.claim_ips = readForm(root, claimF).claim_ips_text.split(/[\s,，;；]+/).filter(Boolean);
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
    backupSect() + komariSect() +
    sect('修改密码', '修改后需要重新登录。', `<div class="form" id="pwForm">
      <div class="fld"><label>原密码</label><input type="password" name="old" autocomplete="current-password"></div><div class="fld"><label>新密码（≥8 位）</label><input type="password" name="new" autocomplete="new-password"></div></div>`,
      '<button class="btn primary" id="savePw">修改密码</button>');
  $('#saveSet').onclick = () => act('/api/admin/settings', readForm($('#setForm'), SET_FIELDS));
  $('#savePw').onclick = () => act('/api/admin/password', { old: $('[name=old]').value, new: $('[name=new]').value }, '密码已修改，请重新登录').then(ok => ok && location.reload());
  bindBackup(); bindKomari();
}

// ---- backup / restore ----
const AB_FIELDS = [['auto_backup', '每天自动备份到服务器本地（数据目录下 backups/，凌晨 4 点后执行）', 'check'], ['auto_backup_no_hist', '自动备份不含历史曲线', 'check'], ['auto_backup_keep', '保留最近几份', 'number']];
function backupSect() {
  return sect('备份与恢复', '备份文件是一个 .tar.gz，包含全部配置（data.json）和可选的历史曲线（history.gob），可用于迁移到新服务器。命令行：<code>liteprobe backup --data DIR -o FILE</code> / <code>liteprobe restore --data DIR FILE</code>（恢复前先停止服务）。',
    `<div class="bk-grid">
      <div class="bk-box"><h4>导出</h4><label class="chk"><input type="checkbox" id="bkHist" checked><span>包含历史曲线（文件更大）</span></label>
        <a class="btn primary" id="bkExport" href="/api/admin/backup" download>下载备份</a></div>
      <div class="bk-box"><h4>导入</h4><p class="muted">上传备份后立即生效、无需重启；当前数据会先另存为 <code>data.json.pre-import-时间</code>。当前登录不受影响，管理员密码以备份为准。</p>
        <input type="file" id="bkFile" accept=".gz,.tgz,application/gzip"><div id="bkInfo" class="muted"></div>
        <div class="acts"><button class="btn danger" id="bkImport" disabled>导入并替换当前数据</button></div></div>
    </div>
    <div class="dsect"><div id="abForm">${formHTML(AB_FIELDS, D.settings)}</div>
      <div class="acts"><button class="btn" id="abSave">保存自动备份设置</button><button class="btn" id="abNow">立即备份到本地</button></div>
      <div id="abList" class="bk-list"></div></div>`);
}
async function loadLocalBackups() {
  const el = $('#abList'); if (!el) return;
  try {
    const r = await api('/api/admin/backups');
    el.innerHTML = r.backups && r.backups.length ? `<div class="muted">服务器本地备份：</div>` + r.backups.map(b => `<div class="bk-item"><code class="trunc">${esc(b.name)}</code><span class="muted">${fmtBytes(b.size, 1)}</span><a class="btn sm" href="/api/admin/backups/${encodeURIComponent(b.name)}" download>下载</a></div>`).join('') : '<div class="muted">服务器本地还没有备份。</div>';
  } catch (e) { el.textContent = ''; }
}
function bindBackup() {
  const upd = () => { $('#bkExport').href = '/api/admin/backup' + ($('#bkHist').checked ? '' : '?history=0'); };
  $('#bkHist').onchange = upd; upd();
  let file = null;
  $('#bkFile').onchange = async e => {
    file = e.target.files[0]; $('#bkImport').disabled = true; $('#bkInfo').textContent = '';
    if (!file) return;
    try {
      const r = await upload('/api/admin/restore?dry=1', file);
      $('#bkInfo').innerHTML = `<span class="ok">✓ 有效备份</span>：${r.nodes} 个节点、${r.groups} 个分组，${r.history ? '含' : '不含'}历史曲线${r.version ? '，来自 v' + esc(r.version) : ''}${r.created ? '，' + new Date(r.created * 1000).toLocaleString('zh-CN', { hour12: false }) : ''}`;
      $('#bkImport').disabled = false;
    } catch (err) { $('#bkInfo').innerHTML = `<span class="bad">${esc(err.message)}</span>`; file = null; }
  };
  $('#bkImport').onclick = async () => {
    if (!file || !confirm('用备份替换当前全部数据？当前数据会另存为 pre-import 文件。')) return;
    try { const r = await upload('/api/admin/restore', file); toast(`已恢复 ${r.nodes} 个节点`); await load(); }
    catch (err) { toast('失败：' + err.message); }
  };
  $('#abSave').onclick = () => act('/api/admin/settings', readForm($('#abForm'), AB_FIELDS));
  $('#abNow').onclick = async () => { try { const r = await api('/api/admin/backups', {}); toast('已备份：' + r.name); loadLocalBackups(); } catch (e) { toast('失败：' + e.message); } };
  loadLocalBackups();
}
async function upload(path, file) {
  const r = await fetch(path, { method: 'POST', credentials: 'same-origin', headers: { 'X-LP': '1', 'Content-Type': 'application/gzip' }, body: file });
  let j = null; try { j = await r.json(); } catch (e) { }
  if (!r.ok) throw new Error((j && j.error) || ('HTTP ' + r.status));
  return j;
}

// ---- import from komari ----
let KM = null; // last preview
function komariSect() {
  return sect('从 komari 导入', '读取 komari 面板的公开接口 <code>/api/nodes</code>，导入名称、分组、地区、价格/周期、到期、标签、公开备注、排序、隐藏和流量配额。导入的节点为「待接入」：在各机器上运行「节点 → 批量安装命令」后按公网 IP 自动认领。公开接口不含 IP，如需按 IP 认领，请在下面粘贴 komari 后台的客户端列表（登录 komari 后打开 <code>/api/admin/client/list</code> 复制全部内容）；IP 只存在后台，不会公开。',
    `<div class="form" id="kmForm">
      <div class="fld wide"><label>komari 面板地址</label><input name="url" placeholder="https://komari.example.com" autocapitalize="off" spellcheck="false"></div>
      <div class="fld wide"><label>komari 客户端列表 JSON（可选，含 IP，用于按 IP 认领）</label><textarea name="clients_json" rows="3" placeholder='[{"uuid":"…","name":"…","ipv4":"…","ipv6":"…"}, …]'></textarea></div>
      <details class="fld wide km-adv"><summary class="muted">面板无法从服务器访问？改为粘贴 /api/nodes 的返回内容</summary><textarea name="nodes_json" rows="3" placeholder='{"status":"success","data":[…]}'></textarea></details>
      <div class="fld half"><label>价格为 0（komari 里表示未设置）</label><select name="zero_free"><option value="1">导入为「免费」</option><option value="0">不设置价格</option></select></div>
      <div class="fld half"><label>与现有节点重名 / 同 IP / 已导入过</label><select name="dup"><option value="skip">跳过</option><option value="merge">合并（更新计费、标签、分组和认领 IP，保留名称与 Agent）</option></select></div>
    </div><div class="acts"><button class="btn primary" id="kmPreview">预览</button></div><div id="kmOut"></div>`);
}
function kmReq() {
  const f = $('#kmForm');
  return { url: $('[name=url]', f).value.trim(), clients_json: $('[name=clients_json]', f).value, nodes_json: $('[name=nodes_json]', f).value,
    zero_free: $('[name=zero_free]', f).value === '1', dup: $('[name=dup]', f).value };
}
const DUPS = { uuid: '已导入过', ip: '同 IP', name: '重名' };
function kmPriceText(it) {
  if (it.price < 0) return '免费';
  if (!it.price) return '<span class="muted">-</span>';
  return esc((CUR[it.currency] || it.currency + ' ') + it.price) + (it.cycle ? ' / ' + esc(cycleLabel(it.cycle)) : '');
}
function renderKomari() {
  const items = KM.items, dup = $('[name=dup]').value;
  const willSkip = it => it.skip || (it.dup_id && dup === 'skip');
  const n = items.filter(it => !willSkip(it)).length;
  const groups = [...new Set(items.map(it => it.group))];
  const row = (it, i) => {
    const st = it.dup_id ? `<span class="tag ${dup === 'skip' ? '' : 'warn'}" title="现有节点：${esc(it.dup_name)}">${DUPS[it.dup_reason] || '重复'} · ${dup === 'skip' ? '跳过' : '合并'}</span>` : '<span class="tag ok-t">新建</span>';
    const warn = (it.warnings || []).length ? `<div class="km-warn" title="${esc(it.warnings.join('\n'))}">⚠ ${esc(it.warnings[0])}${it.warnings.length > 1 ? ` 等 ${it.warnings.length} 条` : ''}</div>` : '';
    return `<div class="km-row ${willSkip(it) ? 'off' : ''}" data-i="${i}">
      <label class="km-sel"><input type="checkbox" data-sel="${i}" ${it.skip ? '' : 'checked'} aria-label="导入 ${esc(it.name)}"></label>
      <div class="km-name"><div class="cell-name"><span class="flag">${flag(it.country)}</span><b class="nm" title="${esc(it.name)}">${esc(it.name)}</b></div>${it.tags ? `<div class="tags">${it.tags.split(/[;；]/).filter(Boolean).map(x => { const m = x.trim().match(/^(.*?)\s*<([a-z]+)>$/i); return m ? tagHTML(m[1], m[2].toLowerCase()) : tagHTML(x.trim(), 'indigo'); }).join('')}</div>` : ''}${warn}</div>
      <div class="km-c"><span class="km-l">分组</span><span class="tag">${esc(it.group)}</span>${it.hidden ? ' <span class="tag">隐藏</span>' : ''}</div>
      <div class="km-c"><span class="km-l">国家</span><input class="km-cc" data-cc="${i}" value="${esc(it.country)}" maxlength="2" placeholder="${esc(it.region || '--')}" aria-label="国家代码"></div>
      <div class="km-c"><span class="km-l">价格</span>${kmPriceText(it)}</div>
      <div class="km-c"><span class="km-l">到期</span>${it.long_term ? '长期' : it.expire ? esc(it.expire) : '<span class="muted">-</span>'}</div>
      <div class="km-c"><span class="km-l">流量</span>${it.quota_gb ? esc(fmtBytes(it.quota_gb * 1073741824, 0)) + ' · ' + ({ sum: '入+出', max: '取大', out: '出', in: '入' })[it.mode] : '<span class="muted">不限</span>'}</div>
      <div class="km-c"><span class="km-l">IP</span>${(it.ips || []).length ? `<span title="${esc(it.ips.join('\n'))}">${it.ips.length} 个</span>` : '<span class="muted">无</span>'}</div>
      <div class="km-c km-st">${st}</div></div>`;
  };
  $('#kmOut').innerHTML = `<div class="km-sum"><b>${items.length}</b> 个节点 · <b>${groups.length}</b> 个分组 · 有 IP <b>${KM.with_ip}</b> 个 · 重复 <b>${items.filter(it => it.dup_id).length}</b> 个 · 将导入 <b id="kmN">${n}</b> 个
      <span class="spacer"></span><label class="chk"><input type="checkbox" id="kmAll" checked><span>全选</span></label></div>
    <div class="km-list"><div class="km-row km-head"><span></span><span>名称 / 标签</span><span>分组</span><span>国家</span><span>价格</span><span>到期</span><span>流量配额</span><span>IP</span><span>处理</span></div>${items.map(row).join('')}</div>
    <div class="acts"><button class="btn primary" id="kmGo" ${n ? '' : 'disabled'}>确认导入 ${n} 个节点</button><button class="btn" id="kmCancel">取消</button></div>`;
  $$('[data-sel]').forEach(c => c.onchange = () => { items[+c.dataset.sel].skip = !c.checked; renderKomari(); });
  $$('[data-cc]').forEach(c => c.onchange = () => { items[+c.dataset.cc].country = c.value.trim().toUpperCase(); renderKomari(); });
  $('#kmAll').checked = items.every(it => !it.skip);
  $('#kmAll').onchange = e => { items.forEach(it => it.skip = !e.target.checked); renderKomari(); };
  $('#kmCancel').onclick = () => { KM = null; $('#kmOut').innerHTML = ''; };
  $('#kmGo').onclick = async () => {
    $('#kmGo').disabled = true;
    try {
      const r = await api('/api/admin/komari/import', { items, dup: $('[name=dup]').value });
      const x = r.result; KM = null;
      toast(`已导入 ${x.created} 个${x.merged ? `，合并 ${x.merged} 个` : ''}${x.skipped ? `，跳过 ${x.skipped} 个` : ''}`);
      await load(); tab = 'nodes'; history.replaceState(null, '', '#nodes'); renderNav(); render(); window.scrollTo(0, 0);
    } catch (e) { toast('失败：' + e.message); $('#kmGo').disabled = false; }
  };
}
function bindKomari() {
  $('#kmPreview').onclick = async () => {
    const q = kmReq();
    if (!q.url && !q.nodes_json.trim()) { toast('请填写 komari 面板地址'); return; }
    $('#kmPreview').disabled = true; $('#kmOut').innerHTML = '<p class="muted">正在读取…</p>';
    try { KM = await api('/api/admin/komari/preview', q); renderKomari(); }
    catch (e) { $('#kmOut').innerHTML = `<p class="bad">${esc(e.message)}</p>`; }
    $('#kmPreview').disabled = false;
  };
  $('[name=dup]').onchange = () => KM && renderKomari();
}

window.addEventListener('hashchange', () => { const t = location.hash.slice(1); if (D && t !== tab && TABS.some(x => x[0] === t)) { tab = t; renderNav(); render(); } });
load();
// refresh the node list (online state) every 10s, but never while a dialog is open or a form field has focus
setInterval(() => {
  const f = document.activeElement;
  if (tab === 'nodes' && !$('#dlg').open && !(f && f.matches && f.matches('input,select,textarea')) && !$('details.ips[open]')) load();
}, 10000);
