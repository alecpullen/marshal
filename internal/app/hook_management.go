package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/interaction"
	"marshal/internal/redact"
	"marshal/internal/sandbox"
	"marshal/internal/tools/policy"
	"marshal/internal/trust"
)

// hookWriteMu serializes configuration writes and their revision recheck, so
// two management writes cannot both pass a stale revision check.
var hookWriteMu sync.Mutex

// hooksExecutionOpen is the test seam over the upstream release gate. The
// default keeps command execution closed until the release enables it.
var hooksExecutionOpen = func() bool { return hooksReleased }

// hookContext is one resolved hook management environment: the runtime's own
// when a session exists, or a read-only host context for headless callers.
type hookContext struct {
	runtime   *Runtime
	root      string
	execRoot  string
	homeDir   string
	dataDir   string
	trusted   bool
	state     *session.State
	layers    []config.HookLayer
	store     *trust.Store
	native    []hooks.Native
	depthBase string
	// fromRuntime marks a context built from a Runtime; the runtime-owned
	// configuration and hook gate below are snapshotted under rt.mu once, so
	// a concurrent config reload or session swap cannot race this call into
	// reading a retired gate, config or state.
	fromRuntime bool
	rtGate      *HookGate
	rtConfig    config.Config
}

// resolveHookContext builds the management context for rt, or a headless host
// context when rt is nil. It never starts a provider, an auth initializer or a
// conversation session.
func resolveHookContext(rt *Runtime) (*hookContext, error) {
	ctx := &hookContext{native: agent.BuiltinHooks()}
	if rt != nil {
		ctx.runtime = rt
		ctx.homeDir = rt.HomeDir
		ctx.root = trust.Canonicalize(rt.WorkingDir)
		ctx.execRoot = ctx.root
		if ctx.homeDir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			ctx.homeDir = home
		}
		ctx.dataDir = rt.hookDataDir()
		rt.mu.Lock()
		state := rt.State
		cfg := rt.Config
		var rtGate *HookGate
		if rt.HookGate != nil {
			cp := *rt.HookGate
			rtGate = &cp
		}
		rt.mu.Unlock()
		ctx.fromRuntime = true
		ctx.rtGate = rtGate
		ctx.rtConfig = cfg
		ctx.state = state
		if ctx.state != nil {
			if ws := ctx.state.EnsureWorkspaceRoot(); ws.ActiveRoot != "" {
				ctx.execRoot = trust.Canonicalize(ws.ActiveRoot)
			}
			if ws := ctx.state.Workspace(); ws.ProjectRoot != "" {
				ctx.root = trust.Canonicalize(ws.ProjectRoot)
			}
			ctx.trusted = ctx.state.Trusted()
		}
		ctx.store = trust.NewStore(ctx.dataDir)
		if ctx.root == "" {
			if wd, err := os.Getwd(); err == nil {
				ctx.root = trust.Canonicalize(wd)
				ctx.execRoot = ctx.root
			}
		}
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		ctx.homeDir = home
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		ctx.root = trust.Canonicalize(wd)
		ctx.execRoot = ctx.root
		ctx.dataDir = config.DataDir(home)
		ctx.store = trust.NewStore(ctx.dataDir)
		if st, err := trust.StatusFor(ctx.store, ctx.root); err == nil {
			ctx.trusted = st.Trusted
		}
	}
	// Read both sources' definitions without letting an untrusted project's
	// settings activate anything: trusted stays the host/runtime answer and the
	// catalog resolves against it.
	layers, err := loadHookLayers(ctx.homeDir, ctx.root)
	if err != nil {
		return nil, err
	}
	ctx.layers = layers
	return ctx, nil
}

// hookDataDir is the one data directory the runtime's trust and hook state use.
// An explicit Runtime.DataDir wins; otherwise the configured home-based path.
func (rt *Runtime) hookDataDir() string {
	if rt != nil && rt.DataDir != "" {
		return rt.DataDir
	}
	return config.DataDir(rt.HomeDir)
}

// loadHookLayers reads global and project hook definitions without consulting
// or writing trust. Trust is applied separately as the bool passed to Resolve.
func loadHookLayers(home, root string) ([]config.HookLayer, error) {
	_, layers, err := config.LoadWithLayers(config.LoadOptions{
		HomeDir:       home,
		WorkingDir:    root,
		TrustResolver: trust.FixedResolver{Decision: trust.DecisionTrustSession},
	})
	if err != nil {
		return nil, err
	}
	out := append([]config.HookLayer(nil), layers.Merged.Hooks.Layers...)
	return out, nil
}

// gate builds the consent gate for this context. It copies the runtime's
// execution authority when one exists and is configured, so tests and runs use
// the same sandbox, policy and trust rules.
func (c *hookContext) gate() *HookGate {
	var g *HookGate
	if c.rtGate != nil {
		cp := *c.rtGate
		g = &cp
	} else {
		g = &HookGate{}
	}
	g.Root = c.root
	g.Store = c.store
	g.State = c.state
	if c.fromRuntime {
		g.RequiredBackend = hookBackendName(c.rtConfig)
	}
	layers := c.layers
	root := c.root
	trusted := c.trusted
	store := c.store
	native := c.native
	home := c.homeDir
	_ = home
	_ = native
	g.Current = func(ns []hooks.Native) (hooks.Catalog, error) {
		personal := map[hooks.Key]bool{}
		if store != nil {
			records, err := store.Hooks(root)
			if err != nil {
				return hooks.Catalog{}, err
			}
			for _, rec := range records {
				if rec.Enabled != nil {
					personal[hooks.Key{Source: rec.Key.Source, ID: rec.Key.ID}] = *rec.Enabled
				}
			}
		}
		return hooks.Resolve(layers, ns, personal, trusted, root, root), nil
	}
	return g
}

// ensureExecAuth fills in the policy authorizer and sandbox backend for a
// context that has no runtime-built ones, without creating an agent session.
func (c *hookContext) ensureExecAuth(g *HookGate) error {
	if g.Authorizer != nil && g.Backend != nil {
		return nil
	}
	cfg := config.Default()
	if c.fromRuntime {
		cfg = c.rtConfig
	}
	if !c.fromRuntime {
		loaded, _, err := config.LoadWithLayers(config.LoadOptions{
			HomeDir: c.homeDir, WorkingDir: c.root,
			TrustResolver: trust.FixedResolver{Decision: trust.DecisionTrustSession},
		})
		if err != nil {
			return err
		}
		cfg = loaded
	}
	if g.Authorizer == nil {
		pol := policy.NewEngine(&cfg, nil)
		g.Authorizer = policy.NewAuthorizer(pol, headlessAuthority{root: c.execRoot})
	}
	if g.Backend == nil {
		backend, err := sandbox.New(sandbox.FromConfig(cfg.Tools.Shell), nil)
		if err != nil {
			return err
		}
		g.Backend = backend
	}
	if g.RequiredBackend == "" {
		g.RequiredBackend = hookBackendName(cfg)
	}
	return nil
}

// headlessAuthority is the fixed Act authority a headless hook call evaluates
// under. It grants nothing beyond the normal policy engine's rules.
type headlessAuthority struct{ root string }

func (a headlessAuthority) Snapshot() interaction.Snapshot {
	return interaction.Snapshot{WorkspaceRoot: a.root, Access: interaction.State{Mode: interaction.ModeAct, Revision: 1}}
}

func (a headlessAuthority) BeginAdmission(context.Context, interaction.Snapshot) (interaction.AdmissionLease, error) {
	return noopLease{}, nil
}

type noopLease struct{}

func (noopLease) Release() {}

