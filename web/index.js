'use strict';
let state = null, group = localStorage.getItem('lp-group') || 'all', view = localStorage.getItem('lp-view') || 'card', query = '';
if (view !== 'card' && view !== 'table') view = 'card';
// 排序：{k: 键, d: 1 升序 / -1 降序}；k 为空表示默认顺序
let sort = { k: '', d: 1 };
try { const o = JSON.parse(localStorage.getItem('lp-sort') || '{}'); if (o && typeof o.k === 'string') sort = { k: o.k, d: o.d === -1 ? -1 : 1 }; } catch (e) { }
const saveSort = () => localStorage.setItem('lp-sort', JSON.stringify(sort));

$('#themeBtn').onclick = toggleTheme;
function setView(v) { view = v; localStorage.setItem('lp-view', v); $$('#viewSeg button').forEach(b => b.classList.toggle('on', b.dataset.v === v)); render(); }
$$('#viewSeg button').forEach(b => b.onclick = () => setView(b.dataset.v));
$$('#viewSeg button').forEach(b => b.classList.toggle('on', b.dataset.v === view));
$('#q').oninput = e => { query = e.target.value.trim().toLowerCase(); render(); };

const barCls = p => p < 70 ? '' : p < 90 ? 'warn' : 'bad';
const B = (b, d = 2) => { const t = fmtBytes(b, d); return t === '-' ? t : t.replace(/^([\d.]+)([KMGTP]?)B?$/, (m, v, u) => v + ' ' + u + 'B'); };
const S = b => B(b) + '/s';
const pctTxt = p => p.toFixed(1) + '%';
const statusDot = n => `<span class="sdot ${n.online ? '' : 'off'}" title="${n.online ? '在线' : '离线 · 最后在线 ' + fmtAgo(n.last_seen)}"></span>`;
const nodeLink = n => `/node?id=${encodeURIComponent(n.id)}`;

// ---- 价格列 / 卡片底部标签：价格、剩余天数、配置、流量配额、自定义标签 ----
function priceText(n) {
  if (!n.price) return '';
  const c = n.cycle ? '/' + n.cycle : '';
  return n.price < 0 ? '免费' + c : `${CUR[n.currency] || n.currency || ''}${n.price}${c}`;
}
function quotaPct(n) { return n.traffic_quota ? pct(n.traffic_used, n.traffic_quota) : null; }
function tagsHTML(n, withQuota) {
  let h = '';
  const p = priceText(n);
  if (p) h += tagHTML(p, 'blue', '价格');
  if (n.days_left != null) {
    const d = n.days_left;
    h += tagHTML(d < 0 ? `已过期${-d}天` : `余${d}天`, d < 0 ? 'red' : d <= 7 ? 'orange' : 'teal', '到期 ' + n.expire);
  }
  const q = quotaPct(n);
  if (withQuota && q != null) h += tagHTML(`流量 ${q.toFixed(0)}%`, q >= 90 ? 'red' : q >= 70 ? 'orange' : 'teal',
    `本月 ${B(n.traffic_used)} / ${B(n.traffic_quota, 0)}，${new Date(n.traffic_reset * 1000).toLocaleDateString('zh-CN')} 重置`);
  if (n.labels) h += tagHTML(n.labels, 'gray', '配置');
  (n.tags || []).forEach(t => { h += tagHTML(t.text, t.color || 'indigo'); });
  if (n.hidden) h += tagHTML('隐藏', 'gray');
  return h;
}

