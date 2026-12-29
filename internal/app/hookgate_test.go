package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent/swarm"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/sandbox"
	"marshal/internal/tools/policy"
	"marshal/internal/trust"
)

func hookBoolPtr(v bool) *bool { return &v }

func hookTestProjectEntry(id, command string) config.HookDefinition {
	return config.HookDefinition{
		ID:         id,
		Name:       id,
		Event:      hooks.EventPreToolUse,
		Matcher:    "shell.run",
		Command:    command,
		DataAccess: "summary",
		OnError:    "warn",
	}
}

func hookTestCurrent(root string, layers []config.HookLayer, state *session.State) func([]hooks.Native) (hooks.Catalog, error) {
	return func(native []hooks.Native) (hooks.Catalog, error) {
		trusted := true
		if state != nil {
			trusted = state.Trusted()
		}
		return hooks.Resolve(layers, native, nil, trusted, root, root), nil
	}
}

func newHookTestGate(t *testing.T, root string, layers []config.HookLayer, trusted bool) (*HookGate, *session.State, *trust.Store) {
	t.Helper()
	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
	state.SetTrusted(trusted)
	store := trust.NewStore(filepath.Join(t.TempDir(), "data"))
	gate := &HookGate{
		Root:            trust.Canonicalize(root),
		RequiredBackend: "restricted",
		Store:           store,
		State:           state,
		Current:         hookTestCurrent(trust.Canonicalize(root), layers, state),
	}
	return gate, state, store
}

func hookTestApprove(t *testing.T, gate *HookGate, key hooks.Key, approved, permanent bool) hooks.Entry {
	t.Helper()
	items, err := gate.Review()
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	var selected *HookReviewItem
	for i := range items {
		if items[i].Entry.Key == key {
			item := items[i]
			item.Proposed.Approved = approved
			selected = &item
			break
		}
	}
	if selected == nil {
		t.Fatalf("Review did not list %s:%s", key.Source, key.ID)
	}
	if err := gate.Decide([]HookReviewItem{*selected}, permanent); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	eng, err := gate.Engine(nil, nil)
	if err != nil {
		t.Fatalf("Engine: %v", err)
	}
	for _, entry := range eng.Catalog.Entries {
		if entry.Key == key {
			return entry
		}
	}
	t.Fatalf("Engine catalog lacks %s:%s", key.Source, key.ID)
	return hooks.Entry{}
}

func hookTestStatus(t *testing.T, gate *HookGate, key hooks.Key) string {
	t.Helper()
	items, err := gate.Review()
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	for _, item := range items {
		if item.Entry.Key == key {
			return item.Status
		}
	}
	t.Fatalf("Review does not list %s:%s", key.Source, key.ID)
	return ""
}

