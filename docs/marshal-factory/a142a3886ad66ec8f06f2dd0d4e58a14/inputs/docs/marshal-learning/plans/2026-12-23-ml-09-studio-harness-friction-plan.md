# ML-09 implementation plan: Studio harness friction review

**Goal:** Show recurring recorded friction in a bounded project sample, with coverage and inspectable examples.

**Spec:** [ML-09](../ml-09-studio-harness-friction-spec.md). **Baseline:** `main` at `7b06f470619880d5291238e920d418c66820448b`, plus the project-read contracts from the [ML-08 plan](2026-12-23-ml-08-studio-project-recall-plan.md) (`openProjectReadDB`, `projectRead`, and selected-host routing). Start after ML-08 merges. Commit verified tasks as `ml-09: task N — <title>`.

**Assumptions and limits:** Current reports carry the full session ID but the project is a folder slug. Add an optional authoritative root to new reports; old reports without reliable ownership do not count. Keep the location and existing `/postmortem` behavior. No report backfill, new index, transcript scan, model call, write action, or Factory integration.

## Contracts

`internal/postmortem/postmortem.go`: extend `SessionInfo` with `ProjectRoot string` (`json:"project_root,omitempty"`). The root is authoritative stored session ownership, not the current worktree. Omit it if ownership cannot be read.

New `internal/postmortem/friction.go`:

```go
// These fixed caps bound recent sessions, examples per signal and report reads.
const (
    FrictionSampleLimit = 30
    frictionExampleLimit = 3
    frictionReportBytes = 8 << 20
)

// FrictionSignal identifies one supported signal; reject unrecognized values.
type FrictionSignal string

const (
    FrictionParseFailure FrictionSignal = "tool_call_parse_failure"
    FrictionOutputLimit FrictionSignal = "tool_call_output_limit"
)

// FrictionRef locates an exact saved report revision and raw section entry.
// It is a selector, not proof of ownership or permission.
type FrictionRef struct {
    SessionID string `json:"sessionId"`
    Revision string `json:"revision"`
    Signal FrictionSignal `json:"signal"`
    Index int `json:"index"`
}

// FrictionBucket reports per-signal coverage and counts. Examples are empty
// for a nonrecurring signal and never carry report text.
type FrictionBucket struct {
    Signal FrictionSignal `json:"signal"`
    Covered int `json:"covered"`
    Affected int `json:"affected"`
    Occurrences int64 `json:"occurrences"`
    Examples []FrictionRef `json:"examples"`
}

// FrictionReview is one on-demand snapshot; a zero sample means no sessions.
type FrictionReview struct {
    ReviewedAt string `json:"reviewedAt"`
    Sampled int `json:"sampled"`
    Buckets []FrictionBucket `json:"buckets"`
}

// FrictionExcerpt returns only allowlisted fields. When Available is false,
// there is no verified report revision or entry and all other fields are empty.
type FrictionExcerpt struct {
    Available bool `json:"available"`
    SessionID string `json:"sessionId,omitempty"`
    ReportedAt string `json:"reportedAt,omitempty"`
    Signal FrictionSignal `json:"signal,omitempty"`
    Count int `json:"count,omitempty"`
    Detail string `json:"detail,omitempty"`
    Tool string `json:"tool,omitempty"`
    FinishReason string `json:"finishReason,omitempty"`
}

// ReviewFriction samples the project and counts only usable report evidence;
// a failed history read returns an error instead of a zero sample.
func ReviewFriction(ctx context.Context, database *db.DB, home, root string, now time.Time) (FrictionReview, error)

// ReadFrictionExcerpt rechecks project membership, report identity, revision
// and entry. A confirmed miss yields unavailable; transient I/O returns error.
func ReadFrictionExcerpt(ctx context.Context, database *db.DB, home, root string, ref FrictionRef) (FrictionExcerpt, error)
```

New `internal/acp/project_friction.go` and `web/bridge/project_friction.go`:

```go
// projectFriction reviews the receiving child's project; history failures fail the call.
func (h *agentHost) projectFriction(ctx context.Context, params json.RawMessage) (any, error)
// projectFrictionExample reads one verified example; it sends no text if unavailable.
func (h *agentHost) projectFrictionExample(ctx context.Context, params json.RawMessage) (any, error)
// projectFriction routes a read to the selected project's child or returns an error.
func (s *Server) projectFriction(w http.ResponseWriter, r *http.Request)
// projectFrictionExample validates scope then proxies an example read or refuses it.
func (s *Server) projectFrictionExample(w http.ResponseWriter, r *http.Request)
```

