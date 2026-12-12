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
	// chunk writes one file's chunk row and its vector. The store writes
	// those in two steps — ReplaceFileChunks, then SetVectors over the ids it
	// stored — so a file reaches the semantic source only once both have
	// landed, which is what the readers below must see atomically.
	chunk := func(file string, vec []float32) {
		t.Helper()
		if err := database.ReplaceFileChunks(pid, file, "h", []db.Chunk{{
			FilePath: file, FileHash: "h", Kind: "code",
			StartLine: 1, EndLine: 1, Content: file, TokenCount: 1,
		}}); err != nil {
			t.Fatalf("ReplaceFileChunks(%q): %v", file, err)
		}
		rows, err := database.FileChunkRows(pid, file)
		if err != nil {
			t.Fatalf("FileChunkRows(%q): %v", file, err)
		}
		if len(rows) != 1 {
			t.Fatalf("%q has %d chunk rows, want one", file, len(rows))
		}
		if err := database.SetVectors(pid, "m", []int64{rows[0].ID}, [][]float32{vec}); err != nil {
			t.Fatalf("SetVectors(%q): %v", file, err)
		}
	}
	chunk("a.go", []float32{1, 0})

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
	chunk("b.go", []float32{0, 1})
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
