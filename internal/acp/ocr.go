package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/interaction"
	"marshal/internal/ocr"
	"marshal/internal/trust"
)

// ocrDeps are the OCR review seam's injectable dependencies. A zero field
// selects the production dependency: the user-global config, the host
// environment for a named secret, and the isolated OCR runner. A test injects
// fakes so no installed binary, developer environment or provider is touched.
type ocrDeps struct {
	load   func() (config.Config, error)
	lookup ocr.SecretLookup
	run    func(ctx context.Context, req ocr.Request) (ocr.Result, error)
}

// ocrHost is the agent's driver-only OCR surface: profile inspection and the
// one OCR range review bound to a live reviewer session. It is built once per
// agent host, so a session's spawn binding survives reconnects.
type ocrHost struct {
	manager *SessionManager
	load    func() (config.Config, error)
	lookup  ocr.SecretLookup
	run     func(ctx context.Context, req ocr.Request) (ocr.Result, error)
	dataDir string
	// containerized marks a containerized agent host: container workers are
	// unsupported for OCR initially (D1).
	containerized bool
	// leaseDir is the private per-user state directory holding the host's
	// run-slot locks, shared by every ACP child of the user (D3).
	leaseDir string
	// leaseSlots is how many of the host's slots a review may claim.
	leaseSlots int

	mu       sync.Mutex
	bindings map[string]acpwire.OCRWorkerBinding
}

func newOCRHost(cfg runConfig, manager *SessionManager) *ocrHost {
	h := &ocrHost{
		manager:       manager,
		dataDir:       cfg.dataDir,
		containerized: cfg.restrictViewers,
		bindings:      map[string]acpwire.OCRWorkerBinding{},
	}
	home, _ := os.UserHomeDir()
	if h.dataDir == "" && home != "" {
		h.dataDir = config.DataDir(home)
	}
	if h.dataDir != "" {
		h.leaseDir = filepath.Join(h.dataDir, "ocr")
		h.leaseSlots = ocr.MaxHostRuns
	}
	h.load = func() (config.Config, error) {
		if home == "" {
			return config.Config{}, errors.New("no home directory")
		}
		l, err := config.LoadLayers(config.LoadOptions{
			HomeDir: home, SkipProjectConfig: true, WorkingDir: home,
		})
		if err != nil {
			return config.Config{}, err
		}
		return l.Merged, nil
	}
	h.lookup = func(name string) (string, bool) { return os.LookupEnv(name) }
	h.run = func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
		return (&ocr.Runner{}).Run(ctx, req)
	}
	if cfg.ocr != nil {
		if cfg.ocr.load != nil {
			h.load = cfg.ocr.load
		}
		if cfg.ocr.lookup != nil {
			h.lookup = cfg.ocr.lookup
		}
		if cfg.ocr.run != nil {
			h.run = cfg.ocr.run
		}
	}
	return h
}

// bind records the trusted project and worker a session was spawned for.
func (h *ocrHost) bind(sessionID string, b acpwire.OCRWorkerBinding) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	h.bindings[sessionID] = b
	h.mu.Unlock()
}

// binding returns the spawn binding for sessionID.
func (h *ocrHost) binding(sessionID string) (acpwire.OCRWorkerBinding, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, ok := h.bindings[sessionID]
	return b, ok
}

// ocrSpawnParams is the trusted control metadata a driver connection may
// attach to session/new (and load/resume): the trusted project root and worker
// identity a reviewer session is bound to. It is never read from the review
// request.
type ocrSpawnParams struct {
	Cwd       string                    `json:"cwd"`
	SessionID string                    `json:"sessionId"`
	OCRWorker *acpwire.OCRWorkerBinding `json:"ocrWorker,omitempty"`
}

