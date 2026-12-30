// Vibe Planet Service Worker for PWA Offline Fallback & Web Push Notifications (RFC 8291 / VAPID)

const STATIC_CACHE_NAME = 'vibe-planet-pwa-v1';
const OFFLINE_URL = '/offline.html';
const PRECACHE_ASSETS = [
  OFFLINE_URL,
  '/manifest.webmanifest',
  '/icons/v-moon/icon-192.png',
  '/icons/v-moon/icon-512.png',
  '/icons/icon-192.png',
  '/icons/badge-72.png',
  '/favicon.svg',
];

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(STATIC_CACHE_NAME)
      .then((cache) => cache.addAll(PRECACHE_ASSETS))
      .catch(() => {
        // Ignore precache failures in dev or partial offline environments
      })
      .then(() => self.skipWaiting())
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys
            .filter((key) => key.startsWith('vibe-planet-pwa-') && key !== STATIC_CACHE_NAME)
            .map((key) => caches.delete(key))
        )
      )
      .then(() => self.clients.claim())
  );
});

function isCacheableStaticPath(pathname) {
  return (
    pathname === OFFLINE_URL ||
    pathname === '/manifest.webmanifest' ||
    pathname.startsWith('/icons/') ||
    pathname.startsWith('/assets/')
  );
}

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;

  let url;
  try {
    url = new URL(req.url);
  } catch {
    return;
  }

  // Never intercept cross-origin requests or authenticated API / WebSocket paths
  if (url.origin !== self.location.origin) return;
  if (url.pathname.startsWith('/api/')) return;

  // Navigation requests: network-first with offline fallback page
  if (req.mode === 'navigate') {
    event.respondWith(
      fetch(req).catch(async () => {
        const cachedOffline = await caches.match(OFFLINE_URL);
        if (cachedOffline) return cachedOffline;
        return new Response('Vibe Planet is offline.', {
          status: 503,
          headers: { 'Content-Type': 'text/plain; charset=utf-8' },
        });
      })
    );
    return;
  }

  // Static app icons / immutable assets: cache-first with background refresh
  if (isCacheableStaticPath(url.pathname)) {
    event.respondWith(
      caches.open(STATIC_CACHE_NAME).then(async (cache) => {
        const cached = await cache.match(req);
        const networkPromise = fetch(req)
          .then((resp) => {
            if (resp && resp.ok && resp.type === 'basic') {
              cache.put(req, resp.clone()).catch(() => {});
            }
            return resp;
          })
          .catch(() => undefined);
        if (cached) {
          return cached;
        }
        const live = await networkPromise;
        return live || new Response('', { status: 504 });
      })
    );
  }
});

function sanitizeRelativeURL(raw) {
  if (typeof raw !== 'string') return '/';
  const s = raw.trim();
  if (!s.startsWith('/') || s.startsWith('//') || s.startsWith('/\\') || s.includes('\\')) {
    return '/';
  }
  if (/[\r\n\x00]/.test(s)) {
    return '/';
  }
  try {
    const resolved = new URL(s, self.location.origin);
    if (resolved.origin !== self.location.origin) {
      return '/';
    }
    return resolved.pathname + resolved.search + resolved.hash;
  } catch {
    return '/';
  }
}

self.addEventListener('push', (event) => {
  let payload = {
    title: 'Vibe Planet',
    body: '新しい通知があります',
    url: '/',
    tag: 'vibe-planet-notification',
    require_interaction: false,
    id: '',
  };

  if (event.data) {
    try {
      const parsed = event.data.json();
      if (parsed && typeof parsed === 'object') {
        payload = {
          title: typeof parsed.title === 'string' && parsed.title.trim() ? parsed.title : payload.title,
          body: typeof parsed.body === 'string' ? parsed.body : payload.body,
          url: sanitizeRelativeURL(parsed.url),
          tag: typeof parsed.tag === 'string' && parsed.tag.trim() ? parsed.tag : payload.tag,
          require_interaction: Boolean(parsed.require_interaction),
          id: typeof parsed.id === 'string' ? parsed.id : '',
        };
      }
    } catch {
      const text = event.data.text();
      if (text) {
        payload.body = text.slice(0, 300);
      }
    }
  }

  event.waitUntil(
    self.registration.showNotification(payload.title, {
      body: payload.body,
      icon: '/icons/icon-192.png',
      badge: '/icons/badge-72.png',
      tag: payload.tag,
      renotify: true,
      requireInteraction: payload.require_interaction,
      data: {
        url: payload.url,
        notificationId: payload.id,
      },
    })
  );
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const targetURL = sanitizeRelativeURL(event.notification?.data?.url || '/');
  const fullTarget = new URL(targetURL, self.location.origin).href;

  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((windowClients) => {
      for (const client of windowClients) {
        if (client.url.startsWith(self.location.origin)) {
          try {
            client.postMessage({
              type: 'vp:navigate',
              url: targetURL,
              notificationId: event.notification?.data?.notificationId || '',
            });
          } catch {
            // ignore
          }
          if ('focus' in client) {
            return client.focus();
          }
        }
      }
      if (self.clients.openWindow) {
        return self.clients.openWindow(fullTarget);
      }
      return undefined;
    })
  );
});
