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

// maxChunkID returns the highest chunk id among rows, or floor when rows is
// empty. The cache stamps this rather than the generation it just read: a row
// can land between the generation query and the load, and stamping it as
// loaded would hide it until the next change.
func maxChunkID(rows []db.VectorRow, floor int64) int64 {
	for _, r := range rows {
		if r.ChunkID > floor {
			floor = r.ChunkID
		}
	}
	return floor
}

func (s *SemanticSource) vectors() ([]db.VectorRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// The generation is read under the lock that guards cacheGen/cacheN: two
	// concurrent Retrieve calls must not stamp an older generation over rows a
	// newer load already installed, which would make the fast path skip an
	// incremental reload and serve stale chunks.
	model := s.embedder.Model()
	// The signal counts vectors, not chunks: the indexer writes a file's chunk
	// rows and its vectors in two steps, so a chunk can exist for a moment with
	// no vector. Keyed on the chunk generation, a reader landing in that gap
	// would stamp the new generation while holding no row for the new chunk and
	// never load it, because writing the embedding moves neither the chunk
	// count nor the max chunk id.
	count, maxID, err := s.db.VectorGeneration(s.projectID, model)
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
		s.cacheN = len(rows)
		s.cacheGen = maxChunkID(rows, 0)
		s.cacheModel = model
		s.cacheLoaded = true
		return s.cacheCopy(), nil
	}

	// Fast path: nothing changed. Safe only because chunks.id is monotonic
	// (AUTOINCREMENT): if count and maxID both match, no inserts or deletes
	// occurred since the cache was built.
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

	// The since-query only returns rows above the high-water mark, so a vector
	// written for an older chunk id — LoadVectorsSince's documented blind spot —
	// can leave the cache short of the database's count. Reload in full rather
	// than re-running the incremental path on every call.
	if len(s.cache) != count {
		rows, err := s.db.LoadVectors(s.projectID, model)
		if err != nil {
			return nil, err
		}
		s.cache = rows
	}

	// Stamp what the cache now holds. The generation read above can already be
	// behind a row that landed while this load ran; stamping that row as loaded
	// would hide it until the next change.
	s.cacheN = len(s.cache)
	s.cacheGen = maxChunkID(s.cache, s.cacheGen)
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
