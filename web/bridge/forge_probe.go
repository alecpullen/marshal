package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// The probe (design F7, decision 2).
//
// A Gitea or Forgejo instance is not one API. The two products have diverged
// since Forgejo forked, and a self-hosted instance may be customized further —
// NearArc's is (design finding 4). So the factory does not decide from a
// version number what an instance can do: it asks the instance, reading what
// its published API description says it offers, and records the answer on the
// repository for a person to read.
//
// Deciding by description, not version, is the whole point. A version is
// reported because a person wants to see it; what decides is which operations
// the description lists. An instance that serves no description is probed by
// trying the read-only endpoints instead: an endpoint that answers is present,
// and a 404 means absent.
//
// Nothing here assumes a version, and nothing refuses an instance for what its
// API description simply did not mention: an operation the probe could not
// observe absent stays claimed, so a customized instance that serves no
// description is met by what it answers rather than by what this file guessed.

// forgeProbeTTL is how long one probe's answer is reused. The factory
// preflights often — every handoff and every recovery — and an instance's API
// does not change between two of them.
const forgeProbeTTL = 10 * time.Minute

// forgeProbeTimeout bounds the whole probe: three or four reads of one
// instance, after which the answer is "could not tell" rather than a wait.
const forgeProbeTimeout = 15 * time.Second

// ForgeProbe is contract.ForgeProbe: what a probe of an instance recorded, as
// the repository carries it (design F7, decision 2). It is declared in the
// contract package because it is read-only on the wire, and aliased here so the
// bridge's own records and the contract cannot drift apart.
type ForgeProbe = contract.ForgeProbe

// forgeProbeResult is what one probe recorded: the wire record, the reason each
// operation it did not find is missing, and which of the three Actions reads
// that lead to a job's log exist. The reasons and the Actions detail stay off
// the wire — they are words for a refusal and a decision about which reader to
// use, not facts a repository carries — so the recorded ForgeProbe holds only
// product, version and the operations present.
type forgeProbeResult struct {
	probe   ForgeProbe
	reasons map[FactoryForgeOperation]string
	actions forgeActionsReads
}

// forgeActionsReads is which of the three Actions reads exist on an instance.
// A failed status's log is found through all three — the runs for a head, a
// run's jobs, and the job's log — and an instance may serve only some of them,
// so each is recorded on its own (design F7, decision 4).
type forgeActionsReads struct {
	Runs bool
	Jobs bool
	Logs bool
}

// The probe cache, keyed by repository. A probe costs a few requests to one
// instance, and the factory asks it on every preflight, so the answer is kept
// for forgeProbeTTL. now is a seam: a test moves the clock rather than wait.
var (
	forgeProbeMu      sync.Mutex
	forgeProbeEntries = map[string]forgeProbeCacheEntry{}
	forgeProbeNow     = time.Now
)

type forgeProbeCacheEntry struct {
	result forgeProbeResult
	at     time.Time
}

// ProbeForge answers what a probe of a repository's instance recorded, probing
// again when the cached answer is older than forgeProbeTTL. It is the recorded
// result the contract calls for: product, version and the operations present.
func ProbeForge(ctx context.Context, client *http.Client, repo Repo, cred Credential) (ForgeProbe, error) {
	result, err := probeForge(ctx, client, repo, cred)
	if err != nil {
		return ForgeProbe{}, err
	}
	return result.probe, nil
}

// forgeProber is a forge that can say what its instance reported about itself.
// It is asked through this interface rather than the concrete Gitea family so a
// test's stand-in forge, which has no instance behind it, is simply not probed.
type forgeProber interface {
	ProbeInstance(context.Context, Repo, Credential) (ForgeProbe, error)
}

