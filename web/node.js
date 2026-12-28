'use strict';
const id = new URLSearchParams(location.search).get('id');
let range = localStorage.getItem('lp-range') || '24h', hist = null, state = null, node = null, pingHists = {};
$('#themeBtn').onclick = toggleTheme;

const RANGES = [['1h', '1 小时'], ['6h', '6 小时'], ['24h', '24 小时'], ['7d', '7 天'], ['30d', '30 天']];
function renderRanges() {
  $('#ranges').innerHTML = RANGES.map(([k, v]) => `<span class="tab ${k === range ? 'on' : ''}" data-r="${k}">${v}</span>`).join('');
  $$('#ranges .tab').forEach(t => t.onclick = () => { range = t.dataset.r; localStorage.setItem('lp-range', range); renderRanges(); loadHist(); });
}

function renderInfo() {
  const n = node, r = n.report || {};
  document.title = n.name + ' - ' + state.title; $('#title').innerHTML = flag(n.country) + ' ' + esc(n.name);
  const reset = new Date(n.traffic_reset * 1000);
  const modes = { in: '仅入站', out: '仅出站', max: '取大', sum: '入+出' };
  const row = (k, v) => `<span>${k}</span><b>${v}</b>`;
  $('#info').innerHTML = `<div class="kv" style="grid-template-columns:auto 1fr auto 1fr;gap:4px 14px">
    ${row('状态', n.online ? '<span class="ok">在线</span> · ' + fmtUptime(r.uptime) : '<span class="bad">离线</span> · ' + fmtAgo(n.last_seen))}
    ${row('系统', osIcon(n.os, 16) + ' ' + esc(n.os || '-') + ' · ' + esc(n.arch || '') + ' · ' + esc(n.virt || ''))}
    ${row('CPU', esc(n.cpu_model || '-') + ' × ' + (n.cpu_cores || '-'))}
    ${row('网络', (n.has_ipv4 ? 'IPv4 ✓ ' : 'IPv4 ✗ ') + (n.has_ipv6 ? 'IPv6 ✓' : 'IPv6 ✗'))}
    ${row('内存', n.online ? `${fmtBytes(r.mem_used)} / ${fmtBytes(r.mem_total)} · 交换 ${fmtBytes(r.swap_used)} / ${fmtBytes(r.swap_total)}` : '-')}
    ${row('硬盘', n.online ? `${fmtBytes(r.disk_used)} / ${fmtBytes(r.disk_total)}` : '-')}
    ${row('连接', n.online ? `TCP ${r.tcp} · UDP ${r.udp} · 进程 ${r.procs}` : '-')}
    ${row('Agent', 'v' + esc(n.version || '-'))}
    ${row('本月流量', `↓${fmtBytes(n.traffic_in, 2)} ↑${fmtBytes(n.traffic_out, 2)} · 计 ${fmtBytes(n.traffic_used, 2)}${n.traffic_quota ? ' / ' + fmtBytes(n.traffic_quota, 0) : ''}（${modes[n.traffic_mode] || ''}）`)}
    ${row('流量重置', reset.toLocaleDateString('zh-CN'))}
    ${row('到期', n.expire ? `${esc(n.expire)}（${n.days_left < 0 ? '已过期' : '剩 ' + n.days_left + ' 天'}）` : '-')}
    ${row('价格', n.price ? `${CUR[n.currency] || esc(n.currency)}${n.price}${n.cycle ? ' / ' + esc(n.cycle) : ''}` : '-')}
    ${n.labels ? row('配置', esc(n.labels)) : ''}
    ${(n.tags || []).length ? row('标签', n.tags.map(t => tagHTML(t.text, t.color || 'indigo')).join(' ')) : ''}
    ${n.public_remark ? row('备注', esc(n.public_remark)) : ''}
  </div>`;
}

const S = (k, name, color) => ({ k, name, color });
function chartDefs() {
  const nets = (node.nets || []).map((x, i) => ({ key: x.key, name: x.name, color: ['#3b82f6', '#f59e0b', '#10b981'][i % 3] }));
  return [
    { title: '三网延迟', unit: 'ms', s: nets.map(x => S('lat_' + x.key, x.name, x.color)) },
    { title: '三网丢包', unit: '%', max: 100, s: nets.map(x => S('loss_' + x.key, x.name, x.color)) },
    { title: 'CPU / 内存 / 硬盘', unit: '%', max: 100, s: [S('cpu', 'CPU', '#ef4444'), S('mem', '内存', '#8b5cf6'), S('disk', '硬盘', '#64748b')] },
    { title: '网速', fmt: v => fmtBytes(v, v >= 1024 * 1024 ? 1 : 0) + '/s', s: [S('in', '下行', '#10b981'), S('out', '上行', '#3b82f6')] },
    { title: '负载', s: [S('load', 'load1', '#f59e0b')] },
  ];
}

