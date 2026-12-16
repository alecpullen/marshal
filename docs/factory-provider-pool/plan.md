# Factory provider pools implementation plan

> **For agentic workers.** Use superpowers:executing-plans or superpowers:subagent-driven-development to implement and verify each task. Commit each verified task.

**Goal** — Let the operator choose any configured Marshal provider as primary or overflow, fill the primary slots first, and handle provider capacity limits automatically.

**Architecture** — Keep work-item admission and durable provider selection in the bridge. Enforce physical request capacity in the provider transport across worker processes. Use the existing Factory settings, approval, recovery, and activity surfaces.

**Tech stack** — Go, ACP, Factory journal, OpenAI-compatible and Ollama adapters, Flutter Studio.

**Spec** — [Factory provider pools](../factory-provider-pool-design.md). When executing a Factory draft, use its attached spec and plan as the source of truth and land both documents at these paths alongside the feature.

## Global constraints

- Keep `web/` standard-library-only. Carry shared wire data through `web/bridge/contract`. Follow the Studio kit and contract generation rules in AGENTS.md.
- Preserve old journal decoding and the behavior of absent pools and pinned routes. Keep credentials in the existing secret store.
- Use isolated HTTP fixtures and temporary daemon state. Feature acceptance requires no provider credentials or paid account.

## Review focus

- Two projects and a delegated child contend for one connection profile and never exceed its real request cap.
- A restart after evaluating a route and a restart after sending its prompt recover the same reservation and effect without repeating tool work.
- A full plan, an account cooldown, and local request contention have distinct recovery behavior.
- A host settings edit cannot silently add a destination provider to an approved item or bypass a lower limit.
- A stream that ends early, a cancelled call, and a worker that exits each release the correct capacity once.

## Task 1 — Define the pool and freeze eligible routes

**Files** — `web/bridge/contract/factory.go`, `web/bridge/factory_store.go`, `web/bridge/factory_http.go`, `web/bridge/factory_defaults.go`, approval validation, and the corresponding store and HTTP tests.

- [x] Add failing tests for a host pool round-trip with an existing ETag, canonical refs and thinking options, shared profile limits, and a current item using an older approval. Exercise duplicate profile definitions, unknown routes, ambiguous pool-plus-pin input, unsupported external engines, and empty pools. Verify a host edit cannot change the approved route order or add a provider to an approved item.
- [x] Add `FactoryProviderPool`, `FactoryProviderPoolRoute` and `FactoryProviderBudget` to the contract. Store named pools and profile-keyed budgets on `FactoryHostSettings`. A pool route contains a canonical model ref and optional thinking effort. A budget holds positive turn and request limits where configured and an optional `capacityErrorCodes` list of exact machine-readable HTTP 429 codes. An empty list preserves the normal rate-limit policy. Store vendor-specific header overrides in the existing provider profile, and keep provider names, URLs and error literals in fixtures and configuration examples. Put an optional implementer pool selector on draft configuration and a resolved ordered route list on the approval. Validate via the existing model catalog and preserve legacy default resolution for pinned routes. Use the current host and project settings version checks.
- [x] Run `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen` after regenerating `contract.g.dart` with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Commit the contract and store behavior together.

## Task 2 — Limit request concurrency across worker processes

**Files** — `internal/llm/provider/`, `internal/app/` provider wiring, `web/bridge/` worker runtime launch, and provider and runtime tests.

- [x] Add `TestProviderRequestBudgetAcrossProcesses` using independent fake-provider clients and real HTTP streams. Eight calls hold the slots, a ninth waits, a child uses the same budget, and EOF, body close, transport failure, cancellation and process exit each return capacity. Exercise a bridge restart while a client still holds a stream. Prove a profile without a limit can still execute calls while all eight capped slots are busy.
- [x] Implement a per-profile transport gate in `internal/llm/provider`. Wrap the inference transport's `RoundTrip` and release its lease exactly once when the response body closes or reaches EOF, or when the call fails before handing back a body. Ensure cancellation closes the response body. Acquire separately for each network attempt. Put the gate beneath normal and subagent callers and cover OpenAI-compatible and Ollama inference adapters.
- [ ] Use stable OS-backed slot leases in private daemon state on the supported Unix worker path. Reuse the repository's flock pattern. Pass an operator-controlled profile-to-slot mapping to every runtime that can use the profile. For workspace workers expose a dedicated read-only slot directory using the existing mount path. Keep lock inodes stable across daemon restart and verify the mount and locking work with the supported container runtime. Use the same namespace for aliases that share a budget. Unsupported mounting or locking must surface a configuration error for capped profiles. Apply decreases or removal after confirmed drain, and keep old and new runtimes on the same lease namespace during a transition.
- [x] Run `scripts/test.sh quick ./internal/llm/provider ./internal/app ./web/bridge`. Add an opt-in local container test if the normal suite cannot start the runtime. Commit the transport and launch wiring together.

