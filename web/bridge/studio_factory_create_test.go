package bridge

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// studioFactoryCreateBody is the one create request both sides test: the file
// app/test/model/handoff_wire_test.dart encodes from the Studio's own draft,
// read back here as the bytes the Studio posts. The project root is a
// placeholder because it belongs to whichever machine runs the test; every
// other byte is the wire, untouched.
func studioFactoryCreateBody(t *testing.T, root string) json.RawMessage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "studio_factory_create.json"))
	if err != nil {
		t.Fatalf("read the Studio's create fixture: %v", err)
	}
	body := strings.ReplaceAll(string(raw), "{{root}}", root)
	if strings.Contains(body, "{{") {
		t.Fatalf("the Studio's create fixture still holds a placeholder: %s", body)
	}
	return json.RawMessage(body)
}

// studioFactoryFixture is the offline harness both tests share: the standard
// factory fixture, plus the repository and the model configuration the
// fixture body names.
//
// The root is the harness's own registered project, which it reports as "na"
// rather than "untrusted" (a project never opened in the TUI): preflight
// accepts it exactly as it accepts any registered root, and the test writes
// nothing into the developer's trust store.
//
// The model configuration is the shape factory-ready decision 3 is about: the
// host's default profile `single` is named rather than stored, and the active
// preset is the one it means. A Studio that sent a model where a profile is
// required, or a bridge that refused the implicit default, would fail here.
func studioFactoryFixture(t *testing.T) *factoryDefaultsFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	// The fixture body names repository alpha, beside the harness's own; it
	// shares the harness's PAT, so preflight finds a token credential for it.
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "alpha",
		URL:     "https://example.invalid/alpha.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "github",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	f.agent.results["config/get"] = map[string]any{
		"providers":      map[string]any{"test": map[string]any{"type": "openai_compatible", "hasKey": true}},
		"presets":        map[string]any{"test/model": map[string]any{"provider": "test", "model": "model"}},
		"profiles":       map[string]any{},
		"defaultProfile": "single",
		"activePreset":   "test/model",
	}
	return f
}

// TestStudioFactoryCreateIsAccepted posts the Studio's own request, byte for
// byte, and pins that the bridge stores it as a draft: the shape a sheet that
// states no checks with the acknowledgement, a profile by name and a native
// run produces is accepted rather than refused.
func TestStudioFactoryCreateIsAccepted(t *testing.T) {
	f := studioFactoryFixture(t)
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items", studioFactoryCreateBody(t, f.root), f.headers())
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	if body.Item.State != "draft" {
		t.Fatalf("state = %q, want draft", body.Item.State)
	}
	if body.Item.Draft.RequestID != "fixture-request" {
		t.Fatalf("requestId = %q, want the fixture's own", body.Item.Draft.RequestID)
	}
	if got := string(body.Item.Draft.Config.ImplementerRouting); got != `{"profile":"single"}` {
		t.Fatalf("implementer routing = %s, want the profile the fixture states", got)
	}
	if got := string(body.Item.Draft.Config.ReviewerRouting); got != `{"profile":"single"}` {
		t.Fatalf("reviewer routing = %s, want the profile the fixture states", got)
	}
}

// TestStudioFactoryCreateIsApprovable sends the approve command the Studio's
// store builds for the item the same request made, and pins that the item
// leaves draft. A draft that can never be approved is the failure this
// catches: the file is only the right request if the bridge can also act on
// it.
func TestStudioFactoryCreateIsApprovable(t *testing.T) {
	f := studioFactoryFixture(t)
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items", studioFactoryCreateBody(t, f.root), f.headers())
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: status %d, body %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &created)
	// The command FactoryStore.approve builds through BridgeClient: every
	// field the wire requires, the version on screen, and no routing keys —
	// a client states a route with a retry, not with an approval.
	approve := map[string]any{
		"requestId":                    "fixture-approve",
		"kind":                         "approve",
		"decisionId":                   "",
		"answer":                       "",
		"reason":                       "",
		"expectedVersion":              created.Item.Version,
		"additionalRounds":             0,
		"replacement":                  nil,
		"confirmPreviousWorkerStopped": false,
	}
	rec = doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+created.Item.ID+"/commands", approve, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: status %d, body %s", rec.Code, rec.Body.String())
	}
	var approved struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &approved)
	if approved.Item.State == "draft" || approved.Item.State != "queued" {
		t.Fatalf("state = %q after approval, want queued", approved.Item.State)
	}
	if len(approved.Item.Approvals) != 1 {
		t.Fatalf("approvals = %d, want the one approval that left draft", len(approved.Item.Approvals))
	}
	// The journal holds the same answer: an approval the response reported
	// but the store did not record would not survive a restart.
	stored, err := f.store.Get(created.Item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.State != "queued" || stored.Version <= created.Item.Version {
		t.Fatalf("stored item = %q version %s, want queued past %s", stored.State, strconv.FormatUint(stored.Version, 10), strconv.FormatUint(created.Item.Version, 10))
	}
}
