'use strict';
let state = null, group = localStorage.getItem('lp-group') || 'all', view = localStorage.getItem('lp-view') || 'card', query = '';
if (view !== 'card' && view !== 'table') view = 'card';

$('#themeBtn').onclick = toggleTheme;
$('#viewSel').value = view;
$('#viewSel').onchange = e => { view = e.target.value; localStorage.setItem('lp-view', view); render(); };
$('#q').oninput = e => { query = e.target.value.trim().toLowerCase(); render(); };

const barCls = p => p < 70 ? '' : p < 90 ? 'warn' : 'bad';
const B = (b, d = 2) => { const t = fmtBytes(b, d); return t === '-' ? t : t.replace(/^([\d.]+)([KMGTP]?)B?$/, (m, v, u) => v + ' ' + u + 'B'); };
const S = b => B(b) + '/s';
const pctTxt = p => p.toFixed(1) + '%';

// ---- tags in the footer / 价格 column: price, days left, labels, quota, custom tags ----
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
    h += tagHTML(d < 0 ? `已过期${-d}天` : `余${d}天`, d < 0 ? 'red' : d <= 7 ? 'orange' : 'green', '到期 ' + n.expire);
  }
  const q = quotaPct(n);
  if (withQuota && q != null) h += tagHTML(`流量 ${q.toFixed(0)}%`, q >= 90 ? 'red' : q >= 70 ? 'orange' : 'teal',
    `本月 ${B(n.traffic_used)} / ${B(n.traffic_quota, 0)}，${new Date(n.traffic_reset * 1000).toLocaleDateString('zh-CN')} 重置`);
  if (n.labels) h += tagHTML(n.labels, 'gray', '配置');
  (n.tags || []).forEach(t => { h += tagHTML(t.text, t.color || 'indigo'); });
  if (n.hidden) h += tagHTML('隐藏', 'gray');
  return h;
}
const statusPill = n => n.online ? '<span class="pill on">在线</span>' : `<span class="pill off" title="最后在线 ${fmtAgo(n.last_seen)}">离线</span>`;
const nodeLink = n => `/node?id=${encodeURIComponent(n.id)}`;

// ---- 网格（卡片）视图 ----
function prow(label, p, sub, cls = '') {
  return `<div class="cr"><span>${label}</span><b>${pctTxt(p)}</b></div><div class="bar thin ${cls}"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(1)}%"></i></div>${sub ? `<div class="csub">${sub}</div>` : ''}`;
}
function netMini(x, on) {
  const ms = x.ms >= 0 ? x.ms : x.avg, dead = !on || (x.avg < 0 && x.ms < 0);
  return `<div class="nm3" title="${dead ? '-' : `当前 ${x.ms < 0 ? '超时' : x.ms + 'ms'} · 平均 ${x.avg < 0 ? '-' : x.avg + 'ms'} · 丢包 ${x.loss}%`}">
    <div class="nm3h"><span>${esc(x.name)}</span>${dead ? '<span class="muted">-</span>' : `<b class="${latLvl(ms)}">${ms < 0 ? '超时' : ms.toFixed(0) + 'ms'}</b>`}</div>
    ${dead ? '<svg class="spark"></svg>' : spark(x.spark, 80, 16)}<div class="nm3l ${dead ? 'muted' : lossLvl(x.loss)}">丢包 ${dead ? '-' : x.loss.toFixed(0) + '%'}</div></div>`;
}
function card(n) {
  const r = n.report || {}, on = n.online, oi = osInfo(n.os);
  const mem = pct(r.mem_used, r.mem_total), disk = pct(r.disk_used, r.disk_total), q = quotaPct(n);
  const traffic = q != null
    ? `<div class="cr"><span>总流量</span><b>${pctTxt(q)}</b></div><div class="bar thin"><i class="${barCls(q)}" style="width:${q.toFixed(1)}%"></i></div><div class="csub">(${B(n.traffic_used)} / ${B(n.traffic_quota, 0)}) • ↑ ${B(r.net_out_total)} ↓ ${B(r.net_in_total)}</div>`
    : `<div class="cr"><span>总流量</span><span>↑ ${on ? B(r.net_out_total) : '-'} ↓ ${on ? B(r.net_in_total) : '-'}</span></div>`;
  const tags = tagsHTML(n, false);
  return `<div class="card ncard ${on ? '' : 'offline'}">
  <div class="nch">${flag(n.country)}<a class="nname" href="${nodeLink(n)}" title="${esc(n.name)}">${esc(n.name)}</a>${statusPill(n)}</div>
  <div class="ncb">
    <div class="cr"><span>OS</span><span class="osv" title="${esc(n.os || '')}">${osIcon(n.os)}<span>${esc(oi.name)}${n.arch ? ' / ' + esc(n.arch) : ''}</span></span></div>
    ${on ? prow('CPU', r.cpu || 0, '') + prow('内存', mem, `(${B(r.mem_used)} / ${B(r.mem_total)})`) + prow('磁盘', disk, `(${B(r.disk_used)} / ${B(r.disk_total)})`, 'blue') + traffic
      : `<div class="cr"><span>状态</span><span>离线 · ${fmtAgo(n.last_seen)}</span></div>`}
    <div class="cr"><span>网络</span><span>${on ? `↑ ${S(r.net_out_rate)} ↓ ${S(r.net_in_rate)}` : '-'}</span></div>
    <div class="cr"><span>运行时间</span><span>${on ? fmtUptimeLong(r.uptime) : '-'}</span></div>
    ${(n.nets || []).length ? `<div class="nets3">${n.nets.map(x => netMini(x, on)).join('')}</div>` : ''}
  </div>
  <div class="ncf">${tags || '<span class="muted">&nbsp;</span>'}${n.public_remark ? `<div class="remark" title="${esc(n.public_remark)}">${esc(n.public_remark)}</div>` : ''}</div>
</div>`;
}

