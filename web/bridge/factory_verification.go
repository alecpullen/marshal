package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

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

// factoryPrePublishFrozen answers the descriptor an approval in force froze for
// its selected profile, or nil when no profile is selected.
func factoryPrePublishFrozen(i FactoryItem) *FactoryPrePublishProfile {
	if len(i.Approvals) == 0 {
		return nil
	}
	return i.Approvals[len(i.Approvals)-1].PrePublish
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
	return &cp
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
