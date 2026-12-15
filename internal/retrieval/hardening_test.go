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
	// put writes one file's chunk row and then its vector, the way the indexer
	// does in two steps: ReplaceFileChunks, then SetVectors over the ids it
	// stored. A file reaches the semantic source only once both have landed,
	// which is what the readers below must see atomically.
	put := func(file string, vec []float32) {
		putChunks(t, database, pid, file, "h", "m",
			[]db.Chunk{{FilePath: file, FileHash: "h", Kind: "code", StartLine: 1, EndLine: 1, Content: file, TokenCount: 1}},
			[][]float32{vec})
	}
	put("a.go", []float32{1, 0})

	src := NewSemanticSource(database, fakeEmbedder{}, pid)

	// Warm the cache, then add a file while concurrent readers run. A reader
	// must not fail and must not drop the row the cache already holds: the
	// generation the cache stamps counts the rows that have a vector
	// (VectorGeneration), so the state between the two writes is never one a
	// reader stamps over embeddings it has not loaded.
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

	// The new file is visible to the warm cache, and to a source built after
	// the write. Both hold because the generation the cache stamps
	// (VectorGeneration) counts the joined chunk-and-vector rows, so the state
	// between the two writes — a chunk row with no vector yet — does not
	// advance it: a reader that stamps there is not stamped past the file, and
	// the write that lands the vector moves the generation and reloads it,
	// rather than keeping a state it took before that embedding existed.
	srcRows, err := src.vectors()
	if err != nil {
		t.Fatalf("vectors: %v", err)
	}
	coldRows, err := NewSemanticSource(database, fakeEmbedder{}, pid).vectors()
	if err != nil {
		t.Fatalf("vectors: %v", err)
	}
	for _, c := range []struct {
		name string
		rows []db.VectorRow
	}{{"warm", srcRows}, {"cold", coldRows}} {
		files := map[string]bool{}
		for _, r := range c.rows {
			files[r.FilePath] = true
		}
		if !files["a.go"] || !files["b.go"] {
			t.Fatalf("%s vectors = %+v, want both files after the write", c.name, files)
		}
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
