'use strict';
const id = new URLSearchParams(location.search).get('id');
const RANGES = [['live', $t('实时')], ['1h', $t('1 小时')], ['4h', $t('4 小时')], ['24h', $t('1 天')], ['7d', $t('7 天')], ['30d', $t('30 天')]];
let range = localStorage.getItem('lp-range') || '24h';
if (range === '6h') range = '4h';
if (!RANGES.some(r => r[0] === range)) range = '24h';
let hist = null, state = null, node = null, live = [], histReq = 0;
let latHide = []; try { latHide = JSON.parse(localStorage.getItem('lp-lat-hide') || '[]'); } catch (e) { }
$('#themeBtn').onclick = toggleTheme;

const B = (b, d = 2) => d === 2 ? fmtTraffic(b) : (t => t === '-' ? t : t.replace(/^([\d.]+)([KMGTP]?)B?$/, (m, v, u) => v + ' ' + u + 'B'))(fmtBytes(b, d));
const BS = v => B(v, v >= 1024 * 1024 ? 2 : 1) + '/s';
const barCls = p => p < 70 ? '' : p < 90 ? 'warn' : 'bad';
const NET_COLORS = ['#14b8a6', '#f59e0b', '#7c8cff', '#f0605a', '#a78bfa', '#38bdf8'];
const LIVE_N = 180; // 实时：最近 180 个点（2 秒一个，约 6 分钟）

function renderRanges() {
  $('#ranges').innerHTML = RANGES.map(([k, v]) => `<button type="button" class="${k === range ? 'on' : ''}" data-r="${k}">${v}</button>`).join('');
  $$('#ranges button').forEach(t => t.onclick = () => { range = t.dataset.r; localStorage.setItem('lp-range', range); lastPingLoad = 0; renderRanges(); loadHist(); });
}

