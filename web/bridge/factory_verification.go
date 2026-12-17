package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// The bridge's half of the approved verification profiles (design D1, D2).
// web/ is standard-library-only and cannot import acpwire or the agent's
// verification package, so the wire shapes are mirrored here. The bridge never
// chooses a command: it resolves a profile name against the host's catalog and
// freezes the descriptor the host computed, including its settings digest.

const (
	factoryVerificationProfilesMethod = "host/verification_profiles"
	factoryVerificationRunMethod      = "session/verification_run"
	// factoryVerificationProfilesTimeout bounds one host/verification_profiles
	// call: reading the user config and hashing the executables is local work.
	factoryVerificationProfilesTimeout = 15 * time.Second
)

// factoryVerificationProfileWire is one host descriptor as host/verification_profiles
// returns it.
type factoryVerificationProfileWire struct {
	Name                string   `json:"name"`
	Argv                []string `json:"argv"`
	Projects            []string `json:"projects,omitempty"`
	WorkspaceCapability string   `json:"workspaceCapability"`
	TimeoutSeconds      int      `json:"timeoutSeconds"`
	Executable          string   `json:"executable,omitempty"`
	ExecutableDigest    string   `json:"executableDigest,omitempty"`
	Image               string   `json:"image,omitempty"`
	Digest              string   `json:"digest"`
	Available           bool     `json:"available"`
	Reason              string   `json:"reason,omitempty"`
	Cases               []string `json:"cases,omitempty"`
}

