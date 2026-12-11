package acp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/pubsub"
	"marshal/internal/repo/gitinfo"
)

// hostSeam is the part of acpclient.Host that both arms implement (spec V1).
// Each group's plan adds its methods; plan 8 replaces it with
// acpclient.Host.
type hostSeam interface {
	TrustPrompt() acpwire.TrustPromptResult
	DecideTrust(ctx context.Context, dir string, decision acpwire.TrustDecision) error
	ProviderTemplates() []acpwire.ProviderTemplate
	ProbeProvider(ctx context.Context, name string, pc config.ProviderConfig) ([]schema.ModelInfo, error)
	CanProbeModel(ctx context.Context, name string, pc config.ProviderConfig) bool
	ProbeModel(ctx context.Context, name string, pc config.ProviderConfig, model string) (acpwire.ModelCapabilities, error)
	ListModels(ctx context.Context, name string) ([]schema.ModelInfo, bool)
	SaveModels(ctx context.Context, name string, models []schema.ModelInfo) error
	ForgetModels(ctx context.Context, name string) error
	RenameModels(ctx context.Context, from, to string) error
	PrepareProviderLogin(ctx context.Context, name string) error
	LoginProvider(ctx context.Context, name string, show func(url string)) error
	SaveUserValue(ctx context.Context, tomlPath string, value any) error
	SaveUserProviders(ctx context.Context, providers, baseline map[string]config.ProviderConfig, renamed map[string]string) error
	SaveUserPresets(ctx context.Context, presets, baseline map[string]routing.ModelPreset) error
	SaveUserModelOverrides(ctx context.Context, overrides, baseline map[string]routing.ModelOverride) error
	SaveUserModels(ctx context.Context, models config.ModelsConfig, embeddingModel string, baseline map[string]routing.ModelOverride) error
	SaveProviderKey(ctx context.Context, name, key string) error
	PreparePresets(ctx context.Context, cfg config.Config, provider, baseURL string, models []schema.ModelInfo) (map[string]routing.ModelPreset, acpwire.PresetSetup, error)
	SaveProvenance(ctx context.Context, provenance json.RawMessage) error
	ListSessions(ctx context.Context, cwd string, limit int) ([]acpwire.SessionEntry, error)
}

