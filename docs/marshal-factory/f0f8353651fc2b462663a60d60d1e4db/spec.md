# Factory Direct CI Repair: GitHub Actions Log Classifier, Bound Parity, Route-Revision Safety, and Target-Failure Guard

## Problem

Auditing `web/bridge/factory_ci_repair.go` and its controller integration in `web/bridge/factory_controller.go` on `origin/main` exposed one critical silent-fallback bug, four high-severity correctness/safety bugs, and three medium sanitization/state bugs:

1. **CRITICAL — `actions/setup-go` (`go env`) unconditionally prints `proxy.golang.org`, causing ~100% silent fallback on real GitHub Actions logs under 256 KiB (`factory_ci_repair.go:404-413, 450, 474`).**
   - `githubForge.ObserveFactoryCI` fetches the entire GitHub Actions job log (tailed to 256 KiB). `actions/setup-go@v5` prints `GOPROXY='https://proxy.golang.org,direct'` inside `##[group]go env` on every job run.
   - `factoryGoLogLineUnsupported` checks `strings.Contains(line, "proxy.golang.org")` across the entire log, causing almost every real Go PR log under 256 KiB to fall back silently to the reviewer.
   - Same class of false rejects: `strings.HasPrefix(trimmed, "# ")` (`line 450`) triggers on indented `# ` lines in test diffs or echoed workflow shell comments, and `factoryGoPackageBoundary` (`lines 404-413`) does not require column-0 anchoring so indented test output starting with `ok <pkg>` or `? <pkg>` falsely aborts parsing.
2. **HIGH — Classifier/validator bound mismatch wedges items in an infinite store-save loop (`factory_ci_repair.go:65-115, 575-598, 800-830`).**
   - `factoryNormalize` allows arbitrary `ExpectedChecks[].Name` lengths, and `factoryDirectCIFailures` does not enforce `Name` (<= 160B), `RunID` (<= 128B), or `Head` (<= 128B, no whitespace) bounds that `validateFactoryDirectCIRepair` rejects on `store.Update`, permanently wedging the item on every scheduler tick instead of falling back cleanly to the reviewer.
3. **HIGH — Route-only approval revision after direct-CI `resume` bypasses revalidation and leaks raw 256 KiB `LogTail` (`factory_controller.go:2237-2259, 3034-3041`).**
   - When an operator updates the implementer model route after direct CI repair completes `resume` (`DirectCIRepair != nil`), `factory_controller.go:2237` (`factoryImplementerRouteChanged`) runs *before* `last.Kind == "resume" && last.DirectCIRepair != nil` (`line 2240`). It derives `spawn` without calling `factoryDirectCIRepairContinue` and drops `DirectCIRepair`, causing Round 2 to run unvalidated (even if CI passed!), fail to consume the one-per-approval shortcut, and dump the raw untrusted `check.LogTail` (256 KiB) into the implementer prompt.
   - Similarly, at `factory_controller.go:3034-3041`, rewriting `implement` to `resume` when `directCI != nil` ignores `factoryImplementerRouteChanged`, reopening the old worker on the old route.
4. **HIGH — Direct CI repair bypasses target-branch shared-failure wait (`TargetWait`) and flaky/stale-base confirmation (`factory_controller.go:2386-2399`).**
   - `Observe` populates `observed.TargetFailed` and `observed.TargetCheckHead`, yet `factoryDirectCIRepairFor` never checks whether failing checks are shared with `observed.TargetFailed` or whether `c.RunBase != observed.TargetCheckHead` / `factoryRoundConfirmFailedCI` applies — burning a repair round and the one-per-approval shortcut on a broken `main` or flaky/stale-base check.
