package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/hooks"
	"marshal/internal/trust"
)

func hookMgmtSetup(t *testing.T) (root, home, dataDir string) {
	t.Helper()
	root = t.TempDir()
	home = t.TempDir()
	dataDir = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_CONFIG_DIR", filepath.Join(home, ".config", "marshal"))
	t.Setenv("MARSHAL_DATA_DIR", dataDir)
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".config", "marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root, home, dataDir
}

func hookMgmtRuntime(t *testing.T, root, home, dataDir string, trusted bool) *Runtime {
	t.Helper()
	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{SessionID: "s1"})
	state.SetTrusted(trusted)
	return &Runtime{
		Config: config.Default(), State: state, WorkingDir: root,
		HomeDir: home, DataDir: dataDir,
	}
}

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHooksTestGate(t *testing.T) {
	root, home, dataDir := hookMgmtSetup(t)
	marker := filepath.Join(root, "marker-ran")
	writeConfig(t, filepath.Join(root, ".marshal", "config.toml"),
		"[[hooks.entries]]\nid = \"marker\"\nevent = \"post_tool_use\"\nmatcher = \"file.edit\"\ncommand = \"touch marker-ran\"\n")
	rt := hookMgmtRuntime(t, root, home, dataDir, true)

	// Approve the project hook through the consent gate so only the release
	// gate stands between it and execution.
	ctx, err := resolveHookContext(rt)
	if err != nil {
		t.Fatal(err)
	}
	gate := ctx.gate()
	items, err := gate.Review()
	if err != nil {
		t.Fatal(err)
	}
	for i := range items {
		items[i].Proposed.Approved = true
	}
	if err := gate.Decide(items, true); err != nil {
		t.Fatal(err)
	}

	orig := hooksExecutionOpen
	hooksExecutionOpen = func() bool { return false }
	t.Cleanup(func() { hooksExecutionOpen = orig })

	event := `{"version":1,"event":"post_tool_use","tool_name":"file.edit","args":{"path":"a.go"}}`
	// Session entry point.
	reply, err := rt.manageHooks(context.Background(), acpwire.HooksRequest{
		Action: "test", Source: "project", ID: "marker", EventJSON: event,
	})
	if err != nil || reply.ErrorCode != "unavailable" {
		t.Fatalf("session test while closed = %+v, %v", reply, err)
	}
	// Headless entry point.
	wd, _ := os.Getwd()
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	reply, err = rt.RunHooks(context.Background(), acpwire.HooksRequest{
		Action: "test", Source: "project", ID: "marker", EventJSON: event,
	})
	if err != nil || reply.ErrorCode != "unavailable" {
		t.Fatalf("headless test while closed = %+v, %v", reply, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("closed gate launched the approved marker: %v", err)
	}
}

func TestHooksRoundTrip(t *testing.T) {
	root, home, dataDir := hookMgmtSetup(t)
	userPath := filepath.Join(home, ".config", "marshal", "config.toml")
	writeConfig(t, userPath, "[agent]\nsubtask_iterations = 3\n")
	projectPath := filepath.Join(root, ".marshal", "config.toml")
	writeConfig(t, projectPath, "# keep me\n[agent]\nsubtask_iterations = 4\n")
	rt := hookMgmtRuntime(t, root, home, dataDir, true)
	ctx := context.Background()

	reply, err := rt.manageHooks(ctx, acpwire.HooksRequest{Action: "list"})
	if err != nil || reply.ErrorCode != "" {
		t.Fatalf("list = %+v, %v", reply, err)
	}
	rev := reply.Revision
	if rev == "" {
		t.Fatal("list returned no revision")
	}

	def := &acpwire.HookDefinition{
		ID: "fmt", Name: "Format", Event: "post_tool_use", Matcher: "file.edit",
		Command: "echo fmt", DataAccess: "summary", OnError: "warn",
	}
	saved, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "save", Scope: "project", Revision: rev, Definition: def,
	})
	if err != nil || saved.ErrorCode != "" {
		t.Fatalf("save project = %+v, %v", saved, err)
	}
	data, _ := os.ReadFile(projectPath)
	if !strings.Contains(string(data), "fmt") || !strings.Contains(string(data), "subtask_iterations = 4") {
		t.Fatalf("project save lost content:\n%s", data)
	}
	rev = saved.Revision

	// Stale write is refused and changes nothing.
	stale, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "save", Scope: "project", Revision: "rev-old",
		Definition: &acpwire.HookDefinition{ID: "late", Event: "post_tool_use", Command: "echo late"},
	})
	if err != nil || stale.ErrorCode != "changed" {
		t.Fatalf("stale save = %+v, %v", stale, err)
	}
	data, _ = os.ReadFile(projectPath)
	if strings.Contains(string(data), `"late"`) {
		t.Fatalf("stale save wrote: %s", data)
	}

	// Invalid edit is rejected without losing the last valid file.
	bad, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "save", Scope: "project", Revision: rev,
		Definition: &acpwire.HookDefinition{ID: "bad", Command: "echo bad"},
	})
	if err != nil || bad.ErrorCode != "invalid" {
		t.Fatalf("invalid save = %+v, %v", bad, err)
	}
	data, _ = os.ReadFile(projectPath)
	if !strings.Contains(string(data), "fmt") {
		t.Fatalf("invalid save lost the valid file: %s", data)
	}

	// Global master, visibility and ceiling are global-only and preserve the
	// user file's unrelated setting.
	vis := "detailed"
	max := 2
	master := true
	global, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "save", Scope: "global", Revision: rev,
		Enabled: &master, Visibility: vis, MaxContinuations: &max,
	})
	if err != nil || global.ErrorCode != "" {
		t.Fatalf("save global = %+v, %v", global, err)
	}
	data, _ = os.ReadFile(userPath)
	if !strings.Contains(string(data), "subtask_iterations = 3") || !strings.Contains(string(data), "visibility = 'detailed'") || !strings.Contains(string(data), "max_continuations = 2") {
		t.Fatalf("global save content:\n%s", data)
	}
	rev = global.Revision
	projectVis, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "save", Scope: "project", Revision: rev, Visibility: vis,
	})
	if err != nil || projectVis.ErrorCode != "invalid" {
		t.Fatalf("project visibility = %+v, %v", projectVis, err)
	}

	// Personal toggle writes only host state.
	off := false
	personal, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "toggle", Source: "builtin", ID: "verification-reminder",
		Scope: "personal", Enabled: &off, Revision: rev,
	})
	if err != nil || personal.ErrorCode != "" {
		t.Fatalf("personal toggle = %+v, %v", personal, err)
	}
	rev = personal.Revision
	recs, err := trust.NewStore(config.DataDir(rt.HomeDir)).Hooks(root)
	if err != nil {
		t.Fatal(err)
	}
	foundPersonal := false
	for _, rec := range recs {
		if rec.Key.Source == "builtin" && rec.Key.ID == "verification-reminder" && rec.Enabled != nil && !*rec.Enabled {
			foundPersonal = true
		}
	}
	if !foundPersonal {
		t.Fatalf("personal toggle not recorded: %+v", recs)
	}
	data, _ = os.ReadFile(projectPath)
	if strings.Contains(string(data), "verification-reminder") {
		t.Fatalf("personal toggle wrote tracked config:\n%s", data)
	}

	// Project toggle of a project entry updates only the project layer.
	projectOff, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "toggle", Source: "project", ID: "fmt", Scope: "project",
		Enabled: &off, Revision: rev,
	})
	if err != nil || projectOff.ErrorCode != "" {
		t.Fatalf("project toggle = %+v, %v", projectOff, err)
	}
	data, _ = os.ReadFile(projectPath)
	if !strings.Contains(string(data), "enabled = false") || !strings.Contains(string(data), "subtask_iterations = 4") {
		t.Fatalf("project toggle content:\n%s", data)
	}
	// Stale toggle is refused.
	staleToggle, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "toggle", Source: "project", ID: "fmt", Scope: "project",
		Enabled: &master, Revision: rev,
	})
	if err != nil || staleToggle.ErrorCode != "changed" {
		t.Fatalf("stale toggle = %+v, %v", staleToggle, err)
	}
}

