# Factory verification 2 — Usage and cost by item

**Factory key** `verification-2`

**Needs** None. Use the current telemetry seams and keep account quota handling from PRs #395 and #414.

**Goal** Measure per-item usage, repair counts and timing across the full Factory lifecycle (D3).

**Architecture** Reuse agent turn metrics, the bridge usage ledger and the timeline. Apply attribution at trusted dispatch and show gaps in reported data.

**Tech stack** Go, SQLite, JSONL, Flutter.

**Spec** [Factory verification](spec.md) and [in-flight work](references.md), included as text in the Factory spec field. Read AGENTS.md and docs/ARCHITECTURE.md.

## Global constraints

Use the current execution base and the existing Factory lifecycle. Keep web/ standard-library-only. Append optional wire fields with omitempty, regenerate the Dart contract and keep old journals byte-stable. Use isolated fixtures and injected dependencies in ordinary tests. Commit each task separately.

## Review focus

- A manual turn on the same worker or a retry must not be incorrectly charged to an effect.
- Stopping a run or losing telemetry can make an incomplete run appear cheap or free.
- An estimate or partial metric might be mistaken for invoice totals.

## Task 1: Carry trusted attribution and coverage

**Files** Extend internal/{agent/metrics.go,app/app.go,db/turnmetrics.go,db/migrations.go,acp/turn.go,acpwire/synthesize.go} as needed, plus web/bridge/{factory_workers.go,factory_synthesize.go,usage.go}. Add tests at metrics, ACP and ledger seams.

- [ ] Add failing coverage. TestFactoryUsageAttribution covers trusted dispatch metadata, manual turns, failed and cancelled attempts, continuation, replacement, parent/child deduplication, restart replay and older metrics rows.
- [ ] Run `scripts/test.sh quick ./internal/agent ./internal/acp ./internal/db ./web/bridge -run TestFactoryUsageAttribution` and confirm the test reaches the missing behaviour.
- [ ] Thread item, approval, effect and phase as typed driver metadata through prompt and synthesis dispatch and into the stored metric row. Reject metadata from viewer inputs. Record observed provider attempts at the real send/retry boundary where measurable. Count unavailable attempts and uninstrumented providers as gaps. Keep synthesis and child attribution available where the causal link can be proven. Count only once at the row persistence boundary. Preserve existing usage API output for legacy callers.
- [ ] Repeat the focused test and commit the completed task.

## Task 2: Aggregate by item and phase

**Files** Add web/bridge/factory_usage.go and factory_usage_test.go. Extend web/bridge/{factory_http.go,contract/factory.go} using existing usage and timeline sources.

- [ ] Add failing coverage. TestFactoryUsageReport covers measured and unpriced rows, pagination/window bounds, stopped and exhausted items, early failure, cache accounting, partial results, stale usage and old journals.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryUsageReport` and confirm the test reaches the missing behaviour.
- [ ] Add GET /api/factory/items/{id}/usage and a bounded project/window projection or export using the existing reporting seam. Reuse micro-USD estimates and preserve partial versus known zero. Include counts by phase and outcome, native turns versus measured requests, reported token categories, timeline CI wait and repair causes where recorded. Keep account quota separate. Deduplicate late metrics without blocking dispatch. Regenerate Dart.
- [ ] Repeat the focused test and commit the completed task.

## Task 3: Show item cost and document the pilot

**Files** Extend app/lib/src/{client/bridge_client.dart,model/factory_store.dart,ui/factory/work_item_screen.dart} and add focused usage model and UI tests. Add docs/factory-verification/usage-pilot.md.

- [ ] Add failing coverage. Fixtures cover sub-cent estimates, absent pricing, unknown request counts, stale and old hosts, failed items and a narrow viewport.
- [ ] Run `cd app && flutter test test/ui/factory/verification_usage_test.dart` and confirm the test reaches the missing behaviour.
- [ ] Read the Studio design system. Render a compact cost and time breakdown by phase using kit controls and explicit partial states. Document comparison units and sample selection for the direct CI and OCR pilots, including total spend across stopped runs and cost per item that reaches Ready. No hosted analytics or new provider requests.
- [ ] Repeat the focused test and commit the completed task.

## Acceptance

Run `scripts/test.sh quick ./internal/agent ./internal/acp ./internal/db ./web/bridge/...` and `cd app && flutter test`. Demonstrate deduplication on delayed telemetry and show test totals for a stopped item and a ready item. Report metric gaps honestly.
