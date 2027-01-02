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
	"strconv"
	"strings"
	"time"
)

// FactoryCapabilities reports every operation the factory can ask for. GitHub
// performs them all, so the report is the whole list with no reasons attached.
func (g *githubForge) FactoryCapabilities(context.Context, Repo, Credential) ([]FactoryForgeCapability, error) {
	report := make([]FactoryForgeCapability, 0, len(FactoryForgeOperations))
	for _, op := range FactoryForgeOperations {
		report = append(report, FactoryForgeCapability{Operation: op, Supported: true})
	}
	return report, nil
}

// factoryPage follows only same-origin pagination, so credentials cannot leak via Link.
func (g *githubForge) factoryPage(ctx context.Context, repo Repo, path string, cred Credential, out any) (string, error) {
	req, err := g.newRequest(repo, "GET", path, nil, cred)
	if err != nil {
		return "", err
	}
	resp, err := g.client.Do(req.WithContext(ctx))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(body, &apiErr)
		return "", forgeAPIErrorFrom(resp, apiErr.Message)
	}
	if err = json.Unmarshal(body, out); err != nil {
		return "", fmt.Errorf("decode factory evidence: %w", err)
	}
	for _, link := range strings.Split(resp.Header.Get("Link"), ",") {
		parts := strings.Split(link, ";")
		if len(parts) < 2 || !strings.Contains(strings.Join(parts[1:], ";"), `rel="next"`) {
			continue
		}
		u, err := url.Parse(strings.Trim(strings.TrimSpace(parts[0]), "<>"))
		if err != nil {
			return "", err
		}
		u = req.URL.ResolveReference(u)
		base, _ := url.Parse(g.apiBase(repo))
		if u.Scheme != base.Scheme || u.Host != base.Host || !strings.HasPrefix(u.Path, strings.TrimSuffix(base.Path, "/")+"/") {
			return "", fmt.Errorf("unsafe factory pagination URL")
		}
		return strings.TrimPrefix(u.String(), strings.TrimSuffix(g.apiBase(repo), "/")), nil
	}
	return "", nil
}
func factoryRepoPath(repo Repo) (string, error) {
	o, n, e := parseOwnerRepo(repo.URL)
	return "/repos/" + url.PathEscape(o) + "/" + url.PathEscape(n), e
}

type factoryRun struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	SHA        string     `json:"head_sha"`
	Status     string     `json:"status"`
	Conclusion string     `json:"conclusion"`
	URL        string     `json:"details_url"`
	Started    time.Time  `json:"started_at"`
	Completed  *time.Time `json:"completed_at"`
	App        struct {
		ID int64 `json:"id"`
	} `json:"app"`
	// PullRequests are the pull requests GitHub associates with the check run:
	// a pull_request run carries one, and its base is the base the run merged
	// with when the run's event fired (design D6, fresh-ci-run). A push run
	// carries none, so what it tested cannot be said.
	PullRequests []struct {
		Number int `json:"number"`
		Base   struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		} `json:"base"`
	} `json:"pull_requests"`
}

// factoryRunBase answers the base a pull_request run merged the item's head
// with, or "" when the run is not a pull_request run and GitHub cannot say.
func (r factoryRun) factoryRunBase() string {
	for _, p := range r.PullRequests {
		if p.Number > 0 && p.Base.SHA != "" {
			return p.Base.SHA
		}
	}
	return ""
}

