'use strict';
let D = null, tab = location.hash.slice(1) || 'dashboard';
const SEL = new Set(); // node ids selected for batch actions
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
function rlist(rows, cols, card, acts, emptyText = '暂无', attr = () => '') {
  if (!rows.length) return empty(emptyText);
  const table = `<div class="tablewrap rl-table"><table class="atable"><thead><tr>${cols.map(c => `<th class="${c[2] || ''}">${c[0]}</th>`).join('')}<th class="c-act">操作</th></tr></thead><tbody>
    ${rows.map(r => `<tr ${attr(r)}>${cols.map(c => `<td class="${c[2] || ''}">${c[1](r)}</td>`).join('')}<td class="c-act"><div class="acts">${acts(r)}</div></td></tr>`).join('')}</tbody></table></div>`;
  const cards = `<div class="rl-cards">${rows.map(r => { const c = card(r); return `<div class="card icard" ${attr(r)}><div class="icard-h">${c.title}</div>${c.sub ? `<div class="icard-sub">${c.sub}</div>` : ''}${c.body || ''}<div class="acts">${acts(r)}</div></div>`; }).join('')}</div>`;
  return table + cards;
}

// ---- auth ----
const QS = new URLSearchParams(location.search);
if (QS.get('private')) $('#privNote').hidden = false;
$('#loginForm').onsubmit = async e => {
  e.preventDefault();
  $('#loginErr').textContent = '';
  const r = await fetch('/api/login', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-LP': '1' },
    body: JSON.stringify({ password: $('#pw').value, code: $('#otp').value.trim() }) });
  let j = {}; try { j = await r.json(); } catch (err) { }
  if (r.ok) {
    $('#pw').value = ''; $('#otp').value = '';
    const next = QS.get('next');
    if (QS.get('private')) { location.href = next && /^\/(?!\/)/.test(next) ? next : '/'; return; }
    await load(); return;
  }
  if (j.need_totp) { $('#otpBox').hidden = false; $('#otp').focus(); }
  $('#loginErr').textContent = j.need_totp && !$('#otp').value ? '' : (j.error || 'HTTP ' + r.status);
};
$('#logoutBtn').onclick = async () => { await api('/api/logout', {}); location.reload(); };

const TABS = [['dashboard', '仪表盘', '📊'], ['nodes', '节点', '🖥'], ['groups', '分组', '🗂'], ['nets', '三网目标', '📶'], ['services', '服务监控', '🩺'], ['pings', '延迟任务', '⏱'],
  ['notify', '通知', '🔔'], ['site', '站点', '🌐'], ['security', '账号安全', '🔐'], ['audit', '操作日志', '📜'], ['data', '数据', '🗄'], ['settings', '设置', '⚙️']];
function renderNav() {
  $('#tabs').innerHTML = TABS.map(([k, v, ic]) => `<a href="#${k}" class="nav-i ${k === tab ? 'on' : ''}" data-t="${k}"><span class="nav-ic" aria-hidden="true">${ic}</span>${v}</a>`).join('') +
    `<div class="nav-foot muted">LiteProbe v${esc(D.version)}</div>`;
  $$('#tabs .nav-i').forEach(t => t.onclick = e => {
    e.preventDefault(); if (tab === t.dataset.t) return;
    tab = t.dataset.t; history.replaceState(null, '', '#' + tab); renderNav(); render(); window.scrollTo(0, 0);
  });
  const on = $('#tabs .nav-i.on'); if (on && on.scrollIntoView) on.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}
