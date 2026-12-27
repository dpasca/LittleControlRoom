"use strict";
// Only focus the local desk. No caching of requests, decisions or media.
self.addEventListener("notificationclick", event => {
  event.notification.close();
  event.waitUntil(focusDesk(event.notification.tag));
});

async function focusDesk(id) {
  if (!id.startsWith("card_")) return;
  const windows = await self.clients.matchAll({type:"window",includeUncontrolled:true});
  for (const tab of windows) {
    if (new URL(tab.url).pathname !== "/boards") continue;
    try {
      const channel = new MessageChannel();
      const ready = new Promise(resolve => {
        channel.port1.onmessage = e => resolve(e.data === id);
        setTimeout(() => resolve(false), 500);
      });
      tab.postMessage({review:id}, [channel.port2]);
      if (await ready) return await tab.focus();
    } catch { /* A closed or unfocusable tab must not swallow a click. */ }
  }
  return self.clients.openWindow("/boards#"+encodeURIComponent(id));
}
