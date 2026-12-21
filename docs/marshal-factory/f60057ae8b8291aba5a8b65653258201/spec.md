# Unified usage tracking — UI/UX design

Date: 2026-12-20
Status: Approved (brainstorming), pending user review
Scope: the surfaces that show one provider's plan usage — the TUI status line,
the agents roster, a `/usage` command, and the Studio's floor top bar,
Settings › Usage and Connections. The reading itself is
[`opencode-go-usage-design.md`](opencode-go-usage-design.md) and the
subscription-usage design U1–U3 it extends.

## Context

**What exists.** `config/provider_usage`
(`internal/acp/service/providers.go`, `Host.ProviderUsage`) answers one
provider's plan usage — or every configured provider's — as a
`schema.UsageReading`: a plan, windows (label, used fraction, reset time), and
balances. Codex fills it from its response headers (`usageFromQuota`,
`provider.ResponseUsage`), Ollama Cloud and opencode-go from their endpoints
(`UsagePoller`, one-minute hold per provider). The newest reading by
`ObservedAt` wins.

**What shows it today.** Only the TUI, and only Codex's turn quota:
`st.Quota` (`acpwire.Quota`, copied onto `session.Status` by the service) draws
`⚡ 50% 4h7m plus` in the status line (`internal/app/tui/status.go:421`,
`quotaSegment` at `:660`) and `quota 50% (4h7m) · 30% (5d) plus` in the agents
roster (`internal/app/tui/agents/panel.go:755`). It updates only during a turn,
goes stale while idle, and Ollama Cloud's and opencode-go's readings reach no
surface at all.

