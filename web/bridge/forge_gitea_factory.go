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
	"sort"
	"strconv"
	"strings"
	"time"
)

// Gitea's factory lifecycle (design F2–F5). Gitea has no check runs: its CI
// evidence is the head's commit statuses, which Gitea Actions, Forgejo Actions
// and an outside CI all report through. It has no writable draft flag either —
// a work-in-progress title prefix is what makes a pull request a draft — and
// its mergeable is a plain boolean that can read false before the server has
// computed it, so a false is only a conflict once git says so.
//
// Forgejo keeps the same /api/v1 shape (design finding 6), so everything here
// is written against the shared API and nothing in it is Gitea-only: plan 3
// splits the two where they diverge rather than copying this file.

const (
	// giteaPageSize is the page size every list read asks for: Gitea's maximum.
	giteaPageSize = 50
	// giteaMaxPages bounds one list read, so a server that never stops serving
	// full pages cannot turn a read into a hang.
	giteaMaxPages = 200
	// giteaWIPPrefix is what setting a draft prefixes a title with. Gitea
	// recognises WIP: and [WIP] by default (design F3); both are removed when a
	// pull request is marked ready, because either one is how a draft reads.
	giteaWIPPrefix = "WIP:"
	// giteaLogUnavailable is what a failed commit status carries when no job
	// behind it could be found: the description and the link, and the plain
	// statement that there is no log, so a repair prompt says so rather than
	// pretending it had evidence (design F2).
	giteaLogUnavailable = "the job log was unavailable: this instance's Actions API did not report the job behind this status"
	// giteaLogReadFailed is what a failed commit status carries when the
	// Actions API was asked and did not answer — a 5xx, a rate limit, a
	// dropped connection. That is not the same fact as "this instance has no
	// job for the status", and a repair should not be told the first when the
	// second is what happened.
	giteaLogReadFailed = "the job log was unavailable: reading it from this instance's Actions API failed (%s)"
	// giteaLogNotServed is what a failed status carries when the job behind it
	// was found but the instance serves no log for a job: the check names the
	// job's own page, which is the evidence the instance does offer (design
	// F7, decision 4).
	giteaLogNotServed = "the job log was unavailable: this instance's API serves the job's page but not its log"
)

// errGiteaNoStatusJob marks the ordinary absence behind a failed status: no
// Actions job reports the context. A read that failed for another reason is
// not this, and says so instead (giteaLogReason).
var errGiteaNoStatusJob = errors.New("gitea: no Actions job reports the status")

// errGiteaNoActions marks a failed status whose instance serves no Actions reads
// at all, or not the ones that lead to a job: there is nothing to look the log
// up in, which is the degradation design F2 asks for rather than a failure of
// the observation.
var errGiteaNoActions = errors.New("gitea: this instance's API offers no Actions read behind the status")

// errGiteaLogNotServed marks a failed status whose job was found on an instance
// that serves the job's page but no log for it: the check carries the link and
// says plainly that the log itself is absent (design F7, decision 4).
var errGiteaLogNotServed = errors.New("gitea: this instance's API serves no job log")

// giteaWorkInProgressPrefixes are the title prefixes that make a pull request a
// draft, in the order they are removed. Gitea's own default is WIP: and [WIP];
// an instance that configured another set is refused rather than guessed at
// (SetFactoryDraft reads the pull request back to find out).
var giteaWorkInProgressPrefixes = []string{"WIP:", "[WIP]"}

// A Gitea repository runs the factory's whole lifecycle, and plan 1 refuses a
// forge that lacks an operation the lifecycle needs rather than simulating it
// (design F1). These assertions are what make a signature that drifts a compile
// error instead of a capability that quietly disappears from the preflight —
// branch delete in particular is not covered by the shared behaviour suite.
var (
	_ FactoryForge             = (*giteaForge)(nil)
	_ FactoryForgeCapabilities = (*giteaForge)(nil)
	_ FactoryPRDescription     = (*giteaForge)(nil)
	_ FactoryPRBaseSetter      = (*giteaForge)(nil)
	_ FactoryBranchDeleter     = (*giteaForge)(nil)
	_ FactoryPRMerger          = (*giteaForge)(nil)
	_ FactoryConflictConfirmer = (*giteaForge)(nil)
	_ FactoryCheckReader       = (*giteaForge)(nil)
)

// giteaDraftTitle answers the title a pull request must carry to be a draft, or
// to be ready again: any recognised work-in-progress prefix is removed first,
// so setting a draft twice does not produce "WIP: WIP: …".
func giteaDraftTitle(title string, draft bool) string {
	cleared := strings.TrimSpace(giteaClearDraftPrefix(title))
	if draft {
		return giteaWIPPrefix + " " + cleared
	}
	return cleared
}

// giteaClearDraftPrefix removes one recognised work-in-progress prefix, and the
// space after it.
func giteaClearDraftPrefix(title string) string {
	for _, prefix := range giteaWorkInProgressPrefixes {
		if len(title) >= len(prefix) && strings.EqualFold(title[:len(prefix)], prefix) {
			return strings.TrimLeft(title[len(prefix):], " ")
		}
	}
	return title
}

// giteaTitleIsDraft reports whether a title carries one of the recognised
// prefixes, which is how Gitea derives the read-only draft flag it reports.
func giteaTitleIsDraft(title string) bool {
	return giteaClearDraftPrefix(title) != title
}

// giteaDraft reports whether the forge holds a pull request as a draft: the
// server's own flag where it sends one, and the title's work-in-progress prefix
// where the instance is older than the field and never does. The flag is
// preferred over guessing from the title, because an instance that configured
// another prefix set is what SetFactoryDraft's read-back is there to catch.
func giteaDraft(p giteaPR) bool {
	if p.Draft != nil {
		return *p.Draft
	}
	return giteaTitleIsDraft(p.Title)
}

