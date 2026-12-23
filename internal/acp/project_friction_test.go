package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/db"
	"marshal/internal/postmortem"
)

func acpFrictionRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return root
}

func acpFrictionReport(id, root string, started, ended time.Time, parseCount int) []byte {
	return []byte(fmt.Sprintf(`{"schema_version":%d,`+
		`"session":{"id":%q,"project":"proj","project_root":%q,"started_at":%q,"ended_at":%q,"turns":1,"models_used":[]},`+
		`"parse_issues":[{"kind":"parse_failure","detail":"RAW DETAIL secret","count":%d,"parse_sample":"RAW MODEL SAMPLE"}],`+
		`"truncated_calls":[],`+
		`"coverage":{"extraction_pass":true,"agent_pass":false,"agent_pass_reason":"not_run"}}`,
		postmortem.SchemaVersion, id, root,
		started.UTC().Format(time.RFC3339), ended.UTC().Format(time.RFC3339), parseCount))
}

func writeACPReport(t *testing.T, home, root, sessionID string, body []byte) {
	t.Helper()
	dir := postmortem.Dir(home, postmortem.ProjectSlug(root))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll report dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, postmortem.SessionSlug(sessionID)+".json"), body, 0o644); err != nil {
		t.Fatalf("WriteFile report: %v", err)
	}
}

func TestProjectFrictionDriverNoSession(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", base)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	root := acpFrictionRoot(t)

	startedA := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	startedB := startedA.Add(-time.Minute)
	ended := startedA.Add(time.Hour)
	seedProjectRecallDB(t, root, func(database *db.DB, projectID int64) {
		if err := database.CreateSession("s-a", projectID, "a", startedA); err != nil {
			t.Fatalf("CreateSession a: %v", err)
		}
		if err := database.CreateSession("s-b", projectID, "b", startedB); err != nil {
			t.Fatalf("CreateSession b: %v", err)
		}
	})
	writeACPReport(t, home, root, "s-a", acpFrictionReport("s-a", root, startedA, ended, 3))
	writeACPReport(t, home, root, "s-b", acpFrictionReport("s-b", root, startedB, ended, 2))

	conn, host, starts := startProjectRecallHost(t, root, false)
	ctx := context.Background()

	var review postmortem.FrictionReview
	if err := conn.Call(ctx, acpwire.MethodProjectFriction, nil, &review); err != nil {
		t.Fatalf("project/friction: %v", err)
	}
	if review.Sampled != 2 {
		t.Fatalf("sampled = %d, want 2", review.Sampled)
	}
	if review.ReviewedAt == "" {
		t.Error("reviewedAt is empty")
	}
	if len(review.Buckets) != 2 {
		t.Fatalf("buckets = %+v, want 2", review.Buckets)
	}
	var parse postmortem.FrictionBucket
	for _, b := range review.Buckets {
		if b.Signal == postmortem.FrictionParseFailure {
			parse = b
		}
	}
	if parse.Covered != 2 || parse.Affected != 2 || parse.Occurrences != 5 {
		t.Fatalf("parse bucket = %+v, want covered 2, affected 2, occurrences 5", parse)
	}
	if len(parse.Examples) != 2 {
		t.Fatalf("examples = %+v, want 2", parse.Examples)
	}
	ref := parse.Examples[0]
	if ref.SessionID != "s-a" {
		t.Errorf("first example session = %q, want s-a (newest activity first)", ref.SessionID)
	}

	// Opening the example returns only allowlisted fields, never raw detail or
	// sample.
	var raw map[string]any
	if err := conn.Call(ctx, acpwire.MethodProjectFrictionExample, map[string]any{
		"ref": map[string]any{
			"sessionId": ref.SessionID,
			"revision":  ref.Revision,
			"signal":    string(ref.Signal),
			"index":     ref.Index,
		},
	}, &raw); err != nil {
		t.Fatalf("project/friction_example: %v", err)
	}
	if available, _ := raw["available"].(bool); !available {
		t.Fatalf("example unavailable: %+v", raw)
	}
	if raw["detail"] != "tool-call parse failure" || raw["count"] != float64(3) {
		t.Errorf("example = %+v, want fixed label and count 3", raw)
	}
	encoded, _ := json.Marshal(raw)
	for _, forbidden := range []string{"RAW DETAIL", "secret", "RAW MODEL SAMPLE", "parse_sample"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Errorf("example leaked %q: %s", forbidden, encoded)
		}
	}
	if _, present := raw["tool"]; present {
		t.Errorf("parse example carries tool: %+v", raw)
	}

	if starts.Load() != 0 {
		t.Errorf("startRuntime called %d times, want 0", starts.Load())
	}
	if got := len(host.liveRuntimes()); got != 0 {
		t.Errorf("live runtimes = %d, want 0", got)
	}
	if _, ok := host.manager.Get("s-a"); ok {
		t.Error("a runtime was selected for the closed conversation")
	}
	if _, ok := host.manager.Get("s-b"); ok {
		t.Error("a runtime was selected for the closed conversation")
	}
}