**What the Studio has.** Settings › Usage (`app/lib/src/ui/settings/
usage_section.dart`) is Marshal's own spend, tokens and audit — not plan usage.
The floor's top bar is `TelemetryBar` (`app/lib/src/ui/kit/
telemetry_bar.dart`): title, host chips, the daily spend meter. Connections
(`connections_section.dart`) lists repositories and **model providers**. Nothing
in `web/` or `app/lib` reads a plan usage reading, and no bridge route carries
one.

**What blocks the Studio.** The bridge's ACP client declares no Marshal
capability, so `config/provider_usage` refuses it today
(`internal/acp/settings.go:206`, `providerUsageForMarshalClients`).

## §1 Scope & architecture

Four surfaces over the one reading; no new reading shape, no new poller, no
changing of how limits are reasoned about.

| Surface | Shows |
| --- | --- |
| TUI status line (`⚡`) | the active provider's **shortest window**: used %, countdown, plan |
| TUI agents roster | the active provider's **every** window |
| `/usage` (TUI) | the active provider in full, one line per other provider that reports a reading |
| Studio floor top bar | a usage indicator + the `UsageMenu` popover listing each provider's windows in host scope |
| Studio Settings › Usage | a **Plans** group above the spend chart |
| Studio Connections | a meter per window beside each model provider |

**What changes in the data path.**

- *Agent side:* nothing beyond the reading design. `Host.ProviderUsage` already
  merges Codex's response readings (`provider.ResponseUsage`, the process store
  `recordResponseUsage` writes into) with the polled ones, so the unified
  tracker covers Codex **without a poll**.
- *TUI:* it is a Marshal client (`internal/acpclient/rpc/dial.go` declares the
  protocol), so `config/provider_usage` is already served to it. It needs one
  new client method, and the Model holds the newest reading for the active
  provider. `st.Quota` stays on `session.Status` for `turn_metrics` and other
  clients; this TUI no longer draws it.
- *Studio:* `config/provider_usage` is served to the bridge too — the refusal
  and its `marshalOr` wrapper go away (`internal/acp/settings.go:973`). The
  container rule is untouched: the method stays off
  `contract.ContainerViewerMethods` (`web/bridge/contract/viewers.go:50`,
  enforced by `internal/acp/viewers.go:62`), and a host viewer connection still
  fails `srv.MarshalOnly` at initialize. The bridge adds one passthrough route,
  `GET /api/models/usage`, and each forwarded host answers its own through the
  existing `/api/hosts/<name>/…` forwarding.

**Not in this design:** the factory's provider pause and near-limit refusal
(subscription-usage U6), spend and tokens, readers for other providers, and a
per-key breakdown.

## §2 Components & data flow

### 2.1 TUI — one new client method

The TUI is a Marshal client, so the method is already served to it.

- `internal/acpclient/acpclient.go`, `Host` interface:

  ```go
  // ProviderUsage reports the plan usage the configured providers publish: the
  // named one, or every one when provider is empty. A Marshal client's call is
  // served by the session's host; it spends the host's own provider keys.
  //
  // ACP: config/provider_usage (exists). Read on demand, never kept here.
  ProviderUsage(ctx context.Context, provider string) (acpwire.ProviderUsageResult, error)
  ```

- `internal/acpclient/methods.go`: `{Iface: "Host", Name: "ProviderUsage",
  ACP: "config/provider_usage", Exists: true}`.
- `internal/acpclient/rpc/settings.go`: implemented as `ProbeProvider` is
  (`settings.go:135`): `sessionID, err := h.currentID()`, then
  `h.conn.Call(ctx, acpwire.MethodProviderUsage, acpwire.ProviderUsageParams{
  SessionID: sessionID, Provider: provider}, &result)`.

### 2.2 TUI — where the reading lives and when it is asked for

The Model gains `usage *acpwire.ProviderUsage` (the newest answer for the
active provider) and a generation counter, so an answer for a provider the
session has since left cannot overwrite a newer one.

- **Asked for** the active provider (`st.ActiveRoute.Provider`) at startup,
  whenever the active provider changes, and on a one-minute `tea.Tick` that
  re-arms itself.
- **A failed call** keeps the last reading: a provider's broken poll already
  arrives inside `ProviderUsage.Error`, so a call error is only a transport or
  unknown-provider failure and is never a notice.

### 2.3 TUI — the two places that draw it

- `internal/app/tui/status.go`: the `st.Quota` segment (`:421–428`) and
  `quotaSegment` (`:660`) are replaced by `usageSegment(u, now)`. It picks the
  **shortest labelled window** (rank `5 hours` < `week` < `month`; an unknown
  label ranks after the known ones in the provider's order; ties take the
  provider's first) and draws `⚡ 61% 4h7m plus`: the percent from `Used`, the
  countdown from `ResetsAt` and the model's clock (dropped when `ResetsAt` is
  absent or past), the plan when it is non-empty, `limited` appended when the
  window's `Limited` is true. No window → no segment, as today.
- `internal/app/tui/agents/panel.go`: `SetQuota(*acpwire.Quota)` becomes
  `SetUsage(*acpwire.ProviderUsage)` (call site `model.go:1096`), and
  `quotaLine` lists every window: `5 hours 61% (4h7m) · week 74% (3d 4h) ·
  month 61%`, plan appended.

### 2.4 TUI — `/usage`

- `internal/commands/commands.go`: `{Name: "usage", Description: "Show plan
  usage for the active provider, and the other providers that report it",
  Group: groupSettings, TUIOnly: true}`.
- `internal/app/tui/commands_dispatch.go`: `tuiCommandEffects["usage"]`
  enqueues one `m.host.ProviderUsage(ctx, "")` call on the model's call queue
  and notes the answer: the active provider's entry in full — plan, a row per
  window with percent, reset and `limited`, a row per balance, the reading's
  age and source, its error sentence when there is one — then one line per
  other provider that has an entry. A configured provider with no reading is
  left out.

### 2.5 Studio — the bridge route and the refusal it needs dropped

- `internal/acp/settings.go:973`: `config/provider_usage` is registered like
  `settings.ModelsList`; `providerUsageForMarshalClients` and its `marshalOr`
  wrapper go away. `acpwire.MethodProviderUsage`'s comment (`usage.go:7`) is
  rewritten to say why the bridge is allowed and why a containerized viewer is
  not.
- `web/bridge/models.go`: `s.mux.HandleFunc("GET /api/models/usage",
  s.modelsUsage)`; the handler is a `controlCall` passthrough to
  `config/provider_usage` with no params, answered with `writeRaw`. The bridge
  keeps no cache: the agent's one-minute hold per provider is the rate limit.
- `web/bridge/contract`: `ProviderUsageAnswer`, `ProviderUsage`, `UsageWindow`
  (with `Limited *bool`), `UsageBalance`, mirroring `acpwire`; the generator
  regenerates `app/lib/src/client/contract.g.dart`.

### 2.6 Studio — model and the three surfaces

- `app/lib/src/client/bridge_client.dart`: `planUsage()` → `GET /api/models/
  usage`.
- `app/lib/src/model/provider_usage_model.dart` (new): holds the answer for the
  shell's host scope (all hosts, or the selected host). It reads on host-scope
  change and on a one-minute `Timer.periodic` following the seam
  `hosts_model.dart:701` already uses (`(every, tick)` injected, so a test moves
  the clock), reads again when the popover opens, and marks a reading older
  than ten minutes stale.
- **The floor top bar** (`TelemetryBar`, `kit/telemetry_bar.dart`): gains a
  usage indicator beside `_SpendIndicator` — an indicator is a `Meter` inside the
  bar, as the spend one is. Its figure is the fullest window across the hosts
  in scope (`⚡ 61%`), a `Meter.fault` when that window is limited or at 90%
  or more, and it is absent when no provider has a reading. Tapping it opens
  the new kit piece `UsageMenu` (`kit/usage_menu.dart`), a popover that draws
  the reading rows inline — provider, each window with percent and reset, each
  balance, the reading's age, and the error sentence — plus a `StateMessage`
  for loading, empty and stale. Per design-system §10 the piece lands in the
  document, the kit, the gallery and the goldens together.
- **Settings › Usage**: a *Plans* group above the spend chart —
  `UsageRowKind.plan` in `usage_model.dart`, one row per provider and host,
  the fullest window in the value column, the error sentence in the detail.
- **Connections**: `Connection` (`connections_model.dart:152`) gains windows
  and balances, so a provider's row value and detail draw one `Meter` per
  window (`Meter.fault` when limited) with its reset time and age.
- **Fixtures and goldens**: `app/test/support/screens.dart` gains plan-usage
  fixtures for the floor and `settings · usage` covering loading, empty, stale,
  error and unavailable.

### 2.7 The flow

```
 response headers ────┐
 GET /api/balance ────┼─> reading (Codex response · Ollama, opencode-go poll)
 GET …/usage ─────────┘          │  UsagePoller: one-minute hold per provider
                                  ▼
                      Host.ProviderUsage — newest by ObservedAt
                                  │  config/provider_usage
         ┌────────────────────────┼────────────────────────┐
         ▼                        ▼                        ▼
 TUI acpclient.Host      bridge GET /api/models/usage   factory (U6, later)
         │                        │
 status line + roster      Shell model → TelemetryBar chip + popover,
 /usage command            Settings › Usage Plans, Connections meters
