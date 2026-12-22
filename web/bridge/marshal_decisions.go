package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

// Answering a decision, and letting one lapse (docs/marshal-always-on D12–D14,
// MA-2 task 4).
//
// Pressing an option is the person's act and never a tool's: the bridge serves
// one route for it, on the Studio's mux, and offers no MCP tool that answers a
// question. What the press runs runs through the Studio's own command path, as
// the request's person and at the item's current version, so a merge from a card
// is a merge by the person and a refusal is the factory's own words on the card.
//
// The card carries the state it was asked from. A decision that no longer holds
// lapses by itself: the answer re-reads the basis under the decision's lock, and
// every coordinator pass settles the ones that have moved since (D14).

// marshalAnswerDecision answers POST /api/marshal/decisions/{id}/answer.
//
// The whole answer runs under the decision's own lock, so two presses of one
// card are one after the other: the second reads what the first settled instead
// of running the command again.
func (s *Server) marshalAnswerDecision(w http.ResponseWriter, r *http.Request) {
	var body contract.MarshalAnswerRequest
	if !decodeStrictJSON(w, r, &body) {
		return
	}
	optionID := strings.TrimSpace(body.OptionID)
	if optionID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "optionId is required"})
		return
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		writeCoordinatorError(w, err)
		return
	}
	watch, err := s.marshalWatchAvailable()
	if err != nil {
		writeMarshalWatchError(w, err)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	release := svc.lock("marshal-decision\x00" + id)
	defer release()

	decision, ok := watch.Decision(id)
	if !ok {
		writeMarshalWatchError(w, errMarshalWatchNotFound)
		return
	}
	// A repeat of the answer the decision carries answers the same record; a
	// different answer to a settled decision is a conflict, because an answered
	// question is not one to answer a second way.
	if decision.Status != contract.MarshalDecisionOpen {
		if decision.Status == contract.MarshalDecisionAnswered && decision.Answer == optionID {
			writeJSON(w, http.StatusOK, decision)
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":  "conflict",
			"detail": marshalDecisionSettledDetail(decision),
		})
		return
	}
	option, ok := marshalDecisionOption(decision, optionID)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":  "invalid_input",
			"detail": fmt.Sprintf("this decision offers no option %q", optionID),
		})
		return
	}
	if option.OpenItem != "" {
		// Opening a place is not answering the question: the page opens the item
		// itself and sends nothing, so an openItem option is refused here and the
		// decision stays open.
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error":  "invalid_input",
			"detail": "opening an item does not answer the question; the decision stays open",
		})
		return
	}
	// The card is re-read before anything runs: a question whose facts have moved
	// is not one to answer, so it is settled as superseded and the person is told
	// what changed.
	if detail, lapsed := s.marshalDecisionLapsed(decision); lapsed {
		if _, _, err := watch.SettleDecision(id, contract.MarshalDecisionSuperseded, "", detail); err != nil {
			writeMarshalWatchError(w, err)
			return
		}
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":  "superseded",
			"detail": detail,
		})
		return
	}
	if option.Command != nil {
		if err := s.marshalRunDecisionCommand(r.Context(), decision, option, *option.Command); err != nil {
			// A refusal leaves the decision open and answers the bridge's reason,
			// so the person can read why on the card that is still there.
			status, code, detail := marshalDecisionRefusal(err)
			writeJSON(w, status, map[string]string{"error": code, "detail": detail})
			return
		}
	}
	if option.Reply != "" {
		// A reply is the person's own message to Marshal. It is delivered before
		// the card is settled: an answer whose message was lost is not an answer,
		// and the person can press again once the conversation is back.
		if err := s.marshalDeliverReply(r.Context(), option.Reply); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error":  "unavailable",
				"detail": "the message could not be delivered to Marshal's conversation: " + err.Error(),
			})
			return
		}
	}
	settled, _, err := watch.SettleDecision(id, contract.MarshalDecisionAnswered, option.ID, "")
	if err != nil {
		writeMarshalWatchError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settled)
}

// marshalDecisionOption is the option an answer names, or false when the
// decision does not offer it.
func marshalDecisionOption(decision contract.MarshalDecision, optionID string) (contract.MarshalDecisionOption, bool) {
	for _, option := range decision.Options {
		if option.ID == optionID {
			return option, true
		}
	}
	return contract.MarshalDecisionOption{}, false
}

// marshalDecisionSettledDetail says why a settled decision cannot be answered
// again, in the person's words.
func marshalDecisionSettledDetail(decision contract.MarshalDecision) string {
	if decision.Status == contract.MarshalDecisionSuperseded {
		if detail := strings.TrimSpace(decision.Detail); detail != "" {
			return "this question lapsed: " + detail
		}
		return "this question lapsed before it was answered"
	}
	return "this question has already been answered"
}

