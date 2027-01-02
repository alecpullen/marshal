package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"marshal/web/bridge/contract"
)

// TrustUnavailable is the trust a project reports when the bridge could not
// obtain the engine's answer. It is deliberately distinct from "untrusted":
// one says the project's config is not trusted, the other says nobody managed
// to ask the engine, and Studio shows them differently (plan 6 task 1).
const TrustUnavailable = "unavailable"

// trustFile is one file a trust decision covers, as project/trust reports it.
type trustFile struct {
	// Path is the file as the operator sees it, relative to the project root.
	Path string `json:"path"`
	// Kind is "config" or "workspace".
	Kind string `json:"kind"`
	// SHA256 is the file's digest.
	SHA256 string `json:"sha256,omitempty"`
}

// trustStatus is project/trust's answer as the bridge reads it: the engine's
// effective trust for a project, the revision a review is of, and the files
// that revision covers.
//
// It is the engine's own answer, asked of the project's child over ACP. The
// bridge does not reimplement the engine's hashing or its store rules: those
// live in internal/trust, and this is the copy of the answer the JSON seam
// carries.
type trustStatus struct {
	// Root is the canonical project root the store keys on.
	Root string `json:"root"`
	// DataDir is the data directory the store was read from.
	DataDir string `json:"dataDir,omitempty"`
	// HasConfig reports whether trust gates anything here.
	HasConfig bool `json:"hasConfig"`
	// Trusted is the effective decision.
	Trusted bool `json:"trusted"`
	// NeedsPrompt reports that trust is absent or the content changed.
	NeedsPrompt bool `json:"needsPrompt,omitempty"`
	// Fingerprint is the revision a review is of.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Reviewed is the revision the stored record granted.
	Reviewed string `json:"reviewed,omitempty"`
	// Files are the files Fingerprint covers.
	Files []trustFile `json:"files,omitempty"`
	// Hooks are the project's executable hooks awaiting review, carried
	// beside the files so one trust screen shows both.
	Hooks []contract.HookInfo `json:"hooks,omitempty"`
}

// trustAcceptResult is project/trust_accept's answer: the project's trust
// after the decision, and whether it was refused because the reviewed revision
// no longer matched.
type trustAcceptResult struct {
	Status  trustStatus `json:"status"`
	Changed bool        `json:"changed,omitempty"`
}

// projectTrustState is a status as the contract's trust states: "na" when
// trust gates nothing, "trusted" when the engine grants it, and "untrusted"
// otherwise.
func projectTrustState(status trustStatus) string {
	switch {
	case !status.HasConfig:
		return "na"
	case status.Trusted:
		return "trusted"
	default:
		return "untrusted"
	}
}

// projectTrustStatus asks a registered project's own child for the engine's
// effective trust: the decision the project's runtime acts on, the revision a
// review is of, and the files that revision covers.
//
// root is a registered project the bridge already resolved from its own
// registry. The ACP call names no path at all — the child answers for the
// directory it was started in — so nothing a browser sends can become a
// filesystem path here.
func (f *Fleet) projectTrustStatus(ctx context.Context, root string) (trustStatus, error) {
	if err := f.registeredProject(root); err != nil {
		return trustStatus{}, err
	}
	pc, err := f.projectChildFor(ctx, root)
	if err != nil {
		return trustStatus{}, err
	}
	pc.mu.Lock()
	child := pc.child
	pc.mu.Unlock()
	if child == nil {
		return trustStatus{}, fmt.Errorf("bridge: the project child for %s is not running", root)
	}
	raw, err := child.Request(ctx, "project/trust", nil)
	if err != nil {
		return trustStatus{}, err
	}
	var status trustStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		return trustStatus{}, fmt.Errorf("bridge: decode project/trust for %s: %w", root, err)
	}
	return status, nil
}

// projectTrustAccept asks the project's child to settle the project's trust
// from the owner's decision, bound to the revision that was reviewed.
//
// A revision that changed comes back with Changed and no error: the decision
// applied to content that is gone, so the caller shows the new review instead.
func (f *Fleet) projectTrustAccept(ctx context.Context, root, reviewed, decision string, selections []contract.HookSelection) (trustAcceptResult, error) {
	if err := f.registeredProject(root); err != nil {
		return trustAcceptResult{}, err
	}
	pc, err := f.projectChildFor(ctx, root)
	if err != nil {
		return trustAcceptResult{}, err
	}
	pc.mu.Lock()
	child := pc.child
	pc.mu.Unlock()
	if child == nil {
		return trustAcceptResult{}, fmt.Errorf("bridge: the project child for %s is not running", root)
	}
	params := map[string]any{
		"fingerprint": reviewed,
		"decision":    decision,
	}
	if len(selections) > 0 {
		params["hookSelections"] = selections
	}
	raw, err := child.Request(ctx, "project/trust_accept", params)
	if err != nil {
		return trustAcceptResult{}, err
	}
	var result trustAcceptResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return trustAcceptResult{}, fmt.Errorf("bridge: decode project/trust_accept for %s: %w", root, err)
	}
	return result, nil
}

// projectTrust reports a project's trust for display only: the project list's
// badge and a planner record's trust field.
//
// It is not a decision and never gates anything: every gate in this package —
// project health, workspace selection and the Factory preflight — reads
// projectTrustStatus, which asks the engine. This reads the store and the
// config's presence directly, without recomputing the config hash, so it can
// call a project trusted after its config changed; the badge is a hint, and
// the engine's answer is the truth (finding F08).
//
// The file is read directly rather than through internal/trust on purpose: the
// bridge's value is that it is an ordinary external ACP client, and importing
// marshal internals for a badge would give that up.
func projectTrust(root string) string {
	if _, err := os.Stat(filepath.Join(root, ".marshal", "config.toml")); err != nil {
		return "na"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return TrustUnavailable
	}
	data, err := os.ReadFile(filepath.Join(home, ".local", "share", "marshal", "trust.json"))
	if err != nil {
		return "untrusted"
	}
	var records map[string]struct {
		Trusted bool `json:"trusted"`
	}
	if json.Unmarshal(data, &records) != nil {
		return "untrusted"
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolved = root
	}
	if rec, ok := records[resolved]; ok && rec.Trusted {
		return "trusted"
	}
	if rec, ok := records[root]; ok && rec.Trusted {
		return "trusted"
	}
	return "untrusted"
}
