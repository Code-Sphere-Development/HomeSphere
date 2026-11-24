/// <reference lib="webworker" />
// Service worker: shows Web Push messages and handles their clicks. It does
// not cache or intercept requests. The decisions are in $lib/push (tested).
import { OPEN_CENTER, notificationFor, parsePush, planClick } from './lib/push';

const sw = self as unknown as ServiceWorkerGlobalScope;

// A new worker takes over at once: its only job is push, nothing to drain.
sw.addEventListener('install', () => void sw.skipWaiting());
sw.addEventListener('activate', (e) => e.waitUntil(sw.clients.claim()));

sw.addEventListener('push', (e) => {
  let data: unknown = null;
  try {
    data = e.data?.json();
  } catch {
    data = null;
  }
  const m = parsePush(data);
  // A browser requires a visible notification for every push; an unreadable
  // one gets a neutral text instead of none.
  const n = m ? notificationFor(m, sw.location.origin) : { title: 'HomeSphere', options: { icon: '/icons/icon-192.png' } };
  e.waitUntil(sw.registration.showNotification(n.title, n.options));
});

sw.addEventListener('notificationclick', (e) => {
  e.notification.close();
  e.waitUntil(
    (async () => {
      const windows = await sw.clients.matchAll({ type: 'window', includeUncontrolled: true });
      const plan = planClick(
        windows.map((w) => ({ url: w.url, visible: w.visibilityState === 'visible' })),
        e.notification.data,
        sw.location.origin
      );
      if (plan.kind === 'open') {
        await sw.clients.openWindow(plan.url);
        return;
      }
      const w = await windows[plan.index].focus();
      if (plan.center) w.postMessage({ type: OPEN_CENTER });
      else await w.navigate(plan.url);
    })()
  );
});
