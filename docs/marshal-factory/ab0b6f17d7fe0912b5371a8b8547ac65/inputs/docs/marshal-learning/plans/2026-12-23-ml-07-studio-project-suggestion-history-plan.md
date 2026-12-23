# ML-07 implementation plan: Studio project suggestion history

**Goal:** Make resolved suggestions inspectable and distinguish the review decision from the current state of linked project memory.

**Spec:** [ML-07](../ml-07-studio-project-suggestion-history-spec.md). **Base:** `main` at `7b06f470619880d5291238e920d418c66820448b`. Execute in task order and commit each verified task as `ml-07: task N — <title>`. No dependency on ML-08 or ML-09.

**Assumptions and limits:** Existing ledger and Undo rules remain authoritative. No new table, format for approval snapshots, backfill, timeline, prompt change, or change to Pending review semantics. Reflection's visible citation number is a runtime message ID, not necessarily a SQLite message ID or an archive sequence. To verify new citations, record the durable message ID alongside the existing citation in the existing source JSON; legacy citations without proof fail closed. Rollover retains original persisted messages, so an exact durable original remains inspectable after its generation is archived. An archive sequence or a content match is not proof of identity.

## Contracts

`internal/db/suggestions.go`:

```go
// SuggestionMemoryStatus reports the state of an approved row's linked memory.
// Empty is reserved for unapproved rows; unknown means it could not be verified.
type SuggestionMemoryStatus string

// These values distinguish a match, an edit, absence in scope, and uncertainty.
const (
    SuggestionMemoryMatch   SuggestionMemoryStatus = "as_approved"
    SuggestionMemoryChanged SuggestionMemoryStatus = "changed"
    SuggestionMemoryMissing SuggestionMemoryStatus = "missing"
    SuggestionMemoryUnknown SuggestionMemoryStatus = "unverified"
)
```

```go
// SuggestionMemoryStatus compares the stored approval snapshot with its linked
// record in project memory. Read errors produce unknown and an error.
func (db *DB) SuggestionMemoryStatus(ctx context.Context, row Suggestion) (SuggestionMemoryStatus, error)
```

Add `MessageIDs map[string]int64` with tag `json:"messageIds,omitempty"` to `db.SuggestionSource`. Keys are existing validated citation strings; absent and zero values provide no durable proof.

`internal/acpwire/suggestions.go`: add `MemoryStatus string` with tag `json:"memoryStatus,omitempty"` to `SuggestionEntry`. Empty or unrecognized means unverified for approved rows; ignore for other rows. Add `EvidenceVerified bool` with tag `json:"evidenceVerified,omitempty"` to `SuggestionSource`; true only when every citation verified and there is at least one. Absent or false never authorizes showing resolved rationale.

```go
// MethodSuggestionEvidence fetches one exact recorded citation or refuses it.
const MethodSuggestionEvidence = "session/suggestion_evidence"

// SuggestionEvidenceParams selects a citation by its position in the stored row.
// A missing row, index out of range, or pending row does not resolve.
type SuggestionEvidenceParams struct {
    SessionID string `json:"sessionId"`
    ID int64 `json:"id"`
    SourceIndex *int `json:"sourceIndex"`
    CitationIndex *int `json:"citationIndex"`
}

// SuggestionEvidence carries only the verified turn, without surrounding text.
// An unavailable source returns Available=false and no text or metadata.
type SuggestionEvidence struct {
    Available bool `json:"available"`
    Role string `json:"role,omitempty"`
    Text string `json:"text,omitempty"`
}
```

`internal/acp/service/suggestions.go` and `internal/acp/suggestions.go`, respectively:

```go
// SuggestionEvidence resolves a stored citation in this project's ledger or
// returns an unavailable answer; read failures return an error without text.
func (s *Session) SuggestionEvidence(ctx context.Context, id int64, sourceIndex, citationIndex int) (acpwire.SuggestionEvidence, error)

// resolvedCitation verifies stored provenance and opens the exact source;
// lack of proof yields an unavailable answer, not a fallback lookup.
func (s *Session) resolvedCitation(src db.SuggestionSource, turn string) (acpwire.SuggestionEvidence, error)

// Evidence serves the read on the named authorized session or refuses it.
func (m *SuggestionManager) Evidence(ctx context.Context, params json.RawMessage) (any, error)
```

