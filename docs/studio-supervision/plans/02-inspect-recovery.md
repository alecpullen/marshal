# Recover Inspect without losing the session

A readable conversation remains usable when last-request or node detail fails. Preserve host
boundaries, permissions and tab pinning. Do not add global retries.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — none. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Distinguish missing sessions from missing detail

Depends on: none

- `web/bridge/http.go`
- `web/bridge/registry.go`
- `web/bridge/sessions.go`
- `web/bridge/sessions_test.go`

Add TestInspectSessionResolution using in-process fixtures for a terminal-attached project
session, a tracked session with no last request, a missing node and an unknown session. Compare
sessionStack, StackNode and LastRequest using identical host/session values. Capture the first
differing resolution or error before editing production. If the detail path drops a valid
binding, reuse the stack resolver and preserve child ID. Preserve status and body
compatibility, with distinct unknown-session evidence via the existing error mechanism. Never
auto-open a different project or grant access on refusal. If resolution is already identical
keep the regression tests and report that observation.

**Verify**

```sh
go test ./web/bridge -run "TestInspectSessionResolution|Session|LastRequest|StackNode"
```

## Task 2: Bound reopening and isolate reads

Depends on: 1

- `app/lib/src/model/inspect_model.dart`
- `app/lib/src/model/thread_inspector_models.dart`
- `app/lib/main.dart`
- `app/lib/src/ui/inspector/inspect_tab.dart`
- `app/test/model/inspect_model_test.dart`
- `app/test/model/thread_inspector_models_test.dart`
- `app/test/ui/inspector/inspect_test.dart`

Test a cold open racing stack load, an expired binding, an empty request history, 403, offline
and A→B selection with late A. InspectModel._reopening already retries 404. Share one in-flight
open per session binding, retry once on confirmed missing binding, preserve compatible bounded
recovery for ambiguous older hosts. Never retry denial. Resolve through the selected host and
pass the correct child identity for node reads. Suppress parent last-request data for children
without scope. Make ThreadInspectorModels.start avoid unsupported agent reads for ordinary
sessions. Keep prior data only for the same selection, indicate stale, offer retry and
expandable technical details. A successful reconnect refreshes the selected detail once. Verify
independent changes, mentions and transcript behavior.

**Verify**

```sh
cd app && flutter test test/model/inspect_model_test.dart test/model/thread_inspector_models_test.dart test/ui/inspector/inspect_test.dart test/ui/shell/inspector_test.dart
```

**Integration**

All named checks must pass. Format edited Dart sources and run `cd app && flutter analyze &&
flutter test`. For changed UI render the affected registered screens with `scripts/ui-shots.sh`
from the repository root and inspect the PNGs. Record any unavailable checks separately from
passing results.
