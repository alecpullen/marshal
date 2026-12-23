# ML-08 implementation plan: Studio project Recall

**Goal:** Search and inspect eligible stored conversation turns from the selected Studio project without opening a conversation.

**Spec:** [ML-08](../ml-08-studio-project-recall-spec.md). **Base:** `main` at `7b06f470619880d5291238e920d418c66820448b`. Execute after ML-07 to avoid collisions in the bridge client and generated Dart. Commit each verified task as `ml-08: task N — <title>`. ML-09 reuses the project-read transport introduced here.

**Assumptions and limits:** A project child may serve a read without creating a session. Keep ML-05 ranking, eligibility, corpus limits, and context bounds. No quote action, top-bar integration, new index, model calls, or change to TUI/session Recall.

## Contracts

In `internal/acp/service/recall.go`:

```go
// SearchProjectRecall searches the readable project corpora and reports partial
// coverage or an error when neither answers.
func SearchProjectRecall(ctx context.Context, database *db.DB, projectID int64, query, cursor string) (acpwire.RecallResult, error)

// ReadProjectRecallContext opens one exact eligible source and bounded neighbors;
// a missing identity is unavailable, and storage failures are errors.
func ReadProjectRecallContext(ctx context.Context, database *db.DB, projectID int64, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error)

// recallListing resolves an exact identity inside the project or returns a
// source-unavailable sentinel. Storage errors travel separately.
func recallListing(database *db.DB, projectID int64, ref acpwire.RecallRef) ([]recall.Turn, int, error)
```

In `internal/acpwire/recall.go`:

```go
// These driver-only reads work on the receiving child's project or are refused.
const (
    MethodProjectRecall = "project/recall"
    MethodProjectRecallContext = "project/recall_context"
)

// ProjectRecallParams selects a literal phrase and an optional scoped page.
// Empty phrases and mismatched cursors are refused.
type ProjectRecallParams struct {
    Query string `json:"query"`
    Cursor string `json:"cursor,omitempty"`
}

// ProjectRecallContextParams binds a page edge to the original result. An
// omitted edge opens the center; an invalid or inaccessible ref is refused.
type ProjectRecallContextParams struct {
    Ref RecallRef `json:"ref"`
    Edge *RecallRef `json:"edge,omitempty"`
    LoadMore string `json:"loadMore,omitempty"`
}
```

In new `internal/acp/project_recall.go`:

```go
// openProjectReadDB opens the receiving child's project DB read-only and
// returns its project ID. An absent DB/project returns nil, zero, nil.
func (h *agentHost) openProjectReadDB() (*db.DB, int64, error)

// projectRecall searches stored history without selecting a runtime. An
// absent store returns an empty complete result, other failures are errors.
func (h *agentHost) projectRecall(ctx context.Context, params json.RawMessage) (any, error)

// projectRecallContext rechecks source and edge and returns bounded context
// or a coded unavailable error, with no transcript text on rejection.
func (h *agentHost) projectRecallContext(ctx context.Context, params json.RawMessage) (any, error)
```

In new `web/bridge/project_recall.go`:

```go
// projectRead calls a driver-only read on the registered project's child.
// It returns an error without starting or resuming a conversation on failure.
func (f *Fleet) projectRead(ctx context.Context, root, method string, params any) (json.RawMessage, error)

// projectRecall proxies a literal project search; invalid scope or page fails.
func (s *Server) projectRecall(w http.ResponseWriter, r *http.Request)

// projectRecallContext proxies a project inspection; unavailable sends no text.
func (s *Server) projectRecallContext(w http.ResponseWriter, r *http.Request)
```

The HTTP search request mirrors `ProjectRecallParams`, with a required `project` string; context mirrors `ProjectRecallContextParams` with `project`. Return existing `RecallResponse` and `RecallContextResponse` shapes from `web/bridge/contract/recall.go`. Add optional `scope` to that contract's `RecallRef` (Go `Scope string` with `json:"scope,omitempty"`), for HTTP project responses only. Carry it unchanged in Dart, ignore it in the old session endpoints. `scope` identifies the receiving host and canonical project; it is not a permission grant. Use the host identity already used by Studio HTTP routing, not a label supplied by the client.