function render() { ({ dashboard, nodes, groups, nets, services, pings, notify, site, security, audit, data: dataPage, settings })[tab](); }
async function load() {
  try { D = await api('/api/admin/data'); } catch (e) {
    $('#login').hidden = false; $('#app').hidden = true; $('#logoutBtn').hidden = true; return;
  }
  $('#login').hidden = true; $('#app').hidden = false; $('#logoutBtn').hidden = false;
  if (tab === 'alerts') tab = 'notify';
  if (!TABS.some(t => t[0] === tab)) tab = 'dashboard';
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
  if (n.auto_renew) t += '<span class="tag ok-t" title="到期后按计费周期自动顺延">自动续费</span>';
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
const selBox = n => `<input type="checkbox" class="nsel" data-nsel="${n.id}" ${SEL.has(n.id) ? 'checked' : ''} aria-label="选择 ${esc(n.name)}">`;
const nameHTML = n => `${selBox(n)}<span class="dot ${n.pending ? 'pend' : D.online[n.id] ? 'on' : ''}" title="${n.pending ? '待接入' : D.online[n.id] ? '在线' : '离线'}"></span><span class="flag">${flag(n.country || n.info.country)}</span><a class="nm" href="/node?id=${n.id}" title="${esc(n.name)}">${esc(n.name)}</a>`;
// ---- manual ordering (drag with pointer events — mouse, pen and touch — plus ↑ ↓ ⤒ buttons) ----
const nextSort = l => (l || []).reduce((m, x) => Math.max(m, (x.sort || 0) + 1), 0);
const bySort = (a, b) => (a.sort || 0) - (b.sort || 0);
const sortedGroups = () => D.groups.slice().sort(bySort);
const ordHTML = x => `<span class="ord"><button type="button" class="drag-h" data-drag="${x.id}" title="按住拖动排序" aria-label="拖动排序">⠿</button>` +
  `<button type="button" class="ob" data-mv="up" data-id="${x.id}" title="上移" aria-label="上移">↑</button><button type="button" class="ob" data-mv="down" data-id="${x.id}" title="下移" aria-label="下移">↓</button><button type="button" class="ob" data-mv="top" data-id="${x.id}" title="置顶" aria-label="置顶">⤒</button></span>`;
function moveIn(ids, id, how) {
  const i = ids.indexOf(id); if (i < 0) return false;
  const j = how === 'top' ? 0 : how === 'up' ? i - 1 : i + 1;
  if (j < 0 || j >= ids.length || j === i) return false;
  ids.splice(i, 1); ids.splice(j, 0, id); return true;
}
// full node order: groups in their order, nodes by sort inside each; one group's ids replaced by `ids`
function nodeOrder(gid, ids) {
  const all = (D.nodes || []).slice().sort(bySort), gs = sortedGroups(), known = new Set(gs.map(g => g.id));
  const out = [];
  for (const g of [...gs, { id: '' }]) {
    const own = all.filter(n => !n.pending && (g.id ? n.group_id === g.id : !known.has(n.group_id))).map(n => n.id);
    out.push(...(g.id === gid && ids ? ids : own));
  }
  return out.concat(all.filter(n => n.pending).map(n => n.id));
}
async function saveOrder(body) {
  try { await api('/api/admin/order', body); toast('顺序已保存'); } catch (e) { toast('保存失败：' + e.message); }
  await load();
}
function saveNodeOrder(id, box) {
  const sec = box.closest('.grp-sec'); if (!sec) return;
  saveOrder({ nodes: nodeOrder(sec.dataset.grp, $$(':scope > [data-oid]', box).map(e => e.dataset.oid)) });
}
function moveNode(id, how) {
  const n = D.nodes.find(x => x.id === id); if (!n) return;
  const known = D.groups.some(g => g.id === n.group_id), gid = known ? n.group_id : '';
  const ids = D.nodes.filter(x => !x.pending && (known ? x.group_id === gid : !D.groups.some(g => g.id === x.group_id))).sort(bySort).map(x => x.id);
  if (moveIn(ids, id, how)) saveOrder({ nodes: nodeOrder(gid, ids) });
}
const saveGroupOrder = ids => saveOrder({ groups: ids });
let DRAGGING = false;
function bindOrder(root, onDrop) {
  $$('[data-drag]', root).forEach(h => h.onpointerdown = e => {
    if (e.button > 0) return;
    const item = h.closest('[data-oid]'), box = item && item.parentElement; if (!box) return;
    e.preventDefault(); h.setPointerCapture(e.pointerId); DRAGGING = true;
    const ids = () => $$(':scope > [data-oid]', box).map(x => x.dataset.oid), before = ids().join();
    item.classList.add('dragging'); document.body.classList.add('is-dragging');
    let scroll = 0, timer = setInterval(() => scroll && window.scrollBy(0, scroll), 16);
    h.onpointermove = ev => {
      scroll = ev.clientY < 80 ? -10 : ev.clientY > innerHeight - 60 ? 10 : 0;
      const over = (document.elementFromPoint(ev.clientX, ev.clientY) || document.body).closest('[data-oid]');
      if (!over || over === item || over.parentElement !== box) return;
      // move the rows in between instead of the dragged row itself: detaching the
      // dragged row would drop its pointer capture (and end a touch drag)
      const kids = [...box.children], i = kids.indexOf(item), j = kids.indexOf(over);
      if (j > i) kids.slice(i + 1, j + 1).forEach(el => box.insertBefore(el, item));
      else kids.slice(j, i).reverse().forEach(el => box.insertBefore(el, item.nextSibling));
    };
    h.onpointerup = h.onpointercancel = () => {
      h.onpointermove = h.onpointerup = h.onpointercancel = null; clearInterval(timer); DRAGGING = false;
      item.classList.remove('dragging'); document.body.classList.remove('is-dragging');
      if (ids().join() !== before) onDrop(item.dataset.oid, box);
    };
  });
}
function nodes() {
  const all = (D.nodes || []).slice().sort((a, b) => a.sort - b.sort);
  for (const id of [...SEL]) if (!all.some(n => n.id === id)) SEL.delete(id);
  const list = all.filter(n => !n.pending), pend = all.filter(n => n.pending);
  const gs = sortedGroups(), known = new Set(gs.map(g => g.id));
  const secs = [...gs.map(g => [g, list.filter(n => n.group_id === g.id)]), [{ id: '', name: '未分组' }, list.filter(n => !known.has(n.group_id))]].filter(x => x[1].length);
  const on = list.filter(n => D.online[n.id]).length;
  const cols = [
    ['排序', ordHTML, 'c-ord'],
    ['名称', n => `<div class="cell-name">${nameHTML(n)}</div><div class="tags">${nodeTags(n)}</div>`, 'c-name'],
    ['分组', n => `<span class="tag">${esc(groupName(n.group_id))}</span>`, 'c-grp'],
    ['系统', n => `<span class="osv" title="${esc(osText(n))}">${osIcon(n.info.os)}<span>${esc(osInfo(n.info.os).short)}${n.info.arch ? ' · ' + esc(n.info.arch) : ''}</span></span>`, 'c-os'],
    ['版本', n => n.info.version ? 'v' + esc(n.info.version) : '-', 'c-ver'],
    ['IP', ipsHTML, 'c-ip'],
    ['状态', seenText, 'c-seen'],
  ];
  const card = n => ({
    title: `${nameHTML(n)}<span class="spacer"></span>${ordHTML(n)}`,
    sub: (n.info.os || n.info.arch ? `<span>${esc(osText(n))}</span>` : '') + (n.info.version ? `<span>v${esc(n.info.version)}</span>` : '') + `<span>${seenText(n)}</span>`,
    body: `<div class="tags">${nodeTags(n)}</div>` + (n.info.ipv4 || n.info.ipv6 ? `<details class="ips"><summary>IP 地址</summary>${ipsHTML(n)}</details>` : ''),
  });
  $('#pane').innerHTML = `<div class="phead"><div><h2>节点</h2><p class="muted">共 ${list.length} 台，在线 ${on} 台${pend.length ? `，<b class="warn">待接入 ${pend.length} 台</b>` : ''}。所有机器可以跑同一条「批量安装命令」：公网 IP 匹配到待接入节点就自动认领，否则按主机名新建。</p></div>
    <div class="phead-acts"><button class="btn" id="batchCmd">批量安装命令</button><button class="btn primary" id="addNode">+ 添加节点</button></div></div>` +
    batchBar() + (list.length ? `<p class="muted ord-tip">拖动 ⠿ 或用 ↑ ↓ ⤒ 调整顺序（在分组内），首页默认按此顺序显示；分组顺序在「分组」页调整。</p>` +
      secs.map(([g, ns]) => `<div class="grp-sec" data-grp="${esc(g.id)}">${secs.length > 1 || gs.length > 1 ? `<h3 class="stitle grp-t">${esc(g.name)} <span class="tag">${ns.length}</span></h3>` : ''}${rlist(ns, cols, card, nodeActs, '', n => `data-oid="${n.id}"`)}</div>`).join('')
      : empty(pend.length ? '还没有已接入的节点，在待接入节点的机器上运行批量安装命令' : '还没有节点，点「添加节点」生成安装命令')) +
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
  bindBatch();
  bindOrder($('#pane'), (id, box) => saveNodeOrder(id, box));
  $$('[data-mv]').forEach(b => b.onclick = () => moveNode(b.dataset.id, b.dataset.mv));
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
  ['name', '名称'], ['group_id', '分组', 'select', D.groups.map(g => [g.id, g.name])],
  ['country', '国家代码覆盖（如 HK，留空自动）'],
  ['expire', '到期日', 'date'], ['price', '价格（-1 = 免费）', 'number'], ['currency', '币种', 'select', Object.keys(CUR).map(k => [k, `${k} ${CUR[k]}`])],
  ['cycle', '计费周期（用于折算剩余价值）', 'select', [['', '-'], ...CYCLES.map(c => [c, cycleLabel(c)])]],
  ['labels', '配置标签（如 2C2G 40G）'],
  ['tags', '首页标签（分号分隔；末尾加 &lt;red&gt; &lt;green&gt; &lt;blue&gt; &lt;orange&gt; &lt;purple&gt; &lt;gray&gt; 等可设颜色；价格与剩余天数会自动显示）', 'text', { ph: '长期;免费/月<green>;500 Mbps<red>', wide: true }],
  ['public_remark', '公开备注（首页显示）', 'textarea'],
  ['remark', '私有备注（仅后台可见，不会公开）', 'textarea'],
  ['reset_day', '流量重置日（1-31）', 'number'], ['quota_gb', '月流量配额 GB（0=不限）', 'number'],
  ['mode', '流量计量', 'select', [['sum', '入+出'], ['max', '取大'], ['out', '仅出站'], ['in', '仅入站']]],
  ['offline_grace', '离线告警宽限（秒，0 = 按通知规则）', 'number'],
  ['hidden', '隐藏（仅登录可见）', 'check'], ['mute', '告警静音', 'check'], ['no_update', '禁止自动更新', 'check'], ['auto_renew', '自动续费（到期后按计费周期顺延到期日）', 'check'],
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
    (n.id ? `<label class="chk"><input type="checkbox" id="resetTraffic"><span>清零本期流量（当前 ↑ ${fmtTraffic(n.traffic.out)} · ↓ ${fmtTraffic(n.traffic.in)}）</span></label>` : '') + '</div>',
    async root => {
      const o = readForm(root, NODE_FIELDS(), { id: n.id, sort: n.sort ?? nextSort(D.nodes) });
      if (n.pending) o.claim_ips = readForm(root, claimF).claim_ips_text.split(/[\s,，;；]+/).filter(Boolean);
      o.nets_override = $('#ovChk', root).checked ? readNets($('#ovBox', root)) : [];
      if ($('#resetTraffic', root) && $('#resetTraffic', root).checked) o.traffic = { period_start: -1 };
      await act('/api/admin/node', o);
    });
  $('#ovChk').onchange = e => $('#ovBox').hidden = !e.target.checked;
}