// ---- 排序 ----
const netMs = x => !x ? null : x.ms >= 0 ? x.ms : x.avg >= 0 ? x.avg : null; // 超时为 null，排最后
const netOf = (n, name) => (n.nets || []).find(x => x.name === name);
function sortVal(n, k) {
  const r = n.report || {}, on = n.online;
  if (k.startsWith('net|')) {
    const [, nm, f] = k.split('|'), name = decodeURIComponent(nm), x = on ? netOf(n, name) : null;
    return !x ? null : f === 'loss' ? (x.avg < 0 && x.ms < 0 ? null : x.loss) : netMs(x);
  }
  switch (k) {
    case 'name': return n.name || '';
    case 'os': return osInfo(n.os).short || '';
    case 'status': return on ? r.uptime || 0 : -(n.last_seen || 0);
    case 'price': return n.days_left == null ? null : n.days_left;
  }
  if (!on) return null;
  switch (k) {
    case 'cpu': return r.cpu || 0;
    case 'mem': return pct(r.mem_used, r.mem_total);
    case 'disk': return pct(r.disk_used, r.disk_total);
    case 'up': return r.net_out_rate || 0;
    case 'down': return r.net_in_rate || 0;
    case 'tup': return r.net_out_total || 0;
    case 'tdown': return r.net_in_total || 0;
  }
  return null;
}
// 首次点击的方向：资源/速率默认从大到小，其余从小到大
const firstDir = k => ['cpu', 'mem', 'disk', 'up', 'down', 'tup', 'tdown', 'status'].includes(k) ? -1 : 1;
const coll = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' });
function sorted(nodes) {
  const idx = new Map(state.nodes.map((n, i) => [n.id, i]));
  return nodes.slice().sort((a, b) => {
    if (a.online !== b.online) return a.online ? -1 : 1; // 离线永远在后
    if (sort.k) {
      const va = sortVal(a, sort.k), vb = sortVal(b, sort.k);
      if (va == null && vb != null) return 1; // 无数据 / 超时排最后
      if (vb == null && va != null) return -1;
      if (va != null && vb != null) {
        const c = typeof va === 'string' ? coll.compare(va, vb) : va - vb;
        if (c) return c * sort.d;
      }
    }
    return idx.get(a.id) - idx.get(b.id);
  });
}
function clickSort(k) {
  if (sort.k !== k) sort = { k, d: firstDir(k) };
  else if (sort.d === firstDir(k)) sort.d = -sort.d;
  else sort = { k: '', d: 1 }; // 第三次点击恢复默认顺序
  saveSort(); render();
}
// 表头 / 下拉共用的排序键
function sortKeys(netNames) {
  return [['name', '名称'], ['os', '系统'], ['status', '状态/运行时间'], ['cpu', 'CPU'], ['mem', '内存'], ['disk', '磁盘'], ['up', '上传速度'], ['down', '下载速度'], ['tup', '总上传'], ['tdown', '总下载'],
    ...netNames.flatMap(nm => [[`net|${encodeURIComponent(nm)}|ms`, nm + '延迟'], [`net|${encodeURIComponent(nm)}|loss`, nm + '丢包']]), ['price', '到期']];
}
const arrow = k => sort.k === k ? (sort.d === 1 ? '▲' : '▼') : '';
const sk = (k, label, cls = '') => `<button type="button" class="sk ${cls} ${sort.k === k ? 'on' : ''}" data-k="${esc(k)}" title="点击排序">${label}<em>${arrow(k)}</em></button>`;
const netNamesOf = nodes => { const s = []; nodes.forEach(n => (n.nets || []).forEach(x => { if (!s.includes(x.name)) s.push(x.name); })); return s; };