// seam is the part of acpclient.Session that both arms implement (spec V1).
// Each group's plan adds its methods; plan 8 replaces it with
// acpclient.Session.
type seam interface {
	ID() string
	Status() acpwire.SessionStatus
	SetNotice(ctx context.Context, notice acpwire.Notice) error
	ClearNotice(ctx context.Context, category string) error
	DismissNotice(ctx context.Context) error
	Stack(subagentID int64, busy bool) acpwire.StackSnapshot
	StackNode(ctx context.Context, nodeID string, subagentID int64) (acpwire.StackNodeResult, error)
	Callers(ctx context.Context, nodeID string) ([]string, error)
	Sheet(subagentID int64) acpwire.SessionSheet
	RefreshSheet(ctx context.Context, req acpwire.SheetRefresh) error
	ReleaseSubagent(ctx context.Context, subagentID int64) error

	Pending() acpwire.PendingRequests
	ReconcileAccess(ctx context.Context) (acpwire.AccessRequest, bool)
	AnswerApproval(ctx context.Context, key string, answer acpwire.ApprovalAnswer) error
	AnswerQuestion(ctx context.Context, key string, answers []acpwire.Answer) error
	AnswerSkillGate(ctx context.Context, key string, choice acpwire.SkillGateChoice) error
	AnswerSudo(ctx context.Context, key string, answer acpwire.SudoAnswer) error
	AnswerAccess(ctx context.Context, choice acpwire.AccessChoice) (acpwire.AccessResult, error)
	Rollback(ctx context.Context) error

	Prompt(ctx context.Context, params acpwire.PromptParams) (acpwire.PromptResult, error)
	Stop(ctx context.Context, cause string) error
	Review(ctx context.Context, params acpwire.ReviewParams) error
	RunAgent(ctx context.Context, params acpwire.AgentRunParams) error
	Suggest(ctx context.Context, lastMessage string) (string, error)
	VerifyProposal(ctx context.Context) (acpwire.VerifyCommands, error)
	Steer(ctx context.Context, text string) error
	SendNow(ctx context.Context, req acpwire.SendNowRequest) (acpwire.SteeringReceipt, error)
	PopSteering(ctx context.Context) (string, bool)
	ClearSteering(ctx context.Context) error
	SetInteraction(ctx context.Context, patch acpwire.InteractionPatch) (acpwire.Interaction, error)
	SetEffort(ctx context.Context, level string) (string, error)
	SetSudoUnlock(ctx context.Context, on bool) error
	CancelSubagent(ctx context.Context, subagentID int64) bool
	SteerSubagent(ctx context.Context, request acpwire.SubagentSteerParams) (acpwire.SubagentSteerResult, error)
	ClearFinishedRun(ctx context.Context) error
	TakeWatchResume(ctx context.Context) (name string, repeat bool, ok bool)
	Work() (acpwire.WorkSnapshot, bool)
	ListWork(ctx context.Context, query acpwire.WorkQuery) (acpwire.WorkPage, error)
	InspectWork(ctx context.Context, taskKey string, raw bool) (acpwire.WorkDetail, error)
	StopWork(ctx context.Context, taskKey, reason string) (acpwire.WorkStopResult, error)

	StartSwarm(ctx context.Context, params acpwire.SwarmParams) error
	PlanPreflight(ctx context.Context, params acpwire.PlanPreflightParams) (acpwire.PlanPreflight, error)
	StartSDD(ctx context.Context, params acpwire.SDDParams) error
	AnswerSDDGate(ctx context.Context, answer string) error
	StopSDD(ctx context.Context) error
	AuthorPlan(ctx context.Context, params acpwire.AuthorPlanParams) (acpwire.AuthoredPlan, error)

	ActiveWork() acpwire.EndWork
	AcceptEnd(ctx context.Context, params acpwire.EndAcceptParams) (acpwire.EndDecision, error)
	WaitForEnd(ctx context.Context) error
	RunExitAnalysis(ctx context.Context, goal string) error
	Postmortem(ctx context.Context) (string, error)
	Close(ctx context.Context) error

	Tools() ([]string, bool)
	PrepareMCPLogin(ctx context.Context, server string) error
	LoginMCP(ctx context.Context, server string, show func(url string)) error
	Config() config.Config
	Layers() config.Layers
	ApplyConfig(ctx context.Context, cfg config.Config) error
	ReloadConfig(ctx context.Context, cfg config.Config) (bool, error)
	ReconnectMCP(ctx context.Context) (bool, error)
	SaveProjectConfig(ctx context.Context, cfg config.Config) error
	SaveVerifyCommands(ctx context.Context, build, test string) error

	AddNote(ctx context.Context, note acpwire.Note) error
	Commands() []acpwire.CommandInfo
	Command(ctx context.Context, name string, args []string) (acpwire.CommandResult, error)
	CommandAction(ctx context.Context, id string) (acpwire.CommandResult, error)

	RecentPrompts(ctx context.Context, limit int) ([]string, error)
	SavePrompt(ctx context.Context, text string) error
	Messages(ctx context.Context, query acpwire.MessageQuery) (acpwire.MessagePage, error)
	FileIndex(ctx context.Context) ([]string, error)
	Intelligence(ctx context.Context) ([]acpwire.IntelligenceCheck, error)
	Plans(ctx context.Context) ([]acpwire.PlanCandidate, error)
	DiscardCandidate(ctx context.Context, path string) error
	ScaffoldPlan(ctx context.Context) (acpwire.ScaffoldResult, error)
	Diff(ctx context.Context, query acpwire.DiffQuery) (string, error)
	ReadFile(ctx context.Context, path string) (acpwire.FileContent, error)

	Memories(ctx context.Context) ([]acpwire.MemoryEntry, error)
	DeleteMemory(ctx context.Context, id int64) error
	Plugins(ctx context.Context) ([]acpwire.PluginEntry, error)
	ScanPlugin(ctx context.Context, source string) (acpwire.PluginScan, error)
	InstallPlugin(ctx context.Context, token, scope string) error
	DiscardPluginScan(ctx context.Context, token string) error
	RemovePlugin(ctx context.Context, name, scope string) error
	Skills(ctx context.Context) ([]acpwire.SkillEntry, error)
	LoadSkill(ctx context.Context, scope, source string) (string, error)
	InstallSkill(ctx context.Context, source, scope string) (string, error)
	RemoveSkill(ctx context.Context, scope, source string) error
	SetSkillAutoload(ctx context.Context, name string, on bool) error
	SetSkillGate(ctx context.Context, on bool) error
	ClearSkillGateDecision(ctx context.Context, skill string) error
}

