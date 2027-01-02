package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The Gitea family — Gitea, and Forgejo which forked from it and keeps the
// API — mirrors GitHub's route shape under an /api/v1 prefix. Three things
// differ from GitHub, and only three:
//
//  1. Base URL       <host>/api/v1        vs https://api.github.com
//  2. Auth header    "token <pat>"        vs "Bearer <pat>"
//  3. PR identifier  "index"              vs "number"
//
// Everything else — paths, verbs, the fields we read — is shared, which
// is why one implementation serves both kinds without contortion. Where the
// two products have diverged from each other, the small readers in
// forge_forgejo.go are the Forgejo side of it (design F6).
var _ BranchPRForge = (*giteaForge)(nil)

type giteaForge struct {
	client *http.Client
	// product is the kind this forge was declared as: gitea or forgejo. The
	// two share this implementation of the API they have in common, so this is
	// what selects the Forgejo readers for the endpoints that differ, and what
	// a probe that cannot tell the instance's product falls back to.
	product string
	// confirmsConflict is the factory's own checkout answering whether a head
	// really conflicts with a base. Gitea's mergeable is a boolean that can
	// read false while the server is still computing it, so a false is only a
	// conflict once git confirms one (design F4). It is nil for a forge the
	// factory never asks, and such a forge answers "unknown".
	confirmsConflict FactoryConflictConfirmFunc
}

func newGiteaForge(client *http.Client) Forge {
	return &giteaForge{client: client, product: ForgeProductGitea}
}

// newForgejoForge builds the Gitea-family forge for a forgejo repository: the
// same implementation, with the product it was declared as recorded so a probe
// that cannot say which it is still leaves the divergence in a sane place.
func newForgejoForge(client *http.Client) Forge {
	return &giteaForge{client: client, product: ForgeProductForgejo}
}

// apiBase returns the API root. Gitea requires an explicit APIBase
// (e.g. https://code.example.com/api/v1); there is no public default.
func (g *giteaForge) apiBase(repo Repo) string {
	if repo.APIBase != "" {
		return repo.APIBase
	}
	return ""
}

func (g *giteaForge) authHeader(cred Credential) string {
	return "token " + cred.literal
}

// RepoSize reports the repository's size in bytes. Gitea reports the
// size in kilobytes on the repository object, so it is shifted to bytes.
func (g *giteaForge) RepoSize(ctx context.Context, repo Repo, cred Credential) (int64, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return 0, err
	}
	httpReq, err := http.NewRequest("GET", g.apiBase(repo)+"/repos/"+owner+"/"+name, nil)
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	var resp struct {
		Size int64 `json:"size"` // KB
	}
	if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
		return 0, err
	}
	return resp.Size << 10, nil
}

func (g *giteaForge) CreatePR(ctx context.Context, repo Repo, req PRRequest, cred Credential) (PR, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return PR{}, err
	}
	// Gitea has no writable draft flag: a work-in-progress title prefix is what
	// makes a pull request a draft (design F3). The factory opens its pull
	// request as a draft, so the prefix is carried on the creation itself.
	title := req.Title
	if req.Draft {
		title = giteaDraftTitle(req.Title, true)
	}
	body, _ := json.Marshal(map[string]any{
		"title": title,
		"body":  req.Body,
		"head":  req.Head,
		"base":  req.Base,
	})
	httpReq, err := http.NewRequest("POST", g.apiBase(repo)+"/repos/"+owner+"/"+name+"/pulls", bytes.NewReader(body))
	if err != nil {
		return PR{}, err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	httpReq.Header.Set("Content-Type", "application/json")
	// Gitea names the PR identifier "index", not "number".
	var resp struct {
		Index   int    `json:"index"`
		HTMLURL string `json:"html_url"`
	}
	if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
		return PR{}, err
	}
	return PR{Number: resp.Index, URL: resp.HTMLURL}, nil
}

type giteaIssue struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	UpdatedAt time.Time `json:"updated_at"`
	Comments  int       `json:"comments"`
	State     string    `json:"state"`
	Labels    []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (r giteaIssue) issue() Issue {
	i := Issue{
		Number: r.Number, Title: r.Title, Body: r.Body, URL: r.HTMLURL,
		Author: r.User.Login, UpdatedAt: r.UpdatedAt, Comments: r.Comments,
		Closed: r.State == "closed",
	}
	for _, l := range r.Labels {
		i.Labels = append(i.Labels, l.Name)
	}
	return i
}

func (g *giteaForge) GetIssue(ctx context.Context, repo Repo, number int, cred Credential) (Issue, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return Issue{}, err
	}
	httpReq, err := http.NewRequest("GET", g.apiBase(repo)+"/repos/"+owner+"/"+name+"/issues/"+fmt.Sprint(number), nil)
	if err != nil {
		return Issue{}, err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	var resp giteaIssue
	if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
		return Issue{}, err
	}
	return resp.issue(), nil
}

