package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testFleet(t *testing.T) *Fleet {
	t.Helper()
	return newTestFleetWithLimit(t, 4)
}

func testFleetWithVersion(t *testing.T, version string) *Fleet {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	// The state directory is real and short: a plain local agent runs on its
	// project's child (P4 D10 decision 2), and that child's viewer socket
	// lives under it.
	f := NewFleet(ws, "unused", nil, shortStateDir(t), Limits{}, version)
	bin, args, env := helperCommand("registry")
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{MarshalBin: bin, Args: args, Env: env}, nil }
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{MarshalBin: bin, Args: args, Env: env}, nil
	}
	t.Cleanup(f.Close)
	return f
}

func TestFleetCarriesTheBuildVersion(t *testing.T) {
	f := testFleetWithVersion(t, "v1.2.3")
	if f.buildVersion != "v1.2.3" {
		t.Fatalf("buildVersion = %q", f.buildVersion)
	}
}

// containerFleet builds a Fleet with the production newRuntime closure
// intact, so a container transport's ContainerConfig can be inspected.
func containerFleet(t *testing.T) *Fleet {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "unused", nil, shortStateDir(t), Limits{}, "")
	f.rootless = func() bool { return true }
	// These tests are about the container path, not about egress policy. The
	// fleet's workspace resolver answers an open workspace, so a container
	// agent is not refused here for a network policy no proxy is running to
	// enforce (that refusal has tests of its own in wsegress_followup_test.go).
	f.workspaceEgress = func(context.Context, Agent) (string, EgressSpec, error) {
		return "", EgressSpec{Mode: EgressModeOpen}, nil
	}
	t.Cleanup(f.Close)
	return f
}

// TestAPlainAgentIsAHostProcessWhenARuntimeAnswers: an agent with no
// workspace is a host process even when a container runtime answers, and the
// probe is never asked.
func TestAPlainAgentIsAHostProcessWhenARuntimeAnswers(t *testing.T) {
	f := containerFleet(t)
	probes := 0
	f.probe = func() (path, name string, ok bool) {
		probes++
		return "/usr/bin/docker", "docker", true
	}

	child, err := f.newRuntime(Agent{ID: "a1", Project: t.TempDir(), SourceKind: "local", Profile: DefaultRuntimeProfile()})
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if child.Containerized {
		t.Fatal("a plain agent's child is containerized; it is a host process")
	}
	if child.Transport != nil {
		t.Fatalf("a plain agent's child has a %T transport, want the host-process default", child.Transport)
	}
	if probes != 0 {
		t.Fatalf("the runtime probe ran %d times for a plain agent; it must not be asked", probes)
	}
}

// TestAWorkspaceAgentWithNoRuntimeIsRefused: a workspace is what needs a
// container, so with no runtime the spawn is refused rather than quietly run
// on the host.
func TestAWorkspaceAgentWithNoRuntimeIsRefused(t *testing.T) {
	f := containerFleet(t)
	f.probe = func() (path, name string, ok bool) { return "", "", false }
	a := Agent{ID: "a1", SourceKind: "git", Profile: DefaultRuntimeProfile(), Workspace: &AgentWorkspace{Name: "w"}}
	f.wsMu.Lock()
	f.wsExtras[a.ID] = wsExtras{}
	f.wsMu.Unlock()

	child, err := f.newRuntime(a)
	if child != nil {
		t.Fatalf("newRuntime returned a %T child, want none", child)
	}
	if !errors.Is(err, ErrWorkspaceNeedsRuntime) {
		t.Fatalf("newRuntime error = %v, want it to wrap ErrWorkspaceNeedsRuntime", err)
	}
}

// TestAPlainLocalAgentRunsOnItsProjectChildWhileEgressRuns: a plain local
// agent keeps its project's child even while the egress proxy is up. Only a
// workspace needs a child of its own.
func TestAPlainLocalAgentRunsOnItsProjectChildWhileEgressRuns(t *testing.T) {
	f := containerFleet(t)
	f.egress = newEgressHost(f)

	if !f.onProjectChild(Agent{ID: "a1", Project: t.TempDir(), SourceKind: "local"}) {
		t.Fatal("a plain local agent was not put on its project's child while egress runs")
	}
	if f.onProjectChild(Agent{ID: "a2", Project: t.TempDir(), SourceKind: "local", Workspace: &AgentWorkspace{Name: "w"}}) {
		t.Fatal("a workspace agent was put on its project's child; a workspace needs a container")
	}
}

// dockerProbe is a container-runtime probe that always answers docker, so
// the container path is reachable without a daemon.
func dockerProbe() (string, string, bool) { return "/usr/bin/docker", "docker", true }

// containerFleetForAgent returns a fleet whose state is on the host and an
// agent that reaches the container path: the workspace's extras are already
// computed, so no workspace store is needed.
func containerFleetForAgent(t *testing.T, userConfigDir string) (*Fleet, Agent) {
	t.Helper()
	f := containerFleet(t)
	f.SetConfigHome(userConfigDir)
	f.probe = dockerProbe
	a := Agent{
		ID: "a1", SourceKind: "git", Profile: DefaultRuntimeProfile(),
		Workspace: &AgentWorkspace{Name: "w"},
	}
	f.wsMu.Lock()
	f.wsExtras[a.ID] = wsExtras{}
	f.wsMu.Unlock()
	return f, a
}

func TestAFleetBindsItsAgentsState(t *testing.T) {
	userConfigDir := t.TempDir()
	f, a := containerFleetForAgent(t, userConfigDir)
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := child.Transport.(*containerTransport)
	if !ok {
		t.Fatalf("newRuntime gave a %T, want a container transport", child.Transport)
	}
	if tr.cfg.StateDir != f.stateDir {
		t.Errorf("cfg.StateDir = %q, want the fleet's state dir %q", tr.cfg.StateDir, f.stateDir)
	}
	if tr.cfg.HomeConfigDir != userConfigDir {
		t.Errorf("cfg.HomeConfigDir = %q, want %q", tr.cfg.HomeConfigDir, userConfigDir)
	}
	joined := strings.Join(tr.buildRunArgs(), " ")
	if strings.Contains(joined, "type=volume") {
		t.Fatalf("the fleet still mounts a volume:\n%s", joined)
	}
}

// TestAZeroContainerConfigFailsLoudly: without a state dir every state mount
// would be a relative source ("work/a1") that the runtime resolves wherever
// it likes. Production always has one (NewFleet guarantees Fleet.stateDir),
// so the empty case is pinned as a loud failure rather than a silent one.
func TestAZeroContainerConfigFailsLoudly(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("a zero-value ContainerConfig rendered run args instead of failing")
		}
	}()
	if args := newContainerTransport(ContainerConfig{}).buildRunArgs(); len(args) > 0 {
		t.Errorf("a zero-value ContainerConfig rendered run args: %q", args)
	}
}

func TestAFleetBindsTheSidecarsState(t *testing.T) {
	stateDir := t.TempDir()
	args := strings.Join(egressSidecarArgs(stateDir, "marshal-egress:dev"), " ")
	want := "--mount type=bind,source=" + filepath.Join(stateDir, egressSubpath) + ",target=" + egressMountDir
	if !strings.Contains(args, want) {
		t.Fatalf("sidecar args lack %q:\n%s", want, args)
	}
}

// spawnWithAgentVersion spawns an agent whose child reports the given
// version in its initialize response, so a version-skew test can drive the
// bridge's handshake check. It overrides the fleet's runtime factory with a
// helper child that answers initialize with agentInfo.version set to
// version, and gives a plain local agent's project child the same helper: a
// local agent runs on its project's child (P4 D10 decision 2), so that is
// the handshake the bridge reads.
func (f *Fleet) spawnWithAgentVersion(ctx context.Context, version string) (string, error) {
	bin, args, env := helperCommand("registry-version")
	env = append(env, "HELPER_VERSION="+version)
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{MarshalBin: bin, Args: args, Env: env}, nil }
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{MarshalBin: bin, Args: args, Env: env}, nil
	}
	return f.Spawn(ctx, "/p", SpawnOptions{Prompt: "x"})
}

// versionWarned reports whether a version-mismatch warning was recorded
// for the given agent.
func (f *Fleet) versionWarned(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	rt, ok := f.runtimes[id]
	return ok && rt.versionWarning
}

func TestVersionMismatchWarnsButDoesNotRefuse(t *testing.T) {
	f := testFleetWithVersion(t, "v1.2.3")
	// An agent reporting a different version must still start: a stale
	// derived image is usually a nuisance, and refusing would turn a
	// warning into an outage.
	id, err := f.spawnWithAgentVersion(context.Background(), "v1.0.0")
	if err != nil {
		t.Fatalf("a version mismatch refused the spawn: %v", err)
	}
	if !f.versionWarned(id) {
		t.Fatal("a version mismatch was not recorded")
	}
}

