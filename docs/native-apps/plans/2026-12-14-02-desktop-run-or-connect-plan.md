# Native apps 2: desktop, run here or connect

**Goal**: on macOS and Linux, the app asks on first start whether to run Marshal on this machine or connect to one elsewhere, and works fully either way. A machine that runs a daemon can also add remote daemons by URL.

**Base**: `6a4ae292f`, after [plan 1](2026-12-14-01-https-transport-plan.md). **Design**: [Native apps](../design.md), D3.

**Scope and assumptions**: the app's start-up in `app/lib/main.dart`, the tray (`app/lib/src/daemon/`, `app/lib/src/menu/`), a first-run screen, Settings, and their tests. The tray reaches the daemon only by running `marshal daemon status --json` and its menu commands (`docs/distribution/d3-tray-app.md`), and that stays true. The daemon does not change.

## Task 1: the choice and where it is kept

**Files**: the preference store, a small model for the app's mode, `main.dart`, and tests.

- [ ] Write the failing tests first: a first start with no choice shows the first-run screen; a saved *run here* starts as today; a saved *connect* starts with only the URL hosts and never runs the `marshal` binary.
- [ ] Keep the mode in the app's preferences. An app that already finds a running local daemon and has no saved choice takes *run here* without asking, so nobody who uses the app today sees the question.
- [ ] In *connect* mode, discovery skips the local daemon and its tunnels and answers only the URL hosts.

## Task 2: the first-run screen

**Files**: a new screen under `app/lib/src/ui/`, the kit if something is missing, `app/test/support/screens.dart`, and goldens.

- [ ] Read `docs/studio-flutter/design-system.md` first. Build from the kit, and extend the system as its §10 says if a piece is missing.
- [ ] *Run Marshal here* says that the daemon will run on this machine and start at login, then hands over to the tray's existing install and start.
- [ ] *Connect to Marshal elsewhere* asks for a URL and a name, checks the URL with plan 1's check, and opens the Studio on that host once it answers.
- [ ] Settings › General shows the mode and lets the person change it. Leaving *run here* asks whether to stop the local daemon or leave it running, and never removes it silently.
- [ ] Register fixtures for the first-run screen, a URL that failed the check, and the mode row in Settings.

## Task 3: the tray in each mode

**Files**: `app/lib/src/menu/`, `app/lib/src/daemon/status.dart`, and their tests.

- [ ] In *run here* mode the tray is unchanged.
- [ ] In *connect* mode the tray shows each URL host's connection (connected, stale, unreachable or signed out) and opens the Studio. It offers no install, start, stop or restart, and it runs no `marshal` command.
- [ ] On Linux, where a desktop has no AppIndicator support, the app still runs without a tray icon and says once, in Settings, why there is none.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`.
- On the Mac, run a desktop build in *connect* mode against strix with the local daemon stopped, and in *run here* mode with strix added by URL. Record both in the pull request with screenshots from `scripts/ui-shots.sh`.
- Commit each task separately.
