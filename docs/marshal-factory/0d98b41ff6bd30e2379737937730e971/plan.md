# Checks can be read with a fine-grained GitHub token — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Base commit:** `12a0b3c0f`. Line numbers are from that commit; find each anchor by name.

## Goal

When github.com refuses a commit's check runs to a personal access token, read the
commit's workflow runs and jobs in their place, under the same check keys.

## Non-goals

No `web/bridge/contract` change on the wire, no Dart change, no Forgejo or Gitea
change, no cache of a refusal between reads.

## Assumptions

All in `web/bridge/`, which is standard library only.

- `githubForge.ObserveFactoryCI` and `ReadFactoryCheck` (`forge_github_factory.go`, ~111
  and ~626) each page through `/commits/{sha}/check-runs?per_page=100&filter=all` with
  `factoryPage`, and keep the newest id per name and app.
- `githubForge.ListFailedChecks` and `ListChecks` (`forge_github.go`, ~407 and ~441), and
  `discoveryGitHubForge.Checks` (`discovery_forge_github.go`, ~178), read the same
  endpoint with `doJSON`.
- A refusal is a `*forgeAPIError` with `statusCode` 403 and the message
  "Resource not accessible by personal access token".
- Compared on a live repository: a job from `GET /actions/runs/{id}/jobs` has the same
  `id` and `name` as its check run, and its `html_url` equals the check run's
  `details_url` (`…/actions/runs/<run>/job/<job>`), so `githubJobRe` and `githubRunRe`
  match it. The app of every such check run on github.com is 15368.
- `GET /actions/runs?head_sha=<sha>` answers `total_count` and `workflow_runs`, each with
  `id`, `head_sha` and `pull_requests[].base.sha`. The jobs answer has `total_count` and
  `jobs`, each with `id`, `name`, `head_sha`, `status`, `conclusion`, `html_url`,
  `started_at` and `completed_at`.
- `CheckLog` reads a job's log from `/actions/jobs/{id}/logs`, which the same Actions
  permission covers.
- `factoryEffects.Observe` (`factory_effects.go`, ~575) calls `forge.ObserveFactoryCI`,
  and has the item's newest approval.

## Contracts

New file `web/bridge/forge_github_actions.go`:

```go
// githubActionsAppID is the app GitHub Actions reports its check runs as on
// github.com. An Enterprise Server gives its own number, so it is used only there.
const githubActionsAppID = 15368

// errGitHubChecksRefused marks a read of check runs GitHub refused to a personal
// access token. A fine-grained token has no permission for checks.
var errGitHubChecksRefused = errors.New("this token may not read checks")

// githubPageFunc reads one page at path into out, and answers the path of the next
// page, or "" when there is none.
type githubPageFunc func(ctx context.Context, path string, out any) (string, error)

// githubChecksRefused reports whether err is that refusal: a 403 whose message says
// the resource is not accessible by a personal access token. A rate limit is also a
// 403, and is never one.
func githubChecksRefused(err error) bool

// githubActionsReadable reports whether repo is on github.com, where a job stands
// for a check run under githubActionsAppID.
func githubActionsReadable(repo Repo) bool

// githubActionsRuns reads the jobs of every workflow run on sha as the check runs
// GitHub makes for them, so a caller keys them as it keys check runs. root is the
// repository's API path.
func githubActionsRuns(ctx context.Context, get githubPageFunc, root, sha string) ([]factoryRun, error)
```

In `contract/factory.go`, on `FactoryCI`, after `ObservedAt`:

```go
	// ChecksRefused is set when the forge refused the commit's checks and they were
	// read from its Actions jobs, so a check another app reports is not among them.
	// It is bridge-internal and never serialized.
	ChecksRefused error `json:"-"`
```

## Task 1: Read Actions jobs as check runs

**Goal:** one tested function turns a commit's workflow jobs into `factoryRun` values.

**Files:** `web/bridge/forge_github_actions.go` (new), `web/bridge/forge_github_actions_test.go` (new)

**Steps:**

1. Add the declarations above.
2. `githubChecksRefused`: match `*forgeAPIError` with `errors.As`, status 403, and a
   lower-cased message that contains "not accessible by personal access token".
3. `githubActionsReadable`: the host of `repo.URL` is `github.com`. An `APIBase` alone does
   not change the answer, so a test server can stand in for the API.
4. `githubActionsRuns`: page through
   `root + "/actions/runs?per_page=100&head_sha=" + url.QueryEscape(sha)`, then for each run
   `root + "/actions/runs/<id>/jobs?per_page=100&filter=latest"`. Refuse a pagination cycle,
   a missing list, and fewer rows than `total_count`, in the words `ObserveFactoryCI` uses.
   Build one `factoryRun` per job: `App.ID = githubActionsAppID`, `URL = html_url`, and
   `PullRequests` from its workflow run, so `factoryRunBase` still answers.
5. When either endpoint is refused by `githubChecksRefused`, return an error that wraps the
   refusal and reads "the token may read neither checks nor GitHub Actions; give it read
   access to Actions".

**Tests** (with an `httptest` server and `Repo{URL: "https://github.com/o/r", APIBase: srv.URL}`):