Extend `SuggestionStore` in the service with `SuggestionMemoryStatus(context.Context, db.Suggestion) (db.SuggestionMemoryStatus, error)`; give its test double the same method, defaulting to unverified. `web/bridge/contract/suggestions.go` mirrors the `MemoryStatus` and `EvidenceVerified` fields and the `SuggestionEvidence` response; it does not mirror the ACP request's session ID. `web/bridge/library.go` adds:

```go
// suggestionEvidence proxies a scoped citation read; bad input or a failed
// upstream read produces an error without exposing source text.
func (s *Server) suggestionEvidence(w http.ResponseWriter, r *http.Request)
```

Dart in `bridge_client.dart` and `suggestions_model.dart`, respectively:

```dart
/// Reads one resolved citation for this client and project; throws on a failed read.
Future<SuggestionEvidence> suggestionEvidence({required String project, required int id, required int sourceIndex, required int citationIndex});
/// Reads a citation and applies it only to the current detail and scope.
Future<void> openCitation(int id, int sourceIndex, int citationIndex);
/// Invalidates outstanding evidence reads and removes visible source content.
void closeCitation();
/// Drops evidence and freshness; clears decisions as well when access is lost.
void invalidate({required bool clearDecisions});
/// Whether the last list read can support a current-memory claim or Undo.
bool get fresh;
/// Latest current-detail citation read, or null when none is displayable.
SuggestionEvidence? get evidence;
/// Whether a current citation request is running.
bool get evidenceLoading;
/// Current citation read failure, or null if there is none.
String? get evidenceError;
```

## Task 1: Verify the approval against the linked row

**Goal:** The DB answers status with the same snapshot comparison used by Undo.

**Files:** `internal/db/suggestions.go`, `internal/db/suggestion_apply_test.go`.

**Steps:** Write `TestSuggestionMemoryStatusMatchesUndo` covering an unchanged row, metadata-only edit, removal, relocation outside the project scope, unrelated same-text row, missing linkage, unusable snapshot, and read failure. Query the linked row by ID **and** `MemoryScopeProject` and `row.ProjectID`. Check approval state and valid linkage/snapshot before lookup. Use `snapshotOfMemory` and `sameMemorySnapshot`; no `LIKE` and no finding another record. Leave the transaction and mutation semantics in `UndoSuggestion` intact.

**Verify:** `go test ./internal/db -run 'TestSuggestionMemoryStatusMatchesUndo|Test.*Suggestion.*Undo'` passes.

## Task 2: Bind new reflection citations to exact stored messages

**Goal:** New approved history can prove the cited message identity without assuming runtime IDs equal archive sequences.

**Files:** `internal/db/suggestions.go`, `internal/db/suggestion_commit_test.go`, `internal/app/session/messages.go`, `internal/app/session/reflection_queue_test.go`.

**Steps:** Add the optional source field. In `AddReflectionQueued`, under the existing state lock, resolve each validated citation against the current reflection message window. Copy the cited submitted user message's positive `DBID` under the original citation key (`reflection.Snapshot` uses the user message ID for a completed turn); omit unknown and transient IDs. Commit it with `SaveReflectionCommit` in the existing transaction. Preserve existing source dedupe semantics. Add `TestAddReflectionQueuedBindsDurableCitation` with runtime and durable IDs deliberately different, plus an unpersisted message. Add `TestReflectionCommitRoundTripsCitationIdentity` for a new source and a legacy JSON source with no map.

**Verify:** `go test ./internal/db ./internal/app/session -run 'TestAddReflectionQueued|TestReflectionCommit'` passes.

## Task 3: Project resolved rows and serve exact citation reads

**Goal:** Service callers receive verified status, citation availability, and rationale only when permitted.

**Files:** `internal/acpwire/suggestions.go`, `internal/acp/service/suggestions.go`, `internal/acp/service/suggestions_test.go`.

**Steps:** Extend `entryOf` for resolved rows only. Compute approved status via the ledger, treating errors as unverified. In `resolvedCitation`, require source session membership using `GetSession`, a matching stored generation owner from `GenerationsForSession`, and the exact `MessageIDs` entry in the stored source session via `GetMessages`. Require the reflection row named by `ReflectionID` in that session to be a reflection, with a validated candidate tied to the recorded generation and citation. Verify the exact durable user message lies on `MessagesOnBranch(src.SessionID, src.ReflectionID)`; return only that cited message, not its response or neighbors. Confirmed absence returns unavailable (check session membership via `RecallProjectSessionIDs` before any record reads); a query failure remains retryable. Never use `citationAccessible` as resolved evidence proof. No fallback for deleted or ambiguous sources; if the DB read itself fails return an error. Set `EvidenceVerified` when the source has at least one citation and all verify; strip resolved rationale in all other cases. Pending keeps its existing path. `SuggestionEvidence` reloads the exact ledger row by project and ID, bounds-checks both indices, refuses pending rows, and reruns the verification. Test `TestResolvedSuggestionStatusAndEvidence` with mixed citations, covered and dismissed, archive rollover, identical numeric IDs or content in another session/project, and revocation between list and detail; test `TestSuggestionUndoWithoutEvidence` and retain the stale-mutation regression.