// recordForgeProbe stores what a probe of the instance found on the repository,
// and answers the notice a person should act on (design F7, decision 3).
//
// It is best-effort in one direction only: an instance that cannot be read
// leaves the previous record in place, and the forge keeps whatever the
// declaration says. That is the same degradation the capability report has had
// since plan 1 — a probe that cannot answer is not a refusal — and it means
// registering a repository never fails because an instance is briefly down.
func recordForgeProbe(ctx context.Context, ws *Workspace, forge Forge, repo Repo, cred Credential) string {
	prober, ok := forge.(forgeProber)
	if !ok {
		return ""
	}
	probe, err := prober.ProbeInstance(ctx, repo, cred)
	if err != nil {
		return ""
	}
	// A repository whose declaration and instance disagree keeps working for
	// every operation the probe found; the notice is what tells the person
	// which kind to declare. It is read back every time, so a declaration
	// fixed on the repository clears it.
	notice := probe.Notice
	if repo.Probe != nil && reflect.DeepEqual(*repo.Probe, probe) {
		return notice
	}
	repo.Probe = &probe
	if ws != nil {
		_ = ws.PutRepo(repo)
	}
	return notice
}

// probeForge answers the cached result, or probes the instance and caches it.
func probeForge(ctx context.Context, client *http.Client, repo Repo, cred Credential) (forgeProbeResult, error) {
	key := repo.ID + "|" + repo.APIBase + "|" + repo.Forge
	forgeProbeMu.Lock()
	cached, ok := forgeProbeEntries[key]
	now := forgeProbeNow()
	forgeProbeMu.Unlock()
	if ok && now.Sub(cached.at) < forgeProbeTTL {
		return cached.result, nil
	}
	result, err := probeForgeInstance(ctx, client, repo, cred)
	if err != nil {
		// A probe that failed is not cached: the next preflight tries again,
		// so a momentarily unreachable instance does not hold a stale answer
		// for ten minutes.
		return forgeProbeResult{}, err
	}
	forgeProbeMu.Lock()
	forgeProbeEntries[key] = forgeProbeCacheEntry{result: result, at: now}
	forgeProbeMu.Unlock()
	return result, nil
}

// resetForgeProbes drops every cached answer. It is for tests, which run many
// instances in one process and must not read each other's.
func resetForgeProbes() {
	forgeProbeMu.Lock()
	defer forgeProbeMu.Unlock()
	forgeProbeEntries = map[string]forgeProbeCacheEntry{}
}

// probeForgeInstance asks one instance what it is and what its API offers.
func probeForgeInstance(ctx context.Context, client *http.Client, repo Repo, cred Credential) (forgeProbeResult, error) {
	if client == nil {
		client = forgeHTTPClient
	}
	root, err := forgeInstanceRoot(repo)
	if err != nil {
		return forgeProbeResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, forgeProbeTimeout)
	defer cancel()

	probe := ForgeProbe{ProbedAt: forgeProbeNow().UTC().Format(time.RFC3339)}
	// The product first, because it says which of the two shapes to expect.
	// Forgejo answers its own version endpoint and Gitea answers 404 there
	// (design finding 2); both answer the shared one.
	if version, err := forgeGETVersion(ctx, client, root+"/api/forgejo/v1/version", cred); err == nil {
		probe.Product, probe.Version = ForgeProductForgejo, version
	} else {
		probe.Product = ForgeProductGitea
		if version, err := forgeGETVersion(ctx, client, root+"/api/v1/version", cred); err == nil {
			probe.Version = version
		}
	}
	if probe.Product == "" {
		probe.Product = repo.Forge
	}
	// A repository declared as one product whose instance reports the other
	// keeps working for every operation the probe finds, and says which kind
	// to declare (decision 3).
	if repo.Forge != "" && probe.Product != "" && repo.Forge != probe.Product {
		probe.Notice = fmt.Sprintf("this instance is %s; declare the repository's forge as %s", probe.Product, probe.Product)
	}

	// The description decides what the instance offers.
	if description, err := forgeGETDescription(ctx, client, root+"/swagger.v1.json", cred); err == nil {
		operations, result := probeFromDescription(description)
		probe.Source = "description"
		probe.Operations = operations
		result.probe = probe
		return result, nil
	}
	// No description: ask the read-only endpoints instead, and record that
	// this is how the answer was reached.
	operations, result := probeFromEndpoints(ctx, client, repo, root, cred)
	probe.Source = "endpoints"
	probe.Operations = operations
	result.probe = probe
	return result, nil
}