// ---- 表格视图 ----
function tbar(p, on, cls = '') {
  if (!on) return '<span class="muted">-</span>';
  return `<div class="tbar"><div class="bar thin ${cls}"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(1)}%"></i></div><span>${pctTxt(p)}</span></div>`;
}
function netsTd(n) {
  if (!n.online) return '<span class="muted">-</span>';
  return `<div class="n3">${(n.nets || []).map(x => {
    const ms = x.ms >= 0 ? x.ms : x.avg, dead = x.avg < 0 && x.ms < 0;
    return `<span title="${esc(x.name)} 平均 ${x.avg < 0 ? '-' : x.avg + 'ms'} · 丢包 ${x.loss}%"><i>${esc(x.name.slice(0, 1))}</i><b class="${dead ? 'muted' : latLvl(ms)}">${dead ? '-' : ms < 0 ? '超时' : ms.toFixed(0)}</b><em class="${lossLvl(x.loss)}">${dead ? '' : x.loss.toFixed(0) + '%'}</em></span>`;
  }).join('')}</div>`;
}
function table(nodes) {
  const has3 = nodes.some(n => (n.nets || []).length);
  return `<div class="tablewrap"><table class="ntable"><thead><tr>
  <th class="c-name">节点名称</th><th class="c-os">操作系统</th><th class="c-st">状态</th><th class="c-res">CPU</th><th class="c-res">内存</th><th class="c-res">磁盘</th>
  <th class="c-tags">价格</th>${has3 ? '<th class="c-net">三网延迟</th>' : ''}<th class="c-sp num">上传速度</th><th class="c-sp num">下载速度</th><th class="c-tot num">总上传</th><th class="c-tot num">总下载</th><th class="c-sp2 num">网速</th>
  </tr></thead><tbody>${nodes.map(n => {
    const r = n.report || {}, on = n.online, oi = osInfo(n.os);
    return `<tr class="${on ? '' : 'off'}">
    <td class="c-name"><div class="tn">${flag(n.country)}<div class="tnm"><a href="${nodeLink(n)}" title="${esc(n.name + (n.public_remark ? '\n' + n.public_remark : ''))}">${esc(n.name)}</a>
      <small>${on ? `<span class="ul">${fmtUptimeLong(r.uptime)}</span><span class="us">${fmtUptime(r.uptime)}</span>` : '离线 · ' + fmtAgo(n.last_seen)}</small></div></div></td>
    <td class="c-os"><span class="osv" title="${esc(n.os || '')}${n.arch ? ' / ' + esc(n.arch) : ''}">${osIcon(n.os, 20)}<span class="ost">${esc(oi.short)}</span></span></td>
    <td class="c-st">${statusPill(n)}</td>
    <td class="c-res">${tbar(r.cpu || 0, on)}</td><td class="c-res">${tbar(pct(r.mem_used, r.mem_total), on)}</td><td class="c-res">${tbar(pct(r.disk_used, r.disk_total), on, 'blue')}</td>
    <td class="c-tags"><div class="ptags">${tagsHTML(n, true)}</div></td>${has3 ? `<td class="c-net">${netsTd(n)}</td>` : ''}
    <td class="c-sp num">${on ? '↑' + S(r.net_out_rate) : '-'}</td><td class="c-sp num">${on ? '↓' + S(r.net_in_rate) : '-'}</td>
    <td class="c-tot num" title="开机以来；本月 ↑${B(n.traffic_out)} ↓${B(n.traffic_in)}">${on ? '↑' + B(r.net_out_total) : '-'}</td><td class="c-tot num" title="开机以来；本月 ↑${B(n.traffic_out)} ↓${B(n.traffic_in)}">${on ? '↓' + B(r.net_in_total) : '-'}</td>
    <td class="c-sp2 num">${on ? `↑${fmtSpeed(r.net_out_rate)}<br>↓${fmtSpeed(r.net_in_rate)}` : '-'}</td></tr>`;
  }).join('')}</tbody></table></div>`;
}