// ---- groups ----
function groups() {
  const gs = sortedGroups();
  $('#pane').innerHTML = pageHead('分组', '首页按分组筛选，默认按这里的顺序显示（拖动 ⠿ 或用 ↑ ↓ ⤒ 调整）；每个分组有一条注册命令，可批量安装 Agent。', ['addGroup', '+ 添加分组']) +
    `<div class="grp-list">${gs.map(g => `<div data-oid="${g.id}">` + sect(`${ordHTML(g)}${esc(g.name)} <span class="tag">${D.nodes.filter(n => n.group_id === g.id).length} 个节点</span>`, '',
      `<label>批量安装（自动注册到此分组，节点名取主机名）</label><pre>${esc(installCmd(g.reg_token))}</pre>`,
      `<button class="btn sm primary" data-copy="${esc(installCmd(g.reg_token))}">复制命令</button><button class="btn sm" data-edit="${g.id}">编辑</button><button class="btn sm" data-reset="${g.id}">重置注册 token</button><button class="btn sm danger" data-del="${g.id}">删除</button>`) + '</div>').join('')}</div>`;
  bindOrder($('#pane'), (id, box) => saveGroupOrder($$(':scope > [data-oid]', box).map(e => e.dataset.oid)));
  $$('[data-mv]').forEach(b => b.onclick = () => { const ids = gs.map(g => g.id); if (moveIn(ids, b.dataset.id, b.dataset.mv)) saveGroupOrder(ids); });
  const F = [['name', '名称']];
  $('#addGroup').onclick = () => dialog('添加分组', formHTML(F, {}), r => act('/api/admin/group', readForm(r, F, { sort: nextSort(D.groups) })));
  $$('[data-edit]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.edit); dialog('编辑分组', formHTML(F, g), r => act('/api/admin/group', readForm(r, F, { id: g.id, sort: g.sort }))); });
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

// ---- settings ----
const SET_SECTIONS = [
  ['站点', '站点描述、私有站点与分享链接在「站点」页。', [['site_title', '站点标题'], ['base_url', '公开访问地址（用于安装命令，留空自动识别）', 'text', { ph: 'https://probe.example.com' }], ['timezone', '时区（流量重置/到期计算）']]],
  ['Agent', '', [['report_interval', 'Agent 上报间隔（秒）', 'number'], ['auto_update', 'Agent 自动更新', 'check'], ['geo_lookup', '自动识别国家/地区并显示国旗（调用 ip-api.com / country.is / ipinfo.io；节点里手动填写的国家代码优先）', 'check']]],
  ['公开 API', '只读 JSON：<code>/api/v1/nodes</code>、<code>/api/v1/nodes/{id}</code>、<code>/api/v1/nodes/{id}/history?range=24h|7d|30d</code>、<code>/api/v1/services</code>。设置了 Token 时需带 <code>?token=</code> 或 <code>Authorization: Bearer</code>。不包含 IP 与隐藏节点。', [['api_token', '公开 API Token（留空则 /api/v1 无需 token）']]],
];
const SET_FIELDS = SET_SECTIONS.flatMap(s => s[2]);
function settings() {
  $('#pane').innerHTML = pageHead('设置', `当前版本 v${esc(D.version)}`) +
    `<div id="setForm">${SET_SECTIONS.map(([t, d, f]) => sect(t, d, formHTML(f, D.settings))).join('')}</div>
    <div class="savebar"><button class="btn primary" id="saveSet">保存设置</button></div>` +
    backupSect() + komariSect();
  $('#saveSet').onclick = () => act('/api/admin/settings', readForm($('#setForm'), SET_FIELDS));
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

// ---- shared bits for the v0.2.1 pages ----
const tmFull = ts => ts ? new Date(ts * 1000).toLocaleString('zh-CN', { hour12: false }) : '-';
const pctBar = (v, cls) => `<span class="mbar"><i class="${cls || lvl(v, 70, 90)}" style="width:${Math.max(0, Math.min(100, v)).toFixed(1)}%"></i></span>`;
const nodeLink = (id, name, cc) => `<a class="rk-name" href="/node?id=${encodeURIComponent(id)}" title="${esc(name)}"><span class="flag">${flag(cc)}</span><span class="nm">${esc(name)}</span></a>`;
function download(name, text, type = 'text/plain') {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: type + ';charset=utf-8' })); a.download = name;
  document.body.appendChild(a); a.click(); setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 500);
}
const EVENT_KINDS = { offline: '上下线', cpu: 'CPU', mem: '内存', disk: '硬盘', loss: '丢包', latency: '延迟', net: '线路', traffic: '流量', renew: '到期', service: '服务', ssl: '证书', test: '测试' };
const evList = evs => evs.length ? `<div class="evs">${evs.map(e => `<div class="ev ev-${esc(e.state)}"><div class="ev-h"><span class="tag ${e.state === 'resolved' ? 'ok-t' : e.state ? 'bad' : ''}">${esc(EVENT_KINDS[e.kind] || e.kind)}</span><b>${esc(e.title)}</b><span class="spacer"></span><span class="muted num">${tmFull(e.time)}</span></div>${e.message ? `<div class="ev-m">${esc(e.message)}</div>` : ''}</div>`).join('')}</div>` : empty('暂无告警');