func TestProjectFrictionDriverRejectsViewerAndForeignSession(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", base)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir: %v", err)
	}
	baseDir := t.TempDir()
	// Two projects share the folder name "proj" on the same host: the report
	// directory slug collides, so ownership must still separate them.
	rootA := filepath.Join(baseDir, "one", "proj")
	rootB := filepath.Join(baseDir, "two", "proj")
	for _, root := range []string{rootA, rootB} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("MkdirAll %s: %v", root, err)
		}
	}
	started := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	ended := started.Add(time.Hour)
	for _, root := range []string{rootA, rootB} {
		seedProjectRecallDB(t, root, func(database *db.DB, projectID int64) {
			if err := database.CreateSession("shared-id", projectID, "s", started); err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
		})
	}
	// A report in the shared slug directory claiming project A.
	reportA := acpFrictionReport("shared-id", rootA, started, ended, 2)
	writeACPReport(t, home, rootA, "shared-id", reportA)
	sum := sha256.Sum256(reportA)
	revision := hex.EncodeToString(sum[:])

	driverA, _, _ := startProjectRecallHost(t, rootA, false)
	driverB, _, _ := startProjectRecallHost(t, rootB, false)
	ctx := context.Background()

	var reviewA postmortem.FrictionReview
	if err := driverA.Call(ctx, acpwire.MethodProjectFriction, nil, &reviewA); err != nil {
		t.Fatalf("driver A project/friction: %v", err)
	}
	var parseA postmortem.FrictionBucket
	for _, b := range reviewA.Buckets {
		if b.Signal == postmortem.FrictionParseFailure {
			parseA = b
		}
	}
	if parseA.Covered != 1 || parseA.Affected != 1 || parseA.Occurrences != 2 {
		t.Fatalf("project A bucket = %+v, want covered 1, affected 1, occurrences 2", parseA)
	}

	// Project B has the same full session id and the same slug-derived report
	// path, but the report claims A, so B counts no evidence.
	var reviewB postmortem.FrictionReview
	if err := driverB.Call(ctx, acpwire.MethodProjectFriction, nil, &reviewB); err != nil {
		t.Fatalf("driver B project/friction: %v", err)
	}
	for _, b := range reviewB.Buckets {
		if b.Signal == postmortem.FrictionParseFailure {
			if b.Covered != 0 || b.Affected != 0 || b.Occurrences != 0 {
				t.Errorf("project B bucket = %+v, want no evidence from project A", b)
			}
		}
	}

	// The example selector from A returns no text for B.
	var foreign postmortem.FrictionExcerpt
	if err := driverB.Call(ctx, acpwire.MethodProjectFrictionExample, map[string]any{
		"ref": map[string]any{
			"sessionId": "shared-id",
			"revision":  revision,
			"signal":    string(postmortem.FrictionParseFailure),
			"index":     0,
		},
	}, &foreign); err != nil {
		t.Fatalf("driver B example: %v", err)
	}
	if foreign.Available || foreign.SessionID != "" || foreign.Detail != "" || foreign.Count != 0 {
		t.Errorf("foreign example = %+v, want unavailable and empty", foreign)
	}

	// A viewer is refused both methods.
	viewerConn, _, viewerStarts := startProjectRecallHost(t, rootA, true)
	var viewerReview postmortem.FrictionReview
	if err := viewerConn.Call(ctx, acpwire.MethodProjectFriction, nil, &viewerReview); err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("viewer project/friction = %v, want the viewer's lifecycle refusal", err)
	}
	var viewerExcerpt postmortem.FrictionExcerpt
	if err := viewerConn.Call(ctx, acpwire.MethodProjectFrictionExample, map[string]any{
		"ref": map[string]any{
			"sessionId": "shared-id",
			"revision":  revision,
			"signal":    string(postmortem.FrictionParseFailure),
			"index":     0,
		},
	}, &viewerExcerpt); err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("viewer project/friction_example = %v, want the viewer's lifecycle refusal", err)
	}
	if viewerStarts.Load() != 0 {
		t.Errorf("viewer refusal started %d runtimes", viewerStarts.Load())
	}

	// Malformed selectors are rejected before any report read.
	malformed := []map[string]any{
		{"ref": map[string]any{"sessionId": "shared-id", "revision": revision, "signal": string(postmortem.FrictionParseFailure)}},              // missing index
		{"ref": map[string]any{"sessionId": "", "revision": revision, "signal": string(postmortem.FrictionParseFailure), "index": 0}},           // empty id
		{"ref": map[string]any{"sessionId": "shared-id", "revision": "", "signal": string(postmortem.FrictionParseFailure), "index": 0}},        // empty revision
		{"ref": map[string]any{"sessionId": "shared-id", "revision": revision, "signal": "unknown_signal", "index": 0}},                         // unsupported signal
		{"ref": map[string]any{"sessionId": "shared-id", "revision": revision, "signal": string(postmortem.FrictionParseFailure), "index": -1}}, // negative index
		{"sessionId": "shared-id", "revision": revision, "signal": string(postmortem.FrictionParseFailure), "index": 0},                         // flat shape is not the wire contract
	}
	for _, params := range malformed {
		var got postmortem.FrictionExcerpt
		if err := driverA.Call(ctx, acpwire.MethodProjectFrictionExample, params, &got); err == nil {
			t.Errorf("malformed params %+v returned no error (got %+v)", params, got)
		}
	}
}