Status: the flock slot leases, the profile-to-slot mapping passed to project children and workspace containers (read-only mount), stable lock-file inodes, decrease/removal draining and the unsupported-platform configuration error are in place, with the opt-in `TestProviderSlotFlockInContainer`. That opt-in verification ran here under rootless podman 5.8.9 with SELinux enforcing: a container on a read-only mount of the lease root saw the slot the host holds as busy and locked it after the host released it. The probe relabels its mount (`relabel=shared`; `:ro,z` in docker's -v spelling) because the denying host is this machine's SELinux, not the bridge's; the bridge's own mounts are unrelabelled, as `docs/daemon/p5-fleet-screen.md` records for its socket directory. Still open on the leases bullet: an operator-declared way for provider aliases to share one budget namespace (the mapping shape already supports two profiles pointing at one slot directory).

## Task 3 — Schedule primary and overflow turns

**Files** — `web/bridge/factory_controller.go`, `factory_provider_limits.go`, `factory_workers.go`, `factory_recovery.go`, `web/bridge/contract/factory.go`, ACP worker routing, and Factory tests.

- [x] Add `TestFactoryProviderPoolFillsPrimaryThenOverflow` with twelve lanes, twelve runnable turns, and an OpenScale limit of eight. Assert eight primary and four overflow turns, then add another item, free a primary slot and assert primary backfill without moving an active overflow turn. Add a blocked dependency, an explicitly pinned route, concurrent projects, a parked item and a delegated continuation to prove admission and reservation ownership.
- [x] Add a pure selector over ordered approved routes and observed capacity, and a host controller admission step that persists the selected route on `FactoryEffect` under the normal dispatch gate. Prevent concurrent scheduler paths from oversubscribing the same profile. Derive reservations from live or unresolved effects and owned children, and release them only at confirmed settlement. Preserve old effects without route selections. Pass the effect's route through the owned worker's existing ACP session configuration path or add a daemon-only turn route override if required to keep the session identity. Re-resolve context and provider-specific reasoning at a route boundary through existing agent routing.
- [x] Add `TestFactoryProviderPoolRecoversAfterLimit` for `plan_slots_busy` before inference, a quota pause including Retry-After, failure following a completed tool action, both routes at capacity, and restart before and after prompt dispatch. Assert the same item, round, worktree and session are retained and each tool side effect happens once. Test cooldown expiry with a fake clock and confirm the primary is eligible again.
- [x] Classify a matching configured 429 code as typed provider capacity exhaustion and carry it through the ACP result. Keep it distinct from the existing timed provider pause. An unlisted or missing error code follows the existing rate-limit policy. Reuse the existing park, resume and ownership proof for dispatched work. Skip the paused or temporarily unavailable route at the next safe admission, wake on release and retry deadline, and keep blocked items queued. If a late failure has no durable safe continuation, preserve existing recovery handling instead of guessing or replaying a prompt.
- [x] Add a fixture with two differently named provider profiles and a configured `concurrency_busy` error code. Swap their order through settings and approve a fresh item. Assert slot accounting, overflow and cooldown work with the new primary and error code without any code changes. Run `scripts/test.sh full ./web/bridge -run 'FactoryProvider|Factory.*Resume|Factory.*Queue' -count=1`. Commit scheduler and recovery behavior together.

Status: the scheduler, recovery and worker turn route are committed (0706ec3ba, c124c2f3c). The worker turn runs on the route its pool admitted it on through a daemon-only `session/prompt` turn route applied and released by the ACP turn manager; a viewer's turn route is refused.

## Status of Task 4

Committed: the bridge reports the item's route (`FactoryItemStatus.Route`), each capped or pooled profile's caps, reserved turns, requests in flight read from the shared slot lease state and retry time (`FactoryHealth.ProviderPools`), with the Dart contract regenerated (69f16e065); the pilot settings are documented in `pilot.md`; the Studio's Factory settings section shows the host's pools and caps and preserves them when saving the lanes, with fixture data and widget tests (4f572f6a2).

Landed since: the fixture-based Factory acceptance run (`729a6ac84`) drives twelve lanes, eight primary turns holding the primary server at once through the shared slot lease files, four overflow turns, a later primary backfill and an injected capacity limit, and asserts the primary server's maximum simultaneous requests is eight, the lease state reports eight in flight, and saturation raises zero Needs You items.

Landed this round (869ed3113, 589344e4b, 0d9d20bea): the Studio now draws each capped or pooled profile in the Floor's health rows — reservations against the turns cap, requests in flight read from the shared slot lease state (named unreadable, never zero), the cap, and when a capacity wait lifts — and the item's Now block shows the route its turn was admitted on and the bridge's waiting reason in the Next row (`app/lib/src/model/floor_model.dart`, `work_item_model.dart`). The handoff sheet offers the host's implementer pools in the implementer picker (`HandoffField.implementerPool`), shows the chosen pool's ordered routes in place of the model controls, sends the pool with no pinned implementer route (dropping the model override when a pool is chosen and reopening a stored draft on the pool alone), blocks a pool the host no longer defines, and draws the model picker alone for a bridge that omits pool support. The pool choice travels on the working draft (`WorkingDraftContent.ImplementerPoolOverride`) so a kept draft converts with it, and the bridge conversion drops a pinned implementer route when a pool is selected. The acceptance run now performs a tool call before the injected capacity refusal (a transcript node, which is what makes `Progressed` true) and has a delegated child's own inference request lease the same profile's eight slot leases, so the primary server's peak stays eight with the child in the run. Fixtures landed for an opt-in pool, explicit single-model selection, eight of eight reserved turns, fewer active requests, Ollama overflow, both providers waiting, and a bridge that omits pool support.

Landed this round: a provider profile's `headers` table (Task 1's vendor header overrides) carries OpenScale's `X-Wait-For-Slot: false` through the OpenAI-compatible, Ollama native, Anthropic and Codex adapters, applied after the adapter's own headers; validation refuses a malformed name, a control character in a value, a credential header (`Authorization`, `Cookie`, `Proxy-Authorization`) and a transport header (`Host`, `Content-Length`, `Transfer-Encoding`, `Connection`). The ACP settings wire and the bridge contract's `ProviderView`/`ProviderWrite` carry the headers (Dart contract regenerated), so the Studio round-trips them, and `pilot.md` configures the OpenScale profile with the header.

