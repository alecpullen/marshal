package db

import (
	"testing"
)

// writeChunks writes chunks for one file at the given path, with a vector for
// each so the row goes through the same path production uses.
func writeChunks(t *testing.T, database *DB, projectID int64, path, hash string, contents ...string) {
	t.Helper()
	cwv := make([]ChunkWithVector, len(contents))
	for i, content := range contents {
		cwv[i] = ChunkWithVector{
			Chunk: Chunk{
				FilePath: path, FileHash: hash, Kind: "code",
				StartLine: i + 1, EndLine: i + 1, Content: content, TokenCount: 1,
			},
			Model: "nomic", Dim: 2, Vector: []float32{1, 0},
		}
	}
	if err := database.ReplaceFileChunks(projectID, path, hash, cwv); err != nil {
		t.Fatalf("ReplaceFileChunks(%q): %v", path, err)
	}
}

func TestChunkWriteIsSearchable(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "src/retry.go", "h1", "func retry backoff() {}\n")

	hits, err := database.SearchChunksLexical(projectID, "retry", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("got %d hits, want 1: %#v", len(hits), hits)
	}
	if hits[0].FilePath != "src/retry.go" {
		t.Fatalf("hit path = %q, want src/retry.go", hits[0].FilePath)
	}
	if hits[0].StartLine != 1 || hits[0].EndLine != 1 {
		t.Fatalf("hit lines = %d-%d, want 1-1", hits[0].StartLine, hits[0].EndLine)
	}
	if hits[0].Score == 0 {
		t.Fatalf("hit score is zero; bm25 should be non-zero")
	}
}

func TestChunkDeleteRemovesItsIndexEntry(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "src/retry.go", "h1", "func uniquetokenxyz() {}\n")

	if hits, _ := database.SearchChunksLexical(projectID, "uniquetokenxyz", "", 10); len(hits) != 1 {
		t.Fatalf("before delete: got %d hits, want 1", len(hits))
	}
	if err := database.DeleteFileChunks(projectID, "src/retry.go"); err != nil {
		t.Fatalf("DeleteFileChunks: %v", err)
	}
	hits, err := database.SearchChunksLexical(projectID, "uniquetokenxyz", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("after delete: got %d hits, want 0: %#v", len(hits), hits)
	}
}

func TestCascadedProjectDeleteClearsTheIndex(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "src/a.go", "h1", "func cascadetokenxyz() {}\n")

	if _, err := database.sqlDB.Exec(`DELETE FROM projects WHERE id = ?`, projectID); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	hits, err := database.SearchChunksLexical(projectID, "cascadetokenxyz", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("after cascade: got %d hits, want 0: %#v", len(hits), hits)
	}
}

func TestDerivedSearchTextMatchesSplitIdentifiers(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "src/a.go", "h1", "func ResolveEmbedding() {}\n")

	hits, err := database.SearchChunksLexical(projectID, "resolve embedding", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("got %d hits, want 1 for a split identifier query: %#v", len(hits), hits)
	}
}

func TestLexicalSearchFallsBackFromAndToOr(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "a.go", "h1", "func retry() {}\n")
	writeChunks(t, database, projectID, "b.go", "h2", "func backoff() {}\n")

	hits, err := database.SearchChunksLexical(projectID, "retry backoff", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want 2 from the OR fallback: %#v", len(hits), hits)
	}
	paths := map[string]bool{}
	for _, h := range hits {
		paths[h.FilePath] = true
	}
	if !paths["a.go"] || !paths["b.go"] {
		t.Fatalf("OR fallback paths = %#v, want a.go and b.go", paths)
	}
}

func TestLexicalSearchWithNoKeywordsReturnsNothing(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "a.go", "h1", "func retry() {}\n")

	hits, err := database.SearchChunksLexical(projectID, "the a of", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 0 {
		t.Fatalf("got %d hits, want 0 for an all-stopword query: %#v", len(hits), hits)
	}
}

func TestLexicalSearchFiltersByPathPrefix(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	writeChunks(t, database, projectID, "internal/retry.go", "h1", "func retry() {}\n")
	writeChunks(t, database, projectID, "cmd/retry.go", "h2", "func retry() {}\n")

	hits, err := database.SearchChunksLexical(projectID, "retry", "internal/", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 1 || hits[0].FilePath != "internal/retry.go" {
		t.Fatalf("prefix filter hits = %#v, want only internal/retry.go", hits)
	}
}

func TestLexicalSearchIsolatesProjects(t *testing.T) {
	database := newTestDB(t)
	one := mustCreateProject(t, database, "/tmp/one")
	two := mustCreateProject(t, database, "/tmp/two")
	writeChunks(t, database, one, "a.go", "h1", "func isolatedtokenxyz() {}\n")
	writeChunks(t, database, two, "b.go", "h2", "func isolatedtokenxyz() {}\n")

	hits, err := database.SearchChunksLexical(one, "isolatedtokenxyz", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 1 || hits[0].FilePath != "a.go" {
		t.Fatalf("project isolation hits = %#v, want only a.go", hits)
	}
}

func TestLexicalSearchRanksByBm25(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")
	// The first chunk mentions the term twice; bm25 must rank it first even
	// though it was inserted first.
	writeChunks(t, database, projectID, "often.go", "h1", "retry retry\n")
	writeChunks(t, database, projectID, "once.go", "h2", "retry then filler filler filler filler\n")

	hits, err := database.SearchChunksLexical(projectID, "retry", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("got %d hits, want 2: %#v", len(hits), hits)
	}
	if hits[0].FilePath != "often.go" {
		t.Fatalf("first hit = %q, want often.go (higher bm25)", hits[0].FilePath)
	}
	if hits[0].Score <= hits[1].Score {
		t.Fatalf("scores %v then %v: want higher first", hits[0].Score, hits[1].Score)
	}
}
