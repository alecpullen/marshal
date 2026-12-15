package retrieval

import (
	"context"
	"testing"

	"marshal/internal/db"
)

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	return [][]float32{{1, 0}}, nil // query vector
}
func (fakeEmbedder) Model() string { return "m" }
func (fakeEmbedder) Dims() int     { return 2 }

func newTestDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return database
}

func mustCreateProject(t *testing.T, database *db.DB, path string) int64 {
	t.Helper()
	pid, err := database.GetOrCreateProject(path, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	return pid
}

// putChunks writes chunk rows for a file and then their vectors, the way the
// indexer does in two steps. It returns the chunk ids it wrote.
func putChunks(t *testing.T, database *db.DB, pid int64, path, hash, model string, chunks []db.Chunk, vectors [][]float32) []int64 {
	t.Helper()
	if err := database.ReplaceFileChunks(pid, path, hash, chunks); err != nil {
		t.Fatalf("ReplaceFileChunks(%q): %v", path, err)
	}
	rows, err := database.FileChunkRows(pid, path)
	if err != nil {
		t.Fatalf("FileChunkRows(%q): %v", path, err)
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	if err := database.SetVectors(pid, model, ids, vectors); err != nil {
		t.Fatalf("SetVectors(%q): %v", path, err)
	}
	return ids
}

func TestSemanticRetrieveOrdersByCosine(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")
	// near = aligned with query {1,0}; far = orthogonal.
	putChunks(t, database, pid, "far.go", "h", "m",
		[]db.Chunk{{FilePath: "far.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "far", TokenCount: 1}},
		[][]float32{{0, 1}})
	putChunks(t, database, pid, "near.go", "h", "m",
		[]db.Chunk{{FilePath: "near.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "near", TokenCount: 1}},
		[][]float32{{1, 0}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)
	got, err := src.Retrieve(context.Background(), Query{Text: "q", Limit: 1})
	if err != nil || len(got) != 1 || got[0].FilePath != "near.go" {
		t.Fatalf("got=%#v err=%v", got, err)
	}
	if got[0].SourceName != "semantic" {
		t.Fatalf("source name = %q", got[0].SourceName)
	}
}

func TestVectorsFullReloadOnModelChange(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	putChunks(t, database, pid, "a.go", "h", "modelA",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{1, 0}})

	// Use modelA embedder — first load populates cache.
	src := NewSemanticSource(database, modelEmbedder{"modelA"}, pid)
	rows, err := src.vectors()
	if err != nil || len(rows) != 1 || rows[0].FilePath != "a.go" {
		t.Fatalf("first vectors() = %#v err=%v", rows, err)
	}

	// Mutate the same source to modelB — should trigger full reload, returning
	// 0 rows because no chunks have modelB embeddings.
	src.setEmbedder(modelEmbedder{"modelB"})
	rows, err = src.vectors()
	if err != nil {
		t.Fatalf("modelB vectors() err: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("modelB vectors() = %d rows, want 0 (no modelB embeddings)", len(rows))
	}
}

type modelEmbedder struct{ name string }

func (m modelEmbedder) Embed(_ context.Context, _ []string) ([][]float32, error) {
	return [][]float32{{1, 0}}, nil
}
func (m modelEmbedder) Model() string { return m.name }
func (m modelEmbedder) Dims() int     { return 2 }

func TestVectorsNoChangesReturnsCache(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	putChunks(t, database, pid, "a.go", "h", "m",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{1, 0}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// First load.
	rows1, err := src.vectors()
	if err != nil || len(rows1) != 1 {
		t.Fatalf("first vectors() = %#v err=%v", rows1, err)
	}

	// Second load with no changes — should return equivalent data (cache hit).
	rows2, err := src.vectors()
	if err != nil {
		t.Fatalf("second vectors() err: %v", err)
	}
	if len(rows2) != 1 || rows2[0].FilePath != "a.go" {
		t.Fatalf("second vectors() = %#v, want same cached a.go", rows2)
	}

	// vectors() must return a defensive copy: mutating the returned slice
	// must not corrupt the internal cache.
	rows1[0].FilePath = "corrupted"
	rows3, err := src.vectors()
	if err != nil {
		t.Fatalf("third vectors() err: %v", err)
	}
	if len(rows3) != 1 || rows3[0].FilePath != "a.go" {
		t.Fatalf("caller mutation leaked into cache: %#v", rows3)
	}
}

func TestVectorsFileReplace(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	// Insert a.go with content "a".
	putChunks(t, database, pid, "a.go", "h1", "m",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h1", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{1, 0}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// First load.
	rows, err := src.vectors()
	if err != nil || len(rows) != 1 || rows[0].Content != "a" {
		t.Fatalf("first vectors() = %#v err=%v", rows, err)
	}

	// Replace a.go with different content (gets new chunk IDs > old max).
	putChunks(t, database, pid, "a.go", "h2", "m",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h2", Kind: "code", StartLine: 1, EndLine: 1, Content: "a-replaced", TokenCount: 1}},
		[][]float32{{1, 1}})

	// Second load — old a.go entry should be removed, new one present.
	rows, err = src.vectors()
	if err != nil {
		t.Fatalf("second vectors() err: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("second vectors() = %d rows, want 1", len(rows))
	}
	if rows[0].Content != "a-replaced" {
		t.Fatalf("second vectors() content = %q, want %q", rows[0].Content, "a-replaced")
	}
}

func TestVectorsDeletedChunks(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	// Insert two files.
	putChunks(t, database, pid, "a.go", "h", "m",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{1, 0}})
	putChunks(t, database, pid, "b.go", "h", "m",
		[]db.Chunk{{FilePath: "b.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "b", TokenCount: 1}},
		[][]float32{{0, 1}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// First load — both files.
	rows, err := src.vectors()
	if err != nil || len(rows) != 2 {
		t.Fatalf("first vectors() = %#v err=%v", rows, err)
	}

	// Delete a.go's chunks (count decreases).
	if err := database.DeleteFileChunks(pid, "a.go"); err != nil {
		t.Fatalf("DeleteFileChunks: %v", err)
	}

	// Second load — a.go should be gone, b.go should remain.
	rows, err = src.vectors()
	if err != nil {
		t.Fatalf("second vectors() err: %v", err)
	}
	if len(rows) != 1 || rows[0].FilePath != "b.go" {
		t.Fatalf("second vectors() = %#v, want only b.go", rows)
	}
}

func TestVectorsDeleteWithNetZeroCount(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	// Start with one file.
	putChunks(t, database, pid, "a.go", "h", "m",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{1, 0}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// First load.
	rows, err := src.vectors()
	if err != nil || len(rows) != 1 {
		t.Fatalf("first vectors() = %#v err=%v", rows, err)
	}

	// Delete a.go and add b.go in separate operations. The total chunk count
	// stays at 1, but a.go must not survive in the cache.
	if err := database.DeleteFileChunks(pid, "a.go"); err != nil {
		t.Fatalf("DeleteFileChunks: %v", err)
	}
	putChunks(t, database, pid, "b.go", "h", "m",
		[]db.Chunk{{FilePath: "b.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "b", TokenCount: 1}},
		[][]float32{{0, 1}})

	rows, err = src.vectors()
	if err != nil {
		t.Fatalf("second vectors() err: %v", err)
	}
	if len(rows) != 1 || rows[0].FilePath != "b.go" {
		t.Fatalf("second vectors() = %#v, want only b.go", rows)
	}
}

// TestSemanticRetrieveSeesVectorsForUnchangedChunkIds pins the one write
// pattern the semantic source's cache cannot detect: chunk ids stay the same
// and only their vectors are written. A fresh source must still see them.
func TestSemanticRetrieveSeesVectorsForUnchangedChunkIds(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	// Chunk rows with no vectors at all.
	if err := database.ReplaceFileChunks(pid, "a.go", "h", []db.Chunk{
		{FilePath: "a.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1},
	}); err != nil {
		t.Fatalf("ReplaceFileChunks: %v", err)
	}
	rows, err := database.FileChunkRows(pid, "a.go")
	if err != nil || len(rows) != 1 {
		t.Fatalf("FileChunkRows = %#v err=%v", rows, err)
	}

	// Then vectors for those same ids — no chunk row is rewritten, so neither
	// the chunk count nor the maximum chunk id moves.
	if err := database.SetVectors(pid, "m", []int64{rows[0].ID}, [][]float32{{1, 0}}); err != nil {
		t.Fatalf("SetVectors: %v", err)
	}

	src := NewSemanticSource(database, fakeEmbedder{}, pid)
	got, err := src.Retrieve(context.Background(), Query{Text: "q", Limit: 10})
	if err != nil {
		t.Fatalf("Retrieve: %v", err)
	}
	if len(got) != 1 || got[0].FilePath != "a.go" {
		t.Fatalf("Retrieve = %#v, want one a.go hit from the vector-only write", got)
	}
}

// TestSemanticSourceSeesAVectorOnlyWrite covers the same write with a warm
// cache: b.go's chunk rows land without vectors, a read stamps the cache
// between the two steps, and then the vectors arrive for a chunk id at or
// below what the cache stamped. Keying the cache on the chunk generation alone
// would serve the stale rows for ever, because LoadVectorsSince only ever loads
// ids greater than the stamp.
func TestSemanticSourceSeesAVectorOnlyWrite(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")

	// a.go is fully indexed, so the cache has something to warm on.
	putChunks(t, database, pid, "a.go", "h", "m",
		[]db.Chunk{{FilePath: "a.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{1, 0}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)
	rows, err := src.vectors()
	if err != nil || len(rows) != 1 || rows[0].FilePath != "a.go" {
		t.Fatalf("first vectors() = %#v err=%v", rows, err)
	}

	// b.go's chunks, before their vectors — the indexer's first write.
	if err := database.ReplaceFileChunks(pid, "b.go", "h", []db.Chunk{
		{FilePath: "b.go", FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: "b", TokenCount: 1},
	}); err != nil {
		t.Fatalf("ReplaceFileChunks(b.go): %v", err)
	}
	// A read here stamps the cache between the two steps: the chunk generation
	// has moved and the vector count has not.
	rows, err = src.vectors()
	if err != nil {
		t.Fatalf("vectors() between the two writes: %v", err)
	}
	for _, r := range rows {
		if r.FilePath == "b.go" {
			t.Fatalf("b.go appeared before its vectors were written: %#v", rows)
		}
	}

	// Then the vectors, for the chunk id the cache has already stamped.
	brows, err := database.FileChunkRows(pid, "b.go")
	if err != nil || len(brows) != 1 {
		t.Fatalf("FileChunkRows(b.go) = %#v err=%v", brows, err)
	}
	if err := database.SetVectors(pid, "m", []int64{brows[0].ID}, [][]float32{{0, 1}}); err != nil {
		t.Fatalf("SetVectors(b.go): %v", err)
	}

	// Only the model's vector count moved, and the same source must see b.go.
	rows, err = src.vectors()
	if err != nil {
		t.Fatalf("vectors() after the vector write: %v", err)
	}
	files := map[string]bool{}
	for _, r := range rows {
		files[r.FilePath] = true
	}
	if !files["a.go"] || !files["b.go"] {
		t.Fatalf("vectors() = %+v, want a.go and b.go after the vector-only write", files)
	}
}
