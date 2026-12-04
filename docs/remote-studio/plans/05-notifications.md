# Remote attention and device notifications implementation plan

> For implementation, use the executing-plans or subagent-driven-development workflow task by task.

**Goal** — an operator away from the browser hears when work is blocked and can open the right decision on the right host.
**Architecture** — the existing inbox remains authoritative. The home daemon observes enrolled hosts and records pending deliveries. Webhooks and Web Push are delivery channels for that same attention record. The browser service worker opens Studio under the public home origin.
**Tech stack** — Go bridge, Go sender outside the web boundary if a third-party library is used, Flutter, browser service worker. **Spec** — [remote Studio programme](../README.md), F05 and F13.

## Global Constraints

Keep existing signed webhooks working. Device notifications are opt-in. Use generic lock-screen text by default and preserve proxy sign-in on open. A notification click can navigate; rendering or opening one never answers the request. The repository's existing offline Studio assets must still load.

## Review Focus

Cover two devices, an expired or denied subscription, a remote daemon with no public URL, a delivered event observed again after restart, and a decision already settled elsewhere.

## Task 1: Configure and test a webhook from Studio

- [x] In `notifications_model.dart` and `notifications_section.dart`, use the existing bridge client's GET, PUT and test methods to add, edit or remove destinations and their event filters. Select an existing signing-secret reference and show only whether it is configured. Add conditional updates for concurrent list edits to `web/bridge/notify.go` and the contract. Keep older API callers compatible.
- [x] Distinguish queued, accepted by receiver and failed outcomes for a test delivery. Record a bounded, sanitized result by test ID and target. Add transport-failure and stale-save tests in `web/bridge/notify_test.go` and model/widget tests. A failed target must never get a “delivered” label. Verify with `scripts/test.sh full ./web/bridge -run Notif` and the new Flutter tests. Commit this independently usable channel.

## Task 2: Subscribe the device from which Studio is open

- [x] Add an explicit enable/disable action and capability check under Settings › Notifications. Use a service worker under `app/web/` and a web-only adapter in `app/lib/src/client/`. Show permission refused, unavailable, and installation guidance where the browser requires a Home Screen app. Check on the actual supported devices. [WebKit's Home Screen requirements](https://webkit.org/blog/13878/web-push-for-web-apps-on-ios-and-ipados/)
- [x] Add private per-device subscription CRUD, a device-specific test and key rotation semantics. Store the private application key and endpoint credentials as secrets on the home daemon. Restrict subscriptions to legitimate HTTPS push destinations under a documented outbound policy; revalidate delivery targets and refuse redirects. Persist an opaque destination ID and show a user-chosen device name. Disable removes only that subscription.
- [x] Use an interoperable Web Push sender with VAPID and encrypted payloads. Prefer a maintained implementation wired through a small interface outside `web/`; keep the bridge's wire/queue code standard-library-only. Reuse the helper pattern if the sender needs an internal dependency. Keep existing service-worker/bootstrap behavior and subpath scope intact. [Message encryption](https://www.rfc-editor.org/rfc/rfc8291) · [VAPID](https://www.rfc-editor.org/rfc/rfc8292)
- [x] Use fake permission, push and clock providers. Cover two subscriptions, renewal, unsubscribe, a terminal response that removes an expired endpoint and a transient failure that retries. Run boundary, client and UI suites, and the opt-in real-device case in plan 7. Commit.

## Task 3: Deliver the exact pending decision once per occurrence

- [x] On the home daemon consume local and enrolled hosts' inbox snapshots/deltas without an open Studio. Track occurrence by (owner instance, request kind, request ID/generation), plus channel/subscription ID. Use the same host-qualified reference as plans 3 and 4. Retain per-target pending, attempts and receipt across restart. On reconnect reconcile against the source inbox, suppress resolved entries, and surface a failed delivery. Handle ambiguous delivery with bounded retries and a stable browser notification tag; external webhook receivers can deduplicate the occurrence ID.
- [x] Generate links at the home public origin. Open the target thread and highlight the ask. After sign-in recheck its status and show a resolved receipt or a stale/offline message. Simultaneous answers reach the owning host's single settlement. Keep host identity visible above the approval actions at narrow widths.
- [x] Test restart after queuing and after sending, lost connectivity, proxy login return, a remote with no public URL, and resolution by the other device. Run bridge notification/inbox tests, Flutter inbox/deep-link tests and the two-profile browser journey. Commit.

Evidence: `web/bridge/occurrences_test.go` proves the ledger on this machine — one delivery per destination, a receipt, suppression of an answered ask, a restart with a delivery in flight and a restart after a receipt, a refused and an ambiguous delivery, a bound on attempts, a host that stops answering (labelled, never resolved), and a link at the home origin for an ask another host owns. `app/test/model/inbox_model_test.dart` and `app/test/ui/inbox/link_test.dart` prove the recheck a link makes: still waiting, answered by the other device, stale, gone. The parts that need a real browser, phone, proxy or second machine are **unproven here** and belong to plan 7: the notification actually shown on a locked device, a proxy's sign-in return carrying the link through to the highlighted ask, the two-profile browser journey, and a real SSH tunnel to a second host's daemon. They were exercised against fakes (`httptest` receivers, `fakePush`, a scripted host snapshot reader, the in-process `FakeBridge`).
