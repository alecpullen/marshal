# Unified usage tracking — Studio plan

Spec: [`../usage-ui-design.md`](../usage-ui-design.md) §1, §2.5–§2.7, §3.5–§3.6 and
§4 (the Studio half). The reading and the seam are
[`2026-12-20-opencode-go-usage-plan.md`](2026-12-20-opencode-go-usage-plan.md)
— its Task 4 serves `config/provider_usage` to the bridge, which Task 1 below
depends on. The TUI's surfaces are
[`2026-12-20-usage-tui-plan.md`](2026-12-20-usage-tui-plan.md).

Authored against: `main` at the working tree of 2026-12-20 (cgo, Go toolchain,
Flutter 3.50 in `app/`).

## Goal

With this plan's tasks committed, the Studio shows connected providers' plan
usage in three places: a usage indicator and its `UsageMenu` popover in the
floor's top bar, a *Plans* group in Settings › Usage, and a meter per window
beside each model provider in Connections. The data comes from the session's host
through the new bridge route `GET /api/models/usage`; the bridge keeps no cache.

## Non-goals

- Any change to the reading, the readers or the poller (plan 1).
- The Overview near-limit warning, the factory's pause and refusal, per-key
  breakdowns, and a configurable threshold (design Non-goals).
- Any edit to the daemon's other routes or to the tray.

## Assumptions

- `config/provider_usage` is served to the bridge's ACP client (plan 1, Task 4).
- `GET /api/hosts/{name}/…` forwarding already carries any `/api/` route to a
  forwarded host, so `/api/models/usage` needs no forwarding work of its own.
- `_objectOf` and `_put` are `BridgeClient`'s existing helpers
  (`app/lib/src/client/bridge_client.dart:923–928`), and `contract.g.dart` is
  generated from the contract package by
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
- `Meter` and `Meter.fault` exist (`app/lib/src/ui/kit/meter.dart:9–24`), as do
  `StateMessage` (`kit/state_message.dart`), `Menu` (`kit/menu.dart`) and
  `Sheet` (`kit/sheet.dart`).
- `TelemetryBar`'s constructor is
  `TelemetryBar({title, subtitle, hosts, spendLabel, spendFraction,
  spendTooltip, filter, primaryAction, runningCount})`
  (`app/lib/src/ui/kit/telemetry_bar.dart:32–43`).
- A screen's fixture states are registered in `app/test/support/screens.dart`'s
  `screens` list (`:2036`) and a screen's cases in a `ScreenCase`
  (`:215`).
- Design-system §5 is the kit table (`docs/studio-flutter/design-system.md:186`)
  and §10 is changing the system (`:500`); a new kit piece lands in the
  document, the kit, the gallery and the goldens together.

## Contracts

```go
// web/bridge/contract/providerusage.go — new file, Task 1. The JSON tags
// mirror acpwire's exactly, because the route passes the agent's answer
// through unwritten.

// ProviderUsageAnswer is GET /api/models/usage's answer: one entry per
// configured provider that reports plan usage.
type ProviderUsageAnswer struct {
	Providers []ProviderUsage `json:"providers"`
}

// ProviderUsage is one provider's plan usage: its plan, the windows it
// reported, its balances, the age and source of the reading, and the sentence
// its last poll failed with.
type ProviderUsage struct {
	Provider   string         `json:"provider"`
	Plan       string         `json:"plan,omitempty"`
	Windows    []UsageWindow  `json:"windows,omitempty"`
	Balances   []UsageBalance `json:"balances,omitempty"`
	ObservedAt string         `json:"observedAt,omitempty"`
	Source     string         `json:"source,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// UsageWindow is one limit's consumption in a plan usage reading. Limited is
// present only when the provider reported a status: true is its rate-limited.
type UsageWindow struct {
	Label   string  `json:"label"`
	Used    float64 `json:"used"`
	ResetAt string  `json:"resetsAt,omitempty"`
	Limited *bool   `json:"limited,omitempty"`
}

// UsageBalance is one balance in a plan usage reading. Allowance is a pointer
// because "out of nothing" and "out of an amount we do not know" differ.
type UsageBalance struct {
	Label     string   `json:"label"`
	Remaining float64  `json:"remaining"`
	Allowance *float64 `json:"allowance,omitempty"`
	Currency  string   `json:"currency,omitempty"`
}
```

```dart
// app/lib/src/client/bridge_client.dart — Task 2

