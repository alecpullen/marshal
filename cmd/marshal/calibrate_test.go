package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/internal/db"
	"marshal/internal/repo"
)

func TestRunCalibrateTokens_FromDBEmpty(t *testing.T) {
	tmp := t.TempDir()
	if err := setupCalibrateDB(t, tmp); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err := runCalibrateTokens([]string{"--from-db", "--project", tmp}, &out)
	if err != nil {
		t.Fatalf("runCalibrateTokens: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("No calibration samples")) {
		t.Errorf("expected 'No calibration samples' in output, got:\n%s", out.String())
	}
}

func TestRunCalibrateTokens_FromDBWithSamples(t *testing.T) {
	tmp := t.TempDir()
	database, pid := setupCalibrateDBWithProject(t, tmp)
	for _, s := range []struct{ est, prov int }{
		{100, 120}, {200, 250},
	} {
		if _, err := database.InsertCalibrationSample(db.CalibrationSample{
			ProjectID: pid, SessionID: "s1", Provider: "ollama", Model: "qwen",
			EstimatorTokens: s.est, ProviderTokens: s.prov, CreatedAt: time.Now(),
		}); err != nil {
			t.Fatal(err)
		}
	}
	database.Close()

	var out bytes.Buffer
	if err := runCalibrateTokens([]string{"--from-db", "--project", tmp}, &out); err != nil {
		t.Fatalf("runCalibrateTokens: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("samples:")) {
		t.Errorf("expected 'samples:' in report, got:\n%s", out.String())
	}
	if !bytes.Contains(out.Bytes(), []byte("ratio")) {
		t.Errorf("expected 'ratio' in report, got:\n%s", out.String())
	}
}

func setupCalibrateDB(t *testing.T, dir string) error {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0o755); err != nil {
		return err
	}
	database, err := db.Open(db.Path(dir))
	if err != nil {
		return err
	}
	defer database.Close()
	return database.Migrate()
}

func setupCalibrateDBWithProject(t *testing.T, dir string) (*db.DB, int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(db.Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(); err != nil {
		t.Fatal(err)
	}
	pid, err := database.GetOrCreateProject(dir, "test")
	if err != nil {
		t.Fatal(err)
	}
	return database, pid
}

func TestRunCalibrateTokensNoCtxParam(t *testing.T) {
	// Verify the function works without a context parameter.
	// --from-db not set, so it should print usage and return nil.
	var stdout bytes.Buffer
	if err := runCalibrateTokens([]string{}, &stdout); err != nil {
		t.Fatalf("runCalibrateTokens: %v", err)
	}
	if !bytes.Contains(stdout.Bytes(), []byte("calibrate-tokens")) {
		t.Errorf("expected usage output, got: %s", stdout.String())
	}
}

// assertNoDatabase fails when a read-only command left a database or a
// .marshal directory behind: opening the database creates and migrates it.
func assertNoDatabase(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(db.Path(dir)); !os.IsNotExist(err) {
		t.Fatalf("a read-only command created the database at %s (stat err: %v)", db.Path(dir), err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".marshal")); !os.IsNotExist(err) {
		t.Fatalf("a read-only command created .marshal in %s (stat err: %v)", dir, err)
	}
}

// TestReadOnlyCommandsDoNotCreateDB: `calibrate-tokens --from-db` and `history`
// only read, so in a directory with no project database they must say there is
// nothing to read rather than create an empty database and migrate it.
func TestReadOnlyCommandsDoNotCreateDB(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if err := runCalibrateTokens([]string{"--from-db", "--project", dir}, &out); err != nil {
		t.Fatalf("runCalibrateTokens: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("No calibration samples")) {
		t.Errorf("calibrate output = %q, want a no-samples report", out.String())
	}
	assertNoDatabase(t, dir)

	histDir := t.TempDir()
	t.Chdir(histDir)
	var hout bytes.Buffer
	if err := runHistory(context.Background(), []string{"s1"}, &hout); err == nil {
		t.Fatal("runHistory returned nil in a directory with no database")
	}
	assertNoDatabase(t, histDir)
}

// TestCalibrateFromSubdirUsesRepoRoot: the project row and the database are
// keyed by the repository root, so running the report from a subdirectory must
// still find the project's calibration rows.
func TestCalibrateFromSubdirUsesRepoRoot(t *testing.T) {
	root := t.TempDir()
	// A .git directory is what makes root the repository root for db.Path and
	// repo.Root alike.
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}

	key := repo.Root(root)
	database, err := db.Open(db.Path(root))
	if err != nil {
		t.Fatalf("open project database: %v", err)
	}
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pid, err := database.GetOrCreateProject(key, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if _, err := database.InsertCalibrationSample(db.CalibrationSample{
		ProjectID: pid, SessionID: "s1", Provider: "ollama", Model: "qwen",
		EstimatorTokens: 100, ProviderTokens: 120, CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("InsertCalibrationSample: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	sub := filepath.Join(root, "pkg", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := runCalibrateTokens([]string{"--from-db", "--project", sub}, &out); err != nil {
		t.Fatalf("runCalibrateTokens from a subdirectory: %v", err)
	}
	if !bytes.Contains(out.Bytes(), []byte("samples:")) {
		t.Fatalf("no samples found from a subdirectory:\n%s", out.String())
	}
	if !bytes.Contains(out.Bytes(), []byte("project dir: "+key)) {
		t.Fatalf("report does not name the repository root %q:\n%s", key, out.String())
	}
}