// forgeInstanceRoot answers the instance's site root, the base the version
// endpoints and the API description hang off. Repo.APIBase is the versioned API
// root (…/api/v1), so the site root is what precedes it.
func forgeInstanceRoot(repo Repo) (string, error) {
	base := strings.TrimRight(strings.TrimSpace(repo.APIBase), "/")
	if base == "" {
		return "", fmt.Errorf("bridge: a %s repository has no api base to probe", repo.Forge)
	}
	for _, suffix := range []string{"/api/v1", "/api/forgejo/v1"} {
		if strings.HasSuffix(base, suffix) {
			return strings.TrimSuffix(base, suffix), nil
		}
	}
	// An API base written another way: the site root is the origin, which is
	// all the version endpoints need.
	if i := strings.Index(base, "://"); i >= 0 {
		rest := base[i+3:]
		if slash := strings.Index(rest, "/"); slash >= 0 {
			return base[:i+3+slash], nil
		}
	}
	return base, nil
}

// forgeProbeRequest builds one read-only probe request. The credential is sent
// when it is one this bridge can use; the version endpoints and the description
// are usually public, so a probe without one still answers.
func forgeProbeRequest(ctx context.Context, method, endpoint string, cred Credential) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if cred.literal != "" {
		req.Header.Set("Authorization", "token "+cred.literal)
	}
	return req, nil
}

// forgeProbeDo performs one probe request and answers the status and body, so a
// caller can tell 404 (absent) from every other answer.
func forgeProbeDo(ctx context.Context, client *http.Client, method, endpoint string, cred Credential) (int, []byte, error) {
	req, err := forgeProbeRequest(ctx, method, endpoint, cred)
	if err != nil {
		return 0, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("probe %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := forgeProbeBody(resp)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

// forgeProbeBody reads a probe response's body, bounded like every other forge
// read, so an instance that answers with an endless stream cannot hang the
// probe on memory.
func forgeProbeBody(resp *http.Response) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxForgeBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read probe response: %w", err)
	}
	if int64(len(body)) > maxForgeBodyBytes {
		return nil, fmt.Errorf("probe response exceeds %d MiB", maxForgeBodyBytes>>20)
	}
	return body, nil
}

// forgeGETVersion reads one version endpoint and answers the version it reports.
func forgeGETVersion(ctx context.Context, client *http.Client, endpoint string, cred Credential) (string, error) {
	status, body, err := forgeProbeDo(ctx, client, "GET", endpoint, cred)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("probe %s: status %d", endpoint, status)
	}
	var resp struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", fmt.Errorf("decode version: %w", err)
	}
	if resp.Version == "" {
		return "", fmt.Errorf("probe %s: no version reported", endpoint)
	}
	return resp.Version, nil
}

// forgeGETDescription reads the instance's published API description.
func forgeGETDescription(ctx context.Context, client *http.Client, endpoint string, cred Credential) (forgeAPIDescription, error) {
	status, body, err := forgeProbeDo(ctx, client, "GET", endpoint, cred)
	if err != nil {
		return forgeAPIDescription{}, err
	}
	if status != http.StatusOK {
		return forgeAPIDescription{}, fmt.Errorf("probe %s: status %d", endpoint, status)
	}
	var description forgeAPIDescription
	if err := json.Unmarshal(body, &description); err != nil {
		return forgeAPIDescription{}, fmt.Errorf("decode api description: %w", err)
	}
	if len(description.Paths) == 0 {
		return forgeAPIDescription{}, fmt.Errorf("probe %s: the description lists no paths", endpoint)
	}
	return description, nil
}

