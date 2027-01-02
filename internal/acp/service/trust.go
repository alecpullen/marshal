package service

import (
	"context"
	"errors"
	"fmt"

	"marshal/internal/acpwire"
	"marshal/internal/trust"
)

// errNoTrustDecision is what DecideTrust returns when no trust decision is
// pending, and what a directory other than the pending one answers.
var errNoTrustDecision = errors.New("inproc: no trust decision is pending")

// errNoProjectTrust is what the trust seam's project calls return for a
// session whose runtime serves no trust: an embedded runtime started without
// the engine, or one whose host never wired it.
var errNoProjectTrust = errors.New("inproc: this session serves no project trust")

// StatusWire is the engine's Status as the ACP seam carries it. Both the
// session-scoped host calls and a project child's project/trust answer with it,
// so a bridge reads one shape whichever child it asked.
func StatusWire(status trust.Status) acpwire.TrustStatus {
	out := acpwire.TrustStatus{
		Root:        status.Root,
		DataDir:     status.DataDir,
		HasConfig:   status.HasConfig,
		Trusted:     status.Trusted,
		NeedsPrompt: status.NeedsPrompt,
		Fingerprint: status.Fingerprint,
		Reviewed:    status.Reviewed,
	}
	if len(status.Files) > 0 {
		out.Files = make([]acpwire.TrustFile, len(status.Files))
		for i, f := range status.Files {
			out.Files[i] = acpwire.TrustFile{Path: f.Path, Kind: f.Kind, SHA256: f.SHA256}
		}
	}
	return out
}

// ProjectTrustAt reports a project's effective trust for the owner of a
// project child: root is the child's own directory and dataDir the data
// directory it was started with.
//
// This is the same engine decision the session-scoped calls report, so a
// bridge's health read, workspace selection and Factory preflight see what the
// project's runtime will do. A failure to read a file is an error, never
// "untrusted": the caller reports it as unavailable.
func ProjectTrustAt(root, dataDir string) (acpwire.TrustStatus, error) {
	if root == "" {
		return acpwire.TrustStatus{}, fmt.Errorf("inproc: the project root is unknown")
	}
	status, err := trust.StatusFor(trust.NewStore(dataDir), root)
	if err != nil {
		return acpwire.TrustStatus{}, err
	}
	return StatusWire(status), nil
}

// AcceptProjectTrustAt records a permanent trust for a project child's own
// root, bound to the revision the operator reviewed, in the data directory the
// child was started with.
//
// A project that changed since the review records nothing and answers Changed
// with the new status. A session trust is refused: it belongs to the terminal
// session that made it, not to the project.
func AcceptProjectTrustAt(root, dataDir, reviewed string, decision trust.Decision) (acpwire.TrustAcceptResult, error) {
	switch decision {
	case trust.DecisionTrustPermanent:
	case trust.DecisionDontTrust:
		status, err := ProjectTrustAt(root, dataDir)
		return acpwire.TrustAcceptResult{Status: status}, err
	default:
		return acpwire.TrustAcceptResult{}, fmt.Errorf(
			"inproc: a session trust stays with the terminal session that made it; accept trust_permanent or dont_trust")
	}
	after, err := trust.Accept(trust.NewStore(dataDir), root, reviewed)
	result := acpwire.TrustAcceptResult{Status: StatusWire(after)}
	if errors.Is(err, trust.ErrReviewChanged) {
		result.Changed = true
		return result, nil
	}
	if err != nil {
		return result, err
	}
	return result, nil
}

// TrustPrompt is the trust prompt's whole answer: the directory whose trust
// decision is pending, "" when none is, whether a trust applies to the running
// session in place, and the project's executable hooks awaiting review even
// before folder trust. A settled prompt names no directory.
func (h *Host) TrustPrompt() acpwire.TrustPromptResult {
	h.mu.Lock()
	dir := h.deps.TrustPrompt
	if h.trustSettled {
		dir = ""
	}
	inPlace := dir != "" && h.deps.ApplyTrust != nil
	trustHooks := h.deps.TrustHooks
	h.mu.Unlock()
	res := acpwire.TrustPromptResult{Dir: dir, InPlace: inPlace}
	if trustHooks != nil {
		hooks, err := trustHooks()
		if err != nil {
			// Discovery failure reports unavailable without granting hooks.
			res.Hooks = []acpwire.HookInfo{{State: "unavailable", Reason: err.Error()}}
		} else {
			res.Hooks = hooks
		}
	}
	return res
}

