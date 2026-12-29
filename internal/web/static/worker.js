// The service worker. It only shows messages and opens the page of one. It has no "fetch"
// handler and uses no cache, so it never sees or keeps a page. Leave it that way.
"use strict";

self.addEventListener("push", (e) => {
  let m = {};
  try {
    m = e.data.json();
  } catch {
    // Browsers require that something is shown.
  }
  e.waitUntil(
    self.registration.showNotification(m.title || "vitalsink", {
      body: m.text || "Something needs a look.",
      tag: m.topic || "vitalsink",
      icon: "/static/icon-192.png",
      data: m.address || "/",
    }),
  );
});

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const page = new URL(e.notification.data || "/", self.location.origin);
  e.waitUntil(self.clients.openWindow(page.origin === self.location.origin ? page.href : "/"));
});
