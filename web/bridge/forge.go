package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// PRRequest is what the exit path asks the forge to create.
type PRRequest struct {
	Title string
	Body  string
	Head  string
	Base  string
	Draft bool
}

// PR is the forge's response to a pull-request creation.
type PR struct {
	Number int
	URL    string
}

// Issue is a forge issue, normalised across providers.
type Issue struct {
	Number    int
	Title     string
	Body      string
	URL       string
	Labels    []string
	Author    string
	UpdatedAt time.Time
	// Comments is how many comments the forge counts.
	Comments int
	Closed   bool
}

// IssueComment is one comment on an issue.
type IssueComment struct {
	Author    string
	Body      string
	CreatedAt time.Time
}

// IssueQuery filters a list-issues call.
type IssueQuery struct {
	Label string
	Since time.Time
}

// PRQuery filters a list-PRs call.
type PRQuery struct {
	State string
	Since time.Time
	Label string
}

// PRInfo is a pull request, normalised across providers.
type PRInfo struct {
	Number    int
	Title     string
	URL       string
	HeadRef   string
	HeadSHA   string
	BaseRef   string
	Author    string
	Draft     bool
	Labels    []string
	UpdatedAt time.Time
	// Additions and Deletions are the size in lines. Only GetPR fills them;
	// both zero means not known.
	Additions, Deletions int
}

// Review is a COMMENT review: a body and inline comments.
type Review struct {
	Body     string
	Comments []ReviewLine
}

// ReviewLine is one inline review comment on the new side of the diff.
type ReviewLine struct {
	Path string
	Line int
	Body string
}

// CheckInfo is one failed CI check. JobID is set when the check is a
// GitHub Actions job whose log can be fetched.
type CheckInfo struct {
	ID         int64
	Name       string
	Conclusion string
	URL        string
	Ref        string
	JobID      int64
}

// checkLogLimit is how much of a check's log CheckLog returns: the tail,
// where the failure is.
const checkLogLimit = 256 << 10

// Every method takes the credential explicitly rather than binding one
// at construction: a single client serves many repos, each with its own
// token, and a client that remembered one would silently use the wrong
// repo's credential.
type Forge interface {
	CreatePR(ctx context.Context, repo Repo, req PRRequest, cred Credential) (PR, error)
	GetIssue(ctx context.Context, repo Repo, number int, cred Credential) (Issue, error)
	ListIssues(ctx context.Context, repo Repo, q IssueQuery, cred Credential) ([]Issue, error)
	// ListIssueComments returns the newest limit comments of an issue GetIssue
	// read, oldest first.
	ListIssueComments(ctx context.Context, repo Repo, issue Issue, limit int, cred Credential) ([]IssueComment, error)
	CommentIssue(ctx context.Context, repo Repo, number int, body string, cred Credential) error
	// RepoSize reports the repository's size in bytes, as reported by
	// the forge. It is a fast-path pre-check: a repo already over the
	// clone cap is refused before any bandwidth is spent cloning it.
	RepoSize(ctx context.Context, repo Repo, cred Credential) (int64, error)
	// ListPRs returns the repo's open pull requests, newest update first,
	// filtered client-side by label and by q.Since.
	ListPRs(ctx context.Context, repo Repo, q PRQuery, cred Credential) ([]PRInfo, error)
	GetPR(ctx context.Context, repo Repo, number int, cred Credential) (PRInfo, error)
	// PostReview posts a COMMENT review and returns its URL.
	PostReview(ctx context.Context, repo Repo, number int, review Review, cred Credential) (string, error)
	// ListFailedChecks returns the checks on ref that failed.
	ListFailedChecks(ctx context.Context, repo Repo, ref string, cred Credential) ([]CheckInfo, error)
	// ListChecks returns every check on ref with its state, so a pull request
	// shows its checks whether they pass or not. A credential that cannot call
	// the forge's API returns ErrChecksUnavailable.
	ListChecks(ctx context.Context, repo Repo, ref string, cred Credential) ([]contract.PullCheck, error)
	// CheckLog returns the tail (at most 256 KiB) of a failed check's log.
	CheckLog(ctx context.Context, repo Repo, check CheckInfo, cred Credential) (string, error)
}

// ErrChecksUnavailable is returned when a credential cannot read a forge's
// checks: an SSH-only or absent credential has no HTTP token, so the checks'
// state is unavailable. It is never reported as passing.
var ErrChecksUnavailable = errors.New("checks unavailable")

