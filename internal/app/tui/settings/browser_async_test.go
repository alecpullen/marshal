package settings

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpclient"
	"marshal/internal/app/config"
)

// saveOutcome drives a commit's command tree to the ChangedMsg it produces and
// returns the SaveDoneMsg that produced it. The write itself runs off the
// Update goroutine (AUD-10), so the panel applies its own result first and the
// ChangedMsg follows one hop later.
func saveOutcome(t *testing.T, b *BrowserPanel, cmd tea.Cmd) (ChangedMsg, SaveDoneMsg) {
	t.Helper()
	var changed []ChangedMsg
	var done SaveDoneMsg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, inner := range msg {
				walk(inner)
			}
		case SaveDoneMsg:
			done = msg
			walk(b.Update(msg))
		case ChangedMsg:
			changed = append(changed, msg)
		}
	}
	walk(cmd)
	if len(changed) != 1 {
		t.Fatalf("the commit produced %d ChangedMsgs, want one", len(changed))
	}
	return changed[0], done
}

// changedNow is saveOutcome's ChangedMsg alone.
func changedNow(t *testing.T, b *BrowserPanel, cmd tea.Cmd) ChangedMsg {
	t.Helper()
	changed, _ := saveOutcome(t, b, cmd)
	return changed
}

// runBounded returns f's command, failing if f has not returned in two seconds:
// that is what a commit that ran its write on the Update goroutine would cost.
func runBounded(t *testing.T, f func() tea.Cmd) tea.Cmd {
	t.Helper()
	done := make(chan tea.Cmd, 1)
	go func() { done <- f() }()
	select {
	case cmd := <-done:
		return cmd
	case <-time.After(2 * time.Second):
		t.Fatal("the settings commit blocked on the session: a write ran on the Update goroutine")
		return nil
	}
}

// blockingSaveSession parks SaveProjectConfig until the test releases it, or
// until the caller's context is cancelled.
type blockingSaveSession struct {
	acpclient.Session
	started chan struct{}
	release chan struct{}
	sawCtx  chan struct{}
}

func newBlockingSaveSession(sess acpclient.Session) *blockingSaveSession {
	return &blockingSaveSession{
		Session: sess,
		started: make(chan struct{}, 4),
		release: make(chan struct{}),
		sawCtx:  make(chan struct{}, 4),
	}
}

func (s *blockingSaveSession) SaveProjectConfig(ctx context.Context, cfg config.Config) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		s.sawCtx <- struct{}{}
		return ctx.Err()
	}
	return s.Session.SaveProjectConfig(ctx, cfg)
}

func TestSettingsSaveDoesNotBlockTheUpdateGoroutine(t *testing.T) {
	dir := t.TempDir()
	host, sess := testSeam(t, dir, "")
	block := newBlockingSaveSession(sess)
	b := NewBrowser(config.Default(), "shell.allow_network", WithHost(host), WithSession(block))

	cmd := runBounded(t, func() tea.Cmd {
		return b.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	})
	if cmd == nil {
		t.Fatal("a commit must return a command")
	}
	if !b.saving {
		t.Fatal("the panel does not report a write in flight")
	}
	if !strings.Contains(b.View(120, 30), "saving…") {
		t.Fatal("the panel does not show the saving indicator")
	}
	// The panel is still responsive: navigation is a local no-op, not a wait.
	if next := runBounded(t, func() tea.Cmd { return b.Update(tea.KeyPressMsg{Code: tea.KeyDown}) }); next != nil {
		if _, ok := next().(ChangedMsg); ok {
			t.Fatal("navigation during a save committed again")
		}
	}

	close(block.release)
	changed, _ := saveOutcome(t, b, cmd)
	if changed.SaveErr != nil {
		t.Fatalf("save failed: %v", changed.SaveErr)
	}
	if b.saving {
		t.Fatal("the saving state survived the result")
	}
}