// ---------- 头部 / 指标 / 信息 ----------
function tile(label, big, sub, p) {
  return `<div class="nst"><div class="ovh">${label}</div><div class="ovv">${big}</div>${p != null ? `<div class="bar thin"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(1)}%"></i></div>` : ''}<div class="ovs">${sub}</div></div>`;
}
function priceText(n) { return esc(priceStr(n)) || '-'; }
const dayMs = 86400000;
function renderInfo() {
  const n = node, r = n.report || {}, on = n.online, oi = osInfo(n.os);
  document.title = n.name + ' - ' + siteTitle(state.title); $('#site').textContent = siteTitle(state.title); $('#ver').textContent = 'v' + state.version;
  const mem = pct(r.mem_used, r.mem_total), disk = pct(r.disk_used, r.disk_total), swap = pct(r.swap_used, r.swap_total);
  const tags = (n.tags || []).map(t => tagHTML(t.text, t.color || 'indigo')).join('');
  const hero = `<div class="hero-l">${flag(n.country)}<div class="hero-t"><h2 title="${esc(n.name)}">${esc(n.name)}</h2>
      <div class="hero-s"><span class="stxt ${on ? 'ok' : 'bad'}"><span class="sdot ${on ? '' : 'off'}"></span>${on ? $t('在线') : $t('离线')}</span>
      <span class="mono">${on ? $t('已运行 {0}', [fmtUptimeLong(r.uptime)]) : $t('最后在线 {0}', [fmtAgo(n.last_seen)])}</span>${tags ? `<span class="htags">${tags}</span>` : ''}</div></div></div>
    <div class="hero-r">${n.no_nets ? `<div class="hlat"><span>${$t('当前延迟')}</span><b class="muted">${$t('不测三网')}</b></div>` : ''}${on && (n.nets || []).length ? `<div class="hlat"><span>${$t('当前延迟')}</span><b class="mono">${n.nets.map(x => `${esc(x.name)} <i class="${x.ms < 0 ? 'bad' : latLvl(x.ms)}">${x.ms < 0 ? failTxt(x.err) : Math.round(x.ms)}</i>`).join(' · ')}</b></div>` : ''}<div><span>${$t('最后上报')}</span><b class="mono">${n.last_seen ? new Date(n.last_seen * 1000).toLocaleString(LOCALE, { hour12: false }) : '-'}</b></div><div><span>Agent</span><b class="mono">v${esc(n.version || '-')}</b></div></div>`;
  const heroEl = $('#hero');
  heroEl.classList.toggle('offline', !on);
  if (heroEl._h !== hero) { heroEl.innerHTML = hero; heroEl._h = hero; }
  const q = n.traffic_quota ? rawPct(n.traffic_used, n.traffic_quota) : null;
  $('#stats').innerHTML = !on ? '' : [
    tile('CPU', `${(r.cpu || 0).toFixed(1)}<small>%</small>`, `${$t('{0} 核', [n.cpu_cores || '-'])}`, r.cpu || 0),
    tile($t('内存'), `${mem.toFixed(1)}<small>%</small>`, `${B(r.mem_used)} / ${B(r.mem_total)}`, mem),
    tile($t('磁盘'), `${disk.toFixed(1)}<small>%</small>`, `${B(r.disk_used)} / ${B(r.disk_total)}`, disk),
    tile(NET_LABELS.speed, `<span class="sp-up">↑ ${fmtRate(netUD(n, 'speed')[0])}</span>`, `<span class="sp-down">↓ ${fmtRate(netUD(n, 'speed')[1])}</span>`),
    tile(NET_LABELS.period, udHTML(n, 'period'), q != null ? `${$t('配额 {0} · {1}%', [B(n.traffic_quota, 0), q.toFixed(1)]) + overTxt(n.traffic_used, n.traffic_quota)}` : $t('不限量'), q),
    tile($t('负载'), `${(+r.load1 || 0).toFixed(2)}`, `${$t('{0} · {1}（5/15 分）', [(+r.load5 || 0).toFixed(2), (+r.load15 || 0).toFixed(2)])}`),
  ].join('');
  const reset = new Date(n.traffic_reset * 1000);
  const ei = expireInfo(n), resetDays = Math.max(0, Math.ceil((reset - Date.now()) / dayMs));
  const modes = { in: $t('仅入站'), out: $t('仅出站'), max: $t('取大'), sum: $t('入+出') };
  const kv = (k, v, cls = '') => `<div class="kvc ${cls}"><span>${k}</span><b>${v}</b></div>`;
  const yes = (b, t) => `<span class="${b ? 'ok' : 'muted'}">${t} ${b ? '✓' : '✗'}</span>`;
  const sect = (title, items) => `<div class="isect"><h4>${title}</h4><div class="kvg">${items.join('')}</div></div>`;
  $('#info').innerHTML = [
    sect($t('系统'), [kv($t('操作系统'), `<span class="osv">${osIcon(n.os, 15)}<span>${esc(n.os || '-')}</span></span>`), kv($t('内核'), `<span class="mono">${esc(n.kernel || '-')}</span>`),
      kv($t('架构'), `<span class="mono">${esc(n.arch || '-')}</span>`), kv($t('虚拟化'), esc(n.virt || '-')), kv($t('地区'), n.country ? `${flag(n.country)} ${esc(regionName(n.country))}` : '-')]),
    sect($t('硬件'), [kv('CPU', `${esc(n.cpu_model || '-')} × ${n.cpu_cores || '-'}`, 'wide'), kv($t('内存'), `<span class="mono">${on ? B(r.mem_total) : '-'}</span>`),
      kv($t('交换'), `<span class="mono">${on ? (r.swap_total ? `${B(r.swap_used)} / ${B(r.swap_total)}${paren(swap.toFixed(0) + '%')}` : $t('未启用')) : '-'}</span>`), kv($t('磁盘'), `<span class="mono">${on ? B(r.disk_total) : '-'}</span>`)]),
    sect($t('网络'), [kv($t('协议栈'), yes(n.has_ipv4, 'IPv4') + '　' + yes(n.has_ipv6, 'IPv6')), kv($t('连接'), `<span class="mono">${on ? `TCP ${r.tcp} · UDP ${r.udp}` : '-'}</span>`), kv($t('进程'), `<span class="mono">${on ? r.procs : '-'}</span>`),
      kv(NET_LABELS.total, udHTML(n, 'total')),
      kv(NET_LABELS.period, `${$t('{0} · 计', [udHTML(n, 'period')])} <span class="mono">${B(n.traffic_used)}${n.traffic_quota ? ' / ' + B(n.traffic_quota, 0) : ''}</span>${$t('（{0}，{1} 重置）', [modes[n.traffic_mode] || '-', reset.toLocaleDateString(LOCALE)])}`, 'wide')]),
    sect($t('费用'), [kv($t('续费'), `<span class="mono">${priceText(n)}</span>`), kv($t('到期'), n.expire ? `<span class="mono">${esc(n.expire)}</span> · <span class="${ei.c}">${ei.t}</span>` : ei.t || '-'),
      ...(n.remain_value != null ? [kv($t('剩余价值'), `<span class="mono">${esc(moneyStr(n, n.remain_value))}</span><span class="muted">${$t('（按剩余 {0} 天折算）', [Math.max(0, n.days_left)])}</span>`)] : []),
      kv($t('流量重置'), `<span class="mono">${reset.toLocaleDateString(LOCALE)}</span> ${$t('· 剩 {0} 天', [resetDays])}`),
      ...(n.labels ? [kv($t('配置'), esc(n.labels))] : []), ...(n.public_remark ? [kv($t('备注'), esc(n.public_remark), 'wide')] : [])]),
  ].join('');
}

