# Threads can see branches and pull requests

**Goal.** A thread can read any branch, tell whether one is merged, look up its pull request, and know whether the project is connected.

**Spec.** [docs/thread-branches/feature-spec.md](../feature-spec.md) (G1 to G6).

**Base commit.** `173367e09` on `main`.

**Non-goals.** No fetch, no write, no change to the tools of any other session, no wire type and no Studio change.

**Assumptions.**
- `PlanningRegistry` (`internal/app/planning.go`) builds a thread's tools from `planningReadTools`, each bound to one project by
  `native.RegisterAll`, and adds a `project` argument when there are several. `wrapPlanningTool` refuses a `path` outside the project.
- `runReadOnlyCommand` and `runReadOnlyCommandCapped` (`internal/tools/native/git.go`) run one shell line. Every value goes through
  `shellQuote`.
- `threadTools`, `threadToolCall` and `threadMCPToolDefinitions` (`web/bridge/thread_access.go`) decide and serve a thread's daemon tools. A thread's
  record names its projects. `mcpToolReadOnly` is in `web/bridge/audit_requests.go`.
- `factoryProjectIdentityOf` answers a project's `host/owner/repo` from its `origin`, and `factoryRemoteName` does so for any URL.
- Both forges list pull requests in every state. `FindFactoryPR` refuses when two share a head and base, so it does not fit here.

## Contracts

```go
// internal/tools/native

// RefTools are the read-only tools over any commit of opts.WorkspaceRoot, for
// a session that cannot run git itself. They are not part of RegisterAll.
//
//	git.branches  {"branch"?}             where branches stand
//	git.show      {"ref","path","start_line"?,"end_line"?}   one file at a commit
//	git.search    {"ref","query","path"?} fixed-text search at a commit
func RefTools(opts Options) ([]registry.Tool, error)

// resolveRef answers the full commit a name stands for, or an error that says
// the repository does not have it. It refuses an empty name, one that starts
// with "-" and one with a control character.
func (t *toolSet) resolveRef(ctx context.Context, ref string) (string, error)

// git.log gains the argument "ref": the branch or commit to start from. Empty
// is the checked-out one, as today.

// web/bridge

// BranchPRForge is a forge that can list the pull requests of one branch.
// Both supported forges are.
type BranchPRForge interface {
	// BranchPRs answers the pull requests from head in repo itself, in every
	// state, newest first, at most 10.
	BranchPRs(ctx context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error)
}

const threadToolPulls = "thread_pulls"

// connectedRepo is the connected repository a project's origin names, and
// whether there is one.
func (s *Server) connectedRepo(ctx context.Context, root string) (Repo, bool)
```

`thread_pulls` takes `projectId` and exactly one of `branch` and `number`. It answers:

```json
{"repoId":"…","pulls":[{"number":21,"state":"merged","draft":false,"head":"feat/x","headSha":"…","base":"main","url":"…"}]}
```

`state` is `open`, `closed` or `merged`. Each project of `factory_projects` gains `"connected": true|false` and, when connected, `"repoId"`.

## Task 1 — Any branch

**Goal.** The native tools read history, files and text at a commit, and say where branches stand.

**Files.** `internal/tools/native/git.go`, `internal/tools/native/git_refs.go`, `internal/tools/native/git_refs_test.go`,
`internal/app/planning.go`, `internal/app/planning_test.go`, `internal/viewmodel/label.go`.

**Steps.**
1. `resolveRef` runs `git rev-parse --verify --quiet --end-of-options <ref>^{commit}`. Every tool passes only its answer, a full commit, to the next
   command.
2. `git.log` with a `ref` puts the resolved commit before `--`.
3. `git.show` runs `git show <commit>:<path>` on a path that is relative, clean and free of `..`. A folder lists its names, a file over
   the output limit is cut as `file.read` cuts, and a binary file is refused. Lines come with numbers.
4. `git.search` runs `git grep -n -I -F -e <query> <commit> -- <path>`, capped at 200 lines. Exit code 1 is "no matches", not an error.
5. `git.branches` finds the default branch: `origin/HEAD`, else `origin/main`, else `origin/master`, else none. It prints:

   ```
   checked out: feat/card-pricing-surfaces at ca61182 (0 ahead of origin/main, 49 behind)
   default: origin/main at 1a6cbb0
   last fetched: 2026-12-19 01:57
   feat/card-pricing-surfaces: every commit is in origin/main
   feat/other at 0123abc: 3 commits are not in origin/main (a squash or rebase merge looks like this too: check its pull request)
   ```

   Without `branch`, list the 30 newest local and `origin` branches. With it, only that one, looked up locally and then on `origin`. The last
   fetch is the time of `FETCH_HEAD` in the common git directory, "never" without one.