// checkRuns reads a commit's check runs. When GitHub refuses them to a personal
// access token on github.com, it reads the commit's Actions jobs in their place
// and returns the refusal wrapped with errGitHubChecksRefused, so a caller knows
// which checks are missing and can stop on one another app reports.
func (g *githubForge) checkRuns(ctx context.Context, repo Repo, root, sha string, cred Credential) (runs []factoryRun, refused error, err error) {
	path := root + "/commits/" + url.PathEscape(sha) + "/check-runs?per_page=100&filter=all"
	visited := map[string]bool{}
	pages := 0
	count, total := 0, 0
	for path != "" {
		if visited[path] {
			return nil, nil, fmt.Errorf("pagination cycle")
		}
		visited[path] = true
		pages++
		var page struct {
			Total int          `json:"total_count"`
			Runs  []factoryRun `json:"check_runs"`
		}
		next, e := g.factoryPage(ctx, repo, path, cred, &page)
		if e != nil {
			if pages == 1 && githubChecksRefused(e) && githubActionsReadable(repo) {
				actions, aerr := githubActionsRuns(ctx, func(ctx context.Context, p string, out any) (string, error) {
					return g.factoryPage(ctx, repo, p, cred, out)
				}, root, sha)
				if aerr != nil {
					return nil, nil, aerr
				}
				return actions, fmt.Errorf("%w: %w", errGitHubChecksRefused, e), nil
			}
			return nil, nil, e
		}
		if page.Runs == nil {
			return nil, nil, fmt.Errorf("missing check_runs evidence")
		}
		count += len(page.Runs)
		if page.Total > total {
			total = page.Total
		}
		runs = append(runs, page.Runs...)
		path = next
	}
	if count < total {
		return nil, nil, fmt.Errorf("truncated check runs: got %d of %d", count, total)
	}
	return runs, nil, nil
}

func (g *githubForge) ObserveFactoryCI(ctx context.Context, repo Repo, sha string, cred Credential) (FactoryCI, error) {
	ci := FactoryCI{HeadSHA: sha, ObservedAt: time.Now().UTC()}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return ci, err
	}
	if sha == "" {
		return ci, fmt.Errorf("missing head SHA")
	}
	rawRuns, refused, err := g.checkRuns(ctx, repo, root, sha, cred)
	if err != nil {
		return ci, err
	}
	ci.ChecksRefused = refused
	runs := map[FactoryCheckKey]factoryRun{}
	for _, r := range rawRuns {
		k := FactoryCheckKey{Kind: "check_run", Name: r.Name, AppID: r.App.ID}
		old, ok := runs[k]
		// Check run IDs reflect creation order; a queued retry may not have started_at yet.
		if !ok || r.ID > old.ID {
			runs[k] = r
		}
	}
	for k, r := range runs {
		c := FactoryCheck{Key: k, ID: strconv.FormatInt(r.ID, 10), SHA: r.SHA, Status: r.Status, Conclusion: r.Conclusion, URL: r.URL, ObservedAt: ci.ObservedAt, CompletedAt: r.Completed, RunBase: r.factoryRunBase()}
		if r.Status == "completed" && r.Conclusion == "failure" {
			check := CheckInfo{ID: r.ID, Name: r.Name, Conclusion: r.Conclusion, URL: r.URL, Ref: sha}
			if m := githubJobRe.FindStringSubmatch(r.URL); len(m) > 1 {
				check.JobID, _ = strconv.ParseInt(m[1], 10, 64)
			}
			log, e := g.CheckLog(ctx, repo, check, cred)
			if e != nil {
				return ci, e
			}
			c.LogTail = log
		}
		ci.Checks = append(ci.Checks, c)
	}
	type status struct {
		ID          int64     `json:"id"`
		Context     string    `json:"context"`
		State       string    `json:"state"`
		Description string    `json:"description"`
		URL         string    `json:"target_url"`
		Created     time.Time `json:"created_at"`
	}
	statuses := map[string]status{}
	path := root + "/commits/" + url.PathEscape(sha) + "/statuses?per_page=100"
	visited := map[string]bool{}
	for path != "" {
		if visited[path] {
			return ci, fmt.Errorf("pagination cycle")
		}
		visited[path] = true
		var page []status
		next, e := g.factoryPage(ctx, repo, path, cred, &page)
		if e != nil {
			return ci, e
		}
		if page == nil {
			return ci, fmt.Errorf("missing commit status evidence")
		}
		for _, s := range page {
			old, ok := statuses[s.Context]
			if !ok || s.Created.After(old.Created) || (s.Created.Equal(old.Created) && s.ID > old.ID) {
				statuses[s.Context] = s
			}
		}
		path = next
	}
	for name, s := range statuses {
		state := "completed"
		conclusion := s.State
		if s.State == "pending" {
			state = "pending"
			conclusion = ""
		}
		check := FactoryCheck{Key: FactoryCheckKey{Kind: "commit_status", Name: name}, ID: strconv.FormatInt(s.ID, 10), SHA: sha, Status: state, Conclusion: conclusion, URL: s.URL, ObservedAt: ci.ObservedAt}
		if !s.Created.IsZero() {
			created := s.Created
			check.StartedAt = &created
		}
		if awaits := factoryStatusAwaits(s.State, s.Description); awaits != "" {
			check.Status, check.Conclusion, check.Awaits = "pending", "", awaits
		}
		ci.Checks = append(ci.Checks, check)
	}
	factorySortChecks(ci.Checks)
	ci.Complete = true
	return ci, nil
}

