// The service worker of socio-libs/notify. It only gets messages and opens the
// app when they are tapped: it caches nothing.
self.addEventListener('install', function () { self.skipWaiting(); });
self.addEventListener('activate', function (e) { e.waitUntil(self.clients.claim()); });

self.addEventListener('push', function (e) {
  var m = {};
  try { m = e.data ? e.data.json() : {}; } catch (err) { m = { body: e.data ? e.data.text() : '' }; }
  var opts = { body: m.body || '', data: { url: m.url || '/' } };
  if (m.icon) { opts.icon = m.icon; opts.badge = m.icon; }
  if (m.tag) { opts.tag = m.tag; opts.renotify = true; }
  e.waitUntil(Promise.all([
    self.registration.showNotification(m.title || self.location.host, opts),
    // The open tabs update their bell.
    self.clients.matchAll({ type: 'window' }).then(function (cs) {
      cs.forEach(function (c) { c.postMessage({ type: 'notify:refresh' }); });
    })
  ]));
});

self.addEventListener('notificationclick', function (e) {
  e.notification.close();
  var url = new URL((e.notification.data && e.notification.data.url) || '/', self.location.origin).href;
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (cs) {
    for (var i = 0; i < cs.length; i++) {
      var c = cs[i];
      if (new URL(c.url).origin === self.location.origin && 'focus' in c) {
        return c.focus().then(function (w) { return w && w.navigate ? w.navigate(url) : self.clients.openWindow(url); });
      }
    }
    return self.clients.openWindow(url);
  }));
});
