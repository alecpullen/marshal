package db

import (
	"fmt"
	"strings"
	"unicode"
)

// LexicalHit is one chunk matched by a lexical search.
type LexicalHit struct {
	FilePath  string
	StartLine int
	EndLine   int
	Content   string
	Score     float64 // negated bm25: higher is better
}

// lexicalStopwords are dropped from a natural-language query before it
// reaches FTS5. The list is deliberately small: over-filtering removes
// meaningful code words.
var lexicalStopwords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true,
	"of": true, "to": true, "in": true, "is": true, "are": true,
	"was": true, "were": true, "be": true, "how": true, "what": true,
	"where": true, "which": true, "who": true, "why": true, "do": true,
	"does": true, "did": true, "i": true, "we": true, "you": true,
	"it": true, "this": true, "that": true, "with": true, "for": true,
	"on": true, "at": true, "by": true, "from": true, "as": true,
	"if": true, "then": true, "than": true, "so": true, "but": true,
	"not": true, "no": true, "my": true, "our": true, "your": true,
	"their": true,
}

// deriveSearchText returns the text indexed for a chunk: its content plus the
// split forms of the camelCase identifiers it contains, so a query for
// "resolve embedding" matches "ResolveEmbedding". The unicode61 tokenizer
// splits on non-alphanumerics but not on case boundaries, so the split forms
// are added here rather than in the tokenizer.
func deriveSearchText(content string) string {
	var extra []string
	for _, word := range identifierWords(content) {
		parts := splitIdentifier(word)
		if len(parts) < 2 {
			continue
		}
		extra = append(extra, parts...)
	}
	if len(extra) == 0 {
		return content
	}
	return content + " " + strings.Join(extra, " ")
}

// identifierWords returns the identifier-like runs in text: letters, digits
// and underscores, keeping only those that contain a letter.
func identifierWords(text string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		word := cur.String()
		cur.Reset()
		if strings.ContainsFunc(word, unicode.IsLetter) {
			out = append(out, word)
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			cur.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return out
}

// splitIdentifier splits a camelCase or PascalCase identifier into its words:
// "ResolveEmbedding" becomes ["Resolve", "Embedding"] and "HTTPClient" becomes
// ["HTTP", "Client"].
func splitIdentifier(id string) []string {
	runes := []rune(id)
	var parts []string
	start := 0
	for i := 1; i < len(runes); i++ {
		cur, prev := runes[i], runes[i-1]
		if !unicode.IsUpper(cur) {
			continue
		}
		if unicode.IsLower(prev) || unicode.IsDigit(prev) {
			parts = append(parts, string(runes[start:i]))
			start = i
			continue
		}
		// An uppercase run followed by a lowercase letter ends a word:
		// HTTPClient is HTTP plus Client.
		if i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
			parts = append(parts, string(runes[start:i]))
			start = i
		}
	}
	return append(parts, string(runes[start:]))
}

// lexicalTerms reduces a natural-language query to FTS5 terms: lowercased
// alphanumeric runs, with stopwords and one-character tokens removed.
func lexicalTerms(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	var terms []string
	seen := map[string]bool{}
	for _, f := range fields {
		if len(f) < 2 || lexicalStopwords[f] || seen[f] {
			continue
		}
		seen[f] = true
		terms = append(terms, f)
	}
	return terms
}

// lexicalMatchExpr builds an FTS5 MATCH expression over terms joined by op
// ("AND" or "OR"). Terms are quoted so FTS5 treats them literally. A term is
// an alphanumeric run, so it can never contain a quote itself.
func lexicalMatchExpr(terms []string, op string) string {
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		quoted = append(quoted, `"`+t+`"`)
	}
	return strings.Join(quoted, " "+op+" ")
}

// SearchChunksLexical searches a project's chunk index with FTS5 bm25.
func (db *DB) SearchChunksLexical(projectID int64, query, pathPrefix string, limit int) ([]LexicalHit, error) {
	if limit <= 0 {
		limit = 10
	}
	terms := lexicalTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	hits, err := db.searchChunkText(projectID, terms, "AND", pathPrefix, limit)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 && len(terms) > 1 {
		hits, err = db.searchChunkText(projectID, terms, "OR", pathPrefix, limit)
		if err != nil {
			return nil, err
		}
	}
	return hits, nil
}

// searchChunkText runs one FTS5 pass over a project's chunks.
func (db *DB) searchChunkText(projectID int64, terms []string, op, pathPrefix string, limit int) ([]LexicalHit, error) {
	query := `SELECT c.file_path, c.start_line, c.end_line, c.content, bm25(chunk_fts)
                    FROM chunk_fts JOIN chunks c ON c.id = chunk_fts.rowid
                   WHERE chunk_fts MATCH ? AND c.project_id = ?`
	args := []any{lexicalMatchExpr(terms, op), projectID}
	if pathPrefix != "" {
		// A prefix test, not LIKE: a path containing % or _ must not
		// widen the filter.
		query += ` AND instr(c.file_path, ?) = 1`
		args = append(args, pathPrefix)
	}
	query += ` ORDER BY bm25(chunk_fts) LIMIT ?`
	args = append(args, limit)
	rows, err := db.sqlDB.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("search chunk text: %w", err)
	}
	defer rows.Close()
	var hits []LexicalHit
	for rows.Next() {
		var h LexicalHit
		var score float64
		if err := rows.Scan(&h.FilePath, &h.StartLine, &h.EndLine, &h.Content, &score); err != nil {
			return nil, fmt.Errorf("scan lexical hit: %w", err)
		}
		// bm25 is negative and lower is better; the score convention is
		// higher is better.
		h.Score = -score
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lexical hits: %w", err)
	}
	return hits, nil
}