// ProjectTrust reports the session's project trust as the engine decides it:
// the effective decision, the revision an operator would be reviewing, and the
// files that revision covers (plan 6 task 1).
//
// It is read-only and it always reports the session's own project: the answer
// is built from the runtime's working directory and its configured data
// directory, so nothing a caller sends can point it at another checkout. A
// session whose runtime does not serve trust answers errNoProjectTrust, which
// the bridge reports as "unavailable" rather than as untrusted.
func (h *Host) ProjectTrust(ctx context.Context) (acpwire.TrustStatus, error) {
	h.mu.Lock()
	read := h.deps.ProjectTrust
	h.mu.Unlock()
	if read == nil {
		return acpwire.TrustStatus{}, errNoProjectTrust
	}
	return read(ctx)
}

// AcceptProjectTrust settles the session's project trust from an owner client:
// a permanent trust bound to the revision the operator reviewed, or a decline,
// which records nothing.
//
// A revision that no longer matches the project on disk comes back as
// Changed with the new status and no error: the decision applies to what was
// reviewed, and what was reviewed is gone, so the caller shows the new review.
// A permanent trust is applied to the running session in place through the
// same path the prompt's trust uses.
func (h *Host) AcceptProjectTrust(ctx context.Context, reviewed string, decision acpwire.TrustDecision) (acpwire.TrustAcceptResult, error) {
	return h.AcceptProjectTrustWithHooks(ctx, reviewed, decision, nil)
}

// AcceptProjectTrustWithHooks is AcceptProjectTrust with the explicit hook
// selections the operator made on the same trust screen. Every selection is
// validated against current fingerprints before anything is recorded; a
// selection-free request keeps the legacy callback path.
func (h *Host) AcceptProjectTrustWithHooks(ctx context.Context, reviewed string, decision acpwire.TrustDecision, selections []acpwire.HookSelection) (acpwire.TrustAcceptResult, error) {
	switch decision {
	case acpwire.TrustPermanent, acpwire.TrustDecline:
	case acpwire.TrustSession:
		// A session trust belongs to the terminal session that made it, which
		// is a different conversation from this one: accepting it here would
		// extend a temporary answer past the session it was given for.
		return acpwire.TrustAcceptResult{}, fmt.Errorf(
			"inproc: a session trust stays with the terminal session that made it; accept trust_permanent or dont_trust")
	default:
		return acpwire.TrustAcceptResult{}, fmt.Errorf("inproc: unknown trust decision %q", decision)
	}

	h.mu.Lock()
	accept := h.deps.AcceptProjectTrust
	acceptHooks := h.deps.AcceptWithHooks
	trustHooks := h.deps.TrustHooks
	h.mu.Unlock()
	if len(selections) == 0 {
		if accept == nil {
			return acpwire.TrustAcceptResult{}, errNoProjectTrust
		}
		return accept(ctx, reviewed, trust.Decision(decision))
	}
	if err := validateHookSelections(trustHooks, selections); err != nil {
		if errors.Is(err, errHookSelectionStale) {
			// The review moved since it was displayed: record nothing and
			// answer the same Changed contract with refreshed hooks as the
			// project-child path, so the client re-renders the new review.
			return acpwire.TrustAcceptResult{Status: h.refreshedTrustStatus(ctx, trustHooks), Changed: true}, nil
		}
		return acpwire.TrustAcceptResult{}, err
	}
	if acceptHooks == nil {
		return acpwire.TrustAcceptResult{}, errNoProjectTrust
	}
	return acceptHooks(ctx, reviewed, trust.Decision(decision), selections)
}

// refreshedTrustStatus builds the current folder status with its executable
// hooks for a changed-review answer. A folder read failure leaves the folder
// fields empty rather than inventing trust; the hook list still refreshes.
func (h *Host) refreshedTrustStatus(ctx context.Context, trustHooks func() ([]acpwire.HookInfo, error)) acpwire.TrustStatus {
	status := acpwire.TrustStatus{}
	if read := h.projectTrustReader(); read != nil {
		if s, err := read(ctx); err == nil {
			status = s
		}
	}
	if trustHooks != nil {
		hooks, herr := trustHooks()
		if herr != nil {
			status.Hooks = []acpwire.HookInfo{{State: "unavailable", Reason: herr.Error()}}
		} else {
			status.Hooks = hooks
		}
	}
	return status
}