function renderCharts() {
  if (!hist || !node) return;
  const defs = chartDefs();
  // traffic in the selected range (integral of rate)
  const sum = k => (hist.series[k] || []).reduce((a, v) => a + (v || 0) * hist.step, 0);
  $('#charts').innerHTML = defs.map((d, i) => `<div class="card chartbox"><h3>${d.title} ${legend(d.s)}${i === 3 ? `<span class="lg">区间流量 ↓${fmtBytes(sum('in'), 2)} ↑${fmtBytes(sum('out'), 2)}</span>` : ''}</h3><canvas id="c${i}"></canvas></div>`).join('');
  defs.forEach((d, i) => drawChart($('#c' + i), hist.times, d.s.map(s => ({ ...s, vals: hist.series[s.k] || [] })), { unit: d.unit, max: d.max, fmt: d.fmt }));
}

async function loadHist() {
  try { hist = await api(`/api/history?node=${encodeURIComponent(id)}&range=${range}`); renderCharts(); } catch (e) { $('#charts').innerHTML = `<div class="card bad">${esc(e.message)}</div>`; }
  loadPings();
}

async function loadPings() {
  const tasks = (state.pings || []).filter(p => p.results.some(r => r.node_id === id));
  $('#pingSection').hidden = !tasks.length;
  if (!tasks.length) return;
  $('#pingCharts').innerHTML = tasks.map((t, i) => `<div class="card chartbox"><h3>${esc(t.name)} <span class="lg">→ ${esc(t.target || '')}</span></h3><canvas id="p${i}"></canvas></div>`).join('');
  for (const [i, t] of tasks.entries()) {
    try {
      const h = await api(`/api/ping_history?task=${encodeURIComponent(t.id)}&range=${range}`);
      drawChart($('#p' + i), h.times, [{ name: '延迟', color: '#3b82f6', vals: h.series[id + ':ms'] || [] }, { name: '丢包%', color: '#ef4444', vals: h.series[id + ':loss'] || [] }], { unit: '' });
    } catch (e) { }
  }
}

async function loadState(first) {
  state = await api('/api/state');
  node = state.nodes.find(n => n.id === id);
  if (!node) { $('#info').innerHTML = '<span class="bad">节点不存在或已隐藏</span>'; return; }
  renderInfo();
  if (first) {
    renderRanges(); loadHist();
    if (state.admin) setupTrace();
  }
}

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
    $('#traceOut').innerHTML = '<span class="muted">追踪中…</span>';
    try {
      const { id: tid } = await api('/api/admin/trace', { node: id, target });
      const tick = async () => {
        const r = await api('/api/admin/trace?id=' + tid);
        $('#traceOut').innerHTML = `<div class="muted">${esc(r.target)} · 方式 ${esc(r.method || '-')} ${r.done ? '· 完成' : '· 进行中…'} ${r.err ? '<span class="bad">' + esc(r.err) + '</span>' : ''}</div>
          <div class="tablewrap"><table><thead><tr><th>跳</th><th>地址</th><th>延迟</th></tr></thead><tbody>
          ${(r.hops || []).map(h => `<tr><td>${h.ttl}</td><td>${esc(h.addr)}</td><td class="num">${h.addr === '*' ? '-' : h.ms.toFixed(1) + 'ms'}</td></tr>`).join('')}</tbody></table></div>
          ${r.raw ? `<pre>${esc(r.raw)}</pre>` : ''}`;
        if (!r.done) setTimeout(tick, 1500);
      };
      tick();
    } catch (e) { $('#traceOut').innerHTML = `<span class="bad">${esc(e.message)}</span>`; }
  };
}

window.addEventListener('themechange', renderCharts);
window.addEventListener('resize', () => { clearTimeout(window._rz); window._rz = setTimeout(renderCharts, 200); });
loadState(true).catch(e => $('#info').textContent = e.message);
setInterval(() => loadState(false).catch(() => { }), 5000);
setInterval(loadHist, 60000);