type factoryVerificationCapabilityWire struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Backend   string `json:"backend,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type factoryVerificationProfilesResult struct {
	Capability    factoryVerificationCapabilityWire `json:"capability"`
	Profiles      []factoryVerificationProfileWire  `json:"profiles"`
	CatalogDigest string                            `json:"catalogDigest,omitempty"`
}

// factoryVerificationProfiles asks the control agent for the user catalog's
// descriptors for one canonical project.
func (a *factoryAPI) factoryVerificationProfiles(ctx context.Context, root string) (factoryVerificationProfilesResult, error) {
	if a == nil || a.fleet == nil {
		return factoryVerificationProfilesResult{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	params := map[string]any{}
	if strings.TrimSpace(root) != "" {
		canonical, err := factoryCanonicalRoot(root)
		if err != nil {
			return factoryVerificationProfilesResult{}, factoryConfigRefusal("config.projectRoot", "project root is not usable: "+err.Error(), err)
		}
		params["root"] = canonical
	}
	callCtx, cancel := context.WithTimeout(ctx, factoryVerificationProfilesTimeout)
	defer cancel()
	raw, err := a.fleet.controlCall(callCtx, factoryVerificationProfilesMethod, params, false)
	if err != nil {
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			return factoryVerificationProfilesResult{}, fmt.Errorf("%w: verification profiles are not available on this agent (%v)", errFactoryConfig, err)
		}
		return factoryVerificationProfilesResult{}, fmt.Errorf("%w: verification profiles unavailable: %v", ErrFactoryUnavailable, err)
	}
	var res factoryVerificationProfilesResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return factoryVerificationProfilesResult{}, fmt.Errorf("%w: decode verification profiles: %v", ErrFactoryUnavailable, err)
	}
	return res, nil
}

// factoryCanonicalRoot canonicalises a project root the same way the host's
// catalog does, so an allowed-projects comparison never depends on a spelling.
func factoryCanonicalRoot(root string) (string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return "", errors.New("project root is empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = filepath.Clean(resolved)
	}
	return abs, nil
}

// factoryResolvePrePublish resolves one profile name for a canonical project
// into the descriptor an approval freezes. It refuses an unknown name, a
// profile not allowed on the project, an unavailable profile, and a host that
// cannot meet the named capability.
func (a *factoryAPI) factoryResolvePrePublish(ctx context.Context, root, name string) (*FactoryPrePublishProfile, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil
	}
	if err := factoryValidatePrePublishProfileName(name); err != nil {
		return nil, factoryInputRefusal("config.prePublishProfile", err.Error())
	}
	res, err := a.factoryVerificationProfiles(ctx, root)
	if err != nil {
		return nil, err
	}
	canonical, err := factoryCanonicalRoot(root)
	if err != nil {
		return nil, factoryConfigRefusal("config.projectRoot", "project root is not usable", err)
	}
	var found *factoryVerificationProfileWire
	for n := range res.Profiles {
		p := &res.Profiles[n]
		if p.Name != name {
			continue
		}
		allowed := false
		for _, project := range p.Projects {
			if c, err := factoryCanonicalRoot(project); err == nil && c == canonical {
				allowed = true
				break
			}
		}
		if allowed {
			found = p
		}
		break
	}
	if found == nil {
		return nil, factoryConfigRefusal("config.prePublishProfile",
			fmt.Sprintf("verification profile %q is not in the user config catalog for this project", name), nil)
	}
	if !found.Available {
		reason := strings.TrimSpace(found.Reason)
		if reason == "" {
			reason = "the profile is unavailable on this host"
		}
		return nil, factoryConfigRefusal("config.prePublishProfile",
			fmt.Sprintf("verification profile %q is unavailable: %s", name, reason), nil)
	}
	if res.Capability.Available == false && found.WorkspaceCapability != "" {
		reason := strings.TrimSpace(res.Capability.Reason)
		if reason == "" {
			reason = "the host cannot provide workspace isolation"
		}
		return nil, factoryConfigRefusal("config.prePublishProfile",
			fmt.Sprintf("verification workspace capability %q is unavailable: %s", found.WorkspaceCapability, reason), nil)
	}
	return &FactoryPrePublishProfile{
		Name:                found.Name,
		Argv:                append([]string(nil), found.Argv...),
		Projects:            append([]string(nil), found.Projects...),
		WorkspaceCapability: found.WorkspaceCapability,
		TimeoutSeconds:      found.TimeoutSeconds,
		Executable:          found.Executable,
		ExecutableDigest:    found.ExecutableDigest,
		Image:               found.Image,
		Digest:              found.Digest,
		Available:           found.Available,
		Reason:              found.Reason,
		Cases:               append([]string(nil), found.Cases...),
	}, nil
}

// factoryValidatePrePublishProfileName refuses a selection that cannot be a
// catalog name: empty, padded, or carrying whitespace or a path separator. A
// plan or project default selects a name, never a path.
func factoryValidatePrePublishProfileName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return errors.New("the pre-publish profile name is empty")
	}
	if trimmed != name || strings.ContainsAny(name, " \t\r\n/\\") {
		return fmt.Errorf("pre-publish profile %q must be one name token, not a path", name)
	}
	return nil
}

// factoryValidatePrePublish refuses a configuration that selects both a legacy
// command check and a profile, or selects a profile the catalog does not allow
// here. It is called on every preflight (create, replacement, dry run, follow-up
// confirmation), so an unknown alias is refused where the draft is written and
// again where it is approved.
func (a *factoryAPI) factoryValidatePrePublish(ctx context.Context, c FactoryConfig) error {
	if c.PrePublishProfile == "" {
		return nil
	}
	if c.PrePushCheck != nil {
		return factoryInputRefusal("config.prePublishProfile", "select either prePushCheck or prePublishProfile, not both")
	}
	if err := factoryValidatePrePublishProfileName(c.PrePublishProfile); err != nil {
		return factoryInputRefusal("config.prePublishProfile", err.Error())
	}
	if _, err := a.factoryResolvePrePublish(ctx, c.ProjectRoot, c.PrePublishProfile); err != nil {
		return err
	}
	return nil
}

// factoryVerificationCatalogDigest asks the control agent for the version of the
// whole user catalog, for the factory settings version. A host without the
// method contributes nothing, so an older daemon keeps the exact version it had.
func (a *factoryAPI) factoryVerificationCatalogDigest(ctx context.Context) string {
	if a == nil || a.fleet == nil || (a.fleet.newControl == nil && strings.TrimSpace(a.fleet.marshalBin) == "") {
		return ""
	}
	res, err := a.factoryVerificationProfiles(ctx, "")
	if err != nil {
		return ""
	}
	return res.CatalogDigest
}

// factoryClonePrePublish copies a frozen profile descriptor so an approval
// append never shares slices with the command that carried it.
func factoryClonePrePublish(p *FactoryPrePublishProfile) *FactoryPrePublishProfile {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Argv = append([]string(nil), p.Argv...)
	cp.Projects = append([]string(nil), p.Projects...)
	cp.Cases = append([]string(nil), p.Cases...)
	return &cp
}

// factoryResolveAcceptanceCriteria resolves a draft's or an approval's
// structured criteria against the host's allowed profile descriptors. It
// refuses an unknown or disallowed profile, a profile the host reports
// unavailable, a case ID the profile does not declare, and — when approving,
// or when a draft selects required mode — a host that cannot run profiles.
//
// The returned resolved list is what an approval freezes; the evidence list is
// what a dry run reports. Neither carries a host path, executable or command,
// and a refusal never embeds one, so redaction holds at both boundaries.
func (a *factoryAPI) factoryResolveAcceptanceCriteria(ctx context.Context, root string, criteria []FactoryAcceptanceCriterion, approving bool) ([]FactoryResolvedAcceptanceCriterion, []FactoryDryRunAcceptanceCriterion, error) {
	if len(criteria) == 0 {
		return nil, nil, nil
	}
	// Shape first, so a malformed criterion is refused by the same rules a
	// create and a journal replay use.
	if err := factoryNormalizeAcceptanceCriteria(criteria); err != nil {
		return nil, nil, err
	}
	res, err := a.factoryVerificationProfiles(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	canonical, err := factoryCanonicalRoot(root)
	if err != nil {
		return nil, nil, factoryConfigRefusal("acceptanceCriteria", "project root is not usable", err)
	}
	resolved := make([]FactoryResolvedAcceptanceCriterion, 0, len(criteria))
	evidence := make([]FactoryDryRunAcceptanceCriterion, 0, len(criteria))
	for n, c := range criteria {
		field := fmt.Sprintf("acceptanceCriteria[%d]", n)
		var found *factoryVerificationProfileWire
		for i := range res.Profiles {
			p := &res.Profiles[i]
			if p.Name != c.Profile {
				continue
			}
			allowed := false
			for _, project := range p.Projects {
				if canon, err := factoryCanonicalRoot(project); err == nil && canon == canonical {
					allowed = true
					break
				}
			}
			if allowed {
				found = p
			}
			break
		}
		if found == nil {
			return nil, nil, factoryConfigRefusal(field+".profile",
				fmt.Sprintf("verification profile %q is not in the user config catalog for this project", c.Profile), nil)
		}
		if !found.Available {
			return nil, nil, factoryConfigRefusal(field+".profile",
				fmt.Sprintf("verification profile %q is unavailable on this host", c.Profile), nil)
		}
		if strings.TrimSpace(found.Digest) == "" {
			return nil, nil, factoryConfigRefusal(field+".profile",
				fmt.Sprintf("verification profile %q has no resolved descriptor digest", c.Profile), nil)
		}
		declared := false
		for _, caseID := range found.Cases {
			if caseID == c.CaseID {
				declared = true
				break
			}
		}
		if !declared {
			return nil, nil, factoryConfigRefusal(field+".caseId",
				fmt.Sprintf("case %q is not defined by verification profile %q", c.CaseID, c.Profile), nil)
		}
		capable := res.Capability.Available && (found.WorkspaceCapability == "" ||
			res.Capability.Name == "" || found.WorkspaceCapability == res.Capability.Name)
		if approving && !capable {
			return nil, nil, factoryConfigRefusal(field+".mode",
				fmt.Sprintf("criterion %q cannot run: the host cannot run verification profiles", c.ID), nil)
		}
		if c.Mode == FactoryAcceptanceModeRequired && !capable {
			return nil, nil, factoryConfigRefusal(field+".mode",
				fmt.Sprintf("required criterion %q cannot run on this host; select observe until execution is available", c.ID), nil)
		}
		assertion := strings.TrimSpace(c.Assertion)
		resolved = append(resolved, FactoryResolvedAcceptanceCriterion{
			ID: c.ID, Assertion: assertion, Profile: c.Profile,
			ProfileDigest: found.Digest, CaseID: c.CaseID, Mode: c.Mode,
		})
		ev := FactoryDryRunAcceptanceCriterion{
			ID: c.ID, Assertion: assertion, Profile: c.Profile,
			ProfileDigest: found.Digest, WorkspaceCapability: found.WorkspaceCapability,
			CaseID: c.CaseID, Mode: c.Mode, Runnable: capable,
		}
		if !capable {
			ev.Reason = "the host cannot run verification profiles"
		}
		evidence = append(evidence, ev)
	}
	return resolved, evidence, nil
}

// factoryValidateAcceptanceCriteria is the validation half of the resolver: a
// draft or approval is refused with the same field and reason a dry run would
// answer.
func (a *factoryAPI) factoryValidateAcceptanceCriteria(ctx context.Context, root string, criteria []FactoryAcceptanceCriterion, approving bool) error {
	_, _, err := a.factoryResolveAcceptanceCriteria(ctx, root, criteria, approving)
	return err
}

// DryRunAcceptanceCriteria resolves one draft's criteria into the evidence a
// dry run reports. It is the read-only half of factoryResolveAcceptanceCriteria.
func (a *factoryAPI) DryRunAcceptanceCriteria(root string, criteria []FactoryAcceptanceCriterion) ([]FactoryDryRunAcceptanceCriterion, error) {
	_, evidence, err := a.factoryResolveAcceptanceCriteria(context.Background(), root, criteria, false)
	return evidence, err
}

// factoryFreezeAcceptanceCriteria resolves criteria for an approval outside the
// journal's lock and returns the frozen list and the digest that binds it.
func (a *factoryAPI) factoryFreezeAcceptanceCriteria(ctx context.Context, root string, criteria []FactoryAcceptanceCriterion) ([]FactoryResolvedAcceptanceCriterion, string, error) {
	resolved, _, err := a.factoryResolveAcceptanceCriteria(ctx, root, criteria, true)
	if err != nil {
		return nil, "", err
	}
	return resolved, factoryAcceptanceCriteriaDigest(resolved), nil
}

// factoryVerificationRunWire is the result session/verification_run returns.
type factoryVerificationRunWire struct {
	Evidence contract.FactoryVerificationEvidence `json:"evidence"`
}

// factoryPrePublishExecutor runs one approved profile against a worker's
// committed candidate through the worker's own session. It is a seam so a test
// can state the typed evidence a slow, stale or failed run returns without a
// live agent process.
type factoryPrePublishExecutor interface {
	RunPrePublish(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, profile *FactoryPrePublishProfile, base, head, tree string) (FactoryVerificationEvidence, error)
}

// verifyPrePublish is the production adapter's half: one session/verification_run
// call to the worker's agent, carrying only machine-owned identities and the
// frozen profile digest. The agent derives the checkout and project from the
// owned session, so the bridge passes no path or command.
func (f *factoryEffects) verifyPrePublish(ctx context.Context, item FactoryItem, e FactoryEffect, worker FactoryWorker, profile *FactoryPrePublishProfile, base, head, tree string) (FactoryVerificationEvidence, error) {
	if f != nil && f.prePublish != nil {
		return f.prePublish.RunPrePublish(ctx, item, e, worker, profile, base, head, tree)
	}
	if f == nil || f.fleet == nil {
		return FactoryVerificationEvidence{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	if profile == nil || profile.Name == "" || profile.Digest == "" {
		return FactoryVerificationEvidence{}, fmt.Errorf("%w: frozen profile descriptor missing", ErrFactoryRefused)
	}
	workerID := strings.TrimSpace(worker.AgentID)
	if workerID == "" {
		workerID = strings.TrimSpace(worker.SessionID)
	}
	if workerID == "" {
		return FactoryVerificationEvidence{}, fmt.Errorf("%w: worker session missing", ErrFactoryRefused)
	}
	revision := e.ApprovalRevision
	if len(item.Approvals) > 0 {
		revision = item.Approvals[len(item.Approvals)-1].Revision
	}
	params := map[string]any{
		"itemId":           item.ID,
		"effectId":         e.ID,
		"approvalRevision": revision,
		"profileDigest":    profile.Digest,
		"baseSha":          base,
		"headSha":          head,
		"treeSha":          tree,
		"phase":            "prepublish",
	}
	raw, err := f.fleet.agentCall(ctx, workerID, factoryVerificationRunMethod, "verification_run", params)
	if err != nil {
		return FactoryVerificationEvidence{}, err
	}
	var res factoryVerificationRunWire
	if err := json.Unmarshal(raw, &res); err != nil {
		return FactoryVerificationEvidence{}, fmt.Errorf("decode verification evidence: %w", err)
	}
	return res.Evidence, nil
}

// The bounds of one acceptance evaluation (design D4): five minutes total wall
// time for every criterion, a bounded diagnostic and a bounded set of safe
// artifact references. The evidence a criterion keeps is history, never
// truncated away silently.
const (
	factoryAcceptanceEvalBudget      = 5 * time.Minute
	factoryCriterionDiagnosticLimit  = 8 << 10
	factoryCriterionEvidenceHistory  = 24
	factoryCriterionArtifactsLimit   = 8
	factoryCriterionArtifactMaxBytes = 256
)

// factoryAcceptanceExecutor runs one approved criterion against the worker's
// committed candidate through the worker's own session. It is a seam so a test
// can state the typed evidence a timeout, a cancellation or a stale answer
// returns without a live agent process.
type factoryAcceptanceExecutor interface {
	RunCriterion(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, criterion FactoryResolvedAcceptanceCriterion, base, head, tree string) (FactoryVerificationEvidence, error)
}

// runCriterionVerification is the production path: one session/verification_run
// call to the worker's agent, carrying only machine-owned identities, the
// frozen profile digest and the approved case. The agent derives the checkout
// and project from the owned session, so the bridge passes no path or command.
func (f *factoryEffects) runCriterionVerification(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, criterion FactoryResolvedAcceptanceCriterion, base, head, tree string) (FactoryVerificationEvidence, error) {
	if f != nil && f.acceptance != nil {
		return f.acceptance.RunCriterion(ctx, item, effect, worker, criterion, base, head, tree)
	}
	if f == nil || f.fleet == nil {
		return FactoryVerificationEvidence{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	if strings.TrimSpace(criterion.ProfileDigest) == "" || strings.TrimSpace(criterion.CaseID) == "" {
		return FactoryVerificationEvidence{}, fmt.Errorf("%w: the criterion has no frozen profile digest or case", ErrFactoryRefused)
	}
	workerID := strings.TrimSpace(worker.AgentID)
	if workerID == "" {
		workerID = strings.TrimSpace(worker.SessionID)
	}
	if workerID == "" {
		return FactoryVerificationEvidence{}, fmt.Errorf("%w: worker session missing", ErrFactoryRefused)
	}
	revision := effect.ApprovalRevision
	if len(item.Approvals) > 0 {
		revision = item.Approvals[len(item.Approvals)-1].Revision
	}
	params := map[string]any{
		"itemId":           item.ID,
		"effectId":         effect.ID,
		"approvalRevision": revision,
		"profileDigest":    criterion.ProfileDigest,
		"caseId":           criterion.CaseID,
		"baseSha":          base,
		"headSha":          head,
		"treeSha":          tree,
		"phase":            "acceptance",
	}
	raw, err := f.fleet.agentCall(ctx, workerID, factoryVerificationRunMethod, "verification_run", params)
	if err != nil {
		return FactoryVerificationEvidence{}, err
	}
	var res factoryVerificationRunWire
	if err := json.Unmarshal(raw, &res); err != nil {
		return FactoryVerificationEvidence{}, fmt.Errorf("decode verification evidence: %w", err)
	}
	return res.Evidence, nil
}

// factoryVerifyCriteria evaluates every approved criterion sequentially against
// the exact candidate within one five-minute wall deadline (design D4). Intent
// was journalled before dispatch, and every exit records explicit typed
// evidence: a verifier verdict separated from candidate output, timed_out when
// the deadline passed, interrupted when the parent was cancelled, and
// unavailable when the host or the criterion could not run. Every result is
// bound to the criterion, candidate, environment, revision and profile, and
// cleanup belongs to the isolated runner on every exit.
func (f *factoryEffects) verifyCriteria(ctx context.Context, item FactoryItem, e FactoryEffect) FactoryOutcome {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	approval := factoryCriteriaApproval(item)
	if approval == nil || len(approval.AcceptanceCriteria) == 0 {
		out.Error = "the item has no approved acceptance criteria to evaluate"
		return out
	}
	base, head, tree := "", "", ""
	if len(item.Rounds) > 0 {
		r := item.Rounds[len(item.Rounds)-1]
		base, head, tree = r.BaseSHA, r.HeadSHA, r.TreeSHA
	}
	if head == "" {
		head = e.ExpectedHead
	}
	if base == "" {
		base = e.ExpectedBase
	}
	worker := FactoryWorker{}
	if e.Worker != nil {
		worker = *e.Worker
	} else if w := factoryWorker(item, "implementer"); w != nil {
		worker = *w
	}
	deadline, cancel := context.WithTimeout(ctx, factoryAcceptanceEvalBudget)
	defer cancel()
	for _, criterion := range approval.AcceptanceCriteria {
		ev := FactoryCriterionEvidence{
			ID:               criterion.ID,
			Assertion:        criterion.Assertion,
			Profile:          criterion.Profile,
			ProfileDigest:    criterion.ProfileDigest,
			CaseID:           criterion.CaseID,
			Mode:             criterion.Mode,
			ApprovalRevision: approval.Revision,
			BaseSHA:          base,
			HeadSHA:          head,
			TreeSHA:          tree,
			EffectID:         e.ID,
		}
		switch {
		case ctx.Err() != nil:
			ev.Verdict, ev.ExitReason = "interrupted", "interrupted"
			ev.Diagnostic = "acceptance verification was interrupted before the criterion ran"
		case deadline.Err() != nil:
			ev.Verdict, ev.ExitReason = "timed_out", "timed_out"
			ev.Diagnostic = "the acceptance evaluation reached its five-minute deadline before the criterion ran"
		default:
			raw, err := f.runCriterionVerification(deadline, item, e, worker, criterion, base, head, tree)
			switch {
			case ctx.Err() != nil:
				ev.Verdict, ev.ExitReason = "interrupted", "interrupted"
				ev.Diagnostic = factoryCriterionDiagnostic("acceptance verification was interrupted", item.ProjectRoot)
			case deadline.Err() != nil:
				ev.Verdict, ev.ExitReason = "timed_out", "timed_out"
				ev.Diagnostic = factoryCriterionDiagnostic("the criterion did not finish before the evaluation's five-minute deadline", item.ProjectRoot)
			case err != nil:
				ev.Verdict, ev.ExitReason = "unavailable", "unavailable"
				ev.Diagnostic = factoryCriterionDiagnostic(err.Error(), item.ProjectRoot)
			default:
				// Bind the evidence to the exact criterion, candidate,
				// environment, revision and profile: a result that names
				// another identity is never read as this criterion's result.
				ev.Verdict = factoryCriterionVerdict(raw.Verdict)
				ev.ExitReason = strings.TrimSpace(raw.ExitReason)
				if ev.ExitReason == "" {
					ev.ExitReason = ev.Verdict
				}
				ev.Environment = strings.TrimSpace(raw.Environment)
				ev.DurationMillis = raw.DurationMillis
				ev.Diagnostic = factoryCriterionDiagnostic(raw.Diagnostic, item.ProjectRoot)
				ev.Artifacts = factoryCriterionArtifacts(raw.Artifacts)
				switch {
				case raw.ProfileDigest != "" && raw.ProfileDigest != criterion.ProfileDigest:
					ev.Verdict, ev.ExitReason = "unavailable", "profile_changed"
					ev.Diagnostic = "the verifier answered for another profile digest than the approved criterion"
				case raw.CaseID != "" && raw.CaseID != criterion.CaseID:
					ev.Verdict, ev.ExitReason = "unavailable", "case_mismatch"
					ev.Diagnostic = "the verifier answered for another case than the approved criterion"
				case raw.ApprovalRevision != 0 && raw.ApprovalRevision != approval.Revision:
					ev.Verdict, ev.ExitReason = "unavailable", "revision_changed"
					ev.Diagnostic = "the verifier answered for another approval revision"
				case (raw.HeadSHA != "" && raw.HeadSHA != head) || (raw.TreeSHA != "" && raw.TreeSHA != tree):
					ev.Verdict, ev.ExitReason = "unavailable", "candidate_changed"
					ev.Diagnostic = "the verifier answered for another candidate than the approved head and tree"
				}
			}
		}
		ev.ObservedAt = time.Now().UTC()
		out.Verification = append(out.Verification, ev)
	}
	return out
}

// factoryCriteriaApproval returns the approval in force, or nil.
func factoryCriteriaApproval(i FactoryItem) *FactoryApproval {
	if len(i.Approvals) == 0 {
		return nil
	}
	return &i.Approvals[len(i.Approvals)-1]
}

// factoryCriterionVerdict keeps the closed vocabulary of criterion verdicts:
// a verdict a verifier did not name as one of them is unavailable, never a
// pass.
func factoryCriterionVerdict(v string) string {
	switch strings.TrimSpace(v) {
	case "passed", "failed", "unavailable", "timed_out", "interrupted":
		return strings.TrimSpace(v)
	}
	return "unavailable"
}

// factoryCriterionDiagnostic bounds and sanitizes a criterion diagnostic: the
// project's absolute path is redacted and the tail is cut to the limit, on a
// rune boundary, so a path escape or unbounded output is never serialized.
func factoryCriterionDiagnostic(s, projectRoot string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if projectRoot != "" {
		s = strings.ReplaceAll(s, projectRoot, "<project>")
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
		default:
			b.WriteRune(r)
		}
	}
	s = b.String()
	if len(s) > factoryCriterionDiagnosticLimit {
		cut := len(s) - factoryCriterionDiagnosticLimit
		for cut < len(s) && !utf8.RuneStart(s[cut]) {
			cut++
		}
		s = s[cut:]
	}
	return strings.TrimSpace(s)
}

// factoryCriterionArtifacts keeps only safe artifact references: bounded,
// relative, with no path separator escape, no whitespace and no scheme, so a
// link shown in the Studio can never point outside the recorded references.
func factoryCriterionArtifacts(refs []string) []string {
	var out []string
	for _, ref := range refs {
		if len(out) >= factoryCriterionArtifactsLimit {
			break
		}
		ref = strings.TrimSpace(ref)
		if ref == "" || len(ref) > factoryCriterionArtifactMaxBytes {
			continue
		}
		if strings.ContainsAny(ref, " \t\r\n\x00\\") || strings.HasPrefix(ref, "/") || strings.Contains(ref, "..") || strings.Contains(ref, "://") {
			continue
		}
		out = append(out, ref)
	}
	return out
}

// factoryCriterionIntentEvent is the journal entry recording that the approved
// criteria are about to be evaluated against the exact candidate. It is written
// in the same append that turns the effect from prepared to dispatched, so
// recovery always meets an intent before an outcome.
func factoryCriterionIntentEvent(i FactoryItem, e FactoryEffect, now time.Time) *FactoryEvent {
	if e.Kind != "verify_criteria" {
		return nil
	}
	approval := factoryCriteriaApproval(i)
	if approval == nil || len(approval.AcceptanceCriteria) == 0 {
		return nil
	}
	ids := make([]string, 0, len(approval.AcceptanceCriteria))
	for _, c := range approval.AcceptanceCriteria {
		ids = append(ids, c.ID)
	}
	msg := fmt.Sprintf("acceptance criteria %s requested against %s", strings.Join(ids, ", "), factorySeedShortSHA(e.ExpectedHead))
	return &FactoryEvent{At: now, Kind: "criteria_started", EffectID: e.ID, Message: msg}
}

// factoryMergeCriterionEvidence retains the evidence a completed verification
// effect recorded, keeping the older entries as history so a stale or
// interrupted result remains visible while never counting as the current
// candidate's pass. The retained list is bounded.
func factoryMergeCriterionEvidence(i *FactoryItem, evidence []FactoryCriterionEvidence) {
	for _, ev := range evidence {
		if strings.TrimSpace(ev.ID) == "" {
			continue
		}
		cp := ev
		cp.Artifacts = append([]string(nil), ev.Artifacts...)
		i.Verification = append(i.Verification, cp)
	}
	if n := len(i.Verification) - factoryCriterionEvidenceHistory; n > 0 {
		i.Verification = append([]FactoryCriterionEvidence(nil), i.Verification[n:]...)
	}
}

// factoryCriterionEvidenceFor returns the exact current evidence for one
// approved criterion on the given candidate: matching criterion, approval
// revision, head, tree, profile digest and case, with a recorded verifier
// identity, and observed at or after an explicit retry. A pass for another
// head, revision, profile or case is stale and never returned.
func factoryCriterionEvidenceFor(i FactoryItem, c FactoryResolvedAcceptanceCriterion, revision uint64, head, tree string, retryAfter time.Time) *FactoryCriterionEvidence {
	for n := len(i.Verification) - 1; n >= 0; n-- {
		ev := i.Verification[n]
		if ev.ID != c.ID || ev.ApprovalRevision != revision || ev.HeadSHA != head || ev.TreeSHA != tree ||
			ev.ProfileDigest != c.ProfileDigest || ev.CaseID != c.CaseID || strings.TrimSpace(ev.Environment) == "" {
			continue
		}
		if !retryAfter.IsZero() && !ev.ObservedAt.After(retryAfter) {
			// Evidence observed at or before the person's explicit retry is
			// stale for the gate, while remaining historical.
			continue
		}
		cp := ev
		cp.Artifacts = append([]string(nil), ev.Artifacts...)
		return &cp
	}
	return nil
}

// factoryCriteriaRetryAfter is when the person last asked to run the
// acceptance verification again, or the zero time when they never did. Evidence
// observed before it is stale for the gate, while remaining historical.
func factoryCriteriaRetryAfter(i FactoryItem) time.Time {
	var after time.Time
	for _, ev := range i.History {
		if ev.Kind == "verification_retry" && ev.At.After(after) {
			after = ev.At
		}
	}
	return after
}

// factoryCriteriaAttempted reports whether a verification effect already ran
// for this approval revision and candidate, so the derivation raises the
// decision instead of deriving the same effect forever.
func factoryCriteriaAttempted(i FactoryItem, revision uint64, head string) bool {
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind == "verify_criteria" && e.Status == "completed" && e.ApprovalRevision == revision && (head == "" || e.ExpectedHead == head || e.ExpectedHead == "") {
			return true
		}
	}
	return false
}