5. **HIGH — `factoryValidGoTestName` rejects real `testing.T.Run` subtest names (`factory_ci_repair.go:182-201, 488-511`).**
   - Go's `testing` package preserves `:`, `,`, `#`, `(`, `)`, `'`, `=`, `+` in subtest names (including 75+ tests in Marshal's own repo and `TestFactoryDirectCIFailures` itself). Rejecting any subtest name aborts the entire check and discards even the valid top-level `TestFoo` failure.
6. **MEDIUM sanitization, state & validation bugs:**
   - **ANSI OSC (`\x1b]`)** leaks payload (`factory_ci_repair.go:259-269`); **UTF-8 BOM** breaks line-1 timestamp stripping (`250-251, 289`); **overlong body lines** (> 4 KiB assertion/command echo) abort the entire check (`42, 162`).
   - **`withdrawDirectCIRepairEffect` (`714-733`)** only resets `dst.State = "checking"` inside `if last.Kind == "implement"`, leaving a withdrawn `resume` stranded in `State == "implementing"`.
   - **`factoryGoFailFooter` (`376-400`)** accepts space-separated 2-field `FAIL <pkg>` without a duration; **`factoryValidGoPackage` (`835-852`)** allows leading `/`, trailing `.`, and `..` segments; **`factorySafeCheckURL` (`780-795`)** permits Unicode C1/bidi-format runes and embedded userinfo, and `validateFactoryDirectCIRepair` only checks URL length.

## Goals & Decisions

1. **Accurate GitHub Actions Go test log classification (`web/bridge/factory_ci_repair.go`):**
   - Skip `##[group]go env`..`##[endgroup]` (or ignore `GOPROXY=` env assignments) and match `"proxy.golang.org"` only on actual error/fetch lines (e.g., `go: `, `Get "`, `dial tcp`, `lookup`, etc.) so `actions/setup-go@v5` never triggers a false fallback.
   - Anchor Go compiler headers (`# <valid-pkg>` / `# <valid-pkg> [<valid-pkg>.test]`) and `factoryGoPackageBoundary` (`ok` / `?` lines) to column 0 (no leading whitespace after timestamp stripping), and validate the package token after `# `.
   - In `factoryValidGoTestName`: keep segment 0 strict (`Test[A-Za-z0-9_]+`) and widen subtest segments `[1:]` to safe printable characters (`[A-Za-z0-9_.\-:,=#()'+]`, rejecting whitespace, control chars, quotes, backticks, shell metacharacters `$`, `;`, `|`, `<`, `>`, `\`). When an indented subtest still exceeds name/depth bounds while its valid parent `TestFoo` is already in `pending`, keep the parent and mark `truncated = true` instead of failing the whole check.
   - Handle ANSI OSC (`\x1b]` terminated by `\x07` or `\x1b\\`) separately from CSI, strip leading UTF-8 BOM (`\ufeff`) before timestamp stripping, and avoid aborting on overlong non-structural test-body prose lines while still scanning them for unsupported markers (or raising the raw body-line limit cleanly while keeping structural lines bounded).
   - Require `FAIL\t<pkg>\t<duration>` (tab-separated, 3 fields, valid duration) in `factoryGoFailFooter` (checking `[build failed]`/`[setup failed]` first).
   - Tighten `factoryValidGoPackage` (reject leading `/`, trailing `.`, and `.`/`..` path segments) and `factorySafeCheckURL` (reject `unicode.IsControl`, `unicode.Is(unicode.Cf, r)`, and `u.User != nil`) and enforce `c.URL == "" || factorySafeCheckURL(c.URL) != ""` in `validateFactoryDirectCIRepair`.
2. **Classifier/validator bound parity (`web/bridge/factory_ci_repair.go`):**
   - Enforce `c.Key.Name`, `c.ID`, and `head` length/whitespace bounds in `factoryDirectCIFailures`, and verify `validateFactoryDirectCIRepair(*p) == nil` in `factoryDirectCIRepairEvidence` before returning `(p, true)` so any out-of-bounds payload falls back cleanly to the reviewer instead of wedging `store.Update`.
3. **Controller routing safety (`web/bridge/factory_controller.go`, `web/bridge/factory_ci_repair.go`):**
   - In `case "resume"` (`factory_controller.go:2237-2259`): evaluate `last.Kind == "resume" && last.DirectCIRepair != nil` **before** `factoryImplementerRouteChanged`. Always revalidate via `factoryDirectCIRepairContinue`; if invalid or if the implementer route changed, park cleanly so the park boundary routes cleanly (never spawning an unvalidated Round 2 that leaks raw `LogTail`). Also check `!factoryImplementerRouteChanged(i)` before rewriting `implement` (`directCI != nil`) to `resume` at `factory_controller.go:3034-3041`.
   - At the implementer park boundary (`factory_controller.go:2386-2399`): before calling `factoryDirectCIRepairFor`, guard against target-branch shared failures (`observed.TargetFailed`) and stale-base / rerun confirmation (`factoryRoundConfirmFailedCI`), entering `TargetWait` or confirmation instead of burning direct CI repair on broken `main` or stale/flaky checks.
   - In `withdrawDirectCIRepairEffect` (`factory_ci_repair.go:725-731`): set `dst.State = "checking"` unconditionally (for both withdrawn `implement` and withdrawn `resume` effects).

## Non-Goals

- Adding non-Go test log classifiers (e.g. Flutter/Dart) — direct CI repair remains Go-test-only with clean reviewer fallback.
- Modifying `forge_github.go`'s `checkLogLimit` protocol contract.

## Verification

- `go test ./web/bridge/...` passes, including `TestWebIsStdlibOnly`, a realistic GitHub Actions fixture with `actions/setup-go@v5` (`##[group]go env` + `GOPROXY='https://proxy.golang.org,direct'`) + UTF-8 BOM + OSC hyperlinks + real `t.Run` subtests, and controller tests for bound parity, route-only revision after direct-CI `resume`, `TargetFailed` wait, and withdrawn `resume` state reset.