func TestHookReview(t *testing.T) {
	root := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) string {
		p := filepath.Join(hooksDir, name)
		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	script := write("check.sh", "printf original\n")
	write("a.sh", "printf a\n")
	write("b.sh", "printf b\n")
	link := filepath.Join(hooksDir, "link.sh")
	if err := os.Symlink(filepath.Join(hooksDir, "a.sh"), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	projectLayer := config.HookLayer{
		Source: "project",
		Entries: []config.HookDefinition{
			hookTestProjectEntry("ok", "echo ok"),
			hookTestProjectEntry("declined", "echo declined"),
			hookTestProjectEntry("script", "sh .marshal/hooks/check.sh"),
			hookTestProjectEntry("retarget", "sh .marshal/hooks/link.sh"),
			hookTestProjectEntry("command", "echo first"),
			hookTestProjectEntry("interp-c", `sh -c "go test ./..."`),
			hookTestProjectEntry("interp-m", "python3 -m pytest ./internal"),
			hookTestProjectEntry("interp-bash", `bash -c "echo /tmp/x"`),
		},
	}
	globalLayer := config.HookLayer{
		Source: "global",
		Entries: []config.HookDefinition{
			hookTestProjectEntry("globalref", "sh "+script),
			hookTestProjectEntry("plain", "echo global-plain"),
		},
	}
	gate, _, _ := newHookTestGate(t, root, []config.HookLayer{globalLayer, projectLayer}, true)

	items, err := gate.Review()
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	byKey := map[hooks.Key]HookReviewItem{}
	for _, item := range items {
		byKey[item.Entry.Key] = item
	}
	// A global command that runs no project script needs no hook consent.
	if _, ok := byKey[hooks.Key{Source: "global", ID: "plain"}]; ok {
		t.Fatal("plain global command was listed for hook consent")
	}
	for _, key := range []hooks.Key{
		{Source: "project", ID: "ok"},
		{Source: "project", ID: "declined"},
		{Source: "project", ID: "script"},
		{Source: "project", ID: "retarget"},
		{Source: "project", ID: "command"},
		{Source: "project", ID: "interp-c"},
		{Source: "project", ID: "interp-m"},
		{Source: "project", ID: "interp-bash"},
		{Source: "global", ID: "globalref"},
	} {
		item, ok := byKey[key]
		if !ok {
			t.Fatalf("Review missing %s:%s", key.Source, key.ID)
		}
		if item.Status != HookStatusPending {
			t.Fatalf("%s:%s status = %q, want pending", key.Source, key.ID, item.Status)
		}
		if item.Proposed.Fingerprint == "" {
			t.Fatalf("%s:%s has empty fingerprint", key.Source, key.ID)
		}
	}
	// Scripts record path and digest, global project reference included.
	if got := byKey[hooks.Key{Source: "project", ID: "script"}]; got.Proposed.Script == "" || got.Proposed.Digest == "" {
		t.Fatalf("script review missing script/digest: %+v", got.Proposed)
	}
	if got := byKey[hooks.Key{Source: "global", ID: "globalref"}]; got.Proposed.Script == "" || got.Proposed.Digest == "" {
		t.Fatalf("global project-script reference was not detected: %+v", got.Proposed)
	}
	// An interpreter's inline program or module argument is not a project
	// script operand: no fabricated script path or missing digest.
	for _, id := range []string{"interp-c", "interp-m", "interp-bash"} {
		got := byKey[hooks.Key{Source: "project", ID: id}]
		if got.Proposed.Script != "" || got.Proposed.Digest != "" {
			t.Fatalf("%s: inline interpreter argument was treated as a script: script=%q digest=%q",
				id, got.Proposed.Script, got.Proposed.Digest)
		}
	}

	// Approve all but "declined", decline that one.
	approved := map[hooks.Key]bool{
		{Source: "project", ID: "ok"}:          true,
		{Source: "project", ID: "declined"}:    false,
		{Source: "project", ID: "script"}:      true,
		{Source: "project", ID: "retarget"}:    true,
		{Source: "project", ID: "command"}:     true,
		{Source: "project", ID: "interp-c"}:    true,
		{Source: "project", ID: "interp-m"}:    true,
		{Source: "project", ID: "interp-bash"}: true,
		{Source: "global", ID: "globalref"}:    true,
	}
	var batch []HookReviewItem
	for i := range items {
		item := items[i]
		item.Proposed.Approved = approved[item.Entry.Key]
		batch = append(batch, item)
	}
	if err := gate.Decide(batch, false); err != nil {
		t.Fatalf("Decide batch: %v", err)
	}
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "ok"}); got != HookStatusApproved {
		t.Fatalf("ok status = %q, want approved", got)
	}
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "declined"}); got != HookStatusDeclined {
		t.Fatalf("declined status = %q, want declined", got)
	}
	// Declined entries are inactive in the engine.
	eng, err := gate.Engine(nil, nil)
	if err != nil {
		t.Fatalf("Engine: %v", err)
	}
	for _, entry := range eng.Catalog.Entries {
		if entry.Key == (hooks.Key{Source: "project", ID: "declined"}) && entry.Active {
			t.Fatal("declined hook is active")
		}
	}

	// A display-only change keeps the approval.
	projectLayer.Entries[0].Name = "Renamed"
	projectLayer.Entries[0].Description = "Display change only"
	gate.Current = hookTestCurrent(trust.Canonicalize(root), []config.HookLayer{globalLayer, projectLayer}, gate.State)
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "ok"}); got != HookStatusApproved {
		t.Fatalf("display change status = %q, want approved", got)
	}

	// Changing script bytes requires fresh review.
	if err := os.WriteFile(script, []byte("printf changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "script"}); got != HookStatusChanged {
		t.Fatalf("changed script status = %q, want changed", got)
	}

	// Retargeting the symlink requires fresh review.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(hooksDir, "b.sh"), link); err != nil {
		t.Fatal(err)
	}
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "retarget"}); got != HookStatusChanged {
		t.Fatalf("retargeted script status = %q, want changed", got)
	}

	// Changing the command requires fresh review.
	projectLayer.Entries[4].Command = "echo second"
	gate.Current = hookTestCurrent(trust.Canonicalize(root), []config.HookLayer{globalLayer, projectLayer}, gate.State)
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "command"}); got != HookStatusChanged {
		t.Fatalf("changed command status = %q, want changed", got)
	}

	// Decide rechecks fresh fingerprints: a stale item is refused whole-batch.
	items, err = gate.Review()
	if err != nil {
		t.Fatal(err)
	}
	var stale HookReviewItem
	for _, item := range items {
		if item.Entry.Key == (hooks.Key{Source: "project", ID: "command"}) {
			stale = item
			stale.Proposed.Approved = true
			break
		}
	}
	projectLayer.Entries[4].Command = "echo third"
	gate.Current = hookTestCurrent(trust.Canonicalize(root), []config.HookLayer{globalLayer, projectLayer}, gate.State)
	if err := gate.Decide([]HookReviewItem{stale}, false); err == nil {
		t.Fatal("Decide accepted a stale review item")
	}
}

