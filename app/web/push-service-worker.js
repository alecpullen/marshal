// The push service worker for the Studio (docs/remote-studio/plans/
// 05-notifications.md, task 2).
//
// A service worker is the only thing a browser lets a page hand a push
// subscription to, so this file exists to turn one encrypted message into one
// notification, and to open the Studio where that notification points.
//
// It deliberately handles no `fetch`. The Studio's own bootstrap, its
// flutter_bootstrap.js and its base href are untouched: a worker that answered
// fetches would be a second caching layer deciding what the Studio loads.
//
// The payload is the bridge's pushPayload: {title, body, url, tag}. The words
// are on the lock screen, so they are the generic ones the bridge sends ("An
// agent needs you"), never the request's text. A notification can navigate to
// the place it names; it can never answer anything.

/* global self, clients */

self.addEventListener('push', function (event) {
  var data = {};
  try {
    data = event.data ? event.data.json() : {};
  } catch (e) {
    data = {};
  }
  var title = data.title || 'Marshal';
  var options = {
    body: data.body || 'Open Marshal to see what needs you.',
    // One tag per kind of event: a second notification of the same kind
    // replaces the first rather than stacking.
    tag: data.tag || 'marshal',
    // The place this notification opens. A relative URL is resolved against
    // the worker's scope, so a Studio under a subpath stays there.
    data: { url: data.url || './' },
    icon: 'icons/Icon-192.png',
    badge: 'icons/Icon-192.png',
  };
  event.waitUntil(self.registration.showNotification(title, options));
});

self.addEventListener('notificationclick', function (event) {
  event.notification.close();
  var url = (event.notification.data && event.notification.data.url) || './';
  var target;
  try {
    target = new URL(url, self.registration.scope).href;
  } catch (e) {
    target = self.registration.scope;
  }
  event.waitUntil(
    clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (windows) {
      // A Studio already open is focused rather than opened twice. Opening it
      // again would lose whatever the person was in the middle of.
      for (var i = 0; i < windows.length; i++) {
        if (windows[i].url === target && 'focus' in windows[i]) {
          return windows[i].focus();
        }
      }
      if (clients.openWindow) return clients.openWindow(target);
    }),
  );
});

// The browser replaced the subscription on its own (a push service rotating
// its endpoint, for example). The opaque destination ID this page remembers is
// what lets the Studio renew the same device instead of adding a second one, so
// the open pages are told and one of them re-subscribes.
self.addEventListener('pushsubscriptionchange', function (event) {
  event.waitUntil(
    clients.matchAll({ type: 'window', includeUncontrolled: true }).then(function (windows) {
      for (var i = 0; i < windows.length; i++) {
        windows[i].postMessage({ type: 'marshal:pushsubscriptionchange' });
      }
    }),
  );
});
