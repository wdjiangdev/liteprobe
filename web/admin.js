'use strict';
let D = null, tab = location.hash.slice(1) || 'dashboard';
const SEL = new Set(); // node ids selected for batch actions
$('#themeBtn').onclick = toggleTheme;

function toast(msg) {
  const t = document.createElement('div'); t.className = 'toast'; t.textContent = msg;
  document.body.appendChild(t); setTimeout(() => t.remove(), 2200);
}
async function act(path, body, msg = $t('已保存')) {
  try { await api(path, body); toast(msg); await load(); return true; } catch (e) { toast($t('失败：') + e.message); return false; }
}
function copy(text) {
  (navigator.clipboard ? navigator.clipboard.writeText(text) : Promise.reject()).then(() => toast($t('已复制')), () => {
    const ta = document.createElement('textarea'); ta.value = text; document.body.appendChild(ta); ta.select();
    let ok = false; try { ok = document.execCommand('copy'); } catch (e) { }
    ta.remove(); toast(ok ? $t('已复制') : $t('复制失败，请手动选择复制'));
  });
}

// ---- generic form helpers ----
// field: [key, label, type, options]; type: text|number|password|date|check|select|textarea|checks
function fieldHTML([k, label, type = 'text', opts], v) {
  if (type === 'check') return `<label class="chk"><input type="checkbox" name="${k}" ${v ? 'checked' : ''}><span>${label}</span></label>`;
  if (type === 'select') return `<div class="fld"><label>${label}</label><select name="${k}">${opts.map(([ov, ol]) => `<option value="${esc(ov)}" ${String(v) === String(ov) ? 'selected' : ''}>${esc(ol)}</option>`).join('')}</select></div>`;
  if (type === 'checks') return `<div class="fld wide"><div class="fhd"><label>${label}</label>${opts.length > 1 ? `<label class="chk chkall"><input type="checkbox" data-all="${k}"><span>${$t('全选')}</span></label>` : ''}</div><div class="chks">${opts.map(([ov, ol]) => `<label class="chk"><input type="checkbox" name="${k}" value="${esc(ov)}" ${(v || []).includes(ov) ? 'checked' : ''}><span>${esc(ol)}</span></label>`).join('') || ('<span class="muted">' + $t('暂无可选项') + '</span>')}</div></div>`;
  if (type === 'textarea') return `<div class="fld wide"><label>${label}</label><textarea name="${k}" rows="3">${esc(v ?? '')}</textarea></div>`;
  return `<div class="fld${type === 'number' || type === 'date' ? ' half' : ''}${opts && opts.wide ? ' wide' : ''}"><label>${label}</label><input name="${k}" type="${type}" value="${esc(v ?? '')}" ${type === 'number' ? 'step="any" inputmode="decimal"' : ''} ${opts && opts.ph ? `placeholder="${esc(opts.ph)}"` : ''} ${type === 'password' ? 'autocomplete="off"' : ''}></div>`;
}
function formHTML(fields, obj) {
  const checks = fields.filter(f => f[2] === 'check'), rest = fields.filter(f => f[2] !== 'check');
  return `<div class="form">${rest.map(f => fieldHTML(f, obj[f[0]])).join('')}</div>` +
    (checks.length ? `<div class="chks">${checks.map(f => fieldHTML(f, obj[f[0]])).join('')}</div>` : '');
}
// "select all" switch for multi-select checks: checked = all, indeterminate = some
function syncChkAll(root) {
  $$('[data-all]', root).forEach(a => { const bs = $$(`[name="${a.dataset.all}"]`, root), n = bs.filter(b => b.checked).length; a.checked = n === bs.length; a.indeterminate = n > 0 && n < bs.length; });
}
document.addEventListener('change', e => {
  const t = e.target, root = t.closest && t.closest('#dlgBody'); if (!root) return;
  if (t.dataset.all) $$(`[name="${t.dataset.all}"]`, root).forEach(b => b.checked = t.checked);
  if (t.dataset.all || $(`[data-all="${t.name}"]`, root)) syncChkAll(root);
});
function readForm(root, fields, base = {}) {
  const o = { ...base };
  for (const [k, , type = 'text'] of fields) {
    if (type === 'checks') { o[k] = $$(`[name="${k}"]:checked`, root).map(e => e.value); continue; }
    const el = $(`[name="${k}"]`, root); if (!el) continue;
    o[k] = type === 'check' ? el.checked : type === 'number' ? (el.value === '' ? 0 : +el.value) : el.value.trim();
  }
  return o;
}
function dialog(title, html, onOk, okText = $t('保存')) {
  $('#dlgTitle').textContent = title; $('#dlgBody').innerHTML = html; syncChkAll($('#dlgBody')); $('#dlgOk').textContent = okText;
  const d = $('#dlg'), f = $('#dlgForm'), ok = $('#dlgOk');
  d.onclose = null;
  // OK runs onOk with the dialog still open; it closes only when onOk did not
  // return false, so a failed save keeps what was typed.
  f.onsubmit = async e => {
    if (!e.submitter || e.submitter.value !== 'ok') return;
    e.preventDefault();
    if (ok.disabled) return;
    ok.disabled = true;
    let r;
    try { r = await onOk($('#dlgBody')); } catch (err) { toast($t('失败：') + err.message); r = false; } finally { ok.disabled = false; }
    if (r !== false) d.close('ok');
  };
  d.returnValue = ''; d.showModal(); $('#dlgBody').scrollTop = 0;
}
// page header: title, description, primary action
const pageHead = (title, desc, btn) => `<div class="phead"><div><h2>${title}</h2>${desc ? `<p class="muted">${desc}</p>` : ''}</div>${btn ? `<button class="btn primary" id="${btn[0]}">${btn[1]}</button>` : ''}</div>`;
// settings-style card with a section title
const sect = (title, desc, body, foot = '') => `<section class="card sect"><div class="sect-h"><h3>${title}</h3>${desc ? `<p class="muted">${desc}</p>` : ''}</div>${body}${foot ? `<div class="acts">${foot}</div>` : ''}</section>`;
const empty = text => `<div class="card empty muted">${text}</div>`;

// Responsive list: a table on wide screens, cards on narrow screens (both rendered, CSS picks one).
// cols: [label, row => html, className]; card: row => {title, sub, body}; acts: row => buttons html
function rlist(rows, cols, card, acts, emptyText = $t('暂无'), attr = () => '') {
  if (!rows.length) return empty(emptyText);
  const table = `<div class="tablewrap rl-table"><table class="atable"><thead><tr>${cols.map(c => `<th class="${c[2] || ''}">${c[0]}</th>`).join('')}<th class="c-act">${$t('操作')}</th></tr></thead><tbody>
    ${rows.map(r => `<tr ${attr(r)}>${cols.map(c => `<td class="${c[2] || ''}">${c[1](r)}</td>`).join('')}<td class="c-act"><div class="acts">${acts(r)}</div></td></tr>`).join('')}</tbody></table></div>`;
  const cards = `<div class="rl-cards">${rows.map(r => { const c = card(r); return `<div class="card icard" ${attr(r)}><div class="icard-h">${c.title}</div>${c.sub ? `<div class="icard-sub">${c.sub}</div>` : ''}${c.body || ''}<div class="acts">${acts(r)}</div></div>`; }).join('')}</div>`;
  return table + cards;
}

// ---- auth ----
const QS = new URLSearchParams(location.search);
// 登录后跳回的地址只能是本站路径（拒绝 //evil、/\evil、https://evil 等）
function safeNext(n) {
  if (!n || n[0] !== '/') return '/';
  try {
    const u = new URL(n, location.origin);
    return u.origin === location.origin && u.pathname.startsWith('/') ? u.pathname + u.search + u.hash : '/';
  } catch (e) { return '/'; }
}
if (QS.get('private')) $('#privNote').hidden = false;
$('#loginForm').onsubmit = async e => {
  e.preventDefault();
  $('#loginErr').textContent = '';
  const r = await fetch('/api/login', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', 'X-LP': '1' },
    body: JSON.stringify({ password: $('#pw').value, code: $('#otp').value.trim() }) });
  let j = {}; try { j = await r.json(); } catch (err) { }
  if (r.ok) {
    $('#pw').value = ''; $('#otp').value = '';
    if (QS.get('private')) { location.href = safeNext(QS.get('next')); return; }
    await load(); return;
  }
  if (j.need_totp) { $('#otpBox').hidden = false; $('#otp').focus(); }
  $('#loginErr').textContent = j.need_totp && !$('#otp').value ? '' : (apiErrText(j) || 'HTTP ' + r.status);
};
$('#logoutBtn').onclick = async () => { await api('/api/logout', {}); location.reload(); };

const TABS = [['dashboard', $t('仪表盘'), '📊'], ['nodes', $t('节点'), '🖥'], ['groups', $t('分组'), '🗂'], ['nets', $t('三网目标'), '📶'], ['services', $t('服务监控'), '🩺'], ['pings', $t('延迟任务'), '⏱'],
  ['notify', $t('通知'), '🔔'], ['site', $t('站点'), '🌐'], ['security', $t('账号安全'), '🔐'], ['audit', $t('操作日志'), '📜'], ['data', $t('数据'), '🗄'], ['settings', $t('设置'), '⚙️']];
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
const groupName = id => grpName((D.groups.find(g => g.id === id) || {}).name) || '-';
const nodeName = id => (D.nodes.find(n => n.id === id) || {}).name || id;
const installCmd = tok => `curl -fsSL ${D.base_url}/install.sh | bash -s -- agent --server ${D.base_url} --token ${tok}`;

// ---- nodes ----
function nodeTags(n) {
  let t = n.pending ? ('<span class="tag warn">' + $t('待接入') + '</span>') : '';
  if (n.hidden) t += ('<span class="tag">' + $t('隐藏') + '</span>');
  if (n.mute) t += ('<span class="tag warn">' + $t('静音') + '</span>');
  if (n.no_update) t += ('<span class="tag">' + $t('禁止更新') + '</span>');
  if (n.auto_renew) t += ('<span class="tag ok-t" title="' + $t('到期后按计费周期自动顺延') + '">' + $t('自动续费') + '</span>');
  if (n.no_nets) t += ('<span class="tag">' + $t('不测三网') + '</span>');
  else if (n.nets_override && n.nets_override.length) t += ('<span class="tag">' + $t('自定义三网') + '</span>');
  if (n.tags) t += n.tags.split(/[;；,，\n]/).map(x => x.trim()).filter(Boolean).map(x => { const m = x.match(/^(.*?)\s*<([a-z]+)>$/i); return m ? tagHTML(m[1], m[2].toLowerCase()) : tagHTML(x, 'indigo'); }).join('');
  if (n.remark) t += `<span class="tag" title="${esc(n.remark)}">${$t('📝 私有备注')}</span>`;
  if (n.expire) {
    const d = Math.ceil((new Date(n.expire + 'T00:00:00') - Date.now()) / 864e5);
    if (!isNaN(d)) t += `<span class="tag ${d < 0 ? 'bad' : d <= 7 ? 'warn' : ''}">${d < 0 ? $t('已过期') : $t('剩 {0} 天', [d])}</span>`;
  }
  return t;
}
const osText = n => [n.info.os, n.info.arch].filter(Boolean).join(' · ') || '-';
const seenText = n => n.pending ? ('<span class="warn">' + $t('待接入') + '</span>') : D.online[n.id] ? ('<span class="ok">' + $t('在线') + '</span>') : (n.info.last_seen ? fmtAgo(n.info.last_seen) : $t('从未连接'));
const ipBtn = ip => ip ? `<button type="button" class="ip" data-copyip="${esc(ip)}" title="${$t('{0}（点击复制）', [esc(ip)])}">${esc(ip)}</button>` : '';
const ipsHTML = n => (ipBtn(n.info.ipv4) + ipBtn(n.info.ipv6)) || '<span class="muted">-</span>';
const nodeActs = n => `<button class="btn sm" data-edit="${n.id}">${$t('编辑')}</button><button class="btn sm" data-cmd="${n.id}">${$t('安装命令')}</button>` +
  (n.pending ? '' : `<button class="btn sm" data-mute="${n.id}">${n.mute ? $t('取消静音') : $t('静音')}</button>`) + `<button class="btn sm danger" data-del="${n.id}">${$t('删除')}</button>`;
