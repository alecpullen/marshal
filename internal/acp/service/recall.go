package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/db"
	"marshal/internal/recall"
)

// Recall searches the active project's live transcripts and archived generations
// for one literal phrase. It never calls a model or embedding.
func (s *Session) Recall(ctx context.Context, query, cursor string) (acpwire.RecallResult, error) {
	return SearchProjectRecall(ctx, s.state.DB(), s.projectID, query, cursor)
}

// SearchProjectRecall searches the readable project corpora and reports partial
// coverage or an error when neither answers. It never calls a model or
// embedding.
func SearchProjectRecall(ctx context.Context, database *db.DB, projectID int64, query, cursor string) (acpwire.RecallResult, error) {
	phrase := strings.TrimSpace(query)
	if phrase == "" {
		return acpwire.RecallResult{}, recall.ErrEmptyQuery
	}
	var result acpwire.RecallResult
	if database == nil || projectID == 0 {
		return acpwire.RecallResult{}, fmt.Errorf("recall unavailable: live, archived")
	}

	liveTurns, liveErr := recallLiveTurns(database, projectID, phrase)
	if liveErr != nil {
		result.Unavailable = append(result.Unavailable, "live")
	}
	archivedTurns, archivedErr := recallArchivedTurns(database, projectID, phrase)
	if archivedErr != nil {
		result.Unavailable = append(result.Unavailable, "archived")
	}
	if liveErr != nil && archivedErr != nil {
		return acpwire.RecallResult{}, fmt.Errorf("recall unavailable: live, archived")
	}

	ranked := recall.Rank(recall.Dedupe(liveTurns, archivedTurns), phrase)
	result.Total = len(ranked)

	remaining := recall.After(ranked, cursor)
	page := remaining
	if len(page) > recall.PageSize {
		page = page[:recall.PageSize]
	}
	for _, t := range page {
		snippet, ok := recall.Snippet(t.Content, phrase)
		if !ok {
			continue
		}
		result.Hits = append(result.Hits, acpwire.RecallHit{
			Ref: recallRefOf(t),
			Snippet: acpwire.RecallSnippet{
				Before:        snippet.Before,
				Match:         snippet.Match,
				After:         snippet.After,
				OmittedBefore: snippet.OmittedBefore,
				OmittedAfter:  snippet.OmittedAfter,
			},
			Score: recall.Score(t.Content, phrase),
		})
	}
	if len(remaining) > len(page) {
		result.NextCursor = recall.Cursor(ranked, page)
	}
	refs := make([]*acpwire.RecallRef, 0, len(result.Hits))
	for i := range result.Hits {
		refs = append(refs, &result.Hits[i].Ref)
	}
	recallFillTitles(database, projectID, refs)
	return result, nil
}

// recallFillTitles names each ref's conversation from its session row. A
// failed read leaves the titles empty and does not fail the search.
func recallFillTitles(database *db.DB, projectID int64, refs []*acpwire.RecallRef) {
	if database == nil || len(refs) == 0 {
		return
	}
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		ids = append(ids, ref.SessionID)
	}
	titles, err := database.SessionTitles(projectID, ids)
	if err != nil {
		return
	}
	for _, ref := range refs {
		ref.Title = titles[ref.SessionID]
	}
}

// recallLiveTurns reads the project's eligible live turns that contain phrase.
func recallLiveTurns(database *db.DB, projectID int64, phrase string) ([]recall.Turn, error) {
	hits, err := database.RecallLiveTurns(projectID)
	if err != nil {
		return nil, err
	}
	var out []recall.Turn
	for _, h := range hits {
		t := recall.Turn{
			SessionID: h.SessionID,
			MessageID: h.MessageID,
			Role:      h.Role,
			Content:   h.Content,
			CreatedAt: h.CreatedAt,
			Live:      true,
		}
		if recall.Score(t.Content, phrase) > 0 {
			out = append(out, t)
		}
	}
	return out, nil
}

