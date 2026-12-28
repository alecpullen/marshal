# Issue drafts 5: reading issues, and closing them

**Goal:** the bridge reads an issue with its comments on GitHub and Forgejo, a draft can say which issue it is for, and its pull request closes that issue.
**Spec:** `docs/issue-drafts/feature-spec.md`, I19, I21 and I22
**Factory key:** `issue-drafts-5`
**Needs:** `issue-drafts-4`, for order only: both change `FactoryCreate`
**Base commit:** `692f2df9c2308d0aa235272e41f26a7789678abe`, with `issue-drafts-4` on top
**Non-goals:** planning anything (`issue-drafts-6`); writing on an issue; attachments and pictures in an issue.

**Assumptions, verified at the base:**

- `Forge` (`web/bridge/forge.go`) has `GetIssue` and `ListIssues`. Two real clients implement them, `githubForge` and `giteaForge`; the latter also serves Forgejo. Two test fakes do, `factoryForgeStubs` in `factory_effects_test.go` and `threadPullsFakeForge` in `thread_pulls_test.go`.
- GitHub's issue list also returns pull requests, each with a `pull_request` key. `githubForge.ListIssues` does not leave them out, so a labelled pull request counts as an issue for the poller.
- Both lists read one page. The Gitea one sends `per_page`, and that API's name for it is `limit`.
- `Issue` has no JSON tags, and `GET /api/repos/{id}/issues` answers it as it is. `contract.RepoIssue` writes the same keys out, and `issues_contract_test.go` compares the two.
- `composeFactoryPRBody` has one caller outside tests, in `factory_effects.go`, when a pull request becomes ready.
- `exit.go` already writes `Closes #N` for an agent started from an issue.

Commit each task with the subject `issue-drafts-5: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/forge.go

// Issue gains:
	Author    string
	UpdatedAt time.Time
	// Comments is how many comments the forge counts.
	Comments int
	Closed   bool

// IssueComment is one comment on an issue.
type IssueComment struct {
	Author    string
	Body      string
	CreatedAt time.Time
}

// Forge gains:
	// ListIssueComments returns the newest limit comments of an issue GetIssue
	// read, oldest first.
	ListIssueComments(ctx context.Context, repo Repo, issue Issue, limit int, cred Credential) ([]IssueComment, error)

// web/bridge/contract/issues.go: RepoIssue gains
	Author    string     `json:"Author,omitempty"`
	UpdatedAt *time.Time `json:"UpdatedAt,omitempty"`
	Comments  int        `json:"Comments,omitempty"`
	Closed    bool       `json:"Closed,omitempty"`

// web/bridge/contract/factory.go

// FactoryIssueRef is the forge issue a draft was planned from.
type FactoryIssueRef struct {
	RepoID string `json:"repoId"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url,omitempty"`
	// Digest is a SHA-256 of the title and the body as they were planned.
	Digest string `json:"digest,omitempty"`
	// Comments is how many comments there were.
	Comments int `json:"comments,omitempty"`
	// Closes says this draft's pull request closes the issue. A draft that is
	// only part of the work leaves it false.
	Closes bool `json:"closes,omitempty"`
}

// FactoryCreate gains:
	// Issue is the issue this draft was planned from.
	Issue *FactoryIssueRef `json:"issue,omitempty"`

// web/bridge/issues.go

// issueDigest answers the digest FactoryIssueRef holds. It ignores spaces at
// either end and the difference between line endings.
func issueDigest(title, body string) string

// repoIssueOf answers an issue as the wire shows it, with a nil time for a zero
// one.
func repoIssueOf(i Issue) contract.RepoIssue

// web/bridge/factory_issue_ref.go (new)

// factoryNormalizeIssue answers a trimmed copy, or a refusal: a repository other
// than the draft's, a number below 1, or a URL that is not http or https.
func factoryNormalizeIssue(ref *FactoryIssueRef, repoID string) (*FactoryIssueRef, error)