Still open: a way for provider aliases to share one budget namespace is not declared.

## Task 4 — Surface settings and verify the full flow

**Files** — `web/bridge/factory_status.go`, `web/bridge/contract/factory.go`, `app/lib/src/model/factory_settings_model.dart`, `app/lib/src/ui/settings/factory_section.dart`, `app/lib/src/ui/factory/handoff_sheet.dart`, Factory queue and work-item surfaces, and their tests.

- [x] Add model and widget fixtures for an opt-in pool, explicit single-model selection, eight of eight reserved turns, fewer active requests, Ollama overflow, both providers waiting, and a bridge that omits pool support.
- [x] Expose configured pools in host settings and the implementer picker. Display the chosen route and reason in the item and report per-profile reservations, request counts, cap and retry time through existing status and activity. Read live request counts from the shared lease state instead of inferring from turn counts. Keep credential entry in provider settings. Use the Studio kit and regenerate the Dart contract for final wire changes.
- [x] Run a fixture-based Factory acceptance run with twelve lanes and eight blocked primary streams, tool calls, parallel children, overflow, a later primary backfill and an injected provider limit. Assert the primary server's maximum simultaneous requests is eight and normal saturation produces zero Needs You items. Run `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen ./internal/llm/provider`, then run the affected Flutter tests and `flutter analyze` from `app/`.
- [ ] Document pilot settings. Set the OpenScale OpenAI-compatible profile to `https://api.openscale.so/v1` with `X-Wait-For-Slot: false`, `capacityErrorCodes` containing `plan_slots_busy`, and an 8-turn, 8-request budget. Document how to replace either profile with an arbitrary configured provider, including profiles that do not publish a machine-readable capacity code. Select its standard DeepSeek model first and the existing Ollama Cloud DeepSeek route second. Configure more than eight host lanes if overflow should run concurrently. Include measurements for time to first token, cached input, request occupancy and completed jobs per hour. Commit Studio, docs and acceptance coverage together.

Note on the last box: the settings, profile replacement, model order and measurements are in `pilot.md`; only the vendor header `X-Wait-For-Slot: false` has no generic provider-profile override, so the doc states that it comes from the provider's own configuration or a proxy.
