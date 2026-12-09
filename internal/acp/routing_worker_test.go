package acp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/app"
	"marshal/internal/trust"
)

// workerRoutingConfig mirrors a host the factory runs on: one implicit
// default profile ("single", not stored) over an active preset, two more
// presets the approved routes name, and a remote provider.
const workerRoutingConfig = `[privacy]
remote_providers_allowed = true

[providers.cloud]
type = "openai_compatible"
base_url = "https://cloud.invalid/v1"
api_key = "mock-key"

[models.presets."cloud/default-model"]
provider = "cloud"
model = "default-model"

[models.presets."cloud/default-model:pinned"]
provider = "cloud"
model = "default-model:pinned"

[models.presets."cloud/reviewer-model"]
provider = "cloud"
model = "reviewer-model"

[profile]
default = "single"
active_preset = "cloud/default-model"
`

// The routes the bridge sends for a factory worker: the approved route with
// the worker's role named.
const (
	implementerRoute = `{"profile":"single","overrides":{"implementer":"cloud/default-model:pinned"},"role":"implementer"}`
	reviewerRoute    = `{"profile":"single","overrides":{"reviewer":"cloud/reviewer-model"},"role":"reviewer"}`
	// legacyReviewerRoute is a reviewer route approved before the role was
	// named: both keys, because an operator believed a session's own turns
	// resolve the implementer role.
	legacyReviewerRoute = `{"profile":"single","overrides":{"reviewer":"cloud/reviewer-model","implementer":"cloud/reviewer-model"}}`
)

// turnClasses are the task classes a turn can fall in: a mode forces one, and
// a session whose mode was not projected classifies each goal itself.
var turnClasses = []string{"question", "edit", "command", "knowledge", ""}

// newWorkerRoutingManager starts real runtimes against a user config shaped
// like a factory host's. Closing the manager's runtimes between a test's
// phases is how it stands in for a restart of the child that held them.
func newWorkerRoutingManager(t *testing.T) (*SessionManager, string) {
	t.Helper()
	home := t.TempDir()
	cfgDir := filepath.Join(home, ".config", "marshal")
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.toml"), []byte(workerRoutingConfig), 0o644); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	return startWorkerRoutingManager(home), work
}

func startWorkerRoutingManager(home string) *SessionManager {
	m := NewSessionManager(SessionManagerConfig{
		StartRuntime: app.StartRuntime,
		Options: []app.Option{
			app.WithHomeDir(home),
			app.WithTrustResolver(trust.FixedResolver{Decision: trust.DecisionTrustPermanent}),
		},
		Notify: func(string, any) error { return nil },
	})
	m.SetTurnCanceller(func(context.Context, string) error { return nil })
	return m
}

// newWorkerSession is session/new as the bridge sends it for a factory worker:
// a mode, an auto flag and the approved route.
func newWorkerSession(t *testing.T, m *SessionManager, work, mode, routing string) string {
	t.Helper()
	params := `{"cwd":` + jsonString(work) + `,"mcpServers":[],"policy":{"mode":"` + mode + `","auto":false},"routing":` + routing + `}`
	v, err := m.Create(context.Background(), json.RawMessage(params))
	if err != nil {
		t.Fatal(err)
	}
	id := v.(SessionResponse).SessionID
	t.Cleanup(func() { _ = m.Close(context.Background(), id) })
	return id
}
