package session

import (
	"context"
	"errors"
	"time"
)

// askSlotRetry is how often AskApproval looks again for the approval slot
// while another approval holds it.
const askSlotRetry = 50 * time.Millisecond

// AskApproval raises one approval that is not a tool call's own, such as a
// confirmation the harness asks for, and waits for the person's answer. It
// returns the decision and whether the person gave one: a cancelled context, a
// steering interruption and a session that settled the request as interrupted
// all report false, and none of them is a denial.
//
// The approval is registered as a canonical prompt, as an ordinary tool
// approval is, so it carries a key. An unregistered approval has no settle
// signal: when another screen answers it, the ACP layer never cancels the
// permission request it already sent to a bridge, and that request stays parked
// there. Settling it here closes every copy.
//
// The slot holds one approval. When an ordinary tool approval occupies it, this
// waits for it to clear and does not overwrite it.
//
// pending.ID travels as the permission's toolCallId, which a bridge routes an
// answer by alone, so the caller must give each request an ID no other request
// shares. Auto does not answer it: the caller asks because a person must.
func (s *State) AskApproval(ctx context.Context, pending *PendingToolCall) (UserApprovalDecision, bool) {
	if pending == nil {
		return UserApprovalDecision{}, false
	}
	if pending.ResponseChan == nil {
		pending.ResponseChan = make(chan UserApprovalDecision, 1)
	}
	var key PromptKey
	for {
		var err error
		if key, err = s.RegisterApproval(ctx, pending); err == nil {
			break
		}
		if !errors.Is(err, errPromptOccupied) || ctx.Err() != nil || SteeringRequested(ctx) {
			return UserApprovalDecision{}, false
		}
		select {
		case <-ctx.Done():
			return UserApprovalDecision{}, false
		case <-time.After(askSlotRetry):
		}
	}
	defer s.ClearPrompt(key)

	answered := func(d UserApprovalDecision) (UserApprovalDecision, bool) {
		return d, !d.Canceled
	}
	select {
	case d := <-pending.ResponseChan:
		return answered(d)
	case <-ctx.Done():
		// Settle by key: this waits for an answer claim that already won, so a
		// decision the session acknowledged is not rolled back.
		s.CancelPrompt(key, SteeringTurnContext(ctx).Err())
		select {
		case d := <-pending.ResponseChan:
			return answered(d)
		default:
		}
		return UserApprovalDecision{}, false
	}
}
