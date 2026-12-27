"use strict";
// Only focus the local desk. No caching of requests, decisions or media.
self.addEventListener("notificationclick", event => {
  event.notification.close();
  event.waitUntil(focusDesk(event.notification.tag));
});

async function focusDesk(id) {
  if (!id.startsWith("card_") && !id.startsWith("control_")) return;
  const windows = await self.clients.matchAll({type:"window",includeUncontrolled:true});
  for (const tab of windows) {
    if (new URL(tab.url).pathname !== "/boards") continue;
    try {
      const channel = new MessageChannel();
      const until = Date.now()+3000;
      const ready = new Promise(resolve => {
        const timer=setTimeout(()=>resolve(false),3000);
        channel.port1.onmessage = e => {clearTimeout(timer);resolve(e.data === id);};
      });
      tab.postMessage({review:id,until}, [channel.port2]);
      if (await ready) return await tab.focus();
    } catch { /* A closed or unfocusable tab must not swallow a click. */ }
  }
  return self.clients.openWindow("/boards#"+encodeURIComponent(id));
}