const selBox = n => `<input type="checkbox" class="nsel" data-nsel="${n.id}" ${SEL.has(n.id) ? 'checked' : ''} aria-label="${$t('选择 {0}', [esc(n.name)])}">`;
const nameHTML = n => `${selBox(n)}<span class="dot ${n.pending ? 'pend' : D.online[n.id] ? 'on' : ''}" title="${n.pending ? $t('待接入') : D.online[n.id] ? $t('在线') : $t('离线')}"></span><span class="flag">${flag(n.country || n.info.country)}</span><a class="nm" href="/node?id=${n.id}" title="${esc(n.name)}">${esc(n.name)}</a>`;
// ---- manual ordering (drag with pointer events — mouse, pen and touch — plus ↑ ↓ ⤒ buttons) ----
const nextSort = l => (l || []).reduce((m, x) => Math.max(m, (x.sort || 0) + 1), 0);
const bySort = (a, b) => (a.sort || 0) - (b.sort || 0);
const sortedGroups = () => D.groups.slice().sort(bySort);
const ordHTML = x => `<span class="ord"><button type="button" class="drag-h" data-drag="${x.id}" title="${$t('按住拖动排序')}" aria-label="${$t('拖动排序')}">⠿</button>` +
  `<button type="button" class="ob" data-mv="up" data-id="${x.id}" title="${$t('上移')}" aria-label="${$t('上移')}">↑</button><button type="button" class="ob" data-mv="down" data-id="${x.id}" title="${$t('下移')}" aria-label="${$t('下移')}">↓</button><button type="button" class="ob" data-mv="top" data-id="${x.id}" title="${$t('置顶')}" aria-label="${$t('置顶')}">⤒</button></span>`;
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
  try { await api('/api/admin/order', body); toast($t('顺序已保存')); } catch (e) { toast($t('保存失败：') + e.message); }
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
  const secs = [...gs.map(g => [g, list.filter(n => n.group_id === g.id)]), [{ id: '', name: $t('未分组') }, list.filter(n => !known.has(n.group_id))]].filter(x => x[1].length);
  const on = list.filter(n => D.online[n.id]).length;
  const cols = [
    [$t('排序'), ordHTML, 'c-ord'],
    [$t('名称'), n => `<div class="cell-name">${nameHTML(n)}</div><div class="tags">${nodeTags(n)}</div>`, 'c-name'],
    [$t('分组'), n => `<span class="tag">${esc(groupName(n.group_id))}</span>`, 'c-grp'],
    [$t('系统'), n => `<span class="osv" title="${esc(osText(n))}">${osIcon(n.info.os)}<span>${esc(osInfo(n.info.os).short)}${n.info.arch ? ' · ' + esc(n.info.arch) : ''}</span></span>`, 'c-os'],
    [$t('版本'), n => n.info.version ? 'v' + esc(n.info.version) : '-', 'c-ver'],
    ['IP', ipsHTML, 'c-ip'],
    [$t('状态'), seenText, 'c-seen'],
  ];
  const card = n => ({
    title: `${nameHTML(n)}<span class="spacer"></span>${ordHTML(n)}`,
    sub: (n.info.os || n.info.arch ? `<span>${esc(osText(n))}</span>` : '') + (n.info.version ? `<span>v${esc(n.info.version)}</span>` : '') + `<span>${seenText(n)}</span>`,
    body: `<div class="tags">${nodeTags(n)}</div>` + (n.info.ipv4 || n.info.ipv6 ? `<details class="ips"><summary>${$t('IP 地址')}</summary>${ipsHTML(n)}</details>` : ''),
  });
  $('#pane').innerHTML = `<div class="phead"><div><h2>${$t('节点')}</h2><p class="muted">${$t('共 {0} 台，在线 {1} 台{2}。所有机器可以跑同一条「批量安装命令」：公网 IP 匹配到待接入节点就自动认领，否则按主机名新建。', [list.length, on, pend.length ? `，<b class="warn">${$t('待接入 {0} 台', [pend.length])}</b>` : ''])}</p></div>
    <div class="phead-acts"><button class="btn" id="batchCmd">${$t('批量安装命令')}</button><button class="btn primary" id="addNode">${$t('+ 添加节点')}</button></div></div>` +
    batchBar() + (list.length ? `<p class="muted ord-tip">${$t('拖动 ⠿ 或用 ↑ ↓ ⤒ 调整顺序（在分组内），首页默认按此顺序显示；分组顺序在「分组」页调整。')}</p>` +
      secs.map(([g, ns]) => `<div class="grp-sec" data-grp="${esc(g.id)}">${secs.length > 1 || gs.length > 1 ? `<h3 class="stitle grp-t">${esc(grpName(g.name))} <span class="tag">${ns.length}</span></h3>` : ''}${rlist(ns, cols, card, nodeActs, '', n => `data-oid="${n.id}"`)}</div>`).join('')
      : empty(pend.length ? $t('还没有已接入的节点，在待接入节点的机器上运行批量安装命令') : $t('还没有节点，点「添加节点」生成安装命令'))) +
    (pend.length ? `<div class="section pend-sec"><div class="phead"><div><h3 class="stitle">${$t('待接入')} <span class="tag warn">${pend.length}</span></h3>
      <p class="muted">${$t('从其他面板导入、还没有 Agent 连上的节点：不在首页显示、不告警。机器跑批量安装命令后按连接来源 IP 自动认领，或在命令末尾加')} <code>--name</code> ${$t('节点名与下表的一次性认领码')} <code>--claim-code</code>${$t('按名称认领，保留名称、计费和标签；也可以用节点自己的「安装命令」直接绑定。')}</p></div></div>` +
      rlist(pend, [
        [$t('名称'), n => `<div class="cell-name">${nameHTML(n)}</div><div class="tags">${nodeTags(n)}</div>`, 'c-name'],
        [$t('分组'), n => `<span class="tag">${esc(groupName(n.group_id))}</span>`, 'c-grp'],
        [$t('系统'), n => esc(osText(n)), 'c-os'],
        [$t('认领 IP'), claimHTML, 'c-ip'],
        [$t('认领码'), n => n.claim_code ? `<code>${esc(n.claim_code)}</code>` : '<span class="muted">—</span>', 'c-code'],
        [$t('状态'), seenText, 'c-seen'],
      ], n => ({ title: nameHTML(n) + `<span class="tag">${esc(groupName(n.group_id))}</span>`, sub: `<span>${seenText(n)}</span><span>${esc(osText(n))}</span>`,
        body: `<div class="tags">${nodeTags(n)}</div><div class="icard-sub"><span>${$t('认领 IP：{0}', [claimHTML(n)])}</span>${n.claim_code ? `<span>${$t('认领码：')}<code>${esc(n.claim_code)}</code></span>` : ''}</div>` }), nodeActs) + '</div>' : '');
  $('#addNode').onclick = () => editNode({ group_id: D.groups[0].id, reset_day: 1, mode: 'sum', currency: 'CNY' });
  $('#batchCmd').onclick = showBatchCmd;
  $$('[data-edit]').forEach(b => b.onclick = () => editNode(D.nodes.find(n => n.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm($t('确定删除节点「{0}」？历史数据也会删除。', [nodeName(b.dataset.del)])) && act('/api/admin/node/delete', { id: b.dataset.del }, $t('已删除')));
  $$('[data-cmd]').forEach(b => b.onclick = () => showCmd(D.nodes.find(n => n.id === b.dataset.cmd)));
  $$('[data-mute]').forEach(b => b.onclick = () => {
    const n = D.nodes.find(x => x.id === b.dataset.mute);
    act('/api/admin/node', { ...n, mute: !n.mute, traffic: {} }, n.mute ? $t('已取消静音') : $t('已静音'));
  });
  $$('[data-copyip]').forEach(b => b.onclick = () => copy(b.dataset.copyip));
  bindBatch();
  bindOrder($('#pane'), (id, box) => saveNodeOrder(id, box));
  $$('[data-mv]').forEach(b => b.onclick = () => moveNode(b.dataset.id, b.dataset.mv));
}
const claimHTML = n => (n.claim_ips || []).length ? (n.claim_ips.length === 1 ? `<code>${esc(n.claim_ips[0])}</code>` : `<code>${esc(n.claim_ips[0])}</code> <span class="muted">${$t('等 {0} 个', [n.claim_ips.length])}</span>`) : ('<span class="muted">' + $t('未知（可用 --name + 认领码认领）') + '</span>');

function showBatchCmd() {
  const tok = D.settings.reg_token;
  const cmd = installCmd(tok);
  const pend = (D.nodes || []).filter(n => n.pending);
  const noIP = pend.filter(n => !(n.claim_ips || []).length).length;
  dialog($t('批量安装命令'), `<p class="muted">${$t('同一条命令可在所有机器上执行（例如用其他面板的批量远程执行，或 SSH 批量下发），以 root 运行：')}</p><pre id="cmdText">${esc(cmd)}</pre>
    <ul class="muted tight"><li>${$t('连接来源 IPv4/IPv6 与某个')}<b>${$t('待接入')}</b>${$t('节点的认领 IP 相同 → 绑定到该节点，保留名称、分组、计费和标签')}</li>
    <li>${$t('否则在第一个分组「{0}」新建节点，以主机名命名；同一台机器重复执行不会重复创建', [esc(grpName(D.groups[0].name))])}</li>
    <li>${$t('没有 IP 的待接入节点：在命令末尾加')} <code>${$t('--name \'节点名\' --claim-code 认领码')}</code>${$t('（名称与后台完全一致，认领码见待接入列表）按名称认领')}</li></ul>
    ${pend.length ? `<p class="${noIP ? 'warn' : 'muted'}">${$t('当前待接入 {0} 台{1}。', [pend.length, noIP ? `${$t('，其中 {0} 台没有已知 IP（只能按 --name + 认领码或单独的安装命令接入；也可在「编辑节点」里填写认领 IP）', [noIP])}` : ''])}</p>` : ''}
    <p class="muted">Docker:</p><pre>docker run -d --name liteprobe-agent --restart=always --net=host --pid=host -v /proc:/host/proc:ro -v /:/host/root:ro -v liteprobe-agent:/data -e LP_SERVER=${esc(D.base_url)} -e LP_TOKEN=${esc(tok)} -e LP_CONFIG=/data/agent.json -e LP_PROC=/host/proc -e LP_ROOT=/host/root ghcr.io/wdjiangdev/liteprobe agent</pre>
    <div class="acts"><button type="button" class="btn sm" id="resetReg">${$t('重置全局注册令牌')}</button><span class="muted">${$t('重置后旧命令失效，已接入的节点不受影响。')}</span></div>`,
    () => copy(cmd), $t('复制命令'));
  $('#resetReg').onclick = async () => {
    if (!confirm($t('重置全局注册令牌？旧的批量安装命令将失效。'))) return;
    $('#dlg').close(); await act('/api/admin/settings', { reg_token: 'reset' }, $t('已重置')); showBatchCmd();
  };
}

function showCmd(n) {
  const cmd = installCmd(n.token);
  dialog($t('安装 Agent：') + n.name, `<p class="muted">${$t('在目标服务器上以 root 执行：')}</p><pre id="cmdText">${esc(cmd)}</pre>
    <p class="muted">${$t('卸载：')}</p><pre>curl -fsSL ${esc(D.base_url)}/install.sh | bash -s -- uninstall-agent</pre>
    <p class="muted">Docker:</p><pre>docker run -d --name liteprobe-agent --restart=always --net=host --pid=host -v /proc:/host/proc:ro -v /:/host/root:ro -e LP_SERVER=${esc(D.base_url)} -e LP_TOKEN=${esc(n.token)} -e LP_PROC=/host/proc -e LP_ROOT=/host/root ghcr.io/wdjiangdev/liteprobe agent</pre>`,
    () => copy(cmd), $t('复制命令'));
}

const NODE_FIELDS = () => [
  ['name', $t('名称')], ['group_id', $t('分组'), 'select', D.groups.map(g => [g.id, grpName(g.name)])],
  ['country', $t('国家代码覆盖（如 HK，留空自动）')],
  ['expire', $t('到期日'), 'date'], ['price', $t('价格（-1 = 免费）'), 'number'], ['currency', $t('币种'), 'select', Object.keys(CUR).map(k => [k, `${k} ${CUR[k]}`])],
  ['cycle', $t('计费周期（用于折算剩余价值）'), 'select', [['', '-'], ...CYCLES.map(c => [c, cycleLabel(c)])]],
  ['labels', $t('配置标签（如 2C2G 40G）')],
  ['tags', $t('首页标签（分号分隔；末尾加 &lt;red&gt; &lt;green&gt; &lt;blue&gt; &lt;orange&gt; &lt;purple&gt; &lt;gray&gt; 等可设颜色；价格与剩余天数会自动显示）'), 'text', { ph: ($t('长期;免费/月') + '<green>;500 Mbps<red>'), wide: true }],
  ['public_remark', $t('公开备注（首页显示）'), 'textarea'],
  ['remark', $t('私有备注（仅后台可见，不会公开）'), 'textarea'],
  ['reset_day', $t('流量重置日（1-31）'), 'number'], ['quota_gb', $t('月流量配额 GB（0=不限）'), 'number'],
  ['mode', $t('流量计量'), 'select', [['sum', $t('入+出')], ['max', $t('取大')], ['out', $t('仅出站')], ['in', $t('仅入站')]]],
  ['offline_grace', $t('离线告警宽限（秒，0 = 按通知规则）'), 'number'],
  ['hidden', $t('隐藏（仅登录可见）'), 'check'], ['mute', $t('告警静音'), 'check'], ['no_update', $t('禁止自动更新'), 'check'], ['auto_renew', $t('自动续费（到期后按计费周期顺延到期日）'), 'check'],
  ['no_nets', $t('不测三网（WARP、家宽等延迟没有意义的机器：不再探测，首页显示 —，不进仪表盘线路排行）'), 'check'],
];
// three-network targets editor: one row per line, stacks into a small card on phones
function netRows(list) {
  return `<div class="nets-ed"><div class="netrow nethead"><span>${$t('线路')}</span><span>${$t('名称')}</span><span>${$t('主机')}</span><span>${$t('端口')}</span><span>${$t('方式')}</span><span>${$t('间隔(秒)')}</span></div>
  ${list.map(t => `<div class="netrow"><div class="nk"><span class="tag">${esc(t.key)}</span><input type="hidden" name="key" value="${esc(t.key)}"></div>
    <div class="fld"><label>${$t('名称')}</label><input name="name" value="${esc(t.name)}"></div>
    <div class="fld nhost"><label>${$t('主机')}</label><input name="host" value="${esc(t.host)}" autocapitalize="off" spellcheck="false"></div>
    <div class="fld"><label>${$t('端口')}</label><input name="port" type="number" inputmode="numeric" value="${t.port}"></div>
    <div class="fld"><label>${$t('方式')}</label><select name="method"><option value="tcp" ${t.method !== 'icmp' ? 'selected' : ''}>TCP</option><option value="icmp" ${t.method === 'icmp' ? 'selected' : ''}>ICMP</option></select></div>
    <div class="fld"><label>${$t('间隔(秒)')}</label><input name="interval" type="number" inputmode="numeric" value="${t.interval}"></div></div>`).join('')}</div>`;
}
function readNets(root) {
  return $$('.netrow:not(.nethead)', root).map(tr => ({ key: $('[name=key]', tr).value, name: $('[name=name]', tr).value.trim(), host: $('[name=host]', tr).value.trim(), port: +$('[name=port]', tr).value, method: $('[name=method]', tr).value, interval: +$('[name=interval]', tr).value }));
}
function editNode(n) {
  n = { ...n, cycle: normCycle(n.cycle), claim_ips_text: (n.claim_ips || []).join(', ') };
  const claimF = [['claim_ips_text', $t('认领 IP（逗号分隔；Agent 公网 IP 与其一相同时自动绑定到此节点；仅后台可见）'), 'text', { wide: true, ph: $t('例如 IPv4, IPv6') }]];
  const ov = n.nets_override && n.nets_override.length;
  const nets = ov ? n.nets_override : D.settings.nets;
  dialog(n.id ? $t('编辑节点：') + n.name : $t('添加节点'), formHTML(NODE_FIELDS(), n) + (n.pending ? formHTML(claimF, n) : '') +
    `<div class="dsect"><label class="chk"><input type="checkbox" id="ovChk" ${ov ? 'checked' : ''}><span>${$t('为此节点单独设置三网目标')}</span></label><div id="ovBox" ${ov ? '' : 'hidden'}>${netRows(nets)}</div>` +
    (n.id ? `<label class="chk"><input type="checkbox" id="resetTraffic"><span>${$t('清零本期流量（当前 ↑ {0} · ↓ {1}）', [fmtTraffic(n.traffic.out), fmtTraffic(n.traffic.in)])}</span></label>` : '') + '</div>',
    async root => {
      const o = readForm(root, NODE_FIELDS(), { id: n.id, sort: n.sort ?? nextSort(D.nodes) });
      if (n.pending) o.claim_ips = readForm(root, claimF).claim_ips_text.split(/[\s,，;；]+/).filter(Boolean);
      o.nets_override = $('#ovChk', root).checked ? readNets($('#ovBox', root)) : [];
      if ($('#resetTraffic', root) && $('#resetTraffic', root).checked) o.traffic = { period_start: -1 };
      return act('/api/admin/node', o);
    });
  $('#ovChk').onchange = e => $('#ovBox').hidden = !e.target.checked;
}

// ---- groups ----
function groups() {
  const gs = sortedGroups();
  $('#pane').innerHTML = pageHead($t('分组'), $t('首页按分组筛选，默认按这里的顺序显示（拖动 ⠿ 或用 ↑ ↓ ⤒ 调整）；每个分组有一条注册命令，可批量安装 Agent。'), ['addGroup', $t('+ 添加分组')]) +
    `<div class="grp-list">${gs.map(g => `<div data-oid="${g.id}">` + sect(`${ordHTML(g)}${esc(grpName(g.name))} <span class="tag">${$t('{0} 个节点', [D.nodes.filter(n => n.group_id === g.id).length])}</span>`, '',
      `<label>${$t('批量安装（自动注册到此分组，节点名取主机名）')}</label><pre>${esc(installCmd(g.reg_token))}</pre>`,
      `<button class="btn sm primary" data-copy="${esc(installCmd(g.reg_token))}">${$t('复制命令')}</button><button class="btn sm" data-edit="${g.id}">${$t('编辑')}</button><button class="btn sm" data-reset="${g.id}">${$t('重置注册 token')}</button><button class="btn sm danger" data-del="${g.id}">${$t('删除')}</button>`) + '</div>').join('')}</div>`;
  bindOrder($('#pane'), (id, box) => saveGroupOrder($$(':scope > [data-oid]', box).map(e => e.dataset.oid)));
  $$('[data-mv]').forEach(b => b.onclick = () => { const ids = gs.map(g => g.id); if (moveIn(ids, b.dataset.id, b.dataset.mv)) saveGroupOrder(ids); });
  const F = [['name', $t('名称')]];
  $('#addGroup').onclick = () => dialog($t('添加分组'), formHTML(F, {}), r => act('/api/admin/group', readForm(r, F, { sort: nextSort(D.groups) })));
  $$('[data-edit]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.edit); dialog($t('编辑分组'), formHTML(F, g), r => act('/api/admin/group', readForm(r, F, { id: g.id, sort: g.sort }))); });
  $$('[data-reset]').forEach(b => b.onclick = () => { const g = D.groups.find(x => x.id === b.dataset.reset); confirm($t('重置后旧的注册命令失效（已注册节点不受影响），继续？')) && act('/api/admin/group', { ...g, reg_token: 'reset' }); });
  $$('[data-del]').forEach(b => b.onclick = () => confirm($t('删除分组？其中节点会移到第一个分组。')) && act('/api/admin/group/delete', { id: b.dataset.del }, $t('已删除')));
  $$('[data-copy]').forEach(b => b.onclick = () => copy(b.dataset.copy));
}

// ---- nets ----
function nets() {
  $('#pane').innerHTML = pageHead($t('三网目标'), $t('全局三网测速目标，保存后实时下发到所有 Agent，无需重启；节点可在「编辑」里单独覆盖。')) +
    sect($t('测速目标'), $t('默认 TCP 建连测时；ICMP 需要 root 或 ping_group_range 权限（无权限时自动回退 TCP）。'),
      `<div id="netBox">${netRows(D.settings.nets)}</div>`,
      ('<button class="btn primary" id="saveNets">' + $t('保存并下发') + '</button><button class="btn" id="defNets">' + $t('恢复默认') + '</button>'));
  $('#saveNets').onclick = () => act('/api/admin/settings', { nets: readNets($('#netBox')) }, $t('已保存并下发'));
  $('#defNets').onclick = () => { $('#netBox').innerHTML = netRows(DEFAULT_NETS); };
}
const DEFAULT_NETS = [
  { key: 'ct', name: $t('电信'), host: 'gd-ct-v4.ip.zstaticcdn.com', port: 80, method: 'tcp', interval: 3 },
  { key: 'cu', name: $t('联通'), host: 'gd-cu-v4.ip.zstaticcdn.com', port: 80, method: 'tcp', interval: 3 },
  { key: 'cm', name: $t('移动'), host: 'gd-cm-v4.ip.zstaticcdn.com', port: 80, method: 'tcp', interval: 3 }];

// ---- services ----
const runnerOpts = () => [['server', $t('服务端')], ...D.nodes.map(n => [n.id, n.name])];
const SVC_FIELDS = () => [['name', $t('名称')], ['type', $t('类型'), 'select', [['http', 'HTTP(S)'], ['tcp', 'TCP']]],
  ['target', $t('目标（https://example.com 或 host:port，TCP 加 tls:// 前缀检查证书）')], ['interval', $t('间隔(秒)'), 'number'], ['timeout', $t('超时(秒)'), 'number'],
  ['keyword', $t('页面关键字（可选）')], ['insecure', $t('忽略证书错误'), 'check'], ['no_follow', $t('不跟随跳转（3xx 视为正常）'), 'check'], ['public', $t('首页公开显示'), 'check'], ['runners', $t('检测点'), 'checks', runnerOpts()]];
const runnersText = s => s.runners.map(r => esc(r === 'server' ? $t('服务端') : nodeName(r))).join(SEP) || '-';
function services() {
  const svcActs = s => `<button class="btn sm" data-edit="${s.id}">${$t('编辑')}</button><button class="btn sm danger" data-del="${s.id}">${$t('删除')}</button>`;
  $('#pane').innerHTML = pageHead($t('服务监控'), $t('HTTP(S)/TCP 可用性检测；HTTPS 和 tls:// 目标会自动检查证书到期。状态与延迟见首页「服务监控」。'), ['addSvc', $t('+ 添加监控')]) +
    rlist(D.services || [], [
      [$t('名称'), s => `<b>${esc(s.name)}</b>`, 'c-name'],
      [$t('类型'), s => `<span class="tag">${s.type.toUpperCase()}</span>`],
      [$t('目标'), s => `<code class="trunc" title="${esc(s.target)}">${esc(s.target)}</code>`, 'c-target'],
      [$t('间隔'), s => s.interval + 's'],
      [$t('检测点'), runnersText, 'c-wrap'],
      [$t('公开'), s => s.public ? $t('是') : $t('否')],
    ], s => ({
      title: `<b class="nm">${esc(s.name)}</b><span class="tag">${s.type.toUpperCase()}</span>${s.public ? ('<span class="tag">' + $t('公开') + '</span>') : ''}`,
      sub: `<span>${$t('每 {0}s', [s.interval])}</span><span>${$t('检测点：{0}', [runnersText(s)])}</span>`,
      body: `<code class="trunc block" title="${esc(s.target)}">${esc(s.target)}</code>`,
    }), svcActs, $t('暂无服务监控'));
  const ed = s => dialog(s.id ? $t('编辑监控') : $t('添加监控'), formHTML(SVC_FIELDS(), s), r => act('/api/admin/service', readForm(r, SVC_FIELDS(), { id: s.id })));
  $('#addSvc').onclick = () => ed({ type: 'http', interval: 60, timeout: 10, runners: ['server'], public: true });
  $$('[data-edit]').forEach(b => b.onclick = () => ed(D.services.find(s => s.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm($t('删除该监控？')) && act('/api/admin/service/delete', { id: b.dataset.del }, $t('已删除')));
}

// ---- ping tasks ----
const PING_FIELDS = () => [['name', $t('名称')], ['target_node', $t('目标节点（选节点则用其公网 IP）'), 'select', [['', $t('— 自定义主机 —')], ...D.nodes.map(n => [n.id, n.name])]],
  ['host', $t('自定义主机（域名或 IP）')], ['port', $t('TCP 端口'), 'number'], ['method', $t('方式'), 'select', [['tcp', 'TCP'], ['icmp', 'ICMP']]],
  ['interval', $t('间隔(秒)'), 'number'], ['public', $t('公开显示'), 'check'], ['dash', $t('显示在仪表盘线路排行'), 'check'], ['sources', $t('执行节点'), 'checks', D.nodes.map(n => [n.id, n.name])]];
function pings() {
  const tgt = p => p.target_node ? $t('节点 ') + esc(nodeName(p.target_node)) : `<code class="trunc" title="${esc(p.host)}">${esc(p.host)}</code>`;
  const how = p => `${p.method.toUpperCase()}${p.method === 'tcp' ? ':' + p.port : ''} / ${p.interval}s`;
  const srcs = p => p.sources.map(s => `<a href="/node?id=${s}">${esc(nodeName(s))}</a>`).join(SEP) || '-';
  $('#pane').innerHTML = pageHead($t('延迟任务'), $t('节点互 ping 或测自定义目标；图表在执行节点的详情页。'), ['addPing', $t('+ 添加延迟任务')]) +
    rlist(D.ping_tasks || [], [
      [$t('排序'), ordHTML, 'c-ord'],
      [$t('名称'), p => `<b>${esc(p.name)}</b>${p.public ? (' <span class="tag">' + $t('公开') + '</span>') : ''}${p.dash ? (' <span class="tag ok-t" title="' + $t('显示在仪表盘线路排行') + '">' + $t('仪表盘') + '</span>') : ''}`, 'c-name'],
      [$t('目标'), tgt, 'c-target'], [$t('方式'), how], [$t('执行节点'), srcs, 'c-wrap'],
    ], p => ({
      title: `<b class="nm">${esc(p.name)}</b><span class="tag">${how(p)}</span>${p.public ? ('<span class="tag">' + $t('公开') + '</span>') : ''}${p.dash ? ('<span class="tag ok-t" title="' + $t('显示在仪表盘线路排行') + '">' + $t('仪表盘') + '</span>') : ''}<span class="spacer"></span>${ordHTML(p)}`,
      sub: `<span>${$t('目标：{0}', [tgt(p)])}</span>`, body: `<div class="icard-sub"><span>${$t('执行：{0}', [srcs(p)])}</span></div>`,
    }), p => `<button class="btn sm" data-edit="${p.id}">${$t('编辑')}</button><button class="btn sm danger" data-del="${p.id}">${$t('删除')}</button>`, $t('暂无延迟任务'), p => `data-oid="${p.id}"`);
  // list order = display order on the homepage chips and the node page charts
  bindOrder($('#pane'), (id, box) => saveOrder({ pings: $$(':scope > [data-oid]', box).map(e => e.dataset.oid) }));
  $$('[data-mv]').forEach(b => b.onclick = () => { const ids = (D.ping_tasks || []).map(p => p.id); if (moveIn(ids, b.dataset.id, b.dataset.mv)) saveOrder({ pings: ids }); });
  const ed = p => dialog(p.id ? $t('编辑任务') : $t('添加任务'), formHTML(PING_FIELDS(), p), r => act('/api/admin/pingtask', readForm(r, PING_FIELDS(), { id: p.id })));
  $('#addPing').onclick = () => ed({ method: 'tcp', port: 22, interval: 30, sources: [], dash: false });
  $$('[data-edit]').forEach(b => b.onclick = () => ed(D.ping_tasks.find(p => p.id === b.dataset.edit)));
  $$('[data-del]').forEach(b => b.onclick = () => confirm($t('删除该任务？')) && act('/api/admin/pingtask/delete', { id: b.dataset.del }, $t('已删除')));
}

// ---- settings ----
const SET_SECTIONS = [
  [$t('站点'), $t('站点描述、私有站点与分享链接在「站点」页。'), [['site_title', $t('站点标题')], ['default_lang', $t('默认语言（访客没有手动切换时使用）'), 'select', [['zh', '中文'], ['en', 'English'], ['auto', $t('跟随浏览器')]]], ['base_url', $t('公开访问地址（用于安装命令，留空自动识别）'), 'text', { ph: 'https://probe.example.com' }], ['timezone', $t('时区（流量重置/到期计算）')]]],
  ['Agent', '', [['report_interval', $t('Agent 上报间隔（秒）'), 'number'], ['auto_update', $t('Agent 自动更新'), 'check'], ['geo_lookup', $t('自动识别国家/地区并显示国旗（调用 ip-api.com / country.is / ipinfo.io；节点里手动填写的国家代码优先）'), 'check']]],
  [$t('仪表盘'), $t('三网最优线路：每个网络列出 5 台，丢包低于阈值的按延迟排在前面，不足 5 台时用其余在线节点按丢包补齐并标记「超阈值」。') + ' ' + $t('在延迟任务里勾选「显示在仪表盘线路排行」的任务也会作为额外标签按同样规则排行。'), [['best_max_loss', $t('最优线路丢包阈值（%，默认 10）'), 'number']]],
  [$t('公开 API'), ($t('只读 JSON：') + ['/api/v1/nodes', '/api/v1/nodes/{id}', '/api/v1/nodes/{id}/history?range=24h|7d|30d', '/api/v1/services'].map(x => '<code>' + x + '</code>').join(SEP) + $t('。设置了 Token 时需带') + ' <code>?token=</code> ' + $t('或') + ' <code>Authorization: Bearer</code>' + $t('。不包含 IP 与隐藏节点。')), [['api_token', $t('公开 API Token（留空则 /api/v1 无需 token）')]]],
];
const SET_FIELDS = SET_SECTIONS.flatMap(s => s[2]);
function settings() {
  $('#pane').innerHTML = pageHead($t('设置'), `${$t('当前版本 v{0}', [esc(D.version)])}`) +
    `<div id="setForm">${SET_SECTIONS.map(([t, d, f]) => sect(t, d, formHTML(f, D.settings))).join('')}</div>
    <div class="savebar"><button class="btn primary" id="saveSet">${$t('保存设置')}</button></div>` +
    backupSect();
  $('#saveSet').onclick = () => act('/api/admin/settings', readForm($('#setForm'), SET_FIELDS));
  bindBackup();
}

// ---- backup / restore ----
const AB_FIELDS = [['auto_backup', $t('每天自动备份到服务器本地（数据目录下 backups/，凌晨 4 点后执行）'), 'check'], ['auto_backup_no_hist', $t('自动备份不含历史曲线'), 'check'], ['auto_backup_keep', $t('保留最近几份'), 'number']];
function backupSect() {
  return sect($t('备份与恢复'), ($t('备份文件是一个 .tar.gz，包含全部配置（data.json）和可选的历史曲线（history.gob），可用于迁移到新服务器。命令行：') + '<code>liteprobe backup --data DIR -o FILE</code> / <code>liteprobe restore --data DIR FILE</code>' + $t('（恢复前先停止服务）。')),
    `<div class="bk-grid">
      <div class="bk-box"><h4>${$t('导出')}</h4><label class="chk"><input type="checkbox" id="bkHist" checked><span>${$t('包含历史曲线（文件更大）')}</span></label>
        <a class="btn primary" id="bkExport" href="/api/admin/backup" download>${$t('下载备份')}</a></div>
      <div class="bk-box"><h4>${$t('导入')}</h4><p class="muted">${$t('上传备份后立即生效、无需重启；当前数据会先另存为')} <code>${$t('data.json.pre-import-时间')}</code>${$t('。当前登录不受影响，管理员密码以备份为准。')}</p>
        <input type="file" id="bkFile" accept=".gz,.tgz,application/gzip"><div id="bkInfo" class="muted"></div>
        <div class="acts"><button class="btn danger" id="bkImport" disabled>${$t('导入并替换当前数据')}</button></div></div>
    </div>
    <div class="dsect"><div id="abForm">${formHTML(AB_FIELDS, D.settings)}</div>
      <div class="acts"><button class="btn" id="abSave">${$t('保存自动备份设置')}</button><button class="btn" id="abNow">${$t('立即备份到本地')}</button></div>
      <div id="abList" class="bk-list"></div></div>`);
}
async function loadLocalBackups() {
  const el = $('#abList'); if (!el) return;
  try {
    const r = await api('/api/admin/backups');
    el.innerHTML = r.backups && r.backups.length ? `<div class="muted">${$t('服务器本地备份：')}</div>` + r.backups.map(b => `<div class="bk-item"><code class="trunc">${esc(b.name)}</code><span class="muted">${fmtBytes(b.size, 1)}</span><a class="btn sm" href="/api/admin/backups/${encodeURIComponent(b.name)}" download>${$t('下载')}</a></div>`).join('') : ('<div class="muted">' + $t('服务器本地还没有备份。') + '</div>');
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
      $('#bkInfo').innerHTML = `<span class="ok">${$t('✓ 有效备份')}</span>${$t('：{0} 个节点、{1} 个分组，{2}历史曲线{3}{4}', [r.nodes, r.groups, r.history ? $t('含') : $t('不含'), r.version ? $t('，来自 v') + esc(r.version) : '', r.created ? '，' + new Date(r.created * 1000).toLocaleString(LOCALE, { hour12: false }) : ''])}`;
      $('#bkImport').disabled = false;
    } catch (err) { $('#bkInfo').innerHTML = `<span class="bad">${esc(err.message)}</span>`; file = null; }
  };
  $('#bkImport').onclick = async () => {
    if (!file || !confirm($t('用备份替换当前全部数据？当前数据会另存为 pre-import 文件。'))) return;
    try { const r = await upload('/api/admin/restore', file); toast(`${$t('已恢复 {0} 个节点', [r.nodes])}`); await load(); }
    catch (err) { toast($t('失败：') + err.message); }
  };
  $('#abSave').onclick = () => act('/api/admin/settings', readForm($('#abForm'), AB_FIELDS));
  $('#abNow').onclick = async () => { try { const r = await api('/api/admin/backups', {}); toast($t('已备份：') + r.name); loadLocalBackups(); } catch (e) { toast($t('失败：') + e.message); } };
  loadLocalBackups();
}
async function upload(path, file) {
  const r = await fetch(path, { method: 'POST', credentials: 'same-origin', headers: { 'X-LP': '1', 'Content-Type': 'application/gzip' }, body: file });
  let j = null; try { j = await r.json(); } catch (e) { }
  if (!r.ok) throw new Error((j && j.error) || ('HTTP ' + r.status));
  return j;
}

// ---- shared bits for the v0.2.1 pages ----
const tmFull = ts => ts ? new Date(ts * 1000).toLocaleString(LOCALE, { hour12: false }) : '-';
const pctBar = (v, cls) => `<span class="mbar"><i class="${cls || lvl(v, 70, 90)}" style="width:${Math.max(0, Math.min(100, v)).toFixed(1)}%"></i></span>`;
const nodeLink = (id, name, cc) => `<a class="rk-name" href="/node?id=${encodeURIComponent(id)}" title="${esc(name)}"><span class="flag">${flag(cc)}</span><span class="nm">${esc(name)}</span></a>`;
function download(name, text, type = 'text/plain') {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: type + ';charset=utf-8' })); a.download = name;
  document.body.appendChild(a); a.click(); setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 500);
}
const EVENT_KINDS = { offline: $t('上下线'), cpu: 'CPU', mem: $t('内存'), disk: $t('硬盘'), loss: $t('丢包'), latency: $t('延迟'), net: $t('线路'), traffic: $t('流量'), renew: $t('到期'), service: $t('服务'), ssl: $t('证书'), test: $t('测试') };
const evList = evs => evs.length ? `<div class="evs">${evs.map(e => `<div class="ev ev-${esc(e.state)}"><div class="ev-h"><span class="tag ${e.state === 'resolved' ? 'ok-t' : e.state ? 'bad' : ''}">${esc(EVENT_KINDS[e.kind] || e.kind)}</span><b>${esc(e.title)}</b><span class="spacer"></span><span class="muted num">${tmFull(e.time)}</span></div>${e.message ? `<div class="ev-m">${esc(e.message)}</div>` : ''}</div>`).join('')}</div>` : empty($t('暂无告警'));

