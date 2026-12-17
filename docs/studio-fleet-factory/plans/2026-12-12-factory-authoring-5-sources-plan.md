# Factory authoring 5: plans and specs by reference

Factory: `key: factory-authoring-5`, `needs: [factory-authoring-2]`, `notAlongside: []`.

Let a create, an update or a submission plan give `planSource` or `specSource`
(a ref and a path) instead of text. The bridge reads the file from the item's
repository mirror, stores its text as if it had been sent, and records where it
came from. `refreshSources` re-reads, and the worker's prompt names the source.

- **Spec:** [factory-authoring-4-sources-and-submissions-spec.md](../factory-authoring-4-sources-and-submissions-spec.md),
  D1–D3 and D7. The submission spec and growing a submission (D4–D6) are
  plan 6, and the counted size (D6) landed in plan 1.
- **Authored against:** `main` at `64aeb565`, with plan 2 merged (its
  refusals carry the source errors).
- **Executed as:** one commit per task, `factory-authoring-5: task N — <title>`.

## Findings

1. **The mirror.**
   - `Fleet.mirrorDirForSource(repoID)` (`web/bridge/disk.go:104`) names a
     repository's mirror.
   - `gitRunner.mirrorMutex(dir)` (`git.go:111`) is its lock.
   - `gitRunner.runCtx` (`git.go:121`) runs git with a credential.
   - `gitRunner.EnsureMirrorCapped` (`mirror.go:63`) creates the mirror.
2. **The base fetch already does what a source needs.** `Fleet.factoryFetchBase`
   (`factory_workers.go:148`):
   - takes the lock;
   - checks `cat-file -e <ref>^{commit}`;
   - resolves the credential with `f.creds.Resolve(ctx, DefaultOwnerID,
     repo.CredRef)`;
   - force-fetches `+refs/heads/<branch>:refs/heads/<branch>`.

   It returns quietly when there is no mirror yet. A source must not: it
   creates the mirror first.
3. **Reading a file at a commit.** `factoryGit.baseFileAt` (`factory_git.go:259`)
   resolves the commit, checks the blob exists, then `git show <commit>:<path>`.
4. **Paths.** `factoryInsideCheckout` (`factory_git.go:341`) refuses a path
   that leaves the checkout.
5. **Text in, text stored.**
   - MCP builds a `FactoryCreate` in `factoryToolProposal`
     (`mcp_factory_tools.go:1845`) from the argument structs at lines 2478
     (create), 2497 (update) and 2593 (submission plan).
   - HTTP decodes `FactoryCreate` directly.
   - `factoryNormalize` (`factory_store.go:592`) enforces the 1 MiB limit.
6. **Approval binds text.**
   - The `approve` case (`factory_controller.go:3762`) copies `Plan` and
     `Spec`, and hashes them with `factoryApprovalHash`
     (`factory_store.go:106`).
   - `buildFactoryPrompt` (`factory_prompts.go:620`) prints "Approved plan:"
     and "Approved spec:" from the latest approval.
7. **Replay.** A create is replayed by its request as sent (plan 3, finding 5),
   so a source request hashes with its `planSource`/`specSource` and not the
   text read.

## Decisions

1. **Where sources are read.** Sources are resolved into text by one function,
   `factoryReadSources`, called before default resolution on every create,
   update and submission-plan path. It is not called on replay: `Create`
   checks `priorRequest` first (`factory_http.go:114`), and the authorized
   paths check their namespaced request first.
   - The request as sent, sources included, is what is hashed.
   - The resolved create carries the text, and `PlanFrom`/`SpecFrom`.
