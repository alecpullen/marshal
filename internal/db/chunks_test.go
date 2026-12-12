package db

import (
	"math"
	"strings"
	"testing"
)

func mustCreateProject(t *testing.T, database *DB, path string) int64 {
	t.Helper()
	id, err := database.GetOrCreateProject(path, path)
	if err != nil {
		t.Fatalf("GetOrCreateProject(%q): %v", path, err)
	}
	return id
}

// replaceChunksWithVectors writes a file's chunk rows and then gives each of
// them a vector, the way the indexer does in two steps. It returns the chunk
// ids it wrote.
func replaceChunksWithVectors(t *testing.T, database *DB, projectID int64, path, hash, model string, chunks []Chunk, vectors [][]float32) []int64 {
	t.Helper()
	if err := database.ReplaceFileChunks(projectID, path, hash, chunks); err != nil {
		t.Fatalf("ReplaceFileChunks(%q): %v", path, err)
	}
	rows, err := database.FileChunkRows(projectID, path)
	if err != nil {
		t.Fatalf("FileChunkRows(%q): %v", path, err)
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	if err := database.SetVectors(projectID, model, ids, vectors); err != nil {
		t.Fatalf("SetVectors(%q): %v", path, err)
	}
	return ids
}

func TestDecodeVectorRejectsNonMultipleOf4(t *testing.T) {
	// 5 bytes is not a valid float32 blob (must be multiple of 4).
	_, err := decodeVector([]byte{1, 2, 3, 4, 5}, 1)
	if err == nil {
		t.Fatal("expected error for non-multiple-of-4 blob length, got nil")
	}
	if !strings.Contains(err.Error(), "not a multiple") {
		t.Fatalf("expected 'not a multiple' error, got: %v", err)
	}
}

func TestChunkCRUD(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")

	replaceChunksWithVectors(t, database, projectID, "a.go", "h1", "nomic",
		[]Chunk{{FilePath: "a.go", FileHash: "h1", Kind: "code", SymbolName: "Foo", StartLine: 1, EndLine: 3, Content: "x", TokenCount: 1}},
		[][]float32{{0.1, 0.2}})

	states, err := database.ChunkFileStates(projectID)
	if err != nil || states["a.go"].FileHash != "h1" || states["a.go"].Model != "nomic" {
		t.Fatalf("ChunkFileStates = %#v err=%v", states, err)
	}

	count, _, err := database.ChunkGeneration(projectID)
	if err != nil || count != 1 {
		t.Fatalf("ChunkGeneration count=%d err=%v", count, err)
	}

	rows, err := database.LoadVectors(projectID, "nomic")
	if err != nil || len(rows) != 1 || rows[0].FilePath != "a.go" || len(rows[0].Vector) != 2 {
		t.Fatalf("LoadVectors = %#v err=%v", rows, err)
	}

	if err := database.DeleteFileChunks(projectID, "a.go"); err != nil {
		t.Fatalf("DeleteFileChunks: %v", err)
	}
	states, _ = database.ChunkFileStates(projectID)
	if len(states) != 0 {
		t.Fatalf("after delete states=%#v", states)
	}
}

func TestVectorCodecRoundTrip(t *testing.T) {
	cases := [][]float32{
		{},
		{0},
		{1.5, -2.25, 0, 3.14159},
		{float32(math.MaxFloat32), float32(-math.MaxFloat32)},
	}
	for _, want := range cases {
		got, err := decodeVector(encodeVector(want), len(want))
		if err != nil {
			t.Fatalf("decodeVector: %v", err)
		}
		if len(got) != len(want) {
			t.Fatalf("len = %d, want %d", len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("v[%d] = %v, want %v", i, got[i], want[i])
			}
		}
	}
}

func TestDecodeVectorRejectsWrongLength(t *testing.T) {
	// Encode a 4-element vector, then try to decode with dims=2.
	encoded := encodeVector([]float32{1.0, 2.0, 3.0, 4.0})
	_, err := decodeVector(encoded, 4)
	if err != nil {
		t.Fatalf("decodeVector with correct dims: %v", err)
	}

	_, err = decodeVector(encoded, 2)
	if err == nil {
		t.Fatal("expected error for wrong dims, got nil")
	}
	if !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected mismatch error, got: %v", err)
	}
}

