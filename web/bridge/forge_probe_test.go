package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The probe's tests drive the real probe against instances that answer the way
// the published descriptions do: the recorded Forgejo description under
// testdata/forgejo/, and small servers that answer one endpoint each. They hold
// what decision 2 asks for — that the description decides, that an instance
// without one is met by its read-only endpoints, and that the product is read
// from the instance rather than assumed from the declaration.

// forgejoDescription loads the recorded Forgejo API description: a current
// Forgejo release's published swagger.v1.json, reduced to the operations the
// factory reads. It is the same record the Forgejo fake is built from, so a
// change to the fields the probe reads shows up here first.
func forgejoDescription(t *testing.T) forgeAPIDescription {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "forgejo", "swagger.json"))
	if err != nil {
		t.Fatalf("read the recorded Forgejo description: %v", err)
	}
	var description forgeAPIDescription
	if err := json.Unmarshal(raw, &description); err != nil {
		t.Fatalf("decode the recorded Forgejo description: %v", err)
	}
	if len(description.Paths) == 0 {
		t.Fatal("the recorded description lists no paths")
	}
	return description
}

// probeRepo is a repository whose instance is the server under test.
func probeRepo(t *testing.T, server *httptest.Server, kind string) Repo {
	t.Helper()
	return Repo{
		ID:      "probe-repo",
		URL:     "https://code.example.com/owner/repo.git",
		Forge:   kind,
		APIBase: server.URL + "/api/v1",
	}
}