// ---------- 实时数据：每次轮询追加一个点 ----------
function pushLive() {
  const n = node, r = n.report;
  if (!n.online || !r) return;
  const t = Math.floor(Date.now() / 1000);
  if (live.length && t - live[live.length - 1].t < 1) return;
  const s = { t, cpu: r.cpu, mem: pct(r.mem_used, r.mem_total), swap: r.swap_total ? pct(r.swap_used, r.swap_total) : null, disk: pct(r.disk_used, r.disk_total),
    in: r.net_in_rate, out: r.net_out_rate, load: r.load1, tcp: r.tcp, udp: r.udp, procs: r.procs };
  (n.nets || []).forEach(x => { s['lat_' + x.key] = x.ms >= 0 ? x.ms : null; s['loss_' + x.key] = x.loss; });
  live.push(s); if (live.length > LIVE_N) live.shift();
}
function liveHist() {
  const keys = new Set(); live.forEach(s => Object.keys(s).forEach(k => k !== 't' && keys.add(k)));
  const series = {}; keys.forEach(k => { series[k] = live.map(s => s[k] == null ? null : s[k]); });
  return { times: live.map(s => s.t), series, step: 2, live: true };
}

// ---------- 图表 ----------
const S = (k, name, color, extra) => ({ k, name, color, ...extra });
function chartDefs() {
  const r = node.report || {}, on = node.online;
  return [
    { title: 'CPU', now: on ? (r.cpu || 0).toFixed(1) + '%' : '', unit: '%', max: 100, s: [S('cpu', 'CPU', '#14b8a6', { area: true })] },
    { title: $t('内存'), now: on ? `${B(r.mem_used)} / ${B(r.mem_total)}` : '', unit: '%', max: 100, s: [S('mem', $t('内存'), '#7c8cff', { area: true }), S('swap', $t('交换'), '#f59e0b')] },
    { title: $t('磁盘'), now: on ? `${B(r.disk_used)} / ${B(r.disk_total)}` : '', unit: '%', max: 100, s: [S('disk', $t('磁盘'), '#38bdf8', { area: true })] },
    { title: $t('网络速率'), now: on ? udHTML(node, 'speed') : '', fmt: v => fmtBytes(v, v >= 1024 * 1024 ? 1 : 0) + '/s', s: [S('out', $t('上传'), '#14b8a6', { area: true }), S('in', $t('下载'), '#f59e0b', { area: true })], traffic: true },
    { title: $t('负载'), now: on ? `${(+r.load1).toFixed(2)} · ${(+r.load5).toFixed(2)} · ${(+r.load15).toFixed(2)}` : '', fmt: v => (+v).toFixed(2), s: [S('load', 'load1', '#a78bfa', { area: true })] },
    { title: $t('连接数'), now: on ? `TCP ${r.tcp} · UDP ${r.udp}` : '', fmt: v => Math.round(v) + '', s: [S('tcp', 'TCP', '#14b8a6'), S('udp', 'UDP', '#f0605a')] },
    { title: $t('进程数'), now: on ? r.procs + '' : '', fmt: v => Math.round(v) + '', s: [S('procs', $t('进程'), '#f59e0b', { area: true })] },
  ];
}
const hasData = arr => (arr || []).some(v => v != null);
// 点数远多于像素时按桶合并（均值；丢包取最大），曲线更清楚，悬浮提示也更好对准
function thin(h, px) {
  const n = h.times.length, k = Math.ceil(n / Math.max(60, px / 2));
  if (k <= 1) return h;
  const times = [], series = {};
  for (let i = 0; i < n; i += k) times.push(h.times[Math.min(n - 1, i + k - 1)]);
  for (const [key, vals] of Object.entries(h.series)) {
    const out = [], isLoss = key.startsWith('loss');
    for (let i = 0; i < n; i += k) {
      let sum = 0, c = 0, mx = null;
      for (let j = i; j < Math.min(n, i + k); j++) { const v = vals[j]; if (v != null) { sum += v; c++; mx = mx == null || v > mx ? v : mx; } }
      out.push(c ? (isLoss ? mx : sum / c) : null);
    }
    series[key] = out;
  }
  return { ...h, times, series, step: (h.step || 60) * k, raw: h };
}
function rangeTraffic(h) { // 网速积分得到区间流量
  const sum = k => (h.series[k] || []).reduce((a, v) => a + (v || 0) * (h.step || 60), 0);
  return `${$t('区间 ↑ {0} ↓ {1}', [B(sum('out')), B(sum('in'))])}`;
}
function renderCharts() {
  if (!node) return;
  const h = range === 'live' ? liveHist() : hist;
  renderAvail(range === 'live' ? null : h);
  $('#rnote').textContent = range === 'live' ? `${$t('实时 · 每 2 秒 · 已收集 {0} 点', [live.length])}` : h ? `${$t('{0}一个点', [h.step >= 900 ? $t('15 分钟') : $t('1 分钟')])}` : '';
  renderLat(h);
  const box = $('#charts');
  if (!h) { box.innerHTML = ('<div class="card muted">' + $t('加载中…') + '</div>'); return; }
  const defs = chartDefs().filter(d => d.s.some(s => hasData(h.series[s.k])) || ['cpu', 'mem', 'disk', 'out'].includes(d.s[0].k));
  const sig = defs.map(d => d.title).join('|');
  if (box._sig !== sig) {
    box.innerHTML = defs.map((d, i) => `<div class="card chartc"><div class="chh"><h3>${d.title}</h3><span class="chv" id="cv${i}"></span></div><div class="chl" id="cl${i}"></div><canvas class="chart" id="c${i}"></canvas></div>`).join('');
    box._sig = sig;
  }
  defs.forEach((d, i) => {
    $('#cv' + i).innerHTML = d.now;
    $('#cl' + i).innerHTML = (d.s.length > 1 ? legend(d.s) : '') + (d.traffic && !h.live ? `<span class="lg">${rangeTraffic(h)}</span>` : '');
    const cv = $('#c' + i), th = thin(h, cv.clientWidth);
    const ser = d.s.map(s => ({ ...s, vals: th.series[s.k] || [] })).filter((s, j) => j === 0 || hasData(s.vals));
    drawChart(cv, th.times, ser, { unit: d.unit, max: d.max, fmt: d.fmt });
  });
}

