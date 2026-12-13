package native

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/db"
	"marshal/internal/llm/embedding"
	"marshal/internal/llm/routing"
	"marshal/internal/tools/registry"
)

// fakeEmbedder is a 2-dim embedder used by the codebase_search tests.
type fakeEmbedder struct {
	model string
}

func (f *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range texts {
		out[i] = []float32{float32(len(texts[i])), 1}
	}
	return out, nil
}
func (f *fakeEmbedder) Model() string { return f.model }
func (f *fakeEmbedder) Dims() int     { return 2 }

// errEmbedder is a backend that is down: every embed call fails.
type errEmbedder struct{ model string }

func (e *errEmbedder) Embed(_ context.Context, _ []string) ([][]float32, error) {
	return nil, errors.New("backend unreachable")
}
func (e *errEmbedder) Model() string { return e.model }
func (e *errEmbedder) Dims() int     { return 2 }

// splitQueryEmbedder returns two vectors for the one query text, which makes
// the semantic source answer with no candidates while the project does hold
// vectors for its model: the semantic "no match" case.
type splitQueryEmbedder struct{ model string }

func (e *splitQueryEmbedder) Embed(_ context.Context, _ []string) ([][]float32, error) {
	return [][]float32{{1, 0}, {1, 0}}, nil
}
func (e *splitQueryEmbedder) Model() string { return e.model }
func (e *splitQueryEmbedder) Dims() int     { return 2 }

// seedChunks writes chunk rows for a file and returns their ids.
func seedChunks(t *testing.T, ts *toolSet, path, hash string, contents ...string) []int64 {
	t.Helper()
	chunks := make([]db.Chunk, len(contents))
	for i, content := range contents {
		chunks[i] = db.Chunk{
			FilePath: path, FileHash: hash, Kind: "code",
			StartLine: i + 1, EndLine: i + 1, Content: content, TokenCount: 1,
		}
	}
	if err := ts.db.ReplaceFileChunks(ts.projectID, path, hash, chunks); err != nil {
		t.Fatalf("ReplaceFileChunks: %v", err)
	}
	rows, err := ts.db.FileChunkRows(ts.projectID, path)
	if err != nil {
		t.Fatalf("FileChunkRows: %v", err)
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	return ids
}

func runCodebaseSearch(t *testing.T, ts *toolSet, query string) registry.ToolResult {
	t.Helper()
	args, err := json.Marshal(codebaseSearchArgs{Query: query})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	res, err := ts.codebaseSearchTool().Handler(context.Background(),
		registry.ToolCall{Args: args})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return res
}

func TestCodebaseSearchUsesLexicalWithoutAnEmbedder(t *testing.T) {
	ts := newTestToolSetWithRepo(t)
	ts.resolveEmbedder = func() (embedding.Embedder, error) { return nil, routing.ErrEmbeddingNotConfigured }
	seedChunks(t, ts, "src/retry.go", "h1", "func retry() {}\n")

	res := runCodebaseSearch(t, ts, "retry")
	if !strings.Contains(res.Content, "src/retry.go") {
		t.Fatalf("expected the lexical hit in content, got: %q", res.Content)
	}
	if !strings.Contains(res.Summary, "(lexical)") {
		t.Fatalf("summary must name the lexical source, got: %q", res.Summary)
	}
}

func TestCodebaseSearchEmptyIndex(t *testing.T) {
	ts := newTestToolSetWithRepo(t)
	ts.resolveEmbedder = func() (embedding.Embedder, error) { return &fakeEmbedder{model: "m"}, nil }
	res := runCodebaseSearch(t, ts, "x")
	if !strings.Contains(res.Content, "No index yet") {
		t.Fatalf("expected 'No index yet' in content, got: %q", res.Content)
	}
}

func TestCodebaseSearchPrefersSemanticHits(t *testing.T) {
	ts := newTestToolSetWithRepo(t)
	ts.resolveEmbedder = func() (embedding.Embedder, error) { return &fakeEmbedder{model: "m"}, nil }

	// A chunk whose vector is aligned with the fake embedder's query vector.
	ids := seedChunks(t, ts, "src/main.go", "abc123", "package main\n\nfunc main() {}")
	if err := ts.db.SetVectors(ts.projectID, "m", ids, [][]float32{{1, 0}}); err != nil {
		t.Fatalf("SetVectors: %v", err)
	}

	res := runCodebaseSearch(t, ts, "main function")
	if !strings.Contains(res.Content, "src/main.go") {
		t.Fatalf("expected file path in content, got: %q", res.Content)
	}
	if !strings.Contains(res.Summary, "(semantic)") {
		t.Fatalf("summary must name the semantic source, got: %q", res.Summary)
	}
}

func TestCodebaseSearchFallsBackToLexicalWhenSemanticFails(t *testing.T) {
	ts := newTestToolSetWithRepo(t)
	ts.resolveEmbedder = func() (embedding.Embedder, error) { return &errEmbedder{model: "m"}, nil }
	seedChunks(t, ts, "src/retry.go", "h1", "func retry() {}\n")

	res := runCodebaseSearch(t, ts, "retry")
	if !strings.Contains(res.Content, "src/retry.go") {
		t.Fatalf("expected lexical hits after a semantic failure, got: %q", res.Content)
	}
	if !strings.Contains(res.Content, "Semantic search was unavailable") {
		t.Fatalf("content must say semantic was unavailable, got: %q", res.Content)
	}
	if !strings.Contains(res.Summary, "(lexical)") {
		t.Fatalf("summary must name the lexical source, got: %q", res.Summary)
	}
}

func TestCodebaseSearchFallsBackToLexicalWithoutVectorsForTheModel(t *testing.T) {
	ts := newTestToolSetWithRepo(t)
	// The project has chunks but no vectors for this embedder's model, so
	// semantic had nothing to search.
	ts.resolveEmbedder = func() (embedding.Embedder, error) { return &fakeEmbedder{model: "fresh"}, nil }
	seedChunks(t, ts, "src/retry.go", "h1", "func retry() {}\n")

	res := runCodebaseSearch(t, ts, "retry")
	if !strings.Contains(res.Content, "src/retry.go") {
		t.Fatalf("expected lexical hits when the model has no vectors, got: %q", res.Content)
	}
	if !strings.Contains(res.Summary, "(lexical)") {
		t.Fatalf("summary must name the lexical source, got: %q", res.Summary)
	}
}

func TestCodebaseSearchKeepsSemanticNoMatchAuthoritative(t *testing.T) {
	ts := newTestToolSetWithRepo(t)
	ts.resolveEmbedder = func() (embedding.Embedder, error) { return &splitQueryEmbedder{model: "m"}, nil }
	ids := seedChunks(t, ts, "src/retry.go", "h1", "func retry() {}\n")
	if err := ts.db.SetVectors(ts.projectID, "m", ids, [][]float32{{1, 0}}); err != nil {
		t.Fatalf("SetVectors: %v", err)
	}

	res := runCodebaseSearch(t, ts, "retry")
	if strings.Contains(res.Content, "src/retry.go") {
		t.Fatalf("lexical hits leaked into an authoritative semantic no-match: %q", res.Content)
	}
	if !strings.Contains(res.Content, "No semantic matches") {
		t.Fatalf("expected the semantic no-match content, got: %q", res.Content)
	}
	if res.Summary != "no matches" {
		t.Fatalf("summary = %q, want 'no matches'", res.Summary)
	}
}

// embeddingConfig returns a config whose embedding route resolves: a local
// provider plus the canonical model reference the router synthesizes. Web tools
// stay off so the registered set stays the base surface plus
// codebase_search, which is what the registry-surface assertions expect.
func embeddingConfig() config.Config {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "ollama", BaseURL: "http://localhost:11434"},
	}
	cfg.Indexing.EmbeddingModel = "ollama/nomic-embed-text"
	cfg.Web.Enabled = false
	return cfg
}

