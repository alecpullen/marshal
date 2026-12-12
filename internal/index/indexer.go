package index

import (
	"context"
	"fmt"
	"sort"

	"marshal/internal/db"
	"marshal/internal/llm/embedding"
	"marshal/internal/repo"
)

// maxBatchInputs caps how many chunk contents one Embed call carries. It is
// applied across files, so a single call serves many files.
const maxBatchInputs = 64

// Stats holds the result counters from a Reindex call.
type Stats struct {
	// FilesEmbedded counts files whose vectors were written. It stays zero for
	// a project with no embedder.
	FilesEmbedded int
	// ChunksWritten counts chunk rows written, embedder or not.
	ChunksWritten int
	// FilesSkipped counts files whose chunk rows were left untouched because
	// their stored hash was current.
	FilesSkipped int
	// FilesPurged counts files deleted because they are no longer scanned.
	FilesPurged int
	// Warnings collects per-file failures, which do not abort the pass.
	Warnings []string
}

// Indexer incrementally writes chunk rows and, when an embedder is configured,
// their vectors as an overlay.
type Indexer struct {
	db         *db.DB
	embedder   embedding.Embedder
	onProgress func(message string)
}

// NewIndexer creates an Indexer. A nil embedder indexes chunks only.
func NewIndexer(database *db.DB, e embedding.Embedder) *Indexer {
	return &Indexer{db: database, embedder: e}
}

// Reindex runs one incremental pass over a project's chunks in two phases. The
// chunk phase writes chunk rows and their lexical index entries for every
// scanned file whose hash changed, whether or not an embedder is configured.
// The vector phase, which runs only with an embedder, writes vectors for the
// files whose stored vector model differs from the embedder's, reading chunk
// contents back from the database so a model change re-embeds without
// re-chunking.
//
// The phases fail independently: a per-file failure is recorded in
// Stats.Warnings and the pass continues, because a chunk write and a vector
// write each leave the other phase's work intact.
func (ix *Indexer) Reindex(ctx context.Context, projectID int64, scanned []repo.ScannedFile, symbolsByFile map[string][]db.Symbol) (Stats, error) {
	var st Stats

	state, err := ix.db.ChunkFileStates(projectID)
	if err != nil {
		return st, err
	}

	// Chunk phase: every scanned file, embedder or not.
	seen := map[string]bool{}
	for _, sf := range scanned {
		// The path was present in the scan even if its content could not be
		// read: mark it seen before skipping, so a transient read error does
		// not make the purge pass below treat the file as deleted (AUD-11).
		seen[sf.Path] = true
		// A file whose content the scan chose not to retain is still present:
		// it must keep its existing chunks rather than be treated as
		// changed-and-empty, which is what the purge below would otherwise do.
		if sf.ReadErr != nil || sf.ContentOmitted {
			continue
		}
		if err := ctx.Err(); err != nil {
			return st, err
		}
		prev, ok := state[sf.Path]
		if ok && prev.FileHash == sf.Hash {
			st.FilesSkipped++
			continue
		}
		chunks := Chunk(sf, symbolsByFile[sf.Path])
		if len(chunks) == 0 {
			if ok {
				if err := ix.db.DeleteFileChunks(projectID, sf.Path); err != nil {
					st.Warnings = append(st.Warnings, fmt.Sprintf("chunks %s: %v", sf.Path, err))
				}
			}
			continue
		}
		if err := ix.db.ReplaceFileChunks(projectID, sf.Path, sf.Hash, chunks); err != nil {
			// ReplaceFileChunks is one transaction, so a failed write leaves
			// the file's previous chunks in place.
			st.Warnings = append(st.Warnings, fmt.Sprintf("chunks %s: %v", sf.Path, err))
			continue
		}
		st.ChunksWritten += len(chunks)
	}

	for path := range state {
		if seen[path] {
			continue
		}
		if err := ix.db.DeleteFileChunks(projectID, path); err != nil {
			st.Warnings = append(st.Warnings, fmt.Sprintf("purge %s: %v", path, err))
			continue
		}
		st.FilesPurged++
	}

	if ix.embedder == nil {
		return st, nil
	}
	if err := ix.vectorPhase(ctx, projectID, &st); err != nil {
		return st, err
	}
	return st, nil
}