// recallArchivedTurns reads the project's eligible archived turns that
// contain phrase, resolving each generation whose FTS hit the phrase.
func recallArchivedTurns(database *db.DB, projectID int64, phrase string) ([]recall.Turn, error) {
	hits, err := database.RecallArchivedPhrase(projectID, phrase, 200)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []recall.Turn
	for _, h := range hits {
		if seen[h.GenerationID] {
			continue
		}
		seen[h.GenerationID] = true
		turns, err := database.RecallGenerationTurns(h.GenerationID)
		if err != nil {
			return nil, err
		}
		for _, t := range recallEligibleArchived(h.SessionID, h.GenerationSeq, turns) {
			t.Ref.GenerationID = h.GenerationID
			turn := recall.Turn{
				SessionID:     t.Ref.SessionID,
				GenerationID:  h.GenerationID,
				GenerationSeq: t.Ref.GenerationSeq,
				TurnSeq:       t.Ref.TurnSeq,
				Role:          t.Ref.Role,
				Content:       t.Content,
				CreatedAt:     recallTime(t.Ref.CreatedAt),
				Live:          false,
			}
			if recall.Score(turn.Content, phrase) > 0 {
				out = append(out, turn)
			}
		}
	}
	return out, nil
}

// RecallContext returns the matching turn with one eligible preceding and
// following turn of the same session and generation, or five more with
// loadMore ("before" or "after"). A source that no longer resolves is refused
// with recall.ErrSourceUnavailable.
func (s *Session) RecallContext(ctx context.Context, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error) {
	resp, err := ReadProjectRecallContext(ctx, s.state.DB(), s.projectID, ref, loadMore)
	if err != nil {
		// The session-scoped flow keeps its prior caller-facing behavior: a
		// source that cannot be resolved reads as unavailable.
		return acpwire.RecallContext{}, recall.ErrSourceUnavailable
	}
	return resp, nil
}

// ReadProjectRecallContext opens one exact eligible source and bounded neighbors;
// a missing identity is unavailable, and storage failures are errors.
func ReadProjectRecallContext(ctx context.Context, database *db.DB, projectID int64, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error) {
	if database == nil || projectID == 0 {
		return acpwire.RecallContext{}, recall.ErrSourceUnavailable
	}
	turns, index, err := recallListing(database, projectID, ref)
	if err != nil {
		return acpwire.RecallContext{}, err
	}
	resp := acpwire.RecallContext{Ref: recallRefOf(turns[index])}
	switch loadMore {
	case "before":
		start := index - recall.ChunkSize
		if start < 0 {
			start = 0
		}
		for _, t := range turns[start:index] {
			resp.Turns = append(resp.Turns, recallWireTurn(t, false))
		}
		resp.MoreBefore = start > 0
		resp.MoreAfter = index < len(turns)-1
		recallFillContextTitles(database, projectID, &resp)
		return resp, nil
	case "after":
		end := index + 1 + recall.ChunkSize
		if end > len(turns) {
			end = len(turns)
		}
		for _, t := range turns[index+1 : end] {
			resp.Turns = append(resp.Turns, recallWireTurn(t, false))
		}
		resp.MoreBefore = index > 0
		resp.MoreAfter = end < len(turns)
		recallFillContextTitles(database, projectID, &resp)
		return resp, nil
	}
	if index > 0 {
		resp.Turns = append(resp.Turns, recallWireTurn(turns[index-1], false))
	}
	resp.Turns = append(resp.Turns, recallWireTurn(turns[index], true))
	if index+1 < len(turns) {
		resp.Turns = append(resp.Turns, recallWireTurn(turns[index+1], false))
	}
	resp.MoreBefore = index > 1
	resp.MoreAfter = index+2 < len(turns)
	recallFillContextTitles(database, projectID, &resp)
	return resp, nil
}

// recallFillContextTitles names the context's turns from the sessions table in
// one read. A failed read leaves the titles empty and does not fail the answer.
func recallFillContextTitles(database *db.DB, projectID int64, resp *acpwire.RecallContext) {
	refs := make([]*acpwire.RecallRef, 0, len(resp.Turns)+1)
	refs = append(refs, &resp.Ref)
	for i := range resp.Turns {
		refs = append(refs, &resp.Turns[i].Ref)
	}
	recallFillTitles(database, projectID, refs)
}

// RecallQuote re-resolves every ref and returns the client's existing draft
// with the cited quote appended, capped at recall.QuoteMax bytes of turn text.
func (s *Session) RecallQuote(ctx context.Context, refs []acpwire.RecallRef, existingDraft string) (acpwire.RecallQuoteResult, error) {
	database := s.state.DB()
	if database == nil || s.projectID == 0 {
		return acpwire.RecallQuoteResult{}, recall.ErrSourceUnavailable
	}
	selected := make([]recall.Turn, 0, len(refs))
	for _, ref := range refs {
		turns, index, err := recallListing(database, s.projectID, ref)
		if err != nil {
			return acpwire.RecallQuoteResult{}, recall.ErrSourceUnavailable
		}
		selected = append(selected, turns[index])
	}
	text, truncated, omitted, err := recall.Quote(selected, existingDraft)
	if err != nil {
		return acpwire.RecallQuoteResult{}, err
	}
	return acpwire.RecallQuoteResult{Text: text, Truncated: truncated, Omitted: omitted}, nil
}