func TestSettingsSaveResultIsAppliedExactlyOnce(t *testing.T) {
	dir := t.TempDir()
	host, sess := testSeam(t, dir, "")
	b := NewBrowser(config.Default(), "shell.allow_network", WithHost(host), WithSession(sess))

	cmd := b.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	changed, done := saveOutcome(t, b, cmd)
	if changed.SaveErr != nil {
		t.Fatalf("save failed: %v", changed.SaveErr)
	}
	if len(changed.Receipts) == 0 {
		t.Fatal("a successful save must emit a receipt")
	}
	// Replaying the result changes nothing: the panel has already applied it.
	if next := b.Update(done); next != nil {
		if msg := next(); msg != nil {
			if _, ok := msg.(ChangedMsg); ok {
				t.Fatal("replaying the save result committed a second time")
			}
		}
	}
}

func TestSettingsSaveFailureIsSurfacedOnce(t *testing.T) {
	blockingPath := t.TempDir() + "/not-a-directory"
	if err := os.WriteFile(blockingPath, nil, 0o644); err != nil {
		t.Fatalf("create blocking file: %v", err)
	}
	host, sess := testSeam(t, blockingPath, "")
	b := NewBrowser(config.Default(), "shell.allow_network", WithHost(host), WithSession(sess))

	cmd := b.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	changed := changedNow(t, b, cmd)
	if changed.SaveErr == nil {
		t.Fatal("save should fail")
	}
	if len(changed.Receipts) != 0 {
		t.Fatalf("a failed save must not emit receipts: %v", changed.Receipts)
	}
	if b.saving {
		t.Fatal("the saving state survived the failure")
	}
	if !b.savePending {
		t.Fatal("a failed save must leave savePending set for the retry")
	}
}

func TestSettingsSaveIsCancelledWithThePanelContext(t *testing.T) {
	dir := t.TempDir()
	host, sess := testSeam(t, dir, "")
	block := newBlockingSaveSession(sess)
	ctx, cancel := context.WithCancel(context.Background())
	b := NewBrowser(config.Default(), "shell.allow_network", WithHost(host), WithSession(block), WithContext(ctx))

	cmd := runBounded(t, func() tea.Cmd {
		return b.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	})
	cancel()
	changed := changedNow(t, b, cmd)
	if changed.SaveErr == nil {
		t.Fatal("a cancelled save must report its failure, not a success")
	}
	select {
	case <-block.sawCtx:
	default:
		t.Fatal("the write did not observe the panel's cancelled context")
	}
	if b.saving {
		t.Fatal("the saving state survived the cancellation")
	}
}

// TestBrowserGlobalSavePreservesPendingProjectDiff: a global-target commit
// persists exactly one path. Adopting the whole working config as the new
// baseline would silently swallow an unsaved project edit, so the next project
// commit would never write it.
func TestBrowserGlobalSavePreservesPendingProjectDiff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	userPath := config.UserConfigPath(home)
	dir := t.TempDir()
	host, sess := testSeam(t, dir, userPath)
	b := NewBrowser(config.Default(), "", WithUserConfigPath(userPath), WithHost(host), WithSession(sess))

	// An unsaved project edit: applied in memory, never committed.
	cfg := b.reg.Config()
	cfg.Tools.Shell.AllowNetwork = true
	b.reg.st.cfg = cfg
	if b.baseline.Tools.Shell.AllowNetwork {
		t.Fatal("the baseline already carries the edit this test makes")
	}

	drillBrowserToRow(t, b, "Theme")
	cmd := b.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if cmd == nil {
		t.Fatal("cycling an enum must produce a command")
	}
	changed, _ := saveOutcome(t, b, cmd)
	if changed.SaveErr != nil {
		t.Fatalf("save failed: %v", changed.SaveErr)
	}
	if !changed.GlobalTarget {
		t.Fatal("the Theme row is a global-target row")
	}

	if b.baseline.Tools.Shell.AllowNetwork {
		t.Fatal("the global save adopted the unsaved project edit into the baseline")
	}
	if len(configDiff(b.baseline, b.reg.Config())) == 0 {
		t.Fatal("the unsaved project edit is no longer visible in the diff")
	}
	if !b.savePending {
		t.Error("an unsaved project edit must keep savePending set")
	}
}