Use `MethodProjectFriction = "project/friction"` and `MethodProjectFrictionExample = "project/friction_example"` in new `internal/acpwire/friction.go`. These driver-only methods use the bound root; review takes no params, example takes a `FrictionRef` object. In new `web/bridge/contract/friction.go`, mirror the five response/ref shapes and enum values above, with `FrictionSignal` represented as `string` and an extra `Scope string` (`json:"scope"`) on the HTTP `FrictionRef`. Remove that field when forwarding to ACP. Requests add required `project` to review and `project` plus `ref` to example.

Dart in `app/lib/src/client/bridge_client.dart`, new `app/lib/src/model/project_friction_model.dart` and new `app/lib/src/ui/project/project_friction_view.dart`:

```dart
/// Reads a current review or throws on a failed or unsupported read.
Future<FrictionReview> projectFriction({required String project});
/// Reads an example from the exact saved revision, or throws on transport failure.
Future<FrictionExcerpt> projectFrictionExample({required String project, required FrictionRef ref});
/// Owns a project and host's review; disposal drops pending replies.
class ProjectFrictionModel extends ChangeNotifier {
  ProjectFrictionModel({required BridgeClient client, required String project});
  /// Runs a fresh review, clearing previous summary and excerpt.
  Future<void> refresh();
  /// Opens a selected example without caching old excerpt text.
  Future<void> inspect(FrictionRef ref);
  /// Removes excerpt text and invalidates outstanding example reads.
  void closeDetail();
  /// Clears all displayed evidence until another review succeeds.
  void disconnect();
}
/// Renders a read-only review with explicit scope labels.
class ProjectFrictionView extends StatefulWidget {
  const ProjectFrictionView({super.key, required ProjectFrictionModel model, required String hostLabel, required String projectLabel});
}
```

## Task 1: Give newly saved reports verifiable ownership

**Goal:** Reports can prove the project and full session they describe without consulting their file names.

**Files:** `internal/postmortem/postmortem.go`, `internal/postmortem/postmortem_test.go`, `internal/postmortem/write_test.go`.

**Steps:** In `Build` after populating `SessionInfo`, look up `state.SessionID()` with `database.GetSession`, then resolve its `ProjectID` with `database.ProjectRoot`. Set `ProjectRoot` only on success and use that same stored session row's `StartedAt` for owned reports, so reopening a session does not substitute the runtime's start time. Keep the existing slug used by `Write`, preserve version 1 and omit the new field on old/unowned reports. `TestPostmortemBuildUsesStoredProjectOwner` uses a re-bound worktree and checks that the stored project root wins. `TestWriteReportCarriesOptionalOwner` checks owned and legacy round trips. Neither producer call site changes.

**Verify:** `go test ./internal/postmortem -run 'TestPostmortemBuildUsesStoredProjectOwner|TestWriteReportCarriesOptionalOwner'` passes.

## Task 2: Compute a bounded review and reopen exact examples

**Goal:** The host can count recurring signals and read verified, bounded evidence without a live session.

**Files:** New `internal/postmortem/friction.go`, new `internal/postmortem/friction_test.go`.

**Steps:** Start with `ListSessions(ctx, root, "", FrictionSampleLimit)` (already activity descending and ID descending). Do not backfill. A nil DB yields a zero-sample review with both buckets initialized. For each authorized session use `GetSession`/`ProjectRoot` and require the root to match. Derive the report path with `Dir`, `ProjectSlug` and `SessionSlug`; where a session has an `ActiveRoot`, prefer its recorded writer location and also consider the project-root location. If qualifying copies exist at both locations, omit the report as ambiguous. Read only regular files confined to the report tree (no symlink traversal), up to the byte cap plus one. Require supported schema, full ID, stored project root and matching session start time at stored precision. Check that extraction ran. Decode each signal array separately so absent, null or malformed data in one does not zero out the other; `[]` is usable. Count positive `parse_failure` and `length`/`max_tokens` entries as specified. Accumulate distinct affected sessions and occurrences, then include the first qualifying array entry in up to three distinct affected sessions, in sample order, only when affected ≥ 2. Stamp review time in UTC RFC3339.

For an example, check the named session and report ownership again, compare a SHA-256 revision of the exact bytes read (hex, no excerpt on mismatch), then validate signal, array index and eligibility on those same bytes. Use report `session.ended_at` as report time. Allowlist the excerpt DTO fields; use a bounded fixed diagnostic label for parse failures and an identifier-shaped tool name or `unknown` plus finish reason for output limits. Do not forward saved parse detail or samples, raw arguments, paths or report body. Treat absent/invalid/unverifiable data as unavailable; return an error for transient reads when opening an example. For review, unusable reports lower coverage, not counts.