// recallListing resolves an exact identity inside the project or returns a
// source-unavailable sentinel. Storage errors travel separately.
//
// It returns the eligible turns of ref's corpus (the live transcript of ref's
// session, or ref's archived generation) in order, and the index of ref within
// it. Every lookup is scoped to the project's sessions, so another project's or
// a deleted source resolves to recall.ErrSourceUnavailable.
func recallListing(database *db.DB, projectID int64, ref acpwire.RecallRef) ([]recall.Turn, int, error) {
	// Title is display only: a ref returning from a client may carry an old
	// or no title, and it never takes part in resolving the turn.
	ref.Title = ""
	sessions, err := database.RecallProjectSessionIDs(projectID)
	if err != nil {
		return nil, 0, err
	}
	if !slices.Contains(sessions, ref.SessionID) {
		return nil, 0, recall.ErrSourceUnavailable
	}
	if ref.Live {
		hits, err := database.RecallLiveTurns(projectID)
		if err != nil {
			return nil, 0, err
		}
		var turns []recall.Turn
		index := -1
		for _, h := range hits {
			if h.SessionID != ref.SessionID {
				continue
			}
			turns = append(turns, recall.Turn{
				SessionID: h.SessionID,
				MessageID: h.MessageID,
				Role:      h.Role,
				Content:   h.Content,
				CreatedAt: h.CreatedAt,
				Live:      true,
			})
			if h.MessageID == ref.MessageID && h.Role == ref.Role {
				index = len(turns) - 1
			}
		}
		if index < 0 {
			return nil, 0, recall.ErrSourceUnavailable
		}
		return turns, index, nil
	}

	gens, err := database.GenerationsForSession(ref.SessionID)
	if err != nil {
		return nil, 0, err
	}
	foundGen := false
	for _, g := range gens {
		if g.ID == ref.GenerationID && g.Seq == ref.GenerationSeq {
			foundGen = true
			break
		}
	}
	if !foundGen {
		return nil, 0, recall.ErrSourceUnavailable
	}
	archived, err := database.RecallGenerationTurns(ref.GenerationID)
	if err != nil {
		return nil, 0, err
	}
	var turns []recall.Turn
	index := -1
	for _, t := range recallEligibleArchived(ref.SessionID, ref.GenerationSeq, archived) {
		t.Ref.GenerationID = ref.GenerationID
		turns = append(turns, recall.Turn{
			SessionID:     ref.SessionID,
			GenerationID:  ref.GenerationID,
			GenerationSeq: ref.GenerationSeq,
			TurnSeq:       t.Ref.TurnSeq,
			Role:          t.Ref.Role,
			Content:       t.Content,
			CreatedAt:     recallTime(t.Ref.CreatedAt),
			Live:          false,
		})
		if t.Ref.TurnSeq == ref.TurnSeq && t.Ref.Role == ref.Role {
			index = len(turns) - 1
		}
	}
	if index < 0 {
		return nil, 0, recall.ErrSourceUnavailable
	}
	return turns, index, nil
}

// The compaction rebuild's leading block: a copy of the goal, a progress
// summary and a continuation instruction. New archives mark those rows; older
// archives are recognised by this exact historical shape. The literals stay in
// this service compatibility check so later producer wording changes do not
// change how old rows are read.
const (
	compactionSummaryPrefix = "Progress summary (earlier transcript was compacted to fit the context budget):\n\n"
	legacyContinuePlain     = "Continue the task from that summary. Do not repeat work the summary marks as completed."
	legacyContinueRecall    = "Continue the task from that summary. Do not repeat work the summary marks as completed. The summary is lossy: if you need a specific detail from earlier — an exact command, an error message, a file path, a decision and its reasoning — call transcript_read with a \"query\" to search the archived transcript rather than guessing or redoing the work."
)