// ---- dashboard ----
let DASH = null;
async function dashboard(quiet) {
  if (!quiet) $('#pane').innerHTML = pageHead($t('仪表盘'), $t('节点状态、到期、流量与线路质量一览，每 10 秒刷新。')) + ('<div class="card empty muted">' + $t('加载中…') + '</div>');
  try { DASH = await api('/api/admin/dashboard'); } catch (e) { if (!quiet) $('#pane').innerHTML = pageHead($t('仪表盘')) + `<div class="card bad">${esc(e.message)}</div>`; return; }
  if (tab !== 'dashboard') return;
  const d = DASH;
  const exp7 = (d.expiring || []).filter(x => x.days <= 7), exp30 = d.expiring || [];
  const stat = (label, v, cls, sub, href) => `<a class="stat ${cls || ''}" ${href ? `href="${href}"` : ''}><span class="stat-l">${label}</span><b class="num">${v}</b>${sub ? `<span class="stat-s">${sub}</span>` : ''}</a>`;
  const rank = (list, fmt, bar) => list && list.length ? `<div class="rank">${list.map((x, i) => `<div class="rk"><span class="rk-i num">${i + 1}</span>${nodeLink(x.id, x.name, x.country)}${bar ? pctBar(x.value) : ''}<span class="rk-v num">${fmt(x.value)}</span></div>`).join('')}</div>` : ('<div class="muted dz">' + $t('暂无数据') + '</div>');
  const expRow = x => `<div class="rk">${nodeLink(x.id, x.name, x.country)}<span class="rk-x">${x.auto_renew ? ('<span class="tag ok-t">' + $t('自动续费') + '</span>') : ''}${x.price > 0 ? `<span class="muted num">${esc(moneyStr(x, x.price))}${x.cycle ? '/' + esc(cycleShort(x.cycle)) : ''}</span>` : ''}</span><span class="rk-v num ${x.days < 0 ? 'bad' : x.days <= 7 ? 'warn' : ''}">${x.days < 0 ? $t('已过期 ') + (-x.days) + $t(' 天') : x.days === 0 ? $t('今天到期') : x.days + $t(' 天')}</span></div>`;
  const nets = (d.nets || []).map(x => `<div class="rk">${nodeLink(x.id, x.name, x.country)}<span class="tag">${esc(x.line || x.key)}</span><span class="rk-v num"><span class="${latLvl(x.avg)}">${x.avg < 0 ? $t('超时') : Math.round(x.avg) + 'ms'}</span> · <span class="${lossLvl(x.loss)}">${(+x.loss).toFixed(0)}%</span></span></div>`).join('');
  $('#pane').innerHTML = pageHead($t('仪表盘'), $t('节点状态、到期、流量与线路质量一览，每 10 秒刷新。')) +
    `<div class="stats">
      ${stat($t('在线'), d.online, 'ok', d.total ? Math.round(d.online * 100 / d.total) + '%' : '', '#nodes')}
      ${stat($t('离线'), d.offline, d.offline ? 'bad' : '', '', '#nodes')}
      ${stat($t('待接入'), d.pending, d.pending ? 'warn' : '', '', '#nodes')}
      ${stat($t('总数'), d.total, '', d.hidden ? `${$t('隐藏 {0}', [d.hidden])}` : '', '#nodes')}
      ${stat($t('7 天内到期'), exp7.length, exp7.length ? 'warn' : '', `${$t('30 天内 {0}', [exp30.length])}`)}
      ${stat($t('24h 流量'), fmtBytes(d.traffic_in + d.traffic_out, 1), '', `↑ ${fmtTraffic(d.traffic_out)} · ↓ ${fmtTraffic(d.traffic_in)}`)}
    </div>
    <div class="dash">
      <section class="card dz-card"><h3>${$t('即将到期')} <span class="muted">${$t('30 天内')}</span></h3>${exp30.length ? `<div class="rank">${exp30.map(expRow).join('')}</div>` : ('<div class="muted dz">' + $t('30 天内没有到期的节点') + '</div>')}</section>
      <section class="card dz-card" id="linesCard">${linesCard(d, nets)}</section>
      <section class="card dz-card"><h3>CPU Top 5</h3>${rank(d.cpu_top, v => v.toFixed(1) + '%', true)}</section>
      <section class="card dz-card"><h3>${$t('内存 Top 5')}</h3>${rank(d.mem_top, v => v.toFixed(1) + '%', true)}</section>
      <section class="card dz-card"><h3>${$t('24h 流量 Top 5')}</h3>${rank(d.traffic_top, v => fmtBytes(v, 1), false)}</section>
      <section class="card dz-card"><h3>${$t('最近告警')}</h3>${(d.events || []).length ? `<div class="rank">${d.events.slice().reverse().map(e => `<div class="rk rk-ev"><span class="tag ${e.state === 'resolved' ? 'ok-t' : 'bad'}">${esc(EVENT_KINDS[e.kind] || e.kind)}</span><span class="rk-msg" title="${esc(e.message)}">${esc(e.message || e.title)}</span><span class="rk-v muted num">${fmtAgo(e.time)}</span></div>`).join('')}</div>` : ('<div class="muted dz">' + $t('暂无告警') + '</div>')}</section>
    </div>`;
  // 最优 / 最差 切换、最优里的线路切换：只重绘这张卡片
  chipInView();
  $('#linesCard').onclick = e => {
    const b = e.target.closest('[data-lv],[data-ln]'); if (!b) return;
    if (b.dataset.lv) { DASH_LV = b.dataset.lv; localStorage.setItem('lp-dash-lines', DASH_LV); }
    if (b.dataset.ln) { DASH_LN = b.dataset.ln; localStorage.setItem('lp-dash-line', DASH_LN); }
    const sc = ($('#linesCard .dz-lines') || {}).scrollLeft || 0;
    $('#linesCard').innerHTML = linesCard(DASH, nets);
    const dl = $('#linesCard .dz-lines'); if (dl) dl.scrollLeft = sc;
    chipInView();
  };
}
// 线路卡片：三网 + 勾选了「显示在仪表盘线路排行」的延迟任务，每条线路一个标签。
// 最优（每条最多 5 台：丢包低于阈值的按延迟排，不足时按丢包补齐并标「超阈值」）/ 最差（丢包优先，再看延迟）
// keep the selected line tab visible when the tab row scrolls sideways (phones)
function chipInView() {
  const dl = $('#linesCard .dz-lines'), c = dl && dl.querySelector('.chip.on');
  if (!c || dl.scrollWidth <= dl.clientWidth) return;
  const l = c.offsetLeft - dl.offsetLeft, r = l + c.offsetWidth;
  if (l < dl.scrollLeft) dl.scrollLeft = l - 8;
  else if (r > dl.scrollLeft + dl.clientWidth - 18) dl.scrollLeft = r - dl.clientWidth + 26;
}
let DASH_LV = localStorage.getItem('lp-dash-lines') === 'worst' ? 'worst' : 'best', DASH_LN = localStorage.getItem('lp-dash-line') || '';
function linesCard(d, worstAll) {
  const best = d.best || [], worst = d.worst;
  const seg = `<span class="dz-seg" role="tablist"><button type="button" role="tab" data-lv="best" class="${DASH_LV === 'best' ? 'on' : ''}" aria-selected="${DASH_LV === 'best'}">${$t('最优')}</button><button type="button" role="tab" data-lv="worst" class="${DASH_LV === 'worst' ? 'on' : ''}" aria-selected="${DASH_LV === 'worst'}">${$t('最差')}</button></span>`;
  const thr = +(d.best_max_loss || 10);
  const custom = best.some(x => x.key.startsWith('p:'));
  const head = `<h3><span class="dz-tt">${custom ? $t('线路排行') : $t('三网线路')}</span> <span class="muted dz-sub">${DASH_LV === 'best' ? $t('延迟最低 · 丢包 &lt; {0}%', [thr]) : $t('丢包优先')}</span><span class="spacer"></span>${seg}</h3>`;
  const none = '<div class="muted dz">' + $t('暂无数据') + '</div>';
  // an older server without per-line worst lists: the mixed list as before
  if (DASH_LV === 'worst' && !worst) return head + (worstAll ? `<div class="rank">${worstAll}</div>` : none);
  const lines = DASH_LV === 'worst' ? worst : best;
  if (!lines.length) return head + none;
  const cur = lines.find(x => x.key === DASH_LN) || lines.find(x => x.nodes.length) || lines[0];
  const chips = lines.length > 1 ? `<div class="dz-lines" role="tablist">${lines.map(x => `<button type="button" role="tab" class="chip${x.key === cur.key ? ' on' : ''}${x.key.startsWith('p:') ? ' cust' : ''}" aria-selected="${x.key === cur.key}" data-ln="${esc(x.key)}" title="${esc(x.line || x.key)}">${esc(x.line || x.key)}</button>`).join('')}</div>` : `<div class="dz-lines"><span class="tag">${esc(cur.line || cur.key)}</span></div>`;
  if (!cur.nodes.length) return head + chips + '<div class="muted dz">' + (cur.key.startsWith('p:') ? $t('该任务暂无在线来源节点的有效数据') : $t('该网络暂无在线节点数据')) + '</div>';
  const overTip = esc($t('丢包超过阈值 {0}%，仅用于补足 5 台', [thr]));
  return head + chips + `<div class="rank">${cur.nodes.map((x, i) => `<div class="rk${x.over ? ' rk-over' : ''}"${x.over ? ` title="${overTip}"` : ''}><span class="rk-i num">${i + 1}</span>${nodeLink(x.id, x.name, x.country)}${x.over ? `<span class="tag warn rk-tag">${$t('超阈值')}</span>` : ''}<span class="rk-v num"><span class="${latLvl(x.avg)}">${x.avg >= 0 ? Math.round(x.avg) + 'ms' : $t('超时')}</span> · <span class="${lossLvl(x.loss)}">${(+x.loss).toFixed(0)}%</span></span></div>`).join('')}</div>`;
}