// marshalRunDecisionCommand runs one option's factory command as the person who
// pressed it.
//
// It goes through the same service call the Studio's own command route makes
// (POST /api/factory/items/{id}/commands), with the request's own context — so
// the actor the operator's proxy named is the one the journal writes — and at
// the item's current version, which is what makes a stale press a refusal rather
// than a command applied to a state nobody was shown.
func (s *Server) marshalRunDecisionCommand(ctx context.Context, decision contract.MarshalDecision, option contract.MarshalDecisionOption, cmd contract.MarshalDecisionCommand) error {
	if s.factory == nil {
		return ErrFactoryUnavailable
	}
	item, err := s.factory.Get(strings.TrimSpace(cmd.ItemID))
	if err != nil {
		return err
	}
	// One identity per card and option: a retry of the same press is the command
	// the journal already answered, and a second press of another option is
	// another command.
	requestID := "marshal-answer-" + decision.ID + "-" + option.ID
	reason := strings.TrimSpace(cmd.Reason)
	if cmd.Kind == "merge_pr" {
		// The Studio's merge path, with every gate it has: the reviewed pull
		// request the item holds, the strategy the Studio defaults to, and the
		// run choice a batch owes while the item's own run is working.
		merge, err := marshalMergeCommand(item, requestID, reason)
		if err != nil {
			return err
		}
		_, err = s.factory.Command(ctx, item.ID, merge)
		return err
	}
	_, err = s.factory.Command(ctx, item.ID, FactoryCommand{
		RequestID:       requestID,
		Kind:            strings.TrimSpace(cmd.Kind),
		Reason:          reason,
		ExpectedVersion: item.Version,
	})
	return err
}

// marshalMergeCommand builds the merge one decision option names from the item's
// own record.
//
// The reviewed identity is the item's, never one assembled here: the first
// linked pull request that is open, not a draft, and complete enough to name.
// The strategy is what the Studio's own merge defaults to, and a run that is
// still working is told to stop, because the person pressed a merge that ends
// the work.
func marshalMergeCommand(item FactoryItem, requestID, reason string) (FactoryCommand, error) {
	repoID := strings.TrimSpace(item.RepoID)
	if repoID == "" {
		return FactoryCommand{}, fmt.Errorf("%w: the work item names no repository to merge pull requests in", errFactoryConfig)
	}
	for _, pr := range item.PRs {
		if pr.State != "open" || pr.Draft {
			continue
		}
		if strings.TrimSpace(pr.NodeID) == "" || strings.TrimSpace(pr.HeadSHA) == "" || strings.TrimSpace(pr.BaseRef) == "" {
			continue
		}
		runChoice := ""
		if factoryBatchRunActive(item) {
			runChoice = "request_stop"
		}
		return FactoryCommand{
			RequestID:       requestID,
			Kind:            "merge_pr",
			ExpectedVersion: item.Version,
			Reason:          reason,
			Completion: &FactoryCompletionCommand{
				PRs: []FactoryCompletionPR{{
					RepoID: repoID, Number: pr.Number, NodeID: pr.NodeID,
					ForgeID: pr.ForgeID, HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef,
				}},
				Strategy:  "squash",
				RunChoice: runChoice,
			},
		}, nil
	}
	return FactoryCommand{}, fmt.Errorf("%w: this work item has no open pull request at a reviewed head to merge yet", ErrFactoryConflict)
}

// marshalDecisionRefusal maps one refused command onto the status a card can
// tell apart and the bridge's own words for why.
func marshalDecisionRefusal(err error) (int, string, string) {
	status, code := http.StatusBadRequest, "invalid_input"
	switch {
	case errors.Is(err, ErrFactoryNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrFactoryConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, errFactoryConfig), errors.Is(err, ErrFactoryForgeUnsupported):
		status, code = http.StatusUnprocessableEntity, "unsupported"
	case errors.Is(err, ErrFactoryUnavailable), errors.Is(err, ErrFactoryLocked), errors.Is(err, ErrFactoryCorrupt):
		status, code = http.StatusServiceUnavailable, "unavailable"
	}
	detail := err.Error()
	if refusal, ok := factoryRefusalOf(err); ok {
		detail = refusal.Reason
		if detail == "" {
			detail = refusal.Error()
		}
	} else if status == http.StatusConflict {
		if reason := factoryConflictReason(err); reason != "" {
			detail = reason
		} else {
			detail = strings.TrimPrefix(err.Error(), ErrFactoryConflict.Error()+": ")
		}
	}
	return status, code, detail
}

