package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"marshal/internal/llm/embedding"
	"marshal/internal/llm/routing"
	"marshal/internal/retrieval"
	"marshal/internal/tools/registry"
)

type codebaseSearchArgs struct {
	Query string `json:"query"`
	Limit int    `json:"limit"`
	Path  string `json:"path"`
}

func (t *toolSet) codebaseSearchTool() registry.Tool {
	tool := registry.Tool{
		Name:        "codebase_search",
		Description: "Search the indexed codebase by concept — semantically when an embedding model is configured, lexically otherwise. For literal strings use repo.search; this is for concepts.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"},"path":{"type":"string"}},"required":["query"],"additionalProperties":false}`),
		Risk:        registry.RiskReadOnly,
	}
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[codebaseSearchArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		// No chunk rows means there is nothing to search either way. Chunks are
		// written with or without an embedder, so this means the indexer has
		// not run yet, not that semantic search is off.
		if count, _, err := t.db.ChunkGeneration(t.projectID); err == nil && count == 0 {
			return registry.ToolResult{Summary: "no index",
				Content: "No index yet — the background indexer builds it."}, nil
		}

		query := retrieval.Query{Text: args.Query, Limit: args.Limit, PathPrefix: args.Path}

		// The semantic attempt names why it could not answer, so the lexical
		// result can say so.
		embedder, semanticErr := t.searchEmbedder()
		if embedder != nil {
			hits, err := retrieval.NewSemanticSource(t.db, embedder, t.projectID).Retrieve(ctx, query)
			switch {
			case err != nil:
				// Backend down, timeout, dimension mismatch: lexical answers.
				semanticErr = err.Error()
			case len(hits) > 0:
				return searchResult(hits, "semantic", ""), nil
			default:
				// Zero hits is only authoritative when the project actually
				// holds vectors for the active model. If it holds none,
				// semantic had nothing to search and lexical answers instead.
				if n, err := t.db.CountModelVectors(t.projectID, embedder.Model()); err == nil && n > 0 {
					return registry.ToolResult{Summary: "no matches",
						Content: "No semantic matches for that query."}, nil
				}
			}
		}

		hits, err := retrieval.NewLexicalSource(t.db, t.projectID).Retrieve(ctx, query)
		if err != nil {
			// A lexical failure is a real error: it is not a fallback.
			return registry.ToolResult{}, err
		}
		return searchResult(hits, "lexical", semanticErr), nil
	}
	return tool
}

// searchEmbedder resolves the embedder for one search. A nil embedder means
// the query goes the lexical way; the returned message names why, when the
// reason is worth reporting.
func (t *toolSet) searchEmbedder() (embedding.Embedder, string) {
	var (
		embedder embedding.Embedder
		err      error
	)
	if t.resolveEmbedder != nil {
		embedder, err = t.resolveEmbedder()
	} else {
		err = routing.ErrEmbeddingNotConfigured
	}
	if err == nil && embedder != nil {
		return embedder, ""
	}
	if err != nil && !errors.Is(err, routing.ErrEmbeddingNotConfigured) {
		return nil, err.Error()
	}
	// Not configured is the ordinary lexical case, not a failure to report.
	return nil, ""
}

// searchResult renders candidates and names the source that produced them.
// semanticErr is non-empty when semantic was attempted and failed, in which
// case the content says why the hits are lexical.
func searchResult(hits []retrieval.Candidate, source, semanticErr string) registry.ToolResult {
	if len(hits) == 0 {
		content := "No " + source + " matches for that query."
		if semanticErr != "" {
			content = "Semantic search was unavailable (" + semanticErr + ").\n\n" + content
		}
		return registry.ToolResult{Summary: "no matches", Content: content}
	}
	var b strings.Builder
	if semanticErr != "" {
		fmt.Fprintf(&b, "Semantic search was unavailable (%s); these are lexical matches.\n\n", semanticErr)
	}
	for _, h := range hits {
		fmt.Fprintf(&b, "`%s:%d-%d` (score %.2f)\n%s\n\n", h.FilePath, h.StartLine, h.EndLine, h.Score, h.Content)
	}
	return registry.ToolResult{
		Summary: fmt.Sprintf("%d matches (%s)", len(hits), source),
		Content: strings.TrimSpace(b.String()),
	}
}
