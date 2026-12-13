---
key: forge-plan-intake
needs: []
---

# Discover GitHub plan PRs and import a reviewed revision into Factory

**Goal** — Import a labelled, unmerged plan set from GitHub as linked Factory drafts from Studio.

**Non-goals** — Automatic approval, PR writes, branch checkout, a public listener, MCP changes, Gitea support and execution of PR content.

**Assumptions** — The project has a registered GitHub repo with read access to pull requests and contents. The Studio operator can already create drafts. Discovery is automatic and import requires one explicit action.

**Base** — `main` at `bc6c664a`. See the [intake design](../forge-plan-intake.md). Run from the repository root. Commit each passing task as `forge-plan-intake: task N — <task title>`.

## Contracts

Add these declarations in `web/bridge/contract/automations.go` and add the field `PlanImport *PlanImportSettings` with JSON tag `planImport,omitempty` to Automations using the same optional field convention as ReviewBot.

```go
type PlanImportSettings struct {
    Enabled bool     `json:"enabled"`
    RepoID  string   `json:"repoId"`
    Label   string   `json:"label"`
    Authors []string `json:"authors"`
}

type PlanCandidate struct {
    RepoID string `json:"repoId"`
    Number int `json:"number"`
    HeadSHA string `json:"headSha"`
    URL string `json:"url"`
    Author string `json:"author"`
    SpecPath string `json:"specPath,omitempty"`
    Plans []PlanSummary `json:"plans"`
    Problem string `json:"problem,omitempty"`
    ItemIDs []string `json:"itemIds,omitempty"`
    PreviousItemIDs []string `json:"previousItemIds,omitempty"`
}

type PlanSummary struct {
    Path string `json:"path"`
    Key string `json:"key"`
    Title string `json:"title"`
    Needs []string `json:"needs"`
    NotAlongside []string `json:"notAlongside"`
}

type PlanImportRequest struct {
    Project string `json:"project"`
    RepoID string `json:"repoId"`
    Number int `json:"number"`
    HeadSHA string `json:"headSha"`
}
```

In new `web/bridge/plan_import.go` keep the provider capability optional. Existing Forge implementations remain valid.

```go
type planSource interface {
    listPlanPRs(context.Context, Repo, Credential, contract.PlanImportSettings) ([]PRInfo, error)
    readPlanPR(context.Context, Repo, Credential, int, string, contract.PlanImportSettings) (map[string]string, error)
}
```

## Task 1: Configure a project source

**Goal** — Existing projects stay off until an operator explicitly enables a valid source.

**Files** — `web/bridge/contract/automations.go`, `web/bridge/automation.go`, `web/bridge/automation_test.go`, `app/lib/src/client/contract.g.dart`.

**Steps**

1. Add `TestPlanImportSettings` covering absent settings, missing label, empty authors, unknown repo, unsupported provider and valid configuration. Run it before implementing validation.
2. Add the contract above. Follow `validateAutomations` for repo lookup. Trim values and require a nonempty label and at least one nonblank login when enabled. Reject wildcard authors. Scope lookups by project and repo together so two projects sharing a repo cannot inherit each other's filters.
3. Regenerate Dart types and confirm an existing settings document still round-trips with the field absent.

**Verify** — The new cases and existing automation tests pass and the generated contract is current.

```sh
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
go test ./web/bridge/contract/dartgen
go test ./web/bridge -run 'PlanImportSettings|Automations'
```

## Task 2: Read a bounded snapshot from GitHub

**Goal** — Only an eligible PR at the selected commit yields plan bytes.

**Files** — New `web/bridge/plan_import.go`, `web/bridge/forge_github.go`, `web/bridge/forge_github_test.go`.

**Steps**