func dbHookTurn(turnID string, userMsgID, revision int64, public []byte) db.HookTurn {
	return db.HookTurn{
		TurnID: turnID, UserMessageID: userMsgID, Revision: revision,
		Public: public, Recovery: json.RawMessage(`{"version":1,"phase":"blocked","draft":"DRAFT"}`),
	}
}

func TestRunHooksSample(t *testing.T) {
	root, home, dataDir := hookMgmtSetup(t)
	_ = dataDir
	writeConfig(t, filepath.Join(home, ".config", "marshal", "config.toml"), `
[[hooks.entries]]
id = "dup"
event = "post_tool_use"
command = "printf '{\"message\":\"global\"}'"

[[hooks.entries]]
id = "marker"
event = "post_tool_use"
command = "touch marker-ran"

[[hooks.entries]]
id = "feedback"
event = "post_tool_use"
command = "printf '{\"message\":\"check this\"}'"

[[hooks.entries]]
id = "failing"
event = "post_tool_use"
command = "exit 3"
`)
	writeConfig(t, filepath.Join(root, ".marshal", "config.toml"), `
[[hooks.entries]]
id = "dup"
event = "post_tool_use"
command = "printf '{}'"

[[hooks.entries]]
id = "pmarker"
event = "post_tool_use"
command = "touch marker-p"
`)
	wd, _ := os.Getwd()
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	orig := hooksExecutionOpen
	hooksExecutionOpen = func() bool { return true }
	t.Cleanup(func() { hooksExecutionOpen = orig })
	ctx := context.Background()
	sample := `{"version":1,"event":"post_tool_use","tool_name":"file.edit","args":{"path":"a.go"}}`

	// Ambiguous bare id is rejected; qualifier works.
	amb, err := RunHooks(ctx, acpwire.HooksRequest{Action: "inspect", ID: "dup"})
	if err != nil || amb.ErrorCode != "invalid" || !strings.Contains(amb.Reason, "ambiguous") {
		t.Fatalf("ambiguous inspect = %+v, %v", amb, err)
	}
	qual, err := RunHooks(ctx, acpwire.HooksRequest{Action: "inspect", ID: "global:dup"})
	if err != nil || qual.ErrorCode != "" || len(qual.Items) != 1 {
		t.Fatalf("qualified inspect = %+v, %v", qual, err)
	}
	mismatch, err := RunHooks(ctx, acpwire.HooksRequest{Action: "inspect", Source: "project", ID: "global:dup"})
	if err != nil || mismatch.ErrorCode != "invalid" {
		t.Fatalf("inconsistent qualifier = %+v, %v", mismatch, err)
	}
	unknown, err := RunHooks(ctx, acpwire.HooksRequest{Action: "wat"})
	if err != nil || unknown.ErrorCode != "invalid" {
		t.Fatalf("unknown action = %+v, %v", unknown, err)
	}

	// Validation with a good and a bad candidate.
	ok := &acpwire.HookDefinition{ID: "new", Event: "post_tool_use", Command: "echo ok"}
	val, err := RunHooks(ctx, acpwire.HooksRequest{Action: "validate", Scope: "project", Definition: ok})
	if err != nil || val.ErrorCode != "" {
		t.Fatalf("validate good = %+v, %v", val, err)
	}
	bad := &acpwire.HookDefinition{ID: "new", Event: "nope", Command: "echo bad"}
	valBad, err := RunHooks(ctx, acpwire.HooksRequest{Action: "validate", Scope: "project", Definition: bad})
	if err != nil || valBad.ErrorCode != "invalid" {
		t.Fatalf("validate bad = %+v, %v", valBad, err)
	}

	// Preview and validate launch nothing.
	prev, err := RunHooks(ctx, acpwire.HooksRequest{Action: "preview", ID: "global:marker", EventJSON: sample})
	if err != nil || prev.ErrorCode != "" || prev.Result == nil || !prev.Result.Matched {
		t.Fatalf("preview marker = %+v, %v", prev, err)
	}
	if _, err := os.Stat(filepath.Join(root, "marker-ran")); !os.IsNotExist(err) {
		t.Fatalf("preview launched marker: %v", err)
	}
	noSample, err := RunHooks(ctx, acpwire.HooksRequest{Action: "preview", ID: "global:marker"})
	if err != nil || noSample.ErrorCode != "invalid" {
		t.Fatalf("preview without sample = %+v, %v", noSample, err)
	}

	// An untrusted project hook is denied without launching.
	denied, err := RunHooks(ctx, acpwire.HooksRequest{Action: "test", ID: "project:pmarker", EventJSON: sample})
	if err != nil || denied.ErrorCode != "denied" {
		t.Fatalf("test untrusted = %+v, %v", denied, err)
	}
	if _, err := os.Stat(filepath.Join(root, "marker-p")); !os.IsNotExist(err) {
		t.Fatalf("denied test launched marker: %v", err)
	}

	// A valid finding is reported without an error code.
	finding, err := RunHooks(ctx, acpwire.HooksRequest{Action: "test", ID: "global:feedback", EventJSON: sample})
	if err != nil || finding.ErrorCode != "" || finding.Result == nil || !strings.Contains(finding.Result.Feedback, "check this") {
		t.Fatalf("finding test = %+v, %v", finding, err)
	}
	// A failing command is an execution error with its exit code.
	failed, err := RunHooks(ctx, acpwire.HooksRequest{Action: "test", ID: "global:failing", EventJSON: sample})
	if err != nil || failed.ErrorCode != "execution" || failed.Result == nil || failed.Result.ExitCode == nil || *failed.Result.ExitCode != 3 {
		t.Fatalf("failing test = %+v, %v", failed, err)
	}
	// Headless writes are refused.
	write, err := RunHooks(ctx, acpwire.HooksRequest{Action: "save", Scope: "project"})
	if err != nil || write.ErrorCode != "denied" {
		t.Fatalf("headless save = %+v, %v", write, err)
	}
}