/// GET /api/models/usage: the plan usage the hosts in scope report. The
/// session's host answers it; the bridge keeps no cache.
Future<ProviderUsageAnswer> planUsage() =>
    _objectOf('/api/models/usage', ProviderUsageAnswer.fromJson);

// app/lib/src/model/provider_usage_model.dart — Task 3

/// The fullest window across the hosts in scope, and whether it is a fault.
class PlanUsageFigure {
  const PlanUsageFigure({required this.fraction, required this.fault});
  final double fraction;
  final bool fault;
}

class ProviderUsageModel extends ChangeNotifier {
  ProviderUsageModel({required BridgeClient client, required String hostScope,
      Duration every = const Duration(minutes: 1)});

  ProviderUsageAnswer? get answer;      // the last good answer
  String? get error;                   // the last read's failure sentence
  bool get loaded;                     // an answer has arrived at least once
  bool get stale;                      // the reading is older than ten minutes
  PlanUsageFigure? get fullest;         // null when no provider reports one

  Future<void> read();                  // reads again now
  void setHostScope(String scope);      // re-reads on scope change
}

// app/lib/src/ui/kit/usage_menu.dart — Task 4, the new kit piece

class UsageMenu extends StatelessWidget {
  const UsageMenu({
    super.key,
    required this.rows,
    this.loading = false,
    this.error,
    this.onRetry,
  });
  final List<UsageMenuRow> rows;  // one per provider: name, windows, age, error
}
```

## Task 1: the bridge route and the contract types

**Goal.** `GET /api/models/usage` answers the session's host
`config/provider_usage` answer unwritten, the contract carries the answer's types
for the Studio, and the generated Dart module is current.
**Parallel-safe with: nothing.**

**Files.**
- new `web/bridge/contract/providerusage.go`
- `web/bridge/models.go`
- `web/bridge/models_test.go`
- `app/lib/src/client/contract.g.dart` (generated)

**Steps (exact edits).**

1. Create `web/bridge/contract/providerusage.go` with exactly the four types in
   Contracts, as the file's whole content after:

   ```go
   package contract

   // The plan-usage route (web/bridge/models.go): what each configured model
   // provider reports of its subscription's limits. The types mirror
   // acpwire's, because the route passes the agent's answer through
   // unwritten.
   ```

2. `web/bridge/models.go` — in `modelsRoutes` (`:94–101`), after the
   `PUT /api/models/overrides` line, add:

   ```go
   	s.mux.HandleFunc("GET /api/models/usage", s.modelsUsage)
   ```

3. `web/bridge/models.go` — after `modelsProbe` (`:77`), add:

   ```go
   // modelsUsage answers the plan usage each configured model provider
   // reports, straight from the session's host. The bridge keeps no cache: the
   // agent's one-minute hold per provider is the rate limit.
   func (s *Server) modelsUsage(w http.ResponseWriter, r *http.Request) {
   	raw, err := s.fleet.controlCall(r.Context(), "config/provider_usage", nil, false)
   	if err != nil {
   		writeErr(w, err)
   		return
   	}
   	writeRaw(w, raw)
   }
   ```

   This is the shape `modelsProbe` (`:77–92`) already has, with `nil` params
   (`controlCall(…, "config/get", nil, false)` at `:17` shows nil params is what
   the helper takes).

4. `web/bridge/models_test.go` — append:

   ```go
   // TestModelsUsageProxiesToConfigProviderUsage pins the route: no params go
   // with the call, and the answer's body arrives unchanged.
   func TestModelsUsageProxiesToConfigProviderUsage(t *testing.T) {
   	s, _, agent := libraryServer(t)
   	agent.results["config/provider_usage"] = map[string]any{
   		"providers": []map[string]any{{
   			"provider":   "opencode-go",
   			"windows":    []map[string]any{{"label": "5 hours", "used": 0.61}},
   			"observedAt": "2026-12-20T10:00:00Z",
   		}},
   	}

   	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
   	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"provider":"opencode-go"`) {
   		t.Fatalf("usage: %d %s", rec.Code, rec.Body.String())
   	}
   	if got := agent.calls("config/provider_usage"); len(got) != 1 {
   		t.Fatalf("config/provider_usage sent %d times, want once", len(got))
   	} else if strings.Contains(got[0], "sessionId") {
   		t.Errorf("params = %s, want none", got[0])
   	}
   }
   ```

5. Regenerate the Dart contract module:

   ```bash
   go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
   ```

   The generator writes `app/lib/src/client/contract.g.dart` with
   `ProviderUsageAnswer`, `ProviderUsage`, `UsageWindow` and `UsageBalance`.

**Verify.**

```bash
go test ./web/bridge/ -run 'TestModels' -count=1
go test ./web/bridge/contract/... -count=1
```

Expected: `ok` for both; `TestModelsUsageProxiesToConfigProviderUsage` passes;
`TestDartContractIsCurrent` passes after step 5 (it fails before it);
`TestWebIsStdlibOnly` still passes — the contract package imports nothing.

## Task 2: the client method and the parity row

**Goal.** `BridgeClient.planUsage()` calls `GET /api/models/usage`, and the
route-parity table's row for it exists, so `route_parity_test.dart` sees a row
and a caller. **Parallel-safe with: nothing** (Task 1 put the route in place;
the parity test fails until this task's row lands).

**Files.**
- `app/lib/src/client/bridge_client.dart`
- `docs/studio-flutter/route-parity.md`

**Steps.**

1. `app/lib/src/client/bridge_client.dart` — beside `models()` (`:923–924`), add:

   ```dart
     /// GET /api/models/usage: the plan usage the hosts in scope report.
     Future<ProviderUsageAnswer> planUsage() =>
         _objectOf('/api/models/usage', ProviderUsageAnswer.fromJson);
   ```

   `ProviderUsageAnswer` is in the generated `contract.g.dart`, which this file
   already imports.

2. `docs/studio-flutter/route-parity.md` — add one row to the table, in the
   `GET /api/models…` group, after the `GET /api/models` row:

   ```markdown
   | GET | `/api/models/usage` | planUsage |  |
   ```

**Verify.**

```bash
cd app && flutter analyze lib/src/client/bridge_client.dart
cd app && flutter test test/route_parity_test.dart
```

Expected: `flutter analyze` reports no issues; `route_parity_test.dart` passes
with the new row and caller.

## Task 3: the shell's plan-usage model

**Goal.** `ProviderUsageModel` reads `GET /api/models/usage` for the shell's
host scope on construction, on a one-minute timer, on scope change and when asked
again, keeps the last good answer when a read fails, and says when its reading is
stale. **Parallel-safe with: nothing** (Task 5 wires it into the shell).

**Files.**
- new `app/lib/src/model/provider_usage_model.dart`
- new `app/test/model/provider_usage_model_test.dart`

**Steps.**

1. Create `app/lib/src/model/provider_usage_model.dart`. Follow the shape
   `HostsModel` uses for an injected timer
   (`app/lib/src/model/hosts_model.dart:233–234` for the two constructor
   parameters, `:695–707` for `(every, tick) => Timer.periodic(...)`), and keep
   the model lane's boundary (`dart:io` in no `model/` file, Flutter's
   `foundation.dart` only). The file declares, in this order:

   - `const planUsageRefreshEvery = Duration(minutes: 1)` — the timer's period.
   - `const planUsageStaleAfter = Duration(minutes: 10)` — the age at which a
     reading is stale (design §3.3, §5.2), measured from the answer's newest
     `observedAt`, parsed with `DateTime.parse(...).toUtc()`.
   - `class PlanUsageFigure { const PlanUsageFigure({required this.fraction,
     required this.fault}); final double fraction; final bool fault; }`.
   - `class HostPlanUsage { const HostPlanUsage({required this.host, required
     this.answer, this.error}); final String host; final ProviderUsageAnswer?
     answer; final String? error; }` — one host's answer or its failure
     sentence.
   - `class ProviderUsageModel extends ChangeNotifier`, constructed
     `ProviderUsageModel({required BridgeClient client, required String
     hostScope, Duration every = planUsageRefreshEvery, Timer Function(Duration,
     void Function())? timer})`. Public surface:
     - `List<HostPlanUsage> get hosts` — every host in scope, in host order.
     - `bool get loaded` — an answer has arrived at least once.
     - `String? get error` — the last read's failure sentence when no host
       answered.
     - `bool get stale` — true when every answer is older than
       `planUsageStaleAfter`.
     - `PlanUsageFigure? get fullest` — the fullest window across the hosts in
       scope: the window with the largest `used`; `fraction` is that `used`,
       and `fault` is true when the window's `limited` is true or its `used` is
       0.90 or more. Null when no host carries a window.
     - `Future<void> read()` — reads every host in scope; a host's failure
       leaves its last answer in place and sets its `error`; never throws.
     - `void setHostScope(String scope)` — sets the scope and reads again when
       it changed.
     - `void dispose()` — cancels the timer.

2. Create `app/test/model/provider_usage_model_test.dart` with four tests, each
   over a fake `BridgeClient`:

   - `a read on construction fills the answer` — after construction and one
     settle, `loaded` is true and `hosts` holds one host's windows.
   - `the fullest window is the largest across hosts, and a limited one is a
     fault` — two hosts, one with a 0.95 `week` window: `fullest`'s fraction
     is 0.95 and `fault` is true; a 0.94 window with `limited: true` is also
     `fault`; a 0.61 window is not.
   - `a failed read keeps the last answer` — a second read throwing leaves
     `answer` and `fullest` unchanged, with `error` set.
   - `a reading older than ten minutes is stale, and a timer tick reads again`
     — with the injected timer, one tick reads a second time, and an
     `observedAt` twenty minutes before now sets `stale`.

**Verify.**

```bash
cd app && flutter test test/model/provider_usage_model_test.dart
cd app && flutter analyze lib/src/model/provider_usage_model.dart
```

Expected: both pass; `flutter analyze` reports no issues.

## Task 4: the `UsageMenu` kit piece

**Goal.** The kit has a popover that draws plan-usage reading rows inline —
provider, each window with its percent and reset, each balance, the reading's
age, and its error sentence — with loading, empty, stale and error states.
**Parallel-safe with: nothing** (design-system §10: the document, the kit, the
gallery and the goldens land together).

**Files.**
- new `app/lib/src/ui/kit/usage_menu.dart`
- `app/lib/src/ui/kit/kit.dart` (one export line)
- `docs/studio-flutter/design-system.md` (§5's kit table)
- `app/lib/src/ui/gallery/gallery.dart` (one gallery entry)
- new `app/test/kit/usage_menu_test.dart`
- gallery goldens, regenerated on Linux

**Steps.**

1. Read `docs/studio-flutter/design-system.md` §10 (`:500`) and the kit pieces
   beside it — `app/lib/src/ui/kit/menu.dart`, `sheet.dart`, `state_message.dart`
   — before writing. `usage_menu.dart` imports `tokens.dart` and the kit only,
   never Material or Cupertino, and takes every colour, text role, spacing and
   radius from `tokens.dart`.

2. Create `app/lib/src/ui/kit/usage_menu.dart` declaring:

   - `class UsageMenuWindow { const UsageMenuWindow({required this.label,
     required this.fraction, this.resetAt, this.limited = false}); }`.
   - `class UsageMenuRow { const UsageMenuRow({required this.provider,
     required this.windows, this.balances = const [], this.age, this.plan,
     this.error}); }` — plus `class UsageMenuBalance { label, remaining,
     currency }`.
   - `class UsageMenu extends StatelessWidget` with
     `const UsageMenu({super.key, required this.rows, this.loading = false,
     this.error, this.stale = false})`: a framed popover that draws one block
     per row — the provider's name, a `Meter` per window (`Meter.fault` when the
     window is `limited` or at 0.90 or more), a line per balance, the age and
     the error sentence — and, for `loading`, an empty `rows` list, `error` or
     `stale`, a `StateMessage` in place of the rows.

3. `app/lib/src/ui/kit/kit.dart` — add `export 'usage_menu.dart';` in the
   file's alphabetical export list.

4. `docs/studio-flutter/design-system.md` — add the piece's row to §5's kit
   table (`:186`), one line naming `UsageMenu` and what it is for, in the
   table's existing order.

5. `app/lib/src/ui/gallery/gallery.dart` — add one entry beside the
   `TelemetryBar` entry (`:1409`), with two `UsageMenu` cases: one with two
   providers' windows and one limited window, and one showing the loading state.

6. Create `app/test/kit/usage_menu_test.dart`: one test per state — rows
   drawn, loading, empty, error, and the limited window drawn in `tokens`' fault
   colour.

7. Regenerate the gallery goldens on Linux:

   ```bash
   cd app && flutter test --update-goldens test/gallery_test.dart
   ```

**Verify.**

```bash
cd app && flutter test test/kit/usage_menu_test.dart test/gallery_test.dart
cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/contrast_test.dart
```

Expected: all pass; the golden test compares against the goldens step 7 wrote.

## Task 5: the floor top bar's usage indicator

**Goal.** `TelemetryBar` draws a usage indicator beside its spend meter, its
figure the fullest window across the hosts in scope and a fault meter at a
limited or 90%+ window, and tapping it opens `UsageMenu`. The floor screen
builds the model and passes it in. **Parallel-safe with: nothing.**

**Files.**
- `app/lib/src/ui/kit/telemetry_bar.dart`
- `app/lib/src/ui/floor/floor_screen.dart`
- `app/test/kit/telemetry_bar_test.dart`
- `app/test/support/screens.dart`

**Steps.**

1. `app/lib/src/ui/kit/telemetry_bar.dart` — in `TelemetryBar`'s constructor
   (`:32–43`), add `this.usage`, a `PlanUsageFigure?`-shaped value — declare
   the kit's own `class TelemetryUsage { const TelemetryUsage({required
   this.fraction, this.fault = false, required this.onTap}); }` in this file so
   the kit never imports `model/`, and add `final TelemetryUsage? usage;`. In
   the build, beside `_SpendIndicator` (`:130`, `:192`), draw a `Meter` for
   `usage.fraction` whose label is a `⚡` percentage (`Meter.fault` when
   `usage.fault`), wrapped in `Press` with `usage.onTap`, and absent when
   `usage` is null.

2. `app/lib/src/ui/floor/floor_screen.dart` — at the `TelemetryBar(` call
   (`:805`), pass the usage value: the floor's model builds
   `ProviderUsageModel` with the shell's `BridgeClient` and host scope,
   disposes it with the screen, and maps `fullest` to `TelemetryUsage` with an
   `onTap` that opens the `UsageMenu` popover over the bar, its `rows` from
   `model.hosts` and its `loading`/`error`/`stale` from the model.

3. `app/test/kit/telemetry_bar_test.dart` — add two tests: with a usage value
   the indicator draws the percentage, and a fault usage draws it in the fault
   colour; with no usage value no `⚡` appears.

4. `app/test/support/screens.dart` — add the floor's usage fixture cases to
   the floor's `ScreenCase` (`:215`, registered in `screens` at `:2036`):
   loading, empty, stale, error and unavailable, each with its
   `ProviderUsageModel` fixture so `states_test.dart` covers the indicator and
   the popover.

**Verify.**

```bash
cd app && flutter test test/kit/telemetry_bar_test.dart test/states_test.dart
cd app && flutter test test/design_rules_test.dart test/tooltips_test.dart test/overflow_test.dart
```

Expected: all pass.

## Task 6: Settings › Usage's Plans group

**Goal.** Settings › Usage draws a *Plans* group above the spend chart: one row
per provider and host, the fullest window in the value column and the provider's
error sentence in the detail. **Parallel-safe with: Task 7** (this task touches
`usage_model.dart`, `usage_section.dart` and their tests; Task 7 touches
`connections_model.dart`, `connections_section.dart` and theirs).

**Files.**
- `app/lib/src/model/usage_model.dart`
- `app/lib/src/ui/settings/usage_section.dart`
- `app/test/model/usage_model_test.dart`
- `app/test/support/screens.dart` (Settings › Usage fixtures)

**Steps.**

1. `app/lib/src/model/usage_model.dart` — add `plan` to `UsageRowKind` (`:9`):
   the enum's value `plan`, documented as one provider's plan usage on one host,
   after `audit`.

2. `app/lib/src/model/usage_model.dart` — add the row a plan reading becomes:
   `UsageRowKind.plan` with the key `"<host>/<provider>"`, the label the
   provider's name, and the value the fullest window's percentage; the row's
   detail holds that window's reset and the reading's age, and the provider's
   `error` when there is one. This is a judgment edit: read the file and follow
   how the existing `UsageRowKind.audit` rows are built (their key, label, value
   and detail fields) before adding the case.

3. `app/lib/src/ui/settings/usage_section.dart` — in `UsageSection` (`:12`),
   above the spend chart, draw the *Plans* group from the plan rows, with a
   `StateMessage` when no provider reports a plan (loading, empty and error),
   following the groups the section already draws. In `_UsageDetail`'s switch
   (`:87`), add `case UsageRowKind.plan:` drawing the detail step 2 produced.

4. `app/test/model/usage_model_test.dart` — add tests: a plan reading becomes
   one row per provider with the fullest window as its value, and a provider
   whose poll failed keeps its row with the error sentence in the detail.

5. `app/test/support/screens.dart` — add the Settings › Usage fixtures' plan
   rows in the section's existing `ScreenCase` (`:215`, registered at `:2036`),
   covering loading, empty, stale, error and unavailable.

**Verify.**

```bash
cd app && flutter test test/model/usage_model_test.dart test/states_test.dart
cd app && flutter analyze lib/src/ui/settings/usage_section.dart
```

Expected: all pass; `flutter analyze` reports no issues.

## Task 7: the Connections providers' meters

**Goal.** Each model provider's row in Connections draws one `Meter` per window,
`Meter.fault` when the window is limited or at 90% or more, with its reset time
and the reading's age in the row's detail. **Parallel-safe with: Task 6**
(disjoint files).

**Files.**
- `app/lib/src/model/connections_model.dart`
- `app/lib/src/ui/settings/connections_section.dart`
- `app/test/model/connections_model_test.dart`
- `app/test/support/screens.dart` (Connections fixtures)

**Steps.**

1. `app/lib/src/model/connections_model.dart` — extend `Connection`
   (`:152–160`, its constructor and `facts` list) with the plan reading it
   belongs to: `final List<UsageWindow> windows` and
   `final List<UsageBalance> balances`, both defaulting to the empty list, and
   the host's answer threaded in where the model providers' connections are
   built. The types are the generated contract's, so this file gains no new type
   of its own.

2. `app/lib/src/ui/settings/connections_section.dart` — in
   `_ProviderDetail` (`:305–315`), draw one `Meter` per window of the
   connection — its label the window's label, its value the percentage, its
   fraction `used`, `Meter.fault` when `limited` is true or `used` is 0.90 or
   more — and, in the row's detail, each window's reset time and the reading's
   age, plus the provider's error sentence when there is one.

3. `app/test/model/connections_model_test.dart` — add two tests: a provider
   with two windows fills its connection's `windows`, and a provider with no
   reading leaves an empty list rather than removing the connection.

4. `app/test/support/screens.dart` — add the Connections fixtures' plan
   readings in that section's existing `ScreenCase`, covering loading, empty,
   stale, error and unavailable.

**Verify.**

```bash
cd app && flutter test test/model/connections_model_test.dart test/states_test.dart
cd app && flutter analyze lib/src/ui/settings/connections_section.dart
```

Expected: all pass; `flutter analyze` reports no issues.

## Final verification

```bash
gofmt -l .
go vet ./...
CGO_ENABLED=1 go test ./web/bridge/... -count=1
scripts/test.sh quick
cd app && flutter analyze
cd app && flutter test
```

Expected: `gofmt -l .` prints nothing; `go vet ./...` is silent; the bridge
package passes; `scripts/test.sh quick` passes; `flutter analyze` reports no
issues; `flutter test` passes — `design_rules_test.dart`,
`tooltips_test.dart`, `states_test.dart`, `overflow_test.dart`,
`contrast_test.dart`, `fonts_test.dart`, `boundary_test.dart`,
`route_parity_test.dart`, `gallery_test.dart` and
`test/kit/usage_menu_test.dart` among them.

Manual check (design Acceptance 3): with opencode-go and Ollama Cloud
configured, the floor top bar shows the `⚡` indicator; opening it lists every
provider's windows, reset times, ages and errors; Settings › Usage shows the
*Plans* group above the spend chart; Connections shows a meter per window beside
each model provider.

The three plans are then complete. Run them in the order the design gives
(plan 1 → the TUI plan → this one) and `scripts/test.sh quick` once more at
the end.

