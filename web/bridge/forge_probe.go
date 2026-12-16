package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
//
// "Could not ask" and "asked and learned" are different answers. Only a 404 is
// a 404: a 401, a 403, a 5xx, a body this file cannot decode, or a transport
// error says nothing about what the instance offers. So a read that failed
// decides nothing, and a probe whose reads all failed is an error rather than a
// result — the repository keeps the record it had, and nothing is cached.

// forgeProbeTTL is how long one probe's answer is reused. The factory
// preflights often — every handoff and every recovery — and an instance's API
// does not change between two of them.
const forgeProbeTTL = 10 * time.Minute

// forgeProbeTimeout bounds the whole probe: three or four reads of one
// instance, after which the answer is "could not tell" rather than a wait.
const forgeProbeTimeout = 15 * time.Second

// errForgeProbeUnreachable marks a probe that reached nothing at all: not one
// read got an answer, so nothing was learned about the instance. It is the
// "could not ask" half of the distinction this file rests on, and the consumers
// answer it as the design says — the repository keeps the record it had,
// nothing is cached, and the family's capabilities stay claimed, so a temporary
// outage never becomes a refusal (design F7). A fault in the repository's own
// entry, such as no API base to probe, is a different error and stays the
// caller's to refuse.
var errForgeProbeUnreachable = errors.New("bridge: the forge instance answered none of the probe's reads")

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
	// observed counts the reads the instance answered definitively — a 200, or
	// the 404 the design's discriminator rests on. Zero means the probe never
	// reached the instance, which is "could not ask" rather than a result.
	observed int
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
// It is best-effort in one direction only: a probe that cannot answer records
// nothing, so the previous record stays in place and the forge keeps whatever
// the declaration says. That is the same degradation the capability report has
// had since plan 1 — a probe that cannot answer is not a refusal — and it means
// registering a repository never fails because an instance is briefly down.
//
// The record is stored on its own rather than by writing the caller's whole
// repository back. A preflight reads the repository before trust, workspace
// resolution and the probe itself, and the poller records its own bookkeeping
// on the same record meanwhile, so a whole-record write here would silently
// revert it; see Workspace.PutRepoProbe.
func recordForgeProbe(ctx context.Context, ws *Workspace, forge Forge, repo Repo, cred Credential) (string, error) {
	prober, ok := forge.(forgeProber)
	if !ok {
		return "", nil
	}
	probe, err := prober.ProbeInstance(ctx, repo, cred)
	if err != nil {
		// Could not ask: what the repository already records is left alone.
		return "", nil
	}
	// A repository whose declaration and instance disagree keeps working for
	// every operation the probe found; the notice is what tells the person
	// which kind to declare. It is read back every time, so a declaration
	// fixed on the repository clears it.
	notice := probe.Notice
	if ws == nil {
		return notice, nil
	}
	return notice, ws.PutRepoProbe(repo.ID, &probe)
}

