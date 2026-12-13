package retrieval

import (
	"context"

	"marshal/internal/db"
)

// LexicalSource is a retrieval.Source backed by the FTS5 index over chunks.
type LexicalSource struct {
	db        *db.DB
	projectID int64
}

// NewLexicalSource returns a LexicalSource over a project's chunk index.
func NewLexicalSource(database *db.DB, projectID int64) *LexicalSource {
	return &LexicalSource{db: database, projectID: projectID}
}

// Name identifies the source in the candidates it returns.
func (s *LexicalSource) Name() string { return "lexical" }

// Retrieve answers a query from the lexical index. The score is the negated
// bm25, so higher is better, as in the semantic source.
func (s *LexicalSource) Retrieve(ctx context.Context, q Query) ([]Candidate, error) {
	hits, err := s.db.SearchChunksLexical(s.projectID, q.Text, q.PathPrefix, q.Limit)
	if err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(hits))
	for _, h := range hits {
		out = append(out, Candidate{
			FilePath: h.FilePath, StartLine: h.StartLine, EndLine: h.EndLine,
			Content: h.Content, Score: h.Score, SourceName: "lexical",
		})
	}
	return out, nil
}