```

## §3 Error handling and failure states

1. **A failed client call** — transport gone, session ended, an unknown
   provider name. The TUI keeps the last reading and draws no notice; `/usage`
   notes the call's sentence, because it answers a typed command. The Studio
   keeps its `_readReport` shape (`shell.dart:1598`): a failed read leaves the
   last answer in place and never clears the chip.
2. **A provider's poll failure** (`ProviderUsage.Error`, alone or beside a
   reading) is never drawn in the status line or roster: a provider with no
   reading has no segment. It is drawn in the `/usage` block, the Studio
   popover's row and the Connections row detail — a key answering `403` is the
   fact a person needs when a meter is missing.
3. **A stale reading** (older than ten minutes, from `ObservedAt`) is shown,
   never hidden.
4. **The bottom line**: `⚡ 61% 4h7m plus`; a limited window appends the word
   (`⚡ 94% limited 4h7m`); a stale reading swaps the countdown for the age
   (`⚡ 61% 12m ago`).
5. **The Studio**: the chip is absent with no reading and `Meter.fault` when
   its window is limited or at 90% or more; the popover row names the age and
   the error sentence; the Plans group carries the fullest window and the error
   in its detail.
6. **A new kit piece** — `UsageMenu` (`kit/usage_menu.dart`): per
   design-system §10 it lands in `docs/studio-flutter/design-system.md`, the
   kit, the gallery and the goldens together.

## §4 Testing

**TUI (Go).**

- `internal/app/tui/status_test.go`: the five quota tests become usage tests —
  the shortest labelled window wins, unknown labels keep the provider's order,
  `⚡ 61% 4h7m plus` renders, `limited` appends the word, a stale reading
  swaps the countdown for the age, no window → no segment.
- `internal/app/tui/agents/panel_test.go`: the roster's quota tests become usage
  tests — every window drawn, plan appended, a nil reading clears the line.
- `internal/app/tui/usage_test.go` (new): a tick asks for the active provider,
  a provider change asks again, a failed call keeps the last reading, a stale
  generation's answer is dropped.

**acpclient.** `internal/acpclient/methods_test.go` gains the `ProviderUsage`
row; `internal/acpclient/rpc/settings_test.go` pins its params (`sessionId` and
`provider`, empty for all).

**ACP.** `internal/acp/provider_usage_test.go`:
`TestProviderUsageWithoutTheCapabilityIsRefused` is replaced by a pin that a
containerized viewer's socket still refuses the method
(`contract.ContainerViewerMethods`) and a host viewer connection still refuses
it at initialize (`srv.MarshalOnly`).

**Bridge.** `web/bridge/models_test.go`'s route table gains `GET
/api/models/usage` → `config/provider_usage` with a case that the answer
passes through unchanged. `docs/studio-flutter/route-parity.md` gains the row
(`GET /api/models/usage` → `planUsage`), which
`app/test/route_parity_test.dart` fails on when missing either way. After the
contract types, `go test ./web/bridge/contract/dartgen -run
TestDartContractIsCurrent -update` regenerates `contract.g.dart`.

**Flutter** (`cd app && flutter test`): `design_rules_test.dart`,
`tooltips_test.dart`, `overflow_test.dart`, `contrast_test.dart`,
`fonts_test.dart` and `boundary_test.dart` cover the indicator, the `UsageMenu`
popover, the Plans rows and the Connections meters; `states_test.dart` covers
the floor's indicator and the Plans group through
`app/test/support/screens.dart` fixtures for loading, empty, stale, error and
unavailable; `app/test/kit/usage_menu_test.dart` covers the new piece;
`app/test/kit/telemetry_bar_test.dart` gains the usage indicator's cases;
`app/test/kit/meter_test.dart` gains the fault case; and `gallery_test.dart`'s
golden is regenerated on Linux
(`flutter test --update-goldens test/gallery_test.dart`).

**Verification run.** `scripts/test.sh quick`, `gofmt -l .`, and
`cd app && flutter test`.

## §5 Anything else the design needs

### 5.1 Order of work

1. **Go: the reading and its seam** — the reader design (reader table,
   opencode-go reader, `limited` on the window through `acpwire`) plus
   `config/provider_usage` served to the bridge and the
   `acpclient.Host.ProviderUsage` method with its rpc implementation.
2. **TUI: status line, roster, `/usage`** — the Model's reading, the tick and
   provider-change ask, `usageSegment`, `SetUsage`, and the `TUIOnly` command
   with its effect.
3. **Studio: route, model, three surfaces, one kit piece** — bridge `GET
   /api/models/usage`, contract, Dart regen, route-parity row; `bridge_client
   .dart`; `provider_usage_model.dart`; the chip and the new popover; the Plans
   group; the Connections meters; fixtures, gallery, goldens.

### 5.2 Decisions recorded

- The chip's figure is the fullest window across the hosts in scope, and it is a
  `Meter.fault` when that window is limited or at 90% or more.
- The status line's window rank is `5 hours` < `week` < `month`; an unknown
  label ranks after the known ones in the provider's order.
- Staleness is ten minutes from `ObservedAt` (subscription-usage U5's number).
- `now` is the model's clock, so countdowns and ages are testable without
  sleeping.
- `/usage` takes no arguments; the active provider in full plus one line each is
  the whole command.

### 5.3 Docs kept current with the work

- `docs/studio-flutter/design-system.md` §5: the kit table gains the popover
  piece.
- `docs/studio-flutter/route-parity.md`: the `GET /api/models/usage` row.
- `docs/marshal-factory/e2f89ea59eeb49c1c8f560a95bc2be54/spec.md`: this design
  supersedes its U4 and U5 (its plans 2 and 3 were never built) — the bridge
  route, the top bar chip and popover, the Settings Plans group and the
  Connections meters, with the Overview warning dropped. That spec gets a line
  pointing here so the two do not disagree.

## Decisions & trade-offs

1. **One reading for both subscription providers and Codex.** Codex's window
   arrives on its own responses, so no poll is added for it and the poller keeps
   one idea. The cost is that a reading is only as fresh as the last turn for a
   provider that reports no status endpoint.
2. **The shortest window in the status line**, not the fullest. A fixed rule
   keeps the number meaning one thing week to week; the cost is a quiet 5% next
   to a week at 95%.
3. **Serving `config/provider_usage` to the bridge.** One method for every
   owner surface, and the daemon's bridge is the same trust circle as the TUI.
   The cost is a wider audience for a call that spends the owner's keys; the
   container rule carries that decision and stays where it is.
4. **A new kit popover over `Menu` + `Sheet`.** Informational rows drawn
   inline on the chip, as asked; the cost is a kit piece plus its document,
   gallery entry and golden.
5. **The roster and status line both off `st.Quota`.** One source makes
   opencode-go appear in both places with no extra work; the cost is that a
   client that shows `st.Quota` (another ACP client) keeps the older number.
6. **The Overview warning dropped.** The top bar chip already carries the
   near-limit signal on the screen a person watches.

## Assumptions

- A reading's age is `ObservedAt` in UTC, and the model's clock is the same one
  the status line already uses.
- A provider this process has never seen a reading for is left out of every
  surface, never shown as an empty meter.
- The Studio's host scope (all hosts, or the selected host) decides which hosts
  the chip, popover and Plans group cover, and the Connections meters follow
  the same scope.
- An opencode-go key with no Go subscription shows its `403` sentence in
  `/usage`, the popover and Connections, and nowhere in the status line.
- The TUI keeps `st.Quota` on `session.Status`, so no client that reads it
  changes behaviour.
- The factory reads `config/provider_usage` directly, so nothing here changes
  its pause or its near-limit refusal.

## Non-goals

- The Overview near-limit warning (subscription-usage U5's third surface).
- The factory's provider pause and near-limit refusal (U6).
- `/usage` arguments (`all`, a provider name).
- Spend, tokens and the `/api/usage` history.
- Timers, bells or desktop notifications when a limit is reached.
- Readers for other providers, per-key breakdowns, or a Studio setting for any
  threshold.
- Any change to `turn_metrics`, or to `st.Quota`'s place on `session.Status`.

## Acceptance (by hand)

1. TUI, opencode-go configured: the bottom line shows `⚡ N% <countdown>` from
   its rolling window; `/usage` prints it in full and other configured
   providers in one line each; the roster lists every window; a provider with no
   reader shows no `⚡`.
2. TUI, after five minutes idle: the bottom line refreshes without a turn; a
   reading older than ten minutes shows `⚡ N% <age> ago`.
3. Studio: the floor top bar shows the chip; opening it lists every provider's
   windows, reset times, ages and errors; Settings › Usage has the Plans group
   above the spend chart; Connections shows a meter per window beside each
   provider.
4. `scripts/test.sh quick`, `gofmt -l .`, and `cd app && flutter test` pass.

## Open questions

None.
