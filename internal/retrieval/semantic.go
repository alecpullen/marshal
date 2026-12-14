package retrieval

import (
	"context"
	"sort"
	"strings"
	"sync"

	"marshal/internal/db"
	"marshal/internal/llm/embedding"
)

type SemanticSource struct {
	db        *db.DB
	projectID int64

	mu          sync.Mutex
	cache       []db.VectorRow
	cacheGen    int64  // maxID last loaded
	cacheN      int    // count last loaded
	cacheVecs   int    // vectors the model had when the cache was built
	cacheModel  string // embedder model when cache was built
	cacheLoaded bool   // true once cache has been populated (even if empty)
	embedder    embedding.Embedder
}

func NewSemanticSource(database *db.DB, e embedding.Embedder, projectID int64) *SemanticSource {
	return &SemanticSource{db: database, embedder: e, projectID: projectID}
}

// setEmbedder swaps the active embedder. It must only be used from tests.
func (s *SemanticSource) setEmbedder(e embedding.Embedder) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.embedder = e
}

// embedderLocked returns the current embedder under lock. Callers that need
// to call Embed on it may do so after releasing the lock; the embedder
// implementation itself is assumed to be safe for concurrent use.
func (s *SemanticSource) embedderLocked() embedding.Embedder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.embedder
}

func (s *SemanticSource) Name() string { return "semantic" }

// cacheCopy returns a defensive copy of the cached vectors.
func (s *SemanticSource) cacheCopy() []db.VectorRow {
	return append([]db.VectorRow(nil), s.cache...)
}

func (s *SemanticSource) vectors() ([]db.VectorRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The generation is read under the lock that guards cacheGen/cacheN: two
	// concurrent Retrieve calls must not stamp an older generation over rows a
	// newer load already installed, which would make the fast path skip an
	// incremental reload and serve stale chunks.
	count, maxID, err := s.db.ChunkGeneration(s.projectID)
	if err != nil {
		return nil, err
	}

	model := s.embedder.Model()

	// The chunk generation does not move when vectors are written for chunk ids
	// that already exist: the indexer writes a file's chunks and then their
	// vectors, so a reader can stamp the cache between the two writes. How many
	// vectors the model has is the signal for that second step, and the cache
	// keys on it too.
	vecs, err := s.db.CountModelVectors(s.projectID, model)
	if err != nil {
		return nil, err
	}

	// Full reload on first load, on a model change, or when the model's vector
	// count moves.
	//
	// Note: LoadVectorsSince relies on chunks.id being monotonically increasing
	// (enforced by the chunks table's AUTOINCREMENT primary key), so changed
	// files always receive IDs greater than the previous max and the incremental
	// path can safely load only rows with id > cacheGen. An embedding written for
	// a chunk id at or below cacheGen is exactly what that rule excludes, so a
	// vector-only write must take the full path rather than the incremental one.
	if !s.cacheLoaded || model != s.cacheModel || vecs != s.cacheVecs {
		rows, err := s.db.LoadVectors(s.projectID, model)
		if err != nil {
			return nil, err
		}
		s.cache = rows
		s.cacheN = count
		s.cacheGen = maxID
		s.cacheVecs = vecs
		s.cacheModel = model
		s.cacheLoaded = true
		return s.cacheCopy(), nil
	}

	// Fast path: nothing changed. Safe only because chunks.id is monotonic
	// (AUTOINCREMENT): if count and maxID both match, no inserts or deletes
	// occurred since the cache was built, and a matching vector count rules out
	// a vector written for a chunk that was already there.
	if count == s.cacheN && maxID == s.cacheGen {
		return s.cacheCopy(), nil
	}

	// Incremental: load only new/changed vectors.
	newRows, err := s.db.LoadVectorsSince(s.projectID, model, s.cacheGen)
	if err != nil {
		return nil, err
	}

	// Identify files affected by new/changed chunks.
	affected := map[string]bool{}
	for _, r := range newRows {
		affected[r.FilePath] = true
	}

	// Remove old cache entries for affected files (ReplaceFileChunks re-inserts).
	filtered := s.cache[:0]
	for _, r := range s.cache {
		if !affected[r.FilePath] {
			filtered = append(filtered, r)
		}
	}

	// Always prune entries for files that no longer have any chunks in the DB.
	// The count heuristic alone is not enough: a deletion of one file combined
	// with an insertion of another can leave the total count unchanged while
	// the deleted file's rows stay in the cache.
	currentFiles, err := s.db.CurrentChunkFiles(s.projectID, model)
	if err != nil {
		return nil, err
	}
	pruned := filtered[:0]
	for _, r := range filtered {
		if currentFiles[r.FilePath] {
			pruned = append(pruned, r)
		}
	}
	filtered = pruned

	// Append new rows.
	s.cache = append(filtered, newRows...)
	s.cacheN = count
	s.cacheGen = maxID
	s.cacheModel = model
	return s.cacheCopy(), nil
}

func (s *SemanticSource) Retrieve(ctx context.Context, q Query) ([]Candidate, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	embedder := s.embedderLocked()
	qv, err := embedder.Embed(ctx, []string{q.Text})
	if err != nil {
		return nil, err
	}
	if len(qv) != 1 {
		return nil, nil
	}
	rows, err := s.vectors()
	if err != nil {
		return nil, err
	}
	cands := make([]Candidate, 0, len(rows))
	for _, r := range rows {
		if q.PathPrefix != "" && !strings.HasPrefix(r.FilePath, q.PathPrefix) {
			continue
		}
		cands = append(cands, Candidate{
			FilePath: r.FilePath, StartLine: r.StartLine, EndLine: r.EndLine,
			Content: r.Content, Score: cosine(qv[0], r.Vector), SourceName: "semantic",
		})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	if len(cands) > limit {
		cands = cands[:limit]
	}
	return cands, nil
}
