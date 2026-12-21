# Implementation Plan: Factory Direct CI Repair Classifier & Controller Safety

Follow `AGENTS.md`. Keep `web/` standard-library only (`TestWebIsStdlibOnly`).

---

### Task 1: Fix GitHub Actions log classifier, subtest names, ANSI OSC/BOM, and identifier/URL validation

**Files:**
- `web/bridge/factory_ci_repair.go`
- `web/bridge/factory_ci_repair_test.go`

**Changes:**
1. In `web/bridge/factory_ci_repair.go`:
   - **UTF-8 BOM & ANSI OSC (`factorySanitizeGoLogLine`, lines 249-284):**
     - Strip leading `\ufeff` before `factoryStripGoLogTimestamp`.
     - Parse ANSI OSC (`\x1b]`) separately from CSI: skip until BEL (`\x07`) or ST (`\x1b\\`), never leaking OSC payloads (e.g. OSC 8 hyperlinks).
   - **GitHub Actions `setup-go` (`go env`) & column-0 anchoring (`factoryParseGoTestLog`, `factoryGoLogLineUnsupported`, `factoryGoPackageBoundary`, lines 152-225, 404-484):**
     - Track `inGoEnvGroup` when scanning lines (`##[group]go env` → `##[endgroup]`) or ignore `GOPROXY=` environment output lines, and match `"proxy.golang.org"` only when not a `GOPROXY=`/`go env` dump (or inside error context like `go: `, `Get "`, `dial tcp`, `lookup`).
     - Anchor compiler header detection (`# <pkg>` or `# <pkg> [<pkg>.test]`) to column 0 (no leading whitespace on the timestamp-stripped `line`, and verify the package token satisfies `factoryValidGoPackage`) so indented test diffs and workflow shell comments never falsely reject a log.
     - Anchor `factoryGoPackageBoundary` (`ok` / `?` package lines) to column 0 (`!strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t")`).
     - Avoid aborting the whole log on overlong (> 4 KiB) non-structural test-body/command lines: still check `factoryGoLogLineUnsupported` on them, and only reject overlong lines when they match a structural Go test/footer/annotation prefix (while keeping the total log byte cap).
   - **Subtest names (`factoryValidGoTestName`, `factoryParseGoTestLog`, lines 182-201, 488-511):**
     - Keep `parts[0]` strict (`Test[A-Za-z0-9_]+`).
     - Allow safe printable Go subtest characters in `parts[1:]`: `[A-Za-z0-9_.\-:,=#()'+]` (still rejecting whitespace, control chars, quotes, backticks, `$`, `;`, `|`, `<`, `>`, `\`).
     - If an indented subtest (`indent > 0`) still fails `factoryValidGoTestName` (e.g., unusual symbol or > 8 segments) while a valid parent `TestFoo` is already in `pending`, keep the parent in `pending` and set `truncated = true` instead of aborting the entire check.
   - **Strict footer, package, and URL validation (`factoryGoFailFooter`, `factoryValidGoPackage`, `factorySafeCheckURL`, `validateFactoryDirectCIRepair`, lines 376-400, 780-852):**
     - In `factoryGoFailFooter`: check `[build failed]` / `[setup failed]` before any early return, and require `strings.HasPrefix(line, "FAIL\t")` with 3 fields and a valid duration in `fields[2]`.
     - In `factoryValidGoPackage`: reject leading `/`, trailing `.`, and any `.` or `..` path segment.
     - In `factorySafeCheckURL`: reject `unicode.IsControl(r)`, `unicode.Is(unicode.Cf, r)`, and `u.User != nil`.
     - In `validateFactoryDirectCIRepair`: also check `c.URL != "" && factorySafeCheckURL(c.URL) == ""`.
2. Add comprehensive tests in `web/bridge/factory_ci_repair_test.go`:
   - Realistic GitHub Actions log with UTF-8 BOM, `##[group]go env` printing `GOPROXY='https://proxy.golang.org,direct'`, workflow `# comment`, OSC 8 hyperlinks, indented `# heading` & `ok pkg` inside `t.Fatalf`, overlong command/diff body line, and table-driven `t.Run` subtests with `:`, `,`, `#01`, `(a=b)` parses cleanly into exact package/test pairs.
   - Real module download error mentioning `proxy.golang.org` (`go: ... proxy.golang.org ...`), column-0 `# example.com/pkg [example.com/pkg.test]` build error, space-separated bogus `FAIL foo/bar` inside stdout, `..`/leading-`/` packages, and bidi/userinfo URLs are all cleanly rejected.

**Verify:**
```bash
go test ./web/bridge -run "TestFactoryDirectCI|TestFactoryCIRepair|TestWebIsStdlibOnly" -v
```

---

### Task 2: Enforce classifier/validator bound parity and fix `withdrawDirectCIRepairEffect`

**Files:**
- `web/bridge/factory_ci_repair.go`
- `web/bridge/factory_ci_repair_test.go`
- `web/bridge/factory_ci_repair_controller_test.go`

**Changes:**
1. In `web/bridge/factory_ci_repair.go`:
   - In `factoryDirectCIFailures` (lines 65-115): reject when `len(head) > factoryCIRepairMaxHead || strings.ContainsAny(head, " \t\r\n")`, or when any failed check has `c.Key.Name == "" || len(c.Key.Name) > factoryCIRepairMaxCheckName || len(c.ID) > factoryCIRepairMaxRunID`.
   - In `factoryDirectCIRepairEvidence` / `factoryDirectCIRepairPayload`: verify `validateFactoryDirectCIRepair(*p) == nil` before returning `(p, true)`, falling back (`nil, false`) if validation fails so `store.Update` can never enter an infinite save-error loop.
   - In `withdrawDirectCIRepairEffect` (lines 714-733): move `dst.State = "checking"` outside `if last.Kind == "implement"` so withdrawing a prepared `resume` effect also returns `dst.State` to `"checking"`.
2. Add tests covering:
   - Required check with name > 160 bytes or run ID > 128 bytes cleanly returns `ok == false` (falls back to reviewer) instead of failing `validateFactoryItem`.
   - Withdrawing a prepared direct-CI `resume` effect resets `State` to `"checking"`.

**Verify:**
```bash
go test ./web/bridge -run "TestFactoryDirectCI|TestFactoryCIRepair" -v
```

---

### Task 3: Fix route-revision safety after direct-CI `resume` and guard direct CI repair against `TargetFailed` / stale-base confirmation

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_ci_repair_controller_test.go`

**Changes:**
1. In `web/bridge/factory_controller.go`:
   - **Route-only revision after direct-CI `resume` (`case "resume"`, lines 2237-2259):**
     - Evaluate `if last.Kind == "resume" && last.DirectCIRepair != nil` **before** `if factoryImplementerRouteChanged(i)`.
     - Revalidate with `factoryDirectCIRepairContinue(i, *last, observed, conf)`:
       - If `!ok` (CI passed or changed), or if `factoryImplementerRouteChanged(i)` is true, derive `kind = "park", role = "implementer"` so the item returns cleanly to the park boundary (where the reviewer path or a fresh route-aware spawn handles it cleanly without dropping `DirectCIRepair` or leaking raw `LogTail`).
       - Otherwise proceed to `kind = "implement", role = "implementer", directCI = last.DirectCIRepair`.
   - **Park-to-resume rewrite with route change (lines 3034-3041):**
     - When `directCI != nil` and `factoryImplementerRouteChanged(i)` is true, do not rewrite `implement` into `resume` on the old worker; fall back cleanly (or spawn on the new route) so the new implementer route is honored.
   - **Target-branch shared-failure & confirmation guard at implementer park boundary (lines 2386-2399):**
     - Before calling `factoryDirectCIRepairFor(i, *r, observed, conf)`:
       - Check whether failed checks are shared with `observed.TargetFailed` (and/or eligible for `factoryRoundConfirmFailedCI` freshrun/rerun confirmation on stale `RunBase` or flaky check):
       - If all failed checks are shared with `observed.TargetFailed`, do not take direct CI repair — enter `TargetWait` (matching the post-review path).
       - If any failed check requires confirmation (`freshrun`/`rerun` or stale `RunBase != observed.TargetCheckHead`), skip the direct CI repair shortcut so the existing confirmation/reviewer path handles it cleanly without burning the one-per-approval allowance.
2. Add controller tests in `web/bridge/factory_ci_repair_controller_test.go`:
   - Route-only approval revision after direct-CI `resume` (both when CI passed and when CI still fails) never spawns an unvalidated Round 2 with `DirectCIRepair == nil` and never leaks raw `LogTail` into the implementer prompt.
   - When `observed.TargetFailed` shares the failing Go check on `main`, the item enters `TargetWait` instead of taking direct CI repair.
   - When the failing Go check ran against a stale `RunBase != observed.TargetCheckHead`, direct CI repair does not bypass stale-base confirmation.

**Verify:**
```bash
go test ./web/bridge/...
```