func TestLoadVectorsSince(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")

	// Insert first file's chunks.
	replaceChunksWithVectors(t, database, projectID, "a.go", "h1", "nomic",
		[]Chunk{{FilePath: "a.go", FileHash: "h1", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{0.1, 0.2}})

	// All vectors since 0 should return 1 row.
	rows, err := database.LoadVectorsSince(projectID, "nomic", 0)
	if err != nil {
		t.Fatalf("LoadVectorsSince 0: %v", err)
	}
	if len(rows) != 1 || rows[0].FilePath != "a.go" {
		t.Fatalf("LoadVectorsSince 0 = %#v err=%v", rows, err)
	}

	// Record the max chunk ID.
	_, maxID, err := database.ChunkGeneration(projectID)
	if err != nil {
		t.Fatalf("ChunkGeneration: %v", err)
	}

	// Insert second file's chunks.
	replaceChunksWithVectors(t, database, projectID, "b.go", "h2", "nomic",
		[]Chunk{{FilePath: "b.go", FileHash: "h2", Kind: "code", StartLine: 1, EndLine: 1, Content: "b", TokenCount: 1}},
		[][]float32{{0.3, 0.4}})

	// LoadVectorsSince maxID should return only the new b.go row.
	rows, err = database.LoadVectorsSince(projectID, "nomic", maxID)
	if err != nil {
		t.Fatalf("LoadVectorsSince maxID: %v", err)
	}
	if len(rows) != 1 || rows[0].FilePath != "b.go" {
		t.Fatalf("LoadVectorsSince maxID = %#v err=%v, want 1 row for b.go", rows, err)
	}

	// LoadVectorsSince with a very high ID should return nothing.
	rows, err = database.LoadVectorsSince(projectID, "nomic", 999999)
	if err != nil {
		t.Fatalf("LoadVectorsSince 999999: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("LoadVectorsSince 999999 = %d rows, want 0", len(rows))
	}
}

func TestCurrentChunkFiles(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")

	// Insert two files.
	replaceChunksWithVectors(t, database, projectID, "a.go", "h1", "nomic",
		[]Chunk{{FilePath: "a.go", FileHash: "h1", Kind: "code", StartLine: 1, EndLine: 1, Content: "a", TokenCount: 1}},
		[][]float32{{0.1, 0.2}})
	replaceChunksWithVectors(t, database, projectID, "b.go", "h2", "nomic",
		[]Chunk{{FilePath: "b.go", FileHash: "h2", Kind: "code", StartLine: 1, EndLine: 1, Content: "b", TokenCount: 1}},
		[][]float32{{0.3, 0.4}})

	files, err := database.CurrentChunkFiles(projectID, "nomic")
	if err != nil {
		t.Fatalf("CurrentChunkFiles: %v", err)
	}
	if !files["a.go"] || !files["b.go"] || len(files) != 2 {
		t.Fatalf("CurrentChunkFiles = %#v, want {a.go, b.go}", files)
	}

	// Delete a.go — it should no longer be in the set.
	if err := database.DeleteFileChunks(projectID, "a.go"); err != nil {
		t.Fatalf("DeleteFileChunks: %v", err)
	}
	files, err = database.CurrentChunkFiles(projectID, "nomic")
	if err != nil {
		t.Fatalf("CurrentChunkFiles after delete: %v", err)
	}
	if files["a.go"] || !files["b.go"] || len(files) != 1 {
		t.Fatalf("CurrentChunkFiles after delete = %#v, want {b.go} only", files)
	}

	// Different model should return empty.
	files, err = database.CurrentChunkFiles(projectID, "other-model")
	if err != nil {
		t.Fatalf("CurrentChunkFiles other model: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("CurrentChunkFiles other model = %#v, want empty", files)
	}
}

// TestChunksSurviveWithoutVectors pins the state the split creates: chunk rows
// exist and are searchable with no vectors written at all.
func TestChunksSurviveWithoutVectors(t *testing.T) {
	database := newTestDB(t)
	projectID := mustCreateProject(t, database, "/tmp/proj")

	chunks := []Chunk{
		{FilePath: "a.go", FileHash: "h1", Kind: "code", StartLine: 1, EndLine: 1, Content: "func retry() {}", TokenCount: 1},
		{FilePath: "a.go", FileHash: "h1", Kind: "code", StartLine: 2, EndLine: 2, Content: "func backoff() {}", TokenCount: 1},
	}
	if err := database.ReplaceFileChunks(projectID, "a.go", "h1", chunks); err != nil {
		t.Fatalf("ReplaceFileChunks: %v", err)
	}

	states, err := database.ChunkFileStates(projectID)
	if err != nil {
		t.Fatalf("ChunkFileStates: %v", err)
	}
	st, ok := states["a.go"]
	if !ok {
		t.Fatalf("a.go missing from ChunkFileStates: %#v", states)
	}
	if st.FileHash != "h1" {
		t.Fatalf("state hash = %q, want h1", st.FileHash)
	}
	if st.Model != "" {
		t.Fatalf("state model = %q, want empty for a file with no vectors", st.Model)
	}
	if n, err := database.CountModelVectors(projectID, "nomic"); err != nil || n != 0 {
		t.Fatalf("CountModelVectors = %d err=%v, want 0", n, err)
	}

	// The lexical index covers the chunks whether or not vectors exist.
	hits, err := database.SearchChunksLexical(projectID, "backoff", "", 10)
	if err != nil {
		t.Fatalf("SearchChunksLexical: %v", err)
	}
	if len(hits) != 1 {
		t.Fatalf("lexical hits = %#v, want 1", hits)
	}
}
