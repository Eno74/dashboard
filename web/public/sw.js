// Offline copy of the static page: the HTML shell and the assets it names.
// Network first for the page itself so a new build shows up on the next visit,
// with the cached shell as the fallback when the server is down or unreachable.
// The server API (/api/...) is never cached here: widgets keep their own last
// data in localStorage and show errors for what the server could not answer.

const CACHE = 'dashboard-shell-v1';
const SHELL = new URL('./', self.registration.scope).href;
const SCOPE_PATH = new URL(SHELL).pathname;
const API_PATH = new URL('api/', SHELL).pathname;
// A server that is down can hang a request for a long time; with a cached shell, give up early.
const NAVIGATION_TIMEOUT_MS = 4000;

function isApi(url) {
  return url.pathname.startsWith(API_PATH);
}

// Stores the current shell and the same-origin assets it references, and drops
// cached files the new shell no longer uses. The shell is replaced last, so an
// interrupted update leaves the previous complete copy in place.
async function refreshShell() {
  const cache = await caches.open(CACHE);
  const response = await fetch(SHELL, { cache: 'no-cache' });
  if (!response.ok) throw new Error('shell unavailable');
  const html = await response.clone().text();

  const assets = new Set();
  for (const match of html.matchAll(/(?:src|href)="([^"]+)"/g)) {
    const url = new URL(match[1], SHELL);
    if (url.origin === location.origin && url.pathname.startsWith(SCOPE_PATH) && !isApi(url) && url.href !== SHELL) {
      url.hash = '';
      assets.add(url.href);
    }
  }
  await Promise.all(
    [...assets].map(async (href) => {
      if (!(await cache.match(href))) await cache.add(href);
    }),
  );
  await cache.put(SHELL, response);
  for (const request of await cache.keys()) {
    if (request.url !== SHELL && !assets.has(request.url)) await cache.delete(request);
  }
}

self.addEventListener('install', (event) => {
  event.waitUntil(refreshShell().then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    (async () => {
      for (const name of await caches.keys()) {
        if (name !== CACHE) await caches.delete(name);
      }
      await self.clients.claim();
    })(),
  );
});

async function navigate(event) {
  const cache = await caches.open(CACHE);
  const cached = await cache.match(SHELL);
  try {
    const response = await fetch(event.request, cached ? { signal: AbortSignal.timeout(NAVIGATION_TIMEOUT_MS) } : undefined);
    if (response.ok) {
      event.waitUntil(refreshShell().catch(() => {}));
      return response;
    }
    // A proxy in front of a stopped server answers with an error page; the offline copy is better.
    return cached ?? response;
  } catch {
    return cached ?? Response.error();
  }
}

async function asset(request) {
  const cache = await caches.open(CACHE);
  const cached = await cache.match(request);
  if (cached) return cached;
  const response = await fetch(request);
  // Hashed build files never change; refreshShell already lists them, so only those are kept.
  if (response.ok && new URL(request.url).pathname.includes('/assets/')) {
    await cache.put(request, response.clone());
  }
  return response;
}

self.addEventListener('fetch', (event) => {
  const { request } = event;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== location.origin || !url.pathname.startsWith(SCOPE_PATH) || isApi(url)) {
    return;
  }
  if (request.mode === 'navigate') {
    event.respondWith(navigate(event));
  } else {
    event.respondWith(asset(request));
  }
});