func TestHookGateEngine(t *testing.T) {
	root := t.TempDir()
	projectLayer := config.HookLayer{
		Source: "project",
		Entries: []config.HookDefinition{
			hookTestProjectEntry("approved", "echo approved"),
			hookTestProjectEntry("pending", "echo pending"),
		},
	}
	gate, _, _ := newHookTestGate(t, root, []config.HookLayer{projectLayer}, true)
	hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "approved"}, true, false)

	called := false
	native := hooks.Native{
		Metadata: hooks.Metadata{
			ID:                "verification-reminder",
			Name:              "Verification reminder",
			Event:             hooks.EventTurnEnd,
			Default:           true,
			OnError:           "warn",
			InterventionLimit: 1,
		},
		Handle: func(context.Context, hooks.Input) (hooks.Output, error) {
			called = true
			return hooks.Output{}, nil
		},
	}
	eng, err := gate.Engine([]hooks.Native{native}, nil)
	if err != nil {
		t.Fatalf("Engine: %v", err)
	}
	if len(eng.Native) != 1 || eng.Native[0].ID != "verification-reminder" {
		t.Fatalf("native registration was not preserved: %+v", eng.Native)
	}
	var sawNative, sawApproved, sawPending bool
	for _, entry := range eng.Catalog.Entries {
		switch {
		case entry.Source == "builtin" && entry.ID == "verification-reminder":
			sawNative = true
			if !entry.Active {
				t.Fatal("native hook was not active")
			}
		case entry.Source == "project" && entry.ID == "approved":
			sawApproved = true
			if !entry.Active {
				t.Fatal("approved project hook is inactive")
			}
		case entry.Source == "project" && entry.ID == "pending":
			sawPending = true
			if entry.Active {
				t.Fatal("unapproved project hook is active")
			}
		}
	}
	if !sawNative || !sawApproved || !sawPending {
		t.Fatalf("catalog entries missing: native=%v approved=%v pending=%v", sawNative, sawApproved, sawPending)
	}
	// A pending project command never dispatches.
	report := eng.Evaluate(context.Background(), hooks.Input{Event: hooks.EventPreToolUse, ToolName: "shell.run", Args: json.RawMessage(`{}`)}, hooks.State{})
	_ = report
	if called {
		t.Fatal("native hook ran during catalog evaluation")
	}
}