// ---- nodes: batch actions ----
function batchBar() {
  return `<div class="batchbar card" id="batchBar"><label class="chk"><input type="checkbox" id="selAll"><span>${$t('全选')}</span></label><b class="num" id="selN"></b>
    <div class="bb-acts" id="bbActs"><select id="bbGroup" aria-label="${$t('移动到分组')}"><option value="">${$t('移动到分组…')}</option>${D.groups.map(g => `<option value="${esc(g.id)}">${esc(grpName(g.name))}</option>`).join('')}</select>
    <button class="btn sm" data-op="hide">${$t('隐藏')}</button><button class="btn sm" data-op="unhide">${$t('取消隐藏')}</button><button class="btn sm" data-op="mute">${$t('静音')}</button><button class="btn sm" data-op="unmute">${$t('取消静音')}</button>
    <button class="btn sm" data-op="renew_on">${$t('开启自动续费')}</button><button class="btn sm" data-op="renew_off">${$t('关闭自动续费')}</button><button class="btn sm" data-op="nonets_on">${$t('不测三网')}</button><button class="btn sm" data-op="nonets_off">${$t('恢复测三网')}</button><button class="btn sm" data-op="export">${$t('导出 CSV')}</button><button class="btn sm danger" data-op="delete">${$t('删除')}</button>
    <button class="btn sm ghost" id="bbClear">${$t('取消选择')}</button></div></div>`;
}
function syncSel() {
  const ids = (D.nodes || []).map(n => n.id);
  $$('[data-nsel]').forEach(c => c.checked = SEL.has(c.dataset.nsel));
  $('#selN').textContent = SEL.size ? `${$t('已选 {0} 台', [SEL.size])}` : $t('多选节点可批量操作');
  $('#bbActs').hidden = !SEL.size;
  $('#selAll').checked = SEL.size > 0 && ids.every(id => SEL.has(id));
  $('#selAll').indeterminate = SEL.size > 0 && !$('#selAll').checked;
}
const CSV_COLS = [['name', $t('名称')], ['group', $t('分组')], ['country', $t('国家')], ['online', $t('在线')], ['pending', $t('待接入')], ['hidden', $t('隐藏')], ['mute', $t('静音')], ['os', $t('系统')], ['arch', $t('架构')],
  ['ipv4', 'IPv4'], ['ipv6', 'IPv6'], ['version', $t('Agent 版本')], ['expire', $t('到期')], ['auto_renew', $t('自动续费')], ['no_nets', $t('不测三网')], ['price', $t('价格')], ['currency', $t('币种')], ['cycle', $t('周期')], ['quota_gb', $t('流量配额GB')],
  ['labels', $t('配置')], ['tags', $t('标签')], ['public_remark', $t('公开备注')], ['remark', $t('私有备注')]];