2. **Reading one source:**
   1. Refuse a request that gives both text and a source for the same field:
      an input refusal, field `spec`, reason "give spec or specSource, not
      both".
   2. Clean the path. Refuse one that is absolute or escapes the root (the
      `factoryInsideCheckout` rule, applied to the mirror's virtual root).
   3. Look up the repository from `config.repoId`, and refuse if it is not
      registered (plan 2's existing refusal).
   4. Ensure the mirror.
   5. Under `mirrorMutex`, fetch the ref when it is not a full SHA the mirror
      already holds: `+refs/heads/<ref>:refs/heads/<ref>`, with the
      repository's credential.
   6. Resolve the ref to a commit.
   7. Read the blob with `baseFileAt`.
   8. Refuse non-UTF-8 content.
   9. Record `{ref, path, commit, blob}`, with the blob's id from
      `git rev-parse <commit>:<path>`.

   Refusals are configuration refusals on the field `planSource` or
   `specSource`, with spec 4 D1's reasons. Git's own output is logged, never
   returned (plan 2 decision 2).
3. **A function shared with the base fetch.** Extract the locked
   fetch-if-missing from `factoryFetchBase` into
   `Fleet.factoryFetchBranch(ctx, repo, mirror, branch, want)`, which both
   callers use. `factoryFetchBase` keeps its "no mirror, do nothing" rule.
   The source path ensures the mirror before calling it.
4. **Approval carries the record.** The `approve` case copies `PlanFrom` and
   `SpecFrom` into the new `FactoryApproval`. `factoryApprovalHash` is not
   changed: the record is not part of the approved identity (spec 4 D1).
5. **Refresh.** `refreshSources` on an update:
   - re-reads each recorded source at its recorded `ref`, the branch and not
     the commit, and builds the replacement with the new text;
   - leaves alone a field whose blob is unchanged;
   - can be combined with explicit sources for other fields, but not with text
     or a source for the same field. That combination is an input refusal.
   - The answer lists `refreshed`: field, old commit and new commit.
6. **The prompt.** After the "Approved plan:" text, when the approval has
   `PlanFrom`, print "Plan source: {path} at commit {commit} (branch {ref}).
   It may not be on your branch; the text above is the approved version."
   Print the same after the spec with "Spec source:". With neither record, the
   prompt is byte for byte as today.
7. **Surfaces.**
   - MCP: create, update and each submission plan take `planSource` and
     `specSource` objects. `plan` and `spec` stop being in each schema's
     `required` list. The handler requires a plan or a plan source, as an
     input refusal.
   - HTTP: `FactoryCreate` gains `planSource`/`specSource` as request-only
     fields. They are never journalled: they are cleared from the resolved
     create before it is stored, and only `…From` is kept.

   This plan does not add the submission-level `spec`/`specSource`; plan 6
   does.

## Non-goals

- The submission spec and growing a submission (plan 6).
- The Studio's source line and *Refresh* button (plan 7).
- Reading from another repository.
- Following a branch automatically.

## Contracts

```go
// web/bridge/contract/factory.go
type FactorySourceRef struct {
	Ref  string `json:"ref"`
	Path string `json:"path"`
}
type FactorySource struct {
	Ref    string `json:"ref"`
	Path   string `json:"path"`
	Commit string `json:"commit"`
	Blob   string `json:"blob"`
}
// FactoryCreate gains:
//	PlanSource *FactorySourceRef `json:"planSource,omitempty"` // request only, never stored
//	SpecSource *FactorySourceRef `json:"specSource,omitempty"` // request only, never stored
//	PlanFrom   *FactorySource    `json:"planFrom,omitempty"`
//	SpecFrom   *FactorySource    `json:"specFrom,omitempty"`
// FactoryApproval gains PlanFrom and SpecFrom.
type FactorySourceRefresh struct {
	Field     string `json:"field"` // plan | spec
	OldCommit string `json:"oldCommit"`
	NewCommit string `json:"newCommit"`
}

// web/bridge
func (a *factoryAPI) factoryReadSources(ctx context.Context, req FactoryCreate) (FactoryCreate, error)
func (a *factoryAPI) factoryRefreshSources(ctx context.Context, current FactoryCreate) (FactoryCreate, []FactorySourceRefresh, error)
func (f *Fleet) factoryFetchBranch(ctx context.Context, repo RepoRef, mirror, branch, want string) error
```

(`RepoRef` stands for whatever type `a.fleet.ws.Repo` returns. Use that type.)

## Task 1: Fetching and reading a source

**Files:**
- `web/bridge/factory_workers.go` (extract `factoryFetchBranch`)
- a new `web/bridge/factory_sources.go`
- a new `web/bridge/factory_sources_test.go`

**Steps:** apply decisions 2 and 3.

**Tests:** each test owns a local bare repository as the remote, and the
repository is registered with it.
- `TestSourceReadsAFileAtABranch`.
- `TestSourceReadsAFileAtACommit`.
- `TestSourceRefusesAMissingBranch`.
- `TestSourceRefusesAMissingPath`.
- `TestSourceRefusesAnEscapingPathBeforeGit`: assert no git process ran,
  through the runner's test hook.
- `TestSourceRefusesBinaryContent`.
- `TestSourceRefusesOverTheLimit`.
- `TestBaseFetchStillDoesNothingWithoutAMirror`.

**Verify:** `go test ./web/bridge -run 'Source|FetchBase'` passes.

## Task 2: Creates, updates and replays

**Files:**
- `web/bridge/factory_http.go`
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_store.go` (clear the request-only fields before
  storing)
- `web/bridge/factory_controller.go` (the approve copy)
- tests

**Steps:** apply decisions 1, 4, 5 and 7, for create, update and submission
plans.

**Tests:**
- `TestCreateWithSourcesStoresTheSameTextAsInline`: same plan, spec and
  digests as an inline create.
- `TestCreateWithSourcesRecordsWhereFrom`.
- `TestSourceFieldsAreNotJournalled`.
- `TestReplayAfterTheBranchMovesReturnsTheOriginal`.
- `TestRefreshReadsTheNewTextAndReportsCommits`.
- `TestRefreshLeavesAnUnchangedFieldAlone`.
- `TestTextAndSourceForOneFieldIsRefused`.
- `TestApprovalCarriesTheSourceRecord`.
- `TestApprovalHashIgnoresTheSourceRecord`.

**Verify:** `go test ./web/bridge -run 'Source|Refresh|Approval|Replay'`
passes.

## Task 3: The prompt

**Files:**
- `web/bridge/factory_prompts.go`
- its tests

**Steps:** apply decision 6.

**Tests:**
- `TestPromptNamesTheSpecSource`.
- `TestPromptWithoutSourcesIsUnchanged`: a golden of today's prompt for a
  fixture item, compared byte for byte.

**Verify:** `go test ./web/bridge -run Prompt` passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.
- The Dart contract is regenerated, and its currency test passes.
- **By hand on a development daemon:** create a draft over MCP with
  `specSource` naming a design document on a pushed branch that is not the
  target branch, approve it, and check that the reviewer's prompt carries the
  source sentence.

**Needs a Mac:** nothing.
