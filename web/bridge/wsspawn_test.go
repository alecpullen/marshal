package bridge

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// wsSpawnFleet is a fleet with a fake parse agent, a fake image runtime,
// and a fake agent per spawn whose container config is captured.
type wsSpawnEnv struct {
	f      *Fleet
	imgs   *fakeImages
	agents map[string]*fakeAgent
	cfgs   map[string]ContainerConfig
	// setupsAtStart is how many setup commands had run when each agent's
	// runtime was created.
	setupsAtStart map[string]int
}

func newWSSpawnEnv(t *testing.T) *wsSpawnEnv {
	t.Helper()
	f, _, imgs := wsFleet(t)
	env := &wsSpawnEnv{f: f, imgs: imgs, agents: map[string]*fakeAgent{}, cfgs: map[string]ContainerConfig{}, setupsAtStart: map[string]int{}}
	f.newRuntime = func(a Agent) (*Child, error) {
		cfg, err := f.containerConfigFor(a, "/usr/bin/docker", "docker")
		if err != nil {
			return nil, err
		}
		env.cfgs[a.ID] = cfg
		env.setupsAtStart[a.ID] = imgs.count("run", "--rm", "--name")
		fa := newFakeAgent()
		env.agents[a.ID] = fa
		return &Child{Transport: fa}, nil
	}
	return env
}

// builtTemplate publishes doc as name and marks it built.
func (e *wsSpawnEnv) builtTemplate(t *testing.T, name string, doc WSDoc) {
	t.Helper()
	publishDoc(t, e.f, name, doc)
	if err := e.f.templates.SetBuild(name, 1, "ok", "marshal-derived-"+name, 1, 1); err != nil {
		t.Fatal(err)
	}
}

func (e *wsSpawnEnv) spawn(t *testing.T, opts SpawnOptions) (string, error) {
	t.Helper()
	root := t.TempDir()
	return e.f.Spawn(ctlContext(t), root, opts)
}

func TestSpawnWorkspaceRunsInTheBuiltImage(t *testing.T) {
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	doc.Mounts = []WSMount{{Volume: "gocache", Target: "/go/pkg", Readonly: false}}
	doc.Files = map[string]WSFile{"conf/app.toml": {Target: "/etc/app.toml", Readonly: true}}
	doc.Resources = WSResources{CPU: 3, Memory: "6g", Timeout: "2h"}
	e.builtTemplate(t, "svc", doc)

	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := e.cfgs[id]
	args := strings.Join(newContainerTransport(cfg).buildRunArgs(), " ")
	for _, want := range []string{
		"marshal-derived-svc acp",
		"--mount type=volume,source=gocache,target=/go/pkg",
		"--mount type=bind,source=" + filepath.Join(e.f.stateDir, "workspaces/svc/files/conf/app.toml") + ",target=/etc/app.toml,readonly",
		"--cpus 3", "--memory 6144m",
	} {
		if !strings.Contains(args, want) {
			t.Errorf("run args lack %q:\n%s", want, args)
		}
	}
	a, _ := e.f.ws.Agent(id)
	if a.Workspace == nil || a.Workspace.Name != "svc" || a.Workspace.Version != 1 || a.Workspace.Source != "studio" {
		t.Fatalf("agent workspace = %+v", a.Workspace)
	}
	if snap := e.f.Snapshot(); len(snap) != 1 || snap[0].Workspace == nil || snap[0].Workspace.Name != "svc" {
		t.Fatalf("snapshot = %+v", snap)
	}
	// The derive step must not run again over an already-derived image.
	if n := e.imgs.count("build"); n != 0 {
		t.Fatalf("spawn issued %d builds", n)
	}
}