// ---- dashboard ----
let DASH = null;
async function dashboard(quiet) {
  if (!quiet) $('#pane').innerHTML = pageHead('仪表盘', '节点状态、到期、流量与线路质量一览，每 10 秒刷新。') + '<div class="card empty muted">加载中…</div>';
  try { DASH = await api('/api/admin/dashboard'); } catch (e) { if (!quiet) $('#pane').innerHTML = pageHead('仪表盘') + `<div class="card bad">${esc(e.message)}</div>`; return; }
  if (tab !== 'dashboard') return;
  const d = DASH;
  const exp7 = (d.expiring || []).filter(x => x.days <= 7), exp30 = d.expiring || [];
  const stat = (label, v, cls, sub, href) => `<a class="stat ${cls || ''}" ${href ? `href="${href}"` : ''}><span class="stat-l">${label}</span><b class="num">${v}</b>${sub ? `<span class="stat-s">${sub}</span>` : ''}</a>`;
  const rank = (list, fmt, bar) => list && list.length ? `<div class="rank">${list.map((x, i) => `<div class="rk"><span class="rk-i num">${i + 1}</span>${nodeLink(x.id, x.name, x.country)}${bar ? pctBar(x.value) : ''}<span class="rk-v num">${fmt(x.value)}</span></div>`).join('')}</div>` : '<div class="muted dz">暂无数据</div>';
  const expRow = x => `<div class="rk">${nodeLink(x.id, x.name, x.country)}<span class="rk-x">${x.auto_renew ? '<span class="tag ok-t">自动续费</span>' : ''}${x.price > 0 ? `<span class="muted num">${esc(moneyStr(x, x.price))}${x.cycle ? '/' + esc(normCycle(x.cycle)) : ''}</span>` : ''}</span><span class="rk-v num ${x.days < 0 ? 'bad' : x.days <= 7 ? 'warn' : ''}">${x.days < 0 ? '已过期 ' + (-x.days) + ' 天' : x.days === 0 ? '今天到期' : x.days + ' 天'}</span></div>`;
  const nets = (d.nets || []).map(x => `<div class="rk">${nodeLink(x.id, x.name, x.country)}<span class="tag">${esc(x.line || x.key)}</span><span class="rk-v num"><span class="${latLvl(x.avg)}">${x.avg < 0 ? '超时' : Math.round(x.avg) + 'ms'}</span> · <span class="${lossLvl(x.loss)}">${(+x.loss).toFixed(0)}%</span></span></div>`).join('');
  $('#pane').innerHTML = pageHead('仪表盘', '节点状态、到期、流量与线路质量一览，每 10 秒刷新。') +
    `<div class="stats">
      ${stat('在线', d.online, 'ok', d.total ? Math.round(d.online * 100 / d.total) + '%' : '', '#nodes')}
      ${stat('离线', d.offline, d.offline ? 'bad' : '', '', '#nodes')}
      ${stat('待接入', d.pending, d.pending ? 'warn' : '', '', '#nodes')}
      ${stat('总数', d.total, '', d.hidden ? `隐藏 ${d.hidden}` : '', '#nodes')}
      ${stat('7 天内到期', exp7.length, exp7.length ? 'warn' : '', `30 天内 ${exp30.length}`)}
      ${stat('24h 流量', fmtBytes(d.traffic_in + d.traffic_out, 1), '', `↑ ${fmtTraffic(d.traffic_out)} · ↓ ${fmtTraffic(d.traffic_in)}`)}
    </div>
    <div class="dash">
      <section class="card dz-card"><h3>即将到期 <span class="muted">30 天内</span></h3>${exp30.length ? `<div class="rank">${exp30.map(expRow).join('')}</div>` : '<div class="muted dz">30 天内没有到期的节点</div>'}</section>
      <section class="card dz-card"><h3>三网最差线路 <span class="muted">丢包优先</span></h3>${nets ? `<div class="rank">${nets}</div>` : '<div class="muted dz">暂无数据</div>'}</section>
      <section class="card dz-card"><h3>CPU Top 5</h3>${rank(d.cpu_top, v => v.toFixed(1) + '%', true)}</section>
      <section class="card dz-card"><h3>内存 Top 5</h3>${rank(d.mem_top, v => v.toFixed(1) + '%', true)}</section>
      <section class="card dz-card"><h3>24h 流量 Top 5</h3>${rank(d.traffic_top, v => fmtBytes(v, 1), false)}</section>
      <section class="card dz-card"><h3>最近告警</h3>${(d.events || []).length ? `<div class="rank">${d.events.slice().reverse().map(e => `<div class="rk rk-ev"><span class="tag ${e.state === 'resolved' ? 'ok-t' : 'bad'}">${esc(EVENT_KINDS[e.kind] || e.kind)}</span><span class="rk-msg" title="${esc(e.message)}">${esc(e.message || e.title)}</span><span class="rk-v muted num">${fmtAgo(e.time)}</span></div>`).join('')}</div>` : '<div class="muted dz">暂无告警</div>'}</section>
    </div>`;
}

// ---- nodes: batch actions ----
function batchBar() {
  return `<div class="batchbar card" id="batchBar"><label class="chk"><input type="checkbox" id="selAll"><span>全选</span></label><b class="num" id="selN"></b>
    <div class="bb-acts" id="bbActs"><select id="bbGroup" aria-label="移动到分组"><option value="">移动到分组…</option>${D.groups.map(g => `<option value="${esc(g.id)}">${esc(g.name)}</option>`).join('')}</select>
    <button class="btn sm" data-op="hide">隐藏</button><button class="btn sm" data-op="unhide">取消隐藏</button><button class="btn sm" data-op="mute">静音</button><button class="btn sm" data-op="unmute">取消静音</button>
    <button class="btn sm" data-op="renew_on">开启自动续费</button><button class="btn sm" data-op="renew_off">关闭自动续费</button><button class="btn sm" data-op="export">导出 CSV</button><button class="btn sm danger" data-op="delete">删除</button>
    <button class="btn sm ghost" id="bbClear">取消选择</button></div></div>`;
}
function syncSel() {
  const ids = (D.nodes || []).map(n => n.id);
  $$('[data-nsel]').forEach(c => c.checked = SEL.has(c.dataset.nsel));
  $('#selN').textContent = SEL.size ? `已选 ${SEL.size} 台` : '多选节点可批量操作';
  $('#bbActs').hidden = !SEL.size;
  $('#selAll').checked = SEL.size > 0 && ids.every(id => SEL.has(id));
  $('#selAll').indeterminate = SEL.size > 0 && !$('#selAll').checked;
}
const CSV_COLS = [['name', '名称'], ['group', '分组'], ['country', '国家'], ['online', '在线'], ['pending', '待接入'], ['hidden', '隐藏'], ['mute', '静音'], ['os', '系统'], ['arch', '架构'],
  ['ipv4', 'IPv4'], ['ipv6', 'IPv6'], ['version', 'Agent 版本'], ['expire', '到期'], ['auto_renew', '自动续费'], ['price', '价格'], ['currency', '币种'], ['cycle', '周期'], ['quota_gb', '流量配额GB'],
  ['labels', '配置'], ['tags', '标签'], ['public_remark', '公开备注'], ['remark', '私有备注']];
function toCSV(rows) {
  const cell = v => { v = typeof v === 'boolean' ? (v ? '是' : '否') : String(v ?? ''); return /[",\n\r]/.test(v) || /^[=+\-@]/.test(v) ? '"' + v.replace(/^([=+\-@])/, "'$1").replace(/"/g, '""') + '"' : v; };
  return '\ufeff' + [CSV_COLS.map(c => c[1]).join(','), ...rows.map(r => CSV_COLS.map(c => cell(r[c[0]])).join(','))].join('\r\n');
}
async function batch(op, extra = {}) {
  const ids = [...SEL];
  if (!ids.length) return;
  if (op === 'delete' && !confirm(`确定删除选中的 ${ids.length} 个节点？历史数据也会删除，无法撤销。`)) return;
  try {
    const r = await api('/api/admin/nodes/batch', { ids, op, ...extra });
    if (op === 'export') { download(`liteprobe-nodes-${new Date().toISOString().slice(0, 10)}.csv`, toCSV(r.nodes), 'text/csv'); toast(`已导出 ${r.nodes.length} 个节点`); return; }
    if (op === 'delete') SEL.clear();
    toast(`已处理 ${r.count} 个节点`); await load();
  } catch (e) { toast('失败：' + e.message); }
}
function bindBatch() {
  $$('[data-nsel]').forEach(c => c.onchange = () => { c.checked ? SEL.add(c.dataset.nsel) : SEL.delete(c.dataset.nsel); syncSel(); });
  $('#selAll').onchange = e => { (D.nodes || []).forEach(n => e.target.checked ? SEL.add(n.id) : SEL.delete(n.id)); syncSel(); };
  $('#bbClear').onclick = () => { SEL.clear(); syncSel(); };
  $('#bbGroup').onchange = e => { if (e.target.value) batch('move', { group_id: e.target.value }); };
  $$('#bbActs [data-op]').forEach(b => b.onclick = () => batch(b.dataset.op));
  syncSel();
}

