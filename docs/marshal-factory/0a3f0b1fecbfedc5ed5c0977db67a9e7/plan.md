# Native apps 3: the Android client

**Goal**: an Android build of the app that reaches remote daemons by URL and shows the Studio's phone layout. It is released as a signed APK for sideloading.

**Base**: `6a4ae292f`, after [plan 1](2026-12-14-01-https-transport-plan.md). **Design**: [Native apps](../design.md), D1, D2, D5 and D6.

**Scope and assumptions**: a new `app/android/` runner, the platform splits in `app/lib/`, the release workflow, and docs. Android has `dart:io` but no unix socket to a daemon, no `marshal` binary and no tray. The Studio's phone layout already exists, because the browser uses it on a narrow screen.

## Task 1: the runner and the platform split

**Files**: `app/android/` (made with `flutter create --platforms=android` in `app/`, then trimmed), `app/lib/main.dart`, `host_discovery_*.dart`, `app/lib/src/daemon/`, `app/test/boundary_test.dart`.

- [ ] Add the Android runner, with application ID `dev.marshal.app` unless the repository already names one, and a minimum SDK the Flutter release in use supports.
- [ ] On Android the app starts straight into the Studio with the URL hosts. It never runs `marshal`, never looks for a socket, and has no tray. Where `main.dart` or `daemon/` assume a desktop, make the split explicit and test it, rather than letting a missing binary fail at run time.
- [ ] With no host yet, the app opens on the add-a-host form from plan 1.
- [ ] Allow HTTPS only. Add no clear-text exception, because a tailnet address served by `tailscale serve` has a valid certificate.
- [ ] Extend the boundary test for the Android split. Add no exception.

## Task 2: a phone that is used every day

**Files**: the shell under `app/lib/src/ui/shell/`, the screen registry, and goldens.

- [ ] Check every place at the phone width on a real device, both orientations, with the system font scale at 100% and 130%. Fix overflow in the kit or the screen as the design system says.
- [ ] The Android back gesture goes back within the Studio before it leaves the app.
- [ ] When the app returns from the background, the event streams reconnect and the Floor refreshes once, without a full reload.

## Task 3: build and release

**Files**: `.github/workflows/release.yaml`, a new `docs/native-apps/android.md`, and `.gitignore`.

- [ ] Add a release job that builds a release APK, signs it with a keystore held in repository secrets, and attaches it to the GitHub release beside the other app bundles. The keystore and its passwords never enter the repository.
- [ ] Write `docs/native-apps/android.md`: how to install the APK by sideloading, how to add a host (Tailscale on the phone, then the daemon's `web_url`), and what a browser sign-in refusal means.
- [ ] Add a CI build of a debug APK on pull requests that touch `app/`, so the Android build cannot rot between releases. Do not make it a required check.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`.
- Install the debug APK on an Android phone joined to the tailnet. Add strix by URL, open the Floor, open an item, and answer a question. Record it in the pull request with screenshots.
- Commit each task separately.
