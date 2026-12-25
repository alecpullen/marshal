package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// githubActionsAppID is the app GitHub Actions reports its check runs as on
// github.com. An Enterprise Server gives its own number, so it is used only there.
const githubActionsAppID = 15368

// errGitHubChecksRefused marks a read of check runs GitHub refused to a personal
// access token. A fine-grained token has no permission for checks.
var errGitHubChecksRefused = errors.New("this token may not read checks")

// errGitHubActionsPageBound tells githubActionsRuns that a page getter stopped
// at its caller's page bound after reading the page into out. The read keeps what
// it has and does not fail its completeness check, so the caller reports the
// truncation in its own terms.
var errGitHubActionsPageBound = errors.New("GitHub Actions page bound reached")

// githubPageFunc reads one page at path into out, and answers the path of the next
// page, or "" when there is none.
type githubPageFunc func(ctx context.Context, path string, out any) (string, error)

// githubChecksRefused reports whether err is that refusal: a 403 whose message says
// the resource is not accessible by a personal access token. A rate limit is also a
// 403, and is never one.
func githubChecksRefused(err error) bool {
	var fae *forgeAPIError
	if !errors.As(err, &fae) || fae.statusCode != http.StatusForbidden {
		return false
	}
	return strings.Contains(strings.ToLower(fae.message), "not accessible by personal access token")
}

// githubActionsReadable reports whether repo is on github.com, where a job stands
// for a check run under githubActionsAppID.
func githubActionsReadable(repo Repo) bool {
	raw := strings.TrimSpace(repo.URL)
	host := ""
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	} else if !strings.Contains(raw, "://") {
		// scp-like form: git@github.com:owner/repo
		rest := raw
		if at := strings.Index(rest, "@"); at >= 0 {
			rest = rest[at+1:]
		}
		if colon := strings.Index(rest, ":"); colon >= 0 {
			host = rest[:colon]
		}
	}
	return strings.EqualFold(host, "github.com")
}

// githubActionsRunsPage is one page of GET /actions/runs.
type githubActionsRunsPage struct {
	Total int                        `json:"total_count"`
	Runs  []githubActionsWorkflowRun `json:"workflow_runs"`
}

// githubActionsJobsPage is one page of GET /actions/runs/{id}/jobs.
type githubActionsJobsPage struct {
	Total int                `json:"total_count"`
	Jobs  []githubActionsJob `json:"jobs"`
}

// githubActionsWorkflowRun is a workflow run as GitHub reports it.
type githubActionsWorkflowRun struct {
	ID      int64  `json:"id"`
	HeadSHA string `json:"head_sha"`
	// PullRequests is the same shape factoryRun carries, so a job copies the
	// run's pull requests and factoryRunBase still answers.
	PullRequests []struct {
		Number int `json:"number"`
		Base   struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"base"`
	} `json:"pull_requests"`
}

// githubActionsJob is one workflow job as GitHub reports it. A job has the same
// id and name as the check run GitHub makes for it.
type githubActionsJob struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	HeadSHA     string     `json:"head_sha"`
	Status      string     `json:"status"`
	Conclusion  string     `json:"conclusion"`
	HTMLURL     string     `json:"html_url"`
	StartedAt   time.Time  `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

// githubActionsRefusedError wraps a refusal from an Actions endpoint so the
// reason names both permissions a fine-grained token has to grant.
func githubActionsRefusedError(err error) error {
	return fmt.Errorf("%w: the token may read neither checks nor GitHub Actions; give it read access to Actions: %w", errGitHubChecksRefused, err)
}

// githubActionsRuns reads the jobs of every workflow run on sha as the check runs
// GitHub makes for them, so a caller keys them as it keys check runs. root is the
// repository's API path.
func githubActionsRuns(ctx context.Context, get githubPageFunc, root, sha string) ([]factoryRun, error) {
	var out []factoryRun
	path := root + "/actions/runs?per_page=100&head_sha=" + url.QueryEscape(sha)
	visited := map[string]bool{}
	count, total := 0, 0
	truncated := false
	for path != "" {
		if visited[path] {
			return nil, fmt.Errorf("pagination cycle")
		}
		visited[path] = true
		var page githubActionsRunsPage
		next, err := get(ctx, path, &page)
		if err != nil {
			if errors.Is(err, errGitHubActionsPageBound) {
				truncated = true
				next = ""
			} else if githubChecksRefused(err) {
				return nil, githubActionsRefusedError(err)
			} else {
				return nil, err
			}
		}
		if page.Runs == nil {
			return nil, fmt.Errorf("missing workflow_runs evidence")
		}
		count += len(page.Runs)
		if page.Total > total {
			total = page.Total
		}
		for _, run := range page.Runs {
			jobs, jobsTruncated, err := githubActionsRunJobs(ctx, get, root, run)
			if err != nil {
				return nil, err
			}
			if jobsTruncated {
				truncated = true
			}
			out = append(out, jobs...)
		}
		path = next
	}
	if !truncated && count < total {
		return nil, fmt.Errorf("truncated workflow runs: got %d of %d", count, total)
	}
	return out, nil
}

// newestActionsRunPerName keeps the newest job id for each name, as the check
// run readers keep the newest check run per name, and sorts them by name.
func newestActionsRunPerName(runs []factoryRun) []factoryRun {
	byName := map[string]factoryRun{}
	for _, r := range runs {
		old, ok := byName[r.Name]
		if !ok || r.ID > old.ID {
			byName[r.Name] = r
		}
	}
	out := make([]factoryRun, 0, len(byName))
	for _, r := range byName {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// githubActionsRunJobs reads every job of one workflow run, as the check runs
// GitHub makes for them.
func githubActionsRunJobs(ctx context.Context, get githubPageFunc, root string, run githubActionsWorkflowRun) ([]factoryRun, bool, error) {
	var out []factoryRun
	path := root + "/actions/runs/" + strconv.FormatInt(run.ID, 10) + "/jobs?per_page=100&filter=latest"
	visited := map[string]bool{}
	count, total := 0, 0
	truncated := false
	for path != "" {
		if visited[path] {
			return nil, false, fmt.Errorf("pagination cycle")
		}
		visited[path] = true
		var page githubActionsJobsPage
		next, err := get(ctx, path, &page)
		if err != nil {
			if errors.Is(err, errGitHubActionsPageBound) {
				truncated = true
				next = ""
			} else if githubChecksRefused(err) {
				return nil, false, githubActionsRefusedError(err)
			} else {
				return nil, false, err
			}
		}
		if page.Jobs == nil {
			return nil, false, fmt.Errorf("missing jobs evidence")
		}
		count += len(page.Jobs)
		if page.Total > total {
			total = page.Total
		}
		for _, job := range page.Jobs {
			r := factoryRun{
				ID:           job.ID,
				Name:         job.Name,
				SHA:          job.HeadSHA,
				Status:       job.Status,
				Conclusion:   job.Conclusion,
				URL:          job.HTMLURL,
				Started:      job.StartedAt,
				Completed:    job.CompletedAt,
				PullRequests: run.PullRequests,
			}
			r.App.ID = githubActionsAppID
			out = append(out, r)
		}
		path = next
	}
	if !truncated && count < total {
		return nil, false, fmt.Errorf("truncated jobs: got %d of %d", count, total)
	}
	return out, truncated, nil
}