Dart in `app/lib/src/client/bridge_client.dart`:

```dart
/// Searches this client's host and project; throws on refusal or unavailable capability.
Future<RecallResponse> searchProjectRecall({required String project, required String query, String? cursor});
/// Opens or expands exact project context; throws on failed or unavailable reads.
Future<RecallContextResponse> projectRecallContext({required String project, required RecallRef ref, RecallRef? edge, String? loadMore});
```

New `app/lib/src/model/project_recall_model.dart` and `app/lib/src/ui/project/project_recall_view.dart`:

```dart
/// Owns one host/project search; dispose invalidates all results and pending reads.
class ProjectRecallModel extends ChangeNotifier {
  ProjectRecallModel({required BridgeClient client, required String project});
  /// Submits a new nonblank phrase or does nothing for whitespace.
  Future<void> search(String phrase);
  /// Reads the next page; preserves earlier pages on recoverable failure.
  Future<void> nextPage();
  /// Reads a result by exact ref; unavailable clears its displayed snippet.
  Future<void> inspect(RecallRef ref);
  /// Expands current detail on the requested side; no detail means no request.
  Future<void> expand(String direction);
  /// Closes detail and invalidates its in-flight reads.
  void closeDetail();
  /// Hides text and invalidates pending work, retaining only the submitted phrase.
  void disconnect();
  /// Retries the submitted query from page one or does nothing without a query.
  Future<void> retry();
}
/// Renders project Recall; the caller supplies the host and project labels.
class ProjectRecallView extends StatefulWidget {
  const ProjectRecallView({super.key, required ProjectRecallModel model, required String hostLabel, required String projectLabel});
}
```

## Task 1: Extract the reusable Recall read path

**Goal:** An explicit DB/project can search and read exact context without a session instance.

**Files:** `internal/acp/service/recall.go`, `internal/acp/service/recall_test.go`.

**Steps:** Move the `Recall` body to `SearchProjectRecall` and `RecallContext` body to `ReadProjectRecallContext`, preserving ranking, archive replay filtering, snippets and context sizes. Move `recallListing` off `Session`; use the explicit project ID in membership checks. Return the unavailable sentinel for identity misses, and preserve read errors in the new helper. Keep the existing session-method signatures and their prior caller-facing error behavior; map errors from the shared resolver to the old unavailable behavior in `Session.RecallContext` and `Session.RecallQuote`. `TestProjectRecallReadsClosedSessions` seeds two projects and a closed conversation, tests literal queries and a rolled-over duplicate; `TestProjectRecallContextSeparatesMissingFromReadError` checks cross-project, wrong generation, deleted and storage failure. Retain the existing Recall tests.

**Verify:** `go test ./internal/acp/service ./internal/recall ./internal/db -run 'Test.*Recall'` passes.

## Task 2: Serve Recall on the project child's driver connection

**Goal:** A child reads history for its own project with no running conversation.

**Files:** `internal/acpwire/recall.go`, `internal/acp/host.go`, new `internal/acp/project_recall.go`, new `internal/acp/project_recall_test.go`.

**Steps:** Follow the `projectTrust` registration guard for a bound root and driver-only connection. `openProjectReadDB` takes no path from the request: use `db.Path(h.projectRoot)`, `db.OpenReadOnly`, and `GetProjectByRoot`. Treat only confirmed absence as empty; propagate I/O and schema errors; close each handle. Search validates the trimmed phrase before the empty-store return. For expansion, re-resolve the original hit first, then check edge session, corpus and generation against it before opening the exact eligible edge. Reject an invalid direction or missing edge on expansion and an edge on a centered inspection. Reuse the Recall unavailable error mapping; never convert a failed read into a missing result. `TestProjectRecallDriverNeedsNoSession` checks an empty runtime registry before and after against closed stored history. `TestProjectRecallDriverRefusesViewerAndForeignRef` checks driver/viewer separation and wrong-project/edge requests.