// ---- 网格（卡片）视图 ----
function mrow(label, p, sub) {
  return `<div class="mrow"><span>${label}</span><div class="bar thin"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(1)}%"></i></div><b>${pctTxt(p)}</b>${sub ? `<div class="csub">${sub}</div>` : ''}</div>`;
}
function netMini(x, on) {
  const ms = netMs(x), dead = !on || ms == null && x.avg < 0;
  return `<div class="nm3" title="${dead ? '-' : `当前 ${x.ms < 0 ? '超时' : x.ms + 'ms'} · 平均 ${x.avg < 0 ? '-' : x.avg + 'ms'} · 丢包 ${x.loss}%`}">
    <div class="nm3h"><span>${esc(x.name)}</span>${dead ? '<span class="muted">-</span>' : `<b class="${latLvl(ms == null ? -1 : ms)}">${ms == null ? '超时' : ms.toFixed(0) + 'ms'}</b>`}</div>
    ${dead ? '<svg class="spark"></svg>' : spark(x.spark, 80, 16)}<div class="nm3l ${dead ? 'muted' : lossLvl(x.loss)}">丢包 ${dead ? '-' : x.loss.toFixed(0) + '%'}</div></div>`;
}
function card(n) {
  const r = n.report || {}, on = n.online, oi = osInfo(n.os);
  const mem = pct(r.mem_used, r.mem_total), disk = pct(r.disk_used, r.disk_total), q = quotaPct(n);
  const tags = tagsHTML(n, false);
  return `<div class="card ncard ${on ? '' : 'offline'}">
  <div class="nch">${flag(n.country)}<a class="nname" href="${nodeLink(n)}" title="${esc(n.name)}">${esc(n.name)}</a>${statusDot(n)}</div>
  <div class="nsub"><span class="osv" title="${esc(n.os || '')}">${osIcon(n.os, 14)}<span>${esc(oi.short)}${n.arch ? ' · ' + esc(n.arch) : ''}</span></span><span class="spacer"></span><span class="mono">${on ? fmtUptime(r.uptime) : '离线 ' + fmtAgo(n.last_seen)}</span></div>
  <div class="ncb">
    ${on ? mrow('CPU', r.cpu || 0, '') + mrow('内存', mem, `${B(r.mem_used)} / ${B(r.mem_total)}`) + mrow('磁盘', disk, `${B(r.disk_used)} / ${B(r.disk_total)}`)
      + (q != null ? mrow('流量', q, `${B(n.traffic_used)} / ${B(n.traffic_quota, 0)}`) : '') : ''}
    ${on ? '' : `<div class="offnote">离线 · 最后在线 ${fmtAgo(n.last_seen)}</div>`}
    <div class="kvs" ${on ? '' : 'hidden'}>
      <div><span>上传</span><b class="up">↑ ${on ? S(r.net_out_rate) : '-'}</b></div><div><span>下载</span><b class="down">↓ ${on ? S(r.net_in_rate) : '-'}</b></div>
      <div><span>总上传</span><b>${on ? B(r.net_out_total) : '-'}</b></div><div><span>总下载</span><b>${on ? B(r.net_in_total) : '-'}</b></div>
    </div>
    ${on && (n.nets || []).length ? `<div class="nets3">${n.nets.map(x => netMini(x, on)).join('')}</div>` : ''}
  </div>
  ${tags || n.public_remark ? `<div class="ncf">${tags}${n.public_remark ? `<div class="remark" title="${esc(n.public_remark)}">${esc(n.public_remark)}</div>` : ''}</div>` : ''}
</div>`;
}