1. Add `TestPlanSourcePages` with a match on page two, `TestPlanSourceEligibility` for draft, fork, closed, wrong base, label and author cases, and `TestPlanSourceSnapshot` for a head change during reads. Use the existing GitHub HTTP fixture pattern.
2. Implement planSource on githubForge. Follow ListPRs and GetPR request construction with the registered API base and credentials. Page open PRs and changed files by explicit page number, 100 per page. Bound discovery to ten pages and surface truncation. Do not change review bot listing behavior.
3. Re-read PR detail before and after loading files. Require the selected head SHA, same head and base repository ID matching the registered repo, default target branch, open state and case-insensitive exact author and label matches. Reject a changed base SHA or head, incomplete file count or changed eligibility. Fetch regular blobs by immutable SHA through the registered repo API. Verify tree entries at the head, reject symlinks, submodules, traversal, duplicate paths and non-added files. Never follow download URLs supplied by a PR.
4. Allow 1–32 new Markdown plans matching the design and zero or one other Markdown file under docs as shared spec. Cap decoded bytes at 256 KiB per file and 1 MiB total, bound response reads before decoding and reject invalid UTF-8. Add `TestPlanSourceLimits` for malformed, oversized, mixed-code and truncated inputs. Propagate rate limits through forgeAPIError.

**Verify** — All fixture tests pass offline. A changed revision returns no files.

```sh
go test ./web/bridge -run 'PlanSource|GitHub'
```

## Task 3: Translate plan metadata into a Factory submission

**Goal** — Preview and import use the same deterministic graph and frozen text.

**Files** — `web/bridge/plan_import.go`, new `web/bridge/plan_import_test.go`.

**Steps**

1. Add `TestPlanImportGraph` with the design example in reverse order, a third independent plan and a notAlongside edge. Add `TestPlanImportInvalidGraph` for duplicate keys, missing targets, cycles, self references and unknown metadata.
2. Implement `parsePlanSet(files map[string]string) ([]contract.PlanSummary, []factorySubmissionPlan, error)`. Decode leading fenced YAML with yaml.v3. Require key, allow needs and notAlongside lists of single-field key mappings, reject aliases, duplicate or unknown fields and external item IDs. Require a nonempty first Markdown H1 and task body. Preserve original Markdown and attach the shared spec to each FactoryCreate.
3. Sort topologically by needs with path as tie breaker. Translate both edge lists to Factory's `key:<name>` format. Keep exclusions out of the ordering graph. Populate Create, Needs and NotAlongside consistently. Reuse factoryCheckSubmissionShape from `factory_submission.go` on the assembled submission before any write. Include path and field in actionable errors.

**Verify** — Repeated runs produce the same order. No invalid set yields a partial submission.

```sh
go test ./web/bridge -run 'PlanImportGraph|PlanImportInvalidGraph|FactorySubmission' -count=3
```

## Task 4: Discover candidates on the existing poller

**Goal** — A private Studio can discover plan PRs without inbound webhooks.

**Files** — `web/bridge/poller.go`, `web/bridge/poller_test.go`, `web/bridge/automation.go`, `web/bridge/plan_import.go`, `web/bridge/reviewbot.go`, `web/bridge/plan_import_test.go`.

**Steps**

1. Add `TestPlanPollIndependent` with issue watching off, review bot disabled and a webhook secret present. Assert one discovery pass, no issue submission and no new review. Add `TestPlanPollDisabled` for zero calls during drain, rate limiting or opt-out.
2. In pollOnce include enabled plan sources in repo eligibility. Call the new discovery path in pollRepo before the pollsAutomations early return. Preserve existing webhook suppression for review and CI. Use the poll context, forgeFor credentials and existing per-repo error reporting. Never launch a recipe.
3. Keep a mutex-protected snapshot per project and repo in autoState. Cache summaries by head and settings, recheck filters each pass and evict closed or unmatched PRs after a complete scan. On failure mark cached results stale and disable import until refreshed. Keep errors local to the affected candidate when a file fails validation. Cache no tokens or raw plan text.
4. Register `GET /api/automations/plan-imports?project=…` in automationRoutes. Return a JSON array of contract.PlanCandidate for the selected project only. Recheck settings when reading the cache. Add `TestPlanCandidatesScoped` for two projects sharing a repo and a disabled source.

**Verify** — Discovery and existing bot polling tests pass under the race detector.

```sh
go test -race ./web/bridge -run 'PlanPoll|PlanCandidates|Poller'
```

## Task 5: Import the confirmed revision exactly once

**Goal** — A Studio operator can create a complete draft set with traceable origin and safe retries.

**Files** — `web/bridge/plan_import.go`, `web/bridge/reviewbot.go`, `web/bridge/factory_http.go`, `web/bridge/plan_import_test.go`, `web/bridge/factory_submission_test.go`.

**Steps**