// seamArm opens one implementation of the seam over d.
type seamArm struct {
	name string
	open func(t *testing.T, d service.Deps) seam
}

// seamArms returns the two implementations: the service itself, and the
// client's mirror of it over a pipe (V1).
func seamArms() []seamArm {
	return []seamArm{
		{name: "service", open: openServiceSeam},
		{name: "pipe", open: openPipeSeam},
	}
}

// hostArm opens both implementations of the two seams over d: the host's calls
// need the session's, so one arm hands back the pair.
type hostArm struct {
	name string
	open func(t *testing.T, d service.Deps) (hostSeam, seam)
}

// hostArms returns the two implementations of both seams, as seamArms does for
// the session's alone (V1).
func hostArms() []hostArm {
	return []hostArm{
		{name: "service", open: openServiceArms},
		{name: "pipe", open: openPipeArms},
	}
}

// openServiceSeam is the service arm: the session service.New builds for d.
func openServiceSeam(t *testing.T, d service.Deps) seam {
	t.Helper()
	_, sess := openServiceArms(t, d)
	return sess
}

// openServiceArms is the service arm for both seams: the host and the session
// service.New builds for d.
func openServiceArms(t *testing.T, d service.Deps) (hostSeam, seam) {
	t.Helper()
	host, sess := service.New(d)
	t.Cleanup(sess.Release)
	return host, sess
}

// openPipeSeam is the pipe arm: a server serving the status handlers over d's
// state, and a marshal client's session attached to it.
func openPipeSeam(t *testing.T, d service.Deps) seam {
	t.Helper()
	return openPipeSeamTB(t, d)
}

// openPipeArms is the pipe arm for both seams: the client's host and its
// session, over a server serving d's state.
func openPipeArms(t *testing.T, d service.Deps) (hostSeam, seam) {
	t.Helper()
	return openPipeArmsTB(t, d)
}

// openPipeSeamTB is openPipeSeam for a benchmark, whose *testing.B the arm's
// *testing.T does not accept. Both ends close with the test, as
// startTestAgent closes them.
func openPipeSeamTB(tb testing.TB, d service.Deps) seam {
	tb.Helper()
	_, sess := openPipeArmsTB(tb, d)
	return sess
}

// openPipeArmsTB is openPipeArms for a benchmark, whose *testing.B the arm's
// *testing.T does not accept. Both ends close with the test, as
// startTestAgent closes them.
func openPipeArmsTB(tb testing.TB, d service.Deps) (hostSeam, seam) {
	tb.Helper()

	servedHost, served := service.New(d)
	// A state built without a persisted session ID — the 4a fixture's — has no
	// ID setter, so it is served under the fixture ID the stack tests use.
	// Every other state is served under its own, and the two must agree: a
	// case that attached an id the agent never had would pass for the wrong
	// reason.
	sessionID := served.ID()
	if sessionID == "" {
		sessionID = stackWireSession
	} else if want := d.State.SessionID(); sessionID != want {
		tb.Fatalf("the seam serves %q but the state's session ID is %q", sessionID, want)
	}

	client, agent := rpc.Pipe()
	srv := NewServer(agent, agent, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	// The agent's end sets its own cap; neither end inherits the default (P3 R2).
	srv.MaxLineBytes = rpc.MaxFrameBytes
	registerInitialize(srv)
	statuses := NewStatusManager(StatusManagerConfig{
		Lookup: func(id string) (*service.Session, bool) {
			return served, id == sessionID
		},
		Notify:  srv.Notify,
		Marshal: srv.marshalClient,
	})
	registerStatus(srv, statuses)
	turns, sheets := serveTranscript(tb, srv, d, served, sessionID)
	// The request manager's forwarders carry pending_requests, so they join
	// the barrier after the sheet manager's (P3 plan 5).
	requests := serveRequests(tb, srv, served, sessionID)
	// The settings manager's config forwarder carries session_config (P3 plan
	// 7a) and the control manager's carries work_snapshot (P3 plan 6b), so both
	// fence last. The pipe arm serves no works or watches: those are the host's,
	// and this fixture has none.
	settings := serveSettings(tb, srv, servedHost, served, sessionID)
	controls := serveControls(tb, srv, served, sessionID)
	// The browser handlers serve the notes, commands, browsers and project
	// reads on the same service, and run no forwarders: they add nothing to
	// the barrier (P3 plan 7b).
	serveBrowsers(tb, srv, served, sessionID)
	// The end manager's forwarder carries end_work (P3 plan 6c), so it fences
	// after the control manager's.
	ends := serveEnds(tb, srv, servedHost, served, sessionID)
	srv.SetResponseBarrier(responseBarrier(turns, nil, nil, statuses, sheets, requests, settings, controls, ends))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx)
	}()
	tb.Cleanup(func() {
		cancel()
		_ = agent.Close()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			tb.Error("the server did not stop")
		}
	})

	host, err := rpc.Dial(ctx, client, rpc.DialOptions{SharedFilesystem: true})
	if err != nil {
		tb.Fatalf("dial: %v", err)
	}
	tb.Cleanup(func() {
		statuses.Close()
		served.Release()
		_ = host.Close()
	})

	sess, err := host.Attach(context.Background(), sessionID)
	if err != nil {
		tb.Fatalf("attach %q: %v", sessionID, err)
	}
	return host, sess
}