// ---- notifications ----
const RULES = [
  ['offline', '上下线', '离线超过', '秒', false, '节点断开超过该时长发送离线通知，回来时发送恢复；节点可单独设置宽限秒数'],
  ['cpu', 'CPU', '使用率 ≥', '%', true], ['mem', '内存', '使用率 ≥', '%', true], ['disk', '硬盘', '使用率 ≥', '%', true],
  ['loss', '三网丢包', '丢包率 ≥', '%', true], ['latency', '三网延迟', '平均延迟 ≥', 'ms', true],
  ['traffic', '流量配额', '本月已用 ≥', '%', false, '仅对设置了月流量配额的节点生效'], ['renew', '到期提醒', '到期前', '天', false, '每天最多提醒一次'],
  ['service', '服务故障', '连续失败', '次', false], ['ssl', 'SSL 证书', '到期前', '天', false, '每天最多提醒一次'],
];
const CH_TYPES = {
  telegram: ['Telegram', [['token', 'Bot Token', 'password'], ['chat', 'Chat ID']]],
  webhook: ['Webhook', [['url', 'URL（POST JSON：event / title / text）', 'text', { wide: true }]]],
  bark: ['Bark', [['token', 'Device Key', 'password'], ['url', '服务器（留空用 https://api.day.app）']]],
  smtp: ['邮件 SMTP', [['host', 'SMTP 服务器'], ['port', '端口（留空按加密方式 587/465/25）', 'number'], ['tls', '加密', 'select', [['starttls', 'STARTTLS'], ['ssl', 'SSL/TLS'], ['none', '不加密']]],
    ['user', '用户名'], ['pass', '密码 / 授权码', 'password'], ['from', '发件人（留空同用户名）'], ['to', '收件人（多个用逗号分隔）', 'text', { wide: true }]]],
  wecom: ['企业微信', [['url', '群机器人 Webhook 地址', 'text', { wide: true }]]],
  dingtalk: ['钉钉', [['url', '机器人 Webhook 地址', 'text', { wide: true }], ['secret', '加签密钥（可选）', 'password']]],
  feishu: ['飞书', [['url', '机器人 Webhook 地址', 'text', { wide: true }], ['secret', '签名校验密钥（可选）', 'password']]],
};
const TPL_VARS = [['title', '标题（🔴 告警 / 🟢 恢复）'], ['message', '事件内容'], ['node', '节点名'], ['kind', '类型'], ['state', '状态'], ['site', '站点标题'], ['time', '时间']];
let AL = null;
function renderTpl(tpl, e) { return tpl.replace(/\{\{(\w+)\}\}/g, (m, k) => k in e ? e[k] : m); }
function chanSummary(c) {
  if (c.type === 'smtp') return [c.host, c.to].filter(Boolean).join(' → ');
  if (c.type === 'telegram') return c.chat ? 'Chat ' + c.chat : '';
  if (c.url) { try { return new URL(c.url).host; } catch (e) { return ''; } }
  return c.type === 'bark' ? 'api.day.app' : '';
}
function notify() {
  AL = JSON.parse(JSON.stringify(D.settings.alert || {}));
  AL.channels = AL.channels || []; AL.rules = AL.rules || {};
  const chans = AL.channels;
  const ruleRow = ([k, label, cond, unit, dur, hint]) => {
    const r = AL.rules[k] || {};
    return `<div class="rule ${r.enabled ? '' : 'off'}" data-rule="${k}">
      <label class="chk rule-n"><input type="checkbox" name="enabled" ${r.enabled ? 'checked' : ''}><span><b>${label}</b>${hint ? `<small class="muted">${hint}</small>` : ''}</span></label>
      <div class="rule-c"><span class="muted">${cond}</span><input name="threshold" type="number" step="any" inputmode="decimal" value="${esc(r.threshold ?? '')}" aria-label="${label}阈值"><span class="muted">${unit}</span></div>
      <div class="rule-c">${dur ? `<span class="muted">持续</span><input name="minutes" type="number" inputmode="numeric" value="${esc(r.minutes ?? 0)}" aria-label="${label}持续分钟"><span class="muted">分钟</span>` : '<span class="muted">—</span>'}</div>
      <div class="rule-ch">${chans.length ? chans.map(c => `<label class="chip"><input type="checkbox" name="ch" value="${esc(c.id)}" ${(r.channels || []).includes(c.id) ? 'checked' : ''}><span>${esc(c.name)}</span></label>`).join('') : '<span class="muted">先添加渠道</span>'}</div>
      <label class="chk rule-r"><input type="checkbox" name="recover" ${r.no_recover ? '' : 'checked'}><span>恢复通知</span></label>
    </div>`;
  };
  $('#pane').innerHTML = pageHead('通知', '按事件设置阈值、持续时间和发送渠道；单个节点可在「节点 → 编辑」里静音或设置离线宽限。') +
    sect('总开关', '', `<div class="form" id="alGlobal">${fieldHTML(['cooldown_min', '仍在告警时重复提醒间隔（分钟，0 = 不重复）', 'number'], AL.cooldown_min)}</div>
      <div class="chks">${fieldHTML(['enabled', '启用通知', 'check'], AL.enabled)}</div>`) +
    sect('通知渠道', '每个渠道可单独测试；规则不选渠道时发送到全部已启用渠道。',
      chans.length ? `<div class="chans">${chans.map(c => `<div class="chan ${c.enabled ? '' : 'off'}"><span class="tag">${esc((CH_TYPES[c.type] || [c.type])[0])}</span><b class="nm">${esc(c.name)}</b><span class="muted trunc">${esc(chanSummary(c))}</span>${c.enabled ? '' : '<span class="tag">已停用</span>'}<span class="spacer"></span>
        <span class="acts"><button class="btn sm" data-test="${esc(c.id)}">测试</button><button class="btn sm" data-chedit="${esc(c.id)}">编辑</button><button class="btn sm danger" data-chdel="${esc(c.id)}">删除</button></span></div>`).join('')}</div>` : '<p class="muted">还没有通知渠道。</p>',
      `<button class="btn primary" id="addChan">+ 添加渠道</button>`) +
    sect('事件规则', '阈值、持续时间与渠道。资源和三网规则需在持续时间内一直超过阈值才发送，避免抖动误报。',
      `<div class="rules" id="rules"><div class="rule rule-head"><span>事件</span><span>阈值</span><span>持续</span><span>渠道（不选 = 全部）</span><span>恢复</span></div>${RULES.map(ruleRow).join('')}</div>`) +
    sect('消息模板', '可用变量：' + TPL_VARS.map(([k, v]) => `<code title="${v}">{{${k}}}</code>`).join(' '),
      `<div class="form" id="alTpl"><div class="fld wide"><label>标题</label><input name="title_tpl" value="${esc(AL.title_tpl || '')}"></div>
       <div class="fld wide"><label>正文</label><textarea name="body_tpl" rows="3">${esc(AL.body_tpl || '')}</textarea></div></div>
       <div class="tpl-prev"><div class="muted">预览</div><pre id="tplPrev"></pre></div>`) +
    `<div class="savebar"><button class="btn primary" id="saveAlert">保存通知设置</button></div>
    <div class="section"><h3 class="stitle">最近通知</h3>${evList((D.events || []).slice().reverse())}</div>`;
  const prev = () => {
    const e = { title: '🔴 告警', message: '[示例节点] CPU 使用率 95% ≥ 90%（持续 5 分钟）', node: '示例节点', kind: 'CPU', state: '告警', site: D.settings.site_title || 'LiteProbe', time: new Date().toLocaleString('zh-CN', { hour12: false }) };
    $('#tplPrev').textContent = renderTpl($('[name=title_tpl]').value, e) + '\n' + renderTpl($('[name=body_tpl]').value, e);
  };
  $('#alTpl').oninput = prev; prev();
  $$('.rule[data-rule] [name=enabled]').forEach(c => c.onchange = () => c.closest('.rule').classList.toggle('off', !c.checked));
  $('#saveAlert').onclick = () => saveAlert('已保存');
  $('#addChan').onclick = () => editChan({ type: 'telegram', enabled: true });
  $$('[data-chedit]').forEach(b => b.onclick = () => editChan(chans.find(c => c.id === b.dataset.chedit)));
  $$('[data-chdel]').forEach(b => b.onclick = () => { if (!confirm('删除该渠道？')) return; AL.channels = chans.filter(c => c.id !== b.dataset.chdel); saveAlert('已删除'); });
  $$('[data-test]').forEach(b => b.onclick = async () => {
    b.disabled = true;
    try { await api('/api/admin/alert/test', { channel: b.dataset.test }); toast('测试消息已发送'); } catch (e) { toast('发送失败：' + e.message); }
    b.disabled = false;
  });
}
function readAlert() {
  const a = { ...AL, ...readForm($('#alGlobal'), [['cooldown_min', '', 'number']]), enabled: $('[name=enabled]', $('#alGlobal').parentElement).checked };
  Object.assign(a, readForm($('#alTpl'), [['title_tpl'], ['body_tpl']]));
  a.rules = {};
  $$('.rule[data-rule]').forEach(el => {
    const k = el.dataset.rule;
    a.rules[k] = { enabled: $('[name=enabled]', el).checked, threshold: +$('[name=threshold]', el).value || 0, minutes: $('[name=minutes]', el) ? +$('[name=minutes]', el).value || 0 : 0,
      channels: $$('[name=ch]:checked', el).map(c => c.value), no_recover: !$('[name=recover]', el).checked };
  });
  return a;
}
async function saveAlert(msg) { await act('/api/admin/settings', { alert: readAlert() }, msg); }
function chanFields(type) { return [['name', '名称'], ...(CH_TYPES[type] || [, []])[1]]; }
function editChan(c) {
  c = { ...c };
  const body = () => `<div class="form"><div class="fld"><label>类型</label><select id="chType">${Object.entries(CH_TYPES).map(([k, v]) => `<option value="${k}" ${k === c.type ? 'selected' : ''}>${v[0]}</option>`).join('')}</select></div></div>
    <div id="chF">${formHTML(chanFields(c.type), c)}</div><div class="chks">${fieldHTML(['enabled', '启用', 'check'], c.enabled)}</div>
    <div class="acts"><button type="button" class="btn" id="chTest">用当前填写发送测试</button><span id="chTestRes" class="muted"></span></div>`;
  dialog(c.id ? '编辑渠道' : '添加渠道', body(), async root => {
    const o = { ...c, ...readForm(root, chanFields(c.type)), type: c.type, enabled: $('[name=enabled]', root).checked };
    if (!o.name) o.name = CH_TYPES[o.type][0];
    if (c.id) AL.channels = AL.channels.map(x => x.id === c.id ? o : x); else AL.channels.push(o);
    await saveAlert('渠道已保存');
  });
  const bind = () => {
    $('#chType').onchange = e => { Object.assign(c, readForm($('#dlgBody'), chanFields(c.type))); c.type = e.target.value; $('#chF').innerHTML = formHTML(chanFields(c.type), c); };
    $('#chTest').onclick = async () => {
      const o = { ...c, ...readForm($('#dlgBody'), chanFields(c.type)), type: c.type };
      $('#chTestRes').textContent = '发送中…';
      try { await api('/api/admin/alert/test', { ch: o }); $('#chTestRes').innerHTML = '<span class="ok">✓ 已发送</span>'; } catch (e) { $('#chTestRes').innerHTML = `<span class="bad">${esc(e.message)}</span>`; }
    };
  };
  bind();
}