**Verify:** `go test ./internal/acp/service -run 'Test.*Suggestion'` passes.

## Task 4: Expose the scoped citation through ACP and HTTP

**Goal:** Selected-host Studio callers can inspect evidence using the same project binding as suggestion history.

**Files:** `internal/acp/suggestions.go`, `internal/acp/suggestions_test.go`, `web/bridge/library.go`, `web/bridge/library_test.go`, `web/bridge/contract/suggestions.go`, `app/lib/src/client/contract.g.dart`.

**Steps:** Register `MethodSuggestionEvidence` alongside `registerSuggestions` under the existing suggestion access policy. Require both indices explicitly (missing is not zero); reject negative and out-of-range selectors. Add `GET /api/library/suggestions/{id}/evidence?project=…&sourceIndex=…&citationIndex=…` via the existing project validation and `libraryCall`, with no client-provided source session or generation. Map ACP method not found to feature unavailable for evidence; the old list remains usable with unverified status, and Studio must not display legacy rationale. Add `TestSuggestionEvidenceDispatchScope` and `TestSuggestionEvidenceHTTPProjectScope` to assert project selection, no forwarding on bad indices, and no source text in denied or unavailable replies. Regenerate Dart with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Verify:** `go test ./internal/acp ./web/bridge -run 'Test.*Suggestion|TestWebIsStdlibOnly'` and `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent` pass.

## Task 5: Make history inspectable in Studio

**Goal:** Resolved history and Undo make only fresh, scope-correct claims.

**Files:** `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/suggestions_model.dart`, `app/lib/src/ui/library/suggestions_section.dart`, `app/lib/src/ui/library/memory_tab.dart`, `app/test/suggestions_test.dart`, `app/test/support/screens.dart`.

**Steps:** Use the existing per-host client binding. In `SuggestionsModel.load`, `_reload`, `_mutate` and disposal, guard all async commits with request generations; start reload by invalidating freshness and citation text, then apply only current replies. Keep same-scope decisions marked stale after recoverable failure; authorization failure clears all content. Close and invalidate on scope change; refresh when entering or reconnecting. Gate Undo on fresh `as_approved`, preserve refusal feedback while reloading after an unsuccessful request, and don't imply success on refusal. In `SuggestionsSection`, open resolved rows within the existing flow; show original/reviewed words, kind, disposition, resolution time or unavailable, and distinct approved-only statuses. Display resolved rationale only for modern verified projection; expose that projection by serializing `accessible` on all citations and using an explicit optional `evidenceVerified` boolean on `SuggestionSource` in both Go contracts (true only when rationale may be shown; absent/false hides it). Fetch whenever a citation opens, no cached excerpts. Use the kit and register stale and source-unavailable fixtures. Add widget/model cases `resolved decisions and linked memory are distinct`, `undo refusal refreshes without success`, and `late citations and stale claims never render` at wide and phone sizes.

**Verify:** `cd app && flutter test test/suggestions_test.dart test/boundary_test.dart test/states_test.dart test/overflow_test.dart test/tooltips_test.dart test/design_rules_test.dart` passes.

## Final verification and integration

Run `CGO_ENABLED=1 go build ./cmd/marshal`, `go build ./cmd/webbridge`, `scripts/test.sh full`, `go vet ./...`, and `git diff --check`. Check `gofmt -l` on changed Go files is empty. In `app`, run `dart format --output=none --set-exit-if-changed` on changed handwritten Dart files, `flutter analyze`, `flutter test`, and `flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio`. Complete all five spec acceptance cases on one host with a real reflection, two projects and a closed source after rollover. Use separate approved suggestions for remove, edit and Undo; exercise mutation-time refusal from a second client. Keep Phase 1 Pending and Undo regressions green. Review before merging; do not start ML-08 against the dirty authoring checkout.