// serveSettings registers the settings handlers on the pipe arm's server over
// the served host and service, and returns the manager the barrier fences
// (P3 plan 7a).
func serveSettings(tb testing.TB, srv *Server, servedHost *service.Host, served *service.Session, sessionID string) *SettingsManager {
	tb.Helper()
	settings := NewSettingsManager(SettingsManagerConfig{
		Lookup: func(id string) (*service.Session, bool) {
			return served, id == sessionID
		},
		HostLookup: func(id string) (*service.Host, bool) {
			return servedHost, id == sessionID
		},
		Notify:  srv.Notify,
		Marshal: srv.marshalClient,
	})
	// No other handlers: this arm's client declares the marshal capability, so
	// every settings method reaches the session's service.
	registerSettings(srv, settings, nil)
	tb.Cleanup(settings.Close)
	return settings
}

// serveTranscript registers the transcript handlers on the pipe arm's server
// over the served state and service, and returns the managers the barrier
// fences. The runtime it serves carries no runner: the transcript reads need
// the session's state and events, not a runner (P3 R4).
func serveTranscript(tb testing.TB, srv *Server, d service.Deps, served *service.Session, sessionID string) (*TurnManager, *SheetManager) {
	tb.Helper()
	// The runtime carries an event broker, as stackAgent.install makes one.
	broker := pubsub.NewBroker[session.Event]()
	// A runtime attaches its broker to its state. Without it, a call that
	// changes the transcript marks nothing dirty here, so the idle stack loop
	// would never flush the patch and a read after a note would miss it (P3
	// plan 7b decision 6).
	d.State.SetEventBroker(broker)
	runtime := func(id string) (*TurnRuntime, bool) {
		return &TurnRuntime{SessionID: sessionID, State: d.State, Events: broker}, id == sessionID
	}
	lookup := func(id string) (*service.Session, bool) {
		return served, id == sessionID
	}
	turns := NewTurnManager(TurnManagerConfig{
		Lookup:  runtime,
		Reads:   runtime,
		Notify:  srv.Notify,
		Marshal: srv.marshalClient,
	})
	sheets := NewSheetManager(SheetManagerConfig{
		Lookup:  lookup,
		Notify:  srv.Notify,
		Marshal: srv.marshalClient,
	})
	tb.Cleanup(sheets.Close)
	registerTranscript(srv, turns, sheets, lookup)
	return turns, sheets
}

// seamState builds a state the way the TUI tests do. It is the service's
// newState, copied here so the harness does not depend on its package.
func seamState(t *testing.T, id string) *session.State {
	t.Helper()
	return session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: id})
}

// serveRequests registers the request handlers on the pipe arm's server over
// the served service, and returns the manager the barrier fences.
func serveRequests(tb testing.TB, srv *Server, served *service.Session, sessionID string) *RequestManager {
	tb.Helper()
	requests := NewRequestManager(RequestManagerConfig{
		Lookup: func(id string) (*service.Session, bool) {
			return served, id == sessionID
		},
		Notify:  srv.Notify,
		Marshal: srv.marshalClient,
	})
	registerRequests(srv, requests)
	tb.Cleanup(requests.Close)
	return requests
}