// decodeOCRSpawnBinding extracts and validates the optional trusted worker
// binding from a session lifecycle request. Absent metadata yields no binding.
func decodeOCRSpawnBinding(params json.RawMessage) (acpwire.OCRWorkerBinding, bool, error) {
	if len(bytes.TrimSpace(params)) == 0 {
		return acpwire.OCRWorkerBinding{}, false, nil
	}
	var p ocrSpawnParams
	if err := json.Unmarshal(params, &p); err != nil {
		// The session manager reports malformed lifecycle params itself.
		return acpwire.OCRWorkerBinding{}, false, nil
	}
	if p.OCRWorker == nil {
		return acpwire.OCRWorkerBinding{}, false, nil
	}
	if strings.TrimSpace(p.OCRWorker.Worker) == "" || len(p.OCRWorker.Worker) > 256 || hasControlChars(p.OCRWorker.Worker) {
		return acpwire.OCRWorkerBinding{}, false, errors.New("ocrWorker.worker must be non-empty and bounded")
	}
	if p.OCRWorker.Project == "" || !filepath.IsAbs(p.OCRWorker.Project) {
		return acpwire.OCRWorkerBinding{}, false, errors.New("ocrWorker.project must be an absolute path")
	}
	root, err := filepath.EvalSymlinks(p.OCRWorker.Project)
	if err != nil {
		return acpwire.OCRWorkerBinding{}, false, fmt.Errorf("ocrWorker.project: %v", err)
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return acpwire.OCRWorkerBinding{}, false, errors.New("ocrWorker.project must be a directory")
	}
	return acpwire.OCRWorkerBinding{Project: root, Worker: p.OCRWorker.Worker}, true, nil
}

// createSession wraps session/new for the driving connection: it binds the
// spawned session to the trusted project and worker from the control metadata
// the bridge attached, if any. An ordinary session has no binding and
// session/ocr_review refuses it.
func (h *agentHost) createSession(ctx context.Context, params json.RawMessage) (any, error) {
	b, has, err := decodeOCRSpawnBinding(params)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	res, err := h.manager.Create(ctx, params)
	if err != nil {
		return nil, err
	}
	if has {
		if resp, ok := res.(SessionResponse); ok && resp.SessionID != "" {
			h.ocr.bind(resp.SessionID, b)
		}
	}
	return res, nil
}

// loadSession wraps session/load the same way.
func (h *agentHost) loadSession(ctx context.Context, params json.RawMessage) (any, error) {
	b, has, err := decodeOCRSpawnBinding(params)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	res, err := h.manager.Load(ctx, params)
	if err != nil {
		return nil, err
	}
	if has {
		h.ocr.bind(sessionIDOf(params), b)
	}
	return res, nil
}

// resumeSession wraps session/resume the same way.
func (h *agentHost) resumeSession(ctx context.Context, params json.RawMessage) (any, error) {
	b, has, err := decodeOCRSpawnBinding(params)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	res, err := h.manager.Resume(ctx, params)
	if err != nil {
		return nil, err
	}
	if has {
		h.ocr.bind(sessionIDOf(params), b)
	}
	return res, nil
}

func sessionIDOf(params json.RawMessage) string {
	var p struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return ""
	}
	return p.SessionID
}

// Profiles serves host/ocr_profiles: the user-global OCR profiles as safe
// descriptors. Inspecting a profile never contacts a provider. Path inputs
// and extra fields are rejected.
func (h *ocrHost) Profiles(_ context.Context, params json.RawMessage) (any, error) {
	if err := decodeStrict(params, &struct{}{}); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	cfg, err := h.load()
	if err != nil {
		return nil, serverErrorf("ocr profiles: read config: %v", err)
	}
	names := make([]string, 0, len(cfg.OCR.Profiles))
	for name := range cfg.OCR.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	out := acpwire.OCRProfilesResult{Profiles: make([]acpwire.OCRProfileDescriptor, 0, len(names))}
	for _, name := range names {
		p := cfg.OCR.Profiles[name]
		spec := ocrSpecFromConfig(name, p)
		out.Profiles = append(out.Profiles, acpwire.OCRProfileDescriptor{
			Alias:     name,
			Digest:    spec.Digest(),
			Origin:    endpointOrigin(p.Endpoint),
			Model:     p.Model,
			Version:   p.Version,
			Available: ocr.LocalStatus(spec, h.lookup) == nil,
		})
	}
	return out, nil
}

