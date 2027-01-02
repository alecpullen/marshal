package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

var _ BranchPRForge = (*githubForge)(nil)

// githubForge implements Forge against the GitHub REST API.
type githubForge struct {
	client *http.Client
}

func newGitHubForge(client *http.Client) Forge {
	return &githubForge{client: client}
}

// apiBase returns the API root, defaulting to the public GitHub API.
func (g *githubForge) apiBase(repo Repo) string {
	if repo.APIBase != "" {
		return repo.APIBase
	}
	return "https://api.github.com"
}

// authHeader returns the Authorization header value for a GitHub PAT.
func (g *githubForge) authHeader(cred Credential) string {
	return "Bearer " + cred.literal
}

// forgeAPIError carries the HTTP response so callers (the poller's
// rate-limit logic) can inspect headers like Retry-After. The Error()
// string never includes request headers, which carry the credential.
type forgeAPIError struct {
	statusCode int
	message    string
	retryAfter string // raw Retry-After header value, "" if absent
	// rateRemaining and rateReset are the raw X-RateLimit-Remaining and
	// X-RateLimit-Reset header values ("" when absent). GitHub's primary rate
	// limit answers 403 or 429 with Remaining 0 and the Unix time the window
	// resets, and no Retry-After.
	rateRemaining string
	rateReset     string
}

// forgeAPIErrorFrom builds the error for a failed response, keeping the
// headers a rate-limit decision reads.
func forgeAPIErrorFrom(resp *http.Response, message string) *forgeAPIError {
	return &forgeAPIError{
		statusCode:    resp.StatusCode,
		message:       message,
		retryAfter:    resp.Header.Get("Retry-After"),
		rateRemaining: resp.Header.Get("X-RateLimit-Remaining"),
		rateReset:     resp.Header.Get("X-RateLimit-Reset"),
	}
}

func (e *forgeAPIError) Error() string {
	if e.message != "" {
		return fmt.Sprintf("forge API returned %d: %s", e.statusCode, e.message)
	}
	return fmt.Sprintf("forge API returned %d", e.statusCode)
}

// retryAfterDuration parses the Retry-After header on a forgeAPIError.
// Returns ok=false when the error is not a forgeAPIError or the header
// is absent/unparseable.
func retryAfterDuration(err error) (time.Duration, bool) {
	var fae *forgeAPIError
	if !errors.As(err, &fae) || fae.retryAfter == "" {
		return 0, false
	}
	// Retry-After can be seconds or an HTTP-date; handle the common
	// seconds form.
	if secs, perr := strconv.Atoi(fae.retryAfter); perr == nil {
		return time.Duration(secs) * time.Second, true
	}
	return 0, false
}

// maxForgeBodyBytes bounds what one forge API answer may carry. A forge is a
// remote service, and an answer is decoded into a typed value in memory: an
// unbounded read hands a remote peer this host's memory.
const maxForgeBodyBytes = 16 << 20

// doJSON performs one API call and decodes into out.
//
// The error path deliberately reports the forge's own message and the
// status code, never the request headers: those carry the credential,
// and an error string tends to end up in a log.
func doJSON(ctx context.Context, client *http.Client, req *http.Request, out any) error {
	req = req.WithContext(ctx)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("forge API call: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxForgeBodyBytes+1))
	if err != nil {
		return fmt.Errorf("read forge response: %w", err)
	}
	if len(body) > maxForgeBodyBytes {
		return fmt.Errorf("forge response exceeds %d MiB", maxForgeBodyBytes>>20)
	}
	if resp.StatusCode >= 400 {
		// Try to extract the forge's own error message.
		var apiErr struct {
			Message string `json:"message"`
		}
		msg := ""
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
			msg = apiErr.Message
		}
		return forgeAPIErrorFrom(resp, msg)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode forge response: %w", err)
	}
	return nil
}

// RepoSize reports the repository's size in bytes. GitHub reports the
// size in kilobytes on the repository object, so it is shifted to bytes.
func (g *githubForge) RepoSize(ctx context.Context, repo Repo, cred Credential) (int64, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return 0, err
	}
	httpReq, err := http.NewRequest("GET", g.apiBase(repo)+"/repos/"+owner+"/"+name, nil)
	if err != nil {
		return 0, err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	var resp struct {
		Size int64 `json:"size"` // KB
	}
	if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
		return 0, err
	}
	return resp.Size << 10, nil
}