// serveControls registers the control handlers on the pipe arm's server over
// the served service, and returns the manager the barrier fences.
func serveControls(tb testing.TB, srv *Server, served *service.Session, sessionID string) *ControlManager {
	tb.Helper()
	controls := NewControlManager(ControlManagerConfig{
		Lookup: func(id string) (*service.Session, bool) {
			return served, id == sessionID
		},
		Notify:  srv.Notify,
		Marshal: srv.marshalClient,
	})
	// A nil others map is what the pipe arm wants: every marshalOr method
	// answers a non-marshal client method-not-found. This arm's client always
	// declares the capability, so it reaches the control manager.
	registerControls(srv, controls, nil)
	tb.Cleanup(controls.Close)
	return controls
}

// seamPtr is the address of v, for the interaction patch's optional fields.
func seamPtr[T any](v T) *T { return &v }

// TestStatusConformance runs every status case against both arms of the seam:
// the service itself, and the client's mirror of it over a pipe. The same
// answers from both is V1.
func TestStatusConformance(t *testing.T) {
	cases := []struct {
		name string
		run  func(t *testing.T, open func(t *testing.T, d service.Deps) seam)
	}{
		{name: "a fresh state", run: statusOfAFreshState},
		{name: "the status mirrors the state", run: statusMirrorsTheState},
		{name: "the notice calls change the banner", run: noticeCallsChangeTheBanner},
		{name: "a notice category that matches nothing is refused", run: aNoticeCategoryThatMatchesNothingIsRefused},
		{name: "the runtime's notice reaches the status", run: statusCarriesTheRuntimesNotice},
	}
	for _, arm := range seamArms() {
		for _, tc := range cases {
			t.Run(arm.name+"/"+tc.name, func(t *testing.T) {
				tc.run(t, arm.open)
			})
		}
	}
}

// statusOfAFreshState pins what a session that has done nothing reports: no
// turn route, no quota, and an activity with no start.
func statusOfAFreshState(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	state := seamState(t, "s1")
	sess := open(t, service.Deps{State: state})

	got := sess.Status()
	if got.WorkingDir != state.WorkingDir {
		t.Errorf("WorkingDir = %q, want the state's %q", got.WorkingDir, state.WorkingDir)
	}
	if got.TurnRoute != nil {
		t.Errorf("TurnRoute = %+v, want nil between turns", got.TurnRoute)
	}
	if got.Quota != nil {
		t.Errorf("Quota = %+v, want nil before the provider reports one", got.Quota)
	}
	if want := string(state.InteractionState().Mode); got.Interaction.Mode != want {
		t.Errorf("Interaction.Mode = %q, want %q", got.Interaction.Mode, want)
	}
	if got.Activity.StartedAt != 0 {
		t.Errorf("Activity.StartedAt = %d, want 0 when the activity has no start", got.Activity.StartedAt)
	}
}

