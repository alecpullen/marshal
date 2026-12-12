package app

import (
	"errors"
	"fmt"

	"marshal/internal/app/config"
	"marshal/internal/llm/routing"
)

// embeddingStartupWarning classifies why semantic indexing cannot resolve
// its embedding route and returns a user-facing hint, or ok=false when no
// hint is needed (embeddings disabled, or the route resolves cleanly).
//
// The startup path previously reported "no embedding model is configured"
// for EVERY ResolveEmbedding failure. That masked a real regression class:
// [indexing] embedding_model keeps its reference while the [providers] entry
// it needs is missing — the router answers ErrUnknownProvider, which is a
// different problem from nothing being set at all. The classification mirrors
// the router's error taxonomy so each failure points the user at the actual
// fix.
func embeddingStartupWarning(cfg config.Config) (string, bool) {
	if !cfg.Indexing.UseEmbeddings {
		return "", false
	}
	_, err := routing.NewStaticRouter(cfg.RoutingConfig()).ResolveEmbedding()
	if err == nil {
		return "", false
	}
	// Every branch says code search still works: the lexical index answers
	// whether or not an embedding route resolves, so this is a ranking
	// downgrade, not a broken tool.
	const lexicalNote = " Code search works without it, using lexical matching."
	switch {
	case errors.Is(err, routing.ErrEmbeddingNotConfigured):
		return "Semantic search is enabled (indexing.use_embeddings) but no embedding model is configured. " +
			"Set one with: [indexing] embedding_model = '<provider>/<model>' — or via /settings → Indexing." +
			lexicalNote, true
	case errors.Is(err, routing.ErrUnknownProvider):
		return fmt.Sprintf("Semantic search is enabled (indexing.use_embeddings), but its embedding model cannot be resolved: %v. "+
			"A model reference is set, but the provider it names is missing from [providers]. "+
			"Re-add the provider (e.g. via /connect or /settings → Indexing), or clear indexing.embedding_model.%s", err, lexicalNote), true
	case errors.Is(err, routing.ErrRemoteProviderBlocked):
		return fmt.Sprintf("Semantic search is enabled (indexing.use_embeddings), but its embedding model is remote and blocked: %v. "+
			"Allow it with privacy.remote_providers_allowed = true (via /settings → Privacy), or point indexing.embedding_model at a local model.%s", err, lexicalNote), true
	default:
		return fmt.Sprintf("Semantic search is enabled (indexing.use_embeddings), but the embedding route could not be resolved: %v.%s", err, lexicalNote), true
	}
}