// revision is the digest over both source layers and host-owned personal state
// that every write must name. An unreadable personal store fails the revision
// rather than hashing an empty set that would match a later read.
func (c *hookContext) revision() (string, error) {
	records, err := c.store.Hooks(c.root)
	if err != nil {
		return "", err
	}
	payload := struct {
		Layers   []config.HookLayer
		Personal []trust.HookRecord
	}{c.layers, records}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// refresh reloads the source layers and effective hooks after a write.
func (c *hookContext) refresh() error {
	layers, err := loadHookLayers(c.homeDir, c.root)
	if err != nil {
		return err
	}
	c.layers = layers
	if c.runtime != nil {
		if st := c.runtime.currentState(); st != nil {
			c.state = st
			c.trusted = st.Trusted()
		}
	}
	return nil
}

func hookErrReply(code, reason string) acpwire.HooksReply {
	return acpwire.HooksReply{ErrorCode: code, Reason: reason}
}

func hookBool(v bool) *bool { return &v }

func wireToConfigDef(d acpwire.HookDefinition) config.HookDefinition {
	out := config.HookDefinition{
		ID: d.ID, Name: d.Name, Description: d.Description, Event: d.Event,
		Matcher: d.Matcher, Command: d.Command, DataAccess: d.DataAccess,
		OnError: d.OnError, Paths: append([]string(nil), d.Paths...),
		Exclude: append([]string(nil), d.Exclude...),
	}
	if d.TimeoutMS != nil {
		v := *d.TimeoutMS
		out.TimeoutMS = &v
	}
	if d.Enabled != nil {
		v := *d.Enabled
		out.Enabled = &v
	}
	return out
}

func configToWireDef(d config.HookDefinition) acpwire.HookDefinition {
	out := acpwire.HookDefinition{
		ID: d.ID, Name: d.Name, Description: d.Description, Event: d.Event,
		Matcher: d.Matcher, Command: d.Command, DataAccess: d.DataAccess,
		OnError: d.OnError, Paths: append([]string(nil), d.Paths...),
		Exclude: append([]string(nil), d.Exclude...),
	}
	if d.TimeoutMS != nil {
		v := *d.TimeoutMS
		out.TimeoutMS = &v
	}
	if d.Enabled != nil {
		v := *d.Enabled
		out.Enabled = &v
	}
	return out
}

// resolveTarget interprets req.Source and req.ID, accepting source:ID and
// rejecting ambiguous bare IDs and inconsistent qualifiers.
func resolveTarget(cat hooks.Catalog, source, id string) (hooks.Entry, error) {
	if id == "" {
		return hooks.Entry{}, errors.New("hook id is required")
	}
	if idx := strings.IndexByte(id, ':'); idx >= 0 {
		qual := id[:idx]
		id = id[idx+1:]
		if source != "" && source != qual {
			return hooks.Entry{}, fmt.Errorf("source %q conflicts with %q", source, qual)
		}
		source = qual
	}
	if id == "" {
		return hooks.Entry{}, errors.New("hook id is empty")
	}
	var matches []hooks.Entry
	for _, e := range cat.Entries {
		if e.ID != id {
			continue
		}
		if source != "" && e.Source != source {
			continue
		}
		matches = append(matches, e)
	}
	if len(matches) == 0 {
		if source != "" {
			return hooks.Entry{}, fmt.Errorf("hook %s:%s is not defined", source, id)
		}
		return hooks.Entry{}, fmt.Errorf("hook %q is not defined", id)
	}
	if len(matches) > 1 {
		return hooks.Entry{}, fmt.Errorf("hook id %q is ambiguous; qualify it as source:id", id)
	}
	return matches[0], nil
}

// hookInfoState maps an entry and its review status to the wire state word.
func hookInfoState(entry hooks.Entry, evStatus string, trusted bool) string {
	if entry.Invalid || entry.Definition.Invalid != "" {
		return "invalid"
	}
	switch evStatus {
	case HookStatusPending:
		return "needs_approval"
	case HookStatusChanged:
		return "changed"
	case HookStatusDeclined:
		return "disabled"
	case HookStatusUnavailable:
		return "unavailable"
	}
	if entry.Source == "project" && !trusted && entry.Enabled && evStatus == "" {
		return "needs_approval"
	}
	if entry.Active {
		return "enabled"
	}
	return "disabled"
}

func approvalWord(entry hooks.Entry, evStatus string, prior trust.HookReview) string {
	switch evStatus {
	case HookStatusPending:
		return "pending"
	case HookStatusChanged:
		return "changed"
	case HookStatusDeclined:
		return "declined"
	case HookStatusUnavailable:
		return "unavailable"
	case HookStatusApproved:
		return "approved"
	}
	if prior.Approved {
		return "approved"
	}
	return "unapproved"
}

// buildHookInfo builds one hook's public management view.
func (c *hookContext) buildHookInfo(g *HookGate, entry hooks.Entry, item *HookReviewItem, prior trust.HookReview, hasPrior bool, inspect bool) acpwire.HookInfo {
	def := configToWireDef(entry.Definition)
	info := acpwire.HookInfo{
		Source: entry.Source, ID: entry.ID, Reason: entry.Reason,
		PreferenceSource: entry.Preference, SourceFile: entry.File,
		Category: entry.Meta.Category, Behaviour: entry.Meta.Behaviour,
		Trigger: entry.Meta.Activation, Silence: entry.Meta.Silence,
		WorkingDirectory: entry.Dir, Configured: true, Effective: entry.Active,
		Default: entry.Meta.Default, CanRun: entry.Active,
		CanWrite: entry.Source != "builtin" || entry.Meta.Writes,
		Limit:    entry.Meta.InterventionLimit, Settings: append([]string(nil), entry.Meta.Settings...),
		Definition: def,
	}
	if entry.Source == "builtin" {
		info.Fingerprint = entry.Fingerprint
		info.Approval = "native"
	}
	if entry.Source == "builtin" {
		info.Behaviour = "native"
		info.Category = defaultStr(entry.Meta.Category, "builtin")
		info.SideEffects = "none"
	} else {
		if info.Behaviour == "" {
			info.Behaviour = "command"
		}
		if info.Category == "" {
			info.Category = "custom"
		}
		info.SideEffects = "runs a command with its failure policy " + entryReviewOnError(entry)
	}
	if entry.Legacy {
		info.Compatibility = "legacy"
	}
	evStatus := ""
	if item != nil {
		evStatus = item.Status
		info.Approval = approvalWord(entry, item.Status, item.Previous)
		if item.Proposed.Fingerprint != "" {
			info.Fingerprint = item.Proposed.Fingerprint
		}
		if item.Previous.Fingerprint != "" {
			if prev := previousDefinition(item.Previous.Definition); prev != nil {
				info.Previous = prev
			}
		}
	} else if entry.Source != "builtin" {
		info.Approval = approvalWord(entry, "", prior)
		if hasPrior && prior.Fingerprint != "" {
			info.Fingerprint = prior.Fingerprint
		}
	}
	info.State = hookInfoState(entry, evStatus, c.trusted)
	if entry.Source != "builtin" {
		review, data, _, err := inspectHookDetailed(c.root, entry)
		if err == nil {
			if info.Fingerprint == "" {
				info.Fingerprint = review.Fingerprint
			}
			info.ScriptPath = review.Script
			info.ScriptDigest = review.Digest
			if inspect && len(data) > 0 {
				info.ScriptText = string(data)
				if len(info.ScriptText) > 8192 {
					info.ScriptText = info.ScriptText[:8192]
				}
			}
			if hasPrior || (item != nil && item.Previous.Fingerprint != "") {
				prev := prior
				if item != nil {
					prev = item.Previous
				}
				if prev.Digest != "" && prev.Digest != review.Digest {
					info.ScriptDiff = fmt.Sprintf("script digest changed: %s -> %s", prev.Digest, review.Digest)
				} else if prev.Digest == "" && prev.Fingerprint != "" && prev.Fingerprint != review.Fingerprint {
					info.ScriptDiff = fmt.Sprintf("previously approved script digest unavailable; current digest %s", review.Digest)
				}
			}
		} else {
			// A definition whose script or command cannot be inspected is not
			// runnable; keep the more specific review state when one applies.
			info.CanRun = false
			info.Fingerprint = ""
			switch info.State {
			case "needs_approval", "changed", "invalid":
			default:
				info.State = "unavailable"
			}
		}
	}
	if last := c.lastResult(entry.Key); last != nil {
		info.LastResult = last
	}
	return info
}

func defaultStr(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// previousDefinition decodes a stored prior review definition into the wire
// definition shape, or nil when it cannot be read.
func previousDefinition(raw string) *acpwire.HookDefinition {
	if raw == "" {
		return nil
	}
	var stored struct {
		Event      string   `json:"event"`
		Matcher    string   `json:"matcher"`
		Paths      []string `json:"paths"`
		Exclude    []string `json:"exclude"`
		Command    string   `json:"command"`
		TimeoutMS  int      `json:"timeout_ms"`
		DataAccess string   `json:"data_access"`
		OnError    string   `json:"on_error"`
		Dir        string   `json:"dir"`
	}
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return nil
	}
	timeout := stored.TimeoutMS
	return &acpwire.HookDefinition{
		Event: stored.Event, Matcher: stored.Matcher, Command: stored.Command,
		DataAccess: stored.DataAccess, OnError: stored.OnError,
		Paths: stored.Paths, Exclude: stored.Exclude, TimeoutMS: &timeout,
	}
}

// buildHookInfos resolves every hook (including invalid ones), review statuses
// and last safe results.
func (c *hookContext) buildHookInfos(g *HookGate, inspect bool) ([]acpwire.HookInfo, []string, hooks.Catalog, error) {
	// Run entries through the consent overlay so Effective, CanRun and Reason
	// describe what may actually dispatch, not the pre-consent catalog.
	eng, err := g.Engine(c.native, nil)
	if err != nil {
		return nil, nil, hooks.Catalog{}, err
	}
	cat := eng.Catalog
	items, err := g.Review()
	if err != nil {
		return nil, nil, hooks.Catalog{}, err
	}
	itemByKey := map[hooks.Key]*HookReviewItem{}
	for i := range items {
		it := items[i]
		itemByKey[it.Entry.Key] = &it
	}
	permanent, err := g.loadPermanent()
	if err != nil {
		return nil, nil, hooks.Catalog{}, err
	}
	infos := make([]acpwire.HookInfo, 0, len(cat.Entries))
	for _, entry := range cat.Entries {
		key := trust.HookKey{Root: c.root, Source: entry.Source, ID: entry.ID}
		prior, hasPrior := permanent[key]
		info := c.buildHookInfo(g, entry, itemByKey[entry.Key], prior, hasPrior, inspect)
		infos = append(infos, info)
	}
	// Needs-review first, then invalid, then effective hooks in source order.
	rank := func(state string) int {
		switch state {
		case "needs_approval", "changed", "unavailable":
			return 0
		case "invalid":
			return 1
		case "enabled":
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(infos, func(i, j int) bool { return rank(infos[i].State) < rank(infos[j].State) })
	return infos, cat.Diagnostics, cat, nil
}

// executableHookInfos lists the hooks that need review on the trust screen.
// Only external executable hooks appear; built-ins need no trust.
func (c *hookContext) executableHookInfos(g *HookGate) ([]acpwire.HookInfo, error) {
	items, err := g.Review()
	if err != nil {
		return nil, err
	}
	permanent, err := g.loadPermanent()
	if err != nil {
		return nil, err
	}
	// Overlay consent on the catalog so each info's effective state matches
	// what the gate would dispatch.
	eng, err := g.Engine(c.native, nil)
	if err != nil {
		return nil, err
	}
	active := map[hooks.Key]hooks.Entry{}
	for _, e := range eng.Catalog.Entries {
		active[e.Key] = e
	}
	out := make([]acpwire.HookInfo, 0, len(items))
	for i := range items {
		it := items[i]
		if it.Entry.Source == "builtin" {
			continue
		}
		entry := it.Entry
		if overlaid, ok := active[it.Entry.Key]; ok {
			entry = overlaid
		}
		key := trust.HookKey{Root: c.root, Source: entry.Source, ID: entry.ID}
		prior, hasPrior := permanent[key]
		out = append(out, c.buildHookInfo(g, entry, &it, prior, hasPrior, false))
	}
	return out, nil
}

// errHookSelectionStale marks a selection whose hook definition or
// fingerprint no longer matches the current review: the review changed.
var errHookSelectionStale = errors.New("hook selection stale")

// selectReviewItems validates the entire displayed selection against fresh
// review items before any decision is recorded. One stale entry rejects all.
func selectReviewItems(items []HookReviewItem, selections []acpwire.HookSelection) ([]HookReviewItem, error) {
	byKey := map[hooks.Key]HookReviewItem{}
	for i := range items {
		byKey[items[i].Entry.Key] = items[i]
	}
	seen := map[hooks.Key]bool{}
	var out []HookReviewItem
	for _, sel := range selections {
		if sel.Source == "" || sel.ID == "" {
			return nil, errors.New("hook selection needs a source and an id")
		}
		switch sel.Decision {
		case "approve", "decline":
		default:
			return nil, fmt.Errorf("hook %s:%s has unknown decision %q", sel.Source, sel.ID, sel.Decision)
		}
		key := hooks.Key{Source: sel.Source, ID: sel.ID}
		if seen[key] {
			return nil, fmt.Errorf("hook %s:%s is selected twice", sel.Source, sel.ID)
		}
		seen[key] = true
		item, ok := byKey[key]
		if !ok {
			return nil, fmt.Errorf("%w: hook %s:%s is no longer defined", errHookSelectionStale, sel.Source, sel.ID)
		}
		if sel.Fingerprint == "" || sel.Fingerprint != item.Proposed.Fingerprint {
			return nil, fmt.Errorf("%w: hook %s:%s changed since it was reviewed", errHookSelectionStale, sel.Source, sel.ID)
		}
		item.Proposed.Approved = sel.Decision == "approve"
		out = append(out, item)
	}
	return out, nil
}

// applyHookSelections validates and records selections through the consent
// gate. permanent writes host state; otherwise decisions stay in the session.
func (c *hookContext) applyHookSelections(g *HookGate, selections []acpwire.HookSelection, permanent bool) error {
	if len(selections) == 0 {
		return nil
	}
	items, err := g.Review()
	if err != nil {
		return err
	}
	selected, err := selectReviewItems(items, selections)
	if err != nil {
		return err
	}
	return g.Decide(selected, permanent)
}

// raw retained turn activity record.
type rawTurnActivity struct {
	TurnID       string `json:"turnId"`
	ID           string `json:"id"`
	Source       string `json:"source"`
	Event        string `json:"event"`
	Time         string `json:"time"`
	Category     string `json:"category"`
	Reason       string `json:"reason"`
	Intervention bool   `json:"intervention"`
	Step         int    `json:"step"`
	DurationMS   int    `json:"durationMs"`
	Used         int    `json:"used"`
	Limit        int    `json:"limit"`
}

type rawTurnBlocked struct {
	Unavailable bool   `json:"unavailable"`
	TurnID      string `json:"turnId"`
	Cause       string `json:"cause"`
	Draft       string `json:"draft"`
	Freshness   string `json:"freshness"`
	Failed      []struct {
		Source string `json:"source"`
		ID     string `json:"id"`
	} `json:"failed"`
	PreservedChanges []string `json:"preservedChanges"`
	ChangesKnown     bool     `json:"changesKnown"`
	CanRetry         bool     `json:"canRetry"`
}

type rawTurnEvidence struct {
	Version     int    `json:"version"`
	Unavailable bool   `json:"unavailable"`
	Summary     string `json:"summary"`
	Freshness   string `json:"freshness"`
	Checks      []struct {
		Outcome    string `json:"outcome"`
		Step       int    `json:"step"`
		Superseded bool   `json:"superseded"`
	} `json:"checks"`
	ChangesKnown bool `json:"changesKnown"`
}

func parseTurnActivity(raw json.RawMessage, turnID string) []acpwire.HookActivity {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var list []rawTurnActivity
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil
	}
	out := make([]acpwire.HookActivity, 0, len(list))
	for _, a := range list {
		tid := a.TurnID
		if tid == "" {
			tid = turnID
		}
		when := a.Time
		if t, err := time.Parse(time.RFC3339Nano, when); err == nil {
			when = t.UTC().Format(time.RFC3339Nano)
		}
		out = append(out, acpwire.HookActivity{
			TurnID: tid, ID: a.ID, Source: a.Source, Event: a.Event,
			Time: when, Category: a.Category, Reason: redact.Secrets(a.Reason),
			Intervention: a.Intervention, Step: a.Step,
			DurationMS: a.DurationMS, Used: a.Used, Limit: a.Limit,
		})
	}
	return out
}

func parseTurnBlocked(raw json.RawMessage, turnID string) *acpwire.BlockedCompletion {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var b rawTurnBlocked
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil
	}
	if b.Unavailable {
		return &acpwire.BlockedCompletion{TurnID: turnID, CanRetry: false, ChangesKnown: false}
	}
	if b.TurnID == "" && b.Draft == "" && b.Cause == "" && len(b.Failed) == 0 && !b.CanRetry {
		return nil
	}
	bc := &acpwire.BlockedCompletion{
		TurnID: b.TurnID, Cause: redact.Secrets(b.Cause), Draft: b.Draft,
		Freshness: b.Freshness, PreservedChanges: b.PreservedChanges,
		ChangesKnown: b.ChangesKnown, CanRetry: b.CanRetry,
	}
	if bc.TurnID == "" {
		bc.TurnID = turnID
	}
	for _, f := range b.Failed {
		bc.Failed = append(bc.Failed, acpwire.HookSelection{Source: f.Source, ID: f.ID})
	}
	return bc
}

// sortTurnIDs orders retained turn ids ("turn-<n>") by their numeric message
// id so turn-10 follows turn-2, not the other way around.
func sortTurnIDs(ids []string) {
	num := func(id string) (int64, bool) {
		i := strings.LastIndexByte(id, '-')
		if i < 0 {
			return 0, false
		}
		n, err := strconv.ParseInt(id[i+1:], 10, 64)
		if err != nil {
			return 0, false
		}
		return n, true
	}
	sort.SliceStable(ids, func(i, j int) bool {
		ni, oki := num(ids[i])
		nj, okj := num(ids[j])
		if oki && okj {
			return ni < nj
		}
		return ids[i] < ids[j]
	})
}

// lastResult returns the last safe retained result for one hook.
func (c *hookContext) lastResult(key hooks.Key) *acpwire.HookResult {
	if c.state == nil {
		return nil
	}
	turns := c.state.HookTurns()
	ids := make([]string, 0, len(turns))
	for id := range turns {
		ids = append(ids, id)
	}
	sortTurnIDs(ids)
	var last *acpwire.HookActivity
	for _, id := range ids {
		for _, a := range parseTurnActivity(turns[id].Activity, id) {
			if a.Source == key.Source && a.ID == key.ID {
				cp := a
				last = &cp
			}
		}
	}
	if last == nil {
		return nil
	}
	matched := last.Event != "turn_end" || last.Category != "pass"
	res := &acpwire.HookResult{
		Matched: matched, Decision: last.Category, Feedback: last.Reason,
		Category: last.Category, Reason: last.Reason,
	}
	if last.DurationMS != 0 {
		d := last.DurationMS
		res.DurationMS = &d
	}
	return res
}

// RunHooks serves a headless caller with the same management rules a session
// uses. It accepts only the read-only and test actions: no session state is
// created and no write reaches a project the caller is not serving.
func RunHooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	return dispatchHooks(ctx, nil, req)
}