// statusMirrorsTheState sets every field before the arm opens, and compares the
// status with the value it should carry. Every field is planted before open
// because the pipe arm's first value is read when it attaches: a change after
// that arrives only with the forwarder's next tick.
func statusMirrorsTheState(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	state := seamState(t, "s1")
	home := t.TempDir()

	active := session.RouteInfo{
		Role:             routing.RoleImplementer,
		Profile:          "profile-a",
		Preset:           "preset-a",
		Provider:         "provider-a",
		Model:            "model-a",
		LocalOnly:        true,
		Thinking:         "high",
		ReasoningCapable: true,
		Active:           true,
	}
	turn := session.RouteInfo{
		Role:             routing.RoleReviewer,
		Profile:          "profile-b",
		Preset:           "preset-b",
		Provider:         "provider-b",
		Model:            "model-b",
		LocalOnly:        true,
		Thinking:         "low",
		ReasoningCapable: true,
		Active:           true,
	}
	state.SetActiveRoute(active)
	state.SetTurnRoute(turn)
	state.SetTurnUsage(1200)
	state.SetTurnContextWindow(8000)
	state.SetTurnQuota(&schema.QuotaInfo{
		PlanType:                "plus",
		PrimaryUsedPercent:      12,
		PrimaryResetAfterSecs:   14845,
		PrimaryWindowMinutes:    300,
		SecondaryUsedPercent:    34,
		SecondaryResetAfterSecs: 601645,
		SecondaryWindowMinutes:  10080,
	})
	state.SetEffortOverride(session.EffortOverride{Level: "high", Provider: "provider-a", Model: "model-a"})
	if _, err := state.ApplyInteraction(interaction.Patch{
		Mode: seamPtr(interaction.ModeAct),
		Auto: seamPtr(true),
	}); err != nil {
		t.Fatalf("ApplyInteraction: %v", err)
	}
	state.SetSudoUnlockEnabled(true)
	state.SetTrusted(true)
	state.SetActivity(session.Activity{
		Kind:      session.ActivityTool,
		Label:     "reading",
		StartedAt: time.Unix(100, 5_000_000),
	})
	state.SetWorkspace(session.Workspace{
		ProjectRoot:  "/project",
		ActiveRoot:   "/project/worktree",
		Branch:       "feature",
		BaseSha:      "abc123",
		TargetBranch: "main",
	})
	state.SetBrowserInfo(session.BrowserInfo{
		Active:      true,
		ToolName:    "browser_navigate",
		URL:         "https://example.com",
		Title:       "Example",
		Mode:        "read",
		SessionOpen: true,
		UpdatedAt:   time.Unix(200, 0),
	})
	state.SetSandboxInfo(session.SandboxInfo{Backend: "container", NetworkIsolation: true})
	state.BeginGeneration("g", 2, "d")
	// Plant the identity, backup and subagent state the TUI reads: a fresh
	// state has leaf 0 and no branches, so without this the expectations below
	// could not tell a mirrored value from a hard-coded zero.
	state.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	state.AddMessage(session.RoleAssistant, "hi", session.ContentTypeMarkdown)
	state.StoreBackup([]session.BackupFile{{Path: "notes.txt", Content: "old"}})
	child := seamState(t, "child")
	view := state.RegisterSubagent("scout", child)

	sess := open(t, service.Deps{
		State:   state,
		HomeDir: home,
		GitInfo: func(string) gitinfo.Info {
			return gitinfo.Info{Branch: "feature", Worktree: "wt", InRepo: true}
		},
	})

	got := sess.Status()
	want := acpwire.SessionStatus{
		WorkingDir:    state.WorkingDir,
		GenerationSeq: 2,
		LeafID:        state.LeafID(),
		Branches:      state.Branches(),
		ActiveRoute: acpwire.Route{
			Role:             string(routing.RoleImplementer),
			Profile:          "profile-a",
			Preset:           "preset-a",
			Provider:         "provider-a",
			Model:            "model-a",
			LocalOnly:        true,
			Thinking:         "high",
			ReasoningCapable: true,
			Active:           true,
		},
		TurnRoute: &acpwire.Route{
			Role:             string(routing.RoleReviewer),
			Profile:          "profile-b",
			Preset:           "preset-b",
			Provider:         "provider-b",
			Model:            "model-b",
			LocalOnly:        true,
			Thinking:         "low",
			ReasoningCapable: true,
			Active:           true,
		},
		TurnUsed:   1200,
		TurnWindow: 8000,
		Quota: &acpwire.Quota{
			PlanType:              "plus",
			PrimaryUsedPercent:    12,
			PrimaryResetAfterMs:   14845000,
			PrimaryWindowMs:       18000000,
			SecondaryUsedPercent:  34,
			SecondaryResetAfterMs: 601645000,
			SecondaryWindowMs:     604800000,
		},
		Effort: acpwire.Effort{Level: "high", Provider: "provider-a", Model: "model-a"},
		Interaction: acpwire.Interaction{
			Mode: string(interaction.ModeAct),
			Auto: true,
			// Enabling Auto grants System access in the same transaction
			// (interaction.Apply).
			System:   true,
			Revision: state.InteractionState().Revision,
		},
		SudoUnlock: true,
		Trusted:    true,
		HasBackup:  true,

		// The session advertises every child control it registers (task 2 of
		// the studio worker plan); settings are enforced since task 3, so the
		// bit is set too.
		SubagentControls: acpwire.MarshalSubagentCapabilities(),

		SubagentRunning: true,
		Activity: acpwire.Activity{
			Kind:      string(session.ActivityTool),
			Label:     "reading",
			StartedAt: 100005,
		},
		Workspace: acpwire.Workspace{
			ProjectRoot:  "/project",
			ActiveRoot:   "/project/worktree",
			Branch:       "feature",
			BaseSha:      "abc123",
			TargetBranch: "main",
		},
		Browser: acpwire.Browser{
			Active:      true,
			ToolName:    "browser_navigate",
			URL:         "https://example.com",
			Title:       "Example",
			Mode:        "read",
			SessionOpen: true,
			UpdatedAt:   200000,
		},
		// config.Default() leaves tools.shell.allow_network false, so only the
		// backend and the isolation are planted here.
		Sandbox: acpwire.Sandbox{Backend: "container", NetworkIsolation: true},
		// The child has no narration, so its view carries no headline.
		Subagents: []acpwire.Subagent{{
			ID:     view.ID,
			Label:  "scout",
			Status: acpwire.SubagentRunning,
			Drill: &acpwire.SubagentDrill{
				ActiveRoot: child.Workspace().ActiveRoot,
				// The child is fresh: no route, and an activity with no start.
				ActiveRoute: acpwire.Route{},
				Activity:    acpwire.Activity{Kind: string(session.ActivityIdle)},
				SessionID:   child.SessionID(),
			},
		}},
		Git: acpwire.Git{Branch: "feature", Worktree: "wt", InRepo: true},
		// The gate is the state's session-scope switch and its sticky
		// decisions; a fresh state has it on with none recorded.
		SkillGate: acpwire.SkillGateState{Enabled: state.SkillGateEnabled()},
		// The two files a config write changes come from the session's Deps and
		// its state's working directory, not from the state's setters.
		UserConfigPath:    config.UserConfigPath(home),
		ProjectConfigPath: config.ProjectConfigPath(state.WorkingDir),
	}
	// LeafID and Branches are the only expectations the state itself supplies,
	// so pin that the planted values are non-trivial: a Status() that
	// hard-coded zero would otherwise compare equal to them.
	if got.LeafID == 0 {
		t.Errorf("LeafID = 0, want the non-zero leaf planted by AddMessage")
	}
	if len(got.Branches) == 0 {
		t.Errorf("Branches = %v, want the branch tips planted by AddMessage", got.Branches)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Status() =\n%+v\nwant\n%+v", got, want)
	}
}