// FactoryCapabilities reports what this instance's API offers, as the probe
// read it (design F7, decision 2). The report is the probe's result: Gitea and
// Forgejo are not one API, and a customized instance — NearArc's is — is met by
// what its description says it serves rather than by a version allowlist.
//
// An operation the probe found is supported. One it did not carries the reason
// the instance itself gave, so a refusal can say which operation is missing and
// why, in words that name the instance's own API.
//
// A probe that could not ask is not a refusal. The instance was unreachable —
// a brief outage, a proxy in the way — so nothing was learned about it, and the
// family's claims stand exactly as they did before there was a probe, mirroring
// the Actions reads (forgeActionsReadsFor). A fault in the repository's own
// entry, such as no API base to probe, is the caller's to refuse.
func (g *giteaForge) FactoryCapabilities(ctx context.Context, repo Repo, cred Credential) ([]FactoryForgeCapability, error) {
	result, err := probeForge(ctx, g.client, repo, cred)
	if err != nil {
		if errors.Is(err, errForgeProbeUnreachable) {
			return giteaFamilyCapabilities(), nil
		}
		return nil, err
	}
	report := make([]FactoryForgeCapability, 0, len(FactoryForgeOperations))
	for _, op := range FactoryForgeOperations {
		if reason, missing := result.reasons[op]; missing {
			report = append(report, FactoryForgeCapability{Operation: op, Supported: false, Reason: reason})
			continue
		}
		report = append(report, FactoryForgeCapability{Operation: op, Supported: true})
	}
	return report, nil
}

// giteaFamilyCapabilities is what one Gitea-family forge claims when its
// instance could not be asked: every operation the family performs, which is
// what FactoryCapabilities answered before the probe existed and what
// forgeActionsReadsFor falls back to. The caller intersects it with the
// interfaces this bridge actually implements (FactoryCapabilities), so a claim
// this forge cannot keep is still refused at preflight.
func giteaFamilyCapabilities() []FactoryForgeCapability {
	report := make([]FactoryForgeCapability, 0, len(FactoryForgeOperations))
	for _, op := range FactoryForgeOperations {
		if op == FactoryOperationReRunCheck {
			report = append(report, FactoryForgeCapability{Operation: op, Supported: false, Reason: "this forge's API offers no failed-job re-run"})
			continue
		}
		report = append(report, FactoryForgeCapability{Operation: op, Supported: true})
	}
	return report
}

// ProbeInstance answers what a probe of this instance recorded: its product, its
// version and which operations its API offers (design F7). The factory records
// it on the repository so a person can read what the instance said about itself,
// and how it was asked.
func (g *giteaForge) ProbeInstance(ctx context.Context, repo Repo, cred Credential) (ForgeProbe, error) {
	return ProbeForge(ctx, g.client, repo, cred)
}

// SetFactoryConflictConfirmation gives the forge the factory's own checkout to
// ask about a conflict. Gitea reports mergeability as a boolean that can read
// false while the server is still computing it, so a false is not a conflict
// until git confirms one (design F4).
func (g *giteaForge) SetFactoryConflictConfirmation(confirm FactoryConflictConfirmFunc) {
	g.confirmsConflict = confirm
}

// giteaBody performs one API call and answers the body and its headers, so a
// caller that needs a page count or a non-JSON body (a job log) can read it
// directly. A failed answer becomes a forgeAPIError, exactly as doJSON's does,
// so the factory's rate-limit and transient-failure handling reads it the same.
func (g *giteaForge) giteaBody(ctx context.Context, req *http.Request) ([]byte, http.Header, error) {
	resp, err := g.client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, nil, fmt.Errorf("forge API call: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxForgeBodyBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read forge response: %w", err)
	}
	if len(body) > maxForgeBodyBytes {
		return nil, nil, fmt.Errorf("forge response exceeds %d MiB", maxForgeBodyBytes>>20)
	}
	if resp.StatusCode >= 400 {
		var apiErr struct {
			Message string `json:"message"`
		}
		msg := ""
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
			msg = apiErr.Message
		}
		return body, resp.Header, forgeAPIErrorFrom(resp, msg)
	}
	return body, resp.Header, nil
}

// giteaGet reads one API endpoint and decodes it, refusing a body that is not
// the JSON the endpoint documents.
func (g *giteaForge) giteaGet(ctx context.Context, repo Repo, path string, cred Credential, out any) error {
	req, err := g.newRequest(repo, "GET", path, nil, cred)
	if err != nil {
		return err
	}
	body, _, err := g.giteaBody(ctx, req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode forge response: %w", err)
	}
	return nil
}