// 在线率：按上报是否有数据切成 60 格（首次有数据之前的格子算「无数据」，不计入）
function renderAvail(h) {
  const box = $('#availCard'), v = h && h.series.cpu;
  if (!v || !v.length) { box.hidden = true; return; }
  const first = v.findIndex(x => x != null);
  if (first < 0) { box.hidden = true; return; }
  const N = 60, n = v.length, per = n / N;
  let up = 0, tot = 0, cells = '';
  for (let b = 0; b < N; b++) {
    const a = Math.floor(b * per), z = Math.max(a + 1, Math.floor((b + 1) * per));
    let u = 0, t = 0;
    for (let i = a; i < z && i < n; i++) { if (i < first) continue; t++; if (v[i] != null) u++; }
    up += u; tot += t;
    const f = t ? u / t : null;
    const t0 = h.times[a], t1 = h.times[Math.min(n - 1, z - 1)];
    cells += `<i class="${f == null ? 'e' : f >= .99 ? 'ok' : f >= .9 ? 'warn' : 'bad'}" title="${fmtTime(t0, 86400 * 2)} – ${fmtTime(t1, 86400 * 2)}${COLON}${f == null ? $t('无数据') : (f * 100).toFixed(1) + '%'}"></i>`;
  }
  const p = tot ? up * 100 / tot : 0;
  box.hidden = false;
  box.innerHTML = `<div class="avh"><h3>${$t('在线率')}</h3><b class="mono ${p >= 99 ? 'ok' : p >= 90 ? 'warn' : 'bad'}">${p.toFixed(2)}%</b></div><div class="avbar">${cells}</div>`;
}