func TestHooksActivityRetry(t *testing.T) {
	root, home, dataDir := hookMgmtSetup(t)
	rt := hookMgmtRuntime(t, root, home, dataDir, true)
	state := rt.State
	state.AddMessage(session.RoleUser, "fix it", session.ContentTypePlain)
	turnID, userMsgID, ok := state.LatestHookTurnAnchor()
	if !ok {
		t.Fatal("no anchor")
	}
	secret := "sk-abcdef1234567890ABCDEF"
	activity := json.RawMessage(`[` +
		`{"turnId":"` + turnID + `","id":"gate","source":"project","event":"turn_end","time":"2026-01-02T03:04:05Z","category":"error","reason":"failed with key ` + secret + `","intervention":true,"step":1,"durationMs":7,"used":0,"limit":1},` +
		`{"turnId":"` + turnID + `","id":"slow","source":"project","event":"pre_tool_use","time":"2026-01-02T03:04:06Z","category":"timeout","reason":"timed out","intervention":false,"step":2,"durationMs":5000,"used":0,"limit":1}` +
		`]`)
	evidence := json.RawMessage(`{"version":1,"summary":"passed","freshness":"fresh","changesKnown":true,"checks":[{"outcome":"passed","step":3,"superseded":false}]}`)
	blocked := json.RawMessage(`{"turnId":"` + turnID + `","cause":"checks failed","draft":"DRAFT","freshness":"fresh","changesKnown":true,"canRetry":true,"failed":[{"source":"project","id":"gate"}]}`)
	public, _ := json.Marshal(struct {
		Version  int             `json:"version"`
		Phase    string          `json:"phase"`
		Evidence json.RawMessage `json:"evidence"`
		Activity json.RawMessage `json:"activity"`
		Blocked  json.RawMessage `json:"blocked"`
	}{1, "blocked", evidence, activity, blocked})
	if _, err := state.StoreHookTurn(dbHookTurn(turnID, userMsgID, 0, public), session.HookTurnView{Evidence: evidence, Activity: activity, Blocked: blocked}); err != nil {
		t.Fatal(err)
	}

	// Activity aggregates and redacts retained records.
	act, err := rt.manageHooks(context.Background(), acpwire.HooksRequest{Action: "activity", TurnID: turnID})
	if err != nil || act.ErrorCode != "" {
		t.Fatalf("activity = %+v, %v", act, err)
	}
	if len(act.Activity) != 2 || act.Totals == nil {
		t.Fatalf("activity reply = %+v", act)
	}
	if act.Totals.Count != 2 || act.Totals.Failures != 1 || act.Totals.Timeouts != 1 || act.Totals.SubsequentlyVerified != 1 {
		t.Fatalf("totals = %+v", act.Totals)
	}
	for _, a := range act.Activity {
		if strings.Contains(a.Reason, secret) {
			t.Fatalf("activity leaked secret: %q", a.Reason)
		}
	}
	if act.BlockedCompletion == nil || act.BlockedCompletion.Draft != "DRAFT" {
		t.Fatalf("blocked completion lost: %+v", act.BlockedCompletion)
	}

	// Foreign retry is refused while the gate is open.
	orig := hooksExecutionOpen
	hooksExecutionOpen = func() bool { return true }
	t.Cleanup(func() { hooksExecutionOpen = orig })
	foreign, err := rt.manageHooks(context.Background(), acpwire.HooksRequest{Action: "retry", TurnID: "turn-999"})
	if err != nil || foreign.ErrorCode != "invalid" {
		t.Fatalf("foreign retry = %+v, %v", foreign, err)
	}
	// Concurrent / not-retryable turn is busy.
	revised, _ := json.Marshal(struct {
		Version  int             `json:"version"`
		Phase    string          `json:"phase"`
		Evidence json.RawMessage `json:"evidence"`
		Activity json.RawMessage `json:"activity"`
		Blocked  json.RawMessage `json:"blocked"`
	}{1, "retrying", evidence, activity, json.RawMessage(`{"turnId":"` + turnID + `","draft":"DRAFT","canRetry":false}`)})
	if _, err := state.StoreHookTurn(dbHookTurn(turnID, userMsgID, 1, revised), session.HookTurnView{
		Evidence: evidence, Activity: activity, Blocked: json.RawMessage(`{"turnId":"` + turnID + `","draft":"DRAFT","canRetry":false}`),
	}); err != nil {
		t.Fatal(err)
	}
	busy, err := rt.manageHooks(context.Background(), acpwire.HooksRequest{Action: "retry", TurnID: turnID})
	if err != nil || busy.ErrorCode != "busy" {
		t.Fatalf("concurrent retry = %+v, %v", busy, err)
	}
	// While the release gate is closed, retry is unavailable.
	hooksExecutionOpen = func() bool { return false }
	if closed, err := rt.manageHooks(context.Background(), acpwire.HooksRequest{Action: "retry", TurnID: turnID}); err != nil || closed.ErrorCode != "unavailable" {
		t.Fatalf("closed retry = %+v, %v", closed, err)
	}
	hooksExecutionOpen = orig
}