func (g *giteaForge) ListIssues(ctx context.Context, repo Repo, q IssueQuery, cred Credential) ([]Issue, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	var issues []Issue
	// Gitea names the page size limit and may cap it below what is asked, so a
	// short page is no sign of the end: read until an empty one, ten at most.
	for page := 1; page <= 10; page++ {
		u := g.apiBase(repo) + "/repos/" + owner + "/" + name + "/issues?state=open&type=issues&limit=50&page=" + strconv.Itoa(page)
		if q.Label != "" {
			u += "&labels=" + url.QueryEscape(q.Label)
		}
		if !q.Since.IsZero() {
			u += "&since=" + q.Since.UTC().Format("2006-01-02T15:04:05Z")
		}
		httpReq, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Authorization", g.authHeader(cred))
		var resp []giteaIssue
		if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
			return nil, err
		}
		if len(resp) == 0 {
			break
		}
		for _, r := range resp {
			issues = append(issues, r.issue())
		}
	}
	return issues, nil
}

// ListIssueComments returns the newest limit comments of an issue, oldest
// first. Gitea's comment list is paginated and may cap the page size below
// what is asked, so the first page tells us the page size the server actually
// used, and the issue's comment count tells us how many pages there are: read
// them forward, then keep the newest limit.
func (g *giteaForge) ListIssueComments(ctx context.Context, repo Repo, issue Issue, limit int, cred Credential) ([]IssueComment, error) {
	if limit <= 0 || issue.Comments <= 0 {
		return nil, nil
	}
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	fetch := func(page int) ([]IssueComment, error) {
		u := fmt.Sprintf("%s/repos/%s/%s/issues/%d/comments?limit=50&page=%d",
			g.apiBase(repo), owner, name, issue.Number, page)
		httpReq, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Authorization", g.authHeader(cred))
		var resp []struct {
			User struct {
				Login string `json:"login"`
			} `json:"user"`
			Body      string    `json:"body"`
			CreatedAt time.Time `json:"created_at"`
		}
		if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
			return nil, err
		}
		batch := make([]IssueComment, 0, len(resp))
		for _, r := range resp {
			batch = append(batch, IssueComment{Author: r.User.Login, Body: r.Body, CreatedAt: r.CreatedAt})
		}
		return batch, nil
	}
	comments, err := fetch(1)
	if err != nil {
		return nil, err
	}
	if len(comments) == 0 {
		return nil, nil
	}
	// The server may have answered fewer than 50, so its first page is the
	// page size it uses. A stale count only costs an extra empty read.
	size := len(comments)
	pages := (issue.Comments + size - 1) / size
	for page := 2; page <= pages; page++ {
		batch, err := fetch(page)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		comments = append(comments, batch...)
	}
	sort.SliceStable(comments, func(i, j int) bool { return comments[i].CreatedAt.Before(comments[j].CreatedAt) })
	if len(comments) > limit {
		comments = comments[len(comments)-limit:]
	}
	return comments, nil
}

func (g *giteaForge) CommentIssue(ctx context.Context, repo Repo, number int, body string, cred Credential) error {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]string{"body": body})
	httpReq, err := http.NewRequest("POST", g.apiBase(repo)+"/repos/"+owner+"/"+name+"/issues/"+fmt.Sprint(number)+"/comments", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	httpReq.Header.Set("Content-Type", "application/json")
	return doJSON(ctx, g.client, httpReq, nil)
}

type giteaPR struct {
	ID      int64  `json:"id"`
	Number  int    `json:"number"`
	Index   int    `json:"index"`
	Title   string `json:"title"`
	HTMLURL string `json:"html_url"`
	// Draft is the read-only flag Gitea derives from the title. It is a pointer
	// so a response that carries no flag at all — an instance older than the
	// field — is told apart from one that says false, which is what decides
	// whether a draft change took (design F3).
	Draft  *bool  `json:"draft"`
	State  string `json:"state"`
	Merged bool   `json:"merged"`
	// Mergeable is what Gitea computed about merging the pull request into its
	// base. It is read-only and a plain boolean: false is Gitea saying either
	// "it conflicts" or "it has not computed it yet", and only the factory's
	// own checkout can tell the two apart (design F4).
	Mergeable *bool     `json:"mergeable"`
	UpdatedAt time.Time `json:"updated_at"`
	// Additions and Deletions are the size in lines. Only a single read carries
	// them; a list answer does not.
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	Head      struct {
		Ref    string `json:"ref"`
		SHA    string `json:"sha"`
		RepoID int64  `json:"repo_id"`
		Repo   *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref    string `json:"ref"`
		SHA    string `json:"sha"`
		RepoID int64  `json:"repo_id"`
	} `json:"base"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (p giteaPR) info() PRInfo {
	n := p.Number
	if n == 0 {
		n = p.Index
	}
	i := PRInfo{
		Number: n, Title: p.Title, URL: p.HTMLURL,
		HeadRef: p.Head.Ref, HeadSHA: p.Head.SHA, BaseRef: p.Base.Ref,
		Author: p.User.Login, Draft: giteaDraft(p), UpdatedAt: p.UpdatedAt,
		Additions: p.Additions, Deletions: p.Deletions,
	}
	for _, l := range p.Labels {
		i.Labels = append(i.Labels, l.Name)
	}
	return i
}

func (g *giteaForge) newRequest(repo Repo, method, path string, body io.Reader, cred Credential) (*http.Request, error) {
	req, err := http.NewRequest(method, g.apiBase(repo)+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", g.authHeader(cred))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (g *giteaForge) ListPRs(ctx context.Context, repo Repo, q PRQuery, cred Credential) ([]PRInfo, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/pulls?state=open&limit=50", nil, cred)
	if err != nil {
		return nil, err
	}
	var resp []giteaPR
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return nil, err
	}
	prs := make([]PRInfo, 0, len(resp))
	for _, p := range resp {
		prs = append(prs, p.info())
	}
	return filterPRs(prs, q), nil
}

func (g *giteaForge) GetPR(ctx context.Context, repo Repo, number int, cred Credential) (PRInfo, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return PRInfo{}, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number), nil, cred)
	if err != nil {
		return PRInfo{}, err
	}
	var resp giteaPR
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return PRInfo{}, err
	}
	return resp.info(), nil
}

func (g *giteaForge) PostReview(ctx context.Context, repo Repo, number int, review Review, cred Credential) (string, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return "", err
	}
	type comment struct {
		Path        string `json:"path"`
		NewPosition int    `json:"new_position"`
		Body        string `json:"body"`
	}
	comments := make([]comment, 0, len(review.Comments))
	for _, c := range review.Comments {
		comments = append(comments, comment{Path: c.Path, NewPosition: c.Line, Body: c.Body})
	}
	payload, _ := json.Marshal(map[string]any{"body": review.Body, "event": "COMMENT", "comments": comments})
	req, err := g.newRequest(repo, "POST", "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number)+"/reviews", bytes.NewReader(payload), cred)
	if err != nil {
		return "", err
	}
	var resp struct {
		HTMLURL string `json:"html_url"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return "", err
	}
	return resp.HTMLURL, nil
}