// 三网延迟：目标开关 + 区间统计 + 丢包标记
function renderLat(h) {
  const nets = (node.nets || []).map((x, i) => ({ ...x, color: NET_COLORS[i % NET_COLORS.length] }));
  $('#latCard').hidden = !nets.length;
  if (!nets.length) return;
  $('#latToggles').innerHTML = nets.map(x => `<button type="button" class="ltg ${latHide.includes(x.key) ? '' : 'on'}" data-k="${esc(x.key)}" style="--c:${x.color}"><i></i>${esc(x.name)}</button>`).join('');
  $$('#latToggles .ltg').forEach(b => b.onclick = () => {
    const k = b.dataset.k; latHide = latHide.includes(k) ? latHide.filter(x => x !== k) : [...latHide, k];
    localStorage.setItem('lp-lat-hide', JSON.stringify(latHide)); renderLat(range === 'live' ? liveHist() : hist);
  });
  const stat = x => {
    const lat = h ? (h.series['lat_' + x.key] || []).filter(v => v != null) : [], loss = h ? (h.series['loss_' + x.key] || []).filter(v => v != null) : [];
    return { avg: lat.length ? lat.reduce((a, v) => a + v, 0) / lat.length : null, min: lat.length ? Math.min(...lat) : null, max: lat.length ? Math.max(...lat) : null,
      loss: loss.length ? loss.reduce((a, v) => a + v, 0) / loss.length : null };
  };
  const ms = v => v == null ? '<span class="muted">-</span>' : `<span class="${latLvl(v)}">${v.toFixed(v < 10 ? 1 : 0)}</span><small>ms</small>`;
  $('#latStats').innerHTML = `<table class="ltable"><thead><tr><th>${$t('线路')}</th><th class="num">${$t('当前')}</th><th class="num">${$t('平均')}</th><th class="num">${$t('最小')}</th><th class="num">${$t('最大')}</th><th class="num">${$t('丢包率')}</th></tr></thead><tbody>${nets.map(x => {
    const s = stat(x), cur = node.online ? (x.ms >= 0 ? x.ms : -1) : null;
    return `<tr class="${latHide.includes(x.key) ? 'dim' : ''}"><td><span class="lsw" style="background:${x.color}"></span>${esc(x.name)}</td><td class="num">${cur == null ? '<span class="muted">-</span>' : cur < 0 ? ('<span class="bad">' + failTxt(x.err) + '</span>') : ms(cur)}</td>
      <td class="num">${ms(s.avg)}</td><td class="num">${ms(s.min)}</td><td class="num">${ms(s.max)}</td><td class="num">${s.loss == null ? '<span class="muted">-</span>' : `<span class="${lossLvl(s.loss)}">${s.loss.toFixed(1)}%</span>`}</td></tr>`;
  }).join('')}</tbody></table>`;
  if (!h) return;
  h = thin(h, $('#latChart').clientWidth);
  const ser = nets.map(x => ({ name: x.name, color: x.color, hidden: latHide.includes(x.key), vals: h.series['lat_' + x.key] || [] }));
  const marks = [];
  nets.forEach((x, si) => (h.series['loss_' + x.key] || []).forEach((v, i) => { if (v > 0) marks.push({ i, s: si, w: v / 50 }); }));
  drawChart($('#latChart'), h.times, ser, {
    unit: 'ms', fmt: v => Math.round(v) + 'ms', marks,
    extra: nets.filter(x => !latHide.includes(x.key)).map(x => i => { const l = (h.series['loss_' + x.key] || [])[i]; return l > 0 ? [cssVar('--bad'), x.name + $t(' 丢包'), l.toFixed(1) + '%'] : null; }),
  });
}

async function loadHist() {
  const my = ++histReq;
  if (range === 'live') { renderCharts(); loadPings(); return; }
  try {
    const h = await api(`/api/history?node=${encodeURIComponent(id)}&range=${range}`);
    if (my !== histReq) return;
    hist = h; renderCharts();
  } catch (e) { $('#charts').innerHTML = `<div class="card bad">${esc(e.message)}</div>`; }
  loadPings();
}

let lastPingLoad = 0, pingGen = 0;
async function loadPings() {
  const tasks = (state.pings || []).filter(p => p.results.some(r => r.node_id === id));
  $('#pingSection').hidden = !tasks.length;
  if (!tasks.length) return;
  // live 模式每 2 秒轮询状态，延迟任务图 30 秒刷一次足够，别串行 N 请求打满
  if (range === 'live' && Date.now() - lastPingLoad < 30000) return;
  lastPingLoad = Date.now();
  const my = ++pingGen; // 切换范围后，旧范围的慢请求不再画到图上
  $('#pingCharts').innerHTML = tasks.map((t, i) => `<div class="card chartc"><div class="chh"><h3>${esc(t.name)}</h3><span class="chv muted">→ ${esc(t.target || '')}</span></div><canvas class="chart" id="p${i}"></canvas></div>`).join('');
  const rg = range === 'live' ? '1h' : range;
  await Promise.all(tasks.map(async (t, i) => {
    try {
      const h = await api(`/api/ping_history?task=${encodeURIComponent(t.id)}&range=${rg}`);
      if (my !== pingGen) return;
      const loss = h.series[id + ':loss'] || [], marks = [];
      loss.forEach((v, j) => { if (v > 0) marks.push({ i: j, s: 0, w: v / 50 }); });
      drawChart($('#p' + i), h.times, [{ name: $t('延迟'), color: '#14b8a6', area: true, vals: h.series[id + ':ms'] || [] }], { fmt: v => Math.round(v) + 'ms', marks });
    } catch (e) { }
  }));
}