// noticeCallsChangeTheBanner pins the four notice calls through the state they
// set: clearing is by category, and dismissing ignores the category. The calls
// go through the seam, so a read after one is current on both arms: the
// barrier makes sure the call's update is written before its response.
func noticeCallsChangeTheBanner(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	state := seamState(t, "s1")
	sess := open(t, service.Deps{State: state})
	ctx := context.Background()

	if err := sess.SetNotice(ctx, acpwire.Notice{
		Category: acpwire.NoticeProvider,
		Severity: acpwire.NoticeWarn,
		Message:  "slow model",
	}); err != nil {
		t.Fatalf("SetNotice: %v", err)
	}
	got := sess.Status().Notice
	if got == nil {
		t.Fatalf("Status().Notice = nil, want the notice just set")
	}
	if got.Category != acpwire.NoticeProvider {
		t.Errorf("category = %q, want %q", got.Category, acpwire.NoticeProvider)
	}
	if got.Severity != acpwire.NoticeWarn {
		t.Errorf("severity = %q, want %q", got.Severity, acpwire.NoticeWarn)
	}
	if got.Message != "slow model" {
		t.Errorf("message = %q, want %q", got.Message, "slow model")
	}
	if got.SetAt == 0 {
		t.Errorf("SetAt = 0, want the clock's stamp")
	}

	// A success in another subsystem leaves the provider's notice alone.
	if err := sess.ClearNotice(ctx, acpwire.NoticeConfig); err != nil {
		t.Fatalf("ClearNotice(config): %v", err)
	}
	if sess.Status().Notice == nil {
		t.Fatalf("Status().Notice = nil after clearing another category, want it kept")
	}
	if err := sess.ClearNotice(ctx, acpwire.NoticeProvider); err != nil {
		t.Fatalf("ClearNotice(provider): %v", err)
	}
	if got := sess.Status().Notice; got != nil {
		t.Errorf("Status().Notice = %+v after clearing its own category, want nil", got)
	}

	if err := sess.SetNotice(ctx, acpwire.Notice{
		Category: acpwire.NoticeTool,
		Message:  "tool failed",
	}); err != nil {
		t.Fatalf("SetNotice: %v", err)
	}
	if err := sess.DismissNotice(ctx); err != nil {
		t.Fatalf("DismissNotice: %v", err)
	}
	if got := sess.Status().Notice; got != nil {
		t.Errorf("Status().Notice = %+v after DismissNotice, want nil", got)
	}
}