// legacyCompactionBlockStart returns the slice index of the copied goal at the
// beginning of a later generation, or -1 when the generation does not start
// with a complete unmarked compaction block. Only the leading position counts:
// the same text repeated later in the generation is ordinary history.
func legacyCompactionBlockStart(genSeq int, turns []db.ArchivedTurn) int {
	if genSeq <= 0 || len(turns) < 3 {
		return -1
	}
	idx := 0
	if turns[0].Role == "system" {
		idx++
		// The optional context pack sits directly after the system prompt at
		// slice index 1 / sequence 1.
		if idx == 1 && idx < len(turns) && turns[idx].Role == "user" &&
			turns[idx].TurnSeq == 1 &&
			strings.HasPrefix(turns[idx].Content, "Project context pack:") {
			idx++
		}
		// System skill bodies follow the prompt (or the pack).
		for idx < len(turns) && turns[idx].Role == "system" {
			idx++
		}
	}
	if idx+2 >= len(turns) {
		return -1
	}
	goal, summary, continuation := turns[idx], turns[idx+1], turns[idx+2]
	if goal.CompactionScaffold || summary.CompactionScaffold || continuation.CompactionScaffold {
		return -1
	}
	if goal.Role != "user" || strings.TrimSpace(goal.Content) == "" {
		return -1
	}
	if summary.Role != "assistant" || !strings.HasPrefix(summary.Content, compactionSummaryPrefix) {
		return -1
	}
	if strings.TrimSpace(strings.TrimPrefix(summary.Content, compactionSummaryPrefix)) == "" {
		return -1
	}
	if continuation.Role != "user" {
		return -1
	}
	if continuation.Content != legacyContinuePlain && continuation.Content != legacyContinueRecall {
		return -1
	}
	if summary.TurnSeq != goal.TurnSeq+1 || continuation.TurnSeq != summary.TurnSeq+1 {
		return -1
	}
	return idx
}

// recallEligibleArchived turns a generation's archived turns into candidates:
// user turns, and the last assistant turn with an empty tool_calls before the
// next user turn. Its neighbours are the same rule applied to the same turns.
// Compaction-generated rows — marked, or a recognised legacy leading block —
// are never candidates and never appear as neighbours.
func recallEligibleArchived(sessionID string, genSeq int, turns []db.ArchivedTurn) []acpwire.RecallTurn {
	legacyStart := legacyCompactionBlockStart(genSeq, turns)
	var out []acpwire.RecallTurn
	var segment []db.ArchivedTurn
	flush := func() {
		var last *db.ArchivedTurn
		for i := range segment {
			t := segment[i]
			if t.Role != "assistant" {
				continue
			}
			if strings.TrimSpace(t.ToolCalls) != "" {
				continue
			}
			if strings.TrimSpace(t.Content) == "" {
				continue
			}
			last = &segment[i]
		}
		if last != nil {
			out = append(out, recallArchivedTurn(sessionID, genSeq, *last))
		}
		segment = nil
	}
	for i, t := range turns {
		if t.CompactionScaffold {
			continue
		}
		if legacyStart >= 0 && i >= legacyStart && i < legacyStart+3 {
			continue
		}
		if t.Role == "user" {
			flush()
			if strings.TrimSpace(t.Content) != "" {
				out = append(out, recallArchivedTurn(sessionID, genSeq, t))
			}
			continue
		}
		segment = append(segment, t)
	}
	flush()
	return out
}

func recallArchivedTurn(sessionID string, genSeq int, t db.ArchivedTurn) acpwire.RecallTurn {
	return acpwire.RecallTurn{
		Ref: acpwire.RecallRef{
			SessionID:     sessionID,
			GenerationSeq: genSeq,
			TurnSeq:       t.TurnSeq,
			Role:          t.Role,
			CreatedAt:     t.CreatedAt.UTC().Format(time.RFC3339),
		},
		Content: t.Content,
	}
}

func recallWireTurn(t recall.Turn, matched bool) acpwire.RecallTurn {
	return acpwire.RecallTurn{
		Ref:     recallRefOf(t),
		Content: t.Content,
		Matched: matched,
	}
}

func recallRefOf(t recall.Turn) acpwire.RecallRef {
	ref := acpwire.RecallRef{
		SessionID: t.SessionID,
		Role:      t.Role,
		CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
	}
	if t.Live {
		ref.MessageID = t.MessageID
		ref.Live = true
		return ref
	}
	ref.GenerationID = t.GenerationID
	ref.GenerationSeq = t.GenerationSeq
	ref.TurnSeq = t.TurnSeq
	return ref
}

func recallTime(s string) time.Time {
	parsed, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return parsed.UTC()
}
