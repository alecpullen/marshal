# Native apps 4: Android notifications through UnifiedPush

**Goal**: the Android app shows a notification when a daemon needs the person, the same events a browser subscribed with Web Push hears. Tapping the notification opens the item or thread in the app. Delivery goes through a UnifiedPush distributor such as ntfy, and the daemon uses the Web Push sender it already has.

**Base**: `6a4ae292f`, after [plan 3](2026-12-14-03-android-client-plan.md). **Design**: [Native apps](../design.md), D4.

**Scope and assumptions**: the Android app's push client, Settings › Notifications, and, only if Task 1 shows it is needed, the daemon's Web Push sender. The daemon keeps each subscription's endpoint and keys as credentials in its secret store, and `<stateDir>/push.json` holds only the device's ID, name and events (`web/bridge/webpush.go`, `web/bridge/contract/push.go`). Firebase Cloud Messaging is not part of this plan.

## Task 1: prove the path before building on it

**Files**: none committed except a short note in the pull request, plus tests if the sender changes.

- [ ] With a ntfy server and the ntfy Android app as the distributor, register a test UnifiedPush endpoint. Send it a message from the daemon's sender (`internal/push`) with a fresh Web Push key pair, the way a browser subscription is sent to, and confirm it arrives and decrypts.
- [ ] Record what the distributor needed: the encoding, the VAPID header, the TTL and urgency headers, and any size limit.
- [ ] If the sender needs a change to reach the endpoint, make it in `internal/push`, with a test that pins the new behaviour and the old one beside it. Add no second sender. If the endpoint cannot take Web Push at all, stop here and say so in the pull request, because the design's D4 is then wrong.

## Task 2: subscribe from the app

**Files**: a push client for Android in `app/lib/src/client/` (an `_io` file, beside `push_io.dart`), the UnifiedPush connector the Flutter ecosystem provides, `app/lib/src/ui/settings/notifications_section.dart`, and tests.

- [ ] Read `push.dart`, `push_web.dart` and the push routes first. The Android client answers the same interface the web adapter does.
- [ ] Turning notifications on for a host asks the distributor for an endpoint, makes the key pair, and posts the subscription to that host's push route with a device name and the events chosen, as a browser does. The private key stays on the phone in the platform's secure storage.
- [ ] When no distributor is installed, Settings says so, names ntfy as one, and offers nothing that cannot work.
- [ ] A new endpoint from the distributor replaces the subscription on every host that had one. A host that no longer holds the device's subscription (`needsRenewal`) is renewed.
- [ ] Turning notifications off removes the subscription from the host.

## Task 3: show and open

**Files**: the Android notification channel set-up, the app's routing for deep links, and tests.

- [ ] Decrypt each message on the phone and show it with the title and words the daemon sent, in one channel per kind of event so the person can mute a kind in Android's settings.
- [ ] Tapping opens the app on the host and the item, question or thread the message names, using the Studio's existing place links.
- [ ] A message for a host the app no longer knows is dropped without showing anything.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`, and `go test ./internal/push/... ./web/bridge/...` if the sender changed.
- On a phone with ntfy installed, subscribe to strix, let an item ask a question, and tap the notification. Record it in the pull request, along with the time from the question to the notification.
- Commit each task separately.
