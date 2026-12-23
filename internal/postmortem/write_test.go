package postmortem

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/tools/registry"
)

// setConfigDir points the user-global config dir (and therefore the
// postmortems tree) at a temp dir, then restores the environment.
func setConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", dir)
	// XDG_CONFIG_HOME would otherwise win over the home argument; UserDir
	// checks MARSHAL_CONFIG_DIR first, so clearing XDG keeps the override
	// unambiguous.
	t.Setenv("XDG_CONFIG_HOME", "")
	return dir
}

func TestWriteCreatesDirsAndFile(t *testing.T) {
	base := setConfigDir(t)

	report, err := Build(testState(t, testConfig(), nil), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	path, err := Write(report, "/home/tester", "my-repo", testSessionID)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	want := filepath.Join(base, "postmortems", "my-repo", testSessionID+".json")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("report not created: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("report is not valid JSON: %v\n%s", err, data)
	}
	version, ok := decoded["schema_version"].(float64)
	if !ok || int(version) != SchemaVersion {
		t.Errorf("schema_version = %v, want %d", decoded["schema_version"], SchemaVersion)
	}
	if observations, present := decoded["agent_observations"]; !present || observations != nil {
		t.Errorf("agent_observations = %v, want explicit null", observations)
	}
}

func TestWriteOverwritesExisting(t *testing.T) {
	setConfigDir(t)

	first, err := Build(testState(t, testConfig(), nil), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	first.Session.Turns = 1
	path, err := Write(first, "", "repo", testSessionID)
	if err != nil {
		t.Fatalf("Write first: %v", err)
	}

	second, err := Build(testState(t, testConfig(), nil), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	second.Session.Turns = 42
	if _, err := Write(second, "", "repo", testSessionID); err != nil {
		t.Fatalf("Write second: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var decoded struct {
		Session struct {
			Turns int `json:"turns"`
		} `json:"session"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if decoded.Session.Turns != 42 {
		t.Errorf("turns = %d, want the second write (42) to win", decoded.Session.Turns)
	}
	// The atomic write must not leave its temp file behind.
	if _, err := os.Stat(path + ".tmp"); err == nil {
		t.Error("temp file left behind after rename")
	}
}

func TestWriteSanitizesTraversalSessionID(t *testing.T) {
	base := setConfigDir(t)

	report, err := Build(testState(t, testConfig(), nil), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	path, err := Write(report, "", "repo", "../../etc/passwd")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	dir := filepath.Join(base, "postmortems", "repo")
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		t.Fatalf("Rel: %v", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("path escaped the postmortems dir: %q", path)
	}
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		t.Fatalf("path = %q, want it under %q", path, dir)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("report not created: %v", err)
	}
}

// The execution-evidence section is part of the written document: it survives
// the JSON round trip a stored report is read back through, and the schema
// version is unchanged by it — an aggregator merging reports from different
// releases must not have to know about the field.
func TestWriteRoundTripsExecutionEvidence(t *testing.T) {
	setConfigDir(t)

	state := testState(t, testConfig(), nil)
	code := 2
	state.LogToolCall(executionNotice("shell.run", registry.CommandExecution{
		ExecutionID: "exec-rt", DisplayID: "job-rt", ConversationID: "conv-1", Actor: "implementer",
		TurnID: "turn-1", ToolCallID: "call-rt", Cwd: "/repo", State: "failed", Outcome: "nonzero_exit",
		Attachment: registry.ExecutionAttachmentForeground, Wait: "10s", ExitCode: &code,
	}))
	report, err := Build(state, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	path, err := Write(report, "", "repo", testSessionID)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var decoded struct {
		SchemaVersion int                 `json:"schema_version"`
		Evidence      []ExecutionEvidence `json:"execution_evidence"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if decoded.SchemaVersion != SchemaVersion {
		t.Errorf("schema_version = %d, want %d (the field is additive)", decoded.SchemaVersion, SchemaVersion)
	}
	if len(decoded.Evidence) != 1 {
		t.Fatalf("execution_evidence = %+v, want one entry", decoded.Evidence)
	}
	e := decoded.Evidence[0]
	if e.ExecutionID != "exec-rt" || e.Outcome != "nonzero_exit" || !e.Failed {
		t.Errorf("evidence = %+v, want the settled failure", e)
	}
	if e.Exit == nil || *e.Exit != 2 {
		t.Errorf("exit = %v, want the observed 2", e.Exit)
	}
	if e.Wait != "10s" || e.Attachment != "foreground" || e.Actor != "implementer" {
		t.Errorf("ownership/wait = %+v", e)
	}
}

func TestWritePreservesNormalSessionID(t *testing.T) {
	base := setConfigDir(t)

	report, err := Build(testState(t, testConfig(), nil), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	path, err := Write(report, "", "repo", "sess_123")
	if err != nil {
		t.Fatalf("Write: %v", err)
	}

	want := filepath.Join(base, "postmortems", "repo", "sess_123.json")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
}

// A new report's optional owner round-trips; a legacy report without one
// writes no project_root key at all.
func TestWriteReportCarriesOptionalOwner(t *testing.T) {
	setConfigDir(t)

	owned := Report{
		SchemaVersion: SchemaVersion,
		Session: SessionInfo{
			ID:          "sess_owned",
			Project:     "repo",
			ProjectRoot: "/stored/repo",
			StartedAt:   time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
			EndedAt:     time.Date(2026, 1, 2, 4, 0, 0, 0, time.UTC),
			ModelsUsed:  []string{},
		},
		Coverage: Coverage{ExtractionPass: true, AgentPassReason: "not_run"},
	}
	ownedPath, err := Write(owned, "", "repo", "sess_owned")
	if err != nil {
		t.Fatalf("Write owned: %v", err)
	}
	data, err := os.ReadFile(ownedPath)
	if err != nil {
		t.Fatalf("ReadFile owned: %v", err)
	}
	var decoded Report
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("Unmarshal owned: %v", err)
	}
	if decoded.Session.ProjectRoot != "/stored/repo" {
		t.Errorf("round-tripped project_root = %q, want /stored/repo", decoded.Session.ProjectRoot)
	}

	legacy := owned
	legacy.Session = owned.Session
	legacy.Session.ID = "sess_legacy"
	legacy.Session.ProjectRoot = ""
	legacyPath, err := Write(legacy, "", "repo", "sess_legacy")
	if err != nil {
		t.Fatalf("Write legacy: %v", err)
	}
	raw, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatalf("ReadFile legacy: %v", err)
	}
	var generic map[string]any
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatalf("Unmarshal legacy: %v", err)
	}
	sessionObj, ok := generic["session"].(map[string]any)
	if !ok {
		t.Fatalf("legacy session object missing: %s", raw)
	}
	if _, present := sessionObj["project_root"]; present {
		t.Errorf("legacy report carries project_root: %s", raw)
	}
}

func TestSessionSlugSanitizes(t *testing.T) {
	cases := map[string]string{
		"sess_123":         "sess_123",
		"Sess-ABC":         "Sess-ABC",
		"../../etc/passwd": "etc-passwd",
		"..":               "session",
		".":                "session",
		"":                 "session",
		"a/b\\c":           "a-b-c",
	}
	for in, want := range cases {
		if got := SessionSlug(in); got != want {
			t.Errorf("SessionSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProjectSlugSanitizes(t *testing.T) {
	cases := map[string]string{
		"/home/me/My Repo!":      "my-repo",
		"/home/me/marshal":       "marshal",
		"/home/me/Foo__Bar--Baz": "foo-bar-baz",
		"---":                    "default",
		"":                       "default",
		"/":                      "default",
	}
	for in, want := range cases {
		if got := ProjectSlug(in); got != want {
			t.Errorf("ProjectSlug(%q) = %q, want %q", in, got, want)
		}
	}
}
