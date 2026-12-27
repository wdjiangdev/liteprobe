// LiteProbe shared helpers (no framework).
'use strict';
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

function fmtBytes(b, d = 1) {
  if (b == null || isNaN(b)) return '-';
  const u = ['B', 'K', 'M', 'G', 'T', 'P']; let i = 0; b = +b;
  while (b >= 1024 && i < u.length - 1) { b /= 1024; i++; }
  return b.toFixed(i ? d : 0) + u[i];
}
const fmtSpeed = b => fmtBytes(b) + '/s';
function fmtUptime(s) {
  if (!s) return '-';
  const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
  return d ? `${d}天${h}时` : h ? `${h}时${m}分` : `${m}分`;
}
function fmtAgo(ts) {
  if (!ts) return '从未';
  const s = Math.floor(Date.now() / 1000 - ts);
  if (s < 60) return s + ' 秒前'; if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
  if (s < 86400) return Math.floor(s / 3600) + ' 小时前'; return Math.floor(s / 86400) + ' 天前';
}
function flag(cc) {
  if (!cc || cc.length !== 2) return '🏳️';
  return String.fromCodePoint(...[...cc.toUpperCase()].map(c => 0x1F1E6 + c.charCodeAt(0) - 65));
}
const pct = (u, t) => t ? Math.min(100, u * 100 / t) : 0;
const lvl = (v, a, b) => v < a ? 'ok' : v < b ? 'warn' : 'bad';
const latLvl = ms => ms < 0 ? 'bad' : lvl(ms, 100, 200);
const lossLvl = l => lvl(l, 5, 20);
const CUR = { CNY: '¥', USD: '$', EUR: '€', HKD: 'HK$', JPY: '¥', GBP: '£' };