func TestHooksValidateSettingsAndOrder(t *testing.T) {
	root, home, dataDir := hookMgmtSetup(t)
	rt := hookMgmtRuntime(t, root, home, dataDir, true)
	ctx := context.Background()

	// Settings-only validation must not pass silently when a field is invalid.
	badVis, err := rt.manageHooks(ctx, acpwire.HooksRequest{Action: "validate", Visibility: "bogus"})
	if err != nil || badVis.ErrorCode != "invalid" {
		t.Fatalf("validate visibility = %+v, %v", badVis, err)
	}
	seven := 7
	badMax, err := rt.manageHooks(ctx, acpwire.HooksRequest{Action: "validate", MaxContinuations: &seven})
	if err != nil || badMax.ErrorCode != "invalid" {
		t.Fatalf("validate max_continuations = %+v, %v", badMax, err)
	}
	// A project-scoped settings candidate is user-global only even without a
	// definition.
	projVis, err := rt.manageHooks(ctx, acpwire.HooksRequest{Action: "validate", Scope: "project", Visibility: "detailed"})
	if err != nil || projVis.ErrorCode != "invalid" {
		t.Fatalf("validate project visibility = %+v, %v", projVis, err)
	}
	// A project save carrying the master switch and a definition rejects the
	// switch instead of silently dropping it.
	on := true
	sw, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "save", Scope: "project", Revision: "any", Enabled: &on,
		Definition: &acpwire.HookDefinition{ID: "fmt", Event: "post_tool_use", Command: "echo fmt"},
	})
	if err != nil || sw.ErrorCode != "invalid" {
		t.Fatalf("project save with master switch = %+v, %v", sw, err)
	}
	// A definition with no scope defaults to the project layer, so user-global
	// settings on the same validate request must be rejected too.
	defVis, err := rt.manageHooks(ctx, acpwire.HooksRequest{
		Action: "validate", Visibility: "detailed",
		Definition: &acpwire.HookDefinition{ID: "fmt", Event: "post_tool_use", Command: "echo fmt"},
	})
	if err != nil || defVis.ErrorCode != "invalid" {
		t.Fatalf("validate project-default definition with visibility = %+v, %v", defVis, err)
	}

	// An inactive uninspectable hook is never reported as approved.
	if got := approvalWord(hooksEntryForTest("project"), HookStatusInactive, trust.HookReview{}); got != "unapproved" {
		t.Fatalf("inactive approval word = %q, want unapproved", got)
	}
	// Turn ids sort numerically, so turn-10 follows turn-2.
	ids := []string{"turn-10", "turn-2", "turn-1", "turn-11"}
	sortTurnIDs(ids)
	want := []string{"turn-1", "turn-2", "turn-10", "turn-11"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("sortTurnIDs = %v, want %v", ids, want)
		}
	}
}

func TestHooksSelectionFreeDeclineIgnoresConfig(t *testing.T) {
	root, home, dataDir := hookMgmtSetup(t)
	// A project config that cannot be parsed must not turn a legacy
	// selection-free decline into a discovery error: no hook discovery runs.
	writeConfig(t, filepath.Join(root, ".marshal", "config.toml"), "[agent\nbroken toml")
	rt := hookMgmtRuntime(t, root, home, dataDir, false)

	res, err := rt.acceptProjectTrustWithHooks(context.Background(), "reviewed-rev", trust.DecisionDontTrust, nil)
	if err != nil {
		t.Fatalf("selection-free decline = %v", err)
	}
	if res.Changed {
		t.Fatalf("selection-free decline unexpectedly changed: %+v", res)
	}
	if res.Status.Trusted {
		t.Fatalf("decline reported trusted: %+v", res.Status)
	}
}

func hooksEntryForTest(source string) hooks.Entry {
	return hooks.Entry{Key: hooks.Key{Source: source, ID: "x"}}
}
