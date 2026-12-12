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

func TestSemanticSourceVectorsConcurrentNoGenerationRegression(t *testing.T) {
	database := newTestDB(t)
	pid := mustCreateProject(t, database, "/tmp/p")
	// The write is atomic: a file's chunk rows and their vectors become visible
	// together. A two-phase write (ReplaceFileChunks then SetVectors) would let
	// a reader load its rows while the chunk exists but its vector does not, and
	// ChunkGeneration cannot see that gap, so the cache would keep the file as
	// vectorless and the fast path would never reload it. That window is a
	// property of the split write, not of the lock this test pins.
	write := func(file string, vec []float32) {
		t.Helper()
		chunks := []db.Chunk{{FilePath: file, FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: file, TokenCount: 1}}
		if _, err := database.ReplaceFileChunksWithVectors(pid, file, "h", "m", chunks, [][]float32{vec}); err != nil {
			t.Fatalf("ReplaceFileChunksWithVectors(%s): %v", file, err)
		}
	}
	write("a.go", []float32{1, 0})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// Warm the cache, then add a chunk while concurrent readers run: every
	// reader must eventually observe the new row, and none may stamp the old
	// generation back over it.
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
	write("b.go", []float32{0, 1})
	wg.Wait()

	rows, err := src.vectors()
	if err != nil {
		t.Fatalf("vectors: %v", err)
	}
	files := map[string]bool{}
	for _, r := range rows {
		files[r.FilePath] = true
	}
	if !files["b.go"] {
		t.Fatalf("vectors = %+v, missing the chunk added during the concurrent reads", files)
	}
}