// factoryIssueLine is the last line of a pull request's description:
// "Closes #12", "Part of #12", or "" for an item that is for no issue.
func factoryIssueLine(item FactoryItem) string
```

## Task 1: The forge clients

**Goal:** both clients read issues in full, and only issues.
**Files:** `web/bridge/forge.go`, `web/bridge/forge_github.go`, `web/bridge/forge_gitea.go`, `web/bridge/forge_issues_test.go` (new), `web/bridge/factory_effects_test.go`, `web/bridge/thread_pulls_test.go`.

**Steps:**

1. Add the fields and the method. Both forges name the author `user.login`, and use `updated_at`, `comments` and `state` (`closed`).
2. GitHub's `ListIssues` leaves out an entry whose `pull_request` is present and not null. It reads pages of 100 until a short one, five at most. Count a page's length before leaving anything out.
3. Gitea's `ListIssues` sends `limit=50&page=N` in place of `per_page`, and reads until an empty page, ten at most. It cannot stop at a short one, because a server may set a smaller maximum. Keep `type=issues`.
4. GitHub's comments come oldest first in pages of 100, at `/issues/{n}/comments`. Work out the last page from `issue.Comments`, read it, and read the one before when the last holds fewer than `limit`.
5. Gitea answers every comment at `/issues/{n}/comments` in one read. Keep the newest `limit`, ordered by `created_at`.
6. The two fakes answer nil.

**Tests**, with an `httptest` server for each forge:

- `TestGitHubIssuesLeaveOutPullRequests`, where a full first page holds only pull requests and the second holds an issue.
- `TestGitHubIssuesReadEveryPage` and `TestGiteaIssuesReadEveryPage`, the latter against a server that never answers more than 20.
- `TestGitHubCommentsAreTheNewest`: 130 comments and a limit of 50 give numbers 81 to 130 in order.
- `TestGiteaCommentsAreTheNewest`.
- `TestIssueCarriesAuthorAndState`, for both.

**Verify:** `go test ./web/bridge/ -run 'Issue|Comments|Poll'`

## Task 2: The contract

**Goal:** the wire types match.
**Files:** `web/bridge/contract/issues.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `web/bridge/factory_types.go`, `web/bridge/issues.go`, `web/bridge/http.go`, `web/bridge/issues_contract_test.go`, `app/lib/src/client/contract.g.dart`.

**Steps:**

1. Add the fields and the type, pin the tags, and add the alias.
2. Have `listRepoIssues` answer a list made with `repoIssueOf`, so an unknown time is left out instead of written as year 1.
3. `TestListRepoIssuesAnswerIsContractRepoIssue` compares through `repoIssueOf`, and one of its cases sets every new field.
4. Regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Verify:** `go test ./web/bridge/contract/... && go test ./web/bridge/ -run TestListRepoIssues && cd app && flutter analyze && flutter test test/client test/model/new_work_model_test.dart`

## Task 3: A draft names its issue

**Goal:** the reference is stored, survives a rewrite, and ends the pull request's description.
**Files:** `web/bridge/factory_issue_ref.go`, `web/bridge/factory_issue_ref_test.go`, `web/bridge/issues.go`, `web/bridge/factory_store.go`, `web/bridge/factory_sources.go`, `web/bridge/factory_effects.go`.

**Steps:**

1. Call `factoryNormalizeIssue` in `factoryNormalize`, after the configuration's checks. Clone the reference in `factoryStoredDraft`.
2. The replace mutation does not name the field, so a rewrite keeps the draft's own reference. Say so in a comment there.
3. In `factory_effects.go`, after `composeFactoryPRBody` succeeds, append a blank line and `factoryIssueLine(item)` when it is not empty. The composer itself stays as it is.
4. The list summary keeps the reference: it is short, and a card shows it.

**Tests:**

- `TestIssueRefNormalize`, with a table for each refusal.
- `TestIssueRefSurvivesARewrite`.
- `TestPullRequestClosesItsIssue`: the description a ready pull request gets ends with `Closes #12`; with `Closes` false it ends with `Part of #12`; without a reference it is what it was.
- `TestIssueDigestIgnoresLineEndings`.

**Verify:** `go test ./web/bridge/ -run 'TestIssue|TestPullRequestCloses|PRBody|Effect'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/...
cd app && flutter analyze && flutter test test/client
```

**Integration note:** a project that watches a label stops starting agents for labelled pull requests. That was never meant to happen.