func hookTestAdmissionFixture(t *testing.T, denyPatterns []string, scriptBody string) (*HookGate, *session.State, string, string) {
	t.Helper()
	root := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(hooksDir, "check.sh")
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	layer := config.HookLayer{
		Source:  "project",
		Entries: []config.HookDefinition{hookTestProjectEntry("run", "sh .marshal/hooks/check.sh")},
	}
	gate, state, _ := newHookTestGate(t, root, []config.HookLayer{layer}, true)
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = denyPatterns
	pe := policy.NewEngine(&cfg, nil)
	gate.Authorizer = policy.NewAuthorizer(pe, state.InteractionAuthority())
	backend, err := sandbox.New(sandbox.Config{Backend: "restricted"}, nil)
	if err != nil {
		t.Fatalf("sandbox.New: %v", err)
	}
	gate.Backend = backend
	return gate, state, root, script
}

func TestHookAdmission(t *testing.T) {
	ctx := context.Background()

	// Approved execution succeeds, and secrets never reach the hook env.
	gate, _, _, _ := hookTestAdmissionFixture(t, nil, "printf hook-ok\n")
	entry := hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, true)
	ex, err := gate.Run(ctx, entry, []byte(`{"version":1}`))
	if err != nil {
		t.Fatalf("Run approved: %v", err)
	}
	if string(ex.Stdout) != "hook-ok" {
		t.Fatalf("stdout = %q, want hook-ok", string(ex.Stdout))
	}

	// Secret environment is scrubbed.
	gate, _, root, script := hookTestAdmissionFixture(t, nil, "printf '%s' \"${OPENAI_API_KEY:-missing}\"\n")
	t.Setenv("OPENAI_API_KEY", "sk-live-secret")
	entry = hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, false)
	ex, err = gate.Run(ctx, entry, []byte(`{}`))
	if err != nil {
		t.Fatalf("Run secret scrub: %v", err)
	}
	if strings.Contains(string(ex.Stdout), "sk-live-secret") {
		t.Fatalf("secret leaked into hook stdout: %q", string(ex.Stdout))
	}
	if string(ex.Stdout) != "missing" {
		t.Fatalf("stdout = %q, want missing", string(ex.Stdout))
	}

	// Revoking trust suspends project hook execution.
	gate, state, _, _ := hookTestAdmissionFixture(t, nil, "printf hook-ok\n")
	entry = hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, true)
	state.SetTrusted(false)
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); !errors.Is(err, hooks.ErrInactive) {
		t.Fatalf("Run after revoked trust = %v, want ErrInactive", err)
	}
	// A revoked project is also inactive in the engine.
	eng, err := gate.Engine(nil, nil)
	if err != nil {
		t.Fatalf("Engine: %v", err)
	}
	for _, e := range eng.Catalog.Entries {
		if e.Source == "project" && e.ID == "run" && e.Active {
			t.Fatal("revoked project hook is active")
		}
	}

	// A mandatory policy denial blocks approved execution and starts nothing.
	marker := filepath.Join(t.TempDir(), "marker")
	gate, _, _, _ = hookTestAdmissionFixture(t, []string{"*check.sh*"}, "touch "+marker+"\n")
	entry = hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, false)
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); err == nil {
		t.Fatal("Run succeeded despite mandatory denial")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("denied hook started (marker err=%v)", err)
	}

	// A previously approved script that disappears stays unavailable and
	// applies its failure policy at completion.
	gate, _, _, script = hookTestAdmissionFixture(t, nil, "printf hook-ok\n")
	gate.Current = func(native []hooks.Native) (hooks.Catalog, error) {
		layer := config.HookLayer{
			Source:  "project",
			Entries: []config.HookDefinition{hookTestProjectEntry("run", "sh .marshal/hooks/check.sh")},
		}
		for i := range layer.Entries {
			layer.Entries[i].OnError = "block"
		}
		return hooks.Resolve([]config.HookLayer{layer}, native, nil, true, gate.Root, gate.Root), nil
	}
	entry = hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, true)
	if err := os.Remove(script); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); err == nil || errors.Is(err, hooks.ErrInactive) {
		t.Fatalf("Run missing script = %v, want execution error (not ErrInactive)", err)
	}
	eng, err = gate.Engine(nil, nil)
	if err != nil {
		t.Fatalf("Engine after missing script: %v", err)
	}
	var missingEntry hooks.Entry
	found := false
	for _, e := range eng.Catalog.Entries {
		if e.Source == "project" && e.ID == "run" {
			missingEntry = e
			found = true
		}
	}
	if !found {
		t.Fatal("missing-script entry disappeared from catalog")
	}
	if !missingEntry.Active {
		t.Fatal("previously approved missing script should stay dispatchable to apply its policy")
	}
	report := eng.Evaluate(ctx, hooks.Input{Event: hooks.EventPreToolUse, ToolName: "shell.run", Args: json.RawMessage(`{}`)}, hooks.State{})
	if !report.Blocked {
		t.Fatalf("missing approved script with on_error=block did not block: %+v", report)
	}

	// An unavailable backend refuses execution and starts nothing.
	marker2 := filepath.Join(t.TempDir(), "marker2")
	gate, _, _, _ = hookTestAdmissionFixture(t, nil, "touch "+marker2+"\n")
	entry = hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, false)
	gate.RequiredBackend = "container"
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); err == nil {
		t.Fatal("Run succeeded without the required backend")
	}
	if _, err := os.Stat(marker2); !os.IsNotExist(err) {
		t.Fatalf("hook ran despite unavailable backend (marker err=%v)", err)
	}
	_ = root
}