// probeFromDescription reads which of the factory's operations an API
// description offers. Every operation it finds is present; one it does not find
// carries the reason a refusal can repeat.
func probeFromDescription(d forgeAPIDescription) ([]string, forgeProbeResult) {
	result := forgeProbeResult{reasons: map[FactoryForgeOperation]string{}}
	present := map[FactoryForgeOperation]bool{}

	// observe CI: the commit statuses are the evidence on this family
	// (design F2), and every instance that reports CI reports them here.
	present[FactoryOperationObserveCI] = d.operation("/repos/{owner}/{repo}/commits/{ref}/statuses", "GET") != nil || d.hasOperation("GET", "/repos/{owner}/{repo}/commits/{ref}/statuses")

	// find, read, draft, description and retarget all hang off the pulls
	// resource; each asks for the verb and the body field it needs.
	pull := "/repos/{owner}/{repo}/pulls/{index}"
	pullGet := d.operation(pull, "GET")
	pullPatch := d.operation(pull, "PATCH")
	present[FactoryOperationFind] = d.hasOperation("GET", "/repos/{owner}/{repo}/pulls/{base}/{head}")
	present[FactoryOperationRead] = pullGet != nil
	present[FactoryOperationDraft] = d.bodyHas(pullPatch, "title")
	present[FactoryOperationDescription] = d.bodyHas(pullPatch, "body")
	present[FactoryOperationRetarget] = d.bodyHas(pullPatch, "base")

	// delete branch is its own verb on the branches resource.
	present[FactoryOperationDeleteBranch] = d.hasOperation("DELETE", "/repos/{owner}/{repo}/branches/{branch}")

	// merge, and the head guard that makes it safe (design F5).
	merge := d.operation("/repos/{owner}/{repo}/pulls/{index}/merge", "POST")
	present[FactoryOperationMerge] = merge != nil
	present[FactoryOperationMergeHeadGuard] = d.bodyHas(merge, "head_commit_id")

	// CI logs need all three of the Actions reads that lead to a job's log:
	// the runs for a head, a run's jobs, and the job's log (design finding 3).
	// Each is recorded on its own, because an instance may serve only some and
	// the check still uses what is there (decision 4).
	runs := d.operation("/repos/{owner}/{repo}/actions/runs", "GET")
	result.actions.Runs = runs != nil && d.queryHas(runs, "head_sha")
	result.actions.Jobs = d.hasOperation("GET", "/repos/{owner}/{repo}/actions/runs/{run_id}/jobs")
	result.actions.Logs = d.hasOperation("GET", "/repos/{owner}/{repo}/actions/jobs/{job_id}/logs")
	present[FactoryOperationCILogs] = result.actions.Runs && result.actions.Jobs && result.actions.Logs

	for _, op := range FactoryForgeOperations {
		if present[op] {
			continue
		}
		result.reasons[op] = d.reasonFor(op, present)
	}
	return presentOperations(present), result
}

// reasonFor says, in the instance's own terms, why an operation is absent.
func (d forgeAPIDescription) reasonFor(op FactoryForgeOperation, present map[FactoryForgeOperation]bool) string {
	switch op {
	case FactoryOperationCILogs:
		switch {
		case !present[FactoryOperationObserveCI]:
			return "this instance's API description offers no commit statuses"
		case d.operation("/repos/{owner}/{repo}/actions/runs", "GET") == nil:
			return "this instance's API description offers no Actions runs listing"
		case !d.hasOperation("GET", "/repos/{owner}/{repo}/actions/runs/{run_id}/jobs"):
			return "this instance's API description lists Actions runs but not their jobs"
		default:
			return "this instance's API description offers no Actions job log"
		}
	case FactoryOperationMergeHeadGuard:
		return "this instance's API description merges a pull request without a head commit guard"
	}
	return "this instance's API description does not list it"
}

// presentOperations answers the operations found, in the order the factory lists
// them, so the recorded result is stable.
func presentOperations(present map[FactoryForgeOperation]bool) []string {
	out := make([]string, 0, len(present))
	for _, op := range FactoryForgeOperations {
		if present[op] {
			out = append(out, string(op))
		}
	}
	return out
}