// TestTwoSourceBuildsWarnOfSkew: dev+<commit> is a version, so two source
// builds from different commits are skewed and warn; plain dev is no
// version at all, so it never does (decision 7).
func TestTwoSourceBuildsWarnOfSkew(t *testing.T) {
	for _, tc := range []struct {
		name          string
		bridgeVersion string
		agentVersion  string
		wantWarn      bool
	}{
		{"different commits", "dev+bbbbbbbbbbbb", "dev+aaaaaaaaaaaa", true},
		// The same commit is the same build: dev+<commit> carries one, so it
		// is compared and found equal — skew needs a difference, not merely
		// two source builds.
		{"same commit", "dev+aaaaaaaaaaaa", "dev+aaaaaaaaaaaa", false},
		{"plain dev bridge", "dev", "dev+aaaaaaaaaaaa", false},
		{"plain dev agent", "dev+bbbbbbbbbbbb", "dev", false},
		{"both plain dev", "dev", "dev", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := testFleetWithVersion(t, tc.bridgeVersion)
			id, err := f.spawnWithAgentVersion(context.Background(), tc.agentVersion)
			if err != nil {
				t.Fatalf("the spawn was refused: %v", err)
			}
			if got := f.versionWarned(id); got != tc.wantWarn {
				t.Fatalf("agent %s under bridge %s: warned = %v, want %v",
					tc.agentVersion, tc.bridgeVersion, got, tc.wantWarn)
			}
		})
	}
}

// agentStatus returns the agent's row as Snapshot reports it.
func agentStatus(t *testing.T, f *Fleet, id string) AgentStatus {
	t.Helper()
	for _, st := range f.Snapshot() {
		if st.ID == id {
			return st
		}
	}
	t.Fatalf("agent %s is not in the snapshot", id)
	return AgentStatus{}
}

// TestAnAgentsVersionWarningIsOnItsStatus: the wire carries a sentence naming
// both versions, whether the agent runs on its project's child or on a child
// of its own (decisions 4 and 5).
func TestAnAgentsVersionWarningIsOnItsStatus(t *testing.T) {
	t.Run("on a project child", func(t *testing.T) {
		f, _ := projectFleetWith(t, func(fake *fakeProjectChild) {
			fake.fakeAgent.mu.Lock()
			fake.fakeAgent.results["initialize"] = map[string]any{
				"protocolVersion": 1,
				"agentInfo":       map[string]any{"version": "v2.0.0"},
			}
			fake.fakeAgent.mu.Unlock()
		})
		f.buildVersion = "v1.0.0"
		id, err := f.Spawn(ctlContext(t), t.TempDir(), SpawnOptions{Name: "one"})
		if err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		want := "agent runs marshal v2.0.0; the daemon is v1.0.0"
		if got := agentStatus(t, f, id).VersionWarning; got != want {
			t.Fatalf("VersionWarning = %q, want %q", got, want)
		}
	})

	t.Run("on a child of its own", func(t *testing.T) {
		f := testFleetWithVersion(t, "v1.2.3")
		id, err := f.spawnWithAgentVersion(context.Background(), "v1.0.0")
		if err != nil {
			t.Fatalf("spawn: %v", err)
		}
		want := "agent runs marshal v1.0.0; the daemon is v1.2.3"
		if got := agentStatus(t, f, id).VersionWarning; got != want {
			t.Fatalf("VersionWarning = %q, want %q", got, want)
		}
	})
}

// TestNoWarningLeavesTheFieldEmpty: matching versions say nothing on the wire.
func TestNoWarningLeavesTheFieldEmpty(t *testing.T) {
	f := testFleetWithVersion(t, "v1.2.3")
	id, err := f.spawnWithAgentVersion(context.Background(), "v1.2.3")
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if got := agentStatus(t, f, id).VersionWarning; got != "" {
		t.Fatalf("VersionWarning = %q, want it empty: both sides report v1.2.3", got)
	}
}

func newTestFleetWithLimit(t *testing.T, limit int) *Fleet {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	// The state directory is real and short: a plain local agent runs on its
	// project's child (P4 D10 decision 2), and that child's viewer socket
	// lives under it.
	f := NewFleet(ws, "unused", nil, shortStateDir(t), Limits{}, "")
	bin, args, env := helperCommand("registry")
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{MarshalBin: bin, Args: args, Env: env}, nil }
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{MarshalBin: bin, Args: args, Env: env}, nil
	}
	f.slots = newSlots(limit)
	t.Cleanup(f.Close)
	return f
}

func TestSnapshotCarriesOwnerAndOrigin(t *testing.T) {
	f := testFleet(t)
	a := Agent{
		ID: "mcp-agent", Project: "/home/u/a", Name: "MCP agent",
		OwnerID: DefaultOwnerID, Origin: OriginMCP, ClientID: "client-1",
	}
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	snapshot := f.Snapshot()
	if len(snapshot) != 1 || snapshot[0].ID != a.ID {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	st := snapshot[0]
	if st.OwnerID != DefaultOwnerID || st.Origin != OriginMCP || st.ClientID != a.ClientID {
		t.Fatalf("owner/origin/client = %q/%q/%q", st.OwnerID, st.Origin, st.ClientID)
	}
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["ownerId"] != DefaultOwnerID || wire["origin"] != OriginMCP || wire["clientId"] != a.ClientID {
		t.Fatalf("wire owner/origin/client = %s", data)
	}
}

func TestFleetSpawnsChildLazilyPerProject(t *testing.T) {
	f := testFleet(t)
	ctx := context.Background()
	if _, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "one"}); err != nil {
		t.Fatal(err)
	}
	if len(f.runtimes) != 1 {
		t.Fatalf("runtimes = %d, want 1", len(f.runtimes))
	}
	if _, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "two"}); err != nil {
		t.Fatal(err)
	}
	if len(f.runtimes) != 2 {
		t.Fatalf("same project spawned same runtime count, want 2")
	}
	if _, err := f.Spawn(ctx, "/home/u/b", SpawnOptions{Name: "three"}); err != nil {
		t.Fatal(err)
	}
	if len(f.runtimes) != 3 {
		t.Fatalf("runtimes = %d, want 3", len(f.runtimes))
	}
}

func TestFleetResolvesSessionToProject(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/home/u/a", SpawnOptions{Name: "one"})
	if err != nil {
		t.Fatal(err)
	}
	rt, err := f.RuntimeForSession(id)
	if err != nil {
		t.Fatal(err)
	}
	if rt.root != "/home/u/a" {
		t.Fatalf("root = %q", rt.root)
	}
	if _, err := f.RuntimeForSession("unknown"); err != ErrUnknownSession {
		t.Fatalf("err = %v", err)
	}
}

func TestSpawnIsolatedRecordsBranchAndTarget(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()

	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "fix", Mode: "edit", Isolated: true, BaseRef: "HEAD"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatal("agent not recorded")
	}
	if !a.Isolated {
		t.Error("Isolated must be recorded")
	}
	// TargetBranch cannot be derived later — it must be persisted at spawn.
	if a.TargetBranch == "" {
		t.Error("TargetBranch must be recorded at spawn")
	}
	if a.Branch == "" {
		t.Error("Branch must be recorded")
	}
}

// session/new's answer names the worktree the agent now works in and the
// commit it started from; both are recorded with the isolation.
func TestAnIsolatedAgentRecordsItsTree(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()

	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "plan", Mode: "edit", Isolated: true, BaseRef: "HEAD"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatal("agent not recorded")
	}
	// The test agent answers activeRoot /tmp/wt and baseSha abc.
	if a.Root != "/tmp/wt" {
		t.Errorf("Root = %q, want the active root the agent reported", a.Root)
	}
	if a.BaseSHA != "abc" {
		t.Errorf("BaseSHA = %q, want the base the agent reported", a.BaseSHA)
	}
}

// mergedTestFleet is a fleet whose child answers session/merge with
// merged: true, so a merge's clearing of the agent's record is observable.
func mergedTestFleet(t *testing.T) *Fleet {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "unused", nil, shortStateDir(t), Limits{}, "")
	bin, args, env := helperCommand("registry-merged")
	// A plain local agent runs on its project's child (P4 D10 decision 2), so
	// the merge-succeeding child is that child.
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{MarshalBin: bin, Args: args, Env: env}, nil }
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{MarshalBin: bin, Args: args, Env: env}, nil
	}
	t.Cleanup(f.Close)
	return f
}

func TestMergeClearsIsolationOnSuccess(t *testing.T) {
	f := mergedTestFleet(t)

	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "fix", Mode: "edit", Isolated: true, BaseRef: "HEAD"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, _ := f.ws.Agent(id)
	if !a.Isolated {
		t.Fatal("agent must start isolated")
	}

	if _, err := f.Merge(ctx, id, ""); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	// A successful merge returns the session to the project root; the agent
	// must no longer be reported as isolated.
	a, _ = f.ws.Agent(id)
	if a.Isolated || a.Branch != "" || a.TargetBranch != "" {
		t.Errorf("agent still isolated after successful merge: %+v", a)
	}
}