func hookTestBackendAndPolicy(t *testing.T, gate *HookGate, state *session.State) {
	t.Helper()
	cfg := config.Default()
	pe := policy.NewEngine(&cfg, nil)
	gate.Authorizer = policy.NewAuthorizer(pe, state.InteractionAuthority())
	backend, err := sandbox.New(sandbox.Config{Backend: "restricted"}, nil)
	if err != nil {
		t.Fatalf("sandbox.New: %v", err)
	}
	gate.Backend = backend
}

func TestHookInlineCommandRuns(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	layer := config.HookLayer{
		Source:  "project",
		Entries: []config.HookDefinition{hookTestProjectEntry("inline", `sh -c "printf inline-ok"`)},
	}
	gate, state, _ := newHookTestGate(t, root, []config.HookLayer{layer}, true)
	hookTestBackendAndPolicy(t, gate, state)
	items, err := gate.Review()
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	for _, item := range items {
		if item.Entry.ID == "inline" && (item.Proposed.Script != "" || item.Proposed.Digest != "") {
			t.Fatalf("inline program misread as script: %q / %q", item.Proposed.Script, item.Proposed.Digest)
		}
	}
	entry := hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "inline"}, true, false)
	ex, err := gate.Run(ctx, entry, []byte(`{}`))
	if err != nil {
		t.Fatalf("Run inline -c hook: %v", err)
	}
	if string(ex.Stdout) != "inline-ok" {
		t.Fatalf("stdout = %q, want inline-ok", string(ex.Stdout))
	}
}

