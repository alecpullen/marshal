package bridge

import (
	"context"
	"net/url"
	"strconv"
)

// Forgejo is Gitea's fork: it keeps the /api/v1 shape the Gitea family has, and
// has diverged since — most of all in Actions, where the run and job listings
// and the job logs differ (design finding 3). Both kinds are served by one
// Gitea-family implementation (giteaForge), and this file is the Forgejo part
// of it: the small readers whose endpoints are shaped differently from
// Gitea's. The shared code never guesses at a field, so a divergent endpoint
// is read here or not at all.

const (
	// ForgeProductGitea and ForgeProductForgejo are what a probe can find an
	// instance to be. They are the same words the forge kinds use, so a
	// notice that tells a person which kind to declare needs no translation.
	ForgeProductGitea   = "gitea"
	ForgeProductForgejo = "forgejo"
)

// forgejoProduct reports whether an instance found to be this product should be
// read with Forgejo's readers for an endpoint whose shape differs.
func forgejoProduct(product string) bool {
	return product == ForgeProductForgejo
}

// forgejoActionRun is a run as Forgejo's published description documents it
// (design finding 3). Two fields differ from Gitea's: the head it ran at is
// commit_sha rather than head_sha, and there is no conclusion at all — the run
// carries a single status.
type forgejoActionRun struct {
	ID        int64  `json:"id"`
	CommitSHA string `json:"commit_sha"`
	Status    string `json:"status"`
	HTMLURL   string `json:"html_url"`
}

// forgejoActionJob is a job as Forgejo documents it. Its outcome is status, not
// conclusion, and its head is not reported at all.
type forgejoActionJob struct {
	ID      int64  `json:"id"`
	RunID   int64  `json:"run_id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	HTMLURL string `json:"html_url"`
}

// forgejoActionRuns reads the Actions runs for a head on Forgejo. It shares
// Gitea's wrapper — workflow_runs beside a count — and reads the run's own
// fields through its own type, so a field Forgejo does not serve is never read.
func (g *giteaForge) forgejoActionRuns(ctx context.Context, repo Repo, root, sha string, cred Credential) ([]forgeActionRun, error) {
	var page struct {
		Runs []forgejoActionRun `json:"workflow_runs"`
	}
	if err := g.giteaGet(ctx, repo, root+"/actions/runs?head_sha="+url.QueryEscape(sha), cred, &page); err != nil {
		return nil, err
	}
	out := make([]forgeActionRun, 0, len(page.Runs))
	for _, run := range page.Runs {
		out = append(out, forgeActionRun{ID: run.ID, HeadSHA: run.CommitSHA, HTMLURL: run.HTMLURL})
	}
	return out, nil
}

// forgejoActionJobs reads one run's jobs on Forgejo. Its description answers
// this endpoint with a bare array of jobs, where Gitea wraps the same records
// in a count and a jobs key, so it is decoded as the array it is rather than
// through Gitea's shape (decision 4).
func (g *giteaForge) forgejoActionJobs(ctx context.Context, repo Repo, root string, runID int64, cred Credential) ([]forgeActionJob, error) {
	var jobs []forgejoActionJob
	if err := g.giteaGet(ctx, repo, root+"/actions/runs/"+strconv.FormatInt(runID, 10)+"/jobs", cred, &jobs); err != nil {
		return nil, err
	}
	out := make([]forgeActionJob, 0, len(jobs))
	for _, job := range jobs {
		out = append(out, forgeActionJob{
			ID:      job.ID,
			Name:    job.Name,
			Failed:  forgeJobFailed(job.Status),
			HTMLURL: job.HTMLURL,
		})
	}
	return out, nil
}

// forgeActionRuns reads the Actions runs for a head in whichever product's
// shapes the instance serves.
func (g *giteaForge) forgeActionRuns(ctx context.Context, repo Repo, root, sha string, cred Credential, product string) ([]forgeActionRun, error) {
	if forgejoProduct(product) {
		return g.forgejoActionRuns(ctx, repo, root, sha, cred)
	}
	var runs []giteaActionRun
	if err := g.giteaGet(ctx, repo, root+"/actions/runs?head_sha="+url.QueryEscape(sha), cred, &runsPage{Runs: &runs}); err != nil {
		return nil, err
	}
	out := make([]forgeActionRun, 0, len(runs))
	for _, run := range runs {
		out = append(out, forgeActionRun{ID: run.ID, HeadSHA: run.HeadSHA, HTMLURL: run.HTMLURL})
	}
	return out, nil
}

// forgeActionJobs reads one run's jobs in whichever product's shapes the
// instance serves.
func (g *giteaForge) forgeActionJobs(ctx context.Context, repo Repo, root string, runID int64, cred Credential, product string) ([]forgeActionJob, error) {
	if forgejoProduct(product) {
		return g.forgejoActionJobs(ctx, repo, root, runID, cred)
	}
	var jobs []giteaActionJob
	if err := g.giteaGet(ctx, repo, root+"/actions/runs/"+strconv.FormatInt(runID, 10)+"/jobs", cred, &jobsPage{Jobs: &jobs}); err != nil {
		return nil, err
	}
	out := make([]forgeActionJob, 0, len(jobs))
	for _, job := range jobs {
		out = append(out, forgeActionJob{
			ID:      job.ID,
			Name:    job.Name,
			Failed:  forgeJobFailed(job.Conclusion),
			HTMLURL: job.HTMLURL,
		})
	}
	return out, nil
}

// forgeJobFailed reports whether a job reached an outcome that can be the
// failure a commit status reports. Both products use the same words for it.
func forgeJobFailed(outcome string) bool {
	switch outcome {
	case "failure", "error", "timed_out":
		return true
	}
	return false
}