// giteaEachPage reads every item of a paginated Gitea list endpoint, calling
// item for each one in the order the server serves them.
//
// Gitea pages by number and reports the size of the whole list in X-Total-Count,
// so a read ends at the page that reaches that count or at the page that serves
// nothing. Two things are refused rather than read through: a list shorter than
// the count it was promised, which is a page list that ended early, and a page
// the server has already served, which is what a loop that would never end
// looks like. Evidence read through here is complete only when this returns nil
// (design F2).
func (g *giteaForge) giteaEachPage(ctx context.Context, repo Repo, path string, cred Credential, item func(json.RawMessage) error) error {
	seen := map[string]bool{}
	served, total := 0, -1
	for page := 1; ; page++ {
		if page > giteaMaxPages {
			return fmt.Errorf("gitea: %s did not end within %d pages", path, giteaMaxPages)
		}
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		req, err := g.newRequest(repo, "GET", path+sep+"page="+strconv.Itoa(page)+"&limit="+strconv.Itoa(giteaPageSize), nil, cred)
		if err != nil {
			return err
		}
		body, header, err := g.giteaBody(ctx, req)
		if err != nil {
			return err
		}
		// A page served twice is a list that will never end. Nothing Gitea
		// lists has two pages of identical bytes, because every item carries a
		// unique id, so identical bytes are the same page.
		if seen[string(body)] {
			return fmt.Errorf("gitea: %s served page %d again", path, page)
		}
		seen[string(body)] = true
		var items []json.RawMessage
		if err := json.Unmarshal(body, &items); err != nil {
			return fmt.Errorf("decode gitea list: %w", err)
		}
		if len(items) == 0 {
			break
		}
		for _, raw := range items {
			if err := item(raw); err != nil {
				return err
			}
		}
		served += len(items)
		if total < 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(header.Get("X-Total-Count"))); err == nil {
				total = n
			}
		}
		if total >= 0 && served >= total {
			break
		}
	}
	if total >= 0 && served < total {
		return fmt.Errorf("gitea: read %d of %d items of %s", served, total, path)
	}
	return nil
}

// giteaCommitStatus is one commit status as the API reports it: the context a
// workflow, a job and an event are named by, and the state the check is in.
type giteaCommitStatus struct {
	ID          int64     `json:"id"`
	Status      string    `json:"status"`
	Context     string    `json:"context"`
	Description string    `json:"description"`
	TargetURL   string    `json:"target_url"`
	CreatedAt   time.Time `json:"created_at"`
}

// forgeActionRun and forgeActionJob are the Actions records a failed status's
// log is found through (design finding 2), normalised across the two products.
// They are not Gitea's shapes: Gitea names a run's head head_sha and a job's
// outcome conclusion, and Forgejo names them commit_sha and status, so each
// product's own reader fills these and nothing downstream guesses at a field.
type forgeActionRun struct {
	ID      int64
	HeadSHA string
	HTMLURL string
}

type forgeActionJob struct {
	ID      int64
	Name    string
	Failed  bool
	HTMLURL string
}