// ---- site ----
const SITE_FIELDS = [['site_title', '站点标题'], ['site_desc', '站点描述（搜索引擎与分享卡片显示）', 'text', { wide: true }],
  ['favicon', '网站图标 URL（https:// 或 /path，留空用默认）', 'text', { wide: true, ph: 'https://example.com/favicon.png' }],
  ['header_html', '自定义 Header HTML（插入公开页面顶部）', 'textarea'], ['footer_html', '自定义 Footer HTML（插入公开页面底部，可放备案号、统计代码）', 'textarea']];
function site() {
  const st = D.settings, now = Date.now() / 1000;
  const shares = (st.shares || []).filter(s => !s.expires || s.expires > now);
  const shareURL = s => `${D.base_url}/?share=${encodeURIComponent(s.token)}`;
  $('#pane').innerHTML = pageHead('站点', '公开页面的外观与访问控制。公开页面与公开接口从不显示 IP。') +
    sect('外观', '', `<div id="siteForm">${formHTML(SITE_FIELDS, st)}</div>`, '<button class="btn primary" id="saveSite">保存</button>') +
    sect('访问控制', '私有站点：首页、节点页和公开接口都需要登录或分享链接；公开 API 设置了 Token 时仍可凭 Token 访问。',
      `<label class="chk big"><input type="checkbox" id="privChk" ${st.private ? 'checked' : ''}><span>私有站点${st.private ? ' <span class="tag warn">已开启</span>' : ''}</span></label>`) +
    sect('分享链接', '给不登录的人临时查看私有站点（只读，权限与公开访客相同）。到期或撤销后立即失效。',
      shares.length ? `<div class="shares">${shares.map(s => `<div class="share"><div class="share-h"><b>${esc(s.name || '未命名')}</b><span class="muted">${s.expires ? '有效至 ' + tmFull(s.expires) : '永久有效'}</span><span class="muted">创建于 ${tmFull(s.created)}</span></div>
        <div class="share-u"><code class="trunc">${esc(shareURL(s))}</code><span class="acts"><button class="btn sm" data-scopy="${esc(shareURL(s))}">复制</button><button class="btn sm danger" data-sdel="${esc(s.token)}">撤销</button></span></div></div>`).join('')}</div>`
        : '<p class="muted">还没有分享链接。</p>', '<button class="btn primary" id="addShare">+ 创建分享链接</button>');
  $('#saveSite').onclick = () => act('/api/admin/settings', readForm($('#siteForm'), SITE_FIELDS));
  $('#privChk').onchange = e => {
    if (e.target.checked && !confirm('开启后未登录的访客将无法查看首页和节点页，确定开启私有站点？')) { e.target.checked = false; return; }
    act('/api/admin/settings', { private: e.target.checked }, e.target.checked ? '已开启私有站点' : '已关闭私有站点');
  };
  $$('[data-scopy]').forEach(b => b.onclick = () => copy(b.dataset.scopy));
  $$('[data-sdel]').forEach(b => b.onclick = () => confirm('撤销后该链接立即失效，继续？') && act('/api/admin/share/delete', { token: b.dataset.sdel }, '已撤销'));
  $('#addShare').onclick = () => dialog('创建分享链接', `<div class="form"><div class="fld"><label>名称（备注给谁）</label><input name="name" maxlength="50"></div>
    <div class="fld"><label>有效期</label><select name="hours"><option value="1">1 小时</option><option value="24" selected>1 天</option><option value="168">7 天</option><option value="720">30 天</option><option value="0">永久</option></select></div></div>
    ${st.private ? '' : '<p class="warn">当前站点是公开的，分享链接只在开启私有站点后才有意义。</p>'}`, async root => {
    try {
      const r = await api('/api/admin/share', { name: $('[name=name]', root).value.trim(), hours: +$('[name=hours]', root).value });
      copy(r.url); await load();
    } catch (e) { toast('失败：' + e.message); }
  }, '创建并复制');
}