Add `TestFrictionReviewUsesFixedSampleAndPerSignalCoverage`, `TestFrictionReviewRequiresDistinctSessionsAndCapsExamples`, `TestFrictionReportOwnerSurvivesSlugCollisions`, and `TestFrictionExampleRejectsReplacedSourceAndOmitsRawFields`. Include wrong root with the same full ID, unsupported extraction, valid empty arrays, one malformed array, missing report, and a still-readable 31st session that must not be counted.

**Verify:** `go test ./internal/postmortem -run 'TestFriction'` passes.

## Task 3: Serve project review and example through ACP

**Goal:** The project child exposes on-demand review without selecting or creating a runtime.

**Files:** `internal/acp/host.go`, new `internal/acpwire/friction.go`, new `internal/acp/project_friction.go`, new `internal/acp/project_friction_test.go`.

**Steps:** Register both method names only with the bound project driver, alongside ML-08. Use `openProjectReadDB`; use `os.UserHomeDir` and the same config resolution as the writer; close the DB after each read. Dispatch to `ReviewFriction` or `ReadFrictionExcerpt`. Reject malformed selectors, including missing index, empty ID or revision, and unsupported signals, before reading a report. Match `TestProjectFrictionDriverNoSession` against a closed stored fixture and `TestProjectFrictionDriverRejectsViewerAndForeignSession` against a same-slug project on the same host and a restricted viewer.

**Verify:** `go test ./internal/acp -run 'TestProjectFriction'` passes.

## Task 4: Route review and source over the selected host

**Goal:** Studio can request a scoped review and inspect a reference with distinct failure states.

**Files:** `web/bridge/http.go`, new `web/bridge/project_friction.go`, new `web/bridge/project_friction_test.go`, new `web/bridge/contract/friction.go`, `app/lib/src/client/contract.g.dart`.

**Steps:** Register JSON `POST /api/projects/friction` and `POST /api/projects/friction/example`. Use ML-08's `projectRead` and receiving host/project scope rule. Add scope to every returned example ref; reject mismatched scope before ACP, without assuming valid scope proves report access. Preserve confirmed unavailable as `{ "available": false }`, access denied and unsupported method as distinct errors, and transient read failure as retryable. Return only typed response fields; no filesystem paths in errors. Add `TestProjectFrictionHTTPChecksScopeAndRedactsResponse` for two host scopes, unknown method, denied request, malformed ref and unsafe upstream fields. Regenerate Dart with the contract currency test's `-update` flag.

**Verify:** `go test ./web/bridge -run 'TestProjectFriction|TestWebIsStdlibOnly'` and `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` pass.

## Task 5: Show friction review and evidence in Studio

**Goal:** Maintainers can see coverage, inspect examples, and retry failures from the project page.

**Files:** `app/lib/src/client/bridge_client.dart`, `app/lib/src/ui/project/project_page.dart`, new `app/lib/src/model/project_friction_model.dart`, new `app/lib/src/ui/project/project_friction_view.dart`, new `app/test/ui/project/project_friction_test.dart`, `app/test/support/screens.dart`.

**Steps:** Place **Review harness friction** on `ProjectPage` near ML-08, separate from Memory. Start a review on view entry and explicit Refresh/Retry. Model lifetime follows selected host/project; guard each review and detail response against both scope and independent request generations. Close detail on refresh or disconnect, never restore excerpts from cache. Show scope, review time and per-signal coverage; use distinct no sessions, insufficient evidence, no recurrence in reviewed reports, partial coverage, unsupported, denied and retryable error states. Show recurring counts and example session identifiers only; opening an example fetches its excerpt and handles Source unavailable with a fresh-review action. Register fixture states in `screens.dart`; include wide and phone variants. Add tests `coverage is not the sample size`, `single-session repetition is not recurring`, and `stale review or detail cannot cross scope` (includes disconnect, close, failed review and retry).

**Verify:** `cd app && flutter test test/ui/project/project_friction_test.dart test/ui/project/project_page_test.dart test/boundary_test.dart test/states_test.dart test/overflow_test.dart test/tooltips_test.dart test/design_rules_test.dart` passes.

## Final verification and integration

Run `CGO_ENABLED=1 go build ./cmd/marshal`, `go build ./cmd/webbridge`, `scripts/test.sh full`, `go vet ./...` and `git diff --check`. Check changed Go files with `gofmt -l`. In `app` check changed handwritten Dart with `dart format --output=none --set-exit-if-changed`, then run `flutter analyze`, `flutter test`, and `flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Walk the four spec acceptance cases with actual saved postmortems, two same-basename projects, and no conversation open. Confirm old reports lacking ownership reduce coverage until the user produces a new verified report using the existing `/postmortem`. Retest ML-08 on the same project page before merging.