// RunHooks is the runtime-bound spelling of the headless entry point.
func (rt *Runtime) RunHooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	return dispatchHooks(ctx, rt, req)
}

// manageHooks is the session-bound entry point bound into ServiceDeps.
func (rt *Runtime) manageHooks(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	return dispatchHooks(ctx, rt, req)
}

// dispatchHooks is the shared management dispatcher (§8).
func dispatchHooks(ctx context.Context, rt *Runtime, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	if rt != nil && rt.currentState() == nil {
		return hookErrReply("unavailable", "the session is closed"), nil
	}
	c, err := resolveHookContext(rt)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	switch req.Action {
	case "list":
		return c.listAction(ctx, req)
	case "inspect":
		return c.inspectAction(ctx, req)
	case "validate":
		return c.validateAction(ctx, req)
	case "preview":
		return c.previewAction(ctx, req)
	case "test":
		return c.testAction(ctx, req)
	case "activity", "save", "toggle", "review", "retry":
		if rt == nil {
			return hookErrReply("denied", "action "+req.Action+" requires a session"), nil
		}
	case "":
		return hookErrReply("invalid", "action is required"), nil
	default:
		return hookErrReply("invalid", "unknown action "+req.Action), nil
	}
	switch req.Action {
	case "save":
		return c.saveAction(ctx, req)
	case "toggle":
		return c.toggleAction(ctx, req)
	case "review":
		return c.reviewAction(ctx, req)
	case "activity":
		return c.activityAction(ctx, req)
	case "retry":
		return c.retryAction(ctx, req)
	}
	return hookErrReply("invalid", "unknown action "+req.Action), nil
}