// TestProbeReadsCapabilitiesFromTheDescription: what an instance's published
// description lists decides what the factory may ask it for, and an operation
// the description does not list is absent with the instance's own reason rather
// than refused for its version (design F7, decision 2).
func TestProbeReadsCapabilitiesFromTheDescription(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	full := forgejoDescription(t)
	operations, result := probeFromDescription(full)

	// The full recorded description offers every operation the factory asks
	// for except a check re-run, which the Gitea family's API does not have; it
	// is reported absent with a reason of its own.
	for _, op := range FactoryForgeOperations {
		if op == FactoryOperationReRunCheck {
			if _, absent := result.reasons[op]; !absent {
				t.Fatalf("the recorded description claims %q, which the Gitea family's API does not offer", op)
			}
			continue
		}
		if _, absent := result.reasons[op]; absent {
			t.Fatalf("the recorded description is missing %q: %s", op, result.reasons[op])
		}
	}
	if len(operations) != len(FactoryForgeOperations)-1 {
		t.Fatalf("the recorded description offers %d operations, the factory asks for %d (one without a Gitea-family API)",
			len(operations), len(FactoryForgeOperations))
	}

	// A customized instance: the description a smaller Forgejo publishes. The
	// merge carries no head guard and there is no job log endpoint, and both
	// are reported absent with a reason that names what the instance does not
	// serve.
	reduced := forgejoDescription(t)
	delete(reduced.Paths, "/repos/{owner}/{repo}/actions/jobs/{job_id}/logs")
	delete(reduced.Definitions["MergePullRequestOption"].Properties, "head_commit_id")

	_, reducedResult := probeFromDescription(reduced)
	if _, absent := reducedResult.reasons[FactoryOperationMergeHeadGuard]; !absent {
		t.Fatal("a description whose merge carries no head guard still claims the guard")
	}
	if reason := reducedResult.reasons[FactoryOperationMergeHeadGuard]; !strings.Contains(reason, "head commit guard") {
		t.Fatalf("the absent guard is reported as %q, want it to name the guard", reason)
	}
	if _, absent := reducedResult.reasons[FactoryOperationCILogs]; !absent {
		t.Fatal("a description without a job log endpoint still claims CI logs")
	}
	// The other operations are unaffected: what the description kept, the
	// factory keeps.
	for _, op := range []FactoryForgeOperation{FactoryOperationObserveCI, FactoryOperationFind, FactoryOperationRead, FactoryOperationDraft, FactoryOperationMerge} {
		if reason, absent := reducedResult.reasons[op]; absent {
			t.Fatalf("%q was reported absent: %s", op, reason)
		}
	}

	// The same description served by a real instance: the probe reads it over
	// HTTP and records the operations present, the product and its version.
	description := forgejoDescription(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/forgejo/v1/version":
			_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
		case "/swagger.v1.json":
			out, err := json.Marshal(description)
			if err != nil {
				t.Errorf("marshal the description: %v", err)
				return
			}
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	probe, err := ProbeForge(context.Background(), srv.Client(), probeRepo(t, srv, "forgejo"), Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("probe the instance: %v", err)
	}
	if probe.Source != "description" {
		t.Fatalf("the probe answered from %q, want the description", probe.Source)
	}
	if probe.Product != ForgeProductForgejo {
		t.Fatalf("the probe read the product as %q, want %q", probe.Product, ForgeProductForgejo)
	}
	if probe.Version != "17.0.0" {
		t.Fatalf("the probe read version %q, want 17.0.0", probe.Version)
	}
	if len(probe.Operations) != len(FactoryForgeOperations)-1 {
		t.Fatalf("the recorded probe offers %d operations, want %d: %v",
			len(probe.Operations), len(FactoryForgeOperations)-1, probe.Operations)
	}
	if containsOperation(probe.Operations, FactoryOperationReRunCheck) {
		t.Fatal("a Gitea-family instance offers a check re-run it has no API for")
	}
	if probe.Notice != "" {
		t.Fatalf("a forgejo repository on a Forgejo instance carries the notice %q", probe.Notice)
	}
}

// TestProbeWithoutADescriptionTriesReadOnlyEndpoints: an instance that serves no
// description is probed by trying its read-only endpoints, where an endpoint
// that answers is present and a 404 means absent (design F7, decision 2).
func TestProbeWithoutADescriptionTriesReadOnlyEndpoints(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	// An instance that serves the runs but not a run's jobs: the description is
	// absent, so the probe finds the boundary by asking.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/repos/owner/repo/actions/runs":
			_, _ = w.Write([]byte(`{"total_count":1,"workflow_runs":[{"id":7,"head_sha":"head-1"}]}`))
		case r.URL.Path == "/api/v1/repos/owner/repo/actions/runs/7/jobs":
			http.NotFound(w, r)
		default:
			// No version endpoint and no description: the instance is the
			// description-less case the fallback exists for.
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	probe, err := ProbeForge(context.Background(), srv.Client(), probeRepo(t, srv, "gitea"), Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("probe the instance: %v", err)
	}
	if probe.Source != "endpoints" {
		t.Fatalf("the probe answered from %q, want the endpoints", probe.Source)
	}
	if strings.Contains(strings.Join(probe.Operations, ","), string(FactoryOperationCILogs)) {
		t.Fatalf("an instance that serves runs but no jobs offers CI logs: %v", probe.Operations)
	}
	// What was never asked is not refused: a write cannot be probed read-only,
	// so the shared API's operations stay claimed.
	for _, op := range []FactoryForgeOperation{FactoryOperationMergeHeadGuard, FactoryOperationMerge, FactoryOperationDeleteBranch} {
		if !containsOperation(probe.Operations, op) {
			t.Fatalf("a read-only probe refused %q, which it never observed absent", op)
		}
	}
	if containsOperation(probe.Operations, FactoryOperationReRunCheck) {
		t.Fatal("a Gitea-family instance offers a check re-run it has no API for")
	}

	// An instance that serves nothing at all: no description, no version, no
	// Actions. The probe still answers, and says which read is missing.
	empty := httptest.NewServer(http.NotFoundHandler())
	defer empty.Close()
	probe, err = ProbeForge(context.Background(), empty.Client(), probeRepo(t, empty, "gitea"), Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("probe an empty instance: %v", err)
	}
	if probe.Source != "endpoints" {
		t.Fatalf("the empty instance answered from %q, want the endpoints", probe.Source)
	}
	if containsOperation(probe.Operations, FactoryOperationCILogs) {
		t.Fatal("an instance with no Actions at all offers CI logs")
	}
}

// containsOperation reports whether a probe record lists one operation.
func containsOperation(operations []string, op FactoryForgeOperation) bool {
	for _, have := range operations {
		if have == string(op) {
			return true
		}
	}
	return false
}

// TestProbeTellsForgejoFromGitea: the product is read from the instance, not
// assumed from the declaration. Forgejo answers its own version endpoint and
// Gitea answers 404 there, so that is the question the probe asks (design
// finding 2).
func TestProbeTellsForgejoFromGitea(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	// A Forgejo instance: its own version endpoint answers.
	forgejo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/forgejo/v1/version":
			_, _ = w.Write([]byte(`{"version":"17.0.0+forgejo"}`))
		case "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
		case "/swagger.v1.json":
			out, _ := json.Marshal(forgejoDescription(t))
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer forgejo.Close()

	// A Gitea instance: the Forgejo endpoint is a 404 and the shared one
	// answers, exactly as the user's Gitea 1.26.4 does.
	gitea := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"1.26.4"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gitea.Close()

	// The declaration does not decide: a repository declared gitea against a
	// Forgejo instance is still read as Forgejo, and says so (decision 3).
	for _, tc := range []struct {
		name    string
		server  *httptest.Server
		kind    string
		product string
		version string
		notice  bool
	}{
		{name: "a forgejo repository on forgejo", server: forgejo, kind: "forgejo", product: ForgeProductForgejo, version: "17.0.0+forgejo"},
		{name: "a gitea repository on forgejo", server: forgejo, kind: "gitea", product: ForgeProductForgejo, version: "17.0.0+forgejo", notice: true},
		{name: "a gitea repository on gitea", server: gitea, kind: "gitea", product: ForgeProductGitea, version: "1.26.4"},
		// The mirror of the mismatch above: the notice names gitea when a
		// forgejo repository is pointed at a Gitea, so neither direction can be
		// right by accident.
		{name: "a forgejo repository on gitea", server: gitea, kind: "forgejo", product: ForgeProductGitea, version: "1.26.4", notice: true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			resetForgeProbes()
			probe, err := ProbeForge(context.Background(), tc.server.Client(), probeRepo(t, tc.server, tc.kind), Credential{Kind: "pat"})
			if err != nil {
				t.Fatalf("probe the instance: %v", err)
			}
			if probe.Product != tc.product {
				t.Fatalf("the probe read the product as %q, want %q", probe.Product, tc.product)
			}
			if probe.Version != tc.version {
				t.Fatalf("the probe read version %q, want %q", probe.Version, tc.version)
			}
			// A declaration that disagrees with the instance is a notice, never
			// a refusal: the factory keeps working for what the probe found.
			if tc.notice {
				if !strings.Contains(probe.Notice, tc.product) {
					t.Fatalf("the mismatch notice is %q, want it to name %q", probe.Notice, tc.product)
				}
			} else if probe.Notice != "" {
				t.Fatalf("a matching declaration carries the notice %q", probe.Notice)
			}
		})
	}
}