func TestSpawnWorkspaceUsesTheProjectDefault(t *testing.T) {
	e := newWSSpawnEnv(t)
	e.builtTemplate(t, "svc", sampleDoc("svc"))
	root := t.TempDir()
	if err := e.f.ws.PutProjectSettings(root, ProjectSettings{Workspace: "svc"}); err != nil {
		t.Fatal(err)
	}
	id, err := e.f.Spawn(ctlContext(t), root, SpawnOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := e.f.ws.Agent(id); a.Workspace == nil || a.Workspace.Name != "svc" {
		t.Fatalf("agent workspace = %+v", a.Workspace)
	}
}

func TestSpawnWithoutAWorkspaceIsUnchanged(t *testing.T) {
	e := newWSSpawnEnv(t)
	id, err := e.spawn(t, SpawnOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := e.f.ws.Agent(id); a.Workspace != nil {
		t.Fatalf("workspace = %+v", a.Workspace)
	}
	if len(e.cfgs[id].ExtraMounts) != 0 || len(e.cfgs[id].ExtraEnv) != 0 {
		t.Fatalf("extras leaked into a plain spawn: %+v", e.cfgs[id])
	}
}

func TestSpawnWorkspaceNotBuilt(t *testing.T) {
	e := newWSSpawnEnv(t)
	publishDoc(t, e.f, "svc", sampleDoc("svc")) // pending, never built
	_, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if !errors.Is(err, ErrWorkspaceNotBuilt) {
		t.Fatalf("err = %v", err)
	}
	if len(e.f.ws.Agents()) != 0 {
		t.Fatal("a refused spawn left an agent behind")
	}
	rec := httpCode(t, e.f, err)
	if rec != 409 {
		t.Fatalf("status = %d", rec)
	}
}

func TestSpawnWorkspaceSetupRunsBeforeTheAgentAndFailureAborts(t *testing.T) {
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	// This test is about the setup step's ordering, not about network policy:
	// an open workspace keeps it out of the fail-closed rule for a restricted
	// workspace on a bridge with no egress proxy.
	doc.Network.Mode = EgressModeOpen
	doc.Setup = WSSetup{Run: "make deps"}
	e.builtTemplate(t, "svc", doc)

	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	if e.setupsAtStart[id] != 1 {
		t.Fatalf("setup commands before the agent started = %d, want 1", e.setupsAtStart[id])
	}
	var setup []string
	for _, c := range e.imgs.cmds {
		if len(c) > 4 && strings.HasPrefix(c[4], setupContainerPrefix) {
			setup = c
		}
	}
	joined := strings.Join(setup, " ")
	if !strings.Contains(joined, "--entrypoint sh marshal-derived-svc -c make deps") || strings.Contains(joined, " -d ") {
		t.Fatalf("setup command = %q", joined)
	}

	// A failing setup aborts the spawn and reports the output.
	e2 := newWSSpawnEnv(t)
	e2.builtTemplate(t, "svc", doc)
	e2.imgs.out["run"] = "npm ERR! missing script\n"
	failing := e2.f.runner
	e2.f.runner = func(name string, args ...string) ([]byte, error) {
		out, err := failing(name, args...)
		if len(args) > 0 && args[0] == "run" {
			return out, errors.New("exit status 2")
		}
		return out, err
	}
	_, err = e2.spawn(t, SpawnOptions{Workspace: "svc"})
	var sf ErrSetupFailed
	if !errors.As(err, &sf) || !strings.Contains(sf.Output, "missing script") {
		t.Fatalf("err = %v", err)
	}
	if len(e2.agents) != 0 || len(e2.f.ws.Agents()) != 0 {
		t.Fatal("a failed setup still started an agent")
	}
	if code := httpCode(t, e2.f, err); code != 502 {
		t.Fatalf("status = %d", code)
	}
}

func TestSpawnWorkspaceRefusesAnInvalidPolicyMode(t *testing.T) {
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	// "acceptEdits" is the documented invalid case: a retired spelling the
	// ask/act model does not accept for a workspace policy. It must fail the
	// spawn rather than being forwarded verbatim as a starting grant.
	doc.Policy = WSPolicy{Mode: "acceptEdits", Allow: []string{"go test *"}}
	e.builtTemplate(t, "svc", doc)
	if _, err := e.spawn(t, SpawnOptions{Workspace: "svc"}); err == nil {
		t.Fatal("a workspace with an invalid policy mode started an agent")
	} else if !strings.Contains(err.Error(), "acceptEdits") {
		t.Fatalf("err = %v, want the invalid mode named", err)
	}
}

func TestSpawnWorkspaceRefusesBadMountTargets(t *testing.T) {
	for name, m := range map[string]WSMount{
		"work":     {Volume: "v", Target: "/work"},
		"inside":   {Volume: "v", Target: "/run/marshal/x"},
		"marshal":  {Volume: "v", Target: "/marshal/config"},
		"sock":     {Volume: "v", Target: "/var/run/docker.sock"},
		"relative": {Volume: "v", Target: "data"},
		"inject":   {Volume: "v", Target: "/x,source=/etc"},
		"volume":   {Volume: "v,bind", Target: "/x"},
		"neither":  {Target: "/x"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWSSpawnEnv(t)
			doc := sampleDoc("svc")
			doc.Mounts = []WSMount{m}
			e.builtTemplate(t, "svc", doc)
			if _, err := e.spawn(t, SpawnOptions{Workspace: "svc"}); !errors.Is(err, ErrWorkspaceMountTarget) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	// A target used twice is refused too.
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	doc.Mounts = []WSMount{{Volume: "a", Target: "/data"}, {Volume: "b", Target: "/data"}}
	e.builtTemplate(t, "svc", doc)
	if _, err := e.spawn(t, SpawnOptions{Workspace: "svc"}); !errors.Is(err, ErrWorkspaceMountTarget) {
		t.Fatalf("duplicate target err = %v", err)
	}
	// And a file source may not climb out of the file store.
	e = newWSSpawnEnv(t)
	doc = sampleDoc("svc")
	doc.Files = map[string]WSFile{"../../secrets": {Target: "/x"}}
	e.builtTemplate(t, "svc", doc)
	if _, err := e.spawn(t, SpawnOptions{Workspace: "svc"}); !errors.Is(err, ErrWorkspaceMountTarget) {
		t.Fatalf("file escape err = %v", err)
	}
}

func TestWorkspaceFilesRejectsDotSource(t *testing.T) {
	// "." is the files/ store itself: mounting it would hand a template
	// every file any workspace of the store declares.
	f := &Fleet{stateDir: t.TempDir()}
	doc := WSDoc{Files: map[string]WSFile{".": {Target: "/opt/store"}}}
	if _, err := f.workspaceMounts(context.Background(), doc, "svc"); !errors.Is(err, ErrWorkspaceMountTarget) {
		t.Fatalf("workspaceMounts with src %q = %v, want ErrWorkspaceMountTarget", ".", err)
	}
}

func TestValidateMountTargetRejectsReservedAncestors(t *testing.T) {
	// An ancestor of a reserved path replaces the reserved path wholesale:
	// /run would shadow /run/marshal, /var /var/run/docker.sock, and /usr
	// the marshal binary a derived image copies into /usr/local/bin.
	for _, target := range []string{
		"/run", "/var", "/var/run",
		"/usr", "/usr/local", "/usr/local/bin", "/usr/local/bin/marshal",
		"/work", "/marshal", "/run/marshal/sub", "/var/run/docker.sock",
	} {
		if err := validateMountTarget(target); !errors.Is(err, ErrWorkspaceMountTarget) {
			t.Errorf("validateMountTarget(%q) = %v, want a refusal", target, err)
		}
	}
	// A mount beside a reserved path, or deeper inside an ancestor, shadows
	// nothing the bridge owns.
	for _, target := range []string{"/run/app", "/var/lib/app", "/usr/local/share/data", "/home/dev", "/opt/data"} {
		if err := validateMountTarget(target); err != nil {
			t.Errorf("validateMountTarget(%q) = %v, want acceptance", target, err)
		}
	}
}

func TestSpawnWorkspaceMountsARepoMirrorReadOnly(t *testing.T) {
	bare := newBareRepoFixture(t)
	e := newWSSpawnEnv(t)
	e.f.git = testGitRunner(t)
	if err := e.f.ws.PutRepo(Repo{ID: "lib", URL: bare, OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	doc := sampleDoc("svc")
	doc.Mounts = []WSMount{{Repo: "lib", Target: "/libs/lib"}}
	e.builtTemplate(t, "svc", doc)
	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(newContainerTransport(e.cfgs[id]).buildRunArgs(), " ")
	want := "--mount type=bind,source=" +
		filepath.Join(e.f.stateDir, "repos", filepath.Base(mirrorDir(e.f.stateDir, bare))) +
		",target=/libs/lib,readonly"
	if !strings.Contains(args, want) {
		t.Fatalf("args lack %q:\n%s", want, args)
	}
}

func TestSpawnWorkspaceTimeoutPausesTheAgent(t *testing.T) {
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	doc.Resources.Timeout = "90m"
	e.builtTemplate(t, "svc", doc)
	var fire func()
	var armed time.Duration
	e.f.afterFunc = func(d time.Duration, fn func()) func() { armed, fire = d, fn; return func() {} }

	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	if fire != nil {
		t.Fatal("the deadline armed before any prompt")
	}
	rt, err := e.f.runtimeForAgent(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.reg.Prompt(context.Background(), e.f.sessionIDFor(rt), "go"); err != nil {
		t.Fatal(err)
	}
	if armed != 90*time.Minute || fire == nil {
		t.Fatalf("armed = %v fire=%v", armed, fire != nil)
	}
	fire()
	if _, err := e.f.runtimeForAgent(id); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("agent still running after its deadline: %v", err)
	}
	// The cancel is a notification, so Cancel returns as soon as the frame is
	// written; the fake records it on its own serve goroutine. Poll rather
	// than read the recording straight after the write.
	eventually(t, "the agent's session/cancel to be recorded", func() bool {
		return len(e.agents[id].calls("session/cancel")) == 1
	})
	tail, _ := e.f.audit.Tail(10)
	found := false
	for _, ev := range tail {
		found = found || (ev.Event == AuditAgentTimeout && ev.AgentID == id)
	}
	if !found {
		t.Fatalf("no agent_timeout audit entry in %+v", tail)
	}
}

func TestPruneKeepsAMirrorATemplateMounts(t *testing.T) {
	e := newWSSpawnEnv(t)
	f := e.f
	libURL, otherURL := "https://example.com/lib.git", "https://example.com/other.git"
	if err := f.ws.PutRepo(Repo{ID: "lib", URL: libURL, OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{libURL, otherURL} {
		dir := mirrorDir(f.stateDir, u)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	doc := sampleDoc("svc")
	doc.Mounts = []WSMount{{Repo: "lib", Target: "/libs/lib"}}
	publishDoc(t, f, "svc", doc)

	if _, err := f.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mirrorDir(f.stateDir, libURL)); err != nil {
		t.Fatalf("a mounted mirror was pruned: %v", err)
	}
	if _, err := os.Stat(mirrorDir(f.stateDir, otherURL)); !os.IsNotExist(err) {
		t.Fatalf("an unreferenced mirror survived: %v", err)
	}
}

// httpCode runs err through writeErr and returns the status.
func httpCode(t *testing.T, _ *Fleet, err error) int {
	t.Helper()
	rec := httptest.NewRecorder()
	writeErr(rec, err)
	return rec.Code
}

func TestAgentWorkspaceDocResolvesTheSpawnedWorkspace(t *testing.T) {
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	doc.Network = WSNetwork{Mode: "allowlist", Egress: []string{"api.example.com"}}
	e.builtTemplate(t, "svc", doc)
	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := e.f.ws.Agent(id)
	name, got, ok, err := e.f.AgentWorkspaceDoc(ctlContext(t), a)
	if err != nil || !ok || name != "svc" || got.Network.Mode != "allowlist" {
		t.Fatalf("got %q %+v ok=%v err=%v", name, got.Network, ok, err)
	}
	if _, _, ok, _ := e.f.AgentWorkspaceDoc(ctlContext(t), Agent{}); ok {
		t.Fatal("an agent without a workspace resolved one")
	}
}

func TestSpawnWorkspaceRefusesTheReservedVolumePrefix(t *testing.T) {
	for _, vol := range []string{"marshal-state", "marshal-anything"} {
		e := newWSSpawnEnv(t)
		doc := sampleDoc("svc")
		doc.Mounts = []WSMount{{Volume: vol, Target: "/stolen"}}
		e.builtTemplate(t, "svc", doc)
		if _, err := e.spawn(t, SpawnOptions{Workspace: "svc"}); !errors.Is(err, ErrWorkspaceMountTarget) {
			t.Fatalf("volume %q err = %v", vol, err)
		}
	}
}

// gitRepoWithTemplate is a bare repo whose checkout carries a repo
// template that extends svc.
func gitRepoWithTemplate(t *testing.T) string {
	t.Helper()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "w")
	mustGit(t, "", "clone", bare, work)
	mustGit(t, work, "config", "user.email", "test@example.com")
	mustGit(t, work, "config", "user.name", "Test")
	ov := WSDoc{Workspace: WSWorkspace{Name: "ov", Extends: "svc"}, Packages: WSPackages{}}
	ov.Setup = WSSetup{Run: "make deps"}
	if err := os.MkdirAll(filepath.Join(work, ".marshal", "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".marshal", "workspaces", "ov.toml"), wsSrc(t, ov), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, work, "add", ".")
	mustGit(t, work, "commit", "-m", "template")
	mustGit(t, work, "push", "origin", "main")
	return bare
}

func TestSpawnRepoTemplateOnAGitAgentTakesTrustFromTheRegisteredProject(t *testing.T) {
	for _, trusted := range []bool{true, false} {
		e := newWSSpawnEnv(t)
		fakeHome(t)
		e.f.git = testGitRunner(t)
		// This test is about where the repo template's trust comes from, not
		// about network policy: its base workspace is open, so the fail-closed
		// rule for a restricted workspace with no egress proxy does not fire.
		base := sampleDoc("svc")
		base.Network.Mode = EgressModeOpen
		e.builtTemplate(t, "svc", base)
		if err := e.f.ws.PutRepo(Repo{ID: "r1", URL: gitRepoWithTemplate(t), Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
			t.Fatal(err)
		}
		project := projectWithConfig(t)
		if err := e.f.ws.AddProject(project); err != nil {
			t.Fatal(err)
		}
		if err := e.f.ws.PutProjectSettings(project, ProjectSettings{Intake: ProjectIntake{RepoID: "r1"}}); err != nil {
			t.Fatal(err)
		}
		scriptedTrust(e.f, func(string) bool { return trusted })
		id, err := e.f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Workspace: "repo:ov", Prompt: "x"})
		if !trusted {
			if !errors.Is(err, ErrUntrustedRepoTemplate) {
				t.Fatalf("untrusted project: err = %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("trusted project: %v", err)
		}
		a, _ := e.f.ws.Agent(id)
		if a.Workspace == nil || a.Workspace.Source != "repo" || a.Workspace.Name != "ov" {
			t.Fatalf("agent workspace = %+v", a.Workspace)
		}
		if got := e.imgs.count("run", "--rm", "--name"); got != 1 {
			t.Fatalf("setup containers = %d, want the repo template's setup to run once", got)
		}
	}
}

func TestWorkspaceEgressMapsNetworkAndInject(t *testing.T) {
	e := newWSSpawnEnv(t)
	doc := sampleDoc("svc")
	doc.Network = WSNetwork{Mode: "allowlist", Egress: []string{"github.com"}}
	doc.Inject = map[string]WSInject{"api.example.com": {Ref: "vault:keys/api", Header: "Authorization", Format: "Bearer {value}"}}
	e.builtTemplate(t, "svc", doc)
	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := e.f.ws.Agent(id)
	name, spec, err := e.f.workspaceEgress(ctlContext(t), a)
	if err != nil || name != "svc" || spec.Mode != "allowlist" || len(spec.Allow) != 1 || spec.Allow[0] != "github.com" {
		t.Fatalf("got %q %+v %v", name, spec, err)
	}
	if len(spec.Inject) != 1 || spec.Inject[0] != (EgressInjectSpec{Host: "api.example.com", Header: "Authorization", Ref: "vault:keys/api", Format: "Bearer {value}"}) {
		t.Fatalf("inject = %+v", spec.Inject)
	}
	if n, s, err := e.f.workspaceEgress(ctlContext(t), Agent{}); err != nil || n != "" || s.Mode != "" {
		t.Fatalf("no workspace: %q %+v %v", n, s, err)
	}
}

func TestSpawnWorkspaceSetsMarshalWorkspaceEnv(t *testing.T) {
	e := newWSSpawnEnv(t)
	e.builtTemplate(t, "svc", sampleDoc("svc"))
	id, err := e.spawn(t, SpawnOptions{Workspace: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(newContainerTransport(e.cfgs[id]).buildRunArgs(), " ")
	if !strings.Contains(args, "MARSHAL_WORKSPACE=svc") {
		t.Fatalf("run args lack MARSHAL_WORKSPACE:\n%s", args)
	}
}
