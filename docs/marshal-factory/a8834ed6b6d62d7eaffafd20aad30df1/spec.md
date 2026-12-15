# Native apps: an Android client, and desktop apps that run a daemon or reach one

Status: draft, 2026-12-14. Follows the Studio programme's deferred item, "native iOS and Android builds, and push notifications from them" ([programme](../studio-flutter/programme.md), out of scope after F8), and the one-daemon design's access model ([one-daemon](../one-daemon/design.md) D10, D13).

## Goal

Three apps from the one Flutter project in `app/`:

- **Android**: a pure client. It reaches a daemon somewhere else and never runs one.
- **macOS** and **Linux desktop**: either run the daemon on this machine, as the tray does today, or reach a remote daemon with no local daemon at all.

The Studio is the same on all three: the same screens, the same kit, and the phone layout the browser already uses on a narrow screen.

## Where things stand

- `app/` builds the Studio for the web, macOS and Linux, with the tray on the desktop. `client/` has two transports. `transport_io.dart` sends every request down the local daemon's unix socket, and `transport_web.dart` uses the browser's fetch against the page's own origin.
- A desktop app finds its hosts through the local daemon (`host_discovery_io.dart`): the daemon itself and each host it keeps an SSH tunnel to. A desktop app with no local daemon reaches nothing.
- The browser reaches a remote daemon through the daemon's web listener behind the operator's proxy. The proxy signs the person in, and the daemon holds no bearer token for browsers (D10, D13). The web transport already reads a proxy's redirect to its login page as a sign-out (`transport_web.dart`).
- The daemon sends Web Push (RFC 8030 delivery, RFC 8291 encryption, RFC 8292 VAPID) to browser subscriptions (`web/bridge/webpush.go`, `internal/push`, `GET/POST /api/push…`). A desktop window has no Web Push (`push_io.dart`).
- Linux releases ship the app as a tarball (`.github/workflows/release.yaml`, the `app-linux` job). There is no `.rpm` and no AppImage.

## Decisions

**D1. One new transport: HTTPS to a daemon's published address.** A native app reaches a remote daemon the way a browser does: over HTTPS to the URL its proxy publishes, which is the daemon's `[daemon] web_url`. The app holds no token. A host is added by its URL and kept in the app's own preferences. This one transport serves Android and the desktop's remote mode.

**D2. The network signs the app in, in the first version.** With Tailscale on the device, `tailscale serve` publishes the daemon and the tailnet decides who reaches it. The app needs nothing more. A proxy with a login page, such as Authentik, oauth2-proxy or Cloudflare Access, is refused with a clear "this address asks for a browser sign-in, which this app cannot do yet". The app never follows a redirect to a login page and never shows a login page in a web view. Proxies that sign people in come later. Authentik can issue OAuth2 tokens, so a later version can sign in through the system browser and send a bearer token the proxy accepts.

**D3. Desktop: run here, connect, or both.** On first start the desktop app asks one question: run Marshal on this machine, or connect to a Marshal that runs elsewhere.

- *Run here* is today's app. The tray installs and manages the local daemon, and remote hosts are reached through the daemon's tunnels (`fleet.toml`).
- *Connect* runs no daemon. The tray shows the connection and offers no daemon commands. Hosts are URLs.

A machine that runs a daemon can also add remote daemons by URL, beside the tunnelled hosts. The Studio already shows many hosts and switches between them, so this is one host list with two ways in.

**D4. Android notifications use UnifiedPush first.** The daemon already speaks Web Push. UnifiedPush's current specification delivers Web Push messages to a distributor such as ntfy, which may be self-hosted. The Android app registers with the distributor, makes its own Web Push key pair, and sends the daemon a subscription in the same shape a browser does. The daemon delivers to it with the sender it already has.

Plan 4 proves this before building on it. If the daemon's Web Push cannot reach a UnifiedPush endpoint as it is, the plan changes the sender rather than adding a second one. Firebase Cloud Messaging stays the goal for notifications that need no distributor app. It is a later plan.

**D5. Distribution.** Android ships as a signed APK attached to the GitHub release, installed by sideloading. Linux ships as an `.rpm` and an AppImage beside today's tarball. There is no `.deb` and no Flatpak: a Flatpak sandbox fights a daemon that starts agents and containers. iOS is out of scope.

**D6. Platform rules stay where they are.** `client/` keeps its rule that a file importing `dart:io` ends `_io.dart` and one importing a browser API ends `_web.dart`. Android is an `_io` platform with no unix socket and no `marshal` binary, so host discovery there answers only the hosts the person added. `app/test/boundary_test.dart` is extended, not excepted.

## What this does not change

- The daemon's access model: there are no bearer tokens for the Studio, and the proxy authenticates.
- The Studio's screens, apart from first-run, the hosts list and notification settings.
- The tray on macOS when the person chooses to run here.

## Plans

They run in this order where they say so; otherwise they are independent.

1. [HTTPS transport and hosts by URL](plans/2026-12-14-01-https-transport-plan.md)
2. [Desktop: run here or connect](plans/2026-12-14-02-desktop-run-or-connect-plan.md), after plan 1
3. [The Android client](plans/2026-12-14-03-android-client-plan.md), after plan 1
4. [Android notifications through UnifiedPush](plans/2026-12-14-04-android-unifiedpush-plan.md), after plan 3
5. [Linux packages: .rpm and AppImage](plans/2026-12-14-05-linux-packages-plan.md)