// giteaActionRun and giteaActionJob are Gitea's own shapes, as its published
// description documents them.
type giteaActionRun struct {
	ID         int64  `json:"id"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
}

type giteaActionJob struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	Name       string `json:"name"`
	HeadSHA    string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
}

// ObserveFactoryCI reads the head's CI evidence: every commit status the forge
// holds for it, newest report per context, and for each failed context the log
// of the Actions job behind it (design F2).
//
// The status list is the evidence, so it is complete only when every page of it
// was read: a failed page returns the error rather than a short list, and the
// caller treats an error as no evidence at all. A job log is not evidence of
// anything the other checks do not say, so a log that cannot be read degrades
// its one check to the status's own description and link instead of failing the
// observation.
func (g *giteaForge) ObserveFactoryCI(ctx context.Context, repo Repo, sha string, cred Credential) (FactoryCI, error) {
	ci := FactoryCI{HeadSHA: sha, ObservedAt: time.Now().UTC(), Kinds: factoryForgeCheckKinds(g.product)}
	if strings.TrimSpace(sha) == "" {
		return ci, fmt.Errorf("missing head SHA")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return ci, err
	}
	statuses := map[string]giteaCommitStatus{}
	err = g.giteaEachPage(ctx, repo, root+"/commits/"+url.PathEscape(sha)+"/statuses", cred, func(raw json.RawMessage) error {
		var s giteaCommitStatus
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("decode commit status: %w", err)
		}
		// A context can report several times, and a rerun is the ordinary
		// reason it does. The newest report is the one that counts: by creation
		// time, then by id, so two reports of the same second still resolve.
		if old, ok := statuses[s.Context]; ok {
			if s.CreatedAt.Before(old.CreatedAt) || (s.CreatedAt.Equal(old.CreatedAt) && s.ID <= old.ID) {
				return nil
			}
		}
		statuses[s.Context] = s
		return nil
	})
	if err != nil {
		return ci, err
	}
	contexts := make([]string, 0, len(statuses))
	for context := range statuses {
		contexts = append(contexts, context)
	}
	sort.Strings(contexts)
	for _, context := range contexts {
		s := statuses[context]
		check := FactoryCheck{
			Key:        FactoryCheckKey{Kind: "commit_status", Name: s.Context},
			ID:         strconv.FormatInt(s.ID, 10),
			SHA:        sha,
			URL:        s.TargetURL,
			ObservedAt: ci.ObservedAt,
		}
		if !s.CreatedAt.IsZero() {
			created := s.CreatedAt
			check.StartedAt = &created
		}
		switch s.Status {
		case "pending":
			// Waiting is the state a check that has not concluded is in; the
			// factory waits for it rather than repairing anything.
			check.Status = "pending"
			check.Conclusion = ""
		case "success", "warning":
			check.Status, check.Conclusion = "completed", "success"
		case "failure", "error":
			check.Status, check.Conclusion = "completed", "failure"
		default:
			// A state this does not name is not a conclusion: the factory
			// waits, exactly as it does for a pending status.
			check.Status, check.Conclusion = "pending", ""
		}
		if awaits := factoryStatusAwaits(s.Status, s.Description); awaits != "" {
			check.Status, check.Conclusion, check.Awaits = "pending", "", awaits
		}
		if check.Conclusion == "failure" {
			log, jobURL, logErr := g.giteaFailedStatusLog(ctx, repo, sha, s, cred)
			if logErr != nil {
				if ctx.Err() != nil {
					// The observation's own context ended: that is the daemon
					// closing, not a fact about this forge.
					return ci, logErr
				}
				// No job matched, or no Actions API, or the API did not
				// answer: the check carries what the status itself says and
				// states plainly that there is no log (design F2).
				log = giteaStatusFallbackLog(s, logErr)
			}
			if check.URL == "" {
				check.URL = jobURL
			}
			check.LogTail = tailString(log, checkLogLimit)
		}
		ci.Checks = append(ci.Checks, check)
	}
	ci.Complete = true
	return ci, nil
}

// ReadFactoryCheck reads one commit status's conclusion on a commit that is not
// the item's head, without reading its job log. The Gitea family's CI evidence
// is commit statuses (design F2); a check key of another kind has no report
// here. A status with no report answers found=false, and one that has not
// concluded answers an empty conclusion, so only a completed failure reads as
// the target branch sharing the failure (design D6).
func (g *giteaForge) ReadFactoryCheck(ctx context.Context, repo Repo, sha string, key FactoryCheckKey, cred Credential) (string, bool, error) {
	if strings.TrimSpace(sha) == "" {
		return "", false, fmt.Errorf("missing head SHA")
	}
	if key.Kind != "" && key.Kind != "commit_status" {
		return "", false, nil
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return "", false, err
	}
	newest, found := giteaCommitStatus{}, false
	err = g.giteaEachPage(ctx, repo, root+"/commits/"+url.PathEscape(sha)+"/statuses", cred, func(raw json.RawMessage) error {
		var s giteaCommitStatus
		if err := json.Unmarshal(raw, &s); err != nil {
			return fmt.Errorf("decode commit status: %w", err)
		}
		if s.Context != key.Name {
			return nil
		}
		if !found || s.CreatedAt.After(newest.CreatedAt) || (s.CreatedAt.Equal(newest.CreatedAt) && s.ID > newest.ID) {
			newest, found = s, true
		}
		return nil
	})
	if err != nil {
		return "", false, err
	}
	if !found {
		return "", false, nil
	}
	if factoryStatusAwaits(newest.Status, newest.Description) != "" {
		return "", true, nil
	}
	switch newest.Status {
	case "success", "warning":
		return "success", true, nil
	case "failure", "error":
		return "failure", true, nil
	default:
		return "", true, nil
	}
}

// giteaStatusFallbackLog is a failed status's own evidence: its description,
// its link, and the statement that the job's log was not available — with the
// reason, because "this instance did not report a job for this status" and
// "this instance did not answer" are different facts about the forge (design
// F2).
func giteaStatusFallbackLog(s giteaCommitStatus, cause error) string {
	lines := make([]string, 0, 3)
	if text := strings.TrimSpace(s.Description); text != "" {
		lines = append(lines, text)
	}
	if s.TargetURL != "" {
		lines = append(lines, s.TargetURL)
	}
	lines = append(lines, giteaLogReason(cause))
	return strings.Join(lines, "\n")
}

// giteaLogReason says why a failed status has no job log. No job reporting the
// status, or no Actions API at all, is the ordinary degradation F2 asks for; a
// read that failed is not that, and a repair should not be told the instance
// never reported the job when what happened is that it did not answer.
func giteaLogReason(cause error) string {
	switch {
	case cause == nil || errors.Is(cause, errGiteaNoStatusJob) || errors.Is(cause, errGiteaNoActions) || isForgeNotFound(cause):
		return giteaLogUnavailable
	case errors.Is(cause, errGiteaLogNotServed):
		return giteaLogNotServed
	}
	return fmt.Sprintf(giteaLogReadFailed, cause.Error())
}

// giteaFailedStatusLog finds the Actions job behind a failed commit status and
// reads its log: the runs for the head, then each run's jobs, then the matching
// job's log (design F2). It answers the job's URL as well, so a check whose
// status carries no target_url still has somewhere to read.
//
// Which of those three reads this instance serves, and which product's shapes
// they are, comes from the probe (design F7, decision 4). Where runs or jobs
// are absent there is nothing to find, and where only the log is absent the
// check still names the job's page — "use what is there".
//
// A failure here is not a failure of the observation: the caller degrades the
// check and says the log was unavailable.
func (g *giteaForge) giteaFailedStatusLog(ctx context.Context, repo Repo, sha string, status giteaCommitStatus, cred Credential) (string, string, error) {
	root, err := factoryRepoPath(repo)
	if err != nil {
		return "", "", err
	}
	reads, product := g.forgeActionsReadsFor(ctx, repo, cred)
	if !reads.Runs {
		return "", "", fmt.Errorf("%w: this instance's API serves no Actions runs listing", errGiteaNoActions)
	}
	runs, err := g.forgeActionRuns(ctx, repo, root, sha, cred, product)
	if err != nil {
		return "", "", err
	}
	for _, run := range runs {
		if run.HeadSHA != "" && run.HeadSHA != sha {
			continue
		}
		if !reads.Jobs {
			// The run is all there is to point at: its page carries whatever
			// the instance says about the head.
			return "", run.HTMLURL, fmt.Errorf("%w: this instance's API lists Actions runs but not their jobs", errGiteaNoActions)
		}
		jobs, err := g.forgeActionJobs(ctx, repo, root, run.ID, cred, product)
		if err != nil {
			return "", "", err
		}
		job, ok := forgeJobForStatus(status, jobs)
		if !ok {
			continue
		}
		if !reads.Logs {
			// "Use what is there": the job's page is the evidence a person
			// gets, and the check says the log itself is not served.
			return "", job.HTMLURL, fmt.Errorf("%w: this instance's API serves the job's page but not its log", errGiteaLogNotServed)
		}
		req, err := g.newRequest(repo, "GET", root+"/actions/jobs/"+strconv.FormatInt(job.ID, 10)+"/logs", nil, cred)
		if err != nil {
			return "", job.HTMLURL, err
		}
		// A job log is text, not JSON, so it is read as the body it is; the
		// tail is what a repair reads, exactly as a GitHub job log's is.
		body, _, err := g.giteaBody(ctx, req)
		if err != nil {
			return "", job.HTMLURL, err
		}
		text := strings.TrimSpace(string(body))
		if text == "" {
			return "", job.HTMLURL, fmt.Errorf("gitea: the job log of %s is empty", job.Name)
		}
		return text, job.HTMLURL, nil
	}
	return "", "", fmt.Errorf("%w: no Actions job reports %q", errGiteaNoStatusJob, status.Context)
}

// forgeActionsReadsFor answers which of the three Actions reads this instance
// serves, and which product's shapes to read them with (decision 4).
//
// A probe that cannot answer falls back to the declared product and to trying
// all three reads, so an instance whose description could not be read keeps the
// behaviour the Gitea forge had before the probe existed: a failed read degrades
// that one check, and the observation stands.
func (g *giteaForge) forgeActionsReadsFor(ctx context.Context, repo Repo, cred Credential) (forgeActionsReads, string) {
	result, err := probeForge(ctx, g.client, repo, cred)
	if err != nil {
		return forgeActionsReads{Runs: true, Jobs: true, Logs: true}, g.product
	}
	product := result.probe.Product
	if product == "" {
		product = g.product
	}
	return result.actions, product
}

// runsPage and jobsPage are the two Actions listings, which Gitea wraps in a
// count beside the records.
type runsPage struct {
	Total int               `json:"total_count"`
	Runs  *[]giteaActionRun `json:"workflow_runs"`
}

type jobsPage struct {
	Total int               `json:"total_count"`
	Jobs  *[]giteaActionJob `json:"jobs"`
}

// forgeJobForStatus matches the job a status context reports. Gitea Actions
// names a status after its workflow, its job and the event — the plan's
// "workflow / job (event)" form — so the job's own name is compared with a
// whole part of the context, never with any substring of it: a job called "go"
// is not the job behind a "Go / build (push)" context, "app" is not the job
// behind "app-darwin", and "release" is not the job behind "release-config".
//
// A failed status is matched only to a job that also failed. Presenting a job
// that succeeded as the evidence of a failure would be worse than saying the
// log was unavailable, which is the degradation design F2 asks for (decision
// 2).
func forgeJobForStatus(status giteaCommitStatus, jobs []forgeActionJob) (forgeActionJob, bool) {
	parts := giteaContextParts(status.Context)
	if len(parts) == 0 {
		return forgeActionJob{}, false
	}
	for _, job := range jobs {
		name := strings.ToLower(strings.TrimSpace(job.Name))
		if name == "" || !job.Failed {
			continue
		}
		for _, part := range parts {
			if name == part {
				return job, true
			}
		}
	}
	return forgeActionJob{}, false
}

// giteaContextParts splits a commit status context into the parts Gitea builds
// it from: the workflow, the job, and the event in a trailing parenthetical.
// The form is not confirmed against a live instance yet (design finding 4), so
// this splits on the shape the plan names and drops the parenthetical rather
// than requiring it.
func giteaContextParts(context string) []string {
	parts := make([]string, 0, 3)
	for _, part := range strings.Split(context, "/") {
		part = strings.TrimSpace(part)
		if i := strings.Index(part, "("); i >= 0 {
			part = strings.TrimSpace(part[:i])
		}
		if part == "" {
			continue
		}
		parts = append(parts, strings.ToLower(part))
	}
	return parts
}

// giteaJobFailed reports whether a job reached a conclusion that can be the
// failure a commit status reports.
func giteaJobFailed(conclusion string) bool {
	switch conclusion {
	case "failure", "error", "timed_out":
		return true
	}
	return false
}

// BranchPRs lists the pull requests from head in this repository, in every
// state, newest first, at most 10. It reads the repository's pull requests
// sorted by recent update, up to 10 pages, and keeps only those from head
// whose head repository is this one.
func (g *giteaForge) BranchPRs(ctx context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error) {
	head = strings.TrimSpace(head)
	if head == "" {
		return nil, fmt.Errorf("gitea: listing pull requests needs a branch")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return nil, err
	}
	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return nil, err
	}
	fullName := owner + "/" + name
	basePath := root + "/pulls?state=all&sort=recentupdate"
	out := make([]FactoryPR, 0, 10)
	served, total := 0, -1
	for page := 1; page <= 10 && len(out) < 10; page++ {
		path := basePath + "&page=" + strconv.Itoa(page) + "&limit=" + strconv.Itoa(giteaPageSize)
		req, err := g.newRequest(repo, "GET", path, nil, cred)
		if err != nil {
			return nil, err
		}
		body, header, err := g.giteaBody(ctx, req)
		if err != nil {
			return nil, err
		}
		var items []giteaPR
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("decode gitea pull requests: %w", err)
		}
		if len(items) == 0 {
			break
		}
		for _, p := range items {
			if p.Head.Ref != head {
				continue
			}
			if !giteaHeadIsRepo(p, fullName) {
				continue
			}
			out = append(out, giteaFactoryPR(p))
			if len(out) >= 10 {
				break
			}
		}
		served += len(items)
		if total < 0 {
			if n, err := strconv.Atoi(strings.TrimSpace(header.Get("X-Total-Count"))); err == nil {
				total = n
			}
		}
		// The instance's own count is what says the list ended: Gitea's page
		// size is configurable (MAX_RESPONSE_ITEMS), so a short page is not
		// proof that it was the last one. Without a count, keep reading until
		// an empty page or the 10-page bound.
		if total >= 0 && served >= total {
			break
		}
	}
	factoryNewestPRsFirst(out)
	return out, nil
}

// giteaHeadIsRepo reports whether a pull request's head is a branch of this
// repository, not of a fork. The head's own repo name answers when the
// instance sends it; otherwise the head and base repository ids agree for a
// branch of the same repository.
func giteaHeadIsRepo(p giteaPR, fullName string) bool {
	if p.Head.Repo != nil && p.Head.Repo.FullName != "" {
		return strings.EqualFold(p.Head.Repo.FullName, fullName)
	}
	if p.Head.RepoID != 0 && p.Base.RepoID != 0 {
		return p.Head.RepoID == p.Base.RepoID
	}
	return true
}

// FindFactoryPR finds the pull request the factory made from a head onto a
// base, and answers nil when the forge holds none: "not opened yet" is the
// ordinary answer, not an error.
//
// Gitea documents a lookup by the two branches, and it is asked first. Factory
// branches carry slashes (marshal/factory/<id>), which a router may refuse to
// match in one path segment, so a 404 falls back to listing the repository's
// pull requests and matching the two refs here. Both paths answer the same
// question; the fallback is what keeps a branch name with a slash from looking
// like an absent pull request.
func (g *giteaForge) FindFactoryPR(ctx context.Context, repo Repo, head, base string, cred Credential) (*FactoryPR, error) {
	if strings.TrimSpace(head) == "" || strings.TrimSpace(base) == "" {
		return nil, fmt.Errorf("gitea: finding a pull request needs a head and a base")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return nil, err
	}
	var direct giteaPR
	err = g.giteaGet(ctx, repo, root+"/pulls/"+url.PathEscape(base)+"/"+url.PathEscape(head), cred, &direct)
	switch {
	case err == nil:
		if direct.Head.Ref == head && direct.Base.Ref == base {
			pr := giteaFactoryPR(direct)
			return &pr, nil
		}
	case !isForgeNotFound(err):
		return nil, err
	}
	var found *giteaPR
	err = g.giteaEachPage(ctx, repo, root+"/pulls?state=all", cred, func(raw json.RawMessage) error {
		var p giteaPR
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("decode pull request: %w", err)
		}
		if p.Head.Ref != head || p.Base.Ref != base {
			return nil
		}
		if found != nil {
			return fmt.Errorf("gitea: more than one pull request runs from %s into %s", head, base)
		}
		copied := p
		found = &copied
		return nil
	})
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, nil
	}
	pr := giteaFactoryPR(*found)
	return &pr, nil
}

// isForgeNotFound reports a forge answer that says the thing asked for is not
// there, which is an answer rather than a failure.
func isForgeNotFound(err error) bool {
	var apiErr *forgeAPIError
	return errors.As(err, &apiErr) && apiErr.statusCode == http.StatusNotFound
}

// GetFactoryPR reads one pull request: its identity, its branches, its head and
// its state, and what the forge computes about merging it.
func (g *giteaForge) GetFactoryPR(ctx context.Context, repo Repo, number int, cred Credential) (FactoryPR, error) {
	if number <= 0 {
		return FactoryPR{}, fmt.Errorf("gitea: a pull request number is required")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return FactoryPR{}, err
	}
	var p giteaPR
	if err := g.giteaGet(ctx, repo, root+"/pulls/"+strconv.Itoa(number), cred, &p); err != nil {
		return FactoryPR{}, err
	}
	pr := giteaFactoryPR(p)
	if pr.Number != number || pr.ForgeID == "" {
		return FactoryPR{}, fmt.Errorf("incomplete factory PR response")
	}
	pr.Mergeable = g.giteaMergeability(ctx, p)
	return pr, nil
}

// giteaFactoryPR is one pull request as the factory reads it. The forge's own
// id is the pull request's id and never a GitHub-specific field (design F1,
// decision 6).
func giteaFactoryPR(p giteaPR) FactoryPR {
	state := p.State
	if p.Merged {
		state = "merged"
	}
	n := p.Number
	if n == 0 {
		n = p.Index
	}
	return FactoryPR{
		Number:    n,
		URL:       p.HTMLURL,
		ForgeID:   giteaForgeID(p),
		HeadRef:   p.Head.Ref,
		HeadSHA:   p.Head.SHA,
		BaseRef:   p.Base.Ref,
		BaseSHA:   p.Base.SHA,
		State:     state,
		Draft:     giteaDraft(p),
		Mergeable: "",
		Additions: p.Additions,
		Deletions: p.Deletions,
	}
}

// giteaForgeID is the forge's own stable identity for a pull request: its id.
// A response without one is incomplete, and the caller refuses it rather than
// keying a merge on a field that a list may not carry.
func giteaForgeID(p giteaPR) string {
	if p.ID == 0 {
		return ""
	}
	return strconv.FormatInt(p.ID, 10)
}

// giteaMergeability maps Gitea's boolean onto the three states the factory acts
// on (design F4).
//
// A true is "clean", whatever else keeps the pull request from merging (checks,
// a review). A false is not a conflict by itself: Gitea reads false while it is
// still computing, and its boolean cannot say which of the two it means. So a
// false is "conflicting" only when the factory's own checkout confirms the
// conflict with a trial merge, and "unknown" otherwise — which is the answer
// the factory waits on, exactly as it waits on GitHub's null. Mergeability is a
// question about an open pull request, so a closed or merged one answers
// "unknown" rather than a state nothing acts on.
func (g *giteaForge) giteaMergeability(ctx context.Context, p giteaPR) string {
	if p.Merged || (p.State != "" && p.State != "open") {
		return "unknown"
	}
	if p.Mergeable != nil && *p.Mergeable {
		return "clean"
	}
	if g.confirmsConflict == nil || p.Head.SHA == "" || p.Base.SHA == "" {
		return "unknown"
	}
	conflict, err := g.confirmsConflict(ctx, p.Head.SHA, p.Base.SHA)
	if err != nil || !conflict {
		return "unknown"
	}
	return "conflicting"
}

// SetFactoryDraft marks a pull request as a draft, or ready again, through the
// title's work-in-progress prefix — there is no writable draft flag (design
// F3).
//
// The mutation is not taken on trust: the pull request is read back, and a
// draft state that did not follow the title is a refusal that names the setting
// the instance would have to change, never a silent success.
func (g *giteaForge) SetFactoryDraft(ctx context.Context, repo Repo, pr FactoryPR, draft bool, cred Credential) error {
	if pr.Number <= 0 {
		return fmt.Errorf("gitea: a pull request number is required to change a draft")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	// The title carries the draft, so the forge's own copy is read first: the
	// caller's may be older than the pull request it is asking about.
	var before giteaPR
	if err := g.giteaGet(ctx, repo, root+"/pulls/"+strconv.Itoa(pr.Number), cred, &before); err != nil {
		return fmt.Errorf("read factory pull request before the draft change: %w", err)
	}
	title := giteaDraftTitle(before.Title, draft)
	if title == before.Title {
		// Nothing to write: the title already carries the state asked for.
		if giteaDraft(before) == draft {
			return nil
		}
	}
	payload, err := json.Marshal(map[string]string{"title": title})
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "PATCH", root+"/pulls/"+strconv.Itoa(pr.Number), bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var edited giteaPR
	body, _, err := g.giteaBody(ctx, req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, &edited); err != nil {
		return fmt.Errorf("decode forge response: %w", err)
	}
	var after giteaPR
	if err := g.giteaGet(ctx, repo, root+"/pulls/"+strconv.Itoa(pr.Number), cred, &after); err != nil {
		return fmt.Errorf("read the draft back: %w", err)
	}
	isDraft := giteaDraft(after)
	if isDraft != draft {
		want := "ready"
		if draft {
			want = "a draft"
		}
		return fmt.Errorf("gitea: pull request #%d did not become %s when its title was changed; this instance's work-in-progress prefixes are not %s (check repository.pull-request WORK_IN_PROGRESS_PREFIXES)",
			pr.Number, want, strings.Join(giteaWorkInProgressPrefixes, " and "))
	}
	return nil
}

// UpdateFactoryPRDescription writes the composed description, and confirms the
// response names the pull request it was asked to update.
func (g *giteaForge) UpdateFactoryPRDescription(ctx context.Context, repo Repo, number int, text string, cred Credential) error {
	if number <= 0 {
		return fmt.Errorf("gitea: a pull request number is required to write a description")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{"body": text})
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "PATCH", root+"/pulls/"+strconv.Itoa(number), bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	var p giteaPR
	if err := doJSON(ctx, g.client, req, &p); err != nil {
		return err
	}
	if n := giteaFactoryPR(p).Number; n != number {
		return fmt.Errorf("gitea: description update returned mismatched pull request confirmation")
	}
	return nil
}

// CloseFactoryPR comments the person's reason on the pull request and closes
// it, then confirms the response names the pull request it was asked to close
// (factory pause and close D3).
func (g *giteaForge) CloseFactoryPR(ctx context.Context, repo Repo, number int, comment string, cred Credential) error {
	if number <= 0 {
		return fmt.Errorf("gitea: a pull request number is required to close a pull request")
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
	var p giteaPR
	if err := doJSON(ctx, g.client, req, &p); err != nil {
		return err
	}
	if n := giteaFactoryPR(p).Number; n != number {
		return fmt.Errorf("gitea: close returned mismatched pull request confirmation")
	}
	return nil
}

// SetFactoryPRBase moves a pull request onto another base branch, which is what
// a dependent's delivery pull request needs once the need it was built on has
// merged (spec §4.5). The answer is read back: a forge that reported a
// different branch, or no pull request at all, retargeted nothing.
func (g *giteaForge) SetFactoryPRBase(ctx context.Context, repo Repo, number int, base string, cred Credential) error {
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
	var p giteaPR
	if err := doJSON(ctx, g.client, req, &p); err != nil {
		return err
	}
	pr := giteaFactoryPR(p)
	if pr.Number != number || pr.BaseRef != base {
		return fmt.Errorf("gitea: retarget returned mismatched pull request confirmation")
	}
	return nil
}

// DeleteFactoryBranch removes a branch from the repository, which is how the
// integration branch a stack no longer stands on is retired once its last need
// has merged (spec §4.5). A branch the instance no longer holds is the wanted
// state, not a failure: the caller only needs it gone.
//
// The products disagree about how to say that. Gitea answers a 404; Forgejo 13
// answers a 500 whose message says the object does not exist, which a live run
// of the behaviour suite found (design F8). A refused delete is therefore
// settled by reading the branch back: absent is done, and a branch still there
// is the instance's error, returned as it came.
func (g *giteaForge) DeleteFactoryBranch(ctx context.Context, repo Repo, branch string, cred Credential) error {
	if strings.TrimSpace(branch) == "" {
		return fmt.Errorf("factory branch delete requires a branch name")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	req, err := g.newRequest(repo, "DELETE", root+"/branches/"+url.PathEscape(branch), nil, cred)
	if err != nil {
		return err
	}
	if err := doJSON(ctx, g.client, req, nil); err != nil {
		if isForgeNotFound(err) {
			return nil
		}
		if absent, readErr := g.giteaBranchAbsent(ctx, repo, root, branch, cred); readErr == nil && absent {
			return nil
		}
		return err
	}
	return nil
}

// giteaBranchAbsent reports whether the instance holds no branch of that name,
// which is how a delete whose answer cannot be taken at face value is settled.
func (g *giteaForge) giteaBranchAbsent(ctx context.Context, repo Repo, root, branch string, cred Credential) (bool, error) {
	req, err := g.newRequest(repo, "GET", root+"/branches/"+url.PathEscape(branch), nil, cred)
	if err != nil {
		return false, err
	}
	var out struct{}
	if err := doJSON(ctx, g.client, req, &out); err != nil {
		if isForgeNotFound(err) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// giteaMergeStrategy maps the factory's strategies onto Gitea's merge verbs.
// Every one the factory offers is a Gitea `do` value, so nothing is translated
// into a different shape of history.
var giteaMergeStrategy = map[string]string{
	"merge":  "merge",
	"squash": "squash",
	"rebase": "rebase",
}

// MergeFactoryPR asks Gitea to merge an explicitly reviewed pull request.
//
// The merge always names the head it expects (head_commit_id), so a pull
// request somebody else pushed to is refused by the server as well as by the
// read before it (design F5). At most one merge is sent and it is never
// retried: a 405 or a 409, or a message naming a moved head, is a refusal; a
// timeout or a 5xx may have applied the merge anyway, so only the pull
// request's own state settles that, and it is read before the outcome is
// reported.
func (g *giteaForge) MergeFactoryPR(ctx context.Context, repo Repo, req FactoryPRMergeRequest, cred Credential) error {
	verb, ok := giteaMergeStrategy[req.Strategy]
	if !ok {
		return fmt.Errorf("unsupported merge strategy %q", req.Strategy)
	}
	if req.Number <= 0 || req.MergeRequestID() == "" || req.HeadSHA == "" || req.BaseRef == "" {
		return fmt.Errorf("incomplete factory merge request")
	}
	root, err := factoryRepoPath(repo)
	if err != nil {
		return err
	}
	var beforePR giteaPR
	if err := g.giteaGet(ctx, repo, root+"/pulls/"+strconv.Itoa(req.Number), cred, &beforePR); err != nil {
		return fmt.Errorf("read factory pull request before merge: %w", err)
	}
	before := giteaFactoryPR(beforePR)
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
	payload, err := json.Marshal(map[string]any{
		"do":             verb,
		"head_commit_id": req.HeadSHA,
	})
	if err != nil {
		return err
	}
	httpReq, err := g.newRequest(repo, "POST", root+"/pulls/"+strconv.Itoa(req.Number)+"/merge", bytes.NewReader(payload), cred)
	if err != nil {
		return err
	}
	if _, _, err := g.giteaBody(ctx, httpReq); err != nil {
		if rejectedMergeAnswer(err) {
			return fmt.Errorf("%w: %w", ErrFactoryMergeRejected, err)
		}
		// A timeout or a 5xx may have applied the merge anyway, so only the
		// pull request's own state can settle the outcome.
		if merged, readErr := g.giteaMerged(ctx, repo, root, req, cred); readErr == nil && merged {
			return nil
		}
		return fmt.Errorf("%w: %w", ErrFactoryMergeUncertain, err)
	}
	merged, readErr := g.giteaMerged(ctx, repo, root, req, cred)
	if readErr != nil {
		return fmt.Errorf("%w: %w", ErrFactoryMergeUncertain, readErr)
	}
	if !merged {
		return fmt.Errorf("%w: forge reported a merge the pull request does not show", ErrFactoryMergeUncertain)
	}
	return nil
}

// giteaMerged reports whether the pull request is merged at the reviewed
// revision: the state that settles a merge whose answer was lost.
func (g *giteaForge) giteaMerged(ctx context.Context, repo Repo, root string, req FactoryPRMergeRequest, cred Credential) (bool, error) {
	var p giteaPR
	if err := g.giteaGet(ctx, repo, root+"/pulls/"+strconv.Itoa(req.Number), cred, &p); err != nil {
		return false, err
	}
	pr := giteaFactoryPR(p)
	return factoryMergeMatches(pr, req) && pr.State == "merged", nil
}

// rejectedMergeAnswer reports a merge the forge refused: Gitea answers a merge
// of a moved head, or of a pull request that cannot merge, with a 4xx whose
// message names the reason. A 4xx is the forge saying no, which is a refusal
// and never an uncertain outcome.
func rejectedMergeAnswer(err error) bool {
	var apiErr *forgeAPIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.statusCode == http.StatusMethodNotAllowed || apiErr.statusCode == http.StatusConflict {
		return true
	}
	if apiErr.statusCode >= 400 && apiErr.statusCode < 500 {
		return true
	}
	return giteaMovedHeadMessage(apiErr.message)
}

// giteaMovedHeadMessage reports a forge message that names the head having
// moved, which is the guard doing its job.
func giteaMovedHeadMessage(message string) bool {
	msg := strings.ToLower(message)
	if !strings.Contains(msg, "head") {
		return false
	}
	for _, word := range []string{"changed", "moved", "no longer", "not the same", "differs"} {
		if strings.Contains(msg, word) {
			return true
		}
	}
	return false
}