function toCSV(rows) {
  const cell = v => { v = typeof v === 'boolean' ? (v ? $t('是') : $t('否')) : String(v ?? ''); return /[",\n\r]/.test(v) || /^[=+\-@]/.test(v) ? '"' + v.replace(/^([=+\-@])/, "'$1").replace(/"/g, '""') + '"' : v; };
  return '\ufeff' + [CSV_COLS.map(c => c[1]).join(','), ...rows.map(r => CSV_COLS.map(c => cell(r[c[0]])).join(','))].join('\r\n');
}
async function batch(op, extra = {}) {
  const ids = [...SEL];
  if (!ids.length) return;
  if (op === 'delete' && !confirm(`${$t('确定删除选中的 {0} 个节点？历史数据也会删除，无法撤销。', [ids.length])}`)) return;
  try {
    const r = await api('/api/admin/nodes/batch', { ids, op, ...extra });
    if (op === 'export') { download(`liteprobe-nodes-${new Date().toISOString().slice(0, 10)}.csv`, toCSV(r.nodes), 'text/csv'); toast(`${$t('已导出 {0} 个节点', [r.nodes.length])}`); return; }
    if (op === 'delete') SEL.clear();
    toast(`${$t('已处理 {0} 个节点', [r.count])}`); await load();
  } catch (e) { toast($t('失败：') + e.message); }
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
  ['offline', $t('上下线'), $t('离线超过'), $t('秒'), false, $t('节点断开超过该时长发送离线通知，回来时发送恢复；节点可单独设置宽限秒数')],
  ['cpu', 'CPU', $t('使用率 ≥'), '%', true], ['mem', $t('内存'), $t('使用率 ≥'), '%', true], ['disk', $t('硬盘'), $t('使用率 ≥'), '%', true],
  ['loss', $t('三网丢包'), $t('丢包率 ≥'), '%', true], ['latency', $t('三网延迟'), $t('平均延迟 ≥'), 'ms', true],
  ['traffic', $t('流量配额'), $t('本月已用 ≥'), '%', false, $t('仅对设置了月流量配额的节点生效')], ['renew', $t('到期提醒'), $t('到期前'), $t('天'), false, $t('每天最多提醒一次')],
  ['service', $t('服务故障'), $t('连续失败'), $t('次'), false], ['ssl', $t('SSL 证书'), $t('到期前'), $t('天'), false, $t('每天最多提醒一次')],
];
const CH_TYPES = {
  telegram: ['Telegram', [['token', 'Bot Token', 'password'], ['chat', 'Chat ID']]],
  webhook: ['Webhook', [['url', $t('URL（POST JSON：event / title / text）'), 'text', { wide: true }]]],
  bark: ['Bark', [['token', 'Device Key', 'password'], ['url', $t('服务器（留空用 https://api.day.app）')]]],
  smtp: [$t('邮件 SMTP'), [['host', $t('SMTP 服务器')], ['port', $t('端口（留空按加密方式 587/465/25）'), 'number'], ['tls', $t('加密'), 'select', [['starttls', 'STARTTLS'], ['ssl', 'SSL/TLS'], ['none', $t('不加密')]]],
    ['user', $t('用户名')], ['pass', $t('密码 / 授权码'), 'password'], ['from', $t('发件人（留空同用户名）')], ['to', $t('收件人（多个用逗号分隔）'), 'text', { wide: true }]]],
  wecom: [$t('企业微信'), [['url', $t('群机器人 Webhook 地址'), 'text', { wide: true }]]],
  dingtalk: [$t('钉钉'), [['url', $t('机器人 Webhook 地址'), 'text', { wide: true }], ['secret', $t('加签密钥（可选）'), 'password']]],
  feishu: [$t('飞书'), [['url', $t('机器人 Webhook 地址'), 'text', { wide: true }], ['secret', $t('签名校验密钥（可选）'), 'password']]],
};
const TPL_VARS = [['title', $t('标题（🔴 告警 / 🟢 恢复）')], ['message', $t('事件内容')], ['node', $t('节点名')], ['kind', $t('类型')], ['state', $t('状态')], ['site', $t('站点标题')], ['time', $t('时间')]];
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
  const nlang = AL.lang === 'en' ? 'en' : 'zh';
  AL.channels = AL.channels || []; AL.rules = AL.rules || {};
  const chans = AL.channels;
  const ruleRow = ([k, label, cond, unit, dur, hint]) => {
    const r = AL.rules[k] || {};
    return `<div class="rule ${r.enabled ? '' : 'off'}" data-rule="${k}">
      <label class="chk rule-n"><input type="checkbox" name="enabled" ${r.enabled ? 'checked' : ''}><span><b>${label}</b>${hint ? `<small class="muted">${hint}</small>` : ''}</span></label>
      <div class="rule-c"><span class="muted">${cond}</span><input name="threshold" type="number" step="any" inputmode="decimal" value="${esc(r.threshold ?? '')}" aria-label="${$t('{0}阈值', [label])}"><span class="muted">${unit}</span></div>
      <div class="rule-c">${dur ? `<span class="muted">${$t('持续')}</span><input name="minutes" type="number" inputmode="numeric" value="${esc(r.minutes ?? 0)}" aria-label="${$t('{0}持续分钟', [label])}"><span class="muted">${$t('分钟')}</span>` : '<span class="muted">—</span>'}</div>
      <div class="rule-ch">${chans.length ? chans.map(c => `<label class="chip"><input type="checkbox" name="ch" value="${esc(c.id)}" ${(r.channels || []).includes(c.id) ? 'checked' : ''}><span>${esc(c.name)}</span></label>`).join('') : ('<span class="muted">' + $t('先添加渠道') + '</span>')}</div>
      <label class="chk rule-r"><input type="checkbox" name="recover" ${r.no_recover ? '' : 'checked'}><span>${$t('恢复通知')}</span></label>
    </div>`;
  };
  $('#pane').innerHTML = pageHead($t('通知'), $t('按事件设置阈值、持续时间和发送渠道；单个节点可在「节点 → 编辑」里静音或设置离线宽限。')) +
    sect($t('总开关'), '', `<div class="form" id="alGlobal">${fieldHTML(['cooldown_min', $t('仍在告警时重复提醒间隔（分钟，0 = 不重复）'), 'number'], AL.cooldown_min)}</div>
      <div class="chks">${fieldHTML(['enabled', $t('启用通知'), 'check'], AL.enabled)}</div>`) +
    sect($t('通知渠道'), $t('每个渠道可单独测试；规则不选渠道时发送到全部已启用渠道。'),
      chans.length ? `<div class="chans">${chans.map(c => `<div class="chan ${c.enabled ? '' : 'off'}"><span class="tag">${esc((CH_TYPES[c.type] || [c.type])[0])}</span><b class="nm">${esc(c.name)}</b><span class="muted trunc">${esc(chanSummary(c))}</span>${c.enabled ? '' : ('<span class="tag">' + $t('已停用') + '</span>')}<span class="spacer"></span>
        <span class="acts"><button class="btn sm" data-test="${esc(c.id)}">${$t('测试')}</button><button class="btn sm" data-chedit="${esc(c.id)}">${$t('编辑')}</button><button class="btn sm danger" data-chdel="${esc(c.id)}">${$t('删除')}</button></span></div>`).join('')}</div>` : ('<p class="muted">' + $t('还没有通知渠道。') + '</p>'),
      `<button class="btn primary" id="addChan">${$t('+ 添加渠道')}</button>`) +
    sect($t('事件规则'), $t('阈值、持续时间与渠道。资源和三网规则需在持续时间内一直超过阈值才发送，避免抖动误报。'),
      `<div class="rules" id="rules"><div class="rule rule-head"><span>${$t('事件')}</span><span>${$t('阈值')}</span><span>${$t('持续')}</span><span>${$t('渠道（不选 = 全部）')}</span><span>${$t('恢复')}</span></div>${RULES.map(ruleRow).join('')}</div>`) +
    sect($t('消息模板'), $t('可用变量：') + TPL_VARS.map(([k, v]) => `<code title="${v}">{{${k}}}</code>`).join(' '),
      `<div class="form" id="alTpl"><div class="fld"><label>${$t('通知语言')}</label><select name="lang" data-i18n-skip><option value="zh" ${nlang === 'zh' ? 'selected' : ''}>中文</option><option value="en" ${nlang === 'en' ? 'selected' : ''}>English</option></select></div>
       <div class="fld wide"><label>${$t('标题')}</label><input name="title_tpl" value="${esc(AL.title_tpl || '')}"></div>
       <div class="fld wide"><label>${$t('正文')}</label><textarea name="body_tpl" rows="3" data-i18n-skip>${esc(bodyFor(nlang, AL.body_tpl))}</textarea></div></div>
       <div class="tpl-prev"><div class="muted">${$t('预览')}</div><pre id="tplPrev" data-i18n-skip></pre></div>`) +
    `<div class="savebar"><button class="btn primary" id="saveAlert">${$t('保存通知设置')}</button></div>
    <div class="section"><h3 class="stitle">${$t('最近通知')}</h3>${evList((D.events || []).slice().reverse())}</div>`;
  const prev = () => {
    const en = $('[name=lang]').value === 'en';
    const e = en ? { title: '🔴 Alert', message: '[Sample node] CPU usage 95% ≥ 90% (for 5 min)', node: 'Sample node', kind: 'CPU', state: 'Alert' }
      : { title: '🔴 告警', message: '[示例节点] CPU 使用率 95% ≥ 90%（持续 5 分钟）', node: '示例节点', kind: 'CPU', state: '告警' };
    Object.assign(e, { site: siteTitle(D.settings.site_title), time: new Date().toLocaleString(en ? 'en-US' : 'zh-CN', { hour12: false }) });
    $('#tplPrev').textContent = renderTpl($('[name=title_tpl]').value, e) + '\n' + renderTpl($('[name=body_tpl]').value, e);
  };
  $('#alTpl').oninput = prev; prev();
  // 切换通知语言时，未改动过的默认正文跟着换成该语言的默认模板
  $('[name=lang]').onchange = e => { const b = $('[name=body_tpl]'); if (Object.values(DEF_BODY).includes(b.value)) b.value = DEF_BODY[e.target.value]; prev(); };
  $$('.rule[data-rule] [name=enabled]').forEach(c => c.onchange = () => c.closest('.rule').classList.toggle('off', !c.checked));
  $('#saveAlert').onclick = () => saveAlert($t('已保存'));
  $('#addChan').onclick = () => editChan({ type: 'telegram', enabled: true });
  $$('[data-chedit]').forEach(b => b.onclick = () => editChan(chans.find(c => c.id === b.dataset.chedit)));
  $$('[data-chdel]').forEach(b => b.onclick = () => { if (!confirm($t('删除该渠道？'))) return; AL.channels = chans.filter(c => c.id !== b.dataset.chdel); saveAlert($t('已删除')); });
  $$('[data-test]').forEach(b => b.onclick = async () => {
    b.disabled = true;
    try { await api('/api/admin/alert/test', { channel: b.dataset.test }); toast($t('测试消息已发送')); } catch (e) { toast($t('发送失败：') + e.message); }
    b.disabled = false;
  });
}
// 通知默认正文（与服务端 DefaultBodyTpl / DefaultBodyTplEn 一致；属于数据，不走界面翻译）
const DEF_BODY = { zh: '{{message}}\n\u65f6\u95f4\uff1a{{time}}', en: '{{message}}\nTime: {{time}}' };
const bodyFor = (lang, tpl) => !tpl || Object.values(DEF_BODY).includes(tpl) ? DEF_BODY[lang] : tpl;
function readAlert() {
  const a = { ...AL, ...readForm($('#alGlobal'), [['cooldown_min', '', 'number']]), enabled: $('[name=enabled]', $('#alGlobal').parentElement).checked };
  Object.assign(a, readForm($('#alTpl'), [['title_tpl'], ['body_tpl'], ['lang']]));
  a.rules = {};
  $$('.rule[data-rule]').forEach(el => {
    const k = el.dataset.rule;
    a.rules[k] = { enabled: $('[name=enabled]', el).checked, threshold: +$('[name=threshold]', el).value || 0, minutes: $('[name=minutes]', el) ? +$('[name=minutes]', el).value || 0 : 0,
      channels: $$('[name=ch]:checked', el).map(c => c.value), no_recover: !$('[name=recover]', el).checked };
  });
  return a;
}
async function saveAlert(msg) { return act('/api/admin/settings', { alert: readAlert() }, msg); }
function chanFields(type) { return [['name', $t('名称')], ...(CH_TYPES[type] || [, []])[1]]; }
function editChan(c) {
  c = { ...c };
  const body = () => `<div class="form"><div class="fld"><label>${$t('类型')}</label><select id="chType">${Object.entries(CH_TYPES).map(([k, v]) => `<option value="${k}" ${k === c.type ? 'selected' : ''}>${v[0]}</option>`).join('')}</select></div></div>
    <div id="chF">${formHTML(chanFields(c.type), c)}</div><div class="chks">${fieldHTML(['enabled', $t('启用'), 'check'], c.enabled)}</div>
    <div class="acts"><button type="button" class="btn" id="chTest">${$t('用当前填写发送测试')}</button><span id="chTestRes" class="muted"></span></div>`;
  dialog(c.id ? $t('编辑渠道') : $t('添加渠道'), body(), async root => {
    const o = { ...c, ...readForm(root, chanFields(c.type)), type: c.type, enabled: $('[name=enabled]', root).checked };
    if (!o.name) o.name = CH_TYPES[o.type][0];
    const prev = AL.channels;
    AL.channels = c.id ? AL.channels.map(x => x.id === c.id ? o : x) : [...AL.channels, o];
    const okd = await saveAlert($t('渠道已保存'));
    if (!okd) AL.channels = prev;
    return okd;
  });
  const bind = () => {
    $('#chType').onchange = e => { Object.assign(c, readForm($('#dlgBody'), chanFields(c.type))); c.type = e.target.value; $('#chF').innerHTML = formHTML(chanFields(c.type), c); };
    $('#chTest').onclick = async () => {
      const o = { ...c, ...readForm($('#dlgBody'), chanFields(c.type)), type: c.type };
      $('#chTestRes').textContent = $t('发送中…');
      try { await api('/api/admin/alert/test', { ch: o }); $('#chTestRes').innerHTML = ('<span class="ok">' + $t('✓ 已发送') + '</span>'); } catch (e) { $('#chTestRes').innerHTML = `<span class="bad">${esc(e.message)}</span>`; }
    };
  };
  bind();
}