6. `PlanningRegistry` adds `RefTools` to each project's tools, through `wrapPlanningTool` and the same multi-project path. Give the three names
   labels where `git.log` has one.

**Tests.** On a real repository made by the test: `TestLogAtARef`, `TestShowAtARef` (a file changed since, a folder, a range, a missing path),
`TestSearchAtARef`, `TestBranchesMergedAndNot` (a merge commit, a squash merge, a branch only on `origin`, a detached head, no remote),
`TestRefsAreNotOptions` (`--output=x`, `-n1`, a name with a newline, `$(touch x)`: no file appears), `TestRefPathsStayInside`,
`TestRegisterAllHasNoRefTools`. In `planning_test.go`: `TestThreadHasRefTools`, `TestThreadRefToolsNeedAProject`.

**Verify.** `go test ./internal/tools/native ./internal/app ./internal/viewmodel ./internal/extagent` passes.

**Commit.** `thread-branches: task 1 — any branch` with `Plan-step: 1`.

## Task 2 — Pull requests and the connection

**Goal.** The daemon answers a thread's pull request lookups, and says whether a project is connected.

**Files.** `web/bridge/factory_forge.go`, `web/bridge/forge_github_factory.go`, `web/bridge/forge_gitea_factory.go`,
`web/bridge/factoryforgetest/suite.go` and its servers, `web/bridge/factory_project_identity.go`, `web/bridge/mcp_factory_tools.go`,
`web/bridge/thread_access.go`, `web/bridge/thread_pulls.go`, `web/bridge/thread_pulls_test.go`, `web/bridge/audit_requests.go`.

**Steps.**
1. `BranchPRs` on GitHub asks `/pulls?state=all&sort=updated&direction=desc&per_page=30&head=<owner>:<branch>` once. On Gitea and Forgejo it
   reads `/pulls?state=all&sort=recentupdate`, stopping at 10 matches or 10 pages. Both keep only pull requests whose head repository is this one. Add
   a behaviour to the shared forge suite, with two pull requests from one branch.
2. `connectedRepo` compares `factoryRemoteName` of the project's origin with that of each of the workspace's repositories, ignoring case.
   A repository with no forge is not connected. When two match, take the first by id.
3. Serve `thread_pulls` in `threadToolCall`: refuse a project the thread does not have as the other tools do, then find the repository, its
   forge and credential as the factory's own reads do, with 15 seconds in all. `number` uses `GetFactoryPR`; one that is not found is an empty list.
   A project that is not connected fails with: `kardexis is not connected to Marshal. A person can connect it under Settings › Connections.`
   A forge error is told in the daemon's own words and never carries a header, a token or a response body.
4. Add the tool to `threadTools`, its definition, and `mcpToolReadOnly`. Add the two fields in `factoryToolProjects`.

**Tests.** `TestThreadPullsByBranch` (merged, open, two, none), `TestThreadPullsByNumber`, `TestThreadPullsWantsOneOfTheTwo`,
`TestThreadPullsOtherProjectIsRefused`, `TestThreadPullsNotConnected`, `TestThreadPullsHidesTheCredential`,
`TestThreadPullsIsOnlyForThreads`, `TestProjectsSayWhetherConnected` (an HTTPS and an SSH origin, another case, no origin).

**Verify.** `go test ./web/...` passes.

**Commit.** `thread-branches: task 2 — pull requests and the connection` with `Plan-step: 2`.

## Task 3 — The role

**Goal.** A thread looks before it plans.

**Files.** `internal/app/planning.go`, `internal/app/planning_test.go`, `docs/marshal-threads/feature-spec.md`.

**Steps.**
1. After the paragraph of `planningRoleText` that begins "Read the code before you ask", add this one:

   ```
   Before you read a project's code, call git.branches and factory_projects. When the checkout is behind the default branch, read the default branch with git.log, git.show and git.search, and say so: plans are built on it. When you need to know whether work is merged, look with git.branches and thread_pulls, and do not ask the person. When the project is not connected, tell the person now that its plans cannot start until they connect it under Settings › Connections, and go on with the spec.
   ```
2. Add the line to T16's table, naming this spec.

**Tests.** `TestThreadRoleLooksAtBranchesFirst`: every tool the text names is one the thread has.

**Verify.** `go test ./internal/app ./internal/agentskill/...` passes.

**Commit.** `thread-branches: task 3 — the role` with `Plan-step: 3`.

## Final verification

`gofmt -l cmd internal web` prints nothing, `go vet ./...` is clean, and `go test ./internal/... ./web/...` passes.
