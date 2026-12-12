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
	// putChunks writes the rows and then their vectors, the way the indexer
	// does in two steps.
	put := func(file string, vec []float32) {
		putChunks(t, database, pid, file, "h", "m",
			[]db.Chunk{{FilePath: file, FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: file, TokenCount: 1}},
			[][]float32{vec})
	}
	put("a.go", []float32{1, 0})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// Warm the cache, then add a file while concurrent readers run. A reader
	// must not fail, and one must not drop the row the cache already holds: the
	// generation the cache stamps is the chunk rows (ChunkGeneration), so the
	// state between the two writes is one a reader can legitimately stamp.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				rows, err := src.vectors()
				if err != nil {
					t.Errorf("vectors: %v", err)
					return
				}
				held := false
				for _, r := range rows {
					held = held || r.FilePath == "a.go"
				}
				if !held {
					t.Errorf("reader %d lost a.go: %+v", j, rows)
					return
				}
			}
		}()
	}
	put("b.go", []float32{0, 1})
	wg.Wait()

	// The new file must be visible to the very cache that warmed during the
	// write, not only to one built afterwards: the generation the cache stamps
	// is the embedded rows (VectorsGeneration), so the window between the chunk
	// write and its vectors does not stamp a generation past those vectors. The
	// incremental load then picks the row up.
	rows, err := src.vectors()
	if err != nil {
		t.Fatalf("vectors: %v", err)
	}
	files := map[string]bool{}
	for _, r := range rows {
		files[r.FilePath] = true
	}
	if !files["a.go"] || !files["b.go"] {
		t.Fatalf("vectors = %+v, want both files after the write", files)
	}

	// A source built after the write sees them too.
	fresh, err := NewSemanticSource(database, fakeEmbedder{}, pid).vectors()
	if err != nil {
		t.Fatalf("vectors: %v", err)
	}
	freshFiles := map[string]bool{}
	for _, r := range fresh {
		freshFiles[r.FilePath] = true
	}
	if !freshFiles["a.go"] || !freshFiles["b.go"] {
		t.Fatalf("fresh vectors = %+v, want both files after the write", freshFiles)
	}
}