// A merge removes the worktree, so the record keeps no tree afterwards: there
// is nothing left to capture files from.
func TestAMergedAgentHasNoTree(t *testing.T) {
	f := mergedTestFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "plan", Mode: "edit", Isolated: true, BaseRef: "HEAD"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if a, _ := f.ws.Agent(id); a.Root == "" || a.BaseSHA == "" {
		t.Fatalf("the agent recorded no tree at spawn: %+v", a)
	}

	if _, err := f.Merge(ctx, id, ""); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	a, _ := f.ws.Agent(id)
	if a.Root != "" || a.BaseSHA != "" {
		t.Fatalf("the record still holds a tree after merge: root %q base %q", a.Root, a.BaseSHA)
	}
	if tree, ok, err := newPlanSnapshots(f, f.stateDir).tree(a); ok || err != nil {
		t.Fatalf("tree = %+v, %v, %v; want no tree and no error", tree, ok, err)
	}
}

// Discard clears the isolation as a merge does, so the record holds no tree
// of its own afterwards.
func TestADiscardedAgentHasNoTree(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "plan", Mode: "edit", Isolated: true, BaseRef: "HEAD"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if err := f.Discard(ctx, id); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatal("the agent record was removed; discard of a live session keeps it")
	}
	if a.Root != "" || a.BaseSHA != "" {
		t.Fatalf("the record still holds a tree after discard: root %q base %q", a.Root, a.BaseSHA)
	}
}

func TestSpawnNonIsolatedRecordsNoBranch(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()

	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{Name: "quick", Mode: "edit"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, _ := f.ws.Agent(id)
	if a.Isolated || a.Branch != "" {
		t.Errorf("expected a non-isolated agent, got %+v", a)
	}
}

// A project Marshal offers is the top of a git checkout. A plain directory —
// which an older workspace can still carry, a TUI session attached from one
// having registered it — is never offered, and a checkout is.
func TestProjectStatusOffersOnlyGitCheckouts(t *testing.T) {
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	checkout := t.TempDir()
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := t.TempDir() // a directory, not a git repo
	for _, root := range []string{checkout, plain} {
		if err := ws.AddProject(root); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFleet(ws, "unused", nil, "", Limits{}, "")
	t.Cleanup(f.Close)

	offered := false
	for _, st := range f.ProjectStatus() {
		switch st.Root {
		case plain:
			t.Error("a plain directory must never be offered as a project")
		case checkout:
			offered = true
			if st.Isolation != "available" {
				t.Errorf("checkout isolation = %q, want available", st.Isolation)
			}
		}
	}
	if !offered {
		t.Fatalf("project status does not offer the checkout %q", checkout)
	}
}

func TestReconcileWorktreesRecordsOrphans(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	// Bring a project up so it has a runtime to ask.
	project := gitCheckout(t)
	if _, err := f.Spawn(ctx, project, SpawnOptions{Name: "x"}); err != nil {
		t.Fatal(err)
	}

	f.ReconcileWorktrees(ctx)

	// The fake child answers session/worktree_prune with one unknown entry.
	var found bool
	for _, st := range f.ProjectStatus() {
		if st.Root == project && len(st.OrphanWorktrees) > 0 {
			found = true
		}
	}
	if !found {
		t.Errorf("expected an orphan recorded for the project: %+v", f.ProjectStatus())
	}
}

func TestFleetSpawnFailureIsReported(t *testing.T) {
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "not-a-real-marshal-binary", nil, "", Limits{}, "")
	defer f.Close()
	if _, err := f.Spawn(context.Background(), gitCheckout(t), SpawnOptions{Name: "one"}); err == nil {
		t.Fatal("expected spawn failure")
	}
	statuses := f.ProjectStatus()
	if len(statuses) != 1 || statuses[0].Available || statuses[0].Error == "" {
		t.Fatalf("statuses = %+v", statuses)
	}
}

func TestSpawnPassesAgentEnvToContainer(t *testing.T) {
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "unused", map[string]string{"ANTHROPIC_API_KEY": "sk-test"}, "", Limits{}, "")
	t.Cleanup(f.Close)
	// This test is about the environment reaching the container, not about
	// egress policy: resolve the workspace as open so no fail-closed rule for a
	// restricted workspace applies.
	f.workspaceEgress = func(context.Context, Agent) (string, EgressSpec, error) {
		return "", EgressSpec{Mode: EgressModeOpen}, nil
	}

	// Invoke the production newRuntime closure directly so no real
	// container or session/new round-trip is needed. The closure must
	// copy f.agentEnv into the ContainerConfig.
	f.probe = dockerProbe
	a := Agent{ID: "abc", Project: "/p", Profile: RuntimeProfile{Image: "img"}, Workspace: &AgentWorkspace{Name: "w"}}
	f.wsMu.Lock()
	f.wsExtras[a.ID] = wsExtras{}
	f.wsMu.Unlock()
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	tr, ok := child.Transport.(*containerTransport)
	if !ok {
		t.Fatalf("newRuntime gave a %T, want a container transport", child.Transport)
	}
	if tr.cfg.Env["ANTHROPIC_API_KEY"] != "sk-test" {
		t.Fatalf("agent env = %v, want the provider key to reach the container", tr.cfg.Env)
	}
}

func TestTwoAgentsOnOneProjectGetSeparateRuntimes(t *testing.T) {
	// Two container agents on one project: each needs its own container, so
	// each keeps a child of its own (Task 4) rather than joining the
	// project's child.
	e := newWSSpawnEnv(t)
	e.builtTemplate(t, "svc", sampleDoc("svc"))
	root := t.TempDir()

	first, err := e.f.Spawn(ctlContext(t), root, SpawnOptions{Prompt: "one", Workspace: "svc"})
	if err != nil {
		t.Fatalf("Spawn first: %v", err)
	}
	second, err := e.f.Spawn(ctlContext(t), root, SpawnOptions{Prompt: "two", Workspace: "svc"})
	if err != nil {
		t.Fatalf("Spawn second: %v", err)
	}
	if first == second {
		t.Fatal("both spawns returned the same agent id")
	}

	rt1, err := e.f.runtimeForAgent(first)
	if err != nil {
		t.Fatalf("runtimeForAgent(first): %v", err)
	}
	rt2, err := e.f.runtimeForAgent(second)
	if err != nil {
		t.Fatalf("runtimeForAgent(second): %v", err)
	}
	if rt1 == rt2 {
		t.Fatal("two agents on one project shared a runtime; each needs its own container")
	}
	if rt1.child == rt2.child {
		t.Fatal("two agents shared a Child")
	}
}

func TestAgentIDIsMintedBeforeTheSessionExists(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("runtimeForAgent: %v", err)
	}
	if rt.id != id {
		t.Fatalf("runtime id = %q, want %q", rt.id, id)
	}
	// The ACP session id is assigned by the agent and is a separate value.
	if rt.sessionID == id {
		t.Fatal("agent id and ACP session id must be distinct values")
	}
}

func TestNewAgentIDIsUnique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		id := newAgentID()
		if seen[id] {
			t.Fatalf("newAgentID collided on %q", id)
		}
		seen[id] = true
	}
}

func TestReattachAllReconnectsPersistedAgents(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// Simulate a control-plane restart: drop every live runtime but keep
	// the persisted records, exactly as a process restart would.
	f.dropRuntimesForTest()
	if _, err := f.runtimeForAgent(id); err == nil {
		t.Fatal("runtime survived the simulated restart; the test is not exercising reattach")
	}

	if errs := f.ReattachAll(context.Background()); len(errs) != 0 {
		t.Fatalf("ReattachAll: %v", errs)
	}
	if _, err := f.runtimeForAgent(id); err != nil {
		t.Fatalf("agent %s was not reattached: %v", id, err)
	}
}

// A reattach whose container is gone leaves a runtime with no child: the
// transport could not be built, so there is nothing to talk to. Retiring
// that runtime must not dereference the missing child — a crash on start-up
// takes the whole control plane down, and every other agent with it.
func TestReattachOfAVanishedAgentDoesNotPanic(t *testing.T) {
	f := testFleet(t)
	// A persisted record for an agent whose container no longer exists. Its
	// workspace keeps it off the project's child (Task 4), so the runtime
	// builder — not a project child — is what fails.
	if err := f.ws.PutAgent(Agent{ID: "gone", Project: "/p", OwnerID: DefaultOwnerID,
		SourceKind: "local", SessionID: "sess_gone", CreatedAt: time.Now(),
		Workspace: &AgentWorkspace{Name: "w"}}); err != nil {
		t.Fatal(err)
	}
	f.newRuntime = func(a Agent) (*Child, error) {
		return nil, fmt.Errorf("container %s is gone", a.ID)
	}

	errs := f.ReattachAll(context.Background())
	if len(errs) == 0 {
		t.Fatal("a vanished agent was reattached without error")
	}
	if _, err := f.runtimeForAgent("gone"); err == nil {
		t.Fatal("the failed runtime is still registered")
	}
}