// probeFromEndpoints asks an instance that serves no description, by trying the
// read-only endpoints. An endpoint that answers is present and a 404 means
// absent (decision 2).
//
// Only reads are tried. An operation that is a write — a merge, a branch
// delete, a retarget — cannot be probed without changing something, so it is
// left as the family claims it: the probe never reports absent what it did not
// observe absent, and a refusal is never made on a guess.
func probeFromEndpoints(ctx context.Context, client *http.Client, repo Repo, root string, cred Credential) ([]string, forgeProbeResult) {
	result := forgeProbeResult{reasons: map[FactoryForgeOperation]string{}}
	present := map[FactoryForgeOperation]bool{
		// The shared API this family documents for both products. A write
		// cannot be probed read-only, so none of these is refused for lack of
		// evidence.
		FactoryOperationObserveCI:      true,
		FactoryOperationFind:           true,
		FactoryOperationRead:           true,
		FactoryOperationDraft:          true,
		FactoryOperationDescription:    true,
		FactoryOperationRetarget:       true,
		FactoryOperationDeleteBranch:   true,
		FactoryOperationMerge:          true,
		FactoryOperationMergeHeadGuard: true,
	}

	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		return presentOperations(present), result
	}
	apiRoot := root + "/api/v1"
	repoRoot := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)

	// The CI reads, walked in the order a failed status's log is found in:
	// the runs first, then a run's jobs, then a job's log. Each is recorded on
	// its own, so the forge reads only what this instance actually answers
	// (decision 4).
	present[FactoryOperationCILogs] = false
	runs, runsAnswered := probeRunIDs(ctx, client, apiRoot, repoRoot, cred)
	result.actions.Runs = runsAnswered
	switch {
	case !runsAnswered:
		result.reasons[FactoryOperationCILogs] = "this instance answers no Actions runs endpoint"
	default:
		jobs, jobIDs := probeRunJobs(ctx, client, apiRoot, repoRoot, runs, cred)
		result.actions.Jobs = jobs
		if !jobs {
			result.reasons[FactoryOperationCILogs] = "this instance answers the Actions runs endpoint but not a run's jobs"
			break
		}
		logs := probeJobLogs(ctx, client, apiRoot, repoRoot, jobIDs, cred)
		result.actions.Logs = logs
		if logs {
			present[FactoryOperationCILogs] = true
			break
		}
		result.reasons[FactoryOperationCILogs] = "this instance answers the Actions job listing but not a job's log"
	}
	return presentOperations(present), result
}