async function loadState(first) {
  state = await api('/api/state');
  node = state.nodes.find(n => n.id === id);
  if (!node) { $('#hero').innerHTML = ('<span class="bad">' + $t('节点不存在或已隐藏') + '</span>'); return; }
  renderInfo(); pushLive();
  if (first) {
    renderRanges(); loadHist();
    if (state.admin) setupTrace();
  } else if (range === 'live') { renderCharts(); loadPings(); } // loadPings 自带 30 秒节流
}

let traceGen = 0;
async function setupTrace() {
  $('#traceSection').hidden = false;
  try {
    const d = await api('/api/admin/data');
    const n = d.nodes.find(x => x.id === id);
    const nets = (n && n.nets_override && n.nets_override.length) ? n.nets_override : d.settings.nets;
    $('#tracePresets').innerHTML = nets.map(t => `<button class="btn sm" data-h="${esc(t.host)}">${esc(t.name)}</button>`).join('');
    $$('#tracePresets button').forEach(b => b.onclick = () => { $('#traceTarget').value = b.dataset.h; });
  } catch (e) { }
  $('#traceBtn').onclick = async () => {
    const target = $('#traceTarget').value.trim();
    if (!target) return;
    const my = ++traceGen; // 连点只保留最新一次追踪的轮询
    $('#traceOut').innerHTML = ('<span class="muted">' + $t('追踪中…') + '</span>');
    try {
      const { id: tid } = await api('/api/admin/trace', { node: id, target });
      if (my !== traceGen) return;
      let tries = 0, fails = 0;
      const tick = async () => {
        if (my !== traceGen) return;
        if (++tries > 80) { $('#traceOut').innerHTML = `<span class="bad">${$t('追踪超时')}</span>`; return; }
        let r;
        try { r = await api('/api/admin/trace?id=' + tid); fails = 0; }
        catch (e) {
          if (my !== traceGen) return;
          if (++fails >= 5) { $('#traceOut').innerHTML = `<span class="bad">${esc(e.message)}</span>`; return; }
          setTimeout(tick, 1500); return;
        }
        if (my !== traceGen) return;
        $('#traceOut').innerHTML = `<div class="muted">${$t('{0} · 方式 {1} {2} {3}', [esc(r.target), esc(r.method || '-'), r.done ? $t('· 完成') : $t('· 进行中…'), r.err ? '<span class="bad">' + esc(r.err) + '</span>' : ''])}</div>
          <div class="tablewrap"><table><thead><tr><th>${$t('跳')}</th><th>${$t('地址')}</th><th class="num">${$t('延迟')}</th></tr></thead><tbody>
          ${(r.hops || []).map(h => `<tr><td class="num">${h.ttl}</td><td class="mono">${esc(h.addr)}</td><td class="num">${h.addr === '*' ? '-' : h.ms.toFixed(1) + 'ms'}</td></tr>`).join('')}</tbody></table></div>
          ${r.raw ? `<pre>${esc(r.raw)}</pre>` : ''}`;
        if (!r.done) setTimeout(tick, 1500);
      };
      tick();
    } catch (e) { if (my === traceGen) $('#traceOut').innerHTML = `<span class="bad">${esc(e.message)}</span>`; }
  };
}

window.addEventListener('themechange', renderCharts);
window.addEventListener('resize', () => { clearTimeout(window._rz); window._rz = setTimeout(renderCharts, 150); });
loadState(true).catch(e => { $('#hero').textContent = e.message; });
(function pollLoop() {
  setTimeout(() => { if (!document.hidden) loadState(false).catch(() => { }); pollLoop(); }, range === 'live' ? 2000 : 5000);
})();
setInterval(() => { if (range !== 'live' && !document.hidden) loadHist(); }, 60000);