// ---- account security ----
function uaShort(ua) {
  if (!ua) return '未知设备';
  const b = /Edg\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : /curl|Go-http|python/i.test(ua) ? '脚本' : '浏览器';
  const o = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Windows/.test(ua) ? 'Windows' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : '';
  return b + (o ? ' · ' + o : '');
}
async function security() {
  const st = D.settings;
  $('#pane').innerHTML = pageHead('账号安全', '管理员密码、两步验证与登录设备。忘记密码或丢失验证器时，可在服务器上执行 <code>liteprobe passwd --data 数据目录 --password 新密码 --reset-2fa</code>（先停止服务）。') +
    sect('修改密码', '需要输入当前密码；修改后其他设备会退出登录，本设备保持登录。', `<div class="form" id="pwForm">
      <div class="fld"><label>当前密码</label><input type="password" name="old" autocomplete="current-password"></div>
      <div class="fld"><label>新密码（至少 8 位）</label><input type="password" name="new" autocomplete="new-password"></div>
      <div class="fld"><label>再次输入新密码</label><input type="password" name="new2" autocomplete="new-password"></div></div>`, '<button class="btn primary" id="savePw">修改密码</button>') +
    sect(`两步验证 ${st.totp_enabled ? '<span class="tag ok-t">已开启</span>' : '<span class="tag">未开启</span>'}`, '登录时除密码外还需输入验证器 App（Google Authenticator、1Password、Authy 等）生成的 6 位动态码。',
      st.totp_enabled ? `<p>剩余备用码 <b class="num">${st.totp_backup_left}</b> 个${st.totp_backup_left <= 3 ? ' <span class="warn">（快用完了，关闭后重新开启可生成新的备用码）</span>' : ''}。</p>` : '<div id="totpBox"></div>',
      st.totp_enabled ? '<button class="btn danger" id="totpOff">关闭两步验证</button>' : '<button class="btn primary" id="totpOn">开启两步验证</button>') +
    sect('登录会话', '每次登录生成一个会话，7 天有效。不认识的设备可以立即撤销。', '<div id="sessBox" class="muted">加载中…</div>', '<button class="btn danger" id="revokeOthers">退出其他所有设备</button>');
  $('#savePw').onclick = async () => {
    const f = $('#pwForm'), o = $('[name=old]', f).value, n = $('[name=new]', f).value;
    if (n !== $('[name=new2]', f).value) { toast('两次输入的新密码不一致'); return; }
    try { const r = await api('/api/admin/password', { old: o, new: n }); toast(`密码已修改${r.revoked ? `，已退出其他 ${r.revoked} 个设备` : ''}`); security(); } catch (e) { toast('失败：' + e.message); }
  };
  if ($('#totpOn')) $('#totpOn').onclick = totpSetup;
  if ($('#totpOff')) $('#totpOff').onclick = () => dialog('关闭两步验证', '<div class="form"><div class="fld wide"><label>输入管理员密码确认</label><input type="password" name="password" autocomplete="current-password"></div></div>',
    root => act('/api/admin/totp/disable', { password: $('[name=password]', root).value }, '两步验证已关闭'), '关闭');
  $('#revokeOthers').onclick = async () => { if (!confirm('退出除本设备外的所有登录？')) return; const r = await api('/api/admin/sessions/revoke', { all: true }).catch(e => (toast('失败：' + e.message), null)); if (r) { toast(`已退出 ${r.revoked} 个设备`); loadSessions(); } };
  loadSessions();
}
async function loadSessions() {
  const box = $('#sessBox'); if (!box) return;
  let r; try { r = await api('/api/admin/sessions'); } catch (e) { box.textContent = e.message; return; }
  box.classList.remove('muted');
  box.innerHTML = `<div class="sess">${(r.sessions || []).map(s => `<div class="ses ${s.current ? 'cur' : ''}"><div class="ses-h"><b>${esc(uaShort(s.ua))}</b>${s.current ? '<span class="tag ok-t">本设备</span>' : ''}<span class="muted num">${esc(s.ip || '-')}</span></div>
    <div class="ses-m muted"><span>登录 ${tmFull(s.created)}</span><span>最近活动 ${fmtAgo(s.last_seen)}</span></div><div class="ses-ua muted" title="${esc(s.ua)}">${esc(s.ua || '')}</div>
    ${s.current ? '' : `<button class="btn sm danger" data-revoke="${esc(s.id)}">撤销</button>`}</div>`).join('')}</div>`;
  $$('[data-revoke]').forEach(b => b.onclick = async () => { await api('/api/admin/sessions/revoke', { id: b.dataset.revoke }).catch(e => toast('失败：' + e.message)); toast('已撤销'); loadSessions(); });
}
async function totpSetup() {
  let r; try { r = await api('/api/admin/totp/setup', {}); } catch (e) { toast('失败：' + e.message); return; }
  $('#totpOn').hidden = true;
  $('#totpBox').innerHTML = `<div class="totp"><img class="qr" src="/api/admin/totp/qr.png?t=${Date.now()}" alt="两步验证二维码" width="196" height="196">
    <div class="totp-s"><ol class="tight"><li>用验证器 App 扫描二维码，或手动输入密钥：<br><code class="secret">${esc(r.secret.replace(/(.{4})/g, '$1 ').trim())}</code> <button class="btn sm" id="cpSec">复制</button></li>
    <li>输入 App 显示的 6 位验证码完成开启：</li></ol>
    <div class="row"><input id="totpCode" inputmode="numeric" autocomplete="one-time-code" maxlength="6" placeholder="123456" aria-label="验证码"><button class="btn primary" id="totpEnable">确认开启</button></div></div></div>`;
  $('#cpSec').onclick = () => copy(r.secret);
  $('#totpCode').focus();
  $('#totpEnable').onclick = async () => {
    try {
      const x = await api('/api/admin/totp/enable', { code: $('#totpCode').value });
      const txt = 'LiteProbe 两步验证备用码（每个只能用一次）\n' + x.backup_codes.join('\n') + '\n';
      $('#totpBox').innerHTML = `<div class="codes-box"><p><b class="ok">✓ 两步验证已开启。</b>请保存下面 10 个备用码，手机丢失时可代替动态码登录，每个只能用一次。此处只显示这一次。</p>
        <div class="codes num">${x.backup_codes.map(c => `<code>${esc(c)}</code>`).join('')}</div>
        <div class="acts"><button class="btn" id="cpCodes">复制</button><button class="btn" id="dlCodes">下载 .txt</button><button class="btn primary" id="codesDone">我已保存</button></div></div>`;
      $('#cpCodes').onclick = () => copy(txt);
      $('#dlCodes').onclick = () => download('liteprobe-backup-codes.txt', txt);
      $('#codesDone').onclick = () => load();
    } catch (e) { toast(e.message); }
  };
}

// ---- audit log ----
const AUDIT_ACTIONS = { login: '登录', login_fail: '登录失败', logout: '退出', password: '修改密码', settings: '修改设置', node_save: '保存节点', node_delete: '删除节点', node_batch: '批量操作',
  group_save: '保存分组', group_delete: '删除分组', service_save: '保存服务监控', service_delete: '删除服务监控', ping_save: '保存延迟任务', ping_delete: '删除延迟任务', alert_test: '测试通知',
  backup_restore: '导入备份', backup_local: '本地备份', komari_import: 'komari 导入', session_revoke: '撤销会话', totp_enable: '开启两步验证', totp_disable: '关闭两步验证',
  share_create: '创建分享链接', share_delete: '撤销分享链接', data_cleanup: '清理数据', auto_renew: '自动续费' };
