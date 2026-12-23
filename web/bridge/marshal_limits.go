package bridge

import (
	"bytes"
	"log/slog"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// What Marshal may do to the factory with no person behind it
// (docs/marshal-always-on D10, D11).
//
// The split is enforced here rather than described to a model: the
// coordination prompt says it too, but a prompt is a suggestion and this is the
// check. Anything outside these two entries keeps today's user-direction receipt
// and is answered with a challenge when it has none. Two entries from the agreed
// split are absent because the tool they would need does not exist yet: rerunning
// a flaky check, and redeploying the daemon.
//
// This file states the rule; the admission that uses it is in mcp_factory_auth.go
// and the tool that reaches it is factory_act (mcp_factory_tools.go).

const (
	// marshalRetryWindow is how far back a retry counts against the daily
	// allowance: one day, read from the bridge's own clock.
	marshalRetryWindow = 24 * time.Hour
	// marshalRetryLimit is how many times Marshal may retry one item on its own
	// in the window. The next one is a question for the person, not a refusal
	// of the work.
	marshalRetryLimit = 2
	// factoryAuthorityOriginMarshalLimits is the provenance origin of an
	// operation the bridge's own limits admitted, with no person behind it. It
	// is what tells a standing operation Marshal was allowed from one a project
	// configured in advance.
	factoryAuthorityOriginMarshalLimits = "marshal_limits"
)

// marshalMayActAlone reports whether Marshal's own conversation may run one
// command with no person behind it.
//
// Two commands qualify, and only these two:
//
//   - reconcile, with nothing attested: checking an item again changes nothing
//     a person would have decided. Confirming that a worker stopped is a person's
//     word, so an attested reconcile is not one of them.
//   - retry, with no additional rounds, no additional merges, no replacement
//     draft and no route: a retry that grants more work, or moves which model
//     does it, is a decision about how much to spend. And at most twice a day for
//     one item — a third retry is a question, which Marshal raises with
//     marshal_decide.
//
// recent is every action the bridge has recorded, newest first; only the retries
// of this item inside the window count.
//
// A hold is Marshal's own when its owner is an agent of this session's name; an
// empty session owns nothing, so Marshal may only release its own hold and take
// over none (design D20).
func marshalMayActAlone(item FactoryItem, cmd FactoryCommand, sessionID string, recent []contract.MarshalAction, now time.Time) bool {
	switch cmd.Kind {
	case "hold":
		// Marshal may hold an item it is about to work on, so the factory
		// keeps off it while Marshal's own turn runs (design D20). It may not
		// take an item another person already holds: that is theirs.
		return item.Hold == nil
	case "release_hold":
		// Marshal may release its own hold, and never anyone else's: a hold of
		// another person is theirs to release (design D20).
		if item.Hold == nil || sessionID == "" {
			return false
		}
		return item.Hold.Owner.Kind == contract.ActorAgent && item.Hold.Owner.Name == sessionID
	case "take_over":
		// Marshal never takes a hold over from a person: that is the person's
		// own decision (design D20).
		return false
	case "reconcile":
		return !cmd.ConfirmPreviousWorkerStopped
	case "retry":
		if cmd.AdditionalRounds != 0 || cmd.AdditionalMerges != 0 || cmd.Replacement != nil {
			return false
		}
		if len(bytes.TrimSpace(cmd.ImplementerRouting)) > 0 ||
			len(bytes.TrimSpace(cmd.ReviewerRouting)) > 0 ||
			len(bytes.TrimSpace(cmd.FollowUpReviewerRouting)) > 0 {
			return false
		}
		retried := 0
		cutoff := now.Add(-marshalRetryWindow)
		for _, action := range recent {
			if action.Kind != "retry" || action.ItemID != item.ID {
				continue
			}
			if action.At.After(cutoff) {
				retried++
			}
		}
		return retried < marshalRetryLimit
	}
	return false
}

// marshalBindingPrimary reports whether one verified binding belongs to this
// host's one Marshal conversation.
//
// It is the bridge's answer, read from the coordinator store, never the
// binding's word about itself: a binding names a coordinator task, and only the
// store says which task is primary.
func (s *Server) marshalBindingPrimary(binding MarshalSessionBinding) bool {
	taskID := strings.TrimSpace(binding.CoordinatorTaskID)
	if taskID == "" || s == nil || s.coordinator == nil || s.coordinator.store == nil {
		return false
	}
	task, err := s.coordinator.store.Get(taskID)
	return err == nil && task.Primary
}

// marshalCallMayActAlone reports whether one built-in call to factory_act is
// entirely inside the limits: the caller must be the primary conversation, and
// every command in the call must pass its own check. A call that names several
// items is one operation, so one command outside the limits sends the whole call
// down today's path.
func (s *Server) marshalCallMayActAlone(binding MarshalSessionBinding, items []FactoryItem, commands []FactoryCommand) bool {
	if len(commands) == 0 || len(commands) != len(items) {
		return false
	}
	if !s.marshalBindingPrimary(binding) {
		return false
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		return false
	}
	recent := store.RecentActions()
	now := s.coordinatorNow()
	for n, cmd := range commands {
		if !marshalMayActAlone(items[n], cmd, binding.SessionID, recent, now) {
			return false
		}
	}
	return true
}

// recordMarshalCommandActions writes the actions one applied factory_act did on
// the primary conversation's behalf (D11: actions are recorded where they
// happen, by the bridge, never claimed by the model).
//
// Only what the journal accepted is recorded: saved is the item list the apply
// returned, and commands[n] is the command that produced saved[n]. Each action
// carries the journal's own request identity as its id, so a call that is
// repeated — a second attempt, a reconnect, a replay — records nothing a second
// time.
func (s *Server) recordMarshalCommandActions(binding MarshalSessionBinding, commands []FactoryCommand, saved []FactoryItem, callReason string, alone bool) {
	if !s.marshalBindingPrimary(binding) || len(saved) == 0 {
		return
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		return
	}
	now := s.coordinatorNow()
	callerWords := strings.TrimSpace(callReason)
	for n, item := range saved {
		cmd := FactoryCommand{Kind: "act", RequestID: item.ID}
		if n < len(commands) {
			cmd = commands[n]
		}
		reason := strings.TrimSpace(cmd.Reason)
		if alone && callerWords == "" && (reason == "" || reason == factoryActReason("", cmd.Kind)) {
			// Nobody behind this one. The bridge either defaulted the
			// command's reason so the journal would accept it (retry) or set
			// none at all (reconcile), so the record says what the limits
			// admitted: not the person's direction, and never blank on the
			// card the person reads. The caller's own words are kept when it
			// gave any, even ones that read like the bridge's default.
			reason = marshalAloneReason(cmd.Kind)
		}
		if reason == "" {
			reason = callerWords
		}
		if err := store.RecordAction(contract.MarshalAction{
			ID:     "act/" + cmd.RequestID,
			At:     now,
			Kind:   cmd.Kind,
			ItemID: item.ID,
			Title:  item.Title,
			Reason: reason,
		}); err != nil {
			slog.Default().Warn("webbridge: marshal action not recorded", "item", item.ID, "err", err)
		}
	}
}

// marshalAloneReason is the words the action record uses for a command the
// bridge's limits admitted with no person behind it and no reason of the
// caller's own: the record is what the person reads under *Did on its own*, so
// it must not claim a direction nobody gave.
func marshalAloneReason(kind string) string {
	switch kind {
	case "retry":
		return "retried within the one-day allowance"
	case "reconcile":
		return "checked again by the bridge"
	}
	return ""
}

// recordMarshalDraftAction writes the action a draft Marshal created for itself
// is (D11): the bridge's record, once per request id, so a retried create is one
// action and never two.
func (s *Server) recordMarshalDraftAction(c MCPClient, requestID string, item FactoryItem) {
	binding, ok := s.marshalBindingFor(c.ID)
	if !ok || !s.marshalBindingPrimary(binding) {
		return
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		return
	}
	if err := store.RecordAction(contract.MarshalAction{
		ID:     "create_draft/" + strings.TrimSpace(requestID),
		At:     s.coordinatorNow(),
		Kind:   "create_draft",
		ItemID: item.ID,
		Title:  item.Title,
	}); err != nil {
		slog.Default().Warn("webbridge: marshal action not recorded", "item", item.ID, "err", err)
	}
}