// probeRunIDs tries the Actions runs endpoint and answers up to two run ids,
// which the jobs probe asks about. ok is false when the endpoint is absent.
func probeRunIDs(ctx context.Context, client *http.Client, apiRoot, repoRoot string, cred Credential) (ids []int64, ok bool) {
	status, body, err := forgeProbeDo(ctx, client, "GET", apiRoot+repoRoot+"/actions/runs?limit=2", cred)
	if err != nil || status != http.StatusOK {
		return nil, false
	}
	var page struct {
		Runs []struct {
			ID int64 `json:"id"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, false
	}
	for _, run := range page.Runs {
		if run.ID != 0 {
			ids = append(ids, run.ID)
		}
	}
	return ids, true
}

// probeRunJobs tries a run's jobs endpoint and answers up to two job ids. ok is
// false when the endpoint is absent, which an instance that serves runs but not
// jobs says with a 404.
func probeRunJobs(ctx context.Context, client *http.Client, apiRoot, repoRoot string, runIDs []int64, cred Credential) (ok bool, jobIDs []int64) {
	answered := false
	for _, runID := range runIDs {
		endpoint := fmt.Sprintf("%s%s/actions/runs/%d/jobs?limit=2", apiRoot, repoRoot, runID)
		status, body, err := forgeProbeDo(ctx, client, "GET", endpoint, cred)
		if err != nil {
			continue
		}
		if status == http.StatusOK {
			answered = true
			var page struct {
				Jobs []struct {
					ID int64 `json:"id"`
				} `json:"jobs"`
			}
			// Forgejo answers this endpoint with a bare array rather than the
			// Gitea wrapper, so both shapes are read here; which one an
			// instance serves is a divergence the probe must not trip over.
			if json.Unmarshal(body, &page) == nil {
				for _, job := range page.Jobs {
					if job.ID != 0 {
						jobIDs = append(jobIDs, job.ID)
					}
				}
			} else {
				var bare []struct {
					ID int64 `json:"id"`
				}
				if json.Unmarshal(body, &bare) == nil {
					for _, job := range bare {
						if job.ID != 0 {
							jobIDs = append(jobIDs, job.ID)
						}
					}
				}
			}
			break
		}
	}
	if !answered && len(runIDs) > 0 {
		return false, nil
	}
	// With no run to ask about, the jobs endpoint answered nothing either way;
	// report it present so an idle instance is not refused for an operation it
	// has simply not needed yet.
	return true, jobIDs
}

// probeJobLogs tries a job's log endpoint.
func probeJobLogs(ctx context.Context, client *http.Client, apiRoot, repoRoot string, jobIDs []int64, cred Credential) bool {
	if len(jobIDs) == 0 {
		return true
	}
	for _, jobID := range jobIDs {
		status, _, err := forgeProbeDo(ctx, client, "GET",
			fmt.Sprintf("%s%s/actions/jobs/%d/logs", apiRoot, repoRoot, jobID), cred)
		if err != nil {
			continue
		}
		if status == http.StatusOK {
			return true
		}
	}
	return false
}

// forgeAPIDescription is the part of a published swagger description the probe
// reads: the paths it offers, and the definitions a request body names.
type forgeAPIDescription struct {
	Paths       map[string]map[string]forgeAPIOperation `json:"paths"`
	Definitions map[string]forgeAPIDefinition           `json:"definitions"`
}

type forgeAPIOperation struct {
	Parameters []forgeAPIParameter `json:"parameters"`
}

type forgeAPIParameter struct {
	Name   string `json:"name"`
	In     string `json:"in"`
	Schema struct {
		Ref string `json:"$ref"`
	} `json:"schema"`
}

type forgeAPIDefinition struct {
	Properties map[string]json.RawMessage `json:"properties"`
}

// operation answers the operation a description lists for a path and method, or
// nil when it lists none.
func (d forgeAPIDescription) operation(path, method string) *forgeAPIOperation {
	want := normaliseAPIPath(path)
	for listed, methods := range d.Paths {
		if normaliseAPIPath(listed) != want {
			continue
		}
		for listedMethod, op := range methods {
			// The body is copied so the caller can read it after the range
			// variable is gone.
			if strings.EqualFold(listedMethod, method) {
				copied := op
				return &copied
			}
		}
	}
	return nil
}

// hasOperation reports whether the description lists an operation at all.
func (d forgeAPIDescription) hasOperation(method, path string) bool {
	return d.operation(path, method) != nil
}

// bodyHas reports whether an operation's request body can carry a field. The
// two products name the same body with different definition names by version,
// so the field is looked for in whichever definition the parameter points at.
func (d forgeAPIDescription) bodyHas(op *forgeAPIOperation, property string) bool {
	if op == nil {
		return false
	}
	for _, param := range op.Parameters {
		if param.In != "body" {
			continue
		}
		name := strings.TrimPrefix(param.Schema.Ref, "#/definitions/")
		if name == "" {
			continue
		}
		if _, ok := d.Definitions[name].Properties[property]; ok {
			return true
		}
	}
	return false
}

// queryHas reports whether an operation accepts a query parameter.
func (d forgeAPIDescription) queryHas(op *forgeAPIOperation, name string) bool {
	if op == nil {
		return false
	}
	for _, param := range op.Parameters {
		if param.In == "query" && param.Name == name {
			return true
		}
	}
	return false
}

// normaliseAPIPath replaces every path parameter with one token, so two
// descriptions that name the same route with different parameter names —
// {run} on Gitea and {run_id} on Forgejo — are the same path.
func normaliseAPIPath(path string) string {
	var b strings.Builder
	depth := 0
	for _, r := range path {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				b.WriteString("{}")
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}