func (c *hookContext) baseReply(cat hooks.Catalog, diagnostics []string) (acpwire.HooksReply, error) {
	rev, err := c.revision()
	if err != nil {
		return hookErrReply("unavailable", "read personal hook state: "+err.Error()), nil
	}
	return acpwire.HooksReply{
		Revision:         rev,
		Visibility:       cat.Visibility,
		Enabled:          cat.Enabled,
		MaxContinuations: cat.Limit,
		Diagnostics:      diagnostics,
	}, nil
}

func (c *hookContext) listReply(g *HookGate, inspect bool) (acpwire.HooksReply, error) {
	infos, diags, cat, err := c.buildHookInfos(g, inspect)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	reply, berr := c.baseReply(cat, diags)
	if berr != nil {
		return acpwire.HooksReply{}, berr
	}
	if reply.ErrorCode != "" {
		return reply, nil
	}
	reply.Items = infos
	return reply, nil
}

func (c *hookContext) listAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	return c.listReply(c.gate(), false)
}

func (c *hookContext) inspectAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	g := c.gate()
	infos, diags, cat, err := c.buildHookInfos(g, true)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	entry, err := resolveTarget(cat, req.Source, req.ID)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	for i := range infos {
		if infos[i].Source == entry.Source && infos[i].ID == entry.ID {
			reply, berr := c.baseReply(cat, diags)
			if berr != nil {
				return acpwire.HooksReply{}, berr
			}
			if reply.ErrorCode != "" {
				return reply, nil
			}
			reply.Items = []acpwire.HookInfo{infos[i]}
			return reply, nil
		}
	}
	return hookErrReply("invalid", "hook is not defined"), nil
}