type factoryGitHubPR struct {
	Number   int        `json:"number"`
	URL      string     `json:"html_url"`
	Node     string     `json:"node_id"`
	State    string     `json:"state"`
	Merged   bool       `json:"merged"`
	MergedAt *time.Time `json:"merged_at"`
	Draft    bool       `json:"draft"`
	// Additions and Deletions are the pull request's size in lines. A single
	// read carries them; a list does not.
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	// Mergeable and MergeableState are what GitHub computed about merging the
	// pull request into its base. GitHub computes them lazily, so Mergeable is
	// null until it has; a single-pull-request read carries them and a list does
	// not.
	Mergeable      *bool  `json:"mergeable"`
	MergeableState string `json:"mergeable_state"`
	Head           struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"base"`
}

func (p factoryGitHubPR) factory() FactoryPR {
	state := p.State
	if p.Merged || p.MergedAt != nil {
		state = "merged"
	}
	// GitHub's node id is its own stable identity for the pull request, so it
	// is both the forge id the factory keys on and the node id its GraphQL
	// draft mutation is asked for.
	return FactoryPR{Number: p.Number, URL: p.URL, NodeID: p.Node, ForgeID: p.Node, State: state, Draft: p.Draft, HeadRef: p.Head.Ref, HeadSHA: p.Head.SHA, BaseRef: p.Base.Ref, BaseSHA: p.Base.SHA, Additions: p.Additions, Deletions: p.Deletions}
}

// mergeability maps GitHub's answer onto the three the factory acts on.
// Conflicts are "conflicting" and a pull request GitHub says can merge is
// "clean", whatever else keeps it from merging (checks, reviews, a stale
// branch). A null, which is GitHub saying it has not computed it yet, is
// "unknown": waiting is the right answer to that, and a repair is not.
func (p factoryGitHubPR) mergeability() string {
	switch {
	case p.MergeableState == "dirty", p.Mergeable != nil && !*p.Mergeable:
		return "conflicting"
	case p.Mergeable != nil && *p.Mergeable:
		return "clean"
	default:
		return "unknown"
	}
}
func (g *githubForge) FindFactoryPR(ctx context.Context, repo Repo, head, base string, cred Credential) (*FactoryPR, error) {
	root, err := factoryRepoPath(repo)
	if err != nil {
		return nil, err
	}
	owner, _, _ := parseOwnerRepo(repo.URL)
	path := root + "/pulls?state=all&per_page=100&head=" + url.QueryEscape(owner+":"+head) + "&base=" + url.QueryEscape(base)
	var found *FactoryPR
	seen := map[string]bool{}
	for path != "" {
		if seen[path] {
			return nil, fmt.Errorf("pagination cycle")
		}
		seen[path] = true
		var page []factoryGitHubPR
		next, e := g.factoryPage(ctx, repo, path, cred, &page)
		if e != nil {
			return nil, e
		}
		for _, p := range page {
			if p.Head.Ref != head || p.Base.Ref != base {
				continue
			}
			if p.Head.Repo.FullName != "" && !strings.EqualFold(p.Head.Repo.FullName, strings.TrimPrefix(root, "/repos/")) {
				continue
			}
			if found != nil {
				return nil, fmt.Errorf("ambiguous factory PR for %s", head)
			}
			v := p.factory()
			found = &v
		}
		path = next
	}
	return found, nil
}

// BranchPRs lists the pull requests from head in this repository, in every
// state, newest first, at most 10. It asks GitHub once, filtered by owner and
// head branch, and keeps only the pull requests whose head repository is this
// one.
func (g *githubForge) BranchPRs(ctx context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error) {
	head = strings.TrimSpace(head)
	if head == "" {
		return nil, fmt.Errorf("github: listing pull requests needs a branch")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return nil, err
	}
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	path := root + "/pulls?state=all&sort=updated&direction=desc&per_page=30&head=" + url.QueryEscape(owner+":"+head)
	var page []factoryGitHubPR
	if _, err := g.factoryPage(ctx, repo, path, cred, &page); err != nil {
		return nil, err
	}
	fullName := owner + "/" + name
	out := make([]FactoryPR, 0, 10)
	for _, p := range page {
		if p.Head.Ref != head {
			continue
		}
		if p.Head.Repo.FullName != "" && !strings.EqualFold(p.Head.Repo.FullName, fullName) {
			continue
		}
		out = append(out, p.factory())
		if len(out) >= 10 {
			break
		}
	}
	factoryNewestPRsFirst(out)
	return out, nil
}

func (g *githubForge) GetFactoryPR(ctx context.Context, repo Repo, number int, cred Credential) (FactoryPR, error) {
	root, err := factoryRepoPath(repo)
	if err != nil {
		return FactoryPR{}, err
	}
	var p factoryGitHubPR
	_, err = g.factoryPage(ctx, repo, root+"/pulls/"+strconv.Itoa(number), cred, &p)
	if err != nil {
		return FactoryPR{}, err
	}
	if p.Number != number || p.Node == "" {
		return FactoryPR{}, fmt.Errorf("incomplete factory PR response")
	}
	pr := p.factory()
	pr.Mergeable = p.mergeability()
	return pr, nil
}
func (g *githubForge) SetFactoryDraft(ctx context.Context, repo Repo, pr FactoryPR, draft bool, cred Credential) error {
	if pr.NodeID == "" {
		return fmt.Errorf("factory PR node ID required")
	}
	mutation := "markPullRequestReadyForReview"
	if draft {
		mutation = "convertPullRequestToDraft"
	}
	payload, _ := json.Marshal(map[string]any{"query": "mutation($id: ID!) { mutation: " + mutation + "(input:{pullRequestId:$id}) { pullRequest { id isDraft } } }", "variables": map[string]string{"id": pr.NodeID}})
	// Enterprise REST roots end in /api/v3; their GraphQL endpoint is /api/graphql.
	endpoint := "/graphql"
	apiRepo := repo
	if strings.HasSuffix(g.apiBase(repo), "/api/v3") {
		apiRepo.APIBase = strings.TrimSuffix(g.apiBase(repo), "/v3")
		endpoint = "/graphql"
	}
	req, err := g.newRequest(apiRepo, "POST", endpoint, bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var response struct {
		Data struct {
			Mutation *struct {
				PR *struct {
					ID    string `json:"id"`
					Draft bool   `json:"isDraft"`
				} `json:"pullRequest"`
			} `json:"mutation"`
		} `json:"data"`
		Errors []json.RawMessage `json:"errors"`
	}
	if err = doJSON(ctx, g.client, req, &response); err != nil {
		return err
	}
	if len(response.Errors) > 0 || response.Data.Mutation == nil || response.Data.Mutation.PR == nil {
		return fmt.Errorf("GitHub draft mutation failed or returned no confirmation")
	}
	if response.Data.Mutation.PR.ID != pr.NodeID || response.Data.Mutation.PR.Draft != draft {
		return fmt.Errorf("GitHub draft mutation returned mismatched PR confirmation")
	}
	return nil
}

// UpdateFactoryPRDescription writes the composed description and confirms the
// response names the pull request it was asked to update.
func (g *githubForge) UpdateFactoryPRDescription(ctx context.Context, repo Repo, number int, body string, cred Credential) error {
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "PATCH", root+"/pulls/"+strconv.Itoa(number), bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var p factoryGitHubPR
	if err = doJSON(ctx, g.client, req, &p); err != nil {
		return err
	}
	if p.Number != number {
		return fmt.Errorf("GitHub description update returned mismatched pull request confirmation")
	}
	return nil
}

// SetFactoryPRBase moves the pull request onto another base branch, which is
// what a dependent's delivery pull request needs once the need it was built on
// has merged (spec §4.5). The response is read back and checked: a forge that
// answered with a different branch, or with no pull request at all, did not
// retarget anything.
// CloseFactoryPR comments the person's reason on the pull request and closes
// it, then confirms the response names the pull request it was asked to close
// (factory pause and close D3).
func (g *githubForge) CloseFactoryPR(ctx context.Context, repo Repo, number int, comment string, cred Credential) error {
	if number <= 0 {
		return fmt.Errorf("GitHub close requires a pull request number")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	if text := strings.TrimSpace(comment); text != "" {
		payload, err := json.Marshal(map[string]string{"body": text})
		if err != nil {
			return err
		}
		req, err := g.newRequest(repo, "POST", root+"/issues/"+strconv.Itoa(number)+"/comments", bytes.NewReader(payload), cred)
		if err != nil {
			return err
		}
		var c struct {
			ID int `json:"id"`
		}
		if err := doJSON(ctx, g.client, req, &c); err != nil {
			return err
		}
	}
	payload, err := json.Marshal(map[string]string{"state": "closed"})
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "PATCH", root+"/pulls/"+strconv.Itoa(number), bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var p factoryGitHubPR
	if err := doJSON(ctx, g.client, req, &p); err != nil {
		return err
	}
	if p.Number != number {
		return fmt.Errorf("GitHub close returned mismatched pull request confirmation")
	}
	return nil
}

func (g *githubForge) SetFactoryPRBase(ctx context.Context, repo Repo, number int, base string, cred Credential) error {
	if number <= 0 || strings.TrimSpace(base) == "" {
		return fmt.Errorf("incomplete factory retarget request")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{"base": base})
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "PATCH", root+"/pulls/"+strconv.Itoa(number), bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var p factoryGitHubPR
	if err = doJSON(ctx, g.client, req, &p); err != nil {
		return err
	}
	if p.Number != number || p.Base.Ref != base {
		return fmt.Errorf("GitHub retarget returned mismatched pull request confirmation")
	}
	return nil
}

// ReRunFactoryCheck asks GitHub to re-run a failed check's failed jobs: the
// Actions rerun-failed-jobs endpoint when the check's link names a workflow
// run, and the check-run re-request endpoint when all the check carries is its
// own id. A check that carries neither cannot be re-run, and says so rather
// than pretending it was (design D6).
func (g *githubForge) ReRunFactoryCheck(ctx context.Context, repo Repo, check CheckInfo, cred Credential) error {
	if strings.TrimSpace(check.Name) == "" {
		return fmt.Errorf("incomplete factory check re-run request")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	if m := githubRunRe.FindStringSubmatch(check.URL); len(m) > 1 {
		req, err := g.newRequest(repo, "POST", root+"/actions/runs/"+m[1]+"/rerun-failed-jobs", nil, cred)
		if err != nil {
			return err
		}
		return githubRerunError(doJSON(ctx, g.client, req, nil))
	}
	if check.ID > 0 {
		req, err := g.newRequest(repo, "POST", root+"/check-runs/"+strconv.FormatInt(check.ID, 10)+"/rerequest", nil, cred)
		if err != nil {
			return err
		}
		return githubRerunError(doJSON(ctx, g.client, req, nil))
	}
	return fmt.Errorf("%w: check %q carries no run to re-run", ErrFactoryCheckReRunUnsupported, check.Name)
}

// githubRerunError reads GitHub's answer to a re-run request. A 403 that says
// the workflow is already running is the run still being in progress, which
// ends by itself: it is ErrFactoryCheckReRunDeferred and not a failure.
func githubRerunError(err error) error {
	var fae *forgeAPIError
	if errors.As(err, &fae) && fae.statusCode == http.StatusForbidden && strings.Contains(strings.ToLower(fae.message), "already running") {
		return fmt.Errorf("%w: %v", ErrFactoryCheckReRunDeferred, err)
	}
	return err
}

// FreshFactoryCheck asks GitHub for a fresh CI run of the pull request's head
// merged with the target branch as it is now: a re-run would test the merge
// GitHub made when the run's event fired, which is the older target that failed
// (design D6, fresh-ci-run). It is the pull request branch update GitHub
// offers — merging the target into the head when it merges cleanly — which is
// what the item's next round would have to do anyway: the merge commit it
// pushes is a synchronize event, and a new pull_request run tests it against
// the target as it is now.
//
// GitHub answers 202 and pushes the merge seconds later, so the pull request is
// read until its head moves: within that wait the answer is the moved head, and
// if it has not appeared yet the answer is Pending — the request was accepted,
// so the fresh run was asked for even though its head is late. A branch GitHub
// refuses to update (422) is a conflict the factory repairs itself, so it is
// ErrFactoryCheckFreshUnsupported and the item goes back as it always did. A
// 409 says another update is in progress, which is transient: it is left
// uncertain so the next pass asks again, not skipped for the round.
func (g *githubForge) FreshFactoryCheck(ctx context.Context, repo Repo, pr FactoryPR, check CheckInfo, cred Credential) (FactoryFreshRun, error) {
	if pr.Number <= 0 || pr.HeadSHA == "" {
		return FactoryFreshRun{}, fmt.Errorf("incomplete factory fresh run request")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return FactoryFreshRun{}, err
	}
	payload, err := json.Marshal(map[string]string{"expected_head_sha": pr.HeadSHA})
	if err != nil {
		return FactoryFreshRun{}, err
	}
	req, err := g.newRequest(repo, "PUT", root+"/pulls/"+strconv.Itoa(pr.Number)+"/update-branch", bytes.NewReader(payload), cred)
	if err != nil {
		return FactoryFreshRun{}, err
	}
	if err = doJSON(ctx, g.client, req, nil); err != nil {
		var fae *forgeAPIError
		if errors.As(err, &fae) && fae.statusCode == http.StatusUnprocessableEntity {
			// GitHub would not update the branch: it conflicts with its
			// target, so nothing fresh was asked for. A 409 (another update in
			// progress) is transient and is returned as it is, so the item
			// leaves the round uncertain rather than skipped.
			return FactoryFreshRun{}, fmt.Errorf("%w: %v", ErrFactoryCheckFreshUnsupported, err)
		}
		return FactoryFreshRun{}, err
	}
	return g.awaitFreshHead(ctx, repo, pr, cred), nil
}

const (
	// factoryFreshHeadPollInterval is how often the pull request is read while
	// GitHub finishes pushing the merge update-branch accepted.
	factoryFreshHeadPollInterval = 2 * time.Second
	// factoryFreshHeadPollTimeout bounds that wait.
	factoryFreshHeadPollTimeout = 20 * time.Second
)

// factoryFreshWaitKey is the context key carrying the wait used between reads
// of a pull request whose fresh run's head is on its way. A test injects a wait
// that returns at once through it, so the wait takes no time.
type factoryFreshWaitKey struct{}

// freshRunPoll waits d between reads of a pull request whose fresh run's head
// has not appeared, or returns when the context ends.
func freshRunPoll(ctx context.Context, d time.Duration) error {
	if wait, ok := ctx.Value(factoryFreshWaitKey{}).(func(context.Context, time.Duration) error); ok && wait != nil {
		return wait(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// awaitFreshHead reads the pull request until its head moves from pr.HeadSHA:
// at once, then every two seconds, for at most twenty seconds. GitHub accepts
// update-branch and pushes the merge later, so a head that has not appeared
// within the wait is Pending, not a fresh run that was never asked for. A read
// that fails during the wait is pending too: the request was accepted.
func (g *githubForge) awaitFreshHead(ctx context.Context, repo Repo, pr FactoryPR, cred Credential) FactoryFreshRun {
	base := ""
	waited := time.Duration(0)
	for {
		p, err := g.GetFactoryPR(ctx, repo, pr.Number, cred)
		if err != nil {
			return FactoryFreshRun{BaseSHA: base, Pending: true}
		}
		base = p.BaseSHA
		if p.HeadSHA != "" && p.HeadSHA != pr.HeadSHA {
			return FactoryFreshRun{HeadSHA: p.HeadSHA, BaseSHA: p.BaseSHA}
		}
		if waited >= factoryFreshHeadPollTimeout {
			return FactoryFreshRun{BaseSHA: base, Pending: true}
		}
		if err := freshRunPoll(ctx, factoryFreshHeadPollInterval); err != nil {
			return FactoryFreshRun{BaseSHA: base, Pending: true}
		}
		waited += factoryFreshHeadPollInterval
	}
}

// ReadFactoryCheck reads one check's conclusion on a commit that is not the
// item's head — the target branch's current head — without fetching its log.
// A check with no report on the commit answers found=false, and a report that
// has not concluded answers an empty conclusion: only a completed failure is
// read as the target branch sharing the failure (design D6).
func (g *githubForge) ReadFactoryCheck(ctx context.Context, repo Repo, sha string, key FactoryCheckKey, cred Credential) (string, bool, error) {
	if strings.TrimSpace(sha) == "" {
		return "", false, fmt.Errorf("missing head SHA")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return "", false, err
	}
	if key.Kind == "commit_status" {
		type status struct {
			ID          int64     `json:"id"`
			Context     string    `json:"context"`
			State       string    `json:"state"`
			Description string    `json:"description"`
			Created     time.Time `json:"created_at"`
		}
		newest, found := status{}, false
		path := root + "/commits/" + url.PathEscape(sha) + "/statuses?per_page=100"
		visited := map[string]bool{}
		for path != "" {
			if visited[path] {
				return "", false, fmt.Errorf("pagination cycle")
			}
			visited[path] = true
			var page []status
			next, e := g.factoryPage(ctx, repo, path, cred, &page)
			if e != nil {
				return "", false, e
			}
			if page == nil {
				return "", false, fmt.Errorf("missing commit status evidence")
			}
			for _, s := range page {
				if s.Context != key.Name {
					continue
				}
				if !found || s.Created.After(newest.Created) || (s.Created.Equal(newest.Created) && s.ID > newest.ID) {
					newest, found = s, true
				}
			}
			path = next
		}
		if !found {
			return "", false, nil
		}
		if factoryStatusAwaits(newest.State, newest.Description) != "" {
			return "", true, nil
		}
		switch newest.State {
		case "success", "warning":
			return "success", true, nil
		case "failure", "error":
			return "failure", true, nil
		default:
			return "", true, nil
		}
	}
	rawRuns, _, err := g.checkRuns(ctx, repo, root, sha, cred)
	if err != nil {
		return "", false, err
	}
	newest, found := factoryRun{}, false
	for _, r := range rawRuns {
		if r.Name != key.Name || r.App.ID != key.AppID {
			continue
		}
		if !found || r.ID > newest.ID {
			newest, found = r, true
		}
	}
	if !found {
		return "", false, nil
	}
	if newest.Status != "completed" {
		return "", true, nil
	}
	return newest.Conclusion, true, nil
}

// DeleteFactoryBranch removes a branch from the repository, which is how the
// integration branch a stack no longer stands on is retired once its last need
// has merged (spec §4.5). A branch GitHub no longer holds is the wanted state,
// not a failure: the caller only needs it gone.
func (g *githubForge) DeleteFactoryBranch(ctx context.Context, repo Repo, branch string, cred Credential) error {
	if strings.TrimSpace(branch) == "" {
		return fmt.Errorf("factory branch delete requires a branch name")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "DELETE", root+"/git/refs/heads/"+branch, nil, cred)
	if err != nil {
		return err
	}
	if err = doJSON(ctx, g.client, req, nil); err != nil {
		var apiErr *forgeAPIError
		if errors.As(err, &apiErr) && apiErr.statusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	return nil
}

// factoryMergeMatches reports whether pr is still the reviewed pull request:
// the same forge identity, at the same head, merging into the same base.
func factoryMergeMatches(pr FactoryPR, req FactoryPRMergeRequest) bool {
	return factoryForgeID(pr) == req.MergeRequestID() && pr.HeadSHA == req.HeadSHA && pr.BaseRef == req.BaseRef
}

// MergeFactoryPR asks GitHub to merge an explicitly reviewed pull request.
//
// It issues at most one merge mutation and never retries it. The reviewed
// identity is re-read before the write so a review that no longer describes
// the pull request is refused rather than merged, and the outcome is proven by
// a read afterwards: the response body alone never counts as success, and a
// timeout after the request was sent is not proof of failure.
func (g *githubForge) MergeFactoryPR(ctx context.Context, repo Repo, req FactoryPRMergeRequest, cred Credential) error {
	switch req.Strategy {
	case "merge", "squash", "rebase":
	default:
		return fmt.Errorf("unsupported merge strategy %q", req.Strategy)
	}
	if req.Number <= 0 || req.MergeRequestID() == "" || req.HeadSHA == "" || req.BaseRef == "" {
		return fmt.Errorf("incomplete factory merge request")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	before, err := g.GetFactoryPR(ctx, repo, req.Number, cred)
	if err != nil {
		return fmt.Errorf("read factory pull request before merge: %w", err)
	}
	if factoryMergeMatches(before, req) && before.State == "merged" {
		// Already merged at the reviewed revision: an external merge, which
		// the coordinator records as provenance rather than repeating.
		return nil
	}
	if !factoryMergeMatches(before, req) {
		return fmt.Errorf("%w: pull request no longer matches the reviewed revision", ErrFactoryMergeRejected)
	}
	if before.State == "closed" {
		return fmt.Errorf("%w: pull request is closed without merging", ErrFactoryMergeRejected)
	}
	payload, err := json.Marshal(map[string]string{"sha": req.HeadSHA, "merge_method": req.Strategy})
	if err != nil {
		return err
	}
	httpReq, err := g.newRequest(repo, "PUT", root+"/pulls/"+strconv.Itoa(req.Number)+"/merge", bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var response struct {
		Merged bool   `json:"merged"`
		SHA    string `json:"sha"`
	}
	if err = doJSON(ctx, g.client, httpReq, &response); err != nil {
		var apiErr *forgeAPIError
		if errors.As(err, &apiErr) && apiErr.statusCode >= 400 && apiErr.statusCode < 500 {
			return fmt.Errorf("%w: %w", ErrFactoryMergeRejected, err)
		}
		// A 5xx or a dropped connection may have applied the merge anyway, so
		// only the pull request's own state can settle the outcome.
		if after, readErr := g.GetFactoryPR(ctx, repo, req.Number, cred); readErr == nil && factoryMergeMatches(after, req) && after.State == "merged" {
			return nil
		}
		return fmt.Errorf("%w: %w", ErrFactoryMergeUncertain, err)
	}
	after, readErr := g.GetFactoryPR(ctx, repo, req.Number, cred)
	if readErr == nil && factoryMergeMatches(after, req) && after.State == "merged" {
		return nil
	}
	if readErr != nil {
		return fmt.Errorf("%w: %w", ErrFactoryMergeUncertain, readErr)
	}
	if !response.Merged {
		return fmt.Errorf("%w: forge reported no merge and the pull request is not merged", ErrFactoryMergeUncertain)
	}
	return fmt.Errorf("%w: forge reported a merge the pull request does not show", ErrFactoryMergeUncertain)
}