func (g *githubForge) CreatePR(ctx context.Context, repo Repo, req PRRequest, cred Credential) (PR, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return PR{}, err
	}
	body, _ := json.Marshal(map[string]any{
		"title": req.Title,
		"body":  req.Body,
		"head":  req.Head,
		"base":  req.Base,
		"draft": req.Draft,
	})
	httpReq, err := http.NewRequest("POST", g.apiBase(repo)+"/repos/"+owner+"/"+name+"/pulls", bytes.NewReader(body))
	if err != nil {
		return PR{}, err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("Content-Type", "application/json")
	var resp struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
		return PR{}, err
	}
	return PR{Number: resp.Number, URL: resp.HTMLURL}, nil
}

type githubIssue struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	HTMLURL string `json:"html_url"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	UpdatedAt   time.Time `json:"updated_at"`
	Comments    int       `json:"comments"`
	State       string    `json:"state"`
	PullRequest *struct{} `json:"pull_request"`
	Labels      []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (r githubIssue) issue() Issue {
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

func (g *githubForge) GetIssue(ctx context.Context, repo Repo, number int, cred Credential) (Issue, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return Issue{}, err
	}
	httpReq, err := http.NewRequest("GET", g.apiBase(repo)+"/repos/"+owner+"/"+name+"/issues/"+fmt.Sprint(number), nil)
	if err != nil {
		return Issue{}, err
	}
	httpReq.Header.Set("Authorization", g.authHeader(cred))
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	var resp githubIssue
	if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
		return Issue{}, err
	}
	return resp.issue(), nil
}

func (g *githubForge) ListIssues(ctx context.Context, repo Repo, q IssueQuery, cred Credential) ([]Issue, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	var issues []Issue
	for page := 1; page <= 5; page++ {
		u := g.apiBase(repo) + "/repos/" + owner + "/" + name + "/issues?state=open&per_page=100&page=" + strconv.Itoa(page)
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
		httpReq.Header.Set("Accept", "application/vnd.github+json")
		var resp []githubIssue
		if err := doJSON(ctx, g.client, httpReq, &resp); err != nil {
			return nil, err
		}
		// GitHub's issue list also returns pull requests; a labelled pull
		// request is not an issue for the poller, so it is left out.
		for _, r := range resp {
			if r.PullRequest != nil {
				continue
			}
			issues = append(issues, r.issue())
		}
		if len(resp) < 100 {
			break
		}
	}
	return issues, nil
}

// ListIssueComments returns the newest limit comments of an issue, oldest
// first. GitHub serves them oldest first, so the last page is worked out from
// the issue's comment count and read backwards.
func (g *githubForge) ListIssueComments(ctx context.Context, repo Repo, issue Issue, limit int, cred Credential) ([]IssueComment, error) {
	if limit <= 0 || issue.Comments <= 0 {
		return nil, nil
	}
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	const perPage = 100
	lastPage := (issue.Comments + perPage - 1) / perPage
	if lastPage < 1 {
		lastPage = 1
	}
	var comments []IssueComment
	for page := lastPage; page >= 1 && len(comments) < limit; page-- {
		u := fmt.Sprintf("%s/repos/%s/%s/issues/%d/comments?per_page=%d&page=%d",
			g.apiBase(repo), owner, name, issue.Number, perPage, page)
		httpReq, err := http.NewRequest("GET", u, nil)
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Authorization", g.authHeader(cred))
		httpReq.Header.Set("Accept", "application/vnd.github+json")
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
		comments = append(batch, comments...)
	}
	if len(comments) > limit {
		comments = comments[len(comments)-limit:]
	}
	return comments, nil
}

func (g *githubForge) CommentIssue(ctx context.Context, repo Repo, number int, body string, cred Credential) error {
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
	httpReq.Header.Set("Accept", "application/vnd.github+json")
	httpReq.Header.Set("Content-Type", "application/json")
	return doJSON(ctx, g.client, httpReq, nil)
}

// githubJobRe finds the Actions job id in a check run's details_url.
var githubJobRe = regexp.MustCompile(`/actions/runs/\d+/job/(\d+)`)

// githubRunRe finds the Actions run id in a check run's details_url.
var githubRunRe = regexp.MustCompile(`/actions/runs/(\d+)(?:/|$)`)

type githubPR struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	HTMLURL   string    `json:"html_url"`
	Draft     bool      `json:"draft"`
	UpdatedAt time.Time `json:"updated_at"`
	// Additions and Deletions are the size in lines. Only a single read carries
	// them; a list answer does not.
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	Head      struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

func (p githubPR) info() PRInfo {
	i := PRInfo{
		Number: p.Number, Title: p.Title, URL: p.HTMLURL,
		HeadRef: p.Head.Ref, HeadSHA: p.Head.SHA, BaseRef: p.Base.Ref,
		Author: p.User.Login, Draft: p.Draft, UpdatedAt: p.UpdatedAt,
		Additions: p.Additions, Deletions: p.Deletions,
	}
	for _, l := range p.Labels {
		i.Labels = append(i.Labels, l.Name)
	}
	return i
}

// filterPRs applies the client-side parts of a PRQuery.
func filterPRs(prs []PRInfo, q PRQuery) []PRInfo {
	out := prs[:0:0]
	for _, p := range prs {
		if q.Label != "" && !containsString(p.Labels, q.Label) {
			continue
		}
		if !q.Since.IsZero() && p.UpdatedAt.Before(q.Since) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func (g *githubForge) newRequest(repo Repo, method, path string, body io.Reader, cred Credential) (*http.Request, error) {
	req, err := http.NewRequest(method, g.apiBase(repo)+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", g.authHeader(cred))
	req.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

// actionsPage reads one Actions page through the forge's paginated request.
func (g *githubForge) actionsPage(repo Repo, cred Credential) githubPageFunc {
	return func(ctx context.Context, path string, out any) (string, error) {
		return g.factoryPage(ctx, repo, path, cred, out)
	}
}

func (g *githubForge) ListPRs(ctx context.Context, repo Repo, q PRQuery, cred Credential) ([]PRInfo, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/pulls?state=open&per_page=100&sort=updated&direction=desc", nil, cred)
	if err != nil {
		return nil, err
	}
	var resp []githubPR
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return nil, err
	}
	prs := make([]PRInfo, 0, len(resp))
	for _, p := range resp {
		prs = append(prs, p.info())
	}
	return filterPRs(prs, q), nil
}

func (g *githubForge) GetPR(ctx context.Context, repo Repo, number int, cred Credential) (PRInfo, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return PRInfo{}, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/pulls/"+strconv.Itoa(number), nil, cred)
	if err != nil {
		return PRInfo{}, err
	}
	var resp githubPR
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return PRInfo{}, err
	}
	return resp.info(), nil
}

func (g *githubForge) PostReview(ctx context.Context, repo Repo, number int, review Review, cred Credential) (string, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return "", err
	}
	type comment struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Side string `json:"side"`
		Body string `json:"body"`
	}
	comments := make([]comment, 0, len(review.Comments))
	for _, c := range review.Comments {
		comments = append(comments, comment{Path: c.Path, Line: c.Line, Side: "RIGHT", Body: c.Body})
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

func (g *githubForge) ListFailedChecks(ctx context.Context, repo Repo, ref string, cred Credential) ([]CheckInfo, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/commits/"+url.PathEscape(ref)+"/check-runs?per_page=100", nil, cred)
	if err != nil {
		return nil, err
	}
	var resp struct {
		CheckRuns []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
			HTMLURL    string `json:"html_url"`
			DetailsURL string `json:"details_url"`
		} `json:"check_runs"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		if githubChecksRefused(err) && githubActionsReadable(repo) {
			runs, aerr := githubActionsRuns(ctx, g.actionsPage(repo, cred), "/repos/"+owner+"/"+name, ref)
			if aerr != nil {
				return nil, aerr
			}
			var out []CheckInfo
			for _, r := range newestActionsRunPerName(runs) {
				if r.Conclusion != "failure" {
					continue
				}
				ci := CheckInfo{ID: r.ID, Name: r.Name, Conclusion: r.Conclusion, URL: r.URL, Ref: ref}
				if m := githubJobRe.FindStringSubmatch(r.URL); m != nil {
					ci.JobID, _ = strconv.ParseInt(m[1], 10, 64)
				}
				out = append(out, ci)
			}
			return out, nil
		}
		return nil, err
	}
	var out []CheckInfo
	for _, c := range resp.CheckRuns {
		if c.Conclusion != "failure" {
			continue
		}
		ci := CheckInfo{ID: c.ID, Name: c.Name, Conclusion: c.Conclusion, URL: c.HTMLURL, Ref: ref}
		if m := githubJobRe.FindStringSubmatch(c.DetailsURL); m != nil {
			ci.JobID, _ = strconv.ParseInt(m[1], 10, 64)
		}
		out = append(out, ci)
	}
	return out, nil
}