// TestProbeIsCachedPerRepository: the factory preflights often, so one answer is
// reused for ten minutes; after that the instance is asked again (design F7).
func TestProbeIsCachedPerRepository(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	repo := probeRepo(t, srv, "gitea")
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	forgeProbeNow = func() time.Time { return now }
	t.Cleanup(func() { forgeProbeNow = time.Now })

	probe := func(when string) {
		t.Helper()
		if _, err := ProbeForge(context.Background(), srv.Client(), repo, Credential{Kind: "pat"}); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
	}

	probe("the first probe")
	// One probe asks four things of an instance that serves nothing: the two
	// version endpoints, the description, and the Actions runs endpoint the
	// endpoint fallback starts with.
	first := calls
	if first != 4 {
		t.Fatalf("one probe made %d requests, want 4", first)
	}
	// Two more probes inside the window reuse the first answer. The count is
	// captured after the first probe and compared after each of the next two,
	// so a probe that runs shows up and a probe that does not cannot hide.
	for i := 0; i < 2; i++ {
		probe("a probe inside the window")
		if calls != first {
			t.Fatalf("probe %d inside ten minutes made %d requests in all, want the %d the first made",
				i+2, calls, first)
		}
	}

	// Past the window the instance is asked again, so an upgraded or
	// reconfigured instance is not read from a stale answer.
	now = now.Add(forgeProbeTTL + time.Minute)
	probe("a probe past the window")
	if calls != 2*first {
		t.Fatalf("a probe past the ten-minute window made %d requests in all, want %d", calls, 2*first)
	}
}

