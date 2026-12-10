package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
)

// seedTranscriptProject writes a stored session with a short conversation into
// a project directory's database and closes it, the way a parked worker leaves
// its own.
func seedTranscriptProject(t *testing.T, dir, sessionID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(db.Path(dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(db.Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(); err != nil {
		t.Fatal(err)
	}
	projectID, err := database.GetOrCreateProject(dir, "p")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.CreateSession(sessionID, projectID, "parked", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	state := session.New(config.Default(), dir, time.Now(), session.Persistence{DB: database, SessionID: sessionID, Logger: slog.New(slog.DiscardHandler)})
	state.AddMessage(session.RoleUser, "implement task one", session.ContentTypePlain)
	state.AddMessage(session.RoleAssistant, "task one is done", session.ContentTypePlain)
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
}

func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func TestTranscriptPrintsTheStoredSessionAndChangesNothing(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	seedTranscriptProject(t, dir, "sess-parked")
	path := db.Path(dir)
	before := fileDigest(t, path)

	var out bytes.Buffer
	if err := runTranscript(context.Background(), []string{"sess-parked"}, &out); err != nil {
		t.Fatalf("runTranscript: %v", err)
	}

	var snapshot acpwire.StackSnapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatalf("output is not a stack snapshot: %v\n%s", err, out.String())
	}
	if snapshot.SessionID != "sess-parked" || len(snapshot.Roots) == 0 || len(snapshot.Nodes) == 0 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	for _, want := range []string{"implement task one", "task one is done"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the transcript lacks %q: %s", want, out.String())
		}
	}
	if after := fileDigest(t, path); after != before {
		t.Fatal("reading the transcript changed the database file")
	}
}

func TestTranscriptRefusesWhatItCannotRead(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	// No database: nothing is created to read.
	err := runTranscript(context.Background(), []string{"sess-x"}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("a project with no database returned a transcript")
	}
	if _, statErr := os.Stat(filepath.Join(dir, ".marshal")); statErr == nil {
		t.Fatal("a read created the project's state directory")
	}

	seedTranscriptProject(t, dir, "sess-real")
	if err := runTranscript(context.Background(), []string{"sess-other"}, &bytes.Buffer{}); err == nil {
		t.Fatal("an unknown session returned a transcript")
	}
	if err := runTranscript(context.Background(), nil, &bytes.Buffer{}); err == nil {
		t.Fatal("no session id returned a transcript")
	}
}

func TestRunDispatchesTranscriptSubcommand(t *testing.T) {
	original := transcriptRunner
	t.Cleanup(func() { transcriptRunner = original })
	var got []string
	transcriptRunner = func(_ context.Context, args []string, _ io.Writer) error {
		got = args
		return nil
	}
	if err := run(context.Background(), []string{"transcript", "sess-1"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, " ") != "sess-1" {
		t.Fatalf("args = %v", got)
	}
}
