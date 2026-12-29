// LiteProbe service worker: a small offline fallback for the public pages.
// Never cached: the API, the agent socket, downloads, the admin panel and any
// share link. HTML is network-first (one entry per page, query ignored);
// assets are cached only under their content-hashed URL (?v=), so new HTML
// never pairs with old JS. The cache is bounded (oldest entries dropped).
const CACHE = 'liteprobe-v18';
const MAX_ENTRIES = 40;
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => {
  e.waitUntil(caches.keys().then(ks => Promise.all(ks.filter(k => k !== CACHE).map(k => caches.delete(k)))).then(() => self.clients.claim()));
});
const PAGES = ['/', '/node', '/index.html'];
function bypass(u, req) {
  if (req.method !== 'GET' || u.origin !== location.origin) return true;
  const p = u.pathname;
  return p.startsWith('/api/') || p.startsWith('/ws/') || p.startsWith('/download/') || p === '/install.sh' || p === '/sw.js' ||
    p === '/admin' || p.startsWith('/admin/') || p.startsWith('/admin.') || u.searchParams.has('share');
}
async function trim(c) {
  const ks = await c.keys();
  for (let i = 0; i < ks.length - MAX_ENTRIES; i++) await c.delete(ks[i]);
}
async function put(key, r) {
  const c = await caches.open(CACHE);
  await c.delete(key); // re-insert so the newest entries are kept when trimming
  await c.put(key, r);
  await trim(c);
}
self.addEventListener('fetch', e => {
  const req = e.request, u = new URL(req.url);
  if (bypass(u, req)) return;
  if (PAGES.includes(u.pathname)) {
    const key = u.origin + u.pathname;
    e.respondWith(fetch(req, { cache: 'no-cache' }).then(r => {
      // a redirect (private site → login) or an error page is not the page
      if (r.ok && !r.redirected && r.type === 'basic') { const cp = r.clone(); e.waitUntil(put(key, cp)); }
      return r;
    }).catch(() => caches.match(key).then(m => m || Response.error())));
    return;
  }
  if (u.searchParams.has('v')) { // content-hashed asset: immutable, exact URL only
    e.respondWith(caches.match(req).then(m => m || fetch(req).then(r => {
      if (r.ok && r.type === 'basic') { const cp = r.clone(); e.waitUntil(put(req, cp)); }
      return r;
    })));
  }
  // everything else: plain network, no caching
});