// marshalDeliverReply sends one option's text to Marshal's conversation as the
// person's own message.
//
// The conversation is the host's primary task: its working directory is the
// child the daemon keeps for it, and its stored session is the one to prompt.
// A conversation that is not running, or has no session yet, is an answer the
// caller reports rather than a message silently dropped.
func (s *Server) marshalDeliverReply(ctx context.Context, text string) error {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return err
	}
	tasks, err := svc.store.List()
	if err != nil {
		return err
	}
	var primary contract.CoordinatorTask
	found := false
	for _, task := range tasks {
		if task.Primary {
			primary, found = task, true
			break
		}
	}
	if !found || strings.TrimSpace(primary.SessionID) == "" {
		return errors.New("the conversation has no open session")
	}
	if s.fleet == nil {
		return ErrCoordinatorUnavailable
	}
	workDir, err := svc.store.WorkDir(primary.ID)
	if err != nil {
		return err
	}
	pc := s.fleet.projectChild(workDir)
	if pc == nil {
		return errors.New("the conversation is not running")
	}
	pc.mu.Lock()
	ready, reg := pc.ready, pc.reg
	pc.mu.Unlock()
	if !ready || reg == nil {
		return errors.New("the conversation is not running")
	}
	handle, err := reg.StartPrompt(ctx, primary.SessionID, text)
	if err != nil {
		return err
	}
	// The person's own word to the conversation (D7): a press that replies is
	// their message, and the watch's quiet rule waits for it.
	s.marshalWatchPersonSpoke(primary.SessionID, "")
	// The turn runs on its own: the person's press is answered as soon as the
	// message is delivered, and the conversation answers in its own time.
	go func() {
		_, _ = handle.Wait(context.Background())
	}()
	return nil
}

// marshalDecisionLapsed reports whether one decision's basis no longer holds,
// and the detail that says what moved.
//
// Each item it rests on is read as the factory holds it now. A different state
// is the change the card cannot survive; an item the factory no longer knows is
// one it cannot be true of either. A factory that cannot be read at all is not a
// change: nothing is settled on evidence this bridge does not have.
func (s *Server) marshalDecisionLapsed(decision contract.MarshalDecision) (string, bool) {
	if s.factory == nil {
		return "", false
	}
	for _, basis := range decision.Basis {
		itemID := strings.TrimSpace(basis.ItemID)
		if itemID == "" {
			continue
		}
		item, err := s.factory.Get(itemID)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				return fmt.Sprintf("%s is no longer a work item", itemID), true
			}
			continue
		}
		if strings.TrimSpace(basis.State) == item.State {
			continue
		}
		return marshalDecisionChangeDetail(item, basis.State), true
	}
	return "", false
}

// marshalDecisionChangeDetail is one change in the person's words: the item and
// what became of it — "#688 went back to draft" (D14).
func marshalDecisionChangeDetail(item FactoryItem, was string) string {
	label := firstNonEmpty(strings.TrimSpace(item.Title), "#"+item.ID)
	if item.State == "draft" {
		return label + " went back to draft"
	}
	if was != "" {
		return fmt.Sprintf("%s is %s now; it was %s", label, item.State, was)
	}
	return fmt.Sprintf("%s is %s now", label, item.State)
}

// coordinatorSupersedeLapsedDecisions settles as superseded every open decision
// whose basis no longer holds (D14).
//
// It runs on every coordinator pass, so a question whose facts moved is already
// settled when the page next reads the watch, and no card whose answer would be
// refused is drawn with buttons. Each decision is read under its own lock, so a
// pass and a press cannot both settle one card.
func (s *Server) coordinatorSupersedeLapsedDecisions() {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	watch, err := s.marshalWatchAvailable()
	if err != nil {
		return
	}
	for _, open := range watch.OpenDecisions() {
		release := svc.lock("marshal-decision\x00" + open.ID)
		decision, ok := watch.Decision(open.ID)
		if !ok || decision.Status != contract.MarshalDecisionOpen {
			release()
			continue
		}
		detail, lapsed := s.marshalDecisionLapsed(decision)
		if !lapsed {
			release()
			continue
		}
		if _, _, err := watch.SettleDecision(open.ID, contract.MarshalDecisionSuperseded, "", detail); err != nil {
			slog.Default().Warn("webbridge: a lapsed marshal decision was not settled", "decision", open.ID, "err", err)
		}
		release()
	}
}