func TestCodebaseSearchRegistered(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}, Config: embeddingConfig()}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	tool, ok := reg.Lookup("codebase_search")
	if !ok {
		t.Fatal("codebase_search not registered with an embedding route configured")
	}
	if tool.Risk != registry.RiskReadOnly {
		t.Fatalf("expected RiskReadOnly, got %v", tool.Risk)
	}
	if tool.Handler == nil {
		t.Fatal("handler is nil")
	}
}

// TestCodebaseSearchRegisteredWithoutEmbeddings pins the unconditional
// registration: the tool answers lexically when no route resolves, so it must
// be offered.
func TestCodebaseSearchRegisteredWithoutEmbeddings(t *testing.T) {
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}, Config: config.Default()}); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Lookup("codebase_search"); !ok {
		t.Fatal("codebase_search must be registered without an embedding route")
	}
}

// newTestToolSetWithRepo creates a toolSet backed by a temp dir and in-memory
// DB, suitable for testing tools that need a project ID and DB connection.
func newTestToolSetWithRepo(t *testing.T) *toolSet {
	t.Helper()
	tmp := t.TempDir()
	dbConn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { dbConn.Close() })
	if err := dbConn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := dbConn.GetOrCreateProject(tmp, "test")
	if err != nil {
		t.Fatalf("get or create project: %v", err)
	}
	ts, err := newToolSet(Options{
		WorkspaceRoot: tmp,
		DB:            dbConn,
		ProjectID:     projectID,
	})
	if err != nil {
		t.Fatalf("newToolSet: %v", err)
	}
	return ts
}