// vectorPhase embeds the chunk rows of every file whose stored vector model is
// not the active embedder's, and writes those vectors in place. It reads the
// chunk contents back from the database rather than reusing the chunker's
// in-memory output, so a file whose chunks were already current is embedded
// from exactly the rows stored.
func (ix *Indexer) vectorPhase(ctx context.Context, projectID int64, st *Stats) error {
	model := ix.embedder.Model()

	// Re-read the state after the chunk phase: a file whose chunks were just
	// rewritten has new chunk rows and no vectors, so it reads an empty model.
	state, err := ix.db.ChunkFileStates(projectID)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(state))
	for path, s := range state {
		// One test covers a just-rewritten file (empty model), an older
		// model's vectors, and a file that never had vectors.
		if s.Model == model {
			continue
		}
		paths = append(paths, path)
	}
	// Sorted so the batching, and therefore the failure point, is stable.
	sort.Strings(paths)

	type target struct {
		path      string
		ids       []int64
		vectors   [][]float32
		remaining int
	}
	type ref struct {
		target  int
		chunk   int
		content string
	}
	var targets []target
	var refs []ref
	for _, path := range paths {
		rows, err := ix.db.FileChunkRows(projectID, path)
		if err != nil {
			st.Warnings = append(st.Warnings, fmt.Sprintf("vectors %s: %v", path, err))
			continue
		}
		if len(rows) == 0 {
			continue
		}
		idx := len(targets)
		t := target{
			path:      path,
			ids:       make([]int64, len(rows)),
			vectors:   make([][]float32, len(rows)),
			remaining: len(rows),
		}
		for i, r := range rows {
			t.ids[i] = r.ID
			refs = append(refs, ref{target: idx, chunk: i, content: r.Content})
		}
		targets = append(targets, t)
	}

	for start := 0; start < len(refs); start += maxBatchInputs {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := start + maxBatchInputs
		if end > len(refs) {
			end = len(refs)
		}
		batch := refs[start:end]
		texts := make([]string, len(batch))
		for i, r := range batch {
			texts[i] = r.content
		}
		vecs, err := ix.embedder.Embed(ctx, texts)
		if err != nil {
			// An embedder that is down fails every batch, so this ends the
			// vector phase. The chunk phase's work is already committed, so
			// the lexical index is intact and the next pass retries.
			st.Warnings = append(st.Warnings, "embedding: "+err.Error())
			return nil
		}
		if len(vecs) != len(batch) {
			st.Warnings = append(st.Warnings, fmt.Sprintf("embedding: %d vectors for %d inputs", len(vecs), len(batch)))
			return nil
		}
		for i, r := range batch {
			targets[r.target].vectors[r.chunk] = vecs[i]
		}
		if ix.onProgress != nil {
			ix.onProgress(fmt.Sprintf("embedded batch %d/%d chunks", end, len(refs)))
		}
		// Persist each file as soon as all of its chunks have been embedded,
		// so a later batch failure does not discard earlier successful work.
		for _, r := range batch {
			t := &targets[r.target]
			t.remaining--
			if t.remaining > 0 {
				continue
			}
			if err := ix.db.SetVectors(projectID, model, t.ids, t.vectors); err != nil {
				st.Warnings = append(st.Warnings, fmt.Sprintf("vectors %s: %v", t.path, err))
				continue
			}
			st.FilesEmbedded++
			if ix.onProgress != nil {
				ix.onProgress(fmt.Sprintf("embedded %s (%d chunks)", t.path, len(t.ids)))
			}
		}
	}
	return nil
}
