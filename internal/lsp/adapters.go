package lsp

import (
	"context"
	"path/filepath"

	"marshal/internal/db"
)

// SymbolAdapter implements index.LSPSymbols.
type SymbolAdapter struct{ h *Handle }

func NewSymbolAdapter(h *Handle) *SymbolAdapter { return &SymbolAdapter{h: h} }

func (a *SymbolAdapter) DocumentSymbols(ctx context.Context, lang, filePath string, content []byte) ([]db.Symbol, bool) {
	client, ok := a.h.ServerFor(lang)
	if !ok {
		return nil, false
	}
	uri := toFileURI(a.h.Root(), filePath)

	// Coordinate with the workspace: closing a document it holds open desyncs
	// its version counter, so the next didChange arrives against nothing.
	var ws *Workspace
	if m := a.h.Get(); m != nil {
		ws = m.Workspace()
	}
	abs := filePath
	if root := a.h.Root(); root != "" && !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	if abs != "" {
		abs = filepath.Clean(abs)
	}
	var unlock func()
	if ws != nil && abs != "" {
		mu := ws.docLock(abs)
		mu.Lock()
		unlock = mu.Unlock
		defer func() { unlock() }()
	}
	workspaceHolds := ws != nil && abs != "" && ws.DocumentOpen(abs)

	// A document the workspace already holds open must not be opened again:
	// LSP forbids a duplicate didOpen, and it would reset the server's version
	// to 1, desyncing the didChange versions the workspace sends next.
	if !workspaceHolds {
		_ = client.Notify("textDocument/didOpen", map[string]any{
			"textDocument": map[string]any{"uri": uri, "languageId": lang, "version": 1, "text": string(content)},
		})
	}
	raw, err := client.Request(ctx, "textDocument/documentSymbol", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})
	if !workspaceHolds {
		_ = client.Notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri}})
		client.ClearDiagnostics(uri)
	}
	if err != nil {
		return nil, false
	}
	var docs []DocumentSymbol
	if err := jsonUnmarshal(raw, &docs); err != nil || len(docs) == 0 {
		return nil, false
	}
	return MapSymbols(filePath, docs), true
}