// projectTrustReader returns the session's project trust reader, if wired.
func (h *Host) projectTrustReader() func(context.Context) (acpwire.TrustStatus, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.deps.ProjectTrust
}

// DecideTrust records the user's trust decision for dir. Only the directory
// the prompt names can be decided, and only with one of the three decisions.
// With Deps.ApplyTrust set the decision applies to the running session in
// place: a trust calls it once and settles the prompt, a decline changes
// nothing, and a failure leaves the prompt pending.
func (h *Host) DecideTrust(ctx context.Context, dir string, decision acpwire.TrustDecision) error {
	return h.DecideTrustWithHooks(ctx, dir, decision, nil)
}

// DecideTrustWithHooks is DecideTrust with the explicit hook selections shown
// on the same prompt. Every selection is validated against current
// fingerprints before any callback runs and no callback is invoked while a
// host lock is held. A request with no selections keeps the legacy callback
// path exactly.
func (h *Host) DecideTrustWithHooks(ctx context.Context, dir string, decision acpwire.TrustDecision, selections []acpwire.HookSelection) error {
	h.mu.Lock()
	pending := h.deps.TrustPrompt
	decide := h.deps.DecideTrust
	apply := h.deps.ApplyTrust
	applyHooks := h.deps.ApplyTrustWithHooks
	trustHooks := h.deps.TrustHooks
	h.mu.Unlock()
	legacyAvailable := decide != nil || apply != nil
	available := legacyAvailable || (len(selections) > 0 && applyHooks != nil)
	if pending == "" || !available {
		return errNoTrustDecision
	}
	if dir != pending {
		return fmt.Errorf("inproc: no trust decision is pending for %s", dir)
	}
	switch decision {
	case acpwire.TrustPermanent, acpwire.TrustSession, acpwire.TrustDecline:
	default:
		return fmt.Errorf("inproc: unknown trust decision %q", decision)
	}

	if len(selections) > 0 {
		if applyHooks == nil {
			return fmt.Errorf("inproc: no trust path serves hook selections")
		}
		// Hold the trust lock across the settled check, validation and the
		// callback so a late or duplicated answer from a stale screen cannot
		// overwrite a decision another client already settled, and a decline
		// and an approval cannot interleave.
		h.trustMu.Lock()
		defer h.trustMu.Unlock()
		h.mu.Lock()
		settled := h.trustSettled
		h.mu.Unlock()
		if settled {
			return nil
		}
		if err := validateHookSelections(trustHooks, selections); err != nil {
			return err
		}
		if err := applyHooks(ctx, trust.Decision(decision), selections); err != nil {
			return err
		}
		// An explicit decline still persists the displayed hook declines, but
		// the folder prompt stays pending so the session asks again.
		if decision == acpwire.TrustDecline {
			return nil
		}
		h.mu.Lock()
		h.trustSettled = true
		h.mu.Unlock()
		return nil
	}

	if !legacyAvailable {
		return errNoTrustDecision
	}
	if apply == nil {
		decide(trust.Decision(decision))
		return nil
	}
	// A decline records nothing: the prompt stays pending, so the session
	// asks again.
	if decision == acpwire.TrustDecline {
		return nil
	}
	h.trustMu.Lock()
	defer h.trustMu.Unlock()
	h.mu.Lock()
	settled := h.trustSettled
	h.mu.Unlock()
	// One answer wins: a later answer to a settled prompt succeeds without
	// effect.
	if settled {
		return nil
	}
	if err := apply(ctx, trust.Decision(decision)); err != nil {
		return err
	}
	h.mu.Lock()
	h.trustSettled = true
	h.mu.Unlock()
	return nil
}

// Tools names every tool the session's registry holds, sorted. It reports
// false while the session has no registry. A closed session keeps answering
// with its final value (C4).
func (s *Session) Tools() ([]string, bool) {
	if s.tools == nil {
		return nil, false
	}
	names, ok := s.tools()
	if !ok {
		return nil, false
	}
	// The runtime's names are its own: copy them so a caller cannot change
	// what the next read returns.
	return append([]string(nil), names...), true
}