// Review serves session/ocr_review: one isolated OCR range review bound to a
// live reviewer session. It refuses a viewer (never registered there), an
// unknown session, an unbound/ordinary session, a non-Ask session, an
// untrusted project, an unsupported workspace, a changed profile digest, or a
// revoked grant — none of them invoke the runner.
func (h *ocrHost) Review(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.OCRReviewParams
	if err := decodeStrict(params, &p); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if err := validateOCRReviewParams(&p); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	// A $/cancel_request from the driver ends an in-flight review, so a
	// cancelled or stopped item neither orphans the OCR subprocess nor holds
	// the host-wide lease while it finishes.
	runCtx, cancel := cancellable(ctx)
	defer cancel()
	rt, ok := h.manager.Get(p.SessionID)
	if !ok || rt == nil || rt.State == nil {
		return nil, serverErrorf("ocr review: unknown session %q", p.SessionID)
	}
	binding, ok := h.binding(p.SessionID)
	if !ok || binding.Project == "" || binding.Worker == "" {
		return nil, serverErrorf("ocr review: session %q is not a bridge-bound reviewer session", p.SessionID)
	}
	if mode := rt.State.InteractionState().Mode; mode != interaction.ModeAsk {
		return nil, serverErrorf("ocr review: session %q is not in Ask mode", p.SessionID)
	}
	// An untrusted project: trust-gated content that is not trusted refuses
	// execution. A project without trust-gated config has nothing to trust.
	if status, err := trust.StatusFor(trust.NewStore(h.dataDir), binding.Project); err != nil {
		return nil, serverErrorf("ocr review: project trust unavailable: %v", err)
	} else if status.HasConfig && !status.Trusted {
		return nil, serverErrorf("ocr review: project %q is not trusted", binding.Project)
	}
	checkout, err := h.reviewCheckout(rt)
	if err != nil {
		return nil, serverErrorf("ocr review: %v", err)
	}

	// Recheck grants at dispatch: load the user-global config fresh, confirm
	// the approved digest still matches, and resolve the profile against the
	// trusted project (allowed project, binary/rule digests, secret).
	cfg, err := h.load()
	if err != nil {
		return nil, serverErrorf("ocr review: read config: %v", err)
	}
	cp, err := cfg.OCRProfile(p.Profile)
	if err != nil {
		return nil, invalidParamsError("%v", err)
	}
	spec := ocrSpecFromConfig(p.Profile, cp)
	if spec.Digest() != p.Digest {
		return nil, serverErrorf("ocr review: profile %q changed since it was approved", p.Profile)
	}
	grant, err := ocr.ResolveProfile(spec, ocr.ProjectIdentity{Root: binding.Project}, h.lookup)
	if err != nil {
		return nil, serverErrorf("ocr review: profile %q is not usable: %s", p.Profile, ocr.CodeOf(err))
	}

	// Up to MaxHostRuns OCR runs per host across every ACP child of the user
	// (D3). A review beyond them waits its turn up to MaxLeaseWait, under the
	// request's own context so a pause or stop ends the wait promptly (C1). The
	// lease is released automatically if this process exits abruptly; it is
	// held here through the runner's process cleanup, which finishes before
	// h.run returns.
	lease, lerr := ocr.WaitLease(runCtx, h.leaseDir, h.leaseSlots, ocr.MaxLeaseWait)
	if lerr != nil {
		code := ocr.CodeOf(lerr)
		switch code {
		case ocr.CodeCancelled:
			if runCtx.Err() != nil {
				return nil, runCtx.Err()
			}
			return nil, serverErrorf("ocr review: cancelled")
		case ocr.CodeBusy:
			return ocrReviewResult(ocr.Result{State: ocr.StateUnavailable, ReasonCode: ocr.CodeBusy}), nil
		default:
			return nil, serverErrorf("ocr review: host capacity unavailable: %s", code)
		}
	}
	defer func() { _ = lease.Release() }()
	// The slot is held and the run is about to begin: tell the driver, so an
	// item that was waiting says it is running now.
	_ = reportProgress(runCtx, map[string]any{"ocr": "running"})

	// The private history is scoped by the reviewer's actual worktree checkout,
	// item, approval and frozen digest (factory OCR D6): the session artifact
	// records its checkout as cwd, and separate worktrees are separate scopes
	// and never relabelled. A request without all of them retains nothing, so
	// no session is kept under a half scope.
	var history *ocr.History
	var scope ocr.HistoryScope
	if h.dataDir != "" && strings.TrimSpace(p.ItemID) != "" && p.ApprovalRevision != 0 {
		history = &ocr.History{Dir: filepath.Join(h.dataDir, "ocr-history")}
		scope = ocr.HistoryScope{
			Project:  checkout,
			Item:     p.ItemID,
			Approval: p.ApprovalRevision,
			Digest:   p.Digest,
		}
	}
	// The worker verifies ancestry: the requested base must be the merge base
	// of the range, so a rebased head can never silently widen the diff. The
	// returned manifest's resolved_base must equal that base exactly.
	res, runErr := h.run(runCtx, ocr.Request{
		Root:       checkout,
		Base:       p.Base,
		Head:       p.Head,
		MergeBase:  p.Base,
		Background: p.Background,
		Profile:    grant.Profile,
		History:    history,
		Scope:      scope,
	})
	out := ocrReviewResult(res)
	if out.State == "" {
		out.State = string(ocr.StateUnavailable)
		if code := ocr.CodeOf(runErr); code != ocr.CodeNone {
			out.ReasonCode = string(code)
		}
	}
	return out, nil
}