func TestPauseStopsContainerAndKeepsRecord(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if err := f.Pause(id); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := f.runtimeForAgent(id); err == nil {
		t.Fatal("paused agent still has a live runtime")
	}

	agents := f.ws.Agents()
	var found bool
	for _, a := range agents {
		if a.ID == id {
			found = true
		}
	}
	if !found {
		t.Fatal("Pause removed the persisted agent record; it must survive")
	}
}

func TestPauseFreesASlot(t *testing.T) {
	f := newTestFleetWithLimit(t, 1)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "one"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if err := f.Pause(id); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := f.Spawn(ctx, "/p", SpawnOptions{Prompt: "two"}); err != nil {
		t.Fatalf("Spawn after Pause: %v — the paused agent did not free its slot", err)
	}
}

func TestPauseResumeRoundTrip(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// Pause: stops the container, keeps the record, frees the slot.
	if err := f.Pause(id); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if _, err := f.runtimeForAgent(id); err == nil {
		t.Fatal("paused agent still has a live runtime")
	}

	// Resume: re-acquires a slot and starts a fresh runtime.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.Resume(ctx, id); err != nil {
		t.Fatalf("Resume: %v", err)
	}

	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("runtimeForAgent after Resume: %v", err)
	}
	if rt.id != id {
		t.Fatalf("runtime id = %q, want %q", rt.id, id)
	}

	// The persisted record must still be present.
	if _, ok := f.ws.Agent(id); !ok {
		t.Fatal("Resume lost the persisted agent record")
	}
}

func TestResumeIsNoOpWhenAlreadyRunning(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	// Resume on a running agent must be a no-op, not an error.
	if err := f.Resume(context.Background(), id); err != nil {
		t.Fatalf("Resume on running agent: %v", err)
	}
}

// dropRuntimesForTest discards every live runtime without touching the
// persisted records, standing in for a control-plane restart.
func (f *Fleet) dropRuntimesForTest() {
	f.mu.Lock()
	f.runtimes = make(map[string]*agentRuntime)
	f.sessionAgent = make(map[string]string)
	f.mu.Unlock()
}

func TestReattachAllRestoresSessionMapping(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("runtimeForAgent: %v", err)
	}
	sessionID := rt.sessionID
	if sessionID == "" {
		t.Fatal("Spawn left no session id")
	}

	f.dropRuntimesForTest()
	if errs := f.ReattachAll(context.Background()); len(errs) != 0 {
		t.Fatalf("ReattachAll: %v", errs)
	}

	// The agent must be reachable by its session id, not merely present.
	if _, err := f.liveRuntimeForSession(sessionID); err != nil {
		t.Fatalf("reattached agent is not addressable by session %s: %v", sessionID, err)
	}
	rt2, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("runtimeForAgent after reattach: %v", err)
	}
	if rt2.sessionID != sessionID {
		t.Fatalf("session id = %q after reattach, want %q", rt2.sessionID, sessionID)
	}
}

func TestSpawnPersistsSessionID(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatalf("agent %s not persisted", id)
	}
	if a.SessionID == "" {
		t.Fatal("SessionID was not persisted; reattach cannot restore the session")
	}
	if a.SessionID == a.ID {
		t.Fatal("SessionID equals the agent id; the two must stay distinct")
	}
}

func TestRuntimeForSessionDoesNotLoadAnAgentIDAsASession(t *testing.T) {
	f := testFleet(t)
	id, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, _ := f.ws.Agent(id)
	f.dropRuntimesForTest()

	// Look the agent up by AGENT id; the restore must use the persisted
	// session id, never the agent id.
	rt, err := f.RuntimeForSession(id)
	if err != nil {
		t.Fatalf("RuntimeForSession(agent id): %v", err)
	}
	if rt.sessionID != a.SessionID {
		t.Fatalf("restored session %q, want the persisted %q", rt.sessionID, a.SessionID)
	}
}