func TestHookRunRejectsStaleTrustRevision(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "check.sh"), []byte("printf hook-ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	configText := "[[hooks.entries]]\nid = \"run\"\nevent = \"pre_tool_use\"\nmatcher = \"shell.run\"\ncommand = \"sh .marshal/hooks/check.sh\"\n"
	cfgPath := filepath.Join(root, ".marshal", "config.toml")
	if err := os.WriteFile(cfgPath, []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}
	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
	state.SetTrusted(true)
	store := trust.NewStore(filepath.Join(t.TempDir(), "data"))
	st, err := trust.StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if _, err := trust.Accept(store, root, st.Fingerprint); err != nil {
		t.Fatalf("Accept trust: %v", err)
	}
	layer := config.HookLayer{
		Source:  "project",
		Entries: []config.HookDefinition{hookTestProjectEntry("run", "sh .marshal/hooks/check.sh")},
	}
	gate := &HookGate{
		Root:            trust.Canonicalize(root),
		RequiredBackend: "restricted",
		Store:           store,
		State:           state,
		Current:         hookTestCurrent(trust.Canonicalize(root), []config.HookLayer{layer}, state),
	}
	hookTestBackendAndPolicy(t, gate, state)
	entry := hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, true)
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); err != nil {
		t.Fatalf("Run approved: %v", err)
	}
	// An unrelated project-config edit changes the trust revision while the
	// hook definition itself is unchanged.
	if err := os.WriteFile(cfgPath, []byte(configText+"\n# unrelated edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); !errors.Is(err, hooks.ErrInactive) {
		t.Fatalf("Run after stale trust revision = %v, want ErrInactive", err)
	}
}

func TestHookUnresolvableScriptStaysDispatchable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(hooksDir, "real.sh")
	if err := os.WriteFile(target, []byte("printf hook-ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(hooksDir, "check.sh")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	def := hookTestProjectEntry("run", "sh .marshal/hooks/check.sh")
	def.OnError = "block"
	layer := config.HookLayer{Source: "project", Entries: []config.HookDefinition{def}}
	gate, state, _ := newHookTestGate(t, root, []config.HookLayer{layer}, true)
	hookTestBackendAndPolicy(t, gate, state)
	entry := hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, true)
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); err != nil {
		t.Fatalf("Run before retarget: %v", err)
	}

	// Retarget the approved script symlink outside the project.
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.sh")
	if err := os.WriteFile(outside, []byte("printf outside\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if got := hookTestStatus(t, gate, hooks.Key{Source: "project", ID: "run"}); got != HookStatusUnavailable {
		t.Fatalf("status after retarget = %q, want unavailable", got)
	}
	eng, err := gate.Engine(nil, nil)
	if err != nil {
		t.Fatalf("Engine: %v", err)
	}
	var active bool
	for _, e := range eng.Catalog.Entries {
		if e.Source == "project" && e.ID == "run" {
			active = e.Active
		}
	}
	if !active {
		t.Fatal("previously approved unresolvable script is not dispatchable")
	}
	report := eng.Evaluate(ctx, hooks.Input{Event: hooks.EventPreToolUse, ToolName: "shell.run", Args: json.RawMessage(`{}`)}, hooks.State{})
	if !report.Blocked {
		t.Fatalf("unresolvable approved script with on_error=block did not block: %+v", report)
	}
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); err == nil || errors.Is(err, hooks.ErrInactive) {
		t.Fatalf("Run unresolvable script = %v, want execution error (not ErrInactive)", err)
	}
}

