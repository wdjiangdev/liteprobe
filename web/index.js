'use strict';
let state = null, group = localStorage.getItem('lp-group') || 'all', view = localStorage.getItem('lp-view') || 'card';

$('#themeBtn').onclick = toggleTheme;
$('#viewBtn').onclick = () => { view = view === 'card' ? 'table' : 'card'; localStorage.setItem('lp-view', view); render(); };

function barCls(p) { return p < 70 ? '' : p < 90 ? 'warn' : 'bad'; }
function bar(label, p, text) {
  return `<span>${label}</span><div class="bar"><i class="${barCls(p)}" style="width:${p.toFixed(1)}%"></i></div><span class="v">${text}</span>`;
}

function trafficText(n) {
  const used = fmtBytes(n.traffic_used, 2);
  return n.traffic_quota ? `${used} / ${fmtBytes(n.traffic_quota, 0)}` : used;
}

function expireTag(n) {
  if (n.days_left == null) return '';
  const d = n.days_left, cls = d < 0 ? 'bad' : d <= 7 ? 'warn' : '';
  const price = n.price ? ` · ${CUR[n.currency] || n.currency || ''}${n.price}${n.cycle ? '/' + esc(n.cycle) : ''}` : '';
  return `<span class="tag ${cls}" title="到期 ${esc(n.expire)}">${d < 0 ? '已过期 ' + (-d) + ' 天' : '剩 ' + d + ' 天'}${price}</span>`;
}

function netCell(x, online) {
  if (!online || x.avg < 0 && x.ms < 0) return `<div class="net"><div class="nn"><span>${esc(x.name)}</span><span class="muted">-</span></div><div class="ms muted">-</div></div>`;
  const ms = x.ms >= 0 ? x.ms : x.avg;
  return `<div class="net" title="当前 ${x.ms < 0 ? '超时' : x.ms + 'ms'} · 平均 ${x.avg < 0 ? '-' : x.avg + 'ms'} · 丢包 ${x.loss}%">
    <div class="nn"><span>${esc(x.name)}</span><span class="${lossLvl(x.loss)}">${x.loss.toFixed(0)}%</span></div>
    <div class="ms ${latLvl(ms)}">${ms < 0 ? '超时' : ms.toFixed(0) + 'ms'}</div>${spark(x.spark)}</div>`;
}

function card(n) {
  const r = n.report || {}, on = n.online;
  const mem = pct(r.mem_used, r.mem_total), disk = pct(r.disk_used, r.disk_total);
  const quota = n.traffic_quota ? pct(n.traffic_used, n.traffic_quota) : null;
  return `<div class="card node ${on ? '' : 'offline'}">
  <div class="nh"><span class="dot ${on ? 'on' : ''}"></span><span>${flag(n.country)}</span>
    <a class="name" href="/node?id=${encodeURIComponent(n.id)}">${esc(n.name)}</a>
    ${n.hidden ? '<span class="tag">隐藏</span>' : ''}${expireTag(n)}</div>
  <div class="meta"><span>${esc(n.os || '-')}</span><span>${esc(n.arch || '')} ${esc(n.virt || '')}</span>
    ${n.has_ipv4 ? '<span class="tag">IPv4</span>' : ''}${n.has_ipv6 ? '<span class="tag">IPv6</span>' : ''}
    ${n.labels ? `<span class="tag">${esc(n.labels)}</span>` : ''}
    <span>${on ? '在线 ' + fmtUptime(r.uptime) : '离线 · ' + fmtAgo(n.last_seen)}</span></div>
  <div class="bars">
    ${bar('CPU', on ? r.cpu : 0, on ? r.cpu.toFixed(1) + '%' : '-')}
    ${bar('内存', on ? mem : 0, on ? `${fmtBytes(r.mem_used)}/${fmtBytes(r.mem_total)}` : '-')}
    ${bar('硬盘', on ? disk : 0, on ? `${fmtBytes(r.disk_used, 0)}/${fmtBytes(r.disk_total, 0)}` : '-')}
    ${quota != null ? bar('流量', quota, quota.toFixed(0) + '%') : ''}
  </div>
  <div class="kv">
    <span>↓ <b>${on ? fmtSpeed(r.net_in_rate) : '-'}</b></span><span>↑ <b>${on ? fmtSpeed(r.net_out_rate) : '-'}</b></span>
    <span>本月 <b>${trafficText(n)}</b></span><span>负载 <b>${on ? `${r.load1} ${r.load5} ${r.load15}` : '-'}</b></span>
  </div>
  <div class="nets">${(n.nets || []).map(x => netCell(x, on)).join('')}</div>
</div>`;
}

function netTd(x, on) {
  if (!on) return '<td class="c-net muted">-</td>';
  const ms = x.ms >= 0 ? x.ms : x.avg;
  return `<td class="c-net num"><span class="${latLvl(ms)}">${ms < 0 ? '超时' : ms.toFixed(0) + 'ms'}</span><br class="m-br"> <span class="${lossLvl(x.loss)} loss">${x.loss.toFixed(0)}%</span><div class="c-spark">${spark(x.spark, 64, 14)}</div></td>`;
}