- `TestGitHubActionsRunsReadsJobsAsCheckRuns`: id, name, state, link, times and app.
- `TestGitHubActionsRunsKeepsTheRunsBase`: `factoryRunBase` answers the run's base.
- `TestGitHubActionsRunsFollowsPages`: two pages of runs and two of jobs are all read.
- `TestGitHubActionsRunsRefusesATruncatedList`.
- `TestGitHubActionsRunsNamesBothWhenActionsIsRefused`.
- `TestGitHubChecksRefusedIsNotARateLimit`: table of the refusal, a rate limit 403, a 404, and a 403 with another message.

**Verify:** `go test ./web/bridge/ -run 'TestGitHubActionsRuns|TestGitHubChecksRefused'`

**Commit:** `Forge: read a commit's GitHub Actions jobs as its checks`, with the trailer `Plan-step: 1`

## Task 2: The factory falls back to it

**Goal:** a work item's checks and a target branch's check are read with a fine-grained token.

**Files:** `web/bridge/contract/factory.go`, `web/bridge/forge_github_factory.go`,
`web/bridge/factory_effects.go`, `web/bridge/forge_github_factory_test.go`,
`web/bridge/factory_effects_test.go`

**Steps:**

1. Move the check-run paging that `ObserveFactoryCI` and `ReadFactoryCheck` repeat into one
   method, `func (g *githubForge) checkRuns(ctx context.Context, repo Repo, root, sha string, cred Credential) (runs []factoryRun, refused error, err error)`.
   It keeps the cycle, missing and truncated errors as they are. When the first page is
   refused and `githubActionsReadable(repo)`, it answers `githubActionsRuns` and sets
   `refused` to the refusal wrapped with `errGitHubChecksRefused`.
2. Both callers use it and keep their own rule of the newest id per key.
   `ObserveFactoryCI` sets `ci.ChecksRefused = refused`.
3. In `factoryEffects.Observe`, after `ObserveFactoryCI` succeeds: when `ci.ChecksRefused` is
   set and the newest approval's `ExpectedChecks` names a `check_run` whose `AppID` is neither
   0 nor `githubActionsAppID`, treat `ci.ChecksRefused` as the read's error, exactly as the
   existing error branch does. Otherwise clear the field, so nothing stored carries it.
4. Confirm `go test ./web/bridge/contract/...` passes: a `json:"-"` field adds nothing to the
   wire, so the Dart currency test must not ask for an update. If it does, stop and say so.

**Tests:**

- `TestObserveFactoryCIReadsActionsWhenChecksAreRefused`: the check keys equal those the same
  server gives through check runs.
- `TestObserveFactoryCIAsksActionsNothingWhenChecksAreReadable`: the server counts no request
  under `/actions/runs`.
- `TestObserveFactoryCIReadsAFailedActionsJobsLog`: a failed job has its log tail.
- `TestObserveFactoryCIKeepsARateLimit`: a rate limit 403 is returned and Actions is not asked.
- `TestObserveFactoryCIKeepsTheRefusalOffGitHubDotCom`: a repository on another host returns
  the 403.
- `TestReadFactoryCheckReadsActionsWhenChecksAreRefused`.
- `TestFactoryObserveStopsOnACheckActionsCannotShow`: an expected check of another app gives
  the refusal as the error; with only Actions checks expected there is no error and
  `ChecksRefused` is nil.

**Verify:** `go test ./web/bridge/... -run 'ObserveFactoryCI|ReadFactoryCheck|TestFactoryObserve|TestFactoryGitHub|Contract'`

**Commit:** `Factory: a fine-grained GitHub token can read an item's checks`, with the trailer `Plan-step: 2`

## Task 3: The other readers

**Goal:** the pull requests page, an agent's failed checks and project setup use the same fallback.

**Files:** `web/bridge/forge_github.go`, `web/bridge/discovery_forge_github.go`,
`web/bridge/forge_github_test.go`, `web/bridge/discovery_forge_test.go`

**Steps:**

1. In `ListFailedChecks` and `ListChecks`: when the read is refused and
   `githubActionsReadable(repo)`, read `githubActionsRuns` through `factoryPage`, keep the
   newest id per name, and map the runs with the code each already has.
2. In `discoveryGitHubForge.Checks`: do the same on its first page, with a `githubPageFunc`
   over its own `newRequest` that asks for numbered pages. Set `AppID` and `JobID` as it does
   for a check run, and keep its page limit and `errDiscoveryTruncated`.
3. Leave every other error as it is.

**Tests:**

- `TestGitHubListChecksReadsActionsWhenChecksAreRefused`.
- `TestGitHubListFailedChecksReadsActionsWhenChecksAreRefused`: only failures, with a job id.
- `TestDiscoveryForgeGitHubReadsActionsWhenChecksAreRefused`: names and app ids match the
  check-run answer.

**Verify:** `go test ./web/bridge/ -run 'TestGitHubList|TestDiscoveryForgeGitHub'`

**Commit:** `Forge: every GitHub check reader works with a fine-grained token`, with the trailer `Plan-step: 3`

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/...
go test ./web/...
```

## Integration note

A refused read costs one more request than before, plus one per workflow run on the commit.
With the 15 second poll that stays well under GitHub's hourly limit for one token.
