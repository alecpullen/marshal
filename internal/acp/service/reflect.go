package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/preferences"
	"marshal/internal/reflection"
)

var (
	errReflectionNeedsPersistence = &acpwire.Error{Code: acpwire.CodeNoDatabase, Message: "reflection needs persistent session transcripts"}
	errReflectionUnavailable      = &acpwire.Error{Code: acpwire.CodeNoRunner, Message: "reflection is unavailable: no configured model for this session"}
	errNoReflectionEvidence       = errors.New("No completed turns to reflect on yet")
	errReflectionStale            = errors.New("reflection discarded: the transcript changed while it ran")
	errReflectionStopped          = errors.New("reflection stopped before it was saved")
)

// reflectionCanceled is the error a cancelled or timed-out reflection returns.
// It is checked after the provider call too: a provider that ignores its
// context can still return a successful reply after a Stop or the inference
// deadline, and that reply must not be committed.
func reflectionCanceled(ctxErr error) error {
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		return fmt.Errorf("reflection timed out: %w", ctxErr)
	}
	return ctxErr
}

// Reflect runs one explicit reflection on the session: it claims the session's
// run slot (one run at a time, via runTurn), builds the evidence snapshot from
// the active branch of the active generation, makes one tool-free provider
// call, and commits one Reflection entry. It returns CodeBusy when a turn or
// another reflection is running, CodeNoDatabase when the session cannot
// persist transcripts, CodeNoRunner when no configured model is available, and
// one error for a stopped, timed-out, stale, invalid or unsaved result. Stop
// cancels it; session close ends it. It never reports success without a
// committed entry.
func (s *Session) Reflect(ctx context.Context) (acpwire.ReflectResult, error) {
	if s.closed.Load() {
		return acpwire.ReflectResult{}, errSessionClosed
	}
	if s.state.DB() == nil || s.state.SessionID() == "" {
		return acpwire.ReflectResult{}, errReflectionNeedsPersistence
	}
	if s.reflect == nil {
		return acpwire.ReflectResult{}, errReflectionUnavailable
	}
	var result acpwire.ReflectResult
	stopped, _, err := s.runTurn(ctx, runSpec{
		kind:   acpwire.RunReflect,
		detach: true,
		work: func(runCtx context.Context) error {
			branch := s.state.LeafID()
			gen := s.state.Generation()
			messages := s.state.Messages()
			dbConn := s.state.DB()
			if dbConn == nil || s.state.SessionID() == "" {
				return errReflectionNeedsPersistence
			}
			outcomes, err := reflectionOutcomes(dbConn, s.state.SessionID(), messages)
			if err != nil {
				return err
			}
			ev := reflection.Snapshot(messages, gen.ID, outcomes)
			if len(ev.Turns) == 0 {
				return errNoReflectionEvidence
			}
			route := s.state.ActiveRoute()
			if r, ok := s.state.TurnRoute(); ok {
				route = r
			}
			preferenceInference := s.preferenceInference == nil || s.preferenceInference()
			req := reflection.BuildRequest(route.Model, ev, preferenceInference)
			callCtx, cancel := context.WithTimeout(runCtx, reflection.Deadline)
			defer cancel()
			msg, err := s.reflect(callCtx, req)
			if err != nil {
				if callCtx.Err() == context.DeadlineExceeded || errors.Is(err, context.DeadlineExceeded) {
					return fmt.Errorf("reflection timed out: %w", err)
				}
				return err
			}
			// The provider can ignore its context and return a result after
			// a Stop or the inference deadline: a cancelled or timed-out run
			// must not commit even when the reply looks valid.
			if ctxErr := callCtx.Err(); ctxErr != nil {
				return reflectionCanceled(ctxErr)
			}
			if len(msg.ToolCalls) > 0 {
				return errors.New("reflection rejected: the model returned a tool call")
			}
			lessons, prefs, err := reflection.Validate(msg.Content, ev, preferenceInference)
			if err != nil {
				return err
			}
			if s.state.LeafID() != branch || s.state.Generation().ID != gen.ID {
				return errReflectionStale
			}
			// Stop wins until the durable commit boundary: re-check after
			// validation so a stop that landed while validating does not
			// commit an entry.
			if ctxErr := runCtx.Err(); ctxErr != nil {
				return reflectionCanceled(ctxErr)
			}
			if s.closed.Load() {
				return errSessionClosed
			}
			body := reflection.Render(ev, lessons, prefs)
			candidate := session.ReflectionCandidate{
				Generation:  ev.Generation,
				FirstTurn:   ev.FirstTurn,
				LastTurn:    ev.LastTurn,
				Clipped:     ev.Clipped,
				Omitted:     ev.Omitted,
				Lessons:     lessons,
				Preferences: prefs,
			}
			entry, suggestionOutcomes, err := s.state.AddReflectionQueued(body, candidate, s.projectID, os.Getenv("MARSHAL_WORKSPACE"))
			if err != nil {
				return err
			}
			result = acpwire.ReflectResult{
				Text:              body,
				SuggestionSummary: db.SuggestionSummary(suggestionOutcomes),
			}
			if len(prefs) > 0 && s.preferences != nil {
				pref := prefs[0]
				citations := make([]preferences.Citation, 0, len(pref.Turns))
				for _, turn := range pref.Turns {
					citations = append(citations, preferences.Citation{Turn: turn, Accessible: true})
				}
				_, _, perr := s.preferences.Propose(ctx, preferences.ProposeInput{
					Text: pref.Preference,
					Source: preferences.Source{
						SourceRef: preferences.SourceRef{
							Origin:       preferences.OriginReflection,
							ProjectID:    s.projectID,
							SessionID:    s.state.SessionID(),
							Generation:   candidate.Generation,
							ReflectionID: strconv.FormatInt(entry.ID, 10),
						},
						Rationale: pref.Rationale,
						Citations: citations,
					},
				})
				if perr != nil {
					result.PreferenceNotice = fmt.Sprintf("The preference proposal is not yet available for review: the preference ledger failed (%v).", perr)
				}
			}
			return nil
		},
	})
	if err != nil {
		return acpwire.ReflectResult{}, err
	}
	if result.Text == "" {
		if stopped {
			return acpwire.ReflectResult{}, errReflectionStopped
		}
		return acpwire.ReflectResult{}, errors.New("reflection saved nothing")
	}
	return result, nil
}