// probeForge answers the cached result, or probes the instance and caches it.
func probeForge(ctx context.Context, client *http.Client, repo Repo, cred Credential) (forgeProbeResult, error) {
	// The key carries the credential the answer was read with: a repository
	// re-registered against a different token asks a different question, and
	// must not read the previous token's answer for ten minutes.
	key := repo.ID + "|" + repo.APIBase + "|" + repo.Forge + "|" + repo.CredRef
	forgeProbeMu.Lock()
	cached, ok := forgeProbeEntries[key]
	now := forgeProbeNow()
	forgeProbeMu.Unlock()
	if ok && now.Sub(cached.at) < forgeProbeTTL {
		return cached.result, nil
	}
	result, err := probeForgeInstance(ctx, client, repo, cred)
	if err != nil {
		// A probe that could not ask is not cached: the next preflight tries
		// again, so a momentarily unreachable instance does not hold an answer
		// for ten minutes, and the repository's previous record stands.
		return forgeProbeResult{}, err
	}
	// The entry is stamped when the probe finished rather than when it started,
	// so a slow probe does not arrive already aged by its own duration, and the
	// expired entries are dropped here rather than only skipped on read.
	stamped := forgeProbeNow()
	forgeProbeMu.Lock()
	for stale, entry := range forgeProbeEntries {
		if stamped.Sub(entry.at) >= forgeProbeTTL {
			delete(forgeProbeEntries, stale)
		}
	}
	forgeProbeEntries[key] = forgeProbeCacheEntry{result: result, at: stamped}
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
	//
	// Only that 404 names a product. Any other answer — a 401, a 500, a proxy's
	// page, a body with no version in it — leaves the product unrecorded, and
	// the declared kind decides which shapes to read: calling such an instance
	// Gitea would read a Forgejo's Actions with Gitea's shapes and manufacture a
	// notice telling a forgejo repository to declare itself gitea.
	observed := 0
	version, read := forgeGETVersion(ctx, client, root+"/api/forgejo/v1/version", cred)
	observed += read.observed()
	switch read {
	case probePresent:
		probe.Product, probe.Version = ForgeProductForgejo, version
	case probeAbsent:
		probe.Product = ForgeProductGitea
	}
	if probe.Product != ForgeProductForgejo {
		version, read := forgeGETVersion(ctx, client, root+"/api/v1/version", cred)
		observed += read.observed()
		if read == probePresent {
			probe.Version = version
		}
	}
	// A repository declared as one product whose instance reports the other
	// keeps working for every operation the probe finds, and says which kind
	// to declare (decision 3). An unrecorded product is not a disagreement.
	if repo.Forge != "" && probe.Product != "" && repo.Forge != probe.Product {
		probe.Notice = fmt.Sprintf("this instance is %s; declare the repository's forge as %s", probe.Product, probe.Product)
	}

	// The description decides what the instance offers.
	description, read := forgeGETDescription(ctx, client, root+"/swagger.v1.json", cred)
	observed += read.observed()
	if read == probePresent {
		operations, result := probeFromDescription(description)
		probe.Source = "description"
		probe.Operations = operations
		result.probe = probe
		result.observed += observed
		return result, nil
	}
	// No description to read — the instance serves none, or this probe could
	// not make the read — so the read-only endpoints are asked instead, and the
	// record says that is how the answer was reached.
	operations, result := probeFromEndpoints(ctx, client, repo, root, cred)
	probe.Source = "endpoints"
	probe.Operations = operations
	result.probe = probe
	result.observed += observed
	if result.observed == 0 {
		// Not one read reached the instance. That is "could not ask", not an
		// answer: the caller keeps the record it had and the cache stays empty,
		// so a proxy in the way cannot rewrite a working repository's probe.
		return forgeProbeResult{}, fmt.Errorf("%w: %s", errForgeProbeUnreachable, root)
	}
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

// probeRead is what one read of an instance learned, and it is the whole
// discipline of this file: only a 404 is an absence (decision 2). A 401, a 403,
// a 5xx, a body the probe cannot decode, or a transport error is "could not
// ask", and an operation the probe did not observe absent stays claimed — the
// probe refines what a forge may do; it never refuses one on a guess, and it
// never records "absent" for an endpoint that a bad token hid.
type probeRead int

const (
	// probeUnknown: the instance did not say. Nothing follows from it.
	probeUnknown probeRead = iota
	// probePresent: the endpoint answered.
	probePresent
	// probeAbsent: a 404, the design's discriminator.
	probeAbsent
)

// classifyProbeRead classifies one read's status and transport error.
// forgeProbeDo answers a non-nil error when no response arrived at all, and also
// when a response arrived but its body could not be read or was over the size
// limit; both are "could not ask", which is why only a status is ever decisive
// and a present read is the one case that has to say something.
func classifyProbeRead(status int, err error) probeRead {
	switch {
	case err != nil:
		return probeUnknown
	case status == http.StatusNotFound:
		return probeAbsent
	case status >= 200 && status < 300:
		return probePresent
	}
	return probeUnknown
}

// observed counts a read the instance answered definitively, so a probe where
// every read failed is told apart from one that asked and learned.
func (r probeRead) observed() int {
	if r == probeUnknown {
		return 0
	}
	return 1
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

// forgeGETVersion reads one version endpoint, and answers what the read
// learned: present with the version it reports, absent when the instance
// answers 404, unknown for any other answer or a body with no version in it.
func forgeGETVersion(ctx context.Context, client *http.Client, endpoint string, cred Credential) (string, probeRead) {
	status, body, err := forgeProbeDo(ctx, client, "GET", endpoint, cred)
	switch read := classifyProbeRead(status, err); read {
	case probePresent:
		var resp struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(body, &resp) != nil || resp.Version == "" {
			// The endpoint answered, but not with a version this probe can
			// read: nothing is learned about the product from it.
			return "", probeUnknown
		}
		return resp.Version, probePresent
	default:
		return "", read
	}
}

// forgeGETDescription reads the instance's published API description, with the
// same three answers: present with the description, absent on a 404, unknown
// when the read failed or the body lists no paths.
func forgeGETDescription(ctx context.Context, client *http.Client, endpoint string, cred Credential) (forgeAPIDescription, probeRead) {
	status, body, err := forgeProbeDo(ctx, client, "GET", endpoint, cred)
	if read := classifyProbeRead(status, err); read != probePresent {
		return forgeAPIDescription{}, read
	}
	var description forgeAPIDescription
	if json.Unmarshal(body, &description) != nil || len(description.Paths) == 0 {
		return forgeAPIDescription{}, probeUnknown
	}
	return description, probePresent
}

// probeFromDescription reads which of the factory's operations an API
// description offers. Every operation it finds is present; one it does not find
// carries the reason a refusal can repeat.
func probeFromDescription(d forgeAPIDescription) ([]string, forgeProbeResult) {
	result := forgeProbeResult{reasons: map[FactoryForgeOperation]string{}}
	present := map[FactoryForgeOperation]bool{}

	// observe CI: the commit statuses are the evidence on this family
	// (design F2), and every instance that reports CI reports them here.
	present[FactoryOperationObserveCI] = d.hasOperation("GET", "/repos/{owner}/{repo}/commits/{ref}/statuses")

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

	// The Gitea family's API offers no failed-job re-run at all, so that
	// operation is always absent. Reading one check's conclusion on another
	// commit uses the same commit statuses endpoint observe CI reads.
	present[FactoryOperationReRunCheck] = false
	present[FactoryOperationReadCheck] = present[FactoryOperationObserveCI]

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
	case FactoryOperationReRunCheck:
		return "this instance's API description offers no failed-job re-run"
	case FactoryOperationReadCheck:
		return "this instance's API description offers no commit statuses"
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
		FactoryOperationReadCheck:      true,
	}
	// The Gitea family's API offers no failed-job re-run, so the re-run
	// operation is reported absent with a reason of its own.
	result.reasons[FactoryOperationReRunCheck] = "this instance's API offers no failed-job re-run"

	owner, name, err := parseOwnerRepo(repo.URL)
	if err != nil {
		// Nothing could be asked, so nothing is recorded as absent either: the
		// CI reads stay claimed and the reason says why they were not checked.
		result.reasons[FactoryOperationCILogs] = "the repository's url could not be read, so its Actions endpoints were not asked"
		return presentOperations(present), result
	}
	apiRoot := root + "/api/v1"
	repoRoot := "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)

	// The CI reads, walked in the order a failed status's log is found in: the
	// runs first, then a run's jobs, then a job's log. Each is recorded on its
	// own, so the forge reads only what this instance actually answers
	// (decision 4), and only a 404 records an absence — a read the instance
	// refused or failed leaves all three claimed, so an expired token degrades
	// one check at use instead of stripping a capability from the record.
	present[FactoryOperationCILogs] = false
	runs, runsRead := probeRunIDs(ctx, client, apiRoot, repoRoot, cred)
	result.observed += runsRead.observed()
	switch runsRead {
	case probeAbsent:
		result.reasons[FactoryOperationCILogs] = "this instance answers no Actions runs endpoint"
	case probeUnknown:
		claimActionsReads(&result, present)
	default:
		result.actions.Runs = true
		jobsRead, jobIDs := probeRunJobs(ctx, client, apiRoot, repoRoot, runs, cred)
		result.observed += jobsRead.observed()
		switch jobsRead {
		case probeAbsent:
			result.reasons[FactoryOperationCILogs] = "this instance answers the Actions runs endpoint but not a run's jobs"
		case probeUnknown:
			claimActionsReads(&result, present)
		default:
			result.actions.Jobs = true
			logsRead := probeJobLogs(ctx, client, apiRoot, repoRoot, jobIDs, cred)
			result.observed += logsRead.observed()
			switch logsRead {
			case probeAbsent:
				result.reasons[FactoryOperationCILogs] = "this instance answers the Actions job listing but not a job's log"
			case probeUnknown:
				claimActionsReads(&result, present)
			default:
				result.actions.Logs = true
				present[FactoryOperationCILogs] = true
			}
		}
	}
	return presentOperations(present), result
}

// claimActionsReads marks the three Actions reads claimed, for an instance the
// probe could not ask about them: an operation it did not observe absent stays
// claimed, and the check degrades at use rather than at the record.
func claimActionsReads(result *forgeProbeResult, present map[FactoryForgeOperation]bool) {
	result.actions = forgeActionsReads{Runs: true, Jobs: true, Logs: true}
	present[FactoryOperationCILogs] = true
}

// probeRunIDs tries the Actions runs endpoint and answers up to two run ids,
// which the jobs probe asks about. An instance that serves no runs listing says
// so with a 404; a refused or failed read answers unknown.
func probeRunIDs(ctx context.Context, client *http.Client, apiRoot, repoRoot string, cred Credential) ([]int64, probeRead) {
	status, body, err := forgeProbeDo(ctx, client, "GET", apiRoot+repoRoot+"/actions/runs?limit=2", cred)
	if read := classifyProbeRead(status, err); read != probePresent {
		return nil, read
	}
	var page struct {
		Runs []probeJobRef `json:"workflow_runs"`
	}
	if json.Unmarshal(body, &page) != nil {
		// The endpoint answered, but this probe could not read the page: that
		// says nothing about whether a run's jobs or a job's log are served.
		return nil, probePresent
	}
	return probeJobIDList(page.Runs), probePresent
}

// probeRunJobs tries a run's jobs endpoint and answers what the reads learned,
// plus up to two job ids. An instance that serves runs but not their jobs says
// so with a 404; a refused or failed read answers unknown.
func probeRunJobs(ctx context.Context, client *http.Client, apiRoot, repoRoot string, runIDs []int64, cred Credential) (probeRead, []int64) {
	if len(runIDs) == 0 {
		// With no run to ask about, the endpoint answered nothing either way:
		// report it present so an idle instance is not refused for an operation
		// it has simply not needed yet.
		return probePresent, nil
	}
	read := probeUnknown
	for _, runID := range runIDs {
		endpoint := fmt.Sprintf("%s%s/actions/runs/%d/jobs?limit=2", apiRoot, repoRoot, runID)
		status, body, err := forgeProbeDo(ctx, client, "GET", endpoint, cred)
		switch classifyProbeRead(status, err) {
		case probePresent:
			return probePresent, probeJobIDs(body)
		case probeAbsent:
			// One run may have been pruned while another still answers, so an
			// absence is only the answer once no run served its jobs.
			read = probeAbsent
		}
	}
	return read, nil
}

// probeJobRef is one record of an Actions listing, in either product's shape.
type probeJobRef struct {
	ID int64 `json:"id"`
}

// probeJobIDs reads a run's jobs page in either shape: Gitea wraps the jobs in
// a count, and Forgejo answers a bare array (decision 4).
func probeJobIDs(body []byte) []int64 {
	var wrapped struct {
		Jobs []probeJobRef `json:"jobs"`
	}
	if json.Unmarshal(body, &wrapped) == nil && len(wrapped.Jobs) > 0 {
		return probeJobIDList(wrapped.Jobs)
	}
	var bare []probeJobRef
	if json.Unmarshal(body, &bare) == nil {
		return probeJobIDList(bare)
	}
	return nil
}

// probeJobIDList answers the ids of a listing, skipping any the instance left
// unnamed.
func probeJobIDList(jobs []probeJobRef) []int64 {
	var ids []int64
	for _, job := range jobs {
		if job.ID != 0 {
			ids = append(ids, job.ID)
		}
	}
	return ids
}

// probeJobLogs tries a job's log endpoint, the last of the three reads that
// lead to a failed status's log.
func probeJobLogs(ctx context.Context, client *http.Client, apiRoot, repoRoot string, jobIDs []int64, cred Credential) probeRead {
	if len(jobIDs) == 0 {
		return probePresent
	}
	read := probeUnknown
	for _, jobID := range jobIDs {
		status, _, err := forgeProbeDo(ctx, client, "GET",
			fmt.Sprintf("%s%s/actions/jobs/%d/logs", apiRoot, repoRoot, jobID), cred)
		switch classifyProbeRead(status, err) {
		case probePresent:
			return probePresent
		case probeAbsent:
			read = probeAbsent
		}
	}
	return read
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