function miniBar(p, on) {
  if (!on) return '<td class="muted">-</td>';
  return `<td class="num"><div class="mbar"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(0)}%"></i><span>${p.toFixed(0)}%</span></div></td>`;
}

function table(nodes) {
  const netNames = (nodes[0] && nodes[0].nets || []).map(x => `<th class="c-net">${esc(x.name)}</th>`).join('');
  return `<div class="tablewrap"><table class="ntable"><thead><tr><th class="c-name">节点</th><th class="c-os">系统</th><th class="c-up">在线</th><th class="c-load">负载</th><th>CPU</th><th>内存</th><th>硬盘</th><th class="c-speed">网速 ↓|↑</th><th class="c-traffic">本月流量</th>${netNames}<th class="c-exp">到期</th></tr></thead><tbody>
  ${nodes.map(n => {
    const r = n.report || {}, on = n.online;
    return `<tr class="${on ? '' : 'muted'}">
    <td class="c-name"><span class="dot ${on ? 'on' : ''}"></span>${flag(n.country)} <a href="/node?id=${encodeURIComponent(n.id)}">${esc(n.name)}</a></td>
    <td class="c-os">${esc(n.os || '-')}</td><td class="c-up">${on ? fmtUptime(r.uptime) : fmtAgo(n.last_seen)}</td>
    <td class="c-load num">${on ? r.load1 : '-'}</td>
    ${miniBar(on ? r.cpu : 0, on)}${miniBar(on ? pct(r.mem_used, r.mem_total) : 0, on)}${miniBar(on ? pct(r.disk_used, r.disk_total) : 0, on)}
    <td class="c-speed num">${on ? fmtSpeed(r.net_in_rate) + '<br class="m-br"><span class="sep"> | </span>' + fmtSpeed(r.net_out_rate) : '-'}</td><td class="c-traffic num">${trafficText(n)}</td>
    ${(n.nets || []).map(x => netTd(x, on)).join('')}<td class="c-exp">${expireTag(n)}</td></tr>`;
  }).join('')}</tbody></table></div>`;
}

function render() {
  if (!state) return;
  document.title = state.title; $('#title a').textContent = state.title; $('#ver').textContent = 'v' + state.version;
  if (state.admin) $('#adminLink').textContent = '后台 ✓';
  const used = new Set(state.nodes.map(n => n.group));
  const groups = state.groups.filter(g => used.has(g.id));
  if (group !== 'all' && !groups.find(g => g.id === group)) group = 'all';
  const online = state.nodes.filter(n => n.online).length;
  $('#tabs').innerHTML = (groups.length > 1 ? [{ id: 'all', name: '全部' }, ...groups].map(g =>
    `<span class="tab ${g.id === group ? 'on' : ''}" data-g="${esc(g.id)}">${esc(g.name)}</span>`).join('') : '') +
    `<span class="spacer"></span><span class="summary">在线 ${online} / ${state.nodes.length}</span>`;
  $$('#tabs .tab').forEach(t => t.onclick = () => { group = t.dataset.g; localStorage.setItem('lp-group', group); render(); });
  const nodes = state.nodes.filter(n => group === 'all' || n.group === group);
  const html = !nodes.length ? '<div class="card muted">暂无节点。登录后台添加节点后，在服务器上运行一键安装命令即可。</div>'
    : view === 'table' ? table(nodes) : `<div class="grid">${nodes.map(card).join('')}</div>`;
  // 只在内容变化时重绘，并保留横向/纵向滚动位置，避免每 2 秒跳回最左侧
  const box = $('#nodes');
  if (box._html !== html) {
    const w = box.querySelector('.tablewrap'), sl = w ? w.scrollLeft : 0, sy = window.scrollY;
    box.innerHTML = html; box._html = html;
    const w2 = box.querySelector('.tablewrap'); if (w2) w2.scrollLeft = sl;
    if (window.scrollY !== sy) window.scrollTo(0, sy);
  }
  const svcs = state.services || [];
  $('#svcSection').hidden = !svcs.length;
  $('#svcBody').innerHTML = svcs.map(s => {
    const ms = s.runners && s.runners.length ? Math.min(...s.runners.filter(r => r.ok).map(r => r.ms).concat([Infinity])) : Infinity;
    const st = { up: '<span class="ok">● 正常</span>', down: '<span class="bad">● 故障</span>', unknown: '<span class="muted">● 未知</span>' }[s.status];
    const cert = s.cert_days == null ? '-' : `<span class="${s.cert_days < 7 ? 'bad' : s.cert_days < 14 ? 'warn' : ''}">${s.cert_days} 天</span>`;
    return `<tr><td>${esc(s.name)} <span class="tag">${s.type.toUpperCase()}</span></td><td>${st}</td><td class="num">${ms === Infinity ? '-' : ms.toFixed(0) + 'ms'}</td><td>${cert}</td>
      <td>${(s.runners || []).map(r => `<span class="${r.ok ? 'ok' : 'bad'}" title="${esc(r.err || '')}">${esc(r.runner)}</span>`).join(' ')}</td></tr>`;
  }).join('');
}

async function poll() {
  try { state = await api('/api/state'); render(); } catch (e) { }
  setTimeout(poll, document.hidden ? 10000 : 2000);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) api('/api/state').then(s => { state = s; render(); }).catch(() => { }); });
poll();