// ---- site ----
const SITE_FIELDS = [['site_title', $t('站点标题')], ['site_desc', $t('站点描述（搜索引擎与分享卡片显示）'), 'text', { wide: true }],
  ['favicon', $t('网站图标 URL（https:// 或 /path，留空用默认）'), 'text', { wide: true, ph: 'https://example.com/favicon.png' }],
  ['header_html', $t('自定义 Header HTML（插入公开页面顶部）'), 'textarea'], ['footer_html', $t('自定义 Footer HTML（插入公开页面底部，可放备案号、统计代码）'), 'textarea']];
function site() {
  const st = D.settings, now = Date.now() / 1000;
  const shares = (st.shares || []).filter(s => !s.expires || s.expires > now);
  const shareURL = s => `${D.base_url}/?share=${encodeURIComponent(s.token)}`;
  $('#pane').innerHTML = pageHead($t('站点'), $t('公开页面的外观与访问控制。公开页面与公开接口从不显示 IP。')) +
    sect($t('外观'), '', `<div id="siteForm">${formHTML(SITE_FIELDS, st)}</div>`, ('<button class="btn primary" id="saveSite">' + $t('保存') + '</button>')) +
    sect($t('访问控制'), $t('私有站点：首页、节点页和公开接口都需要登录或分享链接；公开 API 设置了 Token 时仍可凭 Token 访问。'),
      `<label class="chk big"><input type="checkbox" id="privChk" ${st.private ? 'checked' : ''}><span>${$t('私有站点{0}', [st.private ? (' <span class="tag warn">' + $t('已开启') + '</span>') : ''])}</span></label>`) +
    sect($t('分享链接'), $t('给不登录的人临时查看私有站点（只读，权限与公开访客相同）。到期或撤销后立即失效。'),
      shares.length ? `<div class="shares">${shares.map(s => `<div class="share"><div class="share-h"><b>${esc(s.name || $t('未命名'))}</b><span class="muted">${s.expires ? $t('有效至 ') + tmFull(s.expires) : $t('永久有效')}</span><span class="muted">${$t('创建于 {0}', [tmFull(s.created)])}</span></div>
        <div class="share-u"><code class="trunc">${esc(shareURL(s))}</code><span class="acts"><button class="btn sm" data-scopy="${esc(shareURL(s))}">${$t('复制')}</button><button class="btn sm danger" data-sdel="${esc(s.token)}">${$t('撤销')}</button></span></div></div>`).join('')}</div>`
        : ('<p class="muted">' + $t('还没有分享链接。') + '</p>'), ('<button class="btn primary" id="addShare">' + $t('+ 创建分享链接') + '</button>'));
  $('#saveSite').onclick = () => act('/api/admin/settings', readForm($('#siteForm'), SITE_FIELDS));
  $('#privChk').onchange = e => {
    if (e.target.checked && !confirm($t('开启后未登录的访客将无法查看首页和节点页，确定开启私有站点？'))) { e.target.checked = false; return; }
    act('/api/admin/settings', { private: e.target.checked }, e.target.checked ? $t('已开启私有站点') : $t('已关闭私有站点'));
  };
  $$('[data-scopy]').forEach(b => b.onclick = () => copy(b.dataset.scopy));
  $$('[data-sdel]').forEach(b => b.onclick = () => confirm($t('撤销后该链接立即失效，继续？')) && act('/api/admin/share/delete', { token: b.dataset.sdel }, $t('已撤销')));
  $('#addShare').onclick = () => dialog($t('创建分享链接'), `<div class="form"><div class="fld"><label>${$t('名称（备注给谁）')}</label><input name="name" maxlength="50"></div>
    <div class="fld"><label>${$t('有效期')}</label><select name="hours"><option value="1">${$t('1 小时')}</option><option value="24" selected>${$t('1 天')}</option><option value="168">${$t('7 天')}</option><option value="720">${$t('30 天')}</option><option value="0">${$t('永久')}</option></select></div></div>
    ${st.private ? '' : ('<p class="warn">' + $t('当前站点是公开的，分享链接只在开启私有站点后才有意义。') + '</p>')}`, async root => {
    try {
      const r = await api('/api/admin/share', { name: $('[name=name]', root).value.trim(), hours: +$('[name=hours]', root).value });
      copy(r.url); await load();
    } catch (e) { toast($t('失败：') + e.message); return false; }
  }, $t('创建并复制'));
}