func (g *giteaForge) ListFailedChecks(ctx context.Context, repo Repo, ref string, cred Credential) ([]CheckInfo, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/commits/"+url.PathEscape(ref)+"/statuses", nil, cred)
	if err != nil {
		return nil, err
	}
	var resp []struct {
		ID          int64  `json:"id"`
		Status      string `json:"status"`
		Context     string `json:"context"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return nil, err
	}
	// A context can report several times; only its newest status counts.
	latest := map[string]int{}
	for i, s := range resp {
		if j, ok := latest[s.Context]; !ok || s.ID > resp[j].ID {
			latest[s.Context] = i
		}
	}
	var out []CheckInfo
	for i, s := range resp {
		if latest[s.Context] != i || s.Status != "failure" {
			continue
		}
		out = append(out, CheckInfo{ID: s.ID, Name: s.Context, Conclusion: s.Status, URL: s.TargetURL, Ref: ref})
	}
	return out, nil
}

// ListChecks returns every commit status on ref, newest report per context.
// A Gitea context can report several times, and only its newest status counts.
func (g *giteaForge) ListChecks(ctx context.Context, repo Repo, ref string, cred Credential) ([]contract.PullCheck, error) {
	if err := checksAvailable(cred); err != nil {
		return nil, err
	}
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/commits/"+url.PathEscape(ref)+"/statuses", nil, cred)
	if err != nil {
		return nil, err
	}
	var resp []struct {
		ID        int64  `json:"id"`
		Status    string `json:"status"`
		Context   string `json:"context"`
		TargetURL string `json:"target_url"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return nil, err
	}
	// A context can report several times; only its newest status counts.
	latest := map[string]int{}
	for i, s := range resp {
		if j, ok := latest[s.Context]; !ok || s.ID > resp[j].ID {
			latest[s.Context] = i
		}
	}
	out := make([]contract.PullCheck, 0, len(resp))
	for i, s := range resp {
		if latest[s.Context] != i {
			continue
		}
		out = append(out, contract.PullCheck{Name: s.Context, State: giteaCheckState(s.Status), URL: s.TargetURL})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// giteaCheckState maps a commit status to a check state. A warning does not
// block a merge, so it is not a failure; anything the contract does not name
// is still pending as far as a reader can tell.
func giteaCheckState(status string) contract.CheckState {
	switch status {
	case "success", "warning":
		return contract.CheckPassed
	case "failure", "error":
		return contract.CheckFailed
	default:
		return contract.CheckPending
	}
}

// CheckLog returns the status description and its link: a Gitea commit
// status has no generic log endpoint.
func (g *giteaForge) CheckLog(ctx context.Context, repo Repo, check CheckInfo, cred Credential) (string, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return "", err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/commits/"+url.PathEscape(check.Ref)+"/statuses", nil, cred)
	if err != nil {
		return "", err
	}
	var resp []struct {
		ID          int64  `json:"id"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return "", err
	}
	for _, s := range resp {
		if s.ID == check.ID {
			text := s.Description
			if s.TargetURL != "" {
				text += "\n" + s.TargetURL
			}
			return tailString(strings.TrimSpace(text), checkLogLimit), nil
		}
	}
	return tailString(strings.TrimSpace(check.Name+"\n"+check.URL), checkLogLimit), nil
}
