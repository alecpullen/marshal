# Remote Studio delivery programme

**Status** — implemented, 5 December 2026. The operator confirmed that one task must be able to coordinate work across hosts. The [findings](findings.md) record observed behavior at `6f933be06`.

Every task in every plan below is implemented on `feat/remote-studio`, each with its own tests. The first increment: plan 1.1 (a retained checkout through a failed restoration) and 1.2 (a recovery queue beside a starting daemon); plan 2.1 (explicit ssh forwards without inherited forwards), 2.2 (enrollment problems and preview capability the browser can act on) and 2.3 (`marshal attach --host` over the owning daemon); plan 4.1 (stable daemon instance identity and work references) and 4.2 (host-scoped navigation and fleet reporting); plan 6.1 (the trust engine's decision throughout Studio) and 6.3 (named daemon instances beside the default).

The second increment: plan 1.3 (where each retained agent stands, daemon capacity, and the pause/resume the panel now sends), plan 3.1 (work discoverable and reopenable by type), plan 3.3 (durable prompt admission with receipts), plan 4.3 (idempotent cross-host assignment with destination grants).

The third increment: plan 3.2 (operator state that follows a person across devices), plan 4.4 (coordinate, reconcile and stop with every browser closed), plan 5.1 (webhook destinations configured and tested from Studio), plan 6.2 (a server whose provisioning is checkable, with the runbook). Its unproven claims are named in the deployment guide — a cold boot, a macOS LaunchAgent, a logged-out box and a real authenticating proxy have not been observed here.

The fourth increment: plan 5.2 (a device subscribed to push, with RFC 8291/8292 senders verified against the RFCs' own vectors), and the composition-root wiring the earlier tasks left out — the Settings host document, the shared places and Continue, the cross-host project catalogue and the remembered destination now have production call sites and a `composition_root_test.dart` that drives the real screens.

The fifth increment: plan 5.3 (the exact pending decision, once per occurrence, from a daemon with no Studio attached) and a plan 6.3 follow-up that carries a host's named remote instance through the tunnel, so an alias naming `instance = "staging"` reaches that daemon instead of being refused.

Plan 7 is in: a remote-operator e2e group that boots two real daemons, a real sshd and two independent browser contexts, and passed 13 of 14 checks here (the preview link for a containerised workspace agent skipped — no rootless runtime on this machine). The [acceptance report](acceptance/2026-12-05.md) records what ran, on which platform and revision, and — separately — what has not been observed: a physical phone with closed-device push, a cold boot or pre-login connect, the macOS service modes, a real authenticating proxy, and the browser half of the journey. The CI job is written and has not run. Those claims must not be advertised as proven until someone runs them.

## Product contract

A single operator opens one authenticated Studio address from a laptop or phone. The home daemon owns the fleet directory and coordinated task. Each execution daemon owns its checkouts, provider credentials, live agents, decisions and session history. After initial host provisioning, the browser can initiate, steer, approve, recover and inspect work. A browser disconnect is ordinary. A host failure has an inspectable outcome and preserves the checkout. Users can continue to work from the TUI.

One daemon can serve many projects. Independent daemons on one physical computer also need distinct service identities and state. The plans retain proxy authentication, the local socket's privileged routes and existing single-daemon installs. New owner actions go through named, scoped operations. Worker agents, forwarded previews, MCP clients and public status links receive no general daemon administration capability.

## Delivery order

| Plan | Covers | Depends on | First visible result |
|---|---|---|---|
| [1. Recovery and startup](plans/01-recovery.md) | F01, F02 | Existing bridge | An agent can fail to recover while Studio remains reachable and its files survive. |
| [2. SSH and preview access](plans/02-connectivity.md) | F03, F09, F11 | Existing tunnel helper | A second host serves actual API traffic and previews, and failed enrollment names the remedy. |
| [3. Device handoff and safe sends](plans/03-handoff.md) | F04, F12 | Existing planner and session APIs | A second device can find ongoing work, recover a draft and reconcile a lost send receipt. |
| [4. Identity and coordination across hosts](plans/04-federation.md) | F06, F07, F13 | Plan 2 for integration; deliver the identity contract early to plans 3 and 5 | One task delegates to two independently authorized projects with identical paths. |
| [5. Attention and device notifications](plans/05-notifications.md) | F05, F13 | Stable destinations from 3 and 4; webhook editing can ship first | A locked phone can receive an alert and return to the exact pending decision. |
| [6. Headless setup and project trust](plans/06-headless.md) | F08, F09, F10 | Existing installer and trust engine; plan 2 for remote checks | A provisioned server reports what is ready and Studio can take a new clone through trust. |
| [7. Remote operator acceptance](plans/07-acceptance.md) | F01–F13 | Add fixtures alongside 1–6; run the complete journey after integration | A release has evidence from two hosts, clean browser profiles, restart and a real phone. |

Start recovery and SSH independently. Land plan 4's host identity before making persistent cross-device links or subscriptions. Plan 3 can ship a cold-open fix for existing planner links immediately. Plan 6 can start with the existing trust and installation paths. Plan 7 defines the finish line for the preceding changes. Deliver small verified increments to the default single-host setup throughout.

## What proves each finding is addressed

| Finding | Owning plan/task | Acceptance evidence |
|---|---|---|
| F01 | 1.1 | The modified and untracked files survive failed automatic and manual restoration. |
| F02 | 1.2–1.3 | Studio answers with a full slot pool, and shows queued, paused and interrupted work distinctly. |
| F03 | 2.1 | A real SSH connection returns both fixture payloads and opens only the intended forwards. |
| F04 | 3.1–3.2 | A fresh window opens the planner, retrieves recent work, resolves a draft conflict and respects a previous dismissal. |
| F05 | 5.1–5.3 | An enrolled phone receives an alert while locked and opens the correct pending or already-resolved decision. |
| F06 | 4.1–4.2 | Equal project paths stay distinct, a write reaches its selected host, and a missing host makes a fleet total visibly partial. |
| F07 | 4.3–4.4 | One task dispatches to both owners and reconciles results and stop after disconnection with all clients closed. |
| F08 | 6.1 | A remotely cloned project can be trusted in Studio. A stale fingerprint is refused and Health agrees with the runtime. |
| F09 | 2.1–2.2, 6.2 | The external browser reaches the authenticated Studio, an enrolled peer and a preview on its own origin. |
| F10 | 6.2–6.3 | Cold-boot and credential checks report the actual service context; removing a named instance leaves its sibling usable. |
| F11 | 2.3 | The CLI accepts the handoff generated for its declared context and attaches to the intended agent. |
| F12 | 3.3 | Dropping an HTTP response and retrying results in one admitted turn or an explicitly unresolved receipt. |
| F13 | 4.2, 5.3 | At 390 pixels the operator can select the host, start work and identify the owner before answering. |

## Engineering decisions proposed for review

- Keep execution and authority on the owning host. Make the home daemon responsible for *durable cross-host coordination* and background attention. Display-only fleet aggregation can stay in the client. This extends the client-only merging decision in the [one-daemon design](../one-daemon/design.md).
- Use stable daemon and project IDs for addresses and ownership. SSH aliases, page hostnames and checkout paths remain display or transport data. Preserve existing bookmarks through explicit resolution.
- Keep ordinary device handoff in the operator's own daemon state. Preserving a draft never grants permission to send it. Factory drafts retain their existing version mechanism. Browser storage can cache edits until the daemon acknowledges them.
- Use configurable webhooks and optional standards-based Web Push. The operator's proxy authenticates the page. Subscribe, answer and trust are separate actions. Deliver a generic notification and fetch private content after sign-in.
- Offer server setup around the existing proxy and SSH model. Separate privileged OS installation from tasks that an authenticated browser operator can do. Support a documented per-account deployment first and a named service option for independent instances under one account.

## Shared implementation constraints

Read [architecture](../ARCHITECTURE.md), [Studio design system](../studio-flutter/design-system.md) and [deployment](../DEPLOYMENT.md). Extend Go wire types under `web/bridge/contract`, regenerate Dart with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, and commit fixture changes with each contract change. Keep `web/` standard-library-only, network access in the Flutter client layer, and screens on the kit. Include error, unavailable, stale, loading and empty fixtures where applicable. Each test owns its config, state, processes, endpoints and credentials.

All tasks in the plans are future work. Each task has a failing case, an implementation boundary and a verification step. Commit independently passing tasks. Keep existing routes compatible during mixed-version rollout and advertise new capabilities before showing controls that require them.

## Acceptance scenario

Start a plan on a laptop, direct work to two projects on different hosts, close the laptop, receive a decision on a phone, open the exact thread, answer once, send a follow-up across a network interruption and view its preview. Restart the central daemon with more retained agents than available slots and one failed recovery. From a fresh browser, identify which host owns each checkout, account for every assignment and recover the unpublished file. Record any step that required a terminal after provisioning. [Acceptance protocol](plans/07-acceptance.md)