func TestHookAdmissionWorktreeRun(t *testing.T) {
	ctx := context.Background()
	gate, state, root, _ := hookTestAdmissionFixture(t, nil, "printf hook-worktree\n")
	worktree := filepath.Join(root, ".marshal", "worktrees", "feature")
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(worktree, ".marshal", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".marshal", "hooks", "check.sh"), []byte("printf hook-worktree\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	state.SetWorkspace(session.Workspace{ProjectRoot: root, ActiveRoot: worktree, Branch: "feature"})
	entry := hookTestApprove(t, gate, hooks.Key{Source: "project", ID: "run"}, true, true)
	ex, err := gate.Run(ctx, entry, []byte(`{}`))
	if err != nil {
		t.Fatalf("Run in worktree: %v", err)
	}
	if string(ex.Stdout) != "hook-worktree" {
		t.Fatalf("stdout = %q, want hook-worktree", string(ex.Stdout))
	}
}

func TestHookWiring(t *testing.T) {
	ctx := context.Background()
	cfg := nativeToolAgentConfig("test-provider")
	root := t.TempDir()
	home := t.TempDir()
	dataDir := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "launched")
	if err := os.WriteFile(filepath.Join(hooksDir, "hook.sh"), []byte("touch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig := func(id, scriptName string) {
		t.Helper()
		content := "[[hooks.entries]]\nid = \"" + id + "\"\nevent = \"pre_tool_use\"\nmatcher = \"shell.run\"\ncommand = \"sh .marshal/hooks/" + scriptName + "\"\n"
		if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig("wired", "hook.sh")

	state := session.New(cfg, root, time.Unix(100, 0), session.Persistence{})
	state.SetTrusted(true)
	gate := &HookGate{}
	writeLock := &swarm.WriteLock{}
	runner, reg, swarmRunner, _, _, _, _, _, subagentFactory, _, _, _, err := buildAgentRunnerWithLock(
		ctx, cfg, state, nil, 0, nil, dataDir, nil, nil, nil, nil, nil, nil, home, writeLock, nil, nil, nil, nil, gate,
	)
	if err != nil {
		t.Fatalf("buildAgentRunnerWithLock: %v", err)
	}
	if gate.Root != trust.Canonicalize(root) || gate.RequiredBackend != "restricted" ||
		gate.Store == nil || gate.State != state || gate.Backend == nil || gate.Authorizer == nil || gate.Current == nil {
		t.Fatalf("gate not populated beside rootAuthorizer: %+v", gate)
	}

	items, err := gate.Review()
	if err != nil {
		t.Fatalf("Review: %v", err)
	}
	found := false
	for _, item := range items {
		if item.Entry.ID == "wired" {
			found = true
			if item.Status != HookStatusPending {
				t.Fatalf("wired status = %q, want pending", item.Status)
			}
		}
	}
	if !found {
		t.Fatal("gate did not see the project hook from the live config")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("build launched a hook (marker err=%v)", err)
	}

	// Child agents in the same lineage share session grants, but a child's
	// own trust toggle never closes the parent's grants.
	child, _, err := subagentFactory(subagentRequestForSharing(state))
	if err != nil {
		t.Fatalf("subagentFactory: %v", err)
	}
	if err := gate.Decide(func() []HookReviewItem {
		for i := range items {
			if items[i].Entry.ID == "wired" {
				item := items[i]
				item.Proposed.Approved = true
				return []HookReviewItem{item}
			}
		}
		return nil
	}(), false); err != nil {
		t.Fatalf("Decide session: %v", err)
	}
	key := trust.HookKey{Root: trust.Canonicalize(root), Source: "project", ID: "wired"}
	if childState := child.State; childState == nil {
		t.Fatal("subagent child has no state")
	} else if _, ok := childState.HookSession().Lookup(key); !ok {
		t.Fatal("child agent did not share the parent's session hook grant")
	}
	if _, ok := state.HookSession().Lookup(key); !ok {
		t.Fatal("parent lost its session grant")
	}

	// Reload builds and publishes a fresh gate with the new definitions.
	if err := os.WriteFile(filepath.Join(hooksDir, "hook2.sh"), []byte("touch "+marker+"2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig("wired2", "hook2.sh")
	rt := &Runtime{
		Config:       cfg,
		State:        state,
		Runner:       runner,
		ToolRegistry: reg,
		SwarmRunner:  swarmRunner,
		HookGate:     gate,
		workCtx:      ctx,
		HomeDir:      home,
		DataDir:      dataDir,
		WorkingDir:   root,
		WriteLock:    writeLock,
	}
	if err := reloadAgentRuntime(ctx, cfg, rt); err != nil {
		t.Fatalf("reloadAgentRuntime: %v", err)
	}
	if rt.HookGate == nil || rt.HookGate == gate {
		t.Fatal("reload did not publish a fresh hook gate")
	}
	items, err = rt.HookGate.Review()
	if err != nil {
		t.Fatalf("Review after reload: %v", err)
	}
	found = false
	for _, item := range items {
		if item.Entry.ID == "wired2" {
			found = true
		}
	}
	if !found {
		t.Fatal("reloaded gate did not see the new hook definition")
	}
	if _, err := os.Stat(marker + "2"); !os.IsNotExist(err) {
		t.Fatalf("reload launched a hook (marker err=%v)", err)
	}
}

func TestHookInterpreterOptionScripts(t *testing.T) {
	root := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x.sh", "check.py", "check.ts", "check.js", "script.pl", "reg.js"} {
		if err := os.WriteFile(filepath.Join(hooksDir, name), []byte("true\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name    string
		command string
		script  string
		ref     bool
	}{
		{"bash -o", "bash -o pipefail .marshal/hooks/x.sh", filepath.Join(hooksDir, "x.sh"), true},
		{"bash -eo", "bash -eo pipefail .marshal/hooks/x.sh", filepath.Join(hooksDir, "x.sh"), true},
		{"python -X", "python3 -X dev .marshal/hooks/check.py", filepath.Join(hooksDir, "check.py"), true},
		{"bash rcfile", "bash --rcfile /dev/null .marshal/hooks/x.sh", filepath.Join(hooksDir, "x.sh"), true},
		{"deno run", "deno run .marshal/hooks/check.ts", filepath.Join(hooksDir, "check.ts"), true},
		{"bun run", "bun run .marshal/hooks/check.js", filepath.Join(hooksDir, "check.js"), true},
		{"perl -I", "perl -I .marshal/hooks .marshal/hooks/script.pl", filepath.Join(hooksDir, "script.pl"), true},
		{"node -r", "node -r ./reg.js .marshal/hooks/check.js", filepath.Join(hooksDir, "check.js"), true},
		{"node require eq", "node --require=./reg.js .marshal/hooks/check.js", filepath.Join(hooksDir, "check.js"), true},
		{"inline go test", `sh -c "go test ./..."`, "", true},
		{"inline tmp", `bash -c "echo /tmp/x"`, "", false},
		{"inline project script", `sh -c ".marshal/hooks/x.sh"`, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, ref, err := findHookScript(trust.Canonicalize(root), root, tc.command)
			if err != nil {
				t.Fatalf("findHookScript(%q): %v", tc.command, err)
			}
			if script != tc.script {
				t.Fatalf("script = %q, want %q", script, tc.script)
			}
			if ref != tc.ref {
				t.Fatalf("projectRef = %v, want %v", ref, tc.ref)
			}
		})
	}
}

func TestHookInlineProgramRequiresProjectTrust(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	hooksDir := filepath.Join(root, ".marshal", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "gen.sh"), []byte("printf gen-ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	layer := config.HookLayer{
		Source: "global",
		Entries: []config.HookDefinition{
			hookTestProjectEntry("inline-project", `sh -c ".marshal/hooks/gen.sh"`),
		},
	}
	gate, state, _ := newHookTestGate(t, root, []config.HookLayer{layer}, false)
	eng, err := gate.Engine(nil, nil)
	if err != nil {
		t.Fatalf("Engine: %v", err)
	}
	var entry hooks.Entry
	found := false
	for _, e := range eng.Catalog.Entries {
		if e.Key == (hooks.Key{Source: "global", ID: "inline-project"}) {
			entry = e
			found = true
		}
	}
	if !found {
		t.Fatal("Engine catalog lacks global inline-project entry")
	}
	if _, err := gate.Run(ctx, entry, []byte(`{}`)); !errors.Is(err, hooks.ErrInactive) {
		t.Fatalf("Run untrusted project trust = %v, want ErrInactive", err)
	}
	// Once the project is trusted, the same global inline hook runs.
	state.SetTrusted(true)
	hookTestBackendAndPolicy(t, gate, state)
	ex, err := gate.Run(ctx, entry, []byte(`{}`))
	if err != nil {
		t.Fatalf("Run trusted: %v", err)
	}
	if string(ex.Stdout) != "gen-ok" {
		t.Fatalf("stdout = %q, want gen-ok", string(ex.Stdout))
	}
}