async function api(path, body) {
  const opt = body === undefined ? {} : { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-LP': '1' }, body: JSON.stringify(body) };
  const r = await fetch(path, { credentials: 'same-origin', ...opt });
  let j = null; try { j = await r.json(); } catch (e) { }
  if (!r.ok) throw new Error((j && j.error) || ('HTTP ' + r.status));
  return j;
}

// ----- theme -----
function applyTheme() {
  const t = localStorage.getItem('lp-theme') || 'auto';
  const dark = t === 'dark' || (t === 'auto' && matchMedia('(prefers-color-scheme: dark)').matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
  const b = $('#themeBtn'); if (b) b.textContent = { auto: '🌓', dark: '🌙', light: '☀️' }[t];
}
function toggleTheme() {
  const order = ['auto', 'dark', 'light'];
  const t = localStorage.getItem('lp-theme') || 'auto';
  localStorage.setItem('lp-theme', order[(order.indexOf(t) + 1) % 3]);
  applyTheme(); window.dispatchEvent(new Event('themechange'));
}
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => { applyTheme(); window.dispatchEvent(new Event('themechange')); });
applyTheme();
if ('serviceWorker' in navigator) navigator.serviceWorker.register('/sw.js').catch(() => { });

// ----- sparkline (SVG) -----
function spark(vals, w = 80, h = 18) {
  if (!vals || vals.length < 2) return `<svg class="spark" width="${w}" height="${h}"></svg>`;
  const ok = vals.filter(v => v >= 0); const max = Math.max(...ok, 1), min = Math.min(...ok, max);
  const span = Math.max(max - min, 1), n = vals.length;
  let d = '', pen = false, lost = '';
  vals.forEach((v, i) => {
    const x = (i / (n - 1) * w).toFixed(1);
    if (v < 0) { pen = false; lost += `<line x1="${x}" x2="${x}" y1="0" y2="${h}" class="lost"/>`; return; }
    const y = (h - 2 - (v - min) / span * (h - 4)).toFixed(1);
    d += (pen ? 'L' : 'M') + x + ' ' + y; pen = true;
  });
  return `<svg class="spark" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">${lost}<path d="${d}"/></svg>`;
}

// ----- line chart (canvas) -----
const PALETTE = ['#3b82f6', '#f59e0b', '#10b981', '#ef4444', '#8b5cf6', '#ec4899', '#14b8a6', '#64748b'];
function cssVar(n) { return getComputedStyle(document.documentElement).getPropertyValue(n).trim(); }

function drawChart(cv, times, series, opt = {}) {
  const dpr = window.devicePixelRatio || 1, W = cv.clientWidth, H = cv.clientHeight || 180;
  cv.width = W * dpr; cv.height = H * dpr;
  const c = cv.getContext('2d'); c.scale(dpr, dpr); c.clearRect(0, 0, W, H);
  const fmt = opt.fmt || (v => (+v).toFixed(v < 1 ? 2 : v < 10 ? 1 : 0) + (opt.unit || ''));
  const L = 58, R = 14, T = 10, B = 22, pw = W - L - R, ph = H - T - B;
  let max = opt.max || 0;
  series.forEach(s => s.vals.forEach(v => { if (v != null && v > max) max = v; }));
  if (!opt.max) max = max <= 0 ? 1 : max * 1.1;
  const n = times.length, X = i => L + (n <= 1 ? 0 : i / (n - 1) * pw), Y = v => T + ph - v / max * ph;
  c.font = '11px system-ui, sans-serif'; c.fillStyle = cssVar('--muted'); c.strokeStyle = cssVar('--grid'); c.lineWidth = 1;
  for (let i = 0; i <= 4; i++) {
    const v = max * i / 4, y = Y(v);
    c.beginPath(); c.moveTo(L, y); c.lineTo(W - R, y); c.stroke();
    c.textAlign = 'right'; c.fillText(fmt(v), L - 6, y + 4);
  }
  c.textAlign = 'center';
  const span = n ? times[n - 1] - times[0] : 0;
  for (let i = 0; i < 6 && n > 1; i++) {
    const idx = Math.round(i / 5 * (n - 1)), d = new Date(times[idx] * 1000);
    const lab = span > 2 * 86400 ? `${d.getMonth() + 1}/${d.getDate()}` : `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
    c.textAlign = i === 0 ? 'left' : i === 5 ? 'right' : 'center';
    c.fillText(lab, X(idx), H - 6);
  }
  series.forEach((s, k) => {
    c.strokeStyle = s.color || PALETTE[k % PALETTE.length]; c.lineWidth = 1.5; c.beginPath();
    let pen = false;
    s.vals.forEach((v, i) => { if (v == null) { pen = false; return; } pen ? c.lineTo(X(i), Y(v)) : c.moveTo(X(i), Y(v)); pen = true; });
    c.stroke();
    c.fillStyle = c.strokeStyle; // isolated points
    s.vals.forEach((v, i) => { if (v != null && s.vals[i - 1] == null && s.vals[i + 1] == null) c.fillRect(X(i) - 1.5, Y(v) - 1.5, 3, 3); });
  });
  // hover tooltip
  cv.onmousemove = cv.ontouchstart = e => {
    const r = cv.getBoundingClientRect(), px = (e.touches ? e.touches[0].clientX : e.clientX) - r.left;
    const i = Math.max(0, Math.min(n - 1, Math.round((px - L) / pw * (n - 1))));
    drawChart(cv, times, series, { ...opt, _hover: true });
    const c2 = cv.getContext('2d'); c2.setTransform(dpr, 0, 0, dpr, 0, 0);
    c2.strokeStyle = cssVar('--muted'); c2.beginPath(); c2.moveTo(X(i), T); c2.lineTo(X(i), T + ph); c2.stroke();
    const d = new Date(times[i] * 1000);
    const lines = [d.toLocaleString('zh-CN', { hour12: false })].concat(series.map(s => `${s.name}: ${s.vals[i] == null ? '-' : fmt(s.vals[i])}`));
    c2.font = '11px system-ui, sans-serif';
    const tw = Math.max(...lines.map(l => c2.measureText(l).width)) + 12, th = lines.length * 15 + 6;
    let tx = X(i) + 8; if (tx + tw > W) tx = X(i) - tw - 8;
    c2.fillStyle = cssVar('--card'); c2.strokeStyle = cssVar('--border');
    c2.fillRect(tx, T, tw, th); c2.strokeRect(tx, T, tw, th);
    lines.forEach((l, j) => { c2.fillStyle = j ? (series[j - 1].color || PALETTE[(j - 1) % PALETTE.length]) : cssVar('--fg'); c2.textAlign = 'left'; c2.fillText(l, tx + 6, T + 15 + j * 15); });
  };
  cv.onmouseleave = () => drawChart(cv, times, series, opt);
}

function legend(series) {
  return series.map((s, k) => `<span class="lg"><i style="background:${s.color || PALETTE[k % PALETTE.length]}"></i>${esc(s.name)}</span>`).join('');
}