// TestBrowserGlobalProviderKeySaveFoldsBaseline: a `providers.<name>.<field>`
// row is a three-segment global-target path whose provider already exists in
// the table being descended into. The fold has to reach into that entry, or the
// saved value never leaves the diff: the panel keeps reporting the row as
// unsaved and rewrites the user config on every later commit gesture.
func TestBrowserGlobalProviderKeySaveFoldsBaseline(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	userPath := config.UserConfigPath(home)
	dir := t.TempDir()
	host, sess := testSeam(t, dir, userPath)

	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1", APIKey: "sk-old"},
	}
	b := NewBrowser(cfg, "", WithUserConfigPath(userPath), WithHost(host), WithSession(sess))

	// Drill Providers › ollama, then commit its API key row.
	for index, row := range b.list.Rows() {
		if row.ID == "section.providers" {
			b.list.SetCursor(index)
			break
		}
	}
	if row := b.list.CursorRow(); row == nil || row.ID != "section.providers" {
		t.Fatalf("cursor = %v, want the providers section", row)
	}
	b.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if b.stack == nil {
		t.Fatal("enter on the providers section should drill into it")
	}
	entry := b.activeList()
	for index, row := range entry.Rows() {
		if row.ID == "providers.ollama" {
			entry.SetCursor(index)
			break
		}
	}
	if row := entry.CursorRow(); row == nil || row.ID != "providers.ollama" {
		t.Fatalf("cursor = %v, want the ollama entry", row)
	}
	b.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	list := b.activeList()
	for index, row := range list.Rows() {
		if row.TomlPath == "providers.ollama.api_key" {
			list.SetCursor(index)
			break
		}
	}
	if row := list.CursorRow(); row == nil || row.TomlPath != "providers.ollama.api_key" {
		t.Fatalf("cursor = %v, want the API key row", list.CursorRow())
	}
	b.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // open the inline edit
	if !list.Editing() {
		t.Fatal("enter on a scalar row should open its inline edit")
	}
	for _, r := range "sk-new" {
		b.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	cmd := b.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("committing the API key row must emit a command")
	}
	changed := changedNow(t, b, cmd)
	if changed.SaveErr != nil {
		t.Fatalf("save failed: %v", changed.SaveErr)
	}
	if !changed.GlobalTarget {
		t.Fatal("the API key row is a global-target row")
	}

	if got := b.baseline.Providers["ollama"].APIKey; got != "sk-new" {
		t.Fatalf("baseline providers.ollama.api_key = %q, want the saved sk-new", got)
	}
	if lines := configDiff(b.baseline, b.reg.Config()); len(lines) != 0 {
		t.Fatalf("the saved provider key is still reported unsaved: %v", lines)
	}
	if b.savePending {
		t.Error("a folded provider key must clear savePending")
	}
}

// TestBrowserFailedSavePreservesBaselineForRetry: a failed write must leave the
// baseline at the last persisted state. Rolling it forward made the retry see
// an empty diff, so a provider deletion never reached the file.
func TestBrowserFailedSavePreservesBaselineForRetry(t *testing.T) {
	// The project write fails: its directory is a regular file.
	blocked := t.TempDir() + "/not-a-directory"
	if err := os.WriteFile(blocked, nil, 0o644); err != nil {
		t.Fatalf("create blocking file: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	userPath := config.UserConfigPath(home)
	host, sess := testSeam(t, blocked, userPath)
	b := NewBrowser(config.Default(), "", WithUserConfigPath(userPath), WithHost(host), WithSession(sess))

	// The provider exists in the persisted config and the working config
	// deletes it: the write that would remove it is the one that fails.
	gone := config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://example.invalid/v1"}
	b.baseline.Providers = map[string]config.ProviderConfig{"gone": gone}
	cfg := b.reg.Config()
	cfg.Providers = map[string]config.ProviderConfig{}
	b.reg.st.cfg = cfg

	cmd := b.flushChanges(nil, true)
	changed := changedNow(t, b, cmd)
	if changed.SaveErr == nil {
		t.Fatal("the project write should fail for this fixture")
	}
	if _, ok := b.baseline.Providers["gone"]; !ok {
		t.Fatal("a failed save rolled the baseline forward: the retry would keep the deleted provider")
	}
	if !b.savePending {
		t.Error("a failed save must leave savePending set for the retry")
	}
}
