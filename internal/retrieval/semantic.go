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
	cacheN      int    // chunk count the cache was built from
	cacheVecN   int    // model vector count the cache was built from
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
	// The chunk generation alone is not enough to tell the cache it is stale:
	// the indexer writes a file's chunks and then its vectors, so a vector can
	// land for a chunk id the cache has already passed, where LoadVectorsSince
	// can never see it. The model's vector count is the second witness.
	vectorCount, err := s.db.CountModelVectors(s.projectID, model)
	if err != nil {
		return nil, err
	}

	// Full reload on first load or model change.
	//
	// Note: LoadVectorsSince relies on chunks.id being monotonically increasing
	// (enforced by the chunks table's AUTOINCREMENT primary key), so changed
	// files always receive IDs greater than the previous max and the incremental
	// path can safely load only rows with id > cacheGen.
	if !s.cacheLoaded || model != s.cacheModel {
		rows, err := s.db.LoadVectors(s.projectID, model)
		if err != nil {
			return nil, err
		}
		s.cache = rows
		s.cacheN = count
		s.cacheGen = maxID
		s.cacheModel = model
		s.cacheLoaded = true
		s.cacheVecN = len(s.cache)
		return s.cacheCopy(), nil
	}

	// Fast path: nothing changed. Safe only because chunks.id is monotonic
	// (AUTOINCREMENT): if count and maxID both match, no inserts or deletes
	// occurred since the cache was built. The vector count must match too, or
	// a vector written for a chunk the cache already covers would be skipped.
	if count == s.cacheN && maxID == s.cacheGen && vectorCount == s.cacheVecN {
		return s.cacheCopy(), nil
	}

	// A vector that arrived for a chunk the cache already passed is invisible
	// to the incremental load below, so it is answered with a full reload:
	// otherwise the cache would hold the file's chunk without its vector, and
	// the fast path would keep it that way. With no new chunk ids, a changed
	// vector count is exactly that case.
	if maxID <= s.cacheGen && vectorCount != s.cacheVecN {
		rows, err := s.db.LoadVectors(s.projectID, model)
		if err != nil {
			return nil, err
		}
		s.cache = rows
		s.cacheN = count
		s.cacheGen = maxID
		s.cacheVecN = len(s.cache)
		s.cacheModel = model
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
	// The count is the cache's own, not the database's: a chunk whose vector
	// has not been written yet leaves the two unequal, and the next read
	// answers that difference with a full reload.
	s.cacheVecN = len(s.cache)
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