1. Add `TestPlanImportDraftOnly`, `TestPlanImportStale` and `TestPlanImportReplay`. Assert two linked drafts, zero workers, zero writes after a changed SHA or revoked setting, and identical IDs after two concurrent requests and a restart.
2. Register `POST /api/automations/plan-imports` beside the GET under normal Studio mutation protections. Decode only PlanImportRequest. Require the same local access and admission checks as Factory draft creation. Resolve project and repo from trusted settings. Reject an unlisted candidate, disabled source or mismatched head. Fetch the snapshot again and parse it server-side. Return 409 on stale preview and 422 on invalid content.
3. Resolve RepoID, ProjectRoot and TargetBranch locally. Prepare every draft through PrepareDraftWithSources and fill Resolved. Recheck settings and admission at commit. Use a dedicated Studio import method on factoryAPI sharing the store submission path with SubmitAuthorized. Attribute the authenticated Studio action and record repo, PR number and full SHA in the submission title and durable request identity. Never impersonate an MCP client or accept authority from the body.
4. Derive the submission identity from a canonical encoding of project, repo, PR number and head SHA. Use FactoryStore.Submit once with stable per-plan keys. Recover existing IDs from the journal on replay, including after the candidate cache is rebuilt. Return the candidate with ItemIDs. Surface a prior revision's IDs when previewing a new head and require a fresh confirmation. Leave prior drafts untouched.
5. Add `TestPlanImportRefusal` for a bad second plan, unavailable Factory, project mismatch and drain. Check that no partial batch survives. Add `TestPlanImportNewHead` proving a new explicit import creates a separate set. Exercise the real store with a temporary journal.

**Verify** — All refusals precede writes. Retries return the original IDs and existing MCP submissions still pass.

```sh
go test -race ./web/bridge -run 'PlanImport|FactorySubmission|FactoryToolSubmit'
```

## Task 6: Review and import from Automations

**Goal** — Operators can enable discovery, see the exact dependency order and import into Factory without leaving Studio.

**Files** — `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/bots_model.dart`, `app/lib/src/ui/automations/bots_tab.dart`, `app/test/ui/automations_test.dart`, `docs/studio-fleet-factory/forge-plan-intake.md`.

**Steps**

1. Add widget tests named `plan settings preserve sibling bots`, `preview imports selected SHA once`, `stale preview requires refresh` and `invalid plan cannot import`. Start with fake responses for the two routes.
2. Follow ciHistory in the client. Add a plan import case to BotKind and replace two-way review/fixer branches in BotsModel and BotsTab with explicit cases. Preserve unrelated settings on save. Show the disabled setup row even for a project with neither existing bot. Fetch candidates only for enabled projects and discard late responses after project switches.
3. Show repo, required label and allowed authors. In the detail pane show the PR link, author, commit, spec, ordered titles, edges and inline errors. Label the confirmation **Import N drafts** and state that approval is separate. Show earlier submission IDs before confirming an updated head. Disable repeat taps while pending. On conflict invalidate the preview and require reselection. On success show item IDs and the Factory review location.
4. Update the design's walkthrough with verified UI labels. Run it with a local fake GitHub server and disposable Factory journal. Use the example graph, then change the head between preview and confirmation. Verify the old drafts remain unchanged.

**Verify** — Widget tests pass at compact and desktop widths and analysis reports no new issues.

```sh
(cd app && flutter test test/ui/automations_test.dart && flutter analyze)
```

## Final verification and integration

```sh
git diff --check origin/main...HEAD
git diff --name-only --diff-filter=ACM origin/main...HEAD -- '*.go' | xargs -r gofmt -l
go vet ./...
CGO_ENABLED=1 go build ./cmd/marshal ./cmd/webbridge
scripts/test.sh full
(cd app && dart format --output=none --set-exit-if-changed lib/src/client/bridge_client.dart lib/src/model/bots_model.dart lib/src/ui/automations/bots_tab.dart test/ui/automations_test.dart && flutter analyze && flutter test)
```

Expect clean diffs, no formatting changes and passing builds and tests. Keep discovery off by default. Verify a Studio with no inbound route discovers a labelled draft on the next normal poll and that a subsequent poll creates no items. Disable the source to stop discovery. Existing drafts remain under normal Factory control.