// ---- account security ----
function uaShort(ua) {
  if (!ua) return $t('未知设备');
  const b = /Edg\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : /curl|Go-http|python/i.test(ua) ? $t('脚本') : $t('浏览器');
  const o = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Windows/.test(ua) ? 'Windows' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : '';
  return b + (o ? ' · ' + o : '');
}
async function security() {
  const st = D.settings;
  $('#pane').innerHTML = pageHead($t('账号安全'), ($t('管理员密码、两步验证与登录设备。忘记密码或丢失验证器时，可在服务器上执行') + ' <code>' + $t('liteprobe passwd --data 数据目录 --password 新密码 --reset-2fa') + '</code>' + $t('（先停止服务）。'))) +
    sect($t('修改密码'), $t('需要输入当前密码；修改后其他设备会退出登录，本设备保持登录。'), `<div class="form" id="pwForm">
      <div class="fld"><label>${$t('当前密码')}</label><input type="password" name="old" autocomplete="current-password"></div>
      <div class="fld"><label>${$t('新密码（至少 8 位）')}</label><input type="password" name="new" autocomplete="new-password"></div>
      <div class="fld"><label>${$t('再次输入新密码')}</label><input type="password" name="new2" autocomplete="new-password"></div></div>`, ('<button class="btn primary" id="savePw">' + $t('修改密码') + '</button>')) +
    sect(`${$t('两步验证 {0}', [st.totp_enabled ? ('<span class="tag ok-t">' + $t('已开启') + '</span>') : ('<span class="tag">' + $t('未开启') + '</span>')])}`, $t('登录时除密码外还需输入验证器 App（Google Authenticator、1Password、Authy 等）生成的 6 位动态码。'),
      st.totp_enabled ? `<p>${$t('剩余备用码')} <b class="num">${st.totp_backup_left}</b> ${$t('个{0}。', [st.totp_backup_left <= 3 ? (' <span class="warn">' + $t('（快用完了，关闭后重新开启可生成新的备用码）') + '</span>') : ''])}</p>` : '<div id="totpBox"></div>',
      st.totp_enabled ? ('<button class="btn danger" id="totpOff">' + $t('关闭两步验证') + '</button>') : ('<button class="btn primary" id="totpOn">' + $t('开启两步验证') + '</button>')) +
    sect($t('登录会话'), $t('每次登录生成一个会话，7 天有效。不认识的设备可以立即撤销。'), ('<div id="sessBox" class="muted">' + $t('加载中…') + '</div>'), ('<button class="btn danger" id="revokeOthers">' + $t('退出其他所有设备') + '</button>'));
  $('#savePw').onclick = async () => {
    const f = $('#pwForm'), o = $('[name=old]', f).value, n = $('[name=new]', f).value;
    if (n !== $('[name=new2]', f).value) { toast($t('两次输入的新密码不一致')); return; }
    try { const r = await api('/api/admin/password', { old: o, new: n }); toast(`${$t('密码已修改{0}', [r.revoked ? `${$t('，已退出其他 {0} 个设备', [r.revoked])}` : ''])}`); security(); } catch (e) { toast($t('失败：') + e.message); }
  };
  if ($('#totpOn')) $('#totpOn').onclick = totpSetup;
  if ($('#totpOff')) $('#totpOff').onclick = () => dialog($t('关闭两步验证'), ('<div class="form"><div class="fld wide"><label>' + $t('输入管理员密码确认') + '</label><input type="password" name="password" autocomplete="current-password"></div></div>'),
    root => act('/api/admin/totp/disable', { password: $('[name=password]', root).value }, $t('两步验证已关闭')), $t('关闭'));
  $('#revokeOthers').onclick = async () => { if (!confirm($t('退出除本设备外的所有登录？'))) return; const r = await api('/api/admin/sessions/revoke', { all: true }).catch(e => (toast($t('失败：') + e.message), null)); if (r) { toast(`${$t('已退出 {0} 个设备', [r.revoked])}`); loadSessions(); } };
  loadSessions();
}
async function loadSessions() {
  const box = $('#sessBox'); if (!box) return;
  let r; try { r = await api('/api/admin/sessions'); } catch (e) { box.textContent = e.message; return; }
  box.classList.remove('muted');
  box.innerHTML = `<div class="sess">${(r.sessions || []).map(s => `<div class="ses ${s.current ? 'cur' : ''}"><div class="ses-h"><b>${esc(uaShort(s.ua))}</b>${s.current ? ('<span class="tag ok-t">' + $t('本设备') + '</span>') : ''}<span class="muted num">${esc(s.ip || '-')}</span></div>
    <div class="ses-m muted"><span>${$t('登录 {0}', [tmFull(s.created)])}</span><span>${$t('最近活动 {0}', [fmtAgo(s.last_seen)])}</span></div><div class="ses-ua muted" title="${esc(s.ua)}">${esc(s.ua || '')}</div>
    ${s.current ? '' : `<button class="btn sm danger" data-revoke="${esc(s.id)}">${$t('撤销')}</button>`}</div>`).join('')}</div>`;
  $$('[data-revoke]').forEach(b => b.onclick = async () => { try { await api('/api/admin/sessions/revoke', { id: b.dataset.revoke }); toast($t('已撤销')); loadSessions(); } catch (e) { toast($t('失败：') + e.message); } });
}
async function totpSetup() {
  let r; try { r = await api('/api/admin/totp/setup', {}); } catch (e) { toast($t('失败：') + e.message); return; }
  $('#totpOn').hidden = true;
  $('#totpBox').innerHTML = `<div class="totp"><img class="qr" src="/api/admin/totp/qr.png?t=${Date.now()}" alt="${$t('两步验证二维码')}" width="196" height="196">
    <div class="totp-s"><ol class="tight"><li>${$t('用验证器 App 扫描二维码，或手动输入密钥：')}<br><code class="secret">${esc(r.secret.replace(/(.{4})/g, '$1 ').trim())}</code> <button class="btn sm" id="cpSec">${$t('复制')}</button></li>
    <li>${$t('输入管理员密码和 App 显示的 6 位验证码完成开启：')}</li></ol>
    <div class="row"><input id="totpPass" type="password" autocomplete="current-password" placeholder="${$t('管理员密码')}" aria-label="${$t('管理员密码')}"><input id="totpCode" inputmode="numeric" autocomplete="one-time-code" maxlength="6" placeholder="123456" aria-label="${$t('验证码')}"><button class="btn primary" id="totpEnable">${$t('确认开启')}</button></div></div></div>`;
  $('#cpSec').onclick = () => copy(r.secret);
  $('#totpPass').focus();
  $('#totpEnable').onclick = async () => {
    try {
      const x = await api('/api/admin/totp/enable', { code: $('#totpCode').value, password: $('#totpPass').value });
      const txt = $t('LiteProbe 两步验证备用码（每个只能用一次）') + '\n' + x.backup_codes.join('\n') + '\n';
      $('#totpBox').innerHTML = `<div class="codes-box"><p><b class="ok">${$t('✓ 两步验证已开启。')}</b>${$t('请保存下面 10 个备用码，手机丢失时可代替动态码登录，每个只能用一次。此处只显示这一次。')}</p>
        <div class="codes num">${x.backup_codes.map(c => `<code>${esc(c)}</code>`).join('')}</div>
        <div class="acts"><button class="btn" id="cpCodes">${$t('复制')}</button><button class="btn" id="dlCodes">${$t('下载 .txt')}</button><button class="btn primary" id="codesDone">${$t('我已保存')}</button></div></div>`;
      $('#cpCodes').onclick = () => copy(txt);
      $('#dlCodes').onclick = () => download('liteprobe-backup-codes.txt', txt);
      $('#codesDone').onclick = () => load();
    } catch (e) { toast(e.message); }
  };
}