func TestSpawnAgainstRegisteredRepoIsWritable(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	if err := f.ws.PutRepo(Repo{ID: "r1", URL: newBareRepoFixture(t),
		Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}

	id, err := f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, _ := f.ws.Agent(id)
	if a.SourceKind != "git" {
		t.Errorf("SourceKind = %q, want git", a.SourceKind)
	}
	if a.ReadOnly {
		t.Error("a registered repo must not produce a read-only agent")
	}
	if a.TargetBranch != "main" {
		t.Errorf("TargetBranch = %q, want main (the repo's default branch)", a.TargetBranch)
	}
}

func TestGitSourcedSpawnDoesNotRequestIsolation(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	if err := f.ws.PutRepo(Repo{ID: "r1", URL: newBareRepoFixture(t),
		Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	// Recipes spawn isolated, and the forge automations go through them.
	// A git-sourced tree is already a throwaway checkout at the target
	// ref, so isolation must not be requested: that tree is in detached
	// HEAD, and the agent refuses to isolate it.
	id, err := f.Spawn(ctlContext(t), "", SpawnOptions{RepoID: "r1", Prompt: "x", Isolated: true})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	calls := agentOf(id).calls("session/new")
	if len(calls) != 1 {
		t.Fatalf("session/new calls = %v", calls)
	}
	if strings.Contains(calls[0], `"isolation"`) {
		t.Fatalf("a git-sourced spawn requested isolation: %s", calls[0])
	}
}

// A git-sourced agent's checkout is not a worktree, so its diff base is not
// recorded on the session. The bridge knows the ref the tree was checked out
// at, and must name it — otherwise the CI fixer's forbidden-change guard has
// no diff to read and every fix is refused.
func TestDiffNamesTheCheckoutsBaseForAGitSourcedAgent(t *testing.T) {
	tr := &scriptedTransport{gate: gateResult{OK: true}}
	f := testFleetScripted(t, tr)
	id := spawnGitAgent(t, f)

	if _, err := f.Diff(context.Background(), id, ""); err != nil {
		t.Fatalf("Diff: %v", err)
	}
	params := tr.paramsOf("session/diff")
	if len(params) != 1 {
		t.Fatalf("session/diff calls = %v", params)
	}
	if !strings.Contains(params[0], `"base":"main"`) {
		t.Fatalf("session/diff params = %s: the checkout's base ref was not named", params[0])
	}
}

// Discard means "stop this agent and throw its work away". A git-sourced
// agent's whole workspace is a throwaway checkout, not a worktree, so there
// is no branch to delete — session/discard refuses one. Retiring the agent is
// the only discard it has, and the CI fixer calls it on every refused fix.
func TestDiscardRetiresAGitSourcedAgent(t *testing.T) {
	tr := &scriptedTransport{gate: gateResult{OK: true}}
	f := testFleetScripted(t, tr)
	id := spawnGitAgent(t, f)
	treeDir := workspaceDirFor(f.stateDir, id)

	if err := f.Discard(context.Background(), id); err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if _, ok := f.ws.Agent(id); ok {
		t.Fatal("a discarded git-sourced agent is still listed")
	}
	if _, err := os.Stat(treeDir); !os.IsNotExist(err) {
		t.Fatalf("the throwaway checkout survived the discard: %v", err)
	}
	if n := len(tr.paramsOf("session/discard")); n != 0 {
		t.Fatalf("session/discard calls = %d: a checkout has no worktree to discard", n)
	}
}

// TestEverySpawnOriginPreservesExplicitAutoFalse checks that no origin — an
// operator's own agent or an unattended automation — promotes or drops the
// requested starting tuple: an explicit Auto false reaches session/new as a
// value, and no origin follows it with a second patch.
func TestEverySpawnOriginPreservesExplicitAutoFalse(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	for _, origin := range []string{OriginUI, OriginMCP, OriginIssue, OriginSchedule, OriginReviewBot, OriginCI} {
		// A fresh project per origin: a plain local agent runs on its
		// project's child (P4 D10 decision 2), and a shared root would
		// pool every origin's session/new on one child.
		id, err := f.Spawn(ctlContext(t), t.TempDir(), SpawnOptions{Origin: origin, Mode: "act", Auto: boolPtr(false)})
		if err != nil {
			t.Fatalf("%s: Spawn: %v", origin, err)
		}
		calls := agentOf(id).calls("session/new")
		if len(calls) != 1 || !strings.Contains(calls[0], `"policy":{"auto":false,"mode":"act"}`) {
			t.Errorf("%s: session/new = %v, want an explicit auto false", origin, calls)
		}
		if got := agentOf(id).calls("session/set_mode"); len(got) != 0 {
			t.Errorf("%s: set_mode = %v, want no implicit second patch", origin, got)
		}
		// Release the slot: the fleet bounds concurrent agents, and this test
		// inspects more origins than that bound.
		f.stopAgent(id)
	}
}

// TestUnattendedOriginNeverPromotesLegacyEdit checks the retired promotion: an
// automation that asks for the legacy edit spelling starts Ask, not Auto.
// Nobody is attached to answer an approval, so the run ends unapproved rather
// than being silently granted write authority.
func TestUnattendedOriginNeverPromotesLegacyEdit(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	for _, origin := range []string{OriginSchedule, OriginReviewBot, OriginCI} {
		// A fresh project per origin, so this spawn's session/new is the one
		// its agent's child recorded.
		id, err := f.Spawn(ctlContext(t), t.TempDir(), SpawnOptions{Origin: origin, Mode: "edit", Prompt: "x"})
		if err != nil {
			t.Fatalf("%s: Spawn: %v", origin, err)
		}
		calls := agentOf(id).calls("session/new")
		if len(calls) != 1 || !strings.Contains(calls[0], `"policy":{"mode":"ask"}`) {
			t.Errorf("%s: session/new = %v, want ask with no Auto promotion", origin, calls)
		}
		a, ok := f.ws.Agent(id)
		if !ok || a.Mode != "ask" || a.Auto != nil {
			t.Errorf("%s: agent = %+v, want ask with no auto", origin, a)
		}
	}
}

// TestSpawnUsesCombinedStartingTupleAndActualResponse checks that the project
// default and the request combine into one policy at session/new, and that the
// bridge records the tuple the agent actually committed rather than what it
// asked for.
func TestSpawnUsesCombinedStartingTupleAndActualResponse(t *testing.T) {
	e, s, root := projectEnv(t)
	// The agent answers with the tuple it committed, as a real one does. A
	// plain local agent runs on its project's child (P4 D10 decision 2), so
	// that child is the fake this test drives.
	var projectFake *fakeAgent
	e.f.newProjectChild = func(rootPath, socket string) (*Child, error) {
		fa := newFakeAgent()
		fa.results["session/new"] = map[string]any{
			"sessionId": "s-committed", "mode": "act", "auto": true,
			"system_access": false, "access_revision": 3,
		}
		projectFake = fa
		return &Child{Transport: fa}, nil
	}
	// The project supplies the mode; the request supplies an explicit Auto.
	putSettings(t, s, root, ProjectSettings{Mode: "ask"})
	rec := doReq(t, s, http.MethodPost, "/api/agents", map[string]any{"project": root, "auto": false}, nil)
	var out struct {
		AgentID string `json:"agentId"`
	}
	decodeBody(t, rec, &out)
	if rec.Code != http.StatusCreated {
		t.Fatalf("spawn = %d %s", rec.Code, rec.Body)
	}
	if projectFake == nil {
		t.Fatal("the spawn built no project child")
	}
	calls := projectFake.calls("session/new")
	if len(calls) != 1 || !strings.Contains(calls[0], `"policy":{"auto":false,"mode":"ask"}`) {
		t.Fatalf("session/new = %v, want the combined project/request tuple", calls)
	}
	if got := projectFake.calls("session/set_mode"); len(got) != 0 {
		t.Fatalf("session/set_mode = %v, want no implicit patch", got)
	}
	// The committed response, not the request, is what the bridge records.
	a, _ := e.f.ws.Agent(out.AgentID)
	if a.Mode != "act" || a.Auto == nil || !*a.Auto {
		t.Fatalf("agent = %+v, want the committed act + auto", a)
	}
}

// TestPendingSpawnRetainsCanonicalTuplePresence checks that an unconfirmed
// submission keeps an explicit Auto false across the pending round trip and
// reports it in the pending listing.
func TestPendingSpawnRetainsCanonicalTuplePresence(t *testing.T) {
	f := testFleetWithClient(t, MCPClient{ID: "c1", OwnerID: DefaultOwnerID})
	registerRepo(t, f, "r1")
	res, err := f.Submit(context.Background(), SpawnRequest{
		Origin: OriginMCP, ClientID: "c1", RepoID: "r1", Title: "x", Prompt: "y",
		Mode: "act", Auto: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	p, ok := f.ws.PendingByID(res.PendingID)
	if !ok || p.Auto == nil || *p.Auto {
		t.Fatalf("pending = %+v, want an explicit auto false", p)
	}
	srv := NewServer(f)
	rec := doReq(t, srv, http.MethodGet, "/api/pending", nil, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"auto":false`) {
		t.Fatalf("pending output = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSpawnAgainstRawURLIsReadOnly(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	id, err := f.Spawn(context.Background(), "", SpawnOptions{
		URL: newBareRepoFixture(t), Ref: "main", Prompt: "x",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, _ := f.ws.Agent(id)
	if !a.ReadOnly {
		t.Fatal("an unregistered URL must produce a read-only agent")
	}
	if a.TargetBranch != "main" {
		t.Errorf("TargetBranch = %q, want main", a.TargetBranch)
	}
}

func TestRawURLSpawnRecordsATargetBranch(t *testing.T) {
	f := testFleet(t)
	// No Ref supplied — the read-only path, whose only exit in S2b is a
	// patch export that needs TargetBranch as its base.
	id, err := f.Spawn(context.Background(), "", SpawnOptions{
		URL: newBareRepoFixture(t), Prompt: "x",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatalf("agent %s not persisted", id)
	}
	if a.TargetBranch == "" {
		t.Fatal("raw-URL spawn left TargetBranch empty; patch export has no base")
	}
}

func TestStopAgentRemovesGitSourcedTree(t *testing.T) {
	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	if err := f.ws.PutRepo(Repo{ID: "r1", URL: newBareRepoFixture(t),
		Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	id, err := f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, _ := f.ws.Agent(id)
	treeDir := workspaceDirFor(f.stateDir, a.ID)
	if _, err := os.Stat(treeDir); err != nil {
		t.Fatalf("working tree was not created: %v", err)
	}
	f.stopAgent(id)
	if _, err := os.Stat(treeDir); !os.IsNotExist(err) {
		t.Fatalf("working tree was not removed after stop: %v", err)
	}
}

func TestRawURLIsRejectedForNonUIOrigins(t *testing.T) {
	f := testFleet(t)
	_, err := f.Spawn(context.Background(), "", SpawnOptions{
		URL: newBareRepoFixture(t), Ref: "main", Origin: OriginMCP, Prompt: "x",
	})
	if !errors.Is(err, ErrUnregisteredRepo) {
		t.Fatalf("MCP spawn against a raw URL = %v, want ErrUnregisteredRepo", err)
	}
}

func TestLocalPathSpawnStillWorks(t *testing.T) {
	f := testFleet(t)
	if _, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "x"}); err != nil {
		t.Fatalf("local-path spawn regressed: %v", err)
	}
}

func testFleetWithLimits(t *testing.T, limits Limits) *Fleet {
	t.Helper()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	f := NewFleet(ws, "unused", nil, stateDir, limits, "")
	tr := &scriptedTransport{gate: gateResult{OK: true}}
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: tr}, nil }
	f.newProjectChild = func(root, socket string) (*Child, error) { return &Child{Transport: tr}, nil }
	t.Cleanup(f.Close)
	return f
}

func TestSpawnRefusesWhenOverDiskBudget(t *testing.T) {
	f := testFleetWithLimits(t, Limits{MaxDiskMB: 1})
	// Nothing prunable, and already over budget.
	writeSized(t, filepath.Join(f.stateDir, "repos", "aaa", "pack"), 4<<20)
	registerRepo(t, f, "r1")
	f.invalidateDisk()
	pin := spawnGitAgent(t, f) // holds the mirror live

	// The live agent's mirror is small but the orphan is large and
	// prunable. After pruning, the total is still over budget because
	// we re-add a large unprunable file to the live agent's work dir.
	writeSized(t, filepath.Join(f.stateDir, "work", pin, "big"), 4<<20)
	f.invalidateDisk()

	_, err := f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Prompt: "x"})
	if err == nil {
		t.Fatal("spawned while over the disk budget")
	}
	if !strings.Contains(err.Error(), "MB") {
		t.Errorf("error does not name the budget or usage: %v", err)
	}
	// And nothing running was harmed to make room.
	if _, rerr := f.runtimeForAgent(pin); rerr != nil {
		t.Fatal("a running agent was stopped to reclaim disk")
	}
}

func TestSpawnSucceedsAfterPruningReclaimsSpace(t *testing.T) {
	f := testFleetWithLimits(t, Limits{MaxDiskMB: 8})
	writeSized(t, filepath.Join(f.stateDir, "repos", "deadbeefdeadbeef", "pack"), 10<<20)
	registerGitRepo(t, f, "r1")
	f.invalidateDisk()

	// The orphan is prunable, so the spawn proceeds after reclaiming it.
	if _, err := f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Prompt: "x"}); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
}

func TestMaxConcurrentIsConfigurable(t *testing.T) {
	f := testFleetWithLimits(t, Limits{MaxConcurrent: 1})
	if _, err := f.Spawn(context.Background(), "/p", SpawnOptions{Prompt: "a"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := f.Spawn(ctx, "/p", SpawnOptions{Prompt: "b"}); err == nil {
		t.Fatal("a second spawn ran despite MaxConcurrent=1")
	}
}

func TestAllStatePathsShareOneRoot(t *testing.T) {
	const root = "/state"
	work := workspaceDirFor(root, "a1")
	sock := socketDirFor(root, "a1")
	mirror := mirrorDir(root, "https://example.com/r.git")

	for name, p := range map[string]string{"work": work, "sockets": sock, "mirror": mirror} {
		if !strings.HasPrefix(p, root+"/") {
			t.Errorf("%s path %q escapes the state root; a containerized bridge "+
				"cannot mount anything outside its volume", name, p)
		}
	}
	// The socket used to live under os.TempDir(), unlike the other two.
	if !strings.Contains(sock, "/sockets/") {
		t.Errorf("socket path %q is not under the sockets subtree", sock)
	}
}

func TestStatePathsAreDistinctPerAgent(t *testing.T) {
	if socketDirFor("/state", "a1") == socketDirFor("/state", "a2") {
		t.Fatal("two agents share a socket directory")
	}
	if workspaceDirFor("/state", "a1") == workspaceDirFor("/state", "a2") {
		t.Fatal("two agents share a workspace directory")
	}
}

func TestFleetCloseDetachesRatherThanStopping(t *testing.T) {
	f := testFleet(t)
	tr := newFakeTransport()
	f.newRuntime = func(a Agent) (*Child, error) {
		return &Child{Transport: tr, Containerized: true}, nil
	}
	// The agent keeps a child of its own: a workspace keeps it off its
	// project's child (Task 4), which is what this test detaches.
	a := Agent{ID: "a1", Project: t.TempDir(), SourceKind: "local", Profile: DefaultRuntimeProfile(),
		Workspace: &AgentWorkspace{Name: "w"}}
	f.wsMu.Lock()
	f.wsExtras[a.ID] = wsExtras{}
	f.wsMu.Unlock()
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	if _, err := f.startRuntime(context.Background(), a); err != nil {
		t.Fatalf("startRuntime: %v", err)
	}

	f.Close()

	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.detached != 1 {
		t.Fatalf("agent detached %d times, want 1 — the bridge killed its own agents", tr.detached)
	}
}

func TestPauseKeepsAGitSourcedWorkspace(t *testing.T) {
	f := testFleetWithStateAndGate(t, gateResult{OK: true})
	registerRepo(t, f, "r1")
	id := spawnGitAgent(t, f)
	tree := workspaceDirFor(f.stateDir, id)
	if _, err := os.Stat(tree); err != nil {
		t.Fatalf("working tree was not created: %v", err)
	}

	if err := f.Pause(id); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	// Resume documents itself as restarting "against its existing
	// workspace"; pausing must not delete it.
	if _, err := os.Stat(tree); err != nil {
		t.Fatalf("Pause removed the workspace Resume needs: %v", err)
	}
}

func TestPauseResumeKeepsAGitSourcedAgentWorking(t *testing.T) {
	f := testFleetWithStateAndGate(t, gateResult{OK: true})
	registerRepo(t, f, "r1")
	id := spawnGitAgent(t, f)

	if err := f.Pause(id); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := f.Resume(context.Background(), id); err != nil {
		t.Fatalf("Resume after Pause: %v", err)
	}
	if _, err := f.runtimeForAgent(id); err != nil {
		t.Fatalf("resumed agent has no live runtime: %v", err)
	}
}

// TestAgentTitle: a Title is one line of the spawn prompt — its first
// non-blank line, runs of whitespace collapsed, cut at 80 runes with an
// ellipsis marking the cut.
func TestAgentTitle(t *testing.T) {
	eighty := strings.Repeat("a", 80)
	// Counted in runes, not bytes: 81 three-byte characters are 243 bytes
	// but only 81 runes, so the cut lands after the eightieth.
	multibyte := strings.Repeat("日", 81)
	cases := []struct {
		name, prompt, want string
	}{
		{"an empty prompt has no title", "", ""},
		{"blank lines before the text", "\n\n   \n\t\nfix the parser\nand then run it", "fix the parser"},
		{"internal whitespace runs collapse", "fix   the\tbug\nsecond line", "fix the bug"},
		{"exactly 80 runes is not cut", eighty, eighty},
		{"81 runes is cut at 80", eighty + "b", eighty + "…"},
		{"multibyte runes count as one each", multibyte, strings.Repeat("日", 80) + "…"},
		{"a prompt of blanks has no title", " \n\t\n ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := agentTitle(tc.prompt); got != tc.want {
				t.Fatalf("agentTitle(%q) = %q, want %q", tc.prompt, got, tc.want)
			}
		})
	}
}

// TestSnapshotTitlesAnAgentByItsPrompt: an agent's thread is named by what it
// was asked, not only by its id, and the title is the prompt's first line.
func TestSnapshotTitlesAnAgentByItsPrompt(t *testing.T) {
	f := testFleet(t)
	ctx, cancel := testContext(t)
	defer cancel()
	id, err := f.Spawn(ctx, "/home/u/a", SpawnOptions{
		Name:   "agent one",
		Mode:   "edit",
		Prompt: "Fix the failing parser test\nThen run the whole suite",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if got := agentStatus(t, f, id).Title; got != "Fix the failing parser test" {
		t.Fatalf("Title = %q, want the prompt's first line", got)
	}
}

// unstartableTransport is an agentTransport whose generation cannot start, so a
// runtime can be built and still fail at Child.Start. Its Signal does nothing:
// a child that never started has nothing to join.
type unstartableTransport struct{ err error }

func (t unstartableTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	return nil, nil, nil, t.err
}
func (unstartableTransport) Wait() error            { return nil }
func (unstartableTransport) Signal(os.Signal) error { return nil }
func (unstartableTransport) Kill() error            { return nil }
func (unstartableTransport) Detach() error          { return nil }

// shortenStopGrace keeps a joined fake child from waiting the production grace
// period out: a plain fakeAgent's Signal does nothing, so only the Kill
// backstop ends its generation.
func shortenStopGrace(t *testing.T) {
	t.Helper()
	prev := stopGrace
	stopGrace = 20 * time.Millisecond
	t.Cleanup(func() { stopGrace = prev })
}

// recoveryFixture is the state a daemon restart leaves behind: one ordinary
// Git agent with unpublished work, its record and its session id, and no live
// runtime. One unrelated slot is held for the fixture's lifetime, so a failed
// restoration that frees its own slot twice shows up as an empty pool rather
// than as nothing at all.
type recoveryFixture struct {
	f         *Fleet
	id        string
	sessionID string
	tree      string
}

const (
	recoveryEditedFile = "seed\nan edit the agent has not committed\n"
	recoveryNewFile    = "a file the agent never added\n"
)

// newRecoveryFixture spawns one git-sourced agent, gives it unpublished work
// and then forgets its runtime, exactly as a control-plane restart does.
func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()
	f := newTestFleetWithLimit(t, 2)
	if f.git == nil {
		t.Skip("git not installed")
	}
	// The spawn's runtime answers as an agent does: initialize, session/new
	// with a session id, and session/load.
	spawned := newFakeAgent()
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: spawned}, nil }
	if err := f.ws.PutRepo(Repo{ID: "r1", URL: newBareRepoFixture(t),
		Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	id, err := f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Prompt: "x"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok || a.SourceKind != "git" || a.SessionID == "" {
		t.Fatalf("the fixture's agent = %+v, want a git-sourced agent with a session", a)
	}
	h := &recoveryFixture{f: f, id: id, sessionID: a.SessionID, tree: a.Project}
	if want := workspaceDirFor(f.stateDir, id); h.tree != want {
		t.Fatalf("the agent's checkout is %q, want %q", h.tree, want)
	}

	// Unpublished work: one tracked file edited, one new file.
	if err := os.WriteFile(filepath.Join(h.tree, "README.md"), []byte(recoveryEditedFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.tree, "NOTES.md"), []byte(recoveryNewFile), 0o644); err != nil {
		t.Fatal(err)
	}

	// The restart: every runtime is gone and the pool starts empty. The record,
	// its session id and the checkout stay, which is what restoration works
	// from.
	f.dropRuntimesForTest()
	f.slots = newSlots(2)
	if err := f.slots.acquire(context.Background()); err != nil {
		t.Fatalf("hold the unrelated slot: %v", err)
	}
	return h
}

// requireCheckoutRetained: both files are still the agent left them.
func (h *recoveryFixture) requireCheckoutRetained(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(h.tree); err != nil {
		t.Fatalf("the checkout itself is gone: %v", err)
	}
	for name, want := range map[string]string{"README.md": recoveryEditedFile, "NOTES.md": recoveryNewFile} {
		got, err := os.ReadFile(filepath.Join(h.tree, name))
		if err != nil {
			t.Fatalf("%s did not survive: %v", name, err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}

// requireRecordRetained: the record, its session id and its checkout path are
// what a later attempt restores from, so none may change.
func (h *recoveryFixture) requireRecordRetained(t *testing.T) {
	t.Helper()
	a, ok := h.f.ws.Agent(h.id)
	if !ok {
		t.Fatal("the agent's record did not survive")
	}
	if a.SessionID != h.sessionID {
		t.Fatalf("session id = %q, want the persisted %q", a.SessionID, h.sessionID)
	}
	if a.Project != h.tree {
		t.Fatalf("the record's checkout = %q, want %q", a.Project, h.tree)
	}
	if a.SourceKind != "git" {
		t.Fatalf("SourceKind = %q, want git", a.SourceKind)
	}
}

// requireSlotReleasedOnce: the failed attempt freed its own slot, and only its
// own. The unrelated hold is still there — one release, not none and not two.
func (h *recoveryFixture) requireSlotReleasedOnce(t *testing.T) {
	t.Helper()
	if running, waiting := h.f.slots.stats(); running != 1 || waiting != 0 {
		t.Fatalf("slots after the failed attempt = %d running, %d waiting, want 1 and 0 "+
			"(the unrelated hold): the failed runtime must release its slot exactly once", running, waiting)
	}
}

// requireRetryRestores: the next attempt restores that same checkout, that
// same session, with the unpublished work still in place.
func (h *recoveryFixture) requireRetryRestores(t *testing.T, recover func(context.Context, *Fleet, string) error) {
	t.Helper()
	restored := newFakeAgent()
	h.f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: restored}, nil }
	if err := recover(context.Background(), h.f, h.id); err != nil {
		t.Fatalf("the second attempt did not restore the retained checkout: %v", err)
	}
	rt, err := h.f.runtimeForAgent(h.id)
	if err != nil {
		t.Fatalf("the second attempt left no live runtime: %v", err)
	}
	if rt.root != h.tree {
		t.Fatalf("the restored runtime works in %q, want the retained checkout %q", rt.root, h.tree)
	}
	if got := h.f.sessionIDFor(rt); got != h.sessionID {
		t.Fatalf("restored session id = %q, want %q", got, h.sessionID)
	}
	if _, err := h.f.liveRuntimeForSession(h.sessionID); err != nil {
		t.Fatalf("the restored session is not addressable: %v", err)
	}
	calls := restored.calls("session/load")
	if len(calls) != 1 || !strings.Contains(calls[0], `"sessionId":"`+h.sessionID+`"`) {
		t.Fatalf("session/load calls = %v, want one for the persisted session %s", calls, h.sessionID)
	}
	h.requireCheckoutRetained(t)
	if running, _ := h.f.slots.stats(); running != 2 {
		t.Fatalf("slots after the second attempt = %d running, want 2 (the hold and the restored agent)", running)
	}
}

// TestRecoveryRetainsCheckout: a restoration that fails is not a retirement.
// The agent's record, its session id and its checkout — unpublished work
// included — survive, so the next attempt restores the same tree; only an
// explicit discard throws that work away (TestDiscardRetiresAGitSourcedAgent).
//
// Failure is injected at each of the three places a restoration can stop:
// building the runtime's transport, starting the child it built, and loading
// the saved session on it. Each is tried on the automatic path (ReattachAll,
// what a daemon restart runs) and the manual one (Resume, what the operator
// runs).
func TestRecoveryRetainsCheckout(t *testing.T) {
	failures := []struct {
		name string
		// install makes the git agent's next runtime fail where this case
		// names.
		install func(f *Fleet)
	}{
		{name: "transport construction", install: func(f *Fleet) {
			f.newRuntime = func(a Agent) (*Child, error) {
				return nil, errors.New("bridge: no runtime could be built for the test")
			}
		}},
		{name: "child start", install: func(f *Fleet) {
			f.newRuntime = func(a Agent) (*Child, error) {
				return &Child{Transport: unstartableTransport{err: errors.New("the child refused to start")}}, nil
			}
		}},
		{name: "session load", install: func(f *Fleet) {
			f.newRuntime = func(a Agent) (*Child, error) {
				fake := newFakeAgent()
				fake.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
					if method == "session/load" {
						return nil, &rpcError{Code: -32603, Message: "cannot load the saved session"}, true
					}
					return nil, nil, false
				}
				return &Child{Transport: fake}, nil
			}
		}},
	}
	paths := []struct {
		name    string
		recover func(ctx context.Context, f *Fleet, id string) error
	}{
		{name: "automatic reattach", recover: func(ctx context.Context, f *Fleet, id string) error {
			if errs := f.ReattachAll(ctx); len(errs) > 0 {
				return errors.Join(errs...)
			}
			return nil
		}},
		{name: "manual resume", recover: func(ctx context.Context, f *Fleet, id string) error {
			return f.Resume(ctx, id)
		}},
	}
	for _, failure := range failures {
		for _, path := range paths {
			t.Run(failure.name+"/"+path.name, func(t *testing.T) {
				shortenStopGrace(t)
				h := newRecoveryFixture(t)
				failure.install(h.f)

				if err := path.recover(context.Background(), h.f, h.id); err == nil {
					t.Fatalf("%s reported success for a %s failure", path.name, failure.name)
				}
				h.requireCheckoutRetained(t)
				h.requireRecordRetained(t)

				// What the failed attempt started is disposed of: the slot it
				// took is back, and no half-built runtime is left claiming to
				// be the agent.
				h.requireSlotReleasedOnce(t)
				if _, err := h.f.runtimeForAgent(h.id); !errors.Is(err, ErrUnknownAgent) {
					t.Fatalf("the failed attempt left a runtime behind: %v", err)
				}

				h.requireRetryRestores(t, path.recover)
			})
		}
	}
}

// --- Start-up recovery: capacity, waiting and lifecycle races (Plan 1, task 2) ---

// newRecoveryFleetAt builds a fleet over an existing workspace path, so a test
// can stop one fleet and start another against the same records: a restart.
func newRecoveryFleetAt(t *testing.T, workspacePath string, limit int) *Fleet {
	t.Helper()
	ws := NewWorkspace(workspacePath)
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "unused", nil, shortStateDir(t), Limits{}, "")
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: newFakeAgent()}, nil }
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{Transport: newFakeAgent()}, nil
	}
	f.slots = newSlots(limit)
	t.Cleanup(f.Close)
	return f
}

// retainedRecord is an ordinary agent that start-up recovery owns: it has a
// workspace, so its runtime is its own child rather than a project's.
func retainedRecord(id string) Agent {
	return Agent{
		ID: id, Project: "/p/" + id, OwnerID: DefaultOwnerID, Origin: OriginUI,
		SourceKind: "local", CreatedAt: time.Now(),
		Workspace: &AgentWorkspace{Name: "w-" + id, Source: "studio"},
	}
}

// TestRecoveryServesWhileARestoreIsBlocked: the daemon answers while a restore
// is still running. Two retained ordinary records with one slot and a paused
// record: the restore that holds the slot blocks, the excess reports waiting,
// and the paused record is never attempted.
func TestRecoveryServesWhileARestoreIsBlocked(t *testing.T) {
	f := newTestFleetWithLimit(t, 1)
	for _, id := range []string{"a1", "a2"} {
		if err := f.ws.PutAgent(retainedRecord(id)); err != nil {
			t.Fatal(err)
		}
	}
	paused := retainedRecord("p1")
	paused.DesiredLifecycle = DesiredPaused
	if err := f.ws.PutAgent(paused); err != nil {
		t.Fatal(err)
	}

	blocked := make(chan struct{})
	started := make(chan string, 4)
	f.newRuntime = func(a Agent) (*Child, error) {
		started <- a.ID
		if a.ID == "a1" {
			<-blocked
		}
		return &Child{Transport: newFakeAgent()}, nil
	}

	f.StartRecovery(context.Background())
	go f.RecoverQueued()

	select {
	case id := <-started:
		if id != "a1" {
			t.Fatalf("recovery started %q first, want a1", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recovery never started the first record")
	}

	if got := f.Recovery("a1"); got != RecoveryRecovering {
		t.Fatalf("a1 = %q while its restore blocks, want %q", got, RecoveryRecovering)
	}
	if got := f.Recovery("a2"); got != RecoveryWaiting {
		t.Fatalf("a2 = %q with no slot, want %q", got, RecoveryWaiting)
	}
	if got := f.Recovery("p1"); got != RecoveryPaused {
		t.Fatalf("p1 = %q, want %q: an explicit pause outranks recovery", got, RecoveryPaused)
	}
	if queued := f.RecoveryQueue(); len(queued) != 1 || queued[0] != "a2" {
		t.Fatalf("recovery queue = %v, want [a2]: the excess waits and reports it", queued)
	}

	// The API answers status while the restore is still blocked: the fleet
	// screen and the fleet screen's status route both work from this.
	srv := NewServer(f)
	statuses := getJSON(t, srv, "/api/agents")
	if !strings.Contains(statuses, `"id":"a1"`) || !strings.Contains(statuses, `"id":"a2"`) {
		t.Fatalf("status while blocked = %s, want both retained agents", statuses)
	}

	// The paused record is never started, no matter what frees a slot.
	close(blocked)
	eventually(t, "a1 restored", func() bool { return f.Recovery("a1") == RecoveryReady })

	// A released slot wakes the next eligible record.
	if err := f.Pause("a1"); err != nil {
		t.Fatalf("pause the restored agent: %v", err)
	}
	eventually(t, "a2 woken by the released slot", func() bool {
		return f.Recovery("a2") == RecoveryReady
	})
	if _, err := f.runtimeForAgent("a2"); err != nil {
		t.Fatalf("the woken record has no runtime: %v", err)
	}
	for {
		select {
		case id := <-started:
			if id == "p1" {
				t.Fatal("a paused record was started by recovery")
			}
			continue
		default:
		}
		break
	}
	if _, err := f.runtimeForAgent("p1"); err == nil {
		t.Fatal("the paused record has a runtime")
	}
	if got := f.Recovery("a1"); got != RecoveryPaused {
		t.Fatalf("a paused agent reports %q, want %q", got, RecoveryPaused)
	}
}

// TestRecoveryPauseSurvivesRestart: an explicit pause is persisted before the
// runtime follows it, so the next daemon start leaves the record alone. An
// older record with no marker is not mistaken for a paused one: it is attempted
// once, which is what every record did before the field existed.
func TestRecoveryPauseSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet.json")

	first := newRecoveryFleetAt(t, path, 2)
	if err := first.ws.PutAgent(retainedRecord("paused")); err != nil {
		t.Fatal(err)
	}
	if err := first.ws.PutAgent(retainedRecord("running")); err != nil {
		t.Fatal(err)
	}
	if err := first.Pause("paused"); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	stored, ok := first.ws.Agent("paused")
	if !ok || stored.DesiredLifecycle != DesiredPaused {
		t.Fatalf("the pause was not persisted: %+v", stored)
	}
	first.Close()

	second := newRecoveryFleetAt(t, path, 2)
	var mu sync.Mutex
	var startedFor []string
	second.newRuntime = func(a Agent) (*Child, error) {
		mu.Lock()
		startedFor = append(startedFor, a.ID)
		mu.Unlock()
		return &Child{Transport: newFakeAgent()}, nil
	}
	if errs := second.ReattachAll(context.Background()); len(errs) != 0 {
		t.Fatalf("ReattachAll: %v", errs)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, id := range startedFor {
		if id == "paused" {
			t.Fatal("a record the operator paused was restored after a restart")
		}
	}
	if len(startedFor) != 1 || startedFor[0] != "running" {
		t.Fatalf("restarted records = %v, want the running one alone", startedFor)
	}
	if got := second.Recovery("paused"); got != RecoveryPaused {
		t.Fatalf("the paused record reports %q after a restart, want %q", got, RecoveryPaused)
	}
}

// TestRecoveryResumeAttemptsStartOneRuntime: two concurrent resumes of the same
// paused record serialize on its lifecycle entry, so exactly one worker starts.
func TestRecoveryResumeAttemptsStartOneRuntime(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	if err := f.ws.PutAgent(retainedRecord("a1")); err != nil {
		t.Fatal(err)
	}
	if err := f.Pause("a1"); err != nil {
		t.Fatalf("Pause: %v", err)
	}

	var mu sync.Mutex
	starts := 0
	f.newRuntime = func(a Agent) (*Child, error) {
		mu.Lock()
		starts++
		mu.Unlock()
		return &Child{Transport: newFakeAgent()}, nil
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = f.Resume(context.Background(), "a1")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent resume %d: %v", i, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if starts != 1 {
		t.Fatalf("two concurrent resumes started %d runtimes, want exactly 1", starts)
	}
	if running, _ := f.slots.stats(); running != 1 {
		t.Fatalf("slots running = %d after a double resume, want 1", running)
	}
	if _, err := f.runtimeForAgent("a1"); err != nil {
		t.Fatalf("the resumed agent has no runtime: %v", err)
	}
}

// TestRecoveryRetireRacesQueuedRestore: a retirement of a record still waiting
// for a slot wins. The record and its checkout go, and recovery never brings it
// up behind the retire.
func TestRecoveryRetireRacesQueuedRestore(t *testing.T) {
	f := newTestFleetWithLimit(t, 1)
	for _, id := range []string{"a1", "a2"} {
		if err := f.ws.PutAgent(retainedRecord(id)); err != nil {
			t.Fatal(err)
		}
	}

	blocked := make(chan struct{})
	started := make(chan string, 4)
	f.newRuntime = func(a Agent) (*Child, error) {
		started <- a.ID
		if a.ID == "a1" {
			<-blocked
		}
		return &Child{Transport: newFakeAgent()}, nil
	}

	f.StartRecovery(context.Background())
	go f.RecoverQueued()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery never started the first record")
	}
	if got := f.Recovery("a2"); got != RecoveryWaiting {
		t.Fatalf("a2 = %q, want %q before the retire", got, RecoveryWaiting)
	}

	if err := f.Discard(context.Background(), "a2"); err != nil {
		t.Fatalf("retire the queued record: %v", err)
	}
	if _, ok := f.ws.Agent("a2"); ok {
		t.Fatal("the retired record survived")
	}
	if got := f.Recovery("a2"); got != RecoveryNone {
		t.Fatalf("the retired record reports %q, want none", got)
	}
	if queued := f.RecoveryQueue(); len(queued) != 0 {
		t.Fatalf("recovery queue = %v after the retire, want empty", queued)
	}

	close(blocked)
	eventually(t, "a1 restored", func() bool { return f.Recovery("a1") == RecoveryReady })

	for {
		select {
		case id := <-started:
			if id == "a2" {
				t.Fatal("recovery started a record the operator retired")
			}
			continue
		default:
		}
		break
	}
	if _, err := f.runtimeForAgent("a2"); err == nil {
		t.Fatal("the retired record has a runtime")
	}
}

// TestPauseOfAWaitingRecordSkipsItsRestore: pausing a record that is still
// waiting for a slot records the intent and takes it out of the queue, so the
// next release does not start it.
func TestPauseOfAWaitingRecordSkipsItsRestore(t *testing.T) {
	f := newTestFleetWithLimit(t, 1)
	for _, id := range []string{"a1", "a2"} {
		if err := f.ws.PutAgent(retainedRecord(id)); err != nil {
			t.Fatal(err)
		}
	}

	blocked := make(chan struct{})
	started := make(chan string, 4)
	f.newRuntime = func(a Agent) (*Child, error) {
		started <- a.ID
		if a.ID == "a1" {
			<-blocked
		}
		return &Child{Transport: newFakeAgent()}, nil
	}

	f.StartRecovery(context.Background())
	go f.RecoverQueued()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("recovery never started the first record")
	}
	if got := f.Recovery("a2"); got != RecoveryWaiting {
		t.Fatalf("a2 = %q, want %q before the pause", got, RecoveryWaiting)
	}

	// The waiting record is paused while the other still holds the slot:
	// pausing it records the intent and takes it out of the queue.
	if err := f.Pause("a2"); err != nil {
		t.Fatalf("pause a waiting record: %v", err)
	}
	if got := f.Recovery("a2"); got != RecoveryPaused {
		t.Fatalf("a2 = %q after a pause, want %q", got, RecoveryPaused)
	}
	if queued := f.RecoveryQueue(); len(queued) != 0 {
		t.Fatalf("recovery queue = %v after pausing the waiting record, want empty", queued)
	}

	// Freeing the slot does not start the paused record.
	close(blocked)
	eventually(t, "a1 restored", func() bool { return f.Recovery("a1") == RecoveryReady })
	if err := f.Pause("a1"); err != nil {
		t.Fatalf("pause the restored record: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	for {
		select {
		case id := <-started:
			if id == "a2" {
				t.Fatal("the released slot started a record the operator paused")
			}
			continue
		default:
		}
		break
	}
	stored, ok := f.ws.Agent("a2")
	if !ok {
		t.Fatal("the paused record did not survive")
	}
	if stored.DesiredLifecycle != DesiredPaused {
		t.Fatalf("the pause intent = %q, want %q", stored.DesiredLifecycle, DesiredPaused)
	}
	if _, err := f.runtimeForAgent("a2"); err == nil {
		t.Fatal("a paused record has a runtime")
	}
}