**Verify:** `go test ./internal/acp -run 'TestProjectRecall'` passes.

## Task 3: Bind host, project, and query on the HTTP path

**Goal:** The selected host's HTTP bridge can search and inspect without consulting a session registry.

**Files:** `web/bridge/http.go`, `web/bridge/contract/recall.go`, new `web/bridge/project_recall.go`, new `web/bridge/project_recall_test.go`, `app/lib/src/client/contract.g.dart`.

**Steps:** Register JSON `POST /api/projects/recall` and `POST /api/projects/recall/context`. Use existing selected-host proxy routing. In `projectRead`, follow `projectTrustStatus`'s registered-project check and `projectChildFor`/`Child.Request` pattern. Never use `projectSession` or session attach; close no user session. Scope responses using the receiving host identity and registered canonical project root. Wrap the existing cursor as an opaque versioned base64url JSON envelope of that scope, exact trimmed phrase and upstream cursor; reject malformed, empty or mismatched tuples before dispatch. Scope every returned ref, including context edges, and reject mismatched refs before dispatch. Still require service membership checks: neither a scoped ref nor a cursor grants access. Map refused scope to access denied, missing/cross-project source to Source unavailable, unsupported method to unavailable capability, and failed upstream reads to retryable errors. In `TestProjectRecallHTTPBoundReads`, assert wrong-query/host/project pages and foreign refs do not reach a child; assert no session lifecycle methods are invoked on success. Regenerate Dart using the contract currency test's `-update` flag.

**Verify:** `go test ./web/bridge -run 'TestProjectRecall|TestWebIsStdlibOnly'` and `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` pass.

## Task 4: Add read-only Studio search and context

**Goal:** The project page can find and inspect stored decisions at wide and phone widths.

**Files:** `app/lib/src/client/bridge_client.dart`, `app/lib/src/ui/project/project_page.dart`, new `app/lib/src/model/project_recall_model.dart`, new `app/lib/src/ui/project/project_recall_view.dart`, new `app/test/ui/project/project_recall_test.dart`, `app/test/ui/project/project_page_test.dart`, `app/test/support/screens.dart`.

**Steps:** Add **Search past conversations** in `ProjectPage` and open the kit's view under the same selected host/project. Bind model lifetime to that scope; dispose/recreate on a scope change. Use separate query and detail generations to reject superseded pages, inspections and expansions. Keep query/results when returning from detail; for unavailable detail/edge remove the affected snippet and text but keep other results. On disconnect clear all text and retain only the submitted phrase for a manual fresh retry; on access denial clear the phrase too. During a failed next page preserve current scope's results and allow retry of that page. Show separate initial, loading, complete-empty, partial (including zero hits), failed and unavailable states; use the existing ML-05 corpus names for omitted data. Render matched snippet, source conversation and turn metadata, and context from the shared response. No draft target or quote control. Register test fixture states. Add tests `project Recall opens without a thread`, `partial zero hits are not empty`, `failed page preserves prior hits`, and `stale replies never restore snippets` (new query, closed detail, disconnect, project/host switch).

**Verify:** `cd app && flutter test test/ui/project/project_recall_test.dart test/ui/project/project_page_test.dart test/ui/recall_test.dart test/ui/thread/recall_quote_test.dart test/boundary_test.dart test/states_test.dart test/overflow_test.dart test/tooltips_test.dart test/design_rules_test.dart` passes.

## Final verification and integration

Run `CGO_ENABLED=1 go build ./cmd/marshal`, `go build ./cmd/webbridge`, `scripts/test.sh full`, `go vet ./...` and `git diff --check`. Check `gofmt -l` on changed Go files. In `app`, check changed handwritten Dart with `dart format --output=none --set-exit-if-changed`, then run `flutter analyze`, `flutter test`, and `flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Walk through all four spec acceptance cases on desktop and phone. Preload a real closed-session decision; confirm no session starts, then remove the exact source between search and detail and retry. Keep the existing in-thread quote and top-bar search unchanged. Integrate ML-08 before ML-09, retaining separate plan approval.
