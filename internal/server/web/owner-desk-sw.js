"use strict";
// Only focus the local desk. No caching of requests, decisions or media.
self.addEventListener("notificationclick", event => {
  event.notification.close();
  event.waitUntil(focusDesk(event.notification.tag));
});

async function focusDesk(id) {
  if (!id.startsWith("card_")) return;
  const windows = await self.clients.matchAll({type:"window",includeUncontrolled:true});
  const tab = windows.find(w => new URL(w.url).pathname === "/boards");
  if (!tab) return self.clients.openWindow("/boards#"+encodeURIComponent(id));
  tab.postMessage({review:id});
  return tab.focus();
}