const AUDIT_GROUPS = [['', '全部'], ['login', '登录'], ['settings', '设置'], ['node', '节点'], ['backup', '备份'], ['komari', '导入'], ['totp', '两步验证'], ['session', '会话'], ['share', '分享'], ['auto_renew', '自动续费']];
let AUD = { list: [], page: 0 };
async function audit() {
  $('#pane').innerHTML = pageHead('操作日志', '登录、设置与节点改动、导入与备份、批量操作等，保留 90 天。') +
    `<div class="filters card"><select id="auAct" aria-label="类型">${AUDIT_GROUPS.map(([k, v]) => `<option value="${k}">${v}</option>`).join('')}</select>
      <select id="auDays" aria-label="时间范围"><option value="1">24 小时</option><option value="7">7 天</option><option value="30" selected>30 天</option><option value="90">90 天</option></select>
      <input id="auQ" type="search" placeholder="搜索 IP / 内容" aria-label="搜索"><button class="btn" id="auGo">查询</button></div><div id="auList"></div>`;
  const go = async () => {
    try { const r = await api(`/api/admin/audit?action=${encodeURIComponent($('#auAct').value)}&days=${$('#auDays').value}&q=${encodeURIComponent($('#auQ').value.trim())}`); AUD = { list: r.entries || [], page: 0 }; renderAudit(); }
    catch (e) { $('#auList').innerHTML = `<div class="card bad">${esc(e.message)}</div>`; }
  };
  $('#auGo').onclick = go; $('#auAct').onchange = go; $('#auDays').onchange = go;
  $('#auQ').onkeydown = e => { if (e.key === 'Enter') go(); };
  go();
}
function renderAudit() {
  const per = 50, pages = Math.max(1, Math.ceil(AUD.list.length / per));
  const rows = AUD.list.slice(AUD.page * per, AUD.page * per + per);
  $('#auList').innerHTML = rows.length ? `<div class="aud card">${rows.map(e => `<div class="au ${e.ok ? '' : 'fail'}"><span class="au-t muted num">${tmFull(e.time)}</span><span class="tag ${e.ok ? '' : 'bad'}">${esc(AUDIT_ACTIONS[e.action] || e.action)}</span>${e.ok ? '' : '<span class="bad">失败</span>'}<span class="au-d">${esc(e.detail || '')}</span><span class="au-ip muted num">${esc(e.ip || '系统')}</span></div>`).join('')}</div>
    <div class="pager"><button class="btn sm" id="auPrev" ${AUD.page ? '' : 'disabled'}>上一页</button><span class="muted num">${AUD.page + 1} / ${pages} · 共 ${AUD.list.length} 条</span><button class="btn sm" id="auNext" ${AUD.page + 1 < pages ? '' : 'disabled'}>下一页</button></div>` : empty('没有符合条件的记录');
  if ($('#auPrev')) { $('#auPrev').onclick = () => { AUD.page--; renderAudit(); }; $('#auNext').onclick = () => { AUD.page++; renderAudit(); }; }
}

// ---- data retention ----
async function dataPage() {
  const st = D.settings;
  $('#pane').innerHTML = pageHead('数据', '历史曲线保存在内存并定期写入 history.gob；保留越久占用越多。') +
    `<div class="stats" id="dataStats"><div class="card empty muted">加载中…</div></div>` +
    sect('历史保留', '缩短保留时间会立即丢弃更早的点。', `<div class="form" id="retForm">
      <div class="fld"><label>1 分钟精度（实时、1h、4h、1d 图表）</label><select name="hist_fine_days">${[1, 2, 3].map(d => `<option value="${d}" ${st.hist_fine_days === d ? 'selected' : ''}>${d} 天</option>`).join('')}</select></div>
      <div class="fld"><label>15 分钟精度（7d、30d 及更长）</label><select name="hist_coarse_days">${[7, 14, 30, 60, 90, 180].map(d => `<option value="${d}" ${st.hist_coarse_days === d ? 'selected' : ''}>${d} 天</option>`).join('')}</select></div></div>`,
      '<button class="btn primary" id="saveRet">保存</button>') +
    sect('清理', '已删除节点 / 服务 / 延迟任务遗留的历史曲线，以及导入备份前自动另存的旧数据文件。', '<div id="cleanInfo" class="muted"></div>',
      '<button class="btn" id="cleanOrphans">清理孤立历史</button><button class="btn" id="cleanPre">删除导入前备份文件</button><button class="btn danger" id="cleanAll">清空全部历史曲线</button>');
  $('#saveRet').onclick = () => act('/api/admin/settings', { hist_fine_days: +$('[name=hist_fine_days]').value, hist_coarse_days: +$('[name=hist_coarse_days]').value }).then(() => tab === 'data' && loadDataStats());
  const clean = async (body, msg) => {
    try { const r = await api('/api/admin/data/cleanup', body); toast(msg + (r.series != null ? `：${r.series} 条曲线` : '') + (r.files != null ? `，${r.files} 个文件` : '')); loadDataStats(); } catch (e) { toast('失败：' + e.message); }
  };
  $('#cleanOrphans').onclick = () => clean({ orphans: true }, '已清理');
  $('#cleanPre').onclick = () => confirm('删除 data.json.pre-import-* 文件？') && clean({ pre_import: true }, '已删除');
  $('#cleanAll').onclick = () => confirm('清空所有节点的历史曲线？图表会从现在重新开始，无法撤销。') && clean({ history: true }, '已清空');
  loadDataStats();
}
async function loadDataStats() {
  let r; try { r = await api('/api/admin/data/stats'); } catch (e) { $('#dataStats').innerHTML = `<div class="card bad">${esc(e.message)}</div>`; return; }
  const box = (l, v, s) => `<div class="stat"><span class="stat-l">${l}</span><b class="num">${v}</b>${s ? `<span class="stat-s">${s}</span>` : ''}</div>`;
  $('#dataStats').innerHTML = box('配置 data.json', fmtBytes(r.data_json, 1)) + box('历史 history.gob', fmtBytes(r.history_gob, 1), `${r.series} 条曲线 · 内存约 ${fmtBytes(r.history_mem, 1)}`) +
    box('操作日志', fmtBytes(r.audit_log, 1)) + box('本地备份', fmtBytes(r.backups, 1), `${r.backups_count} 个文件`) + box('导入前备份', fmtBytes(r.pre_import, 1), `${r.pre_import_count} 个文件`);
  $('#cleanInfo').textContent = `孤立历史曲线 ${r.orphans} 条，导入前备份文件 ${r.pre_import_count} 个。`;
}

window.addEventListener('hashchange', () => { const t = location.hash.slice(1); if (D && t !== tab && TABS.some(x => x[0] === t)) { tab = t; renderNav(); render(); } });
load();
// refresh the node list (online state) every 10s, but never while a dialog is open or a form field has focus
setInterval(() => {
  const f = document.activeElement;
  if (tab === 'dashboard' && !document.hidden && !$('#dlg').open) { dashboard(true); return; }
  if (DRAGGING) return;
  if (tab === 'nodes' && !$('#dlg').open && !(f && f.matches && f.matches('input,select,textarea')) && !$('details.ips[open]')) load();
}, 10000);