// reviewCheckout resolves the checkout from the live reviewer session, never
// from a request path, and refuses a workspace the first release does not
// support: a container worker, an external-agent session, or a directory that
// is not a Git checkout root.
func (h *ocrHost) reviewCheckout(rt *app.Runtime) (string, error) {
	if h.containerized {
		return "", errors.New("container workers are unsupported")
	}
	if rt.ExternalAgent() != "" {
		return "", errors.New("external-agent sessions are unsupported")
	}
	ws := rt.State.Workspace()
	root := ws.ActiveRoot
	if root == "" {
		root = rt.State.WorkingDir
	}
	if root == "" || !filepath.IsAbs(root) {
		return "", errors.New("unsupported workspace")
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", errors.New("unsupported workspace")
	}
	if st, err := os.Stat(resolved); err != nil || !st.IsDir() {
		return "", errors.New("unsupported workspace")
	}
	if _, err := os.Stat(filepath.Join(resolved, ".git")); err != nil {
		return "", errors.New("unsupported workspace: not a Git checkout")
	}
	return resolved, nil
}

// validateOCRReviewParams rejects a review request with missing fields, extra
// fields, path inputs, or noncanonical SHAs and digests.
func validateOCRReviewParams(p *acpwire.OCRReviewParams) error {
	if strings.TrimSpace(p.SessionID) == "" || len(p.SessionID) > 256 || hasControlChars(p.SessionID) {
		return errors.New("sessionId is required")
	}
	if strings.TrimSpace(p.EffectID) == "" || len(p.EffectID) > 256 || hasControlChars(p.EffectID) {
		return errors.New("effectId is required")
	}
	if strings.TrimSpace(p.Profile) == "" || len(p.Profile) > 64 || hasControlChars(p.Profile) {
		return errors.New("profile is required")
	}
	if !isCanonicalHex(p.Digest, 64) {
		return errors.New("digest must be a canonical lowercase SHA-256")
	}
	if !isCanonicalCommitSHA(p.Base) || !isCanonicalCommitSHA(p.Head) {
		return errors.New("base and head must be canonical lowercase commit SHAs")
	}
	if p.Base == p.Head {
		return errors.New("base and head must differ")
	}
	if len(p.Background) > ocr.MaxBackgroundBytes || !utf8.ValidString(p.Background) {
		return fmt.Errorf("background must be bounded UTF-8 (at most %d bytes)", ocr.MaxBackgroundBytes)
	}
	if (strings.TrimSpace(p.ItemID) == "") != (p.ApprovalRevision == 0) {
		return errors.New("itemId and approvalRevision must be given together")
	}
	if p.ItemID != "" {
		if len(p.ItemID) > 256 || hasControlChars(p.ItemID) || strings.ContainsAny(p.ItemID, `/\`) {
			return errors.New("itemId must be bounded and name no path")
		}
	}
	return nil
}

// isCanonicalHex reports whether s is exactly n lowercase hexadecimal digits.
func isCanonicalHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func isCanonicalCommitSHA(s string) bool {
	return isCanonicalHex(s, 40) || isCanonicalHex(s, 64)
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// decodeStrict decodes JSON params, rejecting any unknown field (path inputs
// included) and any trailing content.
func decodeStrict(params json.RawMessage, v any) error {
	if len(bytes.TrimSpace(params)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("unexpected trailing data")
	}
	return nil
}

func ocrSpecFromConfig(alias string, p config.OCRProfileConfig) ocr.ProfileSpec {
	return ocr.ProfileSpec{
		Alias:        alias,
		Binary:       p.Binary,
		BinarySHA256: p.BinarySHA256,
		Version:      p.Version,
		Provider:     p.Provider,
		Model:        p.Model,
		Endpoint:     p.Endpoint,
		SecretEnv:    p.SecretEnv,
		Rule:         p.Rule,
		RuleSHA256:   p.RuleSHA256,
		Projects:     p.Projects,
		Limits: ocr.Limits{
			MaxTokens:   p.MaxTokens,
			Concurrency: p.Concurrency,
			Timeout:     time.Duration(p.TimeoutMinutes) * time.Minute,
		},
	}
}

// endpointOrigin returns the destination origin (scheme://host[:port]) with no
// credentials, path or query, for the approval surface.
func endpointOrigin(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func ocrReviewResult(res ocr.Result) acpwire.OCRReviewResult {
	out := acpwire.OCRReviewResult{
		State:         string(res.State),
		ReasonCode:    string(res.ReasonCode),
		RunID:         res.RunID,
		EngineVersion: res.EngineVersion,
		Provider:      res.Provider,
		Model:         res.Model,
		OCRSessionID:  res.SessionID,
		ElapsedMS:     res.ElapsedMS,
		Truncated:     res.Truncated,
		Coverage: acpwire.OCRReviewCoverage{
			Selected:       res.Coverage.Selected,
			Completed:      res.Coverage.Completed,
			Reused:         res.Coverage.Reused,
			Failed:         res.Coverage.Failed,
			Waived:         res.Coverage.Waived,
			Excluded:       res.Coverage.Excluded,
			CompletedPaths: append([]string(nil), res.Coverage.CompletedPaths...),
			ExcludedPaths:  append([]string(nil), res.Coverage.ExcludedPaths...),
		},
		Usage: acpwire.OCRReviewUsage{
			InputTokens:      res.Usage.InputTokens,
			OutputTokens:     res.Usage.OutputTokens,
			TotalTokens:      res.Usage.TotalTokens,
			CacheReadTokens:  res.Usage.CacheReadTokens,
			CacheWriteTokens: res.Usage.CacheWriteTokens,
			BudgetExceeded:   res.Usage.BudgetExceeded,
		},
	}
	for _, fi := range res.Coverage.FailedItems {
		out.Coverage.FailedItems = append(out.Coverage.FailedItems, acpwire.OCRFailedItem{
			Path:           fi.Path,
			Classification: fi.Classification,
			Reason:         fi.Reason,
		})
	}
	if res.Comparison != nil {
		c := res.Comparison
		out.Comparison = &acpwire.OCRReviewComparison{
			State:           c.State,
			ReasonCode:      c.ReasonCode,
			BeforeSessionID: c.BeforeSessionID,
			AfterSessionID:  c.AfterSessionID,
		}
		convert := func(items []ocr.ComparisonFinding) []acpwire.OCRReviewComparisonFinding {
			var arrow []acpwire.OCRReviewComparisonFinding
			for _, f := range items {
				arrow = append(arrow, acpwire.OCRReviewComparisonFinding{
					Path:        f.Path,
					Category:    f.Category,
					Severity:    f.Severity,
					StartLine:   f.StartLine,
					EndLine:     f.EndLine,
					Explanation: f.Explanation,
				})
			}
			return arrow
		}
		out.Comparison.New = convert(c.New)
		out.Comparison.Persisting = convert(c.Persisting)
		out.Comparison.Resolved = convert(c.Resolved)
		out.Comparison.NotReviewed = convert(c.NotReviewed)
	}
	for _, f := range res.Findings {
		out.Findings = append(out.Findings, acpwire.OCRReviewFinding{
			ID:          f.ID,
			Severity:    string(f.Severity),
			Category:    f.Category,
			Path:        f.Path,
			StartLine:   f.StartLine,
			EndLine:     f.EndLine,
			Explanation: f.Explanation,
		})
	}
	return out
}
