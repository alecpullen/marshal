package service

import (
	"context"
	"errors"
	"fmt"

	"marshal/internal/acpwire"
)

// Hooks is the session's hook management call (§8): list, inspect, validate,
// save, toggle, review, preview, test, activity and retry dispatch to the
// runtime that owns this session. A closed session answers CodeSessionClosed
// before any callback runs.
func (s *Session) Hooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if s.closed.Load() {
		return acpwire.HooksReply{}, errSessionClosed
	}
	if s.manageHooks == nil {
		return acpwire.HooksReply{}, errors.New("inproc: this session serves no hook management")
	}
	return s.manageHooks(ctx, req)
}

// errHookSelectionStale marks a selection whose hook definition or fingerprint
// no longer matches the current review. The trust/accept path maps it to the
// Changed response carrying a refreshed status, like the project-child path.
var errHookSelectionStale = errors.New("inproc: hook selection stale")

// validateHookSelections checks every displayed selection against the current
// definitions and fingerprints before anything is recorded. One stale or
// invalid selection rejects the whole batch, and omitted hooks are never
// granted implicitly.
func validateHookSelections(trustHooks func() ([]acpwire.HookInfo, error), selections []acpwire.HookSelection) error {
	if len(selections) == 0 {
		return nil
	}
	if trustHooks == nil {
		return errors.New("inproc: hook definitions are unavailable")
	}
	infos, err := trustHooks()
	if err != nil {
		return fmt.Errorf("inproc: hook definitions are unavailable: %w", err)
	}
	byKey := make(map[string]acpwire.HookInfo, len(infos))
	for _, info := range infos {
		byKey[info.Source+"\x00"+info.ID] = info
	}
	seen := make(map[string]bool, len(selections))
	for _, sel := range selections {
		if sel.Source == "" || sel.ID == "" {
			return fmt.Errorf("inproc: hook selection needs a source and an id")
		}
		switch sel.Decision {
		case "approve", "decline":
		default:
			return fmt.Errorf("inproc: hook %s:%s has unknown decision %q", sel.Source, sel.ID, sel.Decision)
		}
		key := sel.Source + "\x00" + sel.ID
		if seen[key] {
			return fmt.Errorf("inproc: hook %s:%s is selected twice", sel.Source, sel.ID)
		}
		seen[key] = true
		info, ok := byKey[key]
		if !ok {
			return fmt.Errorf("%w: hook %s:%s is no longer defined", errHookSelectionStale, sel.Source, sel.ID)
		}
		if info.Fingerprint == "" || info.Fingerprint != sel.Fingerprint {
			return fmt.Errorf("%w: hook %s:%s changed since it was reviewed", errHookSelectionStale, sel.Source, sel.ID)
		}
	}
	return nil
}
