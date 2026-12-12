package retrieval

import (
	"context"
	"testing"

	"marshal/internal/db"
)

// putChunkRows writes chunk rows for a file with no vectors at all: the
// lexical source needs only the chunk rows and their FTS entries.
func putChunkRows(t *testing.T, database *db.DB, pid int64, path, hash string, contents ...string) {
	t.Helper()
	chunks := make([]db.Chunk, len(contents))
	for i, content := range contents {
		chunks[i] = db.Chunk{
			FilePath: path, FileHash: hash, Kind: "code",
			StartLine: i + 1, EndLine: i + 1, Content: content, TokenCount: 1,
		}
	}
	if err := database.ReplaceFileChunks(pid, path, hash, chunks); err != nil {
		t.Fatalf("ReplaceFileChunks(%q): %v", path, err)
	}
}

func TestLexicalRetrieveReturnsRankedCandidates(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")
	// The term appears twice in the first chunk, so bm25 ranks it first.
	putChunkRows(t, database, pid, "often.go", "h1", "retry retry\n")
	putChunkRows(t, database, pid, "once.go", "h2", "retry then filler filler filler filler\n")

	src := NewLexicalSource(database, pid)
	if src.Name() != "lexical" {
		t.Fatalf("Name() = %q, want lexical", src.Name())
	}
	got, err := src.Retrieve(context.Background(), Query{Text: "retry", Limit: 10})
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d candidates, want 2: %#v", len(got), got)
	}
	if got[0].FilePath != "often.go" {
		t.Fatalf("first candidate = %q, want often.go", got[0].FilePath)
	}
	for _, c := range got {
		if c.SourceName != "lexical" {
			t.Fatalf("SourceName = %q, want lexical", c.SourceName)
		}
	}
	if got[0].Score <= got[1].Score {
		t.Fatalf("scores %v then %v: higher must come first", got[0].Score, got[1].Score)
	}
}

func TestLexicalRetrieveFiltersByPathPrefix(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")
	putChunkRows(t, database, pid, "internal/retry.go", "h1", "func retry() {}\n")
	putChunkRows(t, database, pid, "cmd/retry.go", "h2", "func retry() {}\n")

	got, err := NewLexicalSource(database, pid).Retrieve(context.Background(),
		Query{Text: "retry", Limit: 10, PathPrefix: "internal/"})
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(got) != 1 || got[0].FilePath != "internal/retry.go" {
		t.Fatalf("prefix filter = %#v, want only internal/retry.go", got)
	}
}

func TestLexicalRetrieveReturnsNothingWithoutAnIndex(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	got, err := NewLexicalSource(database, pid).Retrieve(context.Background(), Query{Text: "retry", Limit: 10})
	if err != nil {
		t.Fatalf("Retrieve on an empty project: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d candidates from an empty project, want 0: %#v", len(got), got)
	}
}
