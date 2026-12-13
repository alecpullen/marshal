package service

import (
	"strings"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/db"
)

func intelligenceTestDB(t *testing.T) (*db.DB, int64) {
	t.Helper()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	return database, projectID
}

// intelligenceCheckByName returns the check with the given name, failing the
// test if it is missing so a renamed subsystem produces a clear "missing
// check" error instead of a confusing zero-valued check comparison.
func intelligenceCheckByName(t *testing.T, checks []acpwire.IntelligenceCheck, name string) acpwire.IntelligenceCheck {
	t.Helper()
	for _, c := range checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check named %q in %+v", name, checks)
	return acpwire.IntelligenceCheck{}
}

func TestIntelligenceChecksEmptyProject(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no LSP servers on PATH, deterministically
	database, projectID := intelligenceTestDB(t)
	checks := intelligenceChecks(config.Config{}, database, projectID)
	if len(checks) != 4 {
		t.Fatalf("checks = %d, want 4 (Index, Embeddings, LSP, Watcher)", len(checks))
	}
	if c := intelligenceCheckByName(t, checks, "Index"); c.Status != "off" {
		t.Fatalf("Index = %+v, want off (never indexed)", c)
	}
	if c := intelligenceCheckByName(t, checks, "Embeddings"); c.Status != "off" {
		t.Fatalf("Embeddings = %+v, want off (not configured)", c)
	}
	if c := intelligenceCheckByName(t, checks, "Embeddings"); !strings.Contains(c.Detail, "semantic off") ||
		!strings.Contains(c.Detail, "lexical matching") {
		t.Fatalf("Embeddings detail = %q, want it to report the semantic state and the lexical fallback", c.Detail)
	}
	if c := intelligenceCheckByName(t, checks, "LSP"); c.Status != "off" {
		t.Fatalf("LSP = %+v, want off (nothing on PATH)", c)
	}
	if c := intelligenceCheckByName(t, checks, "Watcher"); c.Status != "warn" {
		t.Fatalf("Watcher = %+v, want warn (off with no embeddings)", c)
	}
}

func TestIntelligenceChecksPopulatedIndex(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	database, projectID := intelligenceTestDB(t)
	indexedAt := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	if err := database.SaveFileIndex(projectID, []db.FileIndex{
		{Path: "a.go", Language: "go", Hash: "h1", LastIndexedAt: indexedAt},
		{Path: "b.go", Language: "go", Hash: "h2", LastIndexedAt: indexedAt},
	}); err != nil {
		t.Fatalf("SaveFileIndex: %v", err)
	}
	checks := intelligenceChecks(config.Config{}, database, projectID)
	c := intelligenceCheckByName(t, checks, "Index")
	if c.Status != "ok" || !strings.Contains(c.Detail, "2 files") {
		t.Fatalf("Index = %+v, want ok with file count", c)
	}
}

func TestIntelligenceChecksEmbeddings(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	database, projectID := intelligenceTestDB(t)
	cfg := config.Config{}
	cfg.Indexing.EmbeddingModel = "ollama/nomic-embed-text"

	// Configured but nothing embedded yet: warn, and lexical search is named.
	checks := intelligenceChecks(cfg, database, projectID)
	c := intelligenceCheckByName(t, checks, "Embeddings")
	if c.Status != "warn" {
		t.Fatalf("Embeddings = %+v, want warn (configured, no embeddings)", c)
	}
	if !strings.Contains(c.Detail, "no embeddings written yet") || !strings.Contains(c.Detail, "lexical matching") {
		t.Fatalf("Embeddings detail = %q, want the pending state and the lexical fallback", c.Detail)
	}

	// One embedded chunk: ok.
	if err := database.ReplaceFileChunks(projectID, "a.go", "h1", []db.Chunk{
		{FilePath: "a.go", FileHash: "h1", Kind: "code", StartLine: 1, EndLine: 3, Content: "package x", TokenCount: 2},
	}); err != nil {
		t.Fatalf("replace file chunks: %v", err)
	}
	chunkRows, err := database.FileChunkRows(projectID, "a.go")
	if err != nil || len(chunkRows) != 1 {
		t.Fatalf("FileChunkRows = %#v err=%v", chunkRows, err)
	}
	if err := database.SetVectors(projectID, "test-embed", []int64{chunkRows[0].ID}, [][]float32{{1, 2, 3, 4}}); err != nil {
		t.Fatalf("set vectors: %v", err)
	}
	checks = intelligenceChecks(cfg, database, projectID)
	c = intelligenceCheckByName(t, checks, "Embeddings")
	if c.Status != "ok" {
		t.Fatalf("Embeddings = %+v, want ok after an embedding landed", c)
	}
	if !strings.Contains(c.Detail, "semantic on") || !strings.Contains(c.Detail, "chunks indexed lexically") {
		t.Fatalf("Embeddings detail = %q, want the embedded and lexical counts", c.Detail)
	}

	// Embeddings alone do NOT enable the watcher (matches config.WatchEnabled:
	// an explicit watch value wins, otherwise the watcher stays off).
	if c := intelligenceCheckByName(t, checks, "Watcher"); c.Status != "warn" {
		t.Fatalf("Watcher = %+v, want warn (embeddings alone do not enable it)", c)
	}

	// An explicit watch value enables it.
	on := true
	cfg.Indexing.Watch = &on
	checks = intelligenceChecks(cfg, database, projectID)
	if c := intelligenceCheckByName(t, checks, "Watcher"); c.Status != "ok" {
		t.Fatalf("Watcher = %+v, want ok (explicit watch=true)", c)
	}
}

func TestIntelligenceChecksLSPConfiguredButMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	database, projectID := intelligenceTestDB(t)
	cfg := config.Config{}
	cfg.LSP.Servers = map[string]config.LSPServerConfig{
		"go": {Command: "definitely-not-a-real-binary-xyz"},
	}
	checks := intelligenceChecks(cfg, database, projectID)
	c := intelligenceCheckByName(t, checks, "LSP")
	if c.Status != "warn" || !strings.Contains(c.Detail, "not on PATH") {
		t.Fatalf("LSP = %+v, want warn naming the missing server", c)
	}
}

// The LSP "off" detail must not claim a tree-sitter fallback when
// indexing.use_treesitter is disabled.
func TestIntelligenceChecksLSPOffRespectsUseTreesitter(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	database, projectID := intelligenceTestDB(t)

	cfg := config.Config{}
	cfg.Indexing.UseTreesitter = true
	checks := intelligenceChecks(cfg, database, projectID)
	c := intelligenceCheckByName(t, checks, "LSP")
	if c.Status != "off" || !strings.Contains(c.Detail, "fall back to tree-sitter") {
		t.Fatalf("LSP = %+v, want off with tree-sitter fallback wording", c)
	}

	cfg.Indexing.UseTreesitter = false
	checks = intelligenceChecks(cfg, database, projectID)
	c = intelligenceCheckByName(t, checks, "LSP")
	if c.Status != "off" || strings.Contains(c.Detail, "fall back to tree-sitter") {
		t.Fatalf("LSP = %+v, want off WITHOUT the tree-sitter fallback claim", c)
	}
}

func TestIntelligenceChecksNilDB(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	checks := intelligenceChecks(config.Config{}, nil, 0)
	if c := intelligenceCheckByName(t, checks, "Index"); c.Status != "off" || !strings.Contains(c.Detail, "unavailable") {
		t.Fatalf("Index = %+v, want off/database-unavailable", c)
	}
}