// ---- 总览 ----
const RATE_KEY = 'lp-rates', RATE_N = 90;
let rates = []; try { rates = JSON.parse(sessionStorage.getItem(RATE_KEY) || '[]'); } catch (e) { }
function rateChart() {
  const W = 1000, H = 90, n = rates.length;
  if (n < 2) return `<svg class="ovsvg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none"></svg>`;
  const max = Math.max(1, ...rates.map(x => Math.max(x[1], x[2]))) * 1.15;
  const line = k => rates.map((x, i) => `${(i / (n - 1) * W).toFixed(1)},${(H - 2 - x[k] / max * (H - 6)).toFixed(1)}`).join(' ');
  return `<svg class="ovsvg" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none"><polyline class="up" points="${line(1)}"/><polyline class="down" points="${line(2)}"/></svg>`;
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
  const ccs = [...new Set(all.map(n => (n.country || '').toUpperCase()).filter(Boolean))].sort();
  $('#ovRegions').textContent = ccs.length;
  const fl = ccs.slice(0, 24).map(c => flag(c)).join('');
  if ($('#ovFlags')._h !== fl) { $('#ovFlags').innerHTML = fl; $('#ovFlags')._h = fl; }
  const sum = f => on.reduce((a, n) => a + (f(n) || 0), 0);
  $('#ovAssets').innerHTML = `CPU ${all.reduce((a, n) => a + (n.cpu_cores || 0), 0)} 核<br>RAM ${B(sum(n => n.report.mem_total))}<br>磁盘 ${B(sum(n => n.report.disk_total))}`;
  $('#ovTraffic').innerHTML = `↑ ${B(sum(n => n.report.net_out_total))}<br>↓ ${B(sum(n => n.report.net_in_total))}`;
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
  document.title = state.title; $('#title a').textContent = state.title; $('#ver').textContent = 'v' + state.version;
  if (state.admin) $('#adminLink').textContent = '后台 ✓';
  overview(state.nodes);
  const used = new Set(state.nodes.map(n => n.group));
  const groups = state.groups.filter(g => used.has(g.id)), gname = Object.fromEntries(state.groups.map(g => [g.id, g.name]));
  if (group !== 'all' && !groups.find(g => g.id === group)) group = 'all';
  setHTML($('#tabs'), groups.length ? '<span class="glabel">分组</span><div class="seg">' + [{ id: 'all', name: '所有' }, ...groups].map(g =>
    `<button type="button" class="${g.id === group ? 'on' : ''}" data-g="${esc(g.id)}">${esc(g.name)}</button>`).join('') + '</div>' : '');
  $$('#tabs [data-g]').forEach(t => t.onclick = () => { group = t.dataset.g; localStorage.setItem('lp-group', group); render(); });
  const nodes = state.nodes.filter(n => (group === 'all' || n.group === group) && matches(n, gname[n.group]));
  $('#summary').textContent = `共 ${nodes.length} 个服务器，${nodes.filter(n => n.online).length} 个在线`;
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
    const st = { up: '<span class="ok">● 正常</span>', down: '<span class="bad">● 故障</span>', unknown: '<span class="muted">● 未知</span>' }[s.status];
    const cert = s.cert_days == null ? '-' : `<span class="${s.cert_days < 7 ? 'bad' : s.cert_days < 14 ? 'warn' : ''}">${s.cert_days} 天</span>`;
    return `<tr><td>${esc(s.name)} <span class="tag">${s.type.toUpperCase()}</span></td><td>${st}</td><td class="num">${ms === Infinity ? '-' : ms.toFixed(0) + 'ms'}</td><td>${cert}</td>
      <td>${(s.runners || []).map(r => `<span class="${r.ok ? 'ok' : 'bad'}" title="${esc(r.err || '')}">${esc(r.runner)}</span>`).join(' ')}</td></tr>`;
  }).join(''));
}

async function poll() {
  try { state = await api('/api/state'); render(); } catch (e) { }
  setTimeout(poll, document.hidden ? 10000 : 2000);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) api('/api/state').then(s => { state = s; render(); }).catch(() => { }); });
poll();