// ListChecks returns every check run on ref, whatever its state.
func (g *githubForge) ListChecks(ctx context.Context, repo Repo, ref string, cred Credential) ([]contract.PullCheck, error) {
	if err := checksAvailable(cred); err != nil {
		return nil, err
	}
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/commits/"+url.PathEscape(ref)+"/check-runs?per_page=100", nil, cred)
	if err != nil {
		return nil, err
	}
	var resp struct {
		CheckRuns []struct {
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			HTMLURL    string `json:"html_url"`
			DetailsURL string `json:"details_url"`
		} `json:"check_runs"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		if githubChecksRefused(err) && githubActionsReadable(repo) {
			runs, aerr := githubActionsRuns(ctx, g.actionsPage(repo, cred), "/repos/"+owner+"/"+name, ref)
			if aerr != nil {
				return nil, aerr
			}
			out := make([]contract.PullCheck, 0, len(runs))
			for _, r := range newestActionsRunPerName(runs) {
				out = append(out, contract.PullCheck{Name: r.Name, State: githubCheckState(r.Status, r.Conclusion), URL: r.URL})
			}
			sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
			return out, nil
		}
		return nil, err
	}
	out := make([]contract.PullCheck, 0, len(resp.CheckRuns))
	for _, c := range resp.CheckRuns {
		url := c.HTMLURL
		if url == "" {
			url = c.DetailsURL
		}
		out = append(out, contract.PullCheck{Name: c.Name, State: githubCheckState(c.Status, c.Conclusion), URL: url})
	}
	// The API's order follows when a run started; the index shows the checks
	// by name, so a poll that returns them in another order is no change.
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// githubCheckState maps a check run's status and conclusion to a check state.
// A completed run is decided by its conclusion. A conclusion that neither
// passes nor fails — a neutral run, a skipped one, or one the contract does not
// name — is not reported as a failure.
func githubCheckState(status, conclusion string) contract.CheckState {
	if status != "completed" {
		if status == "in_progress" {
			return contract.CheckRunning
		}
		return contract.CheckPending
	}
	switch conclusion {
	case "success", "neutral", "skipped":
		return contract.CheckPassed
	case "failure", "timed_out", "cancelled", "action_required", "startup_failure", "stale":
		return contract.CheckFailed
	default:
		return contract.CheckPending
	}
}

func (g *githubForge) CheckLog(ctx context.Context, repo Repo, check CheckInfo, cred Credential) (string, error) {
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return "", err
	}
	if check.JobID != 0 {
		req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/actions/jobs/"+strconv.FormatInt(check.JobID, 10)+"/logs", nil, cred)
		if err != nil {
			return "", err
		}
		// The API answers with a redirect to a signed log URL. The client
		// follows it and drops the Authorization header across hosts.
		return doTail(ctx, g.client, req, checkLogLimit)
	}
	req, err := g.newRequest(repo, "GET", "/repos/"+owner+"/"+name+"/check-runs/"+strconv.FormatInt(check.ID, 10), nil, cred)
	if err != nil {
		return "", err
	}
	var resp struct {
		Output struct {
			Title   string `json:"title"`
			Summary string `json:"summary"`
			Text    string `json:"text"`
		} `json:"output"`
	}
	if err := doJSON(ctx, g.client, req, &resp); err != nil {
		return "", err
	}
	text := resp.Output.Text
	if text == "" {
		text = strings.TrimSpace(resp.Output.Title + "\n" + resp.Output.Summary)
	}
	return tailString(text, checkLogLimit), nil
}

// doTail performs one call and returns the last limit bytes of a plain
// text body. Errors carry the status only, as doJSON's do.
func doTail(ctx context.Context, client *http.Client, req *http.Request, limit int) (string, error) {
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return "", fmt.Errorf("forge API call: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", forgeAPIErrorFrom(resp, "")
	}
	// Keep a rolling window rather than the whole log in memory.
	buf := make([]byte, 0, limit)
	chunk := make([]byte, 32<<10)
	for {
		n, rerr := resp.Body.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if len(buf) > 2*limit {
			buf = append(buf[:0], buf[len(buf)-limit:]...)
		}
		if rerr != nil {
			if rerr != io.EOF {
				return "", fmt.Errorf("read forge response: %w", rerr)
			}
			break
		}
	}
	return tailString(string(buf), limit), nil
}
