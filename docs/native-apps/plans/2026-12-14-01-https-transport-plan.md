# Native apps 1: HTTPS transport and hosts by URL

**Goal**: a native build of the app can reach a remote daemon over HTTPS at the address its proxy publishes, as a browser does, and the person adds such a host by its URL. This is the transport plans 2 and 3 stand on.

**Base**: `6a4ae292f`. **Design**: [Native apps](../design.md), D1, D2 and D6.

**Scope and assumptions**: `app/lib/src/client/` and the host registry, the Hosts section in Settings, and their tests. The daemon does not change. The web listener already serves the API and the event streams behind the proxy, refuses a cross-site state-changing request, and refuses a non-JSON body on `/api/` (`web/bridge/webguard.go`). A native app sends neither `Sec-Fetch-Site` nor `Origin`, so the guard lets it through, as it does curl.

## Task 1: the transport

**Files**: a new `_io` transport file in `app/lib/src/client/`, `transport.dart` (the interface), `bridge_client.dart` and `event_stream.dart` where they choose a transport, and tests under `app/test/client/`.

- [ ] Read `transport_io.dart`, `transport_web.dart` and `client/README.md` first. The new transport implements the same interface and keeps the rule that a file importing `dart:io` ends `_io.dart`.
- [ ] Write the failing tests first, against a local test server:
  - an ordinary request and a JSON body;
  - a line-by-line event stream that delivers each line as it arrives;
  - a non-2xx answer read the way the other transports read one;
  - a redirect that is not followed and becomes the same "signed out" failure the web transport raises;
  - a TLS failure reported as unreachable with the reason, not as signed out.
- [ ] Use `dart:io`'s HTTP client with redirects turned off. Send `Accept` and `Content-Type` as the web transport does, and no cookie jar.
- [ ] A redirect to another host is a sign-in page. Raise the signed-out failure with words saying the address asks for a browser sign-in, which this app cannot do yet (D2). Keep the location in the failure's details.
- [ ] The event stream reconnects as the other transports do, and a host that stops answering is marked stale and then unreachable by the existing host model (`host.dart`).

## Task 2: hosts the person adds by URL

**Files**: `app/lib/src/client/host.dart`, `host_discovery_io.dart`, `host_discovery_stub.dart`, the preference store, `app/lib/src/ui/settings/hosts_section.dart`, its model, the screen registry, and tests.

- [ ] A host added by URL is stored in the app's own preferences with the name the person gave it. It is not written to `fleet.toml`, which belongs to the daemon's SSH tunnels.
- [ ] Discovery answers the local daemon and its tunnels, as today, followed by the URL hosts. A URL host that does not answer is kept and marked unreachable, never dropped (F1 decision 8).
- [ ] Before saving, the add form reads `GET /api/daemon` at the URL. Show what answered, the daemon's name and version, or the failure in plain words: no answer, a certificate problem, a browser sign-in, or not a Marshal daemon.
- [ ] Removing a URL host forgets it in the app only.
- [ ] Reuse the Hosts section's existing rows and detail. Read `docs/studio-flutter/design-system.md` first and add no one-off widget. A URL host's detail says how it is reached ("over HTTPS at …") where a tunnelled host says "over SSH".
- [ ] Register fixtures for a URL host that answers, one that is unreachable, and one refused for a browser sign-in.

## Task 3: the boundary

- [ ] Extend `app/test/boundary_test.dart` so the new transport is held to the same rules as the others. Add no exception.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`.
- With a desktop build on a machine joined to the tailnet, add strix's published URL as a host, open its Floor, and leave the event stream open for ten minutes. Record what you saw in the pull request.
- Commit each task separately.