// checksAvailable refuses a credential that cannot make API calls at all. A
// PAT can; an SSH key and "no credential" cannot.
func checksAvailable(cred Credential) error {
	if cred.Kind == "pat" {
		return nil
	}
	kind := cred.Kind
	if kind == "" {
		kind = "none"
	}
	return fmt.Errorf("%w: a %s credential cannot call the forge's API", ErrChecksUnavailable, kind)
}

// tailString keeps the last n bytes of s as valid UTF-8.
//
// Invalid bytes are replaced with U+FFFD first, and the cut is then moved
// forward to a rune boundary, so a cut through a multi-byte character drops
// that character rather than leaving stray continuation bytes. The result is
// the text the store's JSON round trip would produce anyway (encoding/json
// writes U+FFFD, three bytes, for each invalid byte), so a tail bounded to n
// here is still within n bytes after the item is copied or journalled; cutting
// by bytes alone let it grow past the bound and refused every later save.
func tailString(s string, n int) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	if len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}

// errNoForge signals the documented degradation path: the repo has no
// forge declared, or its credential cannot make HTTP API calls. It is
// not an error worth logging — the caller falls back to URL extraction.
var errNoForge = errors.New("bridge: no forge or no HTTP-capable credential for this repo")

// errForgeCredential marks a forge resolution that failed on the credential
// rather than on the repository entry: it could not be resolved, or it is not
// one that can make HTTP API calls. The factory's preflight reserves its
// "credential unavailable" refusal for this, so a person is not sent looking
// for a token when the entry itself is what has to change.
var errForgeCredential = errors.New("bridge: no usable credential for this repo")

// errForgeEntry marks a forge resolution that failed on the repository entry
// rather than the credential: a forge kind this bridge cannot build, or an
// entry it cannot build a forge from.
var errForgeEntry = errors.New("bridge: repository forge entry unusable")

// forgeHTTPClient is the shared HTTP client for all forge API calls.
// It has a timeout so a hung forge endpoint cannot block the poller or
// the exit path indefinitely, and it health-checks its HTTP/2 connection so
// a connection the network dropped is replaced within seconds rather than
// being reused until the kernel gives up on it.
var forgeHTTPClient = &http.Client{
	Timeout:   30 * time.Second,
	Transport: newForgeConditional(forgeTransport(http2QuietCheck, http2PingWait, http2WriteStall)),
}

// ForgeFor builds the client for a repo, or reports why none applies.
//
// A repo with no forge declared, or one whose credential cannot make
// HTTP calls, is not an error condition — it is the documented
// degradation path. Callers check this and fall back to S2b's URL
// extraction rather than failing the exit.
func ForgeFor(r Repo, c *http.Client) (Forge, error) {
	switch r.Forge {
	case "github":
		return newGitHubForge(c), nil
	case "gitea":
		return newGiteaForge(c), nil
	case "forgejo":
		// Forgejo forked from Gitea and keeps the /api/v1 shape, so the two
		// share one implementation of what they have in common. The kinds are
		// still separate, because the instances diverge — most of all in
		// Actions — and the probe of the instance is what decides which of
		// those operations exist here (design F6, F7). The kind stays on the
		// repository, so refusals and capability reports name the product the
		// person chose.
		return newForgejoForge(c), nil
	default:
		return nil, errNoForge
	}
}

// parseOwnerRepo extracts the owner and repo name from a git remote URL,
// handling both HTTPS and scp-like SSH forms.
func parseOwnerRepo(remoteURL string) (owner, repo string, err error) {
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" {
		return "", "", fmt.Errorf("empty remote URL")
	}

	// scp-like: [user@]host:owner/repo[.git]
	if !strings.Contains(remoteURL, "://") {
		// Must contain a colon to be scp-like.
		colon := strings.Index(remoteURL, ":")
		if colon < 0 {
			return "", "", fmt.Errorf("unrecognised remote URL form: %s", remoteURL)
		}
		path := remoteURL[colon+1:]
		return parseOwnerRepoPath(path)
	}

	// URL form: scheme://[user@]host/owner/repo[.git]
	u, err := url.Parse(remoteURL)
	if err != nil {
		return "", "", fmt.Errorf("parse remote URL: %w", err)
	}
	return parseOwnerRepoPath(strings.TrimPrefix(u.Path, "/"))
}

// parseOwnerRepoPath splits "owner/repo.git" or "owner/repo" into its
// parts.
func parseOwnerRepoPath(path string) (owner, repo string, err error) {
	path = strings.TrimSuffix(path, ".git")
	path = strings.TrimPrefix(path, "/")
	parts := strings.SplitN(path, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("cannot parse owner/repo from %q", path)
	}
	return parts[0], parts[1], nil
}