// ---- 表格视图 ----
function tbar(p, on) {
  if (!on) return '<span class="muted">-</span>';
  return `<div class="tbar"><div class="bar thin"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(1)}%"></i></div><span>${pctTxt(p)}</span></div>`;
}
// 每个网络一列：当前延迟（按等级着色）+ 丢包，下面一条小折线（同 v0.1.4）
function netTd(x, on) {
  if (!on || !x) return '<td class="c-net num"><span class="muted">-</span></td>';
  const ms = netMs(x), dead = ms == null && x.avg < 0;
  return `<td class="c-net num" title="${esc(x.name)} 当前 ${x.ms < 0 ? '超时' : x.ms + 'ms'} · 平均 ${x.avg < 0 ? '-' : x.avg + 'ms'} · 丢包 ${x.loss}%"><div class="ntd">
    <div class="l"><b class="${dead ? 'muted' : latLvl(ms == null ? -1 : ms)}">${dead ? '-' : ms == null ? '超时' : ms.toFixed(0) + 'ms'}</b><i class="${lossLvl(x.loss)}">${dead ? '' : x.loss.toFixed(0) + '%'}</i></div>${spark(x.spark, 70, 14)}</div></td>`;
}
function table(nodes) {
  const nets = netNamesOf(nodes);
  return `<div class="tablewrap"><table class="ntable"><thead><tr>
  <th class="c-name">${sk('name', '节点名称')}</th><th class="c-os">${sk('os', '系统')}</th><th class="c-st">${sk('status', '状态')}</th>
  <th class="c-res ctr">${sk('cpu', 'CPU')}</th><th class="c-res ctr">${sk('mem', '内存')}</th><th class="c-res ctr">${sk('disk', '磁盘')}</th>
  <th class="c-tags">${sk('price', '价格 / 到期')}</th>
  ${nets.map(nm => `<th class="c-net num">${sk(`net|${encodeURIComponent(nm)}|ms`, esc(nm))}${sk(`net|${encodeURIComponent(nm)}|loss`, '丢包', 'sub')}</th>`).join('')}
  <th class="c-sp num">${sk('up', '上传')}</th><th class="c-sp num">${sk('down', '下载')}</th><th class="c-tot num">${sk('tup', '总上传')}</th><th class="c-tot num">${sk('tdown', '总下载')}</th><th class="c-sp2 num">${sk('down', '网速')}</th>
  </tr></thead><tbody>${nodes.map(n => {
    const r = n.report || {}, on = n.online, oi = osInfo(n.os);
    return `<tr class="${on ? '' : 'off'}">
    <td class="c-name"><div class="tn">${flag(n.country)}<div class="tnm"><a href="${nodeLink(n)}" title="${esc(n.name + (n.public_remark ? '\n' + n.public_remark : ''))}">${esc(n.name)}</a>
      <small>${on ? `<span class="ul">${fmtUptimeLong(r.uptime)}</span><span class="us">${fmtUptime(r.uptime)}</span>` : '离线 · ' + fmtAgo(n.last_seen)}</small></div></div></td>
    <td class="c-os"><span class="osv" title="${esc(n.os || '')}${n.arch ? ' / ' + esc(n.arch) : ''}">${osIcon(n.os, 18)}<span class="ost">${esc(oi.short)}</span></span></td>
    <td class="c-st"><span class="stxt">${statusDot(n)}${on ? '在线' : '离线'}</span></td>
    <td class="c-res">${tbar(r.cpu || 0, on)}</td><td class="c-res">${tbar(pct(r.mem_used, r.mem_total), on)}</td><td class="c-res">${tbar(pct(r.disk_used, r.disk_total), on)}</td>
    <td class="c-tags"><div class="ptags">${tagsHTML(n, true) || '<span class="muted">-</span>'}</div></td>
    ${nets.map(nm => netTd(netOf(n, nm), on)).join('')}
    <td class="c-sp num sp-up">${on ? '↑ ' + S(r.net_out_rate) : '-'}</td><td class="c-sp num sp-down">${on ? '↓ ' + S(r.net_in_rate) : '-'}</td>
    <td class="c-tot num" title="开机以来；本月 ↑${B(n.traffic_out)} ↓${B(n.traffic_in)}">${on ? B(r.net_out_total) : '-'}</td><td class="c-tot num" title="开机以来；本月 ↑${B(n.traffic_out)} ↓${B(n.traffic_in)}">${on ? B(r.net_in_total) : '-'}</td>
    <td class="c-sp2 num">${on ? `<span class="sp-up">↑${fmtSpeed(r.net_out_rate)}</span><br><span class="sp-down">↓${fmtSpeed(r.net_in_rate)}</span>` : '-'}</td></tr>`;
  }).join('')}</tbody></table></div>`;
}

// 表头点击（事件委托，刷新重绘后依然有效）
$('#nodes').addEventListener('click', e => { const b = e.target.closest('.sk'); if (b) clickSort(b.dataset.k); });
function sortUI(nets) {
  $('#sortBox').classList.toggle('on', view === 'card');
  const opts = '<option value="">默认排序</option>' + sortKeys(nets).map(([k, l]) => `<option value="${esc(k)}">${esc(l)}</option>`).join('');
  const sel = $('#sortSel');
  if (sel._h !== opts) { sel.innerHTML = opts; sel._h = opts; }
  sel.value = sort.k; if (sel.value !== sort.k) sel.value = '';
  $('#sortDir').textContent = sort.d === 1 ? '▲' : '▼';
  $('#sortDir').disabled = !sort.k;
}
$('#sortSel').onchange = e => { const k = e.target.value; sort = k ? { k, d: firstDir(k) } : { k: '', d: 1 }; saveSort(); render(); };
$('#sortDir').onclick = () => { if (sort.k) { sort.d = -sort.d; saveSort(); render(); } };