// TestProbeDoesNotCallAnUnreadableInstanceGitea: only a 404 on Forgejo's own
// version endpoint names a product (design finding 2). An instance whose
// endpoint answers anything else is not called Gitea: the product is left
// unrecorded, the declared kind decides which shapes to read, and no notice
// tells the repository to declare a kind the probe never saw.
func TestProbeDoesNotCallAnUnreadableInstanceGitea(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	description := forgejoDescription(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/forgejo/v1/version":
			// Not the 404 the discriminator rests on: a customized instance, a
			// proxy in the way, or an endpoint that is briefly broken.
			http.Error(w, "no", http.StatusInternalServerError)
		case "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"1.26.4"}`))
		case "/swagger.v1.json":
			out, err := json.Marshal(description)
			if err != nil {
				t.Errorf("marshal the description: %v", err)
				return
			}
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	probe, err := ProbeForge(context.Background(), srv.Client(), probeRepo(t, srv, "forgejo"), Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("probe the instance: %v", err)
	}
	if probe.Product != "" {
		t.Fatalf("a Forgejo version endpoint answering 500 recorded the product as %q, want it unrecorded", probe.Product)
	}
	if probe.Version != "1.26.4" {
		t.Fatalf("the probe read version %q, want the shared endpoint's 1.26.4", probe.Version)
	}
	if probe.Notice != "" {
		t.Fatalf("an unrecorded product carried the notice %q", probe.Notice)
	}
	if probe.Source != "description" {
		t.Fatalf("the probe answered from %q, want the description", probe.Source)
	}
}

// TestProbeCouldNotAskIsNotAnAnswer: a probe where no read reached the instance
// is an error rather than a result. Nothing is cached, so the next preflight
// asks again, and the repository keeps the record it had — a proxy in the way
// cannot rewrite a working repository's probe for ten minutes (design F7).
func TestProbeCouldNotAskIsNotAnAnswer(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	// A server that has closed its listener: every read is a transport failure,
	// as it is when the instance is down or a proxy drops the connection.
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	repo := Repo{
		ID:      "unreachable",
		URL:     "https://code.example.com/owner/repo.git",
		Forge:   "forgejo",
		CredRef: "pat1",
		APIBase: srv.URL + "/api/v1",
	}

	if _, err := ProbeForge(context.Background(), srv.Client(), repo, Credential{Kind: "pat"}); err == nil {
		t.Fatal("a probe that reached nothing answered as though it had")
	}
	forgeProbeMu.Lock()
	cached := len(forgeProbeEntries)
	forgeProbeMu.Unlock()
	if cached != 0 {
		t.Fatalf("%d probe answers were cached after a probe that reached nothing", cached)
	}

	// The repository keeps the record it had, and nothing else on it moves.
	ws := NewWorkspace(filepath.Join(t.TempDir(), "workspace.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	previous := ForgeProbe{
		Product:    ForgeProductForgejo,
		Version:    "17.0.0",
		Operations: []string{string(FactoryOperationRead)},
		Source:     "description",
	}
	stored := repo
	stored.Probe = &previous
	stored.LastPolled = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	if err := ws.PutRepo(stored); err != nil {
		t.Fatalf("put repo: %v", err)
	}
	forge, err := ForgeFor(stored, srv.Client())
	if err != nil {
		t.Fatalf("build the forge: %v", err)
	}
	if _, err := recordForgeProbe(context.Background(), ws, forge, stored, Credential{Kind: "pat"}); err != nil {
		t.Fatalf("record the probe: %v", err)
	}
	got, ok := ws.Repo(stored.ID)
	if !ok {
		t.Fatal("the repository was not stored")
	}
	if got.Probe == nil || !reflect.DeepEqual(*got.Probe, previous) {
		t.Fatalf("a probe that reached nothing replaced the record with %+v", got.Probe)
	}
}

// TestProbeKeepsActionsClaimedWhenTheInstanceRefusesTheRead: an expired token or
// a permission error is not an absence. Only a 404 strips a capability from the
// record, so an Actions read the instance refused leaves CI logs claimed — the
// check then degrades at use — and the record carries no claim that the instance
// answers no Actions at all (decision 2).
func TestProbeKeepsActionsClaimedWhenTheInstanceRefusesTheRead(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"1.26.4"}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/repos/"):
			// The token here may not read this instance's Actions.
			http.Error(w, "token does not have the required scope", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	result, err := probeForge(context.Background(), srv.Client(), probeRepo(t, srv, "gitea"), Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("probe the instance: %v", err)
	}
	if !containsOperation(result.probe.Operations, FactoryOperationCILogs) {
		t.Fatalf("a 403 on the Actions endpoint stripped CI logs from the record: %v", result.probe.Operations)
	}
	if want := (forgeActionsReads{Runs: true, Jobs: true, Logs: true}); result.actions != want {
		t.Fatalf("a refused Actions read recorded %+v, want all three reads claimed", result.actions)
	}
	if reason := result.reasons[FactoryOperationCILogs]; reason != "" {
		t.Fatalf("a refused read was recorded as an absence, with the reason %q", reason)
	}
}

// TestProbeRecordKeepsThePollersBookkeeping: the probe's answer is stored on its
// own, so a preflight that read the repository before a probe of up to fifteen
// seconds cannot revert what the poller recorded meanwhile (design F7).
func TestProbeRecordKeepsThePollersBookkeeping(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	ws := NewWorkspace(filepath.Join(t.TempDir(), "workspace.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	repo := probeRepo(t, srv, "gitea")
	repo.CredRef = "pat1"
	repo.LastPolled = time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	if err := ws.PutRepo(repo); err != nil {
		t.Fatalf("put repo: %v", err)
	}
	// The preflight's snapshot, read before trust, workspace resolution and the
	// probe.
	snapshot := repo

	// Meanwhile the poller records its own bookkeeping on the same record.
	polled, ok := ws.Repo(repo.ID)
	if !ok {
		t.Fatal("the repository was not stored")
	}
	polled.LastPolled = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	polled.LastPollErr = "issue poll failed"
	if err := ws.PutRepo(polled); err != nil {
		t.Fatalf("record the poll: %v", err)
	}

	forge, err := ForgeFor(snapshot, srv.Client())
	if err != nil {
		t.Fatalf("build the forge: %v", err)
	}
	if _, err := recordForgeProbe(context.Background(), ws, forge, snapshot, Credential{Kind: "pat"}); err != nil {
		t.Fatalf("record the probe: %v", err)
	}

	stored, ok := ws.Repo(repo.ID)
	if !ok {
		t.Fatal("the repository was not stored")
	}
	if stored.Probe == nil {
		t.Fatal("the probe was not recorded")
	}
	if stored.LastPolled != polled.LastPolled || stored.LastPollErr != polled.LastPollErr {
		t.Fatalf("the probe reverted the poller's bookkeeping: LastPolled %q, LastPollErr %q",
			stored.LastPolled, stored.LastPollErr)
	}
}