// ---- audit log ----
// 登录失败等服务端写入的固定文案（日志里存中文），显示时翻译
const AUDIT_DETAILS = { '密码错误': $t('密码错误'), '两步验证码错误': $t('两步验证码错误'), '尝试次数过多': $t('尝试次数过多') };
function auditDetailText(d) {
  d = String(d || '');
  let m = d.match(/^10 分钟内另有 (\d+) 次失败登录（已合并）$/);
  if (m) return $t('10 分钟内另有 {0} 次失败登录（已合并）', [m[1]]);
  m = d.match(/^过去一小时另有 (\d+) 次失败登录超出记录上限，未逐条记录$/);
  if (m) return $t('过去一小时另有 {0} 次失败登录超出记录上限，未逐条记录', [m[1]]);
  m = d.match(/^(.*)（另有 (\d+) 次已合并）$/);
  if (m) return (AUDIT_DETAILS[m[1]] || m[1]) + $t('（另有 {0} 次已合并）', [m[2]]);
  m = d.match(/^清除了操作日志（(\d+) 条）$/);
  if (m) return $t('清除了操作日志（{0} 条）', [m[1]]);
  return AUDIT_DETAILS[d] || d;
}
const AUDIT_ACTIONS = { login: $t('登录'), login_fail: $t('登录失败'), logout: $t('退出'), password: $t('修改密码'), settings: $t('修改设置'), node_save: $t('保存节点'), node_delete: $t('删除节点'), node_batch: $t('批量操作'),
  group_save: $t('保存分组'), group_delete: $t('删除分组'), service_save: $t('保存服务监控'), service_delete: $t('删除服务监控'), ping_save: $t('保存延迟任务'), ping_delete: $t('删除延迟任务'), alert_test: $t('测试通知'),
  backup_restore: $t('导入备份'), backup_local: $t('本地备份'), komari_import: $t('komari 导入（旧版）'), session_revoke: $t('撤销会话'), totp_enable: $t('开启两步验证'), totp_disable: $t('关闭两步验证'),
  share_create: $t('创建分享链接'), share_delete: $t('撤销分享链接'), data_cleanup: $t('清理数据'), audit_clear: $t('清除操作日志'), auto_renew: $t('自动续费') };
const AUDIT_GROUPS = [['', $t('全部')], ['login', $t('登录')], ['settings', $t('设置')], ['node', $t('节点')], ['backup', $t('备份')], ['totp', $t('两步验证')], ['session', $t('会话')], ['share', $t('分享')], ['auto_renew', $t('自动续费')]];
let AUD = { list: [], page: 0 };
async function audit() {
  $('#pane').innerHTML = pageHead($t('操作日志'), $t('登录、设置与节点改动、导入与备份、批量操作等，保留 90 天。'), ['auClear', $t('清除')]) +
    `<div class="filters card"><select id="auAct" aria-label="${$t('类型')}">${AUDIT_GROUPS.map(([k, v]) => `<option value="${k}">${v}</option>`).join('')}</select>
      <select id="auDays" aria-label="${$t('时间范围')}"><option value="1">${$t('24 小时')}</option><option value="7">${$t('7 天')}</option><option value="30" selected>${$t('30 天')}</option><option value="90">${$t('90 天')}</option></select>
      <input id="auQ" type="search" placeholder="${$t('搜索 IP / 内容')}" aria-label="${$t('搜索')}"><button class="btn" id="auGo">${$t('查询')}</button></div><div id="auList"></div>`;
  const go = async () => {
    try { const r = await api(`/api/admin/audit?action=${encodeURIComponent($('#auAct').value)}&days=${$('#auDays').value}&q=${encodeURIComponent($('#auQ').value.trim())}`); AUD = { list: r.entries || [], page: 0 }; renderAudit(); }
    catch (e) { $('#auList').innerHTML = `<div class="card bad">${esc(e.message)}</div>`; }
  };
  $('#auClear').onclick = () => dialog($t('清除操作日志'), `<div class="form"><div class="fld wide"><label>${$t('清除范围')}</label><select name="days"><option value="90">${$t('90 天前的记录')}</option><option value="30">${$t('30 天前的记录')}</option><option value="7">${$t('7 天前的记录')}</option><option value="0">${$t('全部记录')}</option></select></div></div>
    <p class="muted">${$t('清除后无法恢复；清除操作本身会记入一条新日志。')}</p>`, async root => {
    const days = +$('[name=days]', root).value;
    if (!days && !confirm($t('确定清除全部操作日志？'))) return false;
    try { const r = await api('/api/admin/audit/clear', { days }); toast($t('已清除 {0} 条', [r.removed])); go(); } catch (e) { toast($t('失败：') + e.message); return false; }
  }, $t('清除'));
  $('#auGo').onclick = go; $('#auAct').onchange = go; $('#auDays').onchange = go;
  $('#auQ').onkeydown = e => { if (e.key === 'Enter') go(); };
  go();
}
function renderAudit() {
  const per = 50, pages = Math.max(1, Math.ceil(AUD.list.length / per));
  const rows = AUD.list.slice(AUD.page * per, AUD.page * per + per);
  $('#auList').innerHTML = rows.length ? `<div class="aud card">${rows.map(e => `<div class="au ${e.ok ? '' : 'fail'}"><span class="au-t muted num">${tmFull(e.time)}</span><span class="tag ${e.ok ? '' : 'bad'}">${esc(AUDIT_ACTIONS[e.action] || e.action)}</span>${e.ok ? '' : ('<span class="bad">' + $t('失败') + '</span>')}<span class="au-d">${esc(auditDetailText(e.detail))}</span><span class="au-ip muted num">${esc(e.ip || $t('系统'))}</span></div>`).join('')}</div>
    <div class="pager"><button class="btn sm" id="auPrev" ${AUD.page ? '' : 'disabled'}>${$t('上一页')}</button><span class="muted num">${$t('{0} / {1} · 共 {2} 条', [AUD.page + 1, pages, AUD.list.length])}</span><button class="btn sm" id="auNext" ${AUD.page + 1 < pages ? '' : 'disabled'}>${$t('下一页')}</button></div>` : empty($t('没有符合条件的记录'));
  if ($('#auPrev')) { $('#auPrev').onclick = () => { AUD.page--; renderAudit(); }; $('#auNext').onclick = () => { AUD.page++; renderAudit(); }; }
}

// ---- data retention ----
async function dataPage() {
  const st = D.settings;
  $('#pane').innerHTML = pageHead($t('数据'), $t('历史曲线保存在内存并定期写入 history.gob；保留越久占用越多。')) +
    `<div class="stats" id="dataStats"><div class="card empty muted">${$t('加载中…')}</div></div>` +
    sect($t('历史保留'), $t('缩短保留时间会立即丢弃更早的点。'), `<div class="form" id="retForm">
      <div class="fld"><label>${$t('1 分钟精度（实时、1h、4h、1d 图表）')}</label><select name="hist_fine_days">${[1, 2, 3].map(d => `<option value="${d}" ${st.hist_fine_days === d ? 'selected' : ''}>${$t('{0} 天', [d])}</option>`).join('')}</select></div>
      <div class="fld"><label>${$t('15 分钟精度（7d、30d 及更长）')}</label><select name="hist_coarse_days">${[7, 14, 30, 60, 90, 180].map(d => `<option value="${d}" ${st.hist_coarse_days === d ? 'selected' : ''}>${$t('{0} 天', [d])}</option>`).join('')}</select></div></div>`,
      ('<button class="btn primary" id="saveRet">' + $t('保存') + '</button>')) +
    sect($t('清理'), $t('已删除节点 / 服务 / 延迟任务遗留的历史曲线，以及导入备份前自动另存的旧数据文件。'), '<div id="cleanInfo" class="muted"></div>',
      ('<button class="btn" id="cleanOrphans">' + $t('清理孤立历史') + '</button><button class="btn" id="cleanPre">' + $t('删除导入前备份文件') + '</button><button class="btn danger" id="cleanAll">' + $t('清空全部历史曲线') + '</button>'));
  $('#saveRet').onclick = () => act('/api/admin/settings', { hist_fine_days: +$('[name=hist_fine_days]').value, hist_coarse_days: +$('[name=hist_coarse_days]').value }).then(() => tab === 'data' && loadDataStats());
  const clean = async (body, msg) => {
    try { const r = await api('/api/admin/data/cleanup', body); toast(msg + (r.series != null ? `${$t('：{0} 条曲线', [r.series])}` : '') + (r.files != null ? `${$t('，{0} 个文件', [r.files])}` : '')); loadDataStats(); } catch (e) { toast($t('失败：') + e.message); }
  };
  $('#cleanOrphans').onclick = () => clean({ orphans: true }, $t('已清理'));
  $('#cleanPre').onclick = () => confirm($t('删除 data.json.pre-import-* 文件？')) && clean({ pre_import: true }, $t('已删除'));
  $('#cleanAll').onclick = () => confirm($t('清空所有节点的历史曲线？图表会从现在重新开始，无法撤销。')) && clean({ history: true }, $t('已清空'));
  loadDataStats();
}
async function loadDataStats() {
  let r; try { r = await api('/api/admin/data/stats'); } catch (e) { $('#dataStats').innerHTML = `<div class="card bad">${esc(e.message)}</div>`; return; }
  const box = (l, v, s) => `<div class="stat"><span class="stat-l">${l}</span><b class="num">${v}</b>${s ? `<span class="stat-s">${s}</span>` : ''}</div>`;
  $('#dataStats').innerHTML = box($t('配置 data.json'), fmtBytes(r.data_json, 1)) + box($t('历史 history.gob'), fmtBytes(r.history_gob, 1), `${$t('{0} 条曲线 · 内存约 {1}', [r.series, fmtBytes(r.history_mem, 1)])}`) +
    box($t('操作日志'), fmtBytes(r.audit_log, 1)) + box($t('本地备份'), fmtBytes(r.backups, 1), `${$t('{0} 个文件', [r.backups_count])}`) + box($t('导入前备份'), fmtBytes(r.pre_import, 1), `${$t('{0} 个文件', [r.pre_import_count])}`);
  $('#cleanInfo').textContent = `${$t('孤立历史曲线 {0} 条，导入前备份文件 {1} 个。', [r.orphans, r.pre_import_count])}`;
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