// ---- 总览 ----
const RATE_KEY = 'lp-rates', RATE_N = 90;
let rates = []; try { rates = JSON.parse(sessionStorage.getItem(RATE_KEY) || '[]'); } catch (e) { }
function rateChart() {
  const W = 1000, H = 64, n = rates.length;
  if (n < 2) return `<svg class="ovsvg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none"><path class="base" d="M0 ${H - 1}H${W}"/></svg>`;
  const max = Math.max(1, ...rates.map(x => Math.max(x[1], x[2]))) * 1.15;
  const pts = k => rates.map((x, i) => `${(i / (n - 1) * W).toFixed(1)} ${(H - 1 - x[k] / max * (H - 4)).toFixed(1)}`);
  const area = k => `<path class="${k === 1 ? 'up' : 'down'} fill" d="M0 ${H}L${pts(k).join('L')}L${W} ${H}Z"/><path class="${k === 1 ? 'up' : 'down'} line" d="M${pts(k).join('L')}"/>`;
  return `<svg class="ovsvg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none"><path class="base" d="M0 ${H - 1}H${W}"/>${area(2)}${area(1)}</svg>`;
}
function overview(all) {
  const on = all.filter(n => n.online), now = Date.now();
  const up = on.reduce((a, n) => a + (n.report.net_out_rate || 0), 0), down = on.reduce((a, n) => a + (n.report.net_in_rate || 0), 0);
  if (!rates.length || now - rates[rates.length - 1][0] > 1500) {
    rates.push([now, up, down]); rates = rates.filter(x => now - x[0] < RATE_N * 2500).slice(-RATE_N);
    try { sessionStorage.setItem(RATE_KEY, JSON.stringify(rates)); } catch (e) { }
  }
  const p = all.length ? on.length * 100 / all.length : 0;
  $('#ovOnline').textContent = `${on.length}/${all.length}`;
  $('#ovOnlinePct').textContent = p.toFixed(0) + '%';
  $('#ovOnlineBar').style.width = p.toFixed(1) + '%';
  $('#ovOnlineBar').className = p >= 90 ? '' : p >= 50 ? 'warn' : 'bad';
  const ccs = [...new Set(all.map(n => (n.country || '').toUpperCase()).filter(Boolean))].sort();
  $('#ovRegions').textContent = ccs.length;
  const fl = ccs.slice(0, 24).map(c => flag(c)).join('');
  if ($('#ovFlags')._h !== fl) { $('#ovFlags').innerHTML = fl; $('#ovFlags')._h = fl; }
  const sum = f => on.reduce((a, n) => a + (f(n) || 0), 0);
  $('#ovCores').innerHTML = `${all.reduce((a, n) => a + (n.cpu_cores || 0), 0)}<small>核</small>`;
  $('#ovAssets').innerHTML = `内存 <b>${B(sum(n => n.report.mem_total), 1)}</b><br>磁盘 <b>${B(sum(n => n.report.disk_total), 0)}</b>`;
  $('#ovTraffic').innerHTML = `<div class="ovv sp-up" style="font-size:16px">↑ ${B(sum(n => n.report.net_out_total))}</div><div class="ovv sp-down" style="font-size:16px;margin-top:2px">↓ ${B(sum(n => n.report.net_in_total))}</div>`;
  $('#ovChart').innerHTML = rateChart();
  $('#ovRate').innerHTML = `<span class="up">↑ ${S(up)}</span><span class="down">↓ ${S(down)}</span>`;
}
function tick() { $('#ovTime').textContent = new Date().toLocaleTimeString('zh-CN', { hour12: false }); }
tick(); setInterval(tick, 1000);