// aNoticeCategoryThatMatchesNothingIsRefused pins that clearing by a category
// the wire does not carry is an error, not a silent success: the banner is
// kept, and the caller learns the call dismissed nothing.
func aNoticeCategoryThatMatchesNothingIsRefused(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	state := seamState(t, "s1")
	sess := open(t, service.Deps{State: state})
	ctx := context.Background()

	if err := sess.SetNotice(ctx, acpwire.Notice{
		Category: acpwire.NoticeProvider,
		Severity: acpwire.NoticeError,
		Message:  "boom",
	}); err != nil {
		t.Fatalf("SetNotice: %v", err)
	}
	if err := sess.ClearNotice(ctx, "Provider "); err == nil {
		t.Fatalf("ClearNotice(%q) succeeded, want an error: it matches no banner", "Provider ")
	}
	if got := sess.Status().Notice; got == nil {
		t.Fatalf("Status().Notice = nil after a refused clear, want the provider's banner kept")
	}
	if err := sess.ClearNotice(ctx, acpwire.NoticeProvider); err != nil {
		t.Fatalf("ClearNotice(provider): %v", err)
	}
	if got := sess.Status().Notice; got != nil {
		t.Fatalf("Status().Notice = %+v after clearing the provider's, want nil", got)
	}
}

// statusCarriesTheRuntimesNotice checks a notice the runtime set directly
// reaches the status with every field, its time in milliseconds. The notice is
// set before open, so the pipe arm's first value carries it.
func statusCarriesTheRuntimesNotice(t *testing.T, open func(t *testing.T, d service.Deps) seam) {
	state := seamState(t, "s1")
	state.SetNotice(session.Notice{
		Category: session.NoticeTool,
		Severity: session.SeverityWarn,
		Message:  "command timed out",
		Hint:     "try a narrower test",
		Source:   "shell.run",
		SetAt:    time.UnixMilli(1700000000000),
	})
	sess := open(t, service.Deps{State: state})

	got := sess.Status().Notice
	if got == nil {
		t.Fatalf("Status().Notice = nil, want the runtime's notice")
	}
	want := acpwire.Notice{
		Category: acpwire.NoticeTool,
		Severity: acpwire.NoticeWarn,
		Message:  "command timed out",
		Hint:     "try a narrower test",
		Source:   "shell.run",
		SetAt:    1700000000000,
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("Status().Notice = %+v, want %+v", *got, want)
	}
}

// noticeCalls returns the pair the budget alternates between, so each call
// changes the status and its update is sent.
func noticeCalls() [2]acpwire.Notice {
	return [2]acpwire.Notice{
		{Category: acpwire.NoticeTool, Severity: acpwire.NoticeWarn, Message: "first"},
		{Category: acpwire.NoticeTool, Severity: acpwire.NoticeWarn, Message: "second"},
	}
}

// TestNoticeCallBudget holds R10's 1ms budget for a notice call over the pipe on
// the 2,000-call session: the call includes its barrier and its update (P3 plan
// 3b).
func TestNoticeCallBudget(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("timing budget: skipped under -short and with the race detector")
	}
	st := largeStackSession(t)
	logLargeStackShape(t, st)
	sess := openPipeSeamTB(t, service.Deps{State: st})

	const runs = 30
	notices := noticeCalls()
	ctx := context.Background()
	durations := make([]time.Duration, 0, runs)
	for i := 0; i < runs; i++ {
		start := time.Now()
		if err := sess.SetNotice(ctx, notices[i%len(notices)]); err != nil {
			t.Fatalf("SetNotice: %v", err)
		}
		durations = append(durations, time.Since(start))
	}
	median := medianDuration(durations)
	t.Logf("notice call: median %v over %d runs (budget 1ms)", median, runs)
	if median >= time.Millisecond {
		t.Fatalf("notice call median = %v, budget 1ms (R10): do not loosen it", median)
	}
}

// BenchmarkNoticeCall measures a notice call over the pipe on the large
// session, its update included, as R10's budget is stated.
func BenchmarkNoticeCall(b *testing.B) {
	st := largeStackSession(b)
	logLargeStackShape(b, st)
	sess := openPipeSeamTB(b, service.Deps{State: st})

	notices := noticeCalls()
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := sess.SetNotice(ctx, notices[i%len(notices)]); err != nil {
			b.Fatalf("SetNotice: %v", err)
		}
	}
}
