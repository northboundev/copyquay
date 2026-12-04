const shell = 'copyquay-shell-v3';
const assets = [
  '/', '/style.css', '/app.js', '/i18n.js', '/manifest.webmanifest',
  '/icons/ui.svg', '/icons/mark.svg', '/icons/icon-180.png', '/icons/icon-192.png', '/icons/icon-512.png',
  '/fonts/Geist-Variable.woff2', '/fonts/GeistMono-Variable.woff2',
];
const allow = new Set(assets);

self.addEventListener('install', event => {
  event.waitUntil(caches.open(shell).then(cache => cache.addAll(assets)));
});
self.addEventListener('activate', event => {
  event.waitUntil(caches.keys().then(keys => Promise.all(
    keys.filter(key => key.startsWith('copyquay-shell-') && key !== shell).map(key => caches.delete(key)),
  )).then(() => self.clients.claim()));
});
self.addEventListener('fetch', event => {
  const url = new URL(event.request.url);
  if (event.request.method !== 'GET' || url.origin !== self.location.origin ||
      url.search || !allow.has(url.pathname)) return;
  event.respondWith(fetch(event.request).catch(async () => {
    const cache = await caches.open(shell);
    return await cache.match(event.request) ?? Response.error();
  }));
});