function matches(n, gname) {
  if (!query) return true;
  const hay = [n.name, n.country, regionName(n.country), n.os, osInfo(n.os).name, n.arch, gname, n.labels, n.public_remark, ...(n.tags || []).map(t => t.text)].join(' ').toLowerCase();
  return query.split(/\s+/).every(w => hay.includes(w));
}

function setHTML(el, html) { if (el._h !== html) { el.innerHTML = html; el._h = html; } }

function render() {
  if (!state) return;
  document.title = state.title; $('#title a span').textContent = state.title; $('#ver').textContent = 'v' + state.version;
  if (state.admin) $('#adminLink').textContent = '后台 ✓';
  overview(state.nodes);
  const used = new Set(state.nodes.map(n => n.group));
  const groups = state.groups.filter(g => used.has(g.id)), gname = Object.fromEntries(state.groups.map(g => [g.id, g.name]));
  if (group !== 'all' && !groups.find(g => g.id === group)) group = 'all';
  const cnt = id => state.nodes.filter(n => id === 'all' || n.group === id).length;
  setHTML($('#tabs'), groups.length ? [{ id: 'all', name: '全部' }, ...groups].map(g =>
    `<button type="button" class="${g.id === group ? 'on' : ''}" data-g="${esc(g.id)}">${esc(g.name)}<i>${cnt(g.id)}</i></button>`).join('') : '');
  $$('#tabs [data-g]').forEach(t => t.onclick = () => { group = t.dataset.g; localStorage.setItem('lp-group', group); render(); });
  const nodes = sorted(state.nodes.filter(n => (group === 'all' || n.group === group) && matches(n, gname[n.group])));
  sortUI(netNamesOf(state.nodes));
  $('#summary').textContent = `${nodes.length} 台服务器 · ${nodes.filter(n => n.online).length} 在线`;
  const html = !state.nodes.length ? '<div class="card muted">暂无节点。登录后台添加节点后，在服务器上运行一键安装命令即可。</div>'
    : !nodes.length ? '<div class="card muted">没有匹配的节点</div>'
    : view === 'table' ? table(nodes) : `<div class="grid">${nodes.map(card).join('')}</div>`;
  // 只在内容变化时重绘，并保留滚动位置，避免每 2 秒跳动
  const box = $('#nodes');
  if (box._h !== html) {
    const w = box.querySelector('.tablewrap'), sl = w ? w.scrollLeft : 0, sy = window.scrollY;
    box.style.minHeight = box.offsetHeight + 'px';
    box.innerHTML = html; box._h = html;
    const w2 = box.querySelector('.tablewrap'); if (w2) w2.scrollLeft = sl;
    box.style.minHeight = '';
    if (window.scrollY !== sy) window.scrollTo(0, sy);
  }
  const svcs = state.services || [];
  $('#svcSection').hidden = !svcs.length;
  setHTML($('#svcBody'), svcs.map(s => {
    const ms = s.runners && s.runners.length ? Math.min(...s.runners.filter(r => r.ok).map(r => r.ms).concat([Infinity])) : Infinity;
    const st = { up: '<span class="stxt"><span class="sdot"></span>正常</span>', down: '<span class="stxt"><span class="sdot off"></span>故障</span>', unknown: '<span class="muted">未知</span>' }[s.status];
    const cert = s.cert_days == null ? '-' : `<span class="${s.cert_days < 7 ? 'bad' : s.cert_days < 14 ? 'warn' : ''}">${s.cert_days} 天</span>`;
    return `<tr><td>${esc(s.name)} <span class="tag">${s.type.toUpperCase()}</span></td><td>${st}</td><td class="num">${ms === Infinity ? '-' : ms.toFixed(0) + 'ms'}</td><td class="num">${cert}</td>
      <td>${(s.runners || []).map(r => `<span class="${r.ok ? 'ok' : 'bad'}" title="${esc(r.err || '')}">${esc(r.runner)}</span>`).join(' ')}</td></tr>`;
  }).join(''));
}

async function poll() {
  try { state = await api('/api/state'); render(); } catch (e) { }
  setTimeout(poll, document.hidden ? 10000 : 2000);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) api('/api/state').then(s => { state = s; render(); }).catch(() => { }); });
poll();