// reflectionOutcomes loads the recorded verification outcomes for the
// session's newest completed turns, keyed by each final assistant message's
// in-memory ID.
func reflectionOutcomes(dbConn *db.DB, sessionID string, messages []session.Message) (map[int64][]reflection.Outcome, error) {
	outcomes := make(map[int64][]reflection.Outcome)
	answers := 0
	for i := len(messages) - 1; i >= 0 && answers < reflection.MaxTurns*2; i-- {
		m := messages[i]
		if m.Role != session.RoleAssistant || !m.Final || m.Salvaged || m.DBID <= 0 {
			continue
		}
		answers++
		entries, err := dbConn.LoadTurnToolAudit(sessionID, m.DBID)
		if err != nil {
			return nil, fmt.Errorf("load turn audit: %w", err)
		}
		var outs []reflection.Outcome
		for _, e := range entries {
			if o, ok := verificationOutcome(e); ok {
				outs = append(outs, o)
			}
		}
		if len(outs) > 0 {
			outcomes[m.ID] = outs
		}
	}
	return outcomes, nil
}

// verificationOutcome maps one recorded audit row to a recorded test verdict.
// Only a verification-shaped command that finished with zero error and exit
// code 0 is a recorded pass; any other exit code or error is unrecorded. The
// audit's Ok flag is not a test verdict and its summary is never sent.
func verificationOutcome(e db.ToolAuditEntry) (reflection.Outcome, bool) {
	if e.Verification == "" || e.ExitCode == nil || e.Failed || !e.Ok || *e.ExitCode != 0 {
		return reflection.Outcome{}, false
	}
	return reflection.Outcome{
		Tool:    e.Tool,
		Summary: e.Verification + " passed",
		Passed:  true,
	}, true
}
