// Vibe Planet Service Worker for Web Push Notifications (RFC 8291 / VAPID)

self.addEventListener('install', (event) => {
  event.waitUntil(self.skipWaiting());
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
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
