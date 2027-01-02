'use strict';
let state = null, group = localStorage.getItem('lp-group') || 'all', view = localStorage.getItem('lp-view') || 'card', query = '', filt = '';
let sparkOn = localStorage.getItem('lp-spark') === '1'; // 表格延迟列：显示小折线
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
const B = (b, d = 2) => d === 2 ? fmtTraffic(b) : (t => t === '-' ? t : t.replace(/^([\d.]+)([KMGTP]?)B?$/, (m, v, u) => v + ' ' + u + 'B'))(fmtBytes(b, d));
const S = fmtRate;
const pctTxt = p => p.toFixed(1) + '%';
const statusDot = n => `<span class="sdot ${n.online ? '' : 'off'}" title="${n.online ? $t('在线') : $t('离线 · 最后在线 {0}', [fmtAgo(n.last_seen)])}"></span>`;
const offFor = n => n.last_seen ? fmtDur(Date.now() / 1000 - n.last_seen) : $t('从未上线');
const nodeLink = n => `/node?id=${encodeURIComponent(n.id)}`;

// ---- 时长 / 规格 / 费用 ----
// 30 天 2 小时 / 2 小时 5 分 / 5 分；short 只取最大单位
function fmtDur(s, short) {
  s = Math.max(0, Math.floor(s || 0));
  const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
  if (short) return d ? `${$t('{0} 天', [d])}` : h ? `${$t('{0} 小时', [h])}` : `${$t('{0} 分', [m])}`;
  return d ? `${$t('{0} 天 {1} 小时', [d, h])}` : h ? `${$t('{0} 小时 {1} 分', [h, m])}` : `${$t('{0} 分', [m])}`;
}
const specLine = n => [n.virt, n.arch, n.cpu_cores ? $t('{0} 核', [n.cpu_cores]) : ''].filter(Boolean).map(esc).join(' · ');
function quotaPct(n) { return n.traffic_quota ? rawPct(n.traffic_used, n.traffic_quota) : null; }
const remainStr = n => n.remain_value > 0 ? $t('剩余 {0}', [moneyStr(n, n.remain_value)]) : ''; // 已到期/过期不显示 0
// 容量：去掉多余的 0（500 GB、1 TB、1.5 TB）
const BT = b => B(b, 2).replace(/\.0+ /, ' ').replace(/(\.\d*[1-9])0+ /, '$1 ');
const expTxt = n => { const e = expireInfo(n); return e.t ? `<span class="${e.c}">${e.t}</span>` : ''; };
const soon = n => n.days_left != null && n.days_left <= 7; // 7 天内到期（含已过期）
// 自定义标签 + 隐藏标记（价格 / 到期 / 流量已有专门的列，这里不再重复）
function ctags(n) {
  let h = '';
  (n.tags || []).forEach(t => { h += tagHTML(t.text, t.color || 'indigo'); });
  if (n.labels) h += tagHTML(n.labels, 'gray', $t('配置'));
  if (n.hidden) h += tagHTML($t('隐藏'), 'gray');
  return h;
}
const bar = (p, cls = '') => `<div class="bar thin ${cls}"><i class="${barCls(p)}" style="width:${Math.min(p, 100).toFixed(1)}%"></i></div>`;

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
    case 'remain': return n.remain_value == null ? null : n.remain_value;
    case 'traffic': return n.traffic_quota ? quotaPct(n) : null;
  }
  if (!on) return null;
  switch (k) {
    case 'cpu': return r.cpu || 0;
    case 'mem': return pct(r.mem_used, r.mem_total);
    case 'disk': return pct(r.disk_used, r.disk_total);
    case 'up': return r.net_out_rate || 0;
    case 'down': return r.net_in_rate || 0;
    case 'tup': return n.online ? r.net_out_total || 0 : null;
    case 'tdown': return n.online ? r.net_in_total || 0 : null;
    case 'pup': return netUD(n, 'period')[0];
    case 'pdown': return netUD(n, 'period')[1];
  }
  return null;
}
// 首次点击的方向：资源/速率/流量默认从大到小，其余从小到大
const firstDir = k => ['cpu', 'mem', 'disk', 'up', 'down', 'tup', 'tdown', 'pup', 'pdown', 'status', 'traffic', 'remain'].includes(k) ? -1 : 1;
const coll = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' });
function sorted(nodes) {
  const idx = new Map(state.nodes.map((n, i) => [n.id, i]));
  return nodes.slice().sort((a, b) => {
    // 默认排序完全按后台手动顺序（分组顺序 → 节点顺序，服务端已排好）；选了排序字段时离线排在后面
    if (sort.k) {
      if (a.online !== b.online) return a.online ? -1 : 1;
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
  return [['name', $t('名称')], ['status', $t('运行时间')], ['cpu', 'CPU'], ['mem', $t('内存')], ['disk', $t('硬盘')], ['up', $t('上传速度')], ['down', $t('下载速度')],
    ...netNames.flatMap(nm => [[`net|${encodeURIComponent(nm)}|ms`, $t('{0} 延迟', [nm])], [`net|${encodeURIComponent(nm)}|loss`, $t('{0} 丢包', [nm])]]),
    ['traffic', $t('本期流量（配额占比）')], ['pup', $t('本期上行')], ['pdown', $t('本期下行')], ['price', $t('到期时间')], ['remain', $t('剩余价值')], ['tup', $t('累计上行(开机以来)')], ['tdown', $t('累计下行(开机以来)')], ['os', $t('系统')]];
}
const arrow = k => sort.k === k ? (sort.d === 1 ? '▲' : '▼') : '';
const sk = (k, label, cls = '') => `<button type="button" class="sk ${cls} ${sort.k === k ? 'on' : ''}" data-k="${esc(k)}" title="${$t('点击排序')}">${label}<em>${arrow(k)}</em></button>`;
const netNamesOf = nodes => { const s = []; nodes.forEach(n => (n.nets || []).forEach(x => { if (!s.includes(x.name)) s.push(x.name); })); return s; };

// ---- 三网：心跳条（最近若干次检测，每格按延迟等级着色，超时为红）----
function ticks(vals, on, n = 30) {
  const v = (vals || []).slice(-n), pad = n - v.length;
  let h = '';
  for (let i = 0; i < n; i++) {
    const x = i < pad || !on ? null : v[i - pad];
    h += `<rect x="${i * 4}" y="0" width="3" height="12" rx=".6" class="${x == null ? 'e' : x < 0 ? 'bad' : latLvl(x)}"/>`;
  }
  return `<svg class="ticks" viewBox="0 0 ${n * 4 - 1} 12" preserveAspectRatio="none" aria-hidden="true">${h}</svg>`;
}
const netDNS = x => x.err === 'dns' && x.ms < 0; // 最近一次探测是域名解析失败
const msTxt = x => { const ms = netMs(x); return netDNS(x) ? $t('DNS 失败') : ms == null ? (x.avg < 0 ? '-' : $t('超时')) : ms.toFixed(0); };
const netTitle = x => `${$t('{0} 当前 {1} · 平均 {2} · 丢包 {3}%', [x.name, x.ms < 0 ? failTxt(x.err) : x.ms + 'ms', x.avg < 0 ? '-' : x.avg + 'ms', x.loss])}`;

// ---- 网格（卡片）视图 ----
// 一行：标签 | 进度条 | 百分比 | 容量
function mrow(label, p, cap, on, txt) {
  return `<div class="mrow"><span>${label}</span>${bar(on && p != null ? p : 0, on && p != null ? '' : 'e')}<b>${txt != null ? txt : on && p != null ? pctTxt(p) : '–'}</b><em>${cap || ''}</em></div>`;
}
function card(n) {
  const r = n.report || {}, on = n.online, oi = osInfo(n.os);
  const mem = pct(r.mem_used, r.mem_total), disk = pct(r.disk_used, r.disk_total), q = quotaPct(n);
  const tags = ctags(n), price = esc(priceStr(n)), rem = esc(remainStr(n)), exp = expTxt(n); // 价格/币种/周期来自后台自由文本：一律转义
  const st = on ? `<span class="cst" title="${$t('已运行 {0}', [fmtUptimeLong(r.uptime)])}"><i class="sdot"></i>${fmtDur(r.uptime, true)}</span>`
    : `<span class="cst off" title="${$t('最后在线 {0}', [n.last_seen ? new Date(n.last_seen * 1000).toLocaleString(LOCALE, { hour12: false }) : '-'])}"><i class="sdot off"></i>${$t('离线 {0}', [n.last_seen ? fmtDur(Date.now() / 1000 - n.last_seen, true) : $t('从未上线')])}</span>`;
  const traffic = q != null ? mrow($t('配额'), q, BT(n.traffic_quota), true) : '';
  return `<div class="card ncard ${on ? '' : 'offline'}" data-href="${nodeLink(n)}">
  <div class="nch">${flag(n.country)}<a class="nname" href="${nodeLink(n)}" title="${esc(n.name + (n.public_remark ? '\n' + n.public_remark : ''))}">${esc(n.name)}</a>${st}</div>
  <div class="nsub"><span class="osv" title="${esc(n.os || '')}">${osIcon(n.os, 14)}<span>${esc(oi.short)}${n.virt ? ' · ' + esc(n.virt) : ''}${n.arch ? ' · ' + esc(n.arch) : ''}</span></span><span class="spacer"></span>${exp}</div>
  <div class="ncb">
    <div class="mrows">${mrow('CPU', on ? r.cpu || 0 : null, n.cpu_cores ? $t('{0} 核', [n.cpu_cores]) : '', on)}${mrow($t('内存'), on ? mem : null, on ? BT(r.mem_total) : '', on)}${mrow($t('硬盘'), on ? disk : null, on ? BT(r.disk_total) : '', on)}${traffic}</div>
    <div class="kv2 udg">${['speed', 'period', 'total'].map(k => `<span class="udl">${k === 'total' ? `${$t('累计')}<small>${$t('开机以来')}</small>` : NET_LABELS[k]}</span>${udHTML(n, k)}`).join('')}</div>
    ${n.no_nets ? `<div class="hb"><div class="hbr" title="${$t('此节点不测三网延迟')}"><span>${$t('三网')}</span>${ticks([], false)}<b class="muted">—</b><i class="muted">${$t('不测')}</i></div></div>` : ''}
    ${(n.nets || []).length ? `<div class="hb">${n.nets.map(x => `<div class="hbr" title="${on ? esc(netTitle(x)) : $t('离线')}"><span>${esc(x.name)}</span>${ticks(x.spark, on)}<b class="${on ? latLvl(netMs(x) == null ? -1 : netMs(x)) : 'muted'}">${on ? msTxt(x) + (netMs(x) == null || netDNS(x) ? '' : '<small>ms</small>') : '–'}</b><i class="${on ? lossLvl(x.loss) : 'muted'}">${on && x.loss > 0 ? x.loss.toFixed(0) + '%' : ''}</i></div>`).join('')}</div>` : ''}
    ${pingChips(n)}
    ${tags || n.public_remark ? `<div class="ntags">${tags}${n.public_remark ? `<span class="remark" title="${esc(n.public_remark)}">${esc(n.public_remark)}</span>` : ''}</div>` : ''}
  </div>
  <div class="ncf"><span>${$t('费用')}</span><b>${price || '–'}</b><span class="spacer"></span><b class="rem">${rem}</b></div>
</div>`;
}

// ---- 表格（列表）视图：两行单元格，1440 宽下所有关键列都能放下 ----
const dash = '<span class="muted">–</span>';
function resTd(cls, p, l2, on, title = '') {
  if (!on) return `<td class="${cls}">${dash}</td>`;
  return `<td class="${cls}"${title ? ` title="${esc(title)}"` : ''}><div class="c2"><b>${pctTxt(p)}</b>${bar(p)}<small>${l2}</small></div></td>`;
}
// 公开延迟任务（如「江苏电信」）：在执行节点的三网下方显示小标签
function pingChips(n) {
  if (!n.online) return '';
  const out = [];
  for (const t of state.pings || []) for (const r of t.results || []) {
    if (r.node_id !== n.id || r.at == null) continue;
    const bad = !r.ok || r.ms < 0, lv = bad ? 'bad' : latLvl(r.ms);
    out.push(`<span class="pchip" title="${$t('延迟任务 {0}{1}：{2}{3}', [esc(t.name), t.target ? paren(esc(t.target)) : '', bad ? failTxt(r.err) : Math.round(r.ms) + 'ms', r.loss > 0 ? $t(' · 丢包 ') + (+r.loss).toFixed(0) + '%' : ''])}"><span>${esc(t.name)}</span><b class="${lv}">${bad ? failTxt(r.err) : Math.round(r.ms)}</b></span>`);
  }
  return out.length ? `<div class="pchips">${out.join('')}</div>` : '';
}
function latTd(n, nets) {
  const on = n.online;
  return `<td class="c-lat"><div class="lat3">${nets.map(nm => {
    const x = netOf(n, nm);
    if (n.no_nets) return `<div class="l1" title="${$t('此节点不测三网延迟')}"><b class="muted">—</b><small>${esc(nm)}</small></div>`;
    if (!on || !x) return `<div class="l1"><b class="muted">–</b><small>${esc(nm)}</small></div>`;
    const ms = netMs(x), lv = netDNS(x) ? 'bad' : ms == null ? (x.avg < 0 ? 'muted' : 'bad') : latLvl(ms);
    const loss = x.loss > 0 ? `<i class="${lossLvl(x.loss)}">${x.loss.toFixed(0)}%</i>` : '';
    return `<div class="l1" title="${esc(netTitle(x))}"><b class="${lv}">${msTxt(x)}${sparkOn ? loss : ''}</b>${sparkOn ? spark(x.spark, 44, 12) : `<small>${esc(nm)}${loss}</small>`}</div>`;
  }).join('')}</div>${pingChips(n)}</td>`;
}
function table(nodes) {
  const nets = netNamesOf(nodes);
  const latH = `<div class="lath"><span>${$t('延迟 ms')}<button type="button" class="sptg ${sparkOn ? 'on' : ''}" id="sparkTg" title="${sparkOn ? $t('显示线路名') : $t('显示最近延迟折线')}">∿</button></span><div class="lat3">${nets.map(nm => sk(`net|${encodeURIComponent(nm)}|ms`, esc(nm))).join('')}</div></div>`;
  return `<div class="tablewrap"><table class="ntable"><thead><tr>
  <th class="c-name">${sk('name', $t('节点'))}</th><th class="c-st">${sk('status', $t('状态'))}</th>
  <th class="c-cpu">${sk('cpu', 'CPU')}</th><th class="c-mem">${sk('mem', $t('内存'))}</th><th class="c-disk">${sk('disk', $t('硬盘'))}</th>
  <th class="c-sp">${sk('up', NET_LABELS.speed)}<span class="skud">${sk('up', '↑')}${sk('down', '↓')}</span></th>${nets.length ? `<th class="c-lat">${latH}</th>` : ''}
  <th class="c-traf">${sk('traffic', NET_LABELS.period)}<span class="skud">${sk('pup', '↑')}${sk('pdown', '↓')}</span></th><th class="c-price">${sk('price', $t('价格 · 剩余'))}</th><th class="c-tot" title="${NET_TITLES.total}">${sk('tup', ($t('累计') + '<small>' + $t('开机以来') + '</small>'))}<span class="skud">${sk('tup', '↑')}${sk('tdown', '↓')}</span></th>
  </tr></thead><tbody>${nodes.map(n => {
    const r = n.report || {}, on = n.online, q = quotaPct(n), e = expireInfo(n), price = esc(priceStr(n)), tags = ctags(n);
    const mem = pct(r.mem_used, r.mem_total), disk = pct(r.disk_used, r.disk_total);
    const lv = [r.load1, r.load5, r.load15].map(v => (+v || 0).toFixed(2)), load = `${lv[0]}<span class="l5"> ${lv[1]} ${lv[2]}</span>`;
    return `<tr class="${on ? '' : 'off'}" data-href="${nodeLink(n)}">
    <td class="c-name"><div class="tn">${flag(n.country)}<div class="tnm"><div class="tl1"><a href="${nodeLink(n)}" title="${esc(n.name + ((n.tags || []).length ? '\n' + $t('标签：') + n.tags.map(t => t.text).join(SEP) : '') + (n.public_remark ? '\n' + n.public_remark : ''))}">${esc(n.name)}</a>${tags ? `<span class="ttags">${tags}</span>` : ''}</div>
      <small><span class="osv" title="${esc(n.os || '')}">${osIcon(n.os, 12)}</span><span class="tspec">${specLine(n) || esc(osInfo(n.os).short)}</span>${n.public_remark ? `<span class="tremark" title="${esc(n.public_remark)}">· ${esc(n.public_remark)}</span>` : ''}</small></div></div></td>
    <td class="c-st"><div class="c2"><span class="stxt">${statusDot(n)}${on ? $t('在线') : $t('离线')}</span><small>${on ? fmtDur(r.uptime) : offFor(n)}</small></div></td>
    ${resTd('c-cpu', r.cpu || 0, load, on, $t('负载 1/5/15 分钟'))}${resTd('c-mem', mem, B(r.mem_used), on, `${B(r.mem_used)} / ${B(r.mem_total)}`)}${resTd('c-disk', disk, B(r.disk_used), on, `${B(r.disk_used)} / ${B(r.disk_total)}`)}
    <td class="c-sp"><div class="c2 sp">${udHTML(n, 'speed')}</div></td>
    ${nets.length ? latTd(n, nets) : ''}
    <td class="c-traf" title="${$t('{0}{1} 重置', [q != null ? `${$t('配额 {0} / {1}（{2}%{3}），', [B(n.traffic_used), BT(n.traffic_quota), q.toFixed(1), overTxt(n.traffic_used, n.traffic_quota)])}` : $t('不限量，'), new Date(n.traffic_reset * 1000).toLocaleDateString(LOCALE)])}">${q != null
      ? `<div class="c2 tq"><b class="${q > 100 ? 'bad' : ''}">${q.toFixed(0)}%</b>${bar(q)}${udHTML(n, 'period')}</div>`
      : `<div class="c2 sp">${udHTML(n, 'period')}</div>`}</td>
    <td class="c-price">${price || e.t ? `<div class="c2 pr"><span>${price || dash}</span><small>${[esc(remainStr(n)), e.t ? `<span class="${e.c}">${e.t}</span>` : ''].filter(Boolean).join(' · ')}</small></div>` : dash}</td>
    <td class="c-tot"><div class="c2 sp">${udHTML(n, 'total')}</div></td></tr>`;
  }).join('')}</tbody></table></div>`;
}

// 表头点击（事件委托，刷新重绘后依然有效）
$('#nodes').addEventListener('click', e => {
  if (e.target.closest('#sparkTg')) { sparkOn = !sparkOn; localStorage.setItem('lp-spark', sparkOn ? '1' : '0'); render(); return; }
  const b = e.target.closest('.sk'); if (b) { clickSort(b.dataset.k); return; }
  // 点击卡片/行的任意位置进入节点详情（链接、按钮、选中文字时除外）
  if (e.target.closest('a,button,input,select,label,summary')) return;
  if (String(window.getSelection && window.getSelection()).trim()) return;
  const row = e.target.closest('[data-href]'); if (!row) return;
  if (e.ctrlKey || e.metaKey || e.button === 1) window.open(row.dataset.href, '_blank'); else location.href = row.dataset.href;
});
$('#nodes').addEventListener('auxclick', e => {
  if (e.button !== 1 || e.target.closest('a,button')) return;
  const row = e.target.closest('[data-href]'); if (row) window.open(row.dataset.href, '_blank');
});
function sortUI(nets) {
  const opts = ('<option value="">' + $t('默认排序') + '</option>') + sortKeys(nets).map(([k, l]) => `<option value="${esc(k)}">${esc(l)}</option>`).join('');
  const sel = $('#sortSel');
  if (sel._h !== opts) { sel.innerHTML = opts; sel._h = opts; }
  sel.value = sort.k; if (sel.value !== sort.k) sel.value = '';
  $('#sortDir').textContent = sort.d === 1 ? '▲' : '▼';
  $('#sortDir').disabled = !sort.k;
}
$('#sortSel').onchange = e => { const k = e.target.value; sort = k ? { k, d: firstDir(k) } : { k: '', d: 1 }; saveSort(); render(); };
$('#sortDir').onclick = () => { if (sort.k) { sort.d = -sort.d; saveSort(); render(); } };

// 搜索快捷键：Ctrl/⌘ + K 聚焦，Esc 清空并失焦
const isMac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
$('#qkbd').textContent = isMac ? '⌘ K' : 'Ctrl K';
document.addEventListener('keydown', e => {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k') { e.preventDefault(); $('#q').focus(); $('#q').select(); }
  else if (e.key === 'Escape' && document.activeElement === $('#q')) { $('#q').value = ''; query = ''; $('#q').blur(); render(); }
});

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
  $('#ovCores').innerHTML = `${all.reduce((a, n) => a + (n.cpu_cores || 0), 0)}<small>${$t('核')}</small>`;
  $('#ovAssets').innerHTML = `${$t('内存')} <b>${B(sum(n => n.report.mem_total), 1)}</b><br>${$t('磁盘')} <b>${B(sum(n => n.report.disk_total), 0)}</b>`;
  $('#ovTraffic').innerHTML = `<div class="ovv sp-up" style="font-size:16px">↑ ${fmtTraffic(sum(n => n.report.net_out_total))}</div><div class="ovv sp-down" style="font-size:16px;margin-top:2px">↓ ${fmtTraffic(sum(n => n.report.net_in_total))}</div>`;
  $('#ovChart').innerHTML = rateChart();
  $('#ovRate').innerHTML = `<span class="up">↑ ${fmtRate(up)}</span><span class="down">↓ ${fmtRate(down)}</span>`;
}
function tick() { $('#ovTime').textContent = new Date().toLocaleTimeString(LOCALE, { hour12: false }); }
tick(); setInterval(tick, 1000);

function matches(n, gname) {
  if (!query) return true;
  const hay = [n.name, n.country, regionName(n.country), n.os, osInfo(n.os).name, n.arch, n.virt, gname, n.labels, n.public_remark, ...(n.tags || []).map(t => t.text)].join(' ').toLowerCase();
  return query.split(/\s+/).every(w => hay.includes(w));
}

// 触摸或滚动（含表格横滑）进行中及结束后 IDLE_MS 内，推迟节点表格重绘
const IDLE_MS = 800;
let touching = false, lastInteract = 0, repaintTimer = 0;
const markInteract = () => { lastInteract = Date.now(); };
document.addEventListener('touchstart', () => { touching = true; markInteract(); }, { passive: true, capture: true });
document.addEventListener('touchmove', markInteract, { passive: true, capture: true });
['touchend', 'touchcancel'].forEach(ev => document.addEventListener(ev, () => { touching = false; markInteract(); }, { passive: true, capture: true }));
document.addEventListener('scroll', markInteract, { passive: true, capture: true }); // capture 才能收到 .tablewrap 的滚动
function interacting() { return touching || Date.now() - lastInteract < IDLE_MS; }
function deferRepaint() {
  if (repaintTimer) return;
  const tick = () => {
    if (interacting()) { repaintTimer = setTimeout(tick, Math.max(50, IDLE_MS - (Date.now() - lastInteract))); return; }
    repaintTimer = 0; render(true);
  };
  repaintTimer = setTimeout(tick, IDLE_MS);
}

// 把新 HTML 增量合并进现有 DOM：只改变化的文本/属性，结构不同才替换该节点
function patchHTML(el, html) { const t = document.createElement('template'); t.innerHTML = html; morphKids(el, t.content); }
function morphKids(a, b) {
  const an = Array.from(a.childNodes), bn = Array.from(b.childNodes);
  bn.forEach((y, i) => {
    const x = an[i];
    if (!x) a.appendChild(y);
    else if (x.nodeType !== y.nodeType || x.nodeName !== y.nodeName) a.replaceChild(y, x);
    else if (x.nodeType !== 1) { if (x.nodeValue !== y.nodeValue) x.nodeValue = y.nodeValue; }
    else if (!x.isEqualNode(y)) {
      for (const at of Array.from(x.attributes)) if (!y.hasAttribute(at.name)) x.removeAttribute(at.name);
      for (const at of Array.from(y.attributes)) if (x.getAttribute(at.name) !== at.value) x.setAttribute(at.name, at.value);
      morphKids(x, y);
    }
  });
  for (let i = an.length - 1; i >= bn.length; i--) an[i].remove();
}
function setHTML(el, html) { if (el._h !== html) { el.innerHTML = html; el._h = html; } }

function render(auto) { // auto=true：定时轮询触发（可因触摸/滚动推迟）；用户操作触发的立即重绘
  if (!state) return;
  document.title = siteTitle(state.title); $('#title a span').textContent = siteTitle(state.title); $('#ver').textContent = 'v' + state.version;
  if (state.admin) $('#adminLink').textContent = $t('后台 ✓');
  overview(state.nodes);
  const used = new Set(state.nodes.map(n => n.group));
  const groups = state.groups.filter(g => used.has(g.id)), gname = Object.fromEntries(state.groups.map(g => [g.id, g.name]));
  if (group !== 'all' && !groups.find(g => g.id === group)) group = 'all';
  const inGroup = state.nodes.filter(n => group === 'all' || n.group === group);
  const cnt = id => state.nodes.filter(n => id === 'all' || n.group === id).length;
  setHTML($('#tabs'), groups.length ? [{ id: 'all', name: $t('全部') }, ...groups].map(g =>
    `<button type="button" class="${g.id === group ? 'on' : ''}" data-g="${esc(g.id)}">${esc(grpName(g.name))}<i>${cnt(g.id)}</i></button>`).join('') : '');
  $$('#tabs [data-g]').forEach(t => t.onclick = () => { group = t.dataset.g; localStorage.setItem('lp-group', group); render(); });
  // 状态筛选（再点一次取消）：离线 / 7 天内到期（含已过期）
  const nOff = inGroup.filter(n => !n.online).length, nExp = inGroup.filter(soon).length;
  if (filt === 'off' && !nOff || filt === 'exp' && !nExp) filt = '';
  setHTML($('#chips'), [nOff || filt === 'off' ? `<button type="button" class="chip c-off ${filt === 'off' ? 'on' : ''}" data-f="off" title="${$t('只看离线节点')}"><i></i>${$t('离线')}<b>${nOff}</b></button>` : '',
    nExp || filt === 'exp' ? `<button type="button" class="chip c-exp ${filt === 'exp' ? 'on' : ''}" data-f="exp" title="${$t('只看 7 天内到期或已过期的节点')}"><i></i>${$t('即将到期')}<b>${nExp}</b></button>` : ''].join(''));
  $$('#chips [data-f]').forEach(c => c.onclick = () => { filt = filt === c.dataset.f ? '' : c.dataset.f; render(); });
  const nodes = sorted(inGroup.filter(n => matches(n, gname[n.group]) && (filt === 'off' ? !n.online : filt === 'exp' ? soon(n) : true)));
  sortUI(netNamesOf(state.nodes));
  $('#nodeCount').textContent = nodes.length;
  $('#nodeCount').title = `${$t('{0} 台 · {1} 在线', [nodes.length, nodes.filter(n => n.online).length])}`;
  const html = !state.nodes.length ? ('<div class="card muted">' + $t('暂无节点。登录后台添加节点后，在服务器上运行一键安装命令即可。') + '</div>')
    : !nodes.length ? ('<div class="card muted">' + $t('没有匹配的节点') + '</div>')
    : view === 'table' ? table(nodes) : `<div class="grid">${nodes.map(card).join('')}</div>`;
  // 只在内容变化时重绘，并保留滚动位置，避免每 2 秒跳动
  const box = $('#nodes');
  if (auto === true && box._h !== html && box.querySelector('.tablewrap') && interacting()) {
    deferRepaint(); // 触摸/滚动中重绘会打断手机横滑：结束 800ms 后再补渲染
  } else if (box._h !== html) {
    const w = box.querySelector('.tablewrap'), sl = w ? w.scrollLeft : 0, sy = window.scrollY;
    box.style.minHeight = box.offsetHeight + 'px';
    if (box._h == null) box.innerHTML = html; else patchHTML(box, html); // 增量更新：未变的节点（国旗图片等）不重建，iOS 不再闪
    box._h = html;
    const w2 = box.querySelector('.tablewrap'); if (w2) w2.scrollLeft = sl;
    box.style.minHeight = '';
    if (window.scrollY !== sy) window.scrollTo(0, sy);
  }
  const svcs = state.services || [];
  $('#svcSection').hidden = !svcs.length;
  setHTML($('#svcBody'), svcs.map(s => {
    const ms = s.runners && s.runners.length ? Math.min(...s.runners.filter(r => r.ok && !r.stale).map(r => r.ms).concat([Infinity])) : Infinity;
    const st = { up: ('<span class="stxt"><span class="sdot"></span>' + $t('正常') + '</span>'), down: ('<span class="stxt"><span class="sdot off"></span>' + $t('故障') + '</span>'), unknown: ('<span class="muted">' + $t('未知') + '</span>') }[s.status];
    const cert = s.cert_days == null ? '-' : `<span class="${s.cert_days < 7 ? 'bad' : s.cert_days < 14 ? 'warn' : ''}">${$t('{0} 天', [s.cert_days])}</span>`;
    return `<tr><td>${esc(s.name)} <span class="tag">${esc(String(s.type || '').toUpperCase())}</span></td><td>${st}</td><td class="num">${ms === Infinity ? '-' : ms.toFixed(0) + 'ms'}</td><td class="num">${cert}</td>
      <td>${(s.runners || []).map(r => `<span class="${r.stale ? 'muted' : r.ok ? 'ok' : 'bad'}" title="${esc(r.stale ? $t('检测结果已过期，状态未知') : (r.err || ''))}">${esc(r.runner === '服务端' ? $t('服务端') : r.runner)}</span>`).join(' ')}</td></tr>`;
  }).join(''));
}

async function poll() {
  try { state = await api('/api/state'); render(true); } catch (e) { }
  setTimeout(poll, document.hidden ? 10000 : 2000);
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) api('/api/state').then(s => { state = s; render(true); }).catch(() => { }); });
poll();