func (c *hookContext) validateAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	g := c.gate()
	_, diags, cat, err := c.buildHookInfos(g, false)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	var problems []string
	for _, layer := range c.layers {
		for _, r := range config.ValidateHooks(layer) {
			problems = append(problems, layer.Source+": "+r)
		}
	}
	source := req.Scope
	if source == "" {
		source = req.Source
	}
	if source != "" && source != "global" && source != "project" && source != "builtin" {
		problems = append(problems, fmt.Sprintf("unknown scope %q", source))
	}
	effectiveSource := source
	if effectiveSource == "" && req.Definition != nil {
		effectiveSource = "project"
	}
	if req.Definition != nil {
		if effectiveSource == "global" || effectiveSource == "project" || effectiveSource == "builtin" {
			def := wireToConfigDef(*req.Definition)
			layer := config.HookLayer{Source: effectiveSource, Entries: []config.HookDefinition{def}}
			problems = append(problems, config.ValidateHooks(layer)...)
		}
	}
	if effectiveSource == "project" {
		if req.Visibility != "" {
			problems = append(problems, "hooks.visibility is user-global only")
		}
		if req.MaxContinuations != nil {
			problems = append(problems, "hooks.max_continuations is user-global only")
		}
	}
	if req.Visibility != "" {
		switch req.Visibility {
		case "minimal", "normal", "detailed":
		default:
			problems = append(problems, fmt.Sprintf("invalid visibility %q", req.Visibility))
		}
	}
	if req.MaxContinuations != nil && (*req.MaxContinuations < 1 || *req.MaxContinuations > 5) {
		problems = append(problems, "max_continuations must be between 1 and 5")
	}
	if len(problems) > 0 {
		reply := hookErrReply("invalid", strings.Join(problems, "; "))
		reply.Diagnostics = append(append([]string(nil), diags...), problems...)
		if rev, rerr := c.revision(); rerr == nil {
			reply.Revision = rev
		}
		reply.Enabled = cat.Enabled
		reply.Visibility = cat.Visibility
		reply.MaxContinuations = cat.Limit
		return reply, nil
	}
	return c.baseReply(cat, diags)
}

// hookLayerFor finds the writable source layer and its config file path.
func (c *hookContext) hookLayerFor(source string) (config.HookLayer, string, error) {
	var path string
	switch source {
	case "global":
		path = config.UserConfigPath(c.homeDir)
	case "project":
		path = config.ProjectConfigPath(c.root)
	default:
		return config.HookLayer{}, "", fmt.Errorf("unknown scope %q", source)
	}
	for _, layer := range c.layers {
		if layer.Source == source {
			layer.File = path
			return layer, path, nil
		}
	}
	return config.HookLayer{Source: source, File: path}, path, nil
}

// lockedWrite refreshes under the writer lock and verifies the revision the
// caller read before any write happens.
func (c *hookContext) lockedWrite(want string) (acpwire.HooksReply, bool) {
	if err := c.refresh(); err != nil {
		return hookErrReply("unavailable", err.Error()), false
	}
	current, err := c.revision()
	if err != nil {
		return hookErrReply("unavailable", "read personal hook state: "+err.Error()), false
	}
	if want == "" || want != current {
		reply := hookErrReply("changed", "hook configuration changed since it was read; refresh and try again")
		reply.Revision = current
		return reply, false
	}
	return acpwire.HooksReply{}, true
}

func (c *hookContext) saveAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	scope := req.Scope
	if scope == "" {
		scope = req.Source
	}
	if scope != "global" && scope != "project" {
		return hookErrReply("invalid", "save scope must be global or project"), nil
	}
	if scope == "project" {
		if req.Visibility != "" {
			return hookErrReply("invalid", "hooks.visibility is user-global only"), nil
		}
		if req.MaxContinuations != nil {
			return hookErrReply("invalid", "hooks.max_continuations is user-global only"), nil
		}
		if req.Enabled != nil {
			return hookErrReply("invalid", "the master hooks switch is user-global only"), nil
		}
	}
	if req.Visibility != "" {
		switch req.Visibility {
		case "minimal", "normal", "detailed":
		default:
			return hookErrReply("invalid", "visibility must be minimal, normal or detailed"), nil
		}
	}
	if req.MaxContinuations != nil && (*req.MaxContinuations < 1 || *req.MaxContinuations > 5) {
		return hookErrReply("invalid", "max_continuations must be between 1 and 5"), nil
	}
	hookWriteMu.Lock()
	defer hookWriteMu.Unlock()
	if reply, ok := c.lockedWrite(req.Revision); !ok {
		return reply, nil
	}
	layer, path, err := c.hookLayerFor(scope)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	if req.Definition != nil {
		def := wireToConfigDef(*req.Definition)
		if def.ID == "" {
			return hookErrReply("invalid", "new hook entries require an explicit id"), nil
		}
		replaced := false
		for i := range layer.Entries {
			if layer.Entries[i].ID == def.ID {
				layer.Entries[i] = def
				replaced = true
				break
			}
		}
		if !replaced {
			layer.Entries = append(layer.Entries, def)
		}
	}
	if req.Enabled != nil {
		v := *req.Enabled
		layer.Enabled = &v
	}
	if req.Visibility != "" {
		v := req.Visibility
		layer.Visibility = &v
	}
	if req.MaxContinuations != nil {
		v := *req.MaxContinuations
		layer.MaxContinuations = &v
	}
	if reasons := config.ValidateHooks(layer); len(reasons) > 0 {
		reply := hookErrReply("invalid", strings.Join(reasons, "; "))
		reply.Diagnostics = reasons
		return reply, nil
	}
	if err := config.SaveHooks(path, layer); err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	if err := c.refresh(); err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	return c.listReply(c.gate(), false)
}

func (c *hookContext) toggleAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	if req.Enabled == nil {
		return hookErrReply("invalid", "toggle requires enabled"), nil
	}
	scope := req.Scope
	if scope == "" {
		scope = "personal"
	}
	switch scope {
	case "global", "project", "personal":
	default:
		return hookErrReply("invalid", "toggle scope must be global, project or personal"), nil
	}
	g := c.gate()
	cat, err := g.Current(c.native)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	entry, err := resolveTarget(cat, req.Source, req.ID)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	hookWriteMu.Lock()
	defer hookWriteMu.Unlock()
	if reply, ok := c.lockedWrite(req.Revision); !ok {
		return reply, nil
	}
	if scope == "personal" {
		records, err := c.store.Hooks(c.root)
		if err != nil {
			return hookErrReply("unavailable", err.Error()), nil
		}
		rec := trust.HookRecord{Key: trust.HookKey{Root: c.root, Source: entry.Source, ID: entry.ID}}
		for _, existing := range records {
			if existing.Key.Source == entry.Source && existing.Key.ID == entry.ID {
				rec = existing
				break
			}
		}
		v := *req.Enabled
		rec.Enabled = &v
		if err := c.store.SaveHooks(c.root, []trust.HookRecord{rec}); err != nil {
			return hookErrReply("unavailable", err.Error()), nil
		}
		if err := c.refresh(); err != nil {
			return hookErrReply("unavailable", err.Error()), nil
		}
		return c.listReply(c.gate(), false)
	}
	layer, path, err := c.hookLayerFor(scope)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	if entry.Source == "builtin" {
		if layer.Builtin == nil {
			layer.Builtin = map[string]bool{}
		}
		layer.Builtin[entry.ID] = *req.Enabled
	} else {
		if entry.Source != scope {
			return hookErrReply("invalid", fmt.Sprintf("hook %s:%s is not defined in scope %s", entry.Source, entry.ID, scope)), nil
		}
		found := false
		for i := range layer.Entries {
			if layer.Entries[i].ID == entry.ID {
				v := *req.Enabled
				layer.Entries[i].Enabled = &v
				found = true
				break
			}
		}
		if !found {
			return hookErrReply("invalid", fmt.Sprintf("hook %s:%s is not defined in scope %s", entry.Source, entry.ID, scope)), nil
		}
	}
	if err := config.SaveHooks(path, layer); err != nil {
		reply := hookErrReply("unavailable", err.Error())
		reply.Diagnostics = config.ValidateHooks(layer)
		return reply, nil
	}
	if err := c.refresh(); err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	return c.listReply(c.gate(), false)
}

