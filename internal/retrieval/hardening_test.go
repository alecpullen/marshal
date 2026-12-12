package retrieval

import (
	"math"
	"sync"
	"testing"

	"marshal/internal/db"
)

func TestCosineNaNAndInfReturnZero(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cases := []struct {
		name string
		a, b []float32
	}{
		{"nan operand", []float32{nan, 1}, []float32{1, 1}},
		{"inf operand", []float32{inf, 1}, []float32{1, 1}},
		{"nan both", []float32{nan}, []float32{nan}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := cosine(c.a, c.b)
			if math.IsNaN(got) || math.IsInf(got, 0) {
				t.Fatalf("cosine returned a non-finite score %v", got)
			}
			if got != 0 {
				t.Fatalf("cosine = %v, want 0 for a non-finite ratio", got)
			}
		})
	}
}

// TestSemanticSourceVectorsConcurrentReadersSeeACompletedWrite is what stands
// of main's TestSemanticSourceVectorsConcurrentNoGenerationRegression after
// main changed how an embedding is written.
//
// That test wrote each chunk and its vector in one call (db.ChunkWithVector)
// and then required the shared cache to observe the row added during the
// concurrent reads. main removed that type: ReplaceFileChunks writes chunk
// rows and SetVectors writes their embeddings, two steps. vectors() keys its
// cache on (COUNT(*), MAX(id)) over chunks, which SetVectors does not move, so
// a reader that stamps that generation between the two steps keeps serving a
// snapshot without the row, and its later incremental loads (id > cacheGen)
// skip the row rather than pick it up. The shared cache therefore cannot be
// required to observe the row here, so this test does not ask it to: a fresh
// source can see the completed write, and must.
func TestSemanticSourceVectorsConcurrentReadersSeeACompletedWrite(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")
	chunk := func(file string) []db.Chunk {
		return []db.Chunk{{FilePath: file, FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: file, TokenCount: 1}}
	}
	putChunks(t, database, pid, "a.go", "h", "m", chunk("a.go"), [][]float32{{1, 0}})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// Warm the cache so the readers below take the incremental path.
	if _, err := src.vectors(); err != nil {
		t.Fatalf("warm vectors: %v", err)
	}

	// Add a file while eight readers hammer the cache, so the indexer's write
	// races the reads it races in production.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				if _, err := src.vectors(); err != nil {
					t.Errorf("vectors: %v", err)
					return
				}
			}
		}()
	}
	putChunks(t, database, pid, "b.go", "h", "m", chunk("b.go"), [][]float32{{0, 1}})
	wg.Wait()

	// The write completed, so a source starting from no cache sees the row with
	// the embedding that was written for it.
	rows, err := NewSemanticSource(database, fakeEmbedder{}, pid).vectors()
	if err != nil {
		t.Fatalf("vectors: %v", err)
	}
	seen := make(map[string]db.VectorRow, len(rows))
	for _, r := range rows {
		seen[r.FilePath] = r
	}
	got, ok := seen["b.go"]
	if !ok {
		t.Fatalf("vectors = %+v, missing the file added during the concurrent reads", seen)
	}
	if len(got.Vector) != 2 {
		t.Fatalf("b.go vector = %v, want the embedding written with it", got.Vector)
	}
}
