// Runs in the background of the browser: shows alerts, also when Mailroom is closed.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));

self.addEventListener('push', e => e.waitUntil((async () => {
  let n; try { n = e.data.json(); } catch { n = { title: 'New mail', body: '', url: '#/f/1', tag: 'mail' }; }
  if (navigator.setAppBadge) (n.badge ? navigator.setAppBadge(n.badge) : navigator.clearAppBadge()).catch(() => { });
  // Whoever looks at Mailroom sees the mail come in. Safari insists on a notification for every push.
  const safari = /^((?!chrome|android|crios|firefox).)*safari/i.test(navigator.userAgent);
  const all = await self.clients.matchAll({ type: 'window' });
  if (!safari && n.tag !== 'test' && all.some(c => c.focused && c.visibilityState === 'visible')) return;
  await self.registration.showNotification(n.title, { body: n.body, tag: n.tag, renotify: !!n.tag, icon: 'icons/icon-192.png', badge: 'icons/badge-96.png', timestamp: (n.at || 0) * 1000 || Date.now(), data: { url: n.url, mail: n.mail },
    actions: n.mail ? [{ action: 'read', title: 'Mark as read' }, { action: 'archive', title: 'Archive' }] : [] });
})()));

self.addEventListener('notificationclick', e => {
  const n = e.notification, { url = '#/f/1', mail } = n.data || {};
  n.close();
  e.waitUntil((async () => {
    if (e.action && mail) {
      const r = await fetch('api/act', { method: 'POST', headers: { 'X-Mailroom': '1' }, body: JSON.stringify({ ids: [mail], do: e.action === 'read' ? 'read' : 'move', value: e.action === 'read' ? '' : '5' }) }).catch(() => null);
      if (r?.ok) return;
      return self.registration.showNotification('That did not work', { body: r?.status === 401 ? 'Sign in to Mailroom again.' : 'Mailroom could not be reached.', tag: n.tag, icon: 'icons/icon-192.png', data: n.data });
    }
    const all = await self.clients.matchAll({ type: 'window' });
    const c = all.find(x => x.visibilityState === 'visible') || all[0];
    if (c) { c.postMessage({ go: url }); return c.focus(); }
    return self.clients.openWindow('./' + url);
  })());
});