func (c *hookContext) reviewAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	permanent := req.Scope != "session" && req.Scope != "session_only"
	hookWriteMu.Lock()
	defer hookWriteMu.Unlock()
	if reply, ok := c.lockedWrite(req.Revision); !ok {
		return reply, nil
	}
	g := c.gate()
	items, err := g.Review()
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	selected, err := selectReviewItems(items, req.HookSelections)
	if err != nil {
		code := "invalid"
		if errors.Is(err, errHookSelectionStale) {
			code = "changed"
		}
		return hookErrReply(code, err.Error()), nil
	}
	if len(selected) > 0 {
		if err := g.Decide(selected, permanent); err != nil {
			return hookErrReply("unavailable", err.Error()), nil
		}
	}
	if err := c.refresh(); err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	return c.listReply(c.gate(), false)
}

// parseHookSample converts an explicit v1 event document into the engine's
// input, replacing context fields with server-owned values.
func (c *hookContext) parseHookSample(raw string) (hooks.Input, error) {
	if strings.TrimSpace(raw) == "" {
		return hooks.Input{}, errors.New("an explicit sample event is required")
	}
	var doc struct {
		Version          int                 `json:"version"`
		Event            string              `json:"event"`
		TurnIndex        *int                `json:"turn_index"`
		ToolName         string              `json:"tool_name"`
		ProposedResponse string              `json:"proposed_response"`
		Args             json.RawMessage     `json:"args"`
		Result           *hooks.Result       `json:"result"`
		Changes          *hooks.Changes      `json:"changes"`
		Verification     *hooks.Verification `json:"verification"`
		Continuation     *hooks.Continuation `json:"continuation"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return hooks.Input{}, fmt.Errorf("event JSON is not valid: %v", err)
	}
	if doc.Version != 0 && doc.Version != 1 {
		return hooks.Input{}, fmt.Errorf("unsupported event version %d", doc.Version)
	}
	switch doc.Event {
	case hooks.EventPreToolUse, hooks.EventPostToolUse, hooks.EventPostToolUseFailure, hooks.EventTurnEnd:
	case "":
		return hooks.Input{}, errors.New("event is required")
	default:
		return hooks.Input{}, fmt.Errorf("unknown event %q", doc.Event)
	}
	sessionID := "headless"
	if c.state != nil {
		sessionID = c.state.SessionID()
	}
	in := hooks.Input{
		Version: 1, Event: doc.Event, SessionID: sessionID, WorkDir: c.execRoot,
		TurnIndex: doc.TurnIndex, ToolName: doc.ToolName,
		ProposedResponse: doc.ProposedResponse, Args: doc.Args,
		Result: doc.Result, Changes: doc.Changes, Verification: doc.Verification,
		Continuation: doc.Continuation, Paths: samplePaths(doc.Args, doc.Changes),
	}
	return in, nil
}

func samplePaths(args json.RawMessage, changes *hooks.Changes) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	if len(args) > 0 {
		var obj map[string]any
		if err := json.Unmarshal(args, &obj); err == nil {
			for _, key := range []string{"path", "file", "file_path"} {
				if s, ok := obj[key].(string); ok {
					add(s)
				}
			}
			for _, key := range []string{"paths", "files", "file_paths"} {
				if list, ok := obj[key].([]any); ok {
					for _, item := range list {
						if s, ok := item.(string); ok {
							add(s)
						}
					}
				}
			}
		}
	}
	if changes != nil {
		for _, p := range changes.ModifiedFiles {
			add(p)
		}
	}
	return out
}

func (c *hookContext) previewAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	in, err := c.parseHookSample(req.EventJSON)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	g := c.gate()
	infos, diags, cat, err := c.buildHookInfos(g, false)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	entry, err := resolveTarget(cat, req.Source, req.ID)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	var info *acpwire.HookInfo
	for i := range infos {
		if infos[i].Source == entry.Source && infos[i].ID == entry.ID {
			info = &infos[i]
			break
		}
	}
	matched, filters := hooks.MatchFilters(entry, in)
	reason := ""
	if info != nil {
		reason = fmt.Sprintf("state=%s approval=%s reason=%s", info.State, info.Approval, info.Reason)
	}
	res := &acpwire.HookResult{
		Matched: matched, Filters: filters, Category: "preview",
		Reason: reason, Feedback: "policy on_error=" + entryReviewOnError(entry) + "; nothing was executed",
	}
	reply, berr := c.baseReply(cat, diags)
	if berr != nil {
		return acpwire.HooksReply{}, berr
	}
	if reply.ErrorCode != "" {
		return reply, nil
	}
	reply.Result = res
	return reply, nil
}

func (c *hookContext) testAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	if !hooksExecutionOpen() {
		return hookErrReply("unavailable", "hook execution is not released"), nil
	}
	in, err := c.parseHookSample(req.EventJSON)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	g := c.gate()
	if err := c.ensureExecAuth(g); err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	eng, err := g.Engine(c.native, nil)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	entry, err := resolveTarget(eng.Catalog, req.Source, req.ID)
	if err != nil {
		return hookErrReply("invalid", err.Error()), nil
	}
	if !entry.Active {
		reason := entry.Reason
		if reason == "" {
			reason = "hook is not enabled or approved"
		}
		return hookErrReply("denied", reason), nil
	}
	single := eng.Catalog
	single.Entries = []hooks.Entry{entry}
	testEngine := &hooks.Engine{Catalog: single, Native: c.native, Executor: g}
	report := testEngine.Evaluate(ctx, in, hooks.State{})
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	matched, stage := hooks.Match(entry, in)
	res := &acpwire.HookResult{
		Matched: matched, Filters: []string{stage}, Decision: string(report.Decision),
		Feedback: report.Feedback, Category: "test",
	}
	if len(report.Activity) > 0 {
		a := report.Activity[len(report.Activity)-1]
		res.Category = a.Category
		d := int(a.Duration.Milliseconds())
		res.DurationMS = &d
		res.ExitCode = a.ExitCode
		if res.Feedback == "" {
			res.Feedback = a.Reason
		}
	}
	reply, berr := c.baseReply(single, nil)
	if berr != nil {
		return acpwire.HooksReply{}, berr
	}
	if reply.ErrorCode != "" {
		return reply, nil
	}
	reply.Result = res
	if len(report.Failed) > 0 && res.Category != "block" && res.Category != "halt" {
		reply.ErrorCode = "execution"
		reply.Reason = defaultStr(report.Feedback, "hook execution failed")
	}
	return reply, nil
}

// turnFreshlyVerified reports whether a retained turn recorded a completed
// fresh verification after step.
func turnFreshlyVerified(view session.HookTurnView, step int) bool {
	if len(view.Evidence) == 0 {
		return false
	}
	var ev rawTurnEvidence
	if err := json.Unmarshal(view.Evidence, &ev); err != nil {
		return false
	}
	if ev.Unavailable {
		return false
	}
	if ev.Freshness != "fresh" {
		return false
	}
	if len(ev.Checks) == 0 {
		return ev.Summary == "passed"
	}
	for _, c := range ev.Checks {
		if c.Outcome == "passed" && !c.Superseded && c.Step > step {
			return true
		}
	}
	return false
}

func (c *hookContext) activityAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	if c.state == nil {
		return hookErrReply("unavailable", "this context has no retained session history"), nil
	}
	g := c.gate()
	cat, err := g.Current(c.native)
	if err != nil {
		return hookErrReply("unavailable", err.Error()), nil
	}
	var filterHook *hooks.Key
	if req.Source != "" || req.ID != "" {
		entry, err := resolveTarget(cat, req.Source, req.ID)
		if err != nil {
			return hookErrReply("invalid", err.Error()), nil
		}
		filterHook = &entry.Key
	}
	turns := c.state.HookTurns()
	if req.TurnID != "" {
		if _, ok := turns[req.TurnID]; !ok {
			return hookErrReply("invalid", "turn is not retained by this session"), nil
		}
	}
	ids := make([]string, 0, len(turns))
	for id := range turns {
		ids = append(ids, id)
	}
	sortTurnIDs(ids)
	reply, berr := c.baseReply(cat, cat.Diagnostics)
	if berr != nil {
		return acpwire.HooksReply{}, berr
	}
	if reply.ErrorCode != "" {
		return reply, nil
	}
	totals := &acpwire.HookTotals{}
	for _, id := range ids {
		if req.TurnID != "" && id != req.TurnID {
			continue
		}
		view := turns[id]
		if req.TurnID != "" {
			if blocked := parseTurnBlocked(view.Blocked, id); blocked != nil {
				reply.BlockedCompletion = blocked
			}
		}
		for _, a := range parseTurnActivity(view.Activity, id) {
			if filterHook != nil && (a.Source != filterHook.Source || a.ID != filterHook.ID) {
				continue
			}
			reply.Activity = append(reply.Activity, a)
			totals.Count++
			switch a.Category {
			case "timeout":
				totals.Timeouts++
			case "error", "unavailable":
				totals.Failures++
			}
			if a.Intervention && turnFreshlyVerified(view, a.Step) {
				totals.SubsequentlyVerified++
			}
		}
	}
	reply.Totals = totals
	return reply, nil
}

func (c *hookContext) retryAction(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
	if err := ctx.Err(); err != nil {
		return acpwire.HooksReply{}, err
	}
	if !hooksExecutionOpen() {
		return hookErrReply("unavailable", "hook execution is not released"), nil
	}
	if c.runtime == nil || c.state == nil {
		return hookErrReply("unavailable", "retry requires a session"), nil
	}
	if req.TurnID == "" {
		return hookErrReply("invalid", "retry requires turnId"), nil
	}
	turns := c.state.HookTurns()
	view, ok := turns[req.TurnID]
	if !ok {
		return hookErrReply("invalid", "turn is not owned by this session"), nil
	}
	blocked := parseTurnBlocked(view.Blocked, req.TurnID)
	if blocked == nil {
		return hookErrReply("invalid", "turn is not blocked"), nil
	}
	if !blocked.CanRetry {
		return hookErrReply("busy", "turn is not retryable now"), nil
	}
	// Retry revalidates trust: a blocked completion whose failed hooks belong
	// to a project that is no longer trusted cannot run them here.
	if !c.trusted {
		for _, f := range blocked.Failed {
			if f.Source == "project" {
				return hookErrReply("unavailable", "project trust is not in force"), nil
			}
		}
	}
	c.runtime.mu.Lock()
	runner := c.runtime.Runner
	c.runtime.mu.Unlock()
	if runner == nil {
		return hookErrReply("unavailable", "this session has no runner to retry completion"), nil
	}
	err := runner.RetryCompletion(ctx, req.TurnID)
	cat, cerr := c.gate().Current(c.native)
	if cerr != nil {
		cat = hooks.Catalog{}
	}
	reply, berr := c.baseReply(cat, cat.Diagnostics)
	if berr != nil {
		return acpwire.HooksReply{}, berr
	}
	if reply.ErrorCode != "" {
		return reply, nil
	}
	if fresh, ok := c.state.HookTurns()[req.TurnID]; ok {
		reply.BlockedCompletion = parseTurnBlocked(fresh.Blocked, req.TurnID)
	}
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return acpwire.HooksReply{}, err
		case errors.Is(err, agent.ErrCompletionBusy):
			reply.ErrorCode, reply.Reason = "busy", err.Error()
		case errors.Is(err, agent.ErrCompletionStale):
			reply.ErrorCode, reply.Reason = "changed", err.Error()
		case errors.Is(err, agent.ErrCompletionBlocked):
			reply.ErrorCode, reply.Reason = "execution", err.Error()
		default:
			reply.ErrorCode, reply.Reason = "execution", err.Error()
		}
	}
	return reply, nil
}

// ProjectHookTrustAt is the headless project trust read: the folder trust
// engine's status with the project's executable hooks attached for the same
// screen.
func ProjectHookTrustAt(root, dataDir string) (acpwire.TrustStatus, error) {
	status, err := service.ProjectTrustAt(root, dataDir)
	if err != nil {
		return status, err
	}
	attach, aerr := projectHookTrustInfos(root, dataDir, status.Trusted)
	if aerr != nil {
		status.Hooks = []acpwire.HookInfo{{State: "unavailable", Reason: aerr.Error()}}
		return status, nil
	}
	status.Hooks = attach
	return status, nil
}

func projectHookTrustInfos(root, dataDir string, trusted bool) ([]acpwire.HookInfo, error) {
	canonical := trust.Canonicalize(root)
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	layers, err := loadHookLayers(home, canonical)
	if err != nil {
		return nil, err
	}
	c := &hookContext{
		root: canonical, execRoot: canonical, homeDir: home, dataDir: dataDir,
		trusted: trusted, layers: layers, store: trust.NewStore(dataDir),
		native: agent.BuiltinHooks(),
	}
	return c.executableHookInfos(c.gate())
}

// AcceptProjectHookTrustAt is the headless project trust decision: it validates
// displayed hook selections, records the folder decision through the engine,
// and only on a permanent trust that still matches the reviewed revision
// persists the selections.
func AcceptProjectHookTrustAt(root, dataDir, reviewed string, decision trust.Decision, selections []acpwire.HookSelection) (acpwire.TrustAcceptResult, error) {
	switch decision {
	case trust.DecisionTrustPermanent, trust.DecisionDontTrust:
	default:
		return acpwire.TrustAcceptResult{}, fmt.Errorf("inproc: a session trust stays with the terminal session that made it; accept trust_permanent or dont_trust")
	}
	canonical := trust.Canonicalize(root)
	home, err := os.UserHomeDir()
	if err != nil {
		return acpwire.TrustAcceptResult{}, err
	}
	failed := func(ierr error) (acpwire.TrustAcceptResult, error) {
		status, _ := ProjectHookTrustAt(root, dataDir)
		return acpwire.TrustAcceptResult{Status: status}, ierr
	}
	buildCtx := func(trusted bool) (*hookContext, error) {
		layers, err := loadHookLayers(home, canonical)
		if err != nil {
			return nil, err
		}
		return &hookContext{
			root: canonical, execRoot: canonical, homeDir: home, dataDir: dataDir,
			trusted: trusted, layers: layers, store: trust.NewStore(dataDir),
			native: agent.BuiltinHooks(),
		}, nil
	}
	c, err := buildCtx(decision == trust.DecisionTrustPermanent)
	if err != nil {
		return acpwire.TrustAcceptResult{}, err
	}
	g := c.gate()
	var selected []HookReviewItem
	if len(selections) > 0 {
		items, err := g.Review()
		if err != nil {
			return failed(err)
		}
		selected, err = selectReviewItems(items, selections)
		if err != nil {
			if errors.Is(err, errHookSelectionStale) {
				// A changed review is not a bare failure: answer Changed with
				// the refreshed status so the client re-renders the review.
				status, herr := ProjectHookTrustAt(root, dataDir)
				if herr != nil {
					return acpwire.TrustAcceptResult{}, herr
				}
				return acpwire.TrustAcceptResult{Status: status, Changed: true}, nil
			}
			return failed(err)
		}
	}
	if decision == trust.DecisionDontTrust {
		if len(selected) > 0 {
			hookWriteMu.Lock()
			derr := g.Decide(selected, true)
			hookWriteMu.Unlock()
			if derr != nil {
				return failed(derr)
			}
		}
		status, err := ProjectHookTrustAt(root, dataDir)
		return acpwire.TrustAcceptResult{Status: status}, err
	}
	result, err := service.AcceptProjectTrustAt(root, dataDir, reviewed, decision)
	if err != nil {
		return result, err
	}
	if result.Changed {
		// The reviewed folder moved: record no hook grant, show the new review.
		refreshed, herr := ProjectHookTrustAt(root, dataDir)
		if herr == nil {
			result.Status = refreshed
		}
		return result, nil
	}
	// Recheck the selections against the post-trust review before persisting.
	if len(selected) > 0 {
		freshCtx, err := buildCtx(true)
		if err != nil {
			return result, err
		}
		freshGate := freshCtx.gate()
		items, err := freshGate.Review()
		if err != nil {
			return result, err
		}
		freshSelected, rerr := selectReviewItems(items, selections)
		if rerr != nil {
			refreshed, herr := ProjectHookTrustAt(root, dataDir)
			if herr == nil {
				result.Status = refreshed
			}
			result.Changed = true
			return result, nil
		}
		hookWriteMu.Lock()
		derr := freshGate.Decide(freshSelected, true)
		hookWriteMu.Unlock()
		if derr != nil {
			return result, derr
		}
	}
	refreshed, herr := ProjectHookTrustAt(root, dataDir)
	if herr == nil {
		result.Status = refreshed
	}
	return result, nil
}

// trustHooks is Deps.TrustHooks: the executable hooks awaiting review, listed
// even before the folder itself is trusted.
func (rt *Runtime) trustHooks() ([]acpwire.HookInfo, error) {
	c, err := resolveHookContext(rt)
	if err != nil {
		return nil, err
	}
	return c.executableHookInfos(c.gate())
}

// applyTrustWithHooks is Deps.ApplyTrustWithHooks: explicit hook decisions are
// recorded before the trusted config is loaded and project commands activate.
func (rt *Runtime) applyTrustWithHooks(ctx context.Context, decision trust.Decision, selections []acpwire.HookSelection) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, err := resolveHookContext(rt)
	if err != nil {
		return err
	}
	g := c.gate()
	permanent := decision != trust.DecisionTrustSession
	if len(selections) > 0 {
		hookWriteMu.Lock()
		err := c.applyHookSelections(g, selections, permanent)
		hookWriteMu.Unlock()
		if err != nil {
			return err
		}
	}
	if decision == trust.DecisionDontTrust {
		return nil
	}
	return rt.applyClientTrust(ctx, decision)
}

// acceptProjectTrustWithHooks is Deps.AcceptWithHooks: the permanent folder
// decision and its explicit hook selections are recorded together, and a
// changed folder review grants nothing.
func (rt *Runtime) acceptProjectTrustWithHooks(ctx context.Context, reviewed string, decision trust.Decision, selections []acpwire.HookSelection) (acpwire.TrustAcceptResult, error) {
	switch decision {
	case trust.DecisionTrustPermanent, trust.DecisionDontTrust:
	default:
		return acpwire.TrustAcceptResult{}, errNotATrust
	}
	if err := ctx.Err(); err != nil {
		return acpwire.TrustAcceptResult{}, err
	}
	if len(selections) == 0 {
		// Selection-free requests keep the legacy behaviour exactly: hook
		// discovery does not run, so an unparseable config cannot turn a
		// decline into a discovery error.
		store := trust.NewStore(rt.hookDataDir())
		if decision == trust.DecisionDontTrust {
			status, err := rt.projectTrustStatus(ctx)
			return acpwire.TrustAcceptResult{Status: status}, err
		}
		after, err := trust.Accept(store, rt.WorkingDir, reviewed)
		result := acpwire.TrustAcceptResult{Status: trustStatusWire(after)}
		if errors.Is(err, trust.ErrReviewChanged) {
			result.Changed = true
			return result, nil
		}
		if err != nil {
			return result, rt.trustNotApplied(err)
		}
		if err := rt.putTrustInForce(ctx); err != nil {
			return result, err
		}
		return result, nil
	}
	c, err := resolveHookContext(rt)
	if err != nil {
		return acpwire.TrustAcceptResult{}, err
	}
	g := c.gate()
	items, err := g.Review()
	if err != nil {
		return acpwire.TrustAcceptResult{}, err
	}
	selected, err := selectReviewItems(items, selections)
	if err != nil {
		return acpwire.TrustAcceptResult{}, err
	}
	if decision == trust.DecisionDontTrust {
		if len(selected) > 0 {
			hookWriteMu.Lock()
			derr := g.Decide(selected, true)
			hookWriteMu.Unlock()
			if derr != nil {
				return acpwire.TrustAcceptResult{}, derr
			}
		}
		status, err := rt.projectTrustStatusWithHooks(ctx)
		return acpwire.TrustAcceptResult{Status: status}, err
	}
	store := trust.NewStore(rt.hookDataDir())
	after, err := trust.Accept(store, rt.WorkingDir, reviewed)
	result := acpwire.TrustAcceptResult{Status: trustStatusWire(after)}
	if errors.Is(err, trust.ErrReviewChanged) {
		result.Changed = true
		status, herr := rt.projectTrustStatusWithHooks(ctx)
		if herr == nil {
			result.Status = status
		}
		return result, nil
	}
	if err != nil {
		return result, rt.trustNotApplied(err)
	}
	if len(selections) > 0 {
		freshCtx, err := resolveHookContext(rt)
		if err != nil {
			return result, err
		}
		freshGate := freshCtx.gate()
		items, err := freshGate.Review()
		if err != nil {
			return result, err
		}
		freshSelected, rerr := selectReviewItems(items, selections)
		if rerr != nil {
			result.Changed = true
			status, herr := rt.projectTrustStatusWithHooks(ctx)
			if herr == nil {
				result.Status = status
			}
			return result, nil
		}
		hookWriteMu.Lock()
		derr := freshGate.Decide(freshSelected, true)
		hookWriteMu.Unlock()
		if derr != nil {
			return result, derr
		}
	}
	if err := rt.putTrustInForce(ctx); err != nil {
		return result, err
	}
	status, herr := rt.projectTrustStatusWithHooks(ctx)
	if herr == nil {
		result.Status = status
	}
	return result, nil
}

func (rt *Runtime) projectTrustStatusWithHooks(ctx context.Context) (acpwire.TrustStatus, error) {
	status, err := rt.projectTrustStatus(ctx)
	if err != nil {
		return status, err
	}
	hooks, herr := rt.trustHooks()
	if herr != nil {
		status.Hooks = []acpwire.HookInfo{{State: "unavailable", Reason: herr.Error()}}
	} else {
		status.Hooks = hooks
	}
	return status, nil
}
