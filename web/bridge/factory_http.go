package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// FactoryAPI keeps HTTP transport separate from the durable controller.
type FactoryAPI interface {
	Create(FactoryCreate) (FactoryItem, error)
	Get(string) (FactoryItem, error)
	List() []FactoryItem
	Command(context.Context, string, FactoryCommand) (FactoryItem, error)

	// The four below are the MCP service surface. Each takes the
	// server-authenticated principal as an argument, because the REST body and
	// the MCP arguments must never be able to name their own client. The
	// Prepare step runs outside the policy lock; the three durable steps run
	// inside it and do no external work.
	PrepareDraft(FactoryCreate) (FactoryCreate, error)
	CreateDraftAuthorized(FactoryCreate, FactoryCreate, factoryPrincipal) (FactoryItem, error)
	ReplaceDraftAuthorized(string, FactoryCreate, FactoryCreate, uint64, *string, factoryPrincipal) (FactoryItem, error)
	CommandAuthorized(context.Context, string, FactoryCommand, factoryPrincipal) (FactoryItem, error)
}
type factoryAPI struct {
	store      *FactoryStore
	controller *FactoryController
	fleet      *Fleet
	// assessor is the optional adapter that answers an explicitly requested
	// completion assessment. It is nil by default, and a nil adapter records
	// the assessment as unavailable: an assessment that does not exist is a
	// state the surfaces render, and it never starts a planner of its own.
	assessor FactoryCompletionAssessor

	// followRunMu keeps one followDefaults run at a time; followMu schedules
	// follow loops, remembering a save that arrives while one runs. followWake
	// wakes a loop sleeping on the retry timer when a save arrives.
	followRunMu  sync.Mutex
	followMu     sync.Mutex
	followActive bool
	followPend   bool
	followWake   chan struct{}
	followAfter  func(time.Duration) <-chan time.Time
}

var errFactoryConfig = errors.New("factory configuration or capability unsupported")
var errFactoryInput = errors.New("invalid factory input")

// factoryNativeWorkspaceReason answers a workspace named "native", which is the
// word for running without one and never a workspace.
const factoryNativeWorkspaceReason = "native is not a workspace: set config.native to true and leave config.workspace out"

// errFactoryTooLarge is a factory request body past factoryRequestLimit, the
// 413 too_large class the sibling decoders answer (factory-polish R12).
var errFactoryTooLarge = errors.New("factory request body too large")

// factoryStudioRevisionActor is the identity a Studio plan-revision command is
// journalled under. It is derived here, on the server side of the transport:
// FactoryCommand and FactoryRevisionCommand carry no field that could name an
// identity, and factoryDecode refuses unknown fields, so the authenticated
// Studio surface is the only caller that reaches the plain Command path with
// one of these kinds.
const factoryStudioRevisionActor = "studio"

// factoryFollowUpCandidate is the exact follow-up draft a user confirmed,
// normalised as the normal factory draft it becomes. It performs no external
// work: the transport preflight reaches the fleet, and this is the validation
// the journal itself can make before it records the intent.
//
// The returned create is keyed by the deterministic follow-up request identity
// the caller supplies, so a request id in the payload is neither needed nor
// used.
func factoryFollowUpCandidate(c FactoryCreate) (FactoryCreate, error) {
	normalized := c
	if strings.TrimSpace(normalized.RequestID) == "" {
		normalized.RequestID = "follow-up"
	}
	if err := factoryNormalize(&normalized); err != nil {
		return FactoryCreate{}, factoryInputError(err)
	}
	normalized.RequestID = ""
	return normalized, nil
}

func NewFactoryAPI(store *FactoryStore, controller *FactoryController, fleet *Fleet) FactoryAPI {
	api := &factoryAPI{store: store, controller: controller, fleet: fleet}
	if store != nil && fleet != nil {
		store.attachLiveSink(fleet.emit)
	}
	// A default saved just before a stop is applied once the factory starts.
	api.scheduleFollow()
	return api
}

// factoryPrioritySetter is the part of the factory service the batch priority
// route needs: one request moving 1..32 items into one tier, all or nothing.
//
// It is asked of the service rather than declared on FactoryAPI, so a transport
// that only serves the journal routes — and every narrow fake standing in for
// one — keeps implementing FactoryAPI unchanged.
type factoryPrioritySetter interface {
	SetPriorityBatch(FactorySetPriorityRequest, time.Time) ([]FactoryItem, error)
}

// factoryActorPrioritySetter is the priority setter for a transport that knows
// the caller (factory-polish R10). It is optional, like factorySourceRefresher,
// so a narrow fake that only knows the actorless form keeps compiling.
type factoryActorPrioritySetter interface {
	SetPriorityBatchFor(FactorySetPriorityRequest, *factoryPrincipal, time.Time) ([]FactoryItem, error)
}

// SetPriorityBatch moves a whole selection into one queue tier (design D5). It
// is the Studio's batch control and the shape the MCP tool will take: a person
// marks a programme high or low in one call, and the members keep their order.
func (a *factoryAPI) SetPriorityBatch(req FactorySetPriorityRequest, now time.Time) ([]FactoryItem, error) {
	if a == nil || a.store == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	return a.store.SetPriorityBatch(req, nil, now)
}

// SetPriorityBatchFor is the batch priority move as the Studio route takes it
// (factory-polish R10): the same all-or-nothing store call, journalled under
// the Studio principal so the priority_changed event carries its actor, like the
// discard and sources/refresh routes already do.
func (a *factoryAPI) SetPriorityBatchFor(req FactorySetPriorityRequest, p *factoryPrincipal, now time.Time) ([]FactoryItem, error) {
	if a == nil || a.store == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	return a.store.SetPriorityBatch(req, p, now)
}

// SetPriorityAuthorized is the batch priority move as an authenticated MCP
// client takes it: the same all-or-nothing store call, journalled under the
// principal that was authenticated for it. Its grant check is the caller's —
// the tool that reaches this point has already read the client's capability —
// and the store refuses every item it cannot move before writing anything.
func (a *factoryAPI) SetPriorityAuthorized(_ context.Context, req FactorySetPriorityRequest, p factoryPrincipal, now time.Time) ([]FactoryItem, error) {
	if a == nil || a.store == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	return a.store.SetPriorityBatch(req, &p, now)
}
func (a *factoryAPI) priorRequest(id string) bool {
	if a.store == nil {
		return false
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	_, ok := a.store.requests[id]
	return ok
}

// Get answers one item, with its submission's size counted over the journal as
// it stands: a discarded member leaves the count, and the stored field stays
// what the call wrote (spec 4 D6). A discarded item is still returned here, by
// its id, so links and request-id replays resolve.
func (a *factoryAPI) Get(id string) (FactoryItem, error) {
	if a.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	item, sizes, err := a.store.GetWithSizes(id)
	if err != nil {
		return FactoryItem{}, err
	}
	return withAssessmentFreshness(factorySizedItem(item, sizes)), nil
}

// ItemForRequest answers the item a journalled request already produced. It is
// the factoryReplayer a run control's repeat is answered from: a retry's
// command names the decision it answers, which the journal no longer holds once
// the retry applied, so the request id is what identifies the operation a
// second time.
func (a *factoryAPI) ItemForRequest(requestID string) (FactoryItem, bool) {
	if a.store == nil || strings.TrimSpace(requestID) == "" {
		return FactoryItem{}, false
	}
	item, ok := a.store.ItemForRequest(requestID)
	if !ok {
		return FactoryItem{}, false
	}
	return withAssessmentFreshness(factorySizedItem(item, a.store.SubmissionSizes())), true
}

// factorySignalsReader is what the summary list needs of the factory service
// for the items' early warnings. It is asked of the service rather than added
// to FactoryAPI, so every narrow fake standing in for a transport keeps
// implementing FactoryAPI unchanged and answers no signals.
type factorySignalsReader interface {
	ItemSignals() map[string][]FactorySignal
}

// factoryReviewStatsReader is what the review-stats route and the MCP tool
// need of the factory service: per-model review statistics over a window of
// days. Like factorySignalsReader it is asked of the concrete service so
// narrow fakes are unchanged.
type factoryReviewStatsReader interface {
	ReviewStats(days int) []FactoryReviewStats
}

// ItemSignals answers the item signals from the controller's cache.
func (a *factoryAPI) ItemSignals() map[string][]FactorySignal {
	if a == nil || a.controller == nil {
		return nil
	}
	return a.controller.factoryItemSignalsOf(a.controller.now())
}

// ReviewStats answers per-model review statistics over days, read-only from
// the journal.
func (a *factoryAPI) ReviewStats(days int) []FactoryReviewStats {
	if a == nil || a.store == nil {
		return []FactoryReviewStats{}
	}
	if days <= 0 {
		days = 7
	}
	if days > 30 {
		days = 30
	}
	now := time.Now().UTC()
	if a.controller != nil {
		now = a.controller.now()
	}
	return factoryReviewStatsOf(a.store.ListAll(), now.Add(-time.Duration(days)*24*time.Hour))
}

// factoryListAllReader is what the items route needs of the factory service when
// a caller asks for the discarded items too. It is asked of the concrete API for
// the same reason factoryStatusReader is asked of it: a transport that only
// serves the journal routes — and every fake that stands in for one — keeps
// implementing FactoryAPI unchanged, and answers the default list.
type factoryListAllReader interface {
	ListAll() []FactoryItem
}

// factoryActorCreator is what the items route needs of the factory service when
// the request's actor can be journalled with the draft it creates. It is asked
// of the concrete API for the same reason factoryListAllReader is: every fake
// that stands in for a transport keeps implementing FactoryAPI unchanged.
type factoryActorCreator interface {
	CreateFrom(Actor, FactoryCreate) (FactoryItem, error)
}

// List answers the project's live items: an archived item is left out (spec
// D2), and a discarded draft was thrown away before it was approved, so it is
// in no list.
func (a *factoryAPI) List() []FactoryItem {
	return a.factoryList(false, false)
}

// ListAll answers every item the journal holds, discarded and archived ones
// included. It is what `?include=discarded` or `?include=closed` on the items
// route and includeDiscarded or includeClosed on the MCP list read (spec 1 D4).
func (a *factoryAPI) ListAll() []FactoryItem {
	return a.factoryList(true, true)
}

// ChangedSince answers the items whose last write is above seq, the sequence now,
// and the bridge time a cursor is made of (factory-manager design D9). The
// journal's order is the store's, so this is a pass-through: nothing about a
// change is derived twice.
func (a *factoryAPI) ChangedSince(seq uint64) ([]FactoryItem, uint64, time.Time) {
	if a.store == nil {
		return nil, 0, time.Time{}
	}
	return a.store.ChangedSince(seq)
}

// factoryList renders the items one caller asked for, with each submission's
// size taken from the store's index rather than counted by copying an item
// (spec D3). includeClosed reads the whole journal, archived items included;
// without it only the hot list is read.
func (a *factoryAPI) factoryList(includeDiscarded, includeClosed bool) []FactoryItem {
	if a.store == nil {
		return []FactoryItem{}
	}
	items := a.store.List()
	if includeClosed {
		items = a.store.ListAll()
	}
	sizes := a.store.SubmissionSizes()
	out := make([]FactoryItem, 0, len(items))
	for _, item := range items {
		if item.State == "discarded" && !includeDiscarded {
			continue
		}
		out = append(out, withAssessmentFreshness(factorySizedItem(item, sizes)))
	}
	return out
}
func (a *factoryAPI) Create(req FactoryCreate) (FactoryItem, error) {
	return a.createFrom(nil, req)
}

// CreateFrom is Create for a Studio request, journalling the draft it creates
// under the actor that request was attributed to (who-did-what D3). The item's
// replay identity is still the request the operator sent: the actor is
// attribution, not identity.
func (a *factoryAPI) CreateFrom(actor Actor, req FactoryCreate) (FactoryItem, error) {
	p := &factoryPrincipal{Actor: actor}
	if strings.TrimSpace(actor.Kind) == "" {
		p = nil
	}
	return a.createFrom(p, req)
}

func (a *factoryAPI) createFrom(p *factoryPrincipal, req FactoryCreate) (FactoryItem, error) {
	if a.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	// A replay returns the original item, so it must be recognised before the
	// project's defaults are read: resolution consults mutable state and is
	// therefore not deterministic, while the replay identity is the request the
	// operator sent. It is also recognised before a source is read: a request
	// that already committed is answered by what it sent, and a branch that has
	// moved since must not turn a retry into a second read (decision 1, D3).
	if a.priorRequest(req.RequestID) {
		item, err := a.store.CreateResolvedFrom(req, req, p, time.Now().UTC())
		if err != nil {
			return FactoryItem{}, err
		}
		return a.factoryCurrent(item), nil
	}
	// The sources are resolved into text before default resolution, so what a
	// request read from its repository is never replaced by a value resolution
	// supplied. req keeps its own bytes: it is the replay identity.
	sourced, err := a.factoryReadSources(context.Background(), req)
	if err != nil {
		return FactoryItem{}, err
	}
	resolved, err := a.factoryResolveDefaults(sourced)
	if err != nil {
		return FactoryItem{}, err
	}
	a.factoryDefaultDraftHost(&resolved.Config)
	resolved.Config, err = a.factoryResolveOCRConfig(context.Background(), resolved.Config)
	if err != nil {
		return FactoryItem{}, err
	}
	if err = factoryNormalize(&resolved); err != nil {
		return FactoryItem{}, factoryInputError(err)
	}
	if err = a.preflight(context.Background(), resolved.Config, req.RequestID); err != nil {
		return FactoryItem{}, err
	}
	if err = a.factoryValidateAcceptanceCriteria(context.Background(), resolved.Config.ProjectRoot, resolved.AcceptanceCriteria, false); err != nil {
		return FactoryItem{}, err
	}
	// The pictures the request sent are stored by digest here, so the journal
	// keeps only their descriptions (pictures P1).
	if err = a.factoryStorePictures(&resolved); err != nil {
		return FactoryItem{}, err
	}
	return a.store.CreateResolvedFrom(req, resolved, p, time.Now().UTC())
}

// factoryCurrent answers the item a replay produced as the journal holds it
// now, or the replayed value when the journal no longer holds it.
//
// The store's replay is recognised by the request record, which froze the item
// as that append left it. A client retrying a spent request id needs the item,
// not the snapshot: an item edited, approved or discarded since reads as it is
// now, so a replay cannot be mistaken for a live draft (spec 1 D5).
func (a *factoryAPI) factoryCurrent(replayed FactoryItem) FactoryItem {
	if a.store == nil || replayed.ID == "" {
		return replayed
	}
	current, err := a.store.Get(replayed.ID)
	if err != nil {
		return replayed
	}
	return current
}

// PrepareFrozen resolves, normalizes and preflights one handoff without
// writing anything, so a conversion can freeze the exact configuration and the
// project-settings version it was reviewed against before it reserves an
// intent. It is the read-only half of Create: Create's own behaviour is
// unchanged, and nothing here touches the factory journal.
func (a *factoryAPI) PrepareFrozen(req FactoryCreate) (FactoryCreate, string, error) {
	resolved, err := a.prepareDraft(req)
	if err != nil {
		return FactoryCreate{}, "", err
	}
	if a.fleet == nil || a.fleet.ws == nil {
		return FactoryCreate{}, "", fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	settingsVersion, err := a.factorySettingsVersion(context.Background(), resolved.Config.ProjectRoot)
	if err != nil {
		return FactoryCreate{}, "", err
	}
	return resolved, settingsVersion, nil
}

// factorySessionSubagents reads the Marshal session's reported child state
// from the control session's status. It is the only place the bridge learns
// what defaults the runtime would apply, and it reads them from the status
// JSON: the bridge never imports the agent side.
//
// Every failure — no control agent, no session, an agent that does not answer
// the method — contributes nothing, which is exactly what a session reporting
// neither defaults nor capabilities contributes. An override that demands
// enforcement is then refused at approval rather than resolved against a
// guess, and a configuration that states no override keeps the behaviour it
// has always had.
func (a *factoryAPI) factorySessionSubagents(ctx context.Context) *factorySubagentRuntime {
	if a == nil || a.fleet == nil {
		return nil
	}
	raw, err := a.fleet.controlCall(ctx, "session/status", nil, true)
	if err != nil {
		return nil
	}
	var status struct {
		SubagentControls *struct {
			Settings bool `json:"settings"`
		} `json:"subagentControls"`
		SubagentDefaults *struct {
			Settings struct {
				Enabled     bool   `json:"enabled"`
				Model       string `json:"model"`
				Concurrency int    `json:"concurrency"`
			} `json:"settings"`
			Digest string `json:"digest"`
		} `json:"subagentDefaults"`
	}
	if json.Unmarshal(raw, &status) != nil || status.SubagentDefaults == nil {
		return nil
	}
	return &factorySubagentRuntime{
		Settings:    status.SubagentControls != nil && status.SubagentControls.Settings,
		Enabled:     status.SubagentDefaults.Settings.Enabled,
		Model:       status.SubagentDefaults.Settings.Model,
		Concurrency: status.SubagentDefaults.Settings.Concurrency,
		Digest:      status.SubagentDefaults.Digest,
	}
}

// factorySettingsVersion is the version a review surface displays and an
// approval echoes back: the project's settings ETag and, when the session
// reports them, the digest of the defaults it derived. A change on either
// side makes a reviewed version stale, because the approval would otherwise
// freeze settings nobody looked at.
//
// A session that reports no defaults contributes no digest, so the version
// stays the project's ETag alone and a review of a project without a Marshal
// snapshot behaves exactly as it always did.
func (a *factoryAPI) factorySettingsVersion(ctx context.Context, root string) (string, error) {
	return a.factorySettingsVersionOf(ctx, root, a.factorySessionSubagents(ctx))
}

// factorySettingsRecheckTimeout bounds the version recheck a conversion makes
// after it has reserved the draft.
//
// The seam takes no caller's context — a conversion rechecks the version its
// own preflight read, not whatever the request has left — so without a bound a
// control session that stopped answering would hold the handler, and the
// draft's conversion lock, until it recovered.
const factorySettingsRecheckTimeout = 30 * time.Second

// FactorySettingsVersion is the composed version a review displays and an
// approval echoes back, read without a caller's context: the project's ETag
// together with the control session's reported subagent digest. It is the
// settingsVersionSource a working-draft conversion rechecks through, so a
// conversion compares exactly the version its preflight returned.
func (a *factoryAPI) FactorySettingsVersion(root string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), factorySettingsRecheckTimeout)
	defer cancel()
	return a.factorySettingsVersion(ctx, root)
}

// FactoryIntakeRepo is the repository a project's intake files work into, or
// "" when the project states none.
//
// It is read by working-draft conversion and by nothing else. A draft stores a
// repository only when its person chose one, so a blank repository in a draft
// means "the project's intake decides" (working-drafts spec §2). The create
// route keeps its own rule — a handoff states its repository, and no default
// supplies it (§4.8) — so this is a reading a caller may *choose* to apply,
// never a fill inside default resolution, where it would silently widen the
// acceptance contract of every route that resolves a handoff.
func (a *factoryAPI) FactoryIntakeRepo(root string) string {
	if a == nil || a.fleet == nil || a.fleet.ws == nil {
		return ""
	}
	return strings.TrimSpace(a.fleet.ws.ProjectSettingsFor(root).Intake.RepoID)
}

// factorySettingsVersionOf composes the version from an already-read runtime
// report, so an approval that needs the report for resolution as well reads
// the control session once.
func (a *factoryAPI) factorySettingsVersionOf(ctx context.Context, root string, rt *factorySubagentRuntime) (string, error) {
	if a == nil || a.fleet == nil || a.fleet.ws == nil {
		return "", fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	etag, err := a.fleet.ws.ProjectSettingsETag(root)
	if err != nil {
		return "", fmt.Errorf("%w: project settings version: %v", ErrFactoryUnavailable, err)
	}
	version := etag
	if rt != nil && rt.Digest != "" {
		version += ":" + rt.Digest
	}
	// The verification catalog's own digest joins the version when the host
	// serves one: a profile changed between a review (or dry run) and an
	// approval is then refused as settings changed instead of freezing a
	// different descriptor under the same name. A host without the method adds
	// nothing, so an older daemon keeps the exact version it had.
	if digest := a.factoryVerificationCatalogDigest(ctx); digest != "" {
		version += ":verify=" + digest
	}
	// A host that defines provider pools or budgets joins the version through
	// its settings ETag: the approval freezes the ordered routes a pool
	// resolved to, so a host edit between review and approval must be refused
	// as settings changed rather than freezing a route order nobody reviewed. A
	// host without pools or budgets adds nothing, so an older host keeps the
	// exact version it had.
	if a.store != nil {
		if settings, hostETag, herr := a.store.HostSettings(); herr == nil {
			if len(settings.ProviderPools) > 0 || len(settings.ProviderBudgets) > 0 {
				version += ":host=" + hostETag
			}
		}
	}
	return version, nil
}

// factoryFreezeSubagents resolves the subagent settings an approval revision
// freezes, refusing the two cases that cannot be honoured.
//
// displayed is the version the reviewer saw. When the caller sends one it must
// still be current, or the approval is refused as a conflict: the settings it
// would freeze are not the settings that were displayed. A caller that sends
// none — a legacy client, or a command replayed from an older journal — is not
// checked, and proceeds as it always did.
//
// An override that asks the runtime to enforce subagent settings needs a
// session that advertises per-session settings; without one the request is
// refused as unsupported rather than approved and quietly ignored. A resolved
// concurrency outside the enforceable range is refused too, never clamped.
func (a *factoryAPI) factoryFreezeSubagents(ctx context.Context, root string, c FactoryConfig, displayed string) (*factorySubagentFreeze, error) {
	runtime := a.factorySessionSubagents(ctx)
	current, err := a.factorySettingsVersionOf(ctx, root, runtime)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(displayed) != "" && displayed != current {
		return nil, fmt.Errorf("%w: project or session settings changed since review (reviewed %q, now %q)", ErrFactoryConflict, displayed, current)
	}
	var defaults *FactoryDefaults
	if a.fleet != nil && a.fleet.ws != nil && root != "" {
		defaults = a.fleet.ws.ProjectSettingsFor(root).FactoryDefaults
	}
	return a.factoryResolveSubagentFreeze(c, defaults, runtime)
}

// factoryResolveSubagentFreeze resolves the subagent settings an approval
// freezes for one configuration against the project's factory defaults and a
// session report already read. It performs no settings-version check:
// factoryFreezeSubagents adds the review-time check, and a thread card's
// settings digest calls this through the same resolver so the two never
// disagree about what an approval would freeze.
func (a *factoryAPI) factoryResolveSubagentFreeze(c FactoryConfig, defaults *FactoryDefaults, runtime *factorySubagentRuntime) (*factorySubagentFreeze, error) {
	implementer, reviewer := factoryResolveSubagents(c, defaults, runtime)
	if factorySubagentEnforcement(c, defaults) {
		if runtime == nil || !runtime.Settings {
			return nil, fmt.Errorf("%w: the session does not support per-session subagent settings, so the override cannot be enforced", errFactoryConfig)
		}
		for _, role := range []struct {
			name string
			r    factorySubagentResolution
		}{{"implementer", implementer}, {"reviewer", reviewer}} {
			if !factorySubagentConcurrencySupported(role.r.Settings.Concurrency) {
				return nil, fmt.Errorf("%w: %s subagent concurrency %d is outside %d..%d", errFactoryConfig, role.name, role.r.Settings.Concurrency, factorySubagentMinConcurrency, factorySubagentMaxConcurrency)
			}
		}
	}
	return &factorySubagentFreeze{implementer: implementer.Settings, reviewer: reviewer.Settings}, nil
}

// ThreadResolvedFreeze answers what approving each configuration would freeze
// beyond its own configuration: the resolved subagent settings, through the
// same resolver an approval uses, and the verification catalog's digest. A
// thread card's settings digest reads it, so a card changes only when what its
// press would approve changes.
func (a *factoryAPI) ThreadResolvedFreeze(ctx context.Context, root string, configs []FactoryConfig) ([]factorySubagentFreeze, string, error) {
	runtime := a.factorySessionSubagents(ctx)
	var defaults *FactoryDefaults
	if a.fleet != nil && a.fleet.ws != nil && root != "" {
		defaults = a.fleet.ws.ProjectSettingsFor(root).FactoryDefaults
	}
	out := make([]factorySubagentFreeze, 0, len(configs))
	for _, c := range configs {
		frozen, err := a.factoryResolveSubagentFreeze(c, defaults, runtime)
		if err != nil {
			return nil, "", err
		}
		out = append(out, *frozen)
	}
	return out, a.factoryVerificationCatalogDigest(ctx), nil
}

// PrepareDraft resolves, normalizes and preflights one candidate draft without
// writing anything: the half of an authorized create or replacement that must
// not run while the policy lock is held, because resolution reads mutable
// project state and preflight reaches the forge and the workspace store.
func (a *factoryAPI) PrepareDraft(req FactoryCreate) (FactoryCreate, error) {
	return a.prepareDraft(req)
}

// PrepareDraftWithSources is PrepareDraft with, per inheritable field, the
// layer that filled it: what a dry run answers, and the same resolution the
// real call runs, so the two cannot disagree about a value.
func (a *factoryAPI) PrepareDraftWithSources(req FactoryCreate) (FactoryCreate, map[string]string, error) {
	return a.prepareDraftWithSources(req)
}

// prepareDraft is the shared no-lock half of every create path.
func (a *factoryAPI) prepareDraft(req FactoryCreate) (FactoryCreate, error) {
	resolved, _, err := a.prepareDraftWithSources(req)
	return resolved, err
}

// prepareDraftWithSources is the one implementation of prepareDraft: reading a
// source into the text it names, resolution with its source map, then
// normalisation — which is where the import limit is enforced — and preflight.
func (a *factoryAPI) prepareDraftWithSources(req FactoryCreate) (FactoryCreate, map[string]string, error) {
	// The sources are read before default resolution, so the text a draft
	// carries was named by the request and never supplied by resolution.
	sourced, err := a.factoryReadSources(context.Background(), req)
	if err != nil {
		return FactoryCreate{}, nil, err
	}
	resolved, sources, err := a.factoryResolveDefaultsWithSources(sourced)
	if err != nil {
		return FactoryCreate{}, nil, err
	}
	a.factoryDefaultDraftHost(&resolved.Config)
	resolved.Config, err = a.factoryResolveOCRConfig(context.Background(), resolved.Config)
	if err != nil {
		return FactoryCreate{}, nil, err
	}
	if err = factoryNormalize(&resolved); err != nil {
		return FactoryCreate{}, nil, factoryInputError(err)
	}
	if err = a.preflight(context.Background(), resolved.Config, req.RequestID); err != nil {
		return FactoryCreate{}, nil, err
	}
	if err = a.factoryValidateAcceptanceCriteria(context.Background(), resolved.Config.ProjectRoot, resolved.AcceptanceCriteria, false); err != nil {
		return FactoryCreate{}, nil, err
	}
	return resolved, sources, nil
}

// factoryDefaultDraftHost fills the local host when the home knows only one
// host and the request named none: with one host configured the factory is
// unchanged (multi-host factory design H5, decision 6), while a multi-host
// factory defaults a draft to "any" and lets placement choose (decision 4).
func (a *factoryAPI) factoryDefaultDraftHost(cfg *FactoryConfig) {
	if cfg.HostID != "" {
		return
	}
	if a != nil && a.controller != nil && a.controller.factoryMultiHost() {
		return
	}
	cfg.HostID = factoryHostLocal
}

// CreateDraftAuthorized journals a draft an authenticated MCP client proposed.
// It is the durable half of an authorized create: the caller holds the policy
// lock, has authorized createDraft, and has already resolved, normalized and
// preflighted the candidate with PrepareDraft. Nothing here does external work,
// and the provenance rides the same append that creates the item.
//
// The journal's request identity is namespaced and the client's own ID survives
// only in provenance. A request that already committed replays its original
// item before the candidate is read, so a retry after a lost response returns
// what is durable instead of a second draft.
func (a *factoryAPI) CreateDraftAuthorized(req, resolved FactoryCreate, p factoryPrincipal) (FactoryItem, error) {
	if a.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(p.Action) == "" ||
		(strings.TrimSpace(p.ClientID) == "" && strings.TrimSpace(p.SessionID) == "") {
		return FactoryItem{}, fmt.Errorf("%w: authenticated principal and action required", errFactoryInput)
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return FactoryItem{}, fmt.Errorf("%w: requestId required", errFactoryInput)
	}
	p.RequestID = req.RequestID
	// The journal's request identity comes from the principal: a client's own
	// identity, or a built-in session's instance, project and session. Two
	// principals naming one request id stay two operations.
	scoped := p.scoped(req.RequestID)
	req.RequestID = scoped
	resolved.RequestID = scoped
	// The pictures the draft carries are stored by digest before the append, so
	// the journal keeps only their descriptions (pictures P1).
	if err := a.factoryStorePictures(&resolved); err != nil {
		return FactoryItem{}, err
	}
	replay := a.priorRequest(scoped)
	item, err := a.store.CreateAuthorized(req, resolved, p, time.Now().UTC())
	if err != nil {
		return FactoryItem{}, err
	}
	if replay {
		// The request was already spent, so this is a retry answering the item
		// it made: an item edited or discarded since reads as it is now, so the
		// client cannot mistake a spent request id for a live draft (spec 1 D5).
		return a.factoryCurrent(item), nil
	}
	return item, nil
}

// SubmitAuthorized journals one MCP client's submission: a feature's plans as
// drafts, in the order the call gives them.
//
// The caller has already checked the call's shape and authorized createDraft on
// every repository it names; the store writes the whole set under its own lock —
// every draft or none — and every draft carries the principal's provenance in
// the append that creates it.
//
// The call's request identity is scoped by the principal before the store sees
// it, exactly as a single create's is: two principals naming one request id stay
// two submissions, and a repeat of one call names the same one. The submission
// id is derived from that scoped identity, so a repeat finds the drafts the
// interrupted attempt wrote instead of making a second set.
func (a *factoryAPI) SubmitAuthorized(sub factorySubmission, p factoryPrincipal) ([]FactoryItem, error) {
	if a.store == nil {
		return nil, ErrFactoryUnavailable
	}
	if strings.TrimSpace(p.Action) == "" ||
		(strings.TrimSpace(p.ClientID) == "" && strings.TrimSpace(p.SessionID) == "") {
		return nil, fmt.Errorf("%w: authenticated principal and action required", errFactoryInput)
	}
	if strings.TrimSpace(sub.RequestID) == "" {
		return nil, fmt.Errorf("%w: requestId required", errFactoryInput)
	}
	p.RequestID = sub.RequestID
	sub.RequestID = p.scoped(sub.RequestID)
	if sub.Append {
		// An append grows a submission that already has an identity, so that
		// identity is not recomputed: the digest names the call that made the
		// submission, and this is a different call. Its own request id keys the
		// replay instead, namespaced by the submission it grows, so one request
		// id used against two submissions is two calls (spec 4 D5).
		if strings.TrimSpace(sub.ID) == "" {
			return nil, fmt.Errorf("%w: an append names the submission it grows", errFactoryInput)
		}
		sub.RequestID = factorySubmissionAppendRequest(sub.ID, sub.RequestID)
	} else {
		sub.ID = factorySubmissionID(p.ClientID, p.ProjectID, sub.RequestID)
	}
	sub.Principal = p
	return a.store.Submit(sub, time.Now().UTC())
}

// ReplaceDraftAuthorized replaces an unapproved draft's content on behalf of an
// authenticated MCP client. It is the durable half of an authorized edit: the
// caller holds the policy lock, has authorized editDraft, and has already
// validated the candidate with PrepareDraft. The store rechecks the state, the
// item/project/repo identity and the expected version under its own lock, so a
// draft approved in the meantime is refused rather than rewritten.
//
// req is the replacement as the client sent it and resolved is the same
// replacement with its sources read and its configuration resolved. Both are
// passed because the journal's identity is the request and its content is the
// resolved draft: a retried update that named a source must be answered by what
// it sent, never by text read on a later attempt (spec 4 D3).
// submission is the submission the replacement moves the draft to: nil leaves
// the ref where it is, "" takes the draft out of its submission, and an id moves
// it to that submission's next position (spec 4 D5).
func (a *factoryAPI) ReplaceDraftAuthorized(id string, req, resolved FactoryCreate, expectedVersion uint64, submission *string, p factoryPrincipal) (FactoryItem, error) {
	if a.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(p.Action) == "" ||
		(strings.TrimSpace(p.ClientID) == "" && strings.TrimSpace(p.SessionID) == "") {
		return FactoryItem{}, fmt.Errorf("%w: authenticated principal and action required", errFactoryInput)
	}
	if strings.TrimSpace(id) == "" || strings.TrimSpace(req.RequestID) == "" || expectedVersion == 0 {
		return FactoryItem{}, fmt.Errorf("%w: item, requestId and expectedVersion required", errFactoryInput)
	}
	p.RequestID = req.RequestID
	request := p.scoped(req.RequestID)
	req.RequestID = request
	resolved.RequestID = request
	// A replacement that sends pictures stores their bytes by digest; leaving the
	// field out keeps the draft's existing pictures (pictures P1).
	if err := a.factoryStorePictures(&resolved); err != nil {
		return FactoryItem{}, err
	}
	return a.store.ReplaceDraft(id, request, expectedVersion, req, resolved, submission, p, time.Now().UTC())
}

// DiscardAuthorized ends a set of drafts on behalf of an authenticated MCP
// client: one durable write of the whole call, or none of it.
//
// The caller holds the policy lock and has authorized editDraft on every item's
// repository, so the store's own checks — present, version, draft, unapproved,
// no live dependents outside the set — run in the append that commits them.
// The request identity is namespaced by the principal, so two principals naming
// one request id stay two operations and a repeat of one call finishes it.
func (a *factoryAPI) DiscardAuthorized(req FactoryDiscardRequest, p factoryPrincipal) ([]FactoryItem, error) {
	if a.store == nil {
		return nil, ErrFactoryUnavailable
	}
	if strings.TrimSpace(p.Action) == "" ||
		(strings.TrimSpace(p.ClientID) == "" && strings.TrimSpace(p.SessionID) == "") {
		return nil, fmt.Errorf("%w: authenticated principal and action required", errFactoryInput)
	}
	if strings.TrimSpace(req.RequestID) == "" {
		return nil, fmt.Errorf("%w: requestId required", errFactoryInput)
	}
	p.RequestID = req.RequestID
	req.RequestID = p.scoped(req.RequestID)
	items, err := a.store.Discard(req, &p, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	a.noteDiscarded(items)
	return items, nil
}

// noteDiscarded reports each item a multi-item discard stored to the
// controller's item observer, so the backlog entry a discarded draft started
// reopens at the time of the discard rather than at the bridge's next start-up
// pass (spec 1 D6). A controller command notes its own item after its append;
// a discard request writes through the store, so it notes them here.
func (a *factoryAPI) noteDiscarded(items []FactoryItem) {
	if a.controller == nil {
		return
	}
	for _, item := range items {
		a.controller.noteItem(item)
	}
}

// CommandAuthorized applies an approval or an answer on behalf of an
// authenticated MCP client. It is the durable half of an authorized command:
// the caller holds the policy lock, has authorized the capability and has
// preflighted whatever the command needs outside it. Only local validation and
// the journal append happen here.
func (a *factoryAPI) CommandAuthorized(ctx context.Context, id string, cmd FactoryCommand, p factoryPrincipal) (FactoryItem, error) {
	if a.store == nil || a.controller == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(cmd.RequestID) == "" || cmd.ExpectedVersion == 0 {
		return FactoryItem{}, fmt.Errorf("%w: requestId and expectedVersion required", errFactoryInput)
	}
	// An authorized approval or replacement freezes its verification profile
	// descriptor here, outside the journal's lock, exactly as the Studio path
	// does: the command carries only the name, and the host resolves it.
	if !a.priorRequest(cmd.RequestID) && (cmd.Kind == "approve" || (cmd.Kind == "retry" && cmd.Replacement != nil)) {
		item, err := a.store.Get(id)
		if err != nil {
			return FactoryItem{}, err
		}
		conf := item.Draft.Config
		if cmd.Kind == "approve" {
			// The OCR selection the draft froze must still be the profile
			// the host offers, exactly as the Studio approval checks it.
			if err := a.factoryVerifyOCRConfig(ctx, item.Draft.Config); err != nil {
				return FactoryItem{}, err
			}
		}
		if cmd.Kind == "retry" {
			// A replacement resolves an unresolved {mode, profile} selection
			// and verifies a carried descriptor, exactly as the Studio path
			// does before freezing the pre-publish profile.
			replacement := *cmd.Replacement
			replacement.RequestID = cmd.RequestID
			var err error
			replacement.Config, err = a.factoryApproveOCRConfig(ctx, replacement.Config)
			if err != nil {
				return FactoryItem{}, err
			}
			if err := factoryNormalize(&replacement); err != nil {
				return FactoryItem{}, factoryInputError(err)
			}
			cmd.Replacement = &replacement
			conf = replacement.Config
		}
		if err := a.factoryValidatePrePublish(ctx, conf); err != nil {
			return FactoryItem{}, err
		}
		by := p.journalledActor()
		approverConf, moved, err := a.factoryApproverConfig(ctx, conf, by)
		if err != nil {
			return FactoryItem{}, err
		}
		conf = approverConf
		if moved {
			if cmd.Kind == "approve" {
				cmd.ConfigFreeze = &conf
			} else if cmd.Replacement != nil {
				r := *cmd.Replacement
				r.Config = conf
				cmd.Replacement = &r
			}
		}
		if err := a.factoryCheckRoutePeople(ctx, conf, by); err != nil {
			return FactoryItem{}, err
		}
		implementerPool, reviewerPool, err := a.factoryFreezeProviderPools(ctx, conf, by)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.ImplementerPoolFreeze = implementerPool
		cmd.ReviewerPoolFreeze = reviewerPool
		profile, err := a.factoryResolvePrePublish(ctx, conf.ProjectRoot, conf.PrePublishProfile)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.PrePublishFreeze = profile
		criteria := item.Draft.AcceptanceCriteria
		if cmd.Kind == "retry" {
			criteria = cmd.Replacement.AcceptanceCriteria
		}
		frozenCriteria, _, err := a.factoryFreezeAcceptanceCriteria(ctx, conf.ProjectRoot, criteria)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.AcceptanceCriteriaFreeze = frozenCriteria
	}
	return a.controller.CommandAuthorized(ctx, id, cmd, p)
}

// CreateFrozen creates the handoff a conversion froze. It is callable only
// after that conversion has durably reserved its intent, and it never reads
// the project's mutable defaults: the configuration it receives is exactly the
// one that was reviewed, so an empty field cannot inherit a value that changed
// while the intent was in flight. That is why it exists next to Create, which
// resolves defaults on every attempt.
//
// The journal is consulted first, exactly as Create does, so a crash after the
// factory accepted the request replays the item it produced instead of
// creating a second one.
func (a *factoryAPI) CreateFrozen(req, resolved FactoryCreate) (FactoryItem, error) {
	if a.store == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if a.priorRequest(req.RequestID) {
		return a.store.Create(req, time.Now().UTC())
	}
	if err := factoryNormalize(&resolved); err != nil {
		return FactoryItem{}, factoryInputError(err)
	}
	if err := a.preflight(context.Background(), resolved.Config, req.RequestID); err != nil {
		return FactoryItem{}, err
	}
	if err := a.factoryValidateAcceptanceCriteria(context.Background(), resolved.Config.ProjectRoot, resolved.AcceptanceCriteria, false); err != nil {
		return FactoryItem{}, err
	}
	return a.store.CreateResolved(req, resolved, time.Now().UTC())
}
func (a *factoryAPI) Command(ctx context.Context, id string, cmd FactoryCommand) (FactoryItem, error) {
	if a.store == nil || a.controller == nil {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(cmd.RequestID) == "" || cmd.ExpectedVersion == 0 {
		return FactoryItem{}, fmt.Errorf("%w: requestId and expectedVersion required", errFactoryInput)
	}
	// An assessment is evidence about the business outcome, never a gate on
	// it, so it is applied here: the adapter call is transport-side work that
	// has to stay outside every store update. The MCP path
	// (CommandAuthorized) has no case for this kind and answers it with a
	// conflict, which is what makes the assessment Studio-only.
	if cmd.Kind == "assess_completion" {
		return a.assessCompletion(ctx, id, cmd)
	}
	if cmd.Kind == "retry" && cmd.Replacement != nil {
		copy := *cmd.Replacement
		copy.RequestID = cmd.RequestID
		cmd.Replacement = &copy
	}
	// An acceptance answers one open stop with the person's own reason (design
	// C4), so the two fields it cannot be made without are refused here, as a
	// malformed body, before anything is read or journalled. Whether the item
	// is actually stopped on that decision is the controller's question, and it
	// stays a conflict with the item rather than a bad request.
	if cmd.Kind == "accept" {
		if strings.TrimSpace(cmd.DecisionID) == "" || strings.TrimSpace(cmd.Reason) == "" {
			return FactoryItem{}, fmt.Errorf("%w: decisionId and reason required", errFactoryInput)
		}
	}
	if a.priorRequest(cmd.RequestID) {
		raw, err := json.Marshal(cmd)
		if err != nil {
			return FactoryItem{}, err
		}
		item, err := a.store.Update(id, cmd.RequestID, cmd.ExpectedVersion, raw, nil, time.Now().UTC())
		if err != nil {
			return FactoryItem{}, err
		}
		return withAssessmentFreshness(item), nil
	}
	item, err := a.store.Get(id)
	if err != nil {
		return FactoryItem{}, err
	}
	if cmd.Kind == "revision_propose" && cmd.Revision != nil && cmd.Revision.AcceptanceCriteria != nil {
		root := item.ProjectRoot
		if root == "" && len(item.Approvals) > 0 {
			root = item.Approvals[len(item.Approvals)-1].Config.ProjectRoot
		}
		resolved, _, err := a.factoryResolveAcceptanceCriteria(ctx, root, cmd.Revision.AcceptanceCriteria, false)
		if err != nil {
			return FactoryItem{}, err
		}
		digest := factoryAcceptanceCriteriaDigest(resolved)
		if strings.TrimSpace(cmd.Revision.AcceptanceCriteriaDigest) != "" && cmd.Revision.AcceptanceCriteriaDigest != digest {
			return FactoryItem{}, fmt.Errorf("%w: acceptanceCriteriaDigest does not bind the proposed criteria", ErrFactoryConflict)
		}
		cmd.AcceptanceCriteriaFreeze = resolved
	}
	if cmd.Kind == "revision_authorize" && cmd.Revision != nil {
		if n, ok := factoryRevisionProposalByID(item, cmd.Revision.ProposalID); ok {
			proposal := item.Proposals[n]
			if len(proposal.AcceptanceCriteria) > 0 {
				root := item.ProjectRoot
				if root == "" && len(item.Approvals) > 0 {
					root = item.Approvals[len(item.Approvals)-1].Config.ProjectRoot
				}
				resolved, _, err := a.factoryResolveAcceptanceCriteria(ctx, root, factoryResolvedCriteriaInput(proposal.AcceptanceCriteria), true)
				if err != nil {
					return FactoryItem{}, err
				}
				if digest := factoryAcceptanceCriteriaDigest(resolved); digest != proposal.AcceptanceCriteriaDigest {
					return FactoryItem{}, fmt.Errorf("%w: the verification profile changed since the criteria were proposed", ErrFactoryConflict)
				}
			}
		}
	}
	if cmd.Kind == "approve" {
		if !factoryChecksSettled(item.Draft.Config) {
			return FactoryItem{}, factoryChecksRefusal()
		}
		if err := a.factoryUnreportableChecksRefusal(item.Draft.Config); err != nil {
			return FactoryItem{}, err
		}
		by := requestActor(ctx)
		conf, moved, err := a.factoryApproverConfig(ctx, item.Draft.Config, by)
		if err != nil {
			return FactoryItem{}, err
		}
		if moved {
			cmd.ConfigFreeze = &conf
		}
		if err := a.preflight(ctx, conf, cmd.RequestID); err != nil {
			return FactoryItem{}, err
		}
		if err := a.factoryCheckRoutePeople(ctx, conf, by); err != nil {
			return FactoryItem{}, err
		}
		// Every input the draft read from the repository must still be
		// reachable where the draft says it is. The refusal belongs here, while
		// the person can still fix the draft, rather than mid-run in a worker's
		// checkout that may never have held the commit (design D5).
		if err := a.factoryCheckApprovalInputs(ctx, item.Draft); err != nil {
			return FactoryItem{}, err
		}
		// The OCR selection the draft froze must still be the profile the host
		// offers. A changed digest, destination or model between review and
		// approval is a conflict rather than a silent re-resolution.
		if err := a.factoryVerifyOCRConfig(ctx, conf); err != nil {
			return FactoryItem{}, err
		}
		// The settings the approval freezes are resolved here, outside the
		// journal's lock, and ride the append that writes the revision. The
		// version the reviewer displayed is checked against the current one,
		// so an approval whose settings moved after review is a conflict.
		frozen, err := a.factoryFreezeSubagents(ctx, conf.ProjectRoot, conf, cmd.SettingsVersion)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.ImplementerFreeze, cmd.ReviewerFreeze = &frozen.implementer, &frozen.reviewer
		profile, err := a.factoryResolvePrePublish(ctx, conf.ProjectRoot, conf.PrePublishProfile)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.PrePublishFreeze = profile
		// The ordered routes a pool selection resolves to are frozen on the
		// approval, so a later host edit cannot change an approved item's route
		// order or add a provider to it.
		implementerPool, reviewerPool, err := a.factoryFreezeProviderPools(ctx, conf, by)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.ImplementerPoolFreeze = implementerPool
		cmd.ReviewerPoolFreeze = reviewerPool
		frozenCriteria, _, err := a.factoryFreezeAcceptanceCriteria(ctx, conf.ProjectRoot, item.Draft.AcceptanceCriteria)
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.AcceptanceCriteriaFreeze = frozenCriteria
	}
	if cmd.Kind == "retry" {
		if cmd.Replacement != nil {
			replacement := *cmd.Replacement
			replacement.RequestID = cmd.RequestID
			var err error
			replacement.Config, err = a.factoryApproveOCRConfig(ctx, replacement.Config)
			if err != nil {
				return FactoryItem{}, err
			}
			if err := factoryNormalize(&replacement); err != nil {
				return FactoryItem{}, factoryInputError(err)
			}
			cmd.Replacement = &replacement
		}
		// The candidate is the configuration the command would be applied
		// against: the replacement's when the command carries one, the
		// latest approval's otherwise.
		candidate, named, err := factoryRouteCandidate(item, cmd)
		if err != nil {
			return FactoryItem{}, err
		}
		switch {
		case cmd.Replacement != nil:
			// A plan replacement can change the repository, the project root,
			// the target branch, the workspace and the expected CI checks,
			// so it is validated in full — against the combined
			// configuration, in which the named routes are the ones the
			// command supplied.
			if named {
				cmd.Replacement.Config = candidate
			}
			approverConf, _, err := a.factoryApproverConfig(ctx, cmd.Replacement.Config, requestActor(ctx))
			if err != nil {
				return FactoryItem{}, err
			}
			cmd.Replacement.Config = approverConf
			if err := a.preflight(ctx, cmd.Replacement.Config, cmd.RequestID); err != nil {
				return FactoryItem{}, err
			}
			if err := a.factoryCheckRoutePeople(ctx, cmd.Replacement.Config, requestActor(ctx)); err != nil {
				return FactoryItem{}, err
			}
		case named:
			// A route-only retry changes exactly two fields, so it runs the
			// route rules alone: an unrelated condition the operator cannot
			// fix from this surface must not block the one action they need.
			if err := a.factoryValidateRoutes(ctx, candidate); err != nil {
				return FactoryItem{}, err
			}
			sel, err := factoryRouteSelectionOf(cmd)
			if err != nil {
				return FactoryItem{}, err
			}
			if err := a.factoryCheckRoutePeople(ctx, factoryRouteSelectionConfig(sel), requestActor(ctx)); err != nil {
				return FactoryItem{}, err
			}
		}
		if cmd.Replacement != nil {
			// A replacement is a new approved revision, so it freezes the
			// subagent settings in force for the configuration it states.
			frozen, err := a.factoryFreezeSubagents(ctx, cmd.Replacement.Config.ProjectRoot, cmd.Replacement.Config, cmd.SettingsVersion)
			if err != nil {
				return FactoryItem{}, err
			}
			cmd.ImplementerFreeze, cmd.ReviewerFreeze = &frozen.implementer, &frozen.reviewer
			profile, err := a.factoryResolvePrePublish(ctx, cmd.Replacement.Config.ProjectRoot, cmd.Replacement.Config.PrePublishProfile)
			if err != nil {
				return FactoryItem{}, err
			}
			cmd.PrePublishFreeze = profile
			implementerPool, reviewerPool, err := a.factoryFreezeProviderPools(ctx, cmd.Replacement.Config, requestActor(ctx))
			if err != nil {
				return FactoryItem{}, err
			}
			cmd.ImplementerPoolFreeze = implementerPool
			cmd.ReviewerPoolFreeze = reviewerPool
			frozenCriteria, _, err := a.factoryFreezeAcceptanceCriteria(ctx, cmd.Replacement.Config.ProjectRoot, cmd.Replacement.AcceptanceCriteria)
			if err != nil {
				return FactoryItem{}, err
			}
			cmd.AcceptanceCriteriaFreeze = frozenCriteria
		}
	}
	if cmd.Kind == "set_route" {
		// A route change is validated exactly as a route-only retry is: the
		// route rules alone, over the latest approval's configuration with the
		// named routes replaced. An item that takes no change is refused with
		// its own reason before the model configuration is read.
		if err := factorySetRouteRefusal(item); err != nil {
			return FactoryItem{}, err
		}
		candidate, named, err := factoryRouteCandidate(item, cmd)
		if err != nil {
			return FactoryItem{}, err
		}
		if !named {
			return FactoryItem{}, fmt.Errorf("%w: set_route names no route; give implementerRouting, reviewerRouting or followUpReviewerRouting", errFactoryInput)
		}
		if err := a.factoryValidateRoutes(ctx, candidate); err != nil {
			return FactoryItem{}, err
		}
		sel, err := factoryRouteSelectionOf(cmd)
		if err != nil {
			return FactoryItem{}, err
		}
		if err := a.factoryCheckRoutePeople(ctx, factoryRouteSelectionConfig(sel), requestActor(ctx)); err != nil {
			return FactoryItem{}, err
		}
	}
	if cmd.Kind == "change_decision" {
		// A change the plan does not follow yet needs the thread that wrote the
		// draft to bring it up to date. A change back to the decision's own
		// answer needs no thread: it only withdraws a waiting change. An answer
		// the controller refuses as input (empty or too long) is left for it to
		// refuse.
		if c := cmd.DecisionChange; c != nil && item.Draft.Brief != nil {
			if answer := strings.TrimSpace(c.Answer); answer != "" && len(answer) <= factoryBriefTextLimit {
				for _, d := range item.Draft.Brief.Decisions {
					if d.ID == strings.TrimSpace(c.ID) &&
						answer != strings.TrimSpace(d.Answer) &&
						!a.factoryThreadCanUpdate(item) {
						return FactoryItem{}, fmt.Errorf("%w: this draft has no open thread to update its plan. Ask its author for the change", ErrFactoryConflict)
					}
				}
			}
		}
	}
	if cmd.Kind == "set_crew" {
		conf, err := a.factoryResolveCrew(ctx, item, cmd.Crew, requestActor(ctx))
		if err != nil {
			return FactoryItem{}, err
		}
		cmd.CrewFreeze = conf
	}
	if cmd.Kind == "revision_follow_up_confirm" {
		// A follow-up becomes a normal factory draft, so it passes the same
		// preflight every handoff does before the journal records its intent.
		if cmd.Revision == nil || cmd.Revision.FollowUp == nil {
			return FactoryItem{}, fmt.Errorf("%w: revision.followUp required", errFactoryInput)
		}
		revision := *cmd.Revision
		followUp := *revision.FollowUp
		// Resolve a selection that carries only {mode, profile} and verify
		// one that already carries a descriptor, so an unresolved follow-up
		// succeeds while a stale or forged descriptor is refused before the
		// follow-up's config is stored in the journal.
		var ocrErr error
		if ocr := followUp.Config.OCR; ocr != nil && ocr.Digest == "" && ocr.Origin == "" && ocr.Model == "" && ocr.Version == "" {
			followUp.Config, ocrErr = a.factoryResolveOCRConfig(ctx, followUp.Config)
		} else {
			ocrErr = a.factoryVerifyOCRConfig(ctx, followUp.Config)
		}
		if ocrErr != nil {
			return FactoryItem{}, ocrErr
		}
		candidate, err := factoryFollowUpCandidate(followUp)
		if err != nil {
			return FactoryItem{}, err
		}
		// Store the resolved, normalized follow-up so the created draft keeps
		// the OCR descriptor verified above.
		revision.FollowUp = &candidate
		cmd.Revision = &revision
		if err := a.preflight(ctx, candidate.Config, cmd.RequestID); err != nil {
			return FactoryItem{}, err
		}
		if err := a.factoryValidateAcceptanceCriteria(ctx, candidate.Config.ProjectRoot, candidate.AcceptanceCriteria, false); err != nil {
			return FactoryItem{}, err
		}
	}
	applied, err := a.controller.command(ctx, id, cmd, studioPrincipal(ctx))
	if err != nil {
		return FactoryItem{}, err
	}
	return withAssessmentFreshness(applied), nil
}
func (a *factoryAPI) preflight(ctx context.Context, c FactoryConfig, requestID string) error {
	if a.fleet == nil || a.fleet.ws == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	repo, ok := a.fleet.ws.Repo(c.RepoID)
	if !ok {
		return factoryConfigRefusal("config.repoId", "repository is not registered", nil)
	}
	// Each condition names the value the caller has to change, so a refusal
	// never points at a field the request already set. A repository with no
	// URL or no declared forge is the repository's own refusal; a target
	// branch is asked for where the branch is what is missing.
	if repo.URL == "" {
		return factoryConfigRefusal("config.repoId", "repository url required", nil)
	}
	if repo.Forge == "" {
		return factoryConfigRefusal("config.repoId", "repository forge required", nil)
	}
	if repo.Branch == "" && c.TargetBranch == "" {
		return factoryConfigRefusal("config.targetBranch", "target branch required", nil)
	}
	if c.ProjectRoot == "" {
		return factoryConfigRefusal("config.projectRoot", "project root required", nil)
	}
	if c.TargetBranch == "" {
		return factoryConfigRefusal("config.targetBranch", "target branch required", nil)
	}
	found := false
	for _, root := range a.fleet.ws.Projects() {
		if root == c.ProjectRoot {
			found = true
			break
		}
	}
	if !found {
		return factoryConfigRefusal("config.projectRoot", "trusted registered project required", nil)
	}
	// The trust the project's runtime will act on, asked of the engine (plan 6
	// task 1). A trust that cannot be obtained is its own refusal: the
	// operator is told the engine did not answer, not that the project is
	// untrusted.
	trust, err := a.fleet.projectTrustStatus(ctx, c.ProjectRoot)
	if err != nil {
		return fmt.Errorf("%w: the project's trust could not be obtained: %v", ErrFactoryUnavailable, err)
	}
	if trust.HasConfig && !trust.Trusted {
		return factoryConfigRefusal("config.projectRoot", "trusted registered project required", nil)
	}
	if !c.Native && c.Workspace == "" {
		return factoryConfigRefusal("config.workspace", factoryMissingWorkspaceReason, nil)
	}
	if c.Workspace != "" {
		if strings.EqualFold(strings.TrimSpace(c.Workspace), "native") {
			return factoryConfigRefusal("config.workspace", factoryNativeWorkspaceReason, nil)
		}
		ref, err := ParseWSRef(c.Workspace)
		if err != nil {
			return factoryConfigRefusal("config.workspace", "invalid workspace reference", nil)
		}
		resolved, err := a.fleet.ResolveWorkspace(ctx, ref, c.ProjectRoot)
		if err != nil {
			// The resolver's own error names checkout paths and template
			// locations, so the reason says only what failed and the cause is
			// logged against the request that asked.
			slog.Default().Warn("webbridge: factory workspace unavailable",
				"request", requestID, "workspace", c.Workspace, "repo", c.RepoID, "err", err)
			return factoryConfigRefusal("config.workspace", "workspace unavailable", err)
		}
		if _, err = a.fleet.builtImage(resolved); err != nil {
			slog.Default().Warn("webbridge: factory workspace image unavailable",
				"request", requestID, "workspace", c.Workspace, "repo", c.RepoID, "err", err)
			return factoryConfigRefusal("config.workspace", "workspace image unavailable", err)
		}
	}
	if err := a.factoryValidateRoutes(ctx, c); err != nil {
		return err
	}
	if err := a.factoryValidatePrePublish(ctx, c); err != nil {
		return err
	}
	// The forge decides, not its name: a repository is accepted when the forge
	// it resolves to performs what the factory needs, and the refusal names the
	// forge and the operation that is missing, so a person is told which of the
	// two to change. A credential that cannot be resolved is its own refusal,
	// because nothing was asked of the forge at all.
	forge, cred, err := a.fleet.forgeFor(ctx, repo)
	if err != nil {
		return factoryConfigRefusal("config.repoId", factoryForgeUnavailableReason(repo.Forge, err), nil)
	}
	capabilities, err := FactoryCapabilities(ctx, forge, repo, cred)
	if err != nil {
		slog.Default().Warn("webbridge: factory forge capabilities unavailable",
			"request", requestID, "repo", c.RepoID, "forge", repo.Forge, "err", err)
		return factoryConfigRefusal("config.repoId", repo.Forge+" capabilities unavailable", err)
	}
	if op, missing := capabilities.FirstMissing(FactoryRequiredOperations); missing {
		reason := repo.Forge + ": " + string(op) + " unsupported"
		if why, ok := capabilities.Reason(op); ok && why != "" {
			reason += " (" + why + ")"
		}
		return factoryConfigRefusal("config.repoId", reason, nil)
	}
	// The probe's answer is recorded on the repository, so what the instance
	// reported about itself is readable where the repository is (design F7).
	// A declaration that disagrees with the instance keeps working for every
	// operation the probe found, and the notice says which kind to declare
	// (decision 3).
	if notice, probeErr := recordForgeProbe(ctx, a.fleet.ws, forge, repo, cred); probeErr != nil {
		slog.Default().Warn("webbridge: the forge probe could not be recorded",
			"request", requestID, "repo", c.RepoID, "err", probeErr)
	} else if notice != "" {
		slog.Default().Warn("webbridge: the repository's forge declaration disagrees with its instance",
			"request", requestID, "repo", c.RepoID, "declared", repo.Forge, "notice", notice)
	}
	return nil
}

// factoryForgeUnavailableReason says which of the two things a person has to
// change when a repository's forge could not be resolved. A credential that
// cannot be resolved is its own refusal (decision 2), so an entry this bridge
// cannot build a forge from — an unknown forge kind, an API base it cannot use
// — is reported as its own reason rather than sending the reader looking for a
// token.
func factoryForgeUnavailableReason(kind string, err error) string {
	if errors.Is(err, errForgeEntry) {
		return kind + ": forge unusable"
	}
	return kind + " credential unavailable"
}

func (s *Server) factoryRoutes(api FactoryAPI) {
	// The planner's handoff route drafts through the factory service this
	// server serves. NewServer sets the field before calling this, and setting
	// it here keeps a server whose factory routes were installed directly
	// working too; the planner service reads it when a handoff runs.
	s.factory = api
	// The items list is the live work by default. A discarded draft is readable
	// by its id but is in no list, so `?include=discarded` is the one way to
	// ask for it (spec 1 D4). The flag is asked of the concrete service, so a
	// transport that only serves the journal routes still answers the default
	// list.
	s.mux.HandleFunc("GET /api/factory/items", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		includeDiscarded, includeClosed := false, false
		for _, raw := range query["include"] {
			for _, option := range strings.Split(raw, ",") {
				switch option = strings.TrimSpace(option); option {
				case "":
				case "discarded":
					includeDiscarded = true
				case "closed":
					includeClosed = true
				default:
					factoryWriteError(w, fmt.Errorf("%w: include takes discarded or closed", errFactoryInput), "", 0)
					return
				}
			}
		}
		// `view=summary` is the list the Studio's surfaces read: each item
		// reduced to what a list draws, with closed items older than a day left
		// out (a client can ask for all of them a page at a time with
		// `state=closed`). Without it the route answers the
		// whole records, as it always has, so a client that has not moved keeps
		// working. Both answers carry a validator, so an unchanged poll is a
		// 304 with no body.
		view := strings.TrimSpace(query.Get("view"))
		closedOnly := false
		switch view {
		case "":
			if query.Has("state") || query.Has("before") || query.Has("limit") {
				factoryWriteError(w, fmt.Errorf("%w: state, before and limit belong to view=summary", errFactoryInput), "", 0)
				return
			}
		case "summary":
			switch state := strings.TrimSpace(query.Get("state")); state {
			case "":
			case "closed":
				closedOnly = true
				// The closed page is the history the archived hot set leaves
				// out, so it reads the whole journal (spec D2, D4).
				includeClosed = true
			default:
				factoryWriteError(w, fmt.Errorf("%w: state takes closed", errFactoryInput), "", 0)
				return
			}
		default:
			factoryWriteError(w, fmt.Errorf("%w: view takes summary", errFactoryInput), "", 0)
			return
		}
		items := api.List()
		if includeClosed || includeDiscarded {
			if reader, ok := api.(factoryListAllReader); ok {
				items = reader.ListAll()
			}
			if !includeDiscarded {
				// The full read carries discarded items too; the default list
				// still leaves them out.
				kept := make([]FactoryItem, 0, len(items))
				for _, item := range items {
					if item.State != "discarded" {
						kept = append(kept, item)
					}
				}
				items = kept
			}
		}
		// A project that is not listed is not shown: its finished work leaves
		// every form of the list, while an unfinished item another listed one
		// needs stays so the edge still resolves (remove-project R4).
		items = s.filterListedItems(items)
		switch view {
		case "":
			writeJSONConditional(w, r, map[string]any{"items": items})
		case "summary":
			limit, err := factoryListLimit(query.Get("limit"))
			if err != nil {
				factoryWriteError(w, err, "", 0)
				return
			}
			var signals map[string][]FactorySignal
			if reader, ok := api.(factorySignalsReader); ok {
				signals = reader.ItemSignals()
			}
			page, err := factorySummaryList(items, closedOnly, includeClosed, query.Get("before"), limit, signals, time.Now())
			if err != nil {
				factoryWriteError(w, err, "", 0)
				return
			}
			writeJSONConditional(w, r, page)
		}
	})
	// Several drafts end in one request, all or nothing: a feature's whole plan
	// set that went wrong is thrown away together, and a refusal writes nothing
	// and names the item that blocked it (spec 1 D3). It is behind the web
	// listener's existing guards like every other state-changing factory route.
	s.mux.HandleFunc("POST /api/factory/discard", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var body FactoryDiscardRequest
		if !factoryDecode(w, r, &body) {
			return
		}
		items, err := concrete.store.Discard(body, studioPrincipal(r.Context()), time.Now().UTC())
		if err != nil {
			// A refusal about one item names it, beside the version it is at
			// now, so a client can say which one to drop or include instead of
			// searching the reason's prose.
			id := ""
			if named := (*factoryDiscardItemError)(nil); errors.As(err, &named) {
				id = named.itemID
			}
			current := uint64(0)
			if id != "" {
				if stored, getErr := concrete.store.Get(id); getErr == nil {
					current = stored.Version
				}
			}
			factoryWriteError(w, err, id, current)
			return
		}
		// The backlog entry a discarded draft started reopens at the time of the
		// discard, exactly as it does through the single-item command route
		// (spec 1 D6): this path writes through the store, so it reports the
		// items itself.
		concrete.noteDiscarded(items)
		writeJSON(w, http.StatusOK, FactoryDiscardResult{Items: items})
	})
	s.mux.HandleFunc("POST /api/factory/priority", func(w http.ResponseWriter, r *http.Request) {
		setter, ok := api.(factoryPrioritySetter)
		if !ok {
			factoryWriteError(w, fmt.Errorf("%w: factory priority is not available", ErrFactoryUnavailable), "", 0)
			return
		}
		var body FactorySetPriorityRequest
		if !factoryDecode(w, r, &body) {
			return
		}
		items, err := func() ([]FactoryItem, error) {
			if actor, ok := api.(factoryActorPrioritySetter); ok {
				return actor.SetPriorityBatchFor(body, studioPrincipal(r.Context()), time.Now().UTC())
			}
			return setter.SetPriorityBatch(body, time.Now().UTC())
		}()
		if err != nil {
			// A refusal about one item names it, beside the version it is at
			// now, so a client can say which one to read again instead of
			// searching the reason's prose — the same shape a discard answers.
			id := ""
			if named := (*factoryPriorityItemError)(nil); errors.As(err, &named) {
				id = named.itemID
			}
			current := uint64(0)
			if id != "" {
				if stored, getErr := api.Get(id); getErr == nil {
					current = stored.Version
				}
			}
			factoryWriteError(w, err, id, current)
			return
		}
		writeJSON(w, http.StatusOK, FactorySetPriorityResult{Items: items})
	})
	// A draft holds the text its sources gave it when it was written, and a
	// person refreshes it on purpose (factory-authoring 4 D2). This is that
	// refresh for the Studio: the files the draft records are read again at the
	// refs they recorded, and the text is replaced where one moved. It is the
	// same re-read factory_update_draft does for refreshSources, with no other
	// part of the draft to restate.
	//
	// A refresh that finds every file unchanged writes nothing: there is no
	// new text, so there is no record to keep, and the answer says so with an
	// empty refreshed list.
	s.mux.HandleFunc("POST /api/factory/items/{id}/sources/refresh", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		var body FactorySourcesRefreshRequest
		if !factoryDecode(w, r, &body) {
			return
		}
		if strings.TrimSpace(body.RequestID) == "" || body.ExpectedVersion == 0 {
			factoryWriteError(w, fmt.Errorf("%w: requestId and expectedVersion required", errFactoryInput), id, 0)
			return
		}
		item, err := api.Get(id)
		if err != nil {
			factoryWriteError(w, err, id, 0)
			return
		}
		// The state is checked before the repository is touched: refreshing a
		// run or a finished item is refused in the store's own words, and a
		// refusal about state must not cost a fetch.
		if item.State != "draft" {
			factoryWriteError(w, fmt.Errorf("%w: the item is %s, and only a draft can be refreshed", ErrFactoryConflict, item.State), id, item.Version)
			return
		}
		if item.Draft.PlanFrom == nil && item.Draft.SpecFrom == nil {
			factoryWriteError(w, fmt.Errorf("%w: the draft records no source, so there is nothing to refresh", errFactoryInput), id, item.Version)
			return
		}
		// The caller's version is checked before the repository is read: a
		// stale read is refused with the version the item is at now (factory
		// polish R11), whether or not the recorded file moved, so a stale
		// request never costs a fetch and never answers 200 on an unchanged
		// file. A retry of a refresh that already succeeded is the same call
		// again and replays the append it made, so it is not stale.
		if body.ExpectedVersion != item.Version &&
			!concrete.store.RefreshDraftSourcesReplays(id, body.RequestID, body.ExpectedVersion) {
			factoryWriteError(w, &factoryStaleError{current: item.Version, expected: body.ExpectedVersion}, id, item.Version)
			return
		}
		refresher, ok := api.(factorySourceRefresher)
		if !ok {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		fresh, refreshed, err := refresher.RefreshSources(r.Context(), item.Draft)
		if err != nil {
			factoryWriteError(w, err, id, 0)
			return
		}
		if len(refreshed) == 0 {
			writeJSON(w, http.StatusOK, FactorySourcesRefreshResult{Item: item, Refreshed: []FactorySourceRefresh{}})
			return
		}
		saved, err := concrete.store.RefreshDraftSources(id, body.RequestID, body.ExpectedVersion, fresh, studioPrincipal(r.Context()), time.Now().UTC())
		if err != nil {
			factoryWriteError(w, err, id, item.Version)
			return
		}
		writeJSON(w, http.StatusOK, FactorySourcesRefreshResult{Item: saved, Refreshed: refreshed})
	})
	s.mux.HandleFunc("POST /api/factory/items", func(w http.ResponseWriter, r *http.Request) {
		var body FactoryCreate
		// This is the one HTTP route that creates a draft, and a draft may
		// carry pictures beside its text (pictures P1).
		if !factoryDecodeLimit(w, r, &body, factoryCreateBodyLimit) {
			return
		}
		// A dry run answers what this call would store and writes nothing
		// (factory-authoring 2 D3). It is the same route, so a client checks
		// the exact call it is about to make.
		if factoryDryRunAsked(r) {
			factoryWriteDryRun(w, api, body, body.RequestID, nil, nil)
			return
		}
		replay := false
		if concrete, ok := api.(*factoryAPI); ok {
			replay = concrete.priorRequest(body.RequestID)
		}
		// The draft this creates is journalled under the actor the request was
		// attributed to (who-did-what D3), where the factory service can name
		// one. A service that cannot is asked the question it always answered.
		var item FactoryItem
		var err error
		if creator, ok := api.(factoryActorCreator); ok {
			if actor, ok := ActorFrom(r.Context()); ok {
				item, err = creator.CreateFrom(actor, body)
			} else {
				item, err = api.Create(body)
			}
		} else {
			item, err = api.Create(body)
		}
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		status := http.StatusCreated
		if replay {
			status = http.StatusOK
		}
		// The digest of what was stored rides beside the item, so a client
		// checks the text it meant to send without reading it back (spec 2 D4).
		// The item's own JSON is unchanged (decision 5).
		writeJSON(w, status, map[string]any{"item": item, "digests": factoryDigestOf(item.Draft.Plan, item.Draft.Spec)})
	})
	s.mux.HandleFunc("GET /api/factory/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			factoryWriteError(w, err, id, 0)
			return
		}
		answer := map[string]any{"item": item}
		// effectiveRouting rides beside the item rather than inside it, because
		// the item is the journal record and this is computed on read: a route
		// an older item wrote in the preset era's shape comes back in the shape
		// the tools take, and the stored bytes are untouched (spec 3 D3).
		if reader, ok := api.(factoryEffectiveRoutingReader); ok {
			if routing := reader.EffectiveRouting(item); routing != nil {
				answer["effectiveRouting"] = routing
			}
		}
		writeJSON(w, 200, answer)
	})
	// The pictures an item shows (pictures P5): the approved pictures — or the
	// draft's before it is approved — and the before and after screens the last
	// round left on the work item. It is derived on read from the journal and the
	// round record beside the pictures, never journalled itself.
	s.mux.HandleFunc("GET /api/factory/items/{id}/pictures", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				// The one refusal a client reads as its own stale list, so it
				// says what it is in the words the route promises.
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		answer := FactoryPictures{Approved: factoryItemPictures(item), Shots: []FactoryShot{}}
		if answer.Approved == nil {
			answer.Approved = []FactoryPicture{}
		}
		if round, shots, err := factoryReadShots(&concrete.store.pictures, item.ID); err != nil {
			slog.Default().Warn("webbridge: reading an item's round pictures", "item", item.ID, "err", err)
		} else if len(shots) > 0 {
			answer.Shots, answer.Round = shots, round
		}
		writeJSON(w, 200, answer)
	})
	// What quick decisions said about the item's latest review (spec O5). Like
	// the pictures, it is derived on read from the record beside the store and
	// never journalled itself.
	s.mux.HandleFunc("GET /api/factory/items/{id}/second-look", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		mode := ""
		if concrete.fleet != nil && concrete.fleet.ws != nil {
			if qc := concrete.fleet.ws.ProjectSettingsFor(item.ProjectRoot).QuickChecks; qc != nil {
				mode = strings.TrimSpace(qc.Nits)
			}
		}
		writeJSON(w, 200, factorySecondLookAnswer(concrete.store.dir, item, mode))
	})
	// One picture's bytes, served only for a digest this item names (its draft,
	// any approval, or its round record), with the sniffed type and private
	// caching: a picture is content-addressed and never changes.
	s.mux.HandleFunc("GET /api/factory/items/{id}/pictures/{sha}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		sha := r.PathValue("sha")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		if !factoryItemNamesPicture(&concrete.store.pictures, item, sha) {
			factoryWriteError(w, fmt.Errorf("%w: the item names no picture %s", ErrFactoryNotFound, sha), id, 0)
			return
		}
		rc, typ, err := concrete.store.pictures.open(sha)
		if err != nil {
			factoryWriteError(w, fmt.Errorf("%w: the picture is unavailable", ErrFactoryNotFound), id, 0)
			return
		}
		defer rc.Close()
		w.Header().Set("Content-Type", typ)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, rc)
	})
	// The item's timeline (floor attention spec D7): the spans of time its own
	// journal accounts for, and their totals, derived on request. It is served
	// beside the journal record rather than in it, like the status, so a Studio
	// poll reads local state and reaches neither the forge nor git.
	//
	// The window is the caller's `since` and the controller's now; a journal
	// older than three days is not served whole, because a span that long is a
	// chart nobody asked for and a poll that carries it costs the wire for
	// nothing a person reads.
	s.mux.HandleFunc("GET /api/factory/items/{id}/timeline", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				// The one refusal a client reads as its own stale list, so it
				// says what it is in the words the route promises.
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		until := concrete.statusNow()
		since, err := factoryTimelineSince(r.URL.Query().Get("since"), until)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "since must be an RFC 3339 time"})
			return
		}
		writeJSON(w, 200, factoryTimeline(item, since, until))
	})
	// One item's usage: cost, token, request and duration totals by phase and
	// outcome, plus the journal's CI wait, pre-push time and repair causes. It
	// reads the local usage ledger and the item's journal only — no forge, no
	// git, no provider call — and keeps account subscription quota separate
	// (/api/models/usage).
	s.mux.HandleFunc("GET /api/factory/items/{id}/usage", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.fleet == nil || concrete.fleet.usage == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "factory usage is not available"})
			return
		}
		q := r.URL.Query()
		since, until, err := factoryUsageWindow(q.Get("since"), q.Get("until"), concrete.statusNow())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		out, err := concrete.ItemUsage(item, since, until)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	// The code half of the plan check (background lanes 5.1): the files and
	// symbols an item's plan names that its target branch does not have. It
	// writes nothing, so a moved target branch is seen on the next read.
	s.mux.HandleFunc("GET /api/factory/items/{id}/plan-check", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "the plan check is not available"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		out, err := concrete.PlanCheck(ctx, item)
		if err != nil {
			factoryWriteError(w, err, id, 0)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	// The bounded project/window usage projection across items, paginated. Every
	// stopped and exhausted item is included, late rows are deduplicated by
	// durable identity, and a window wider than the cap is clamped.
	s.mux.HandleFunc("GET /api/factory/usage", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.fleet == nil || concrete.fleet.usage == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "factory usage is not available"})
			return
		}
		q := r.URL.Query()
		limit, err := factoryUsageLimit(q.Get("limit"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		since, until, err := factoryUsageWindow(q.Get("since"), q.Get("until"), concrete.statusNow())
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		items := api.List()
		if reader, ok := api.(factoryListAllReader); ok {
			items = reader.ListAll()
		}
		rep, err := concrete.UsageReport(items, q.Get("project"), since, until, q.Get("before"), limit)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	})
	// One item's derived status (fast statuses spec D1): the same answer the
	// full statuses read carries for that item, computed by the same function,
	// so the two can never disagree. It is served beside the item's other reads
	// so a client that holds one item reads one item rather than every status
	// in the journal.
	s.mux.HandleFunc("GET /api/factory/items/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		reader, ok := api.(factoryStatusReader)
		if !ok {
			// A transport that does not derive statuses says so, rather than
			// answering a zero status a client would draw as settled. The full
			// route answers an empty map; one item has no empty form.
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "factory status is not available"})
			return
		}
		st, err := reader.Status(r.Context(), id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				// The one refusal a client reads as its own stale list, so it
				// says what it is in the words the item routes promise.
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		writeJSON(w, 200, st)
	})
	// The derived status is served beside the journal record rather than in it
	// (legibility spec D1): why each item stopped, what it continues into, and
	// what its worker and retained checkout hold. It is computed on request from
	// local state only, so a Studio poll never reaches the forge, and a service
	// that does not derive it answers an empty map — which a client reads as
	// "this bridge does not say", never as "nothing is stopped".
	s.mux.HandleFunc("GET /api/factory/statuses", func(w http.ResponseWriter, r *http.Request) {
		reader, ok := api.(factoryStatusReader)
		if !ok {
			writeJSON(w, 200, FactoryStatuses{Statuses: map[string]FactoryItemStatus{}})
			return
		}
		writeJSON(w, 200, reader.Statuses(r.Context()))
	})
	// How the factory's own machinery is doing (legibility spec D8): the
	// scheduler, the forge's pause, the items that cannot be read, and the
	// daemon's own pending restart. It is read from memory, so a Studio poll
	// reaches neither the forge nor git, and a service that does not derive it
	// answers 404 — which a client reads as "this bridge does not say", never
	// as a healthy factory.
	s.mux.HandleFunc("GET /api/factory/health", func(w http.ResponseWriter, r *http.Request) {
		reader, ok := api.(factoryHealthReader)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "factory health is not available"})
			return
		}
		writeJSON(w, 200, reader.Health())
	})
	// Per reviewer model review statistics over a window (factory floor
	// signals R3): the same pure function the factory_review_stats tool
	// serves, read-only from the journal. It answers {"stats": [...]}.
	s.mux.HandleFunc("GET /api/factory/review-stats", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		days, err := factoryReviewStatsDays(q.Get("days"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		items := api.List()
		if reader, ok := api.(factoryListAllReader); ok {
			items = reader.ListAll()
		}
		project := strings.TrimSpace(q.Get("projectId"))
		if project != "" {
			clean := filepath.Clean(project)
			kept := make([]FactoryItem, 0, len(items))
			for _, item := range items {
				if item.ID == project || (item.ProjectRoot != "" && filepath.Clean(item.ProjectRoot) == clean) {
					kept = append(kept, item)
				}
			}
			items = kept
		}
		now := time.Now().UTC()
		if concrete, ok := api.(*factoryAPI); ok && concrete.controller != nil {
			now = concrete.controller.now()
		}
		stats := factoryReviewStatsOf(items, now.Add(-time.Duration(days)*24*time.Hour))
		writeJSON(w, http.StatusOK, map[string]any{"stats": stats})
	})
	s.mux.HandleFunc("POST /api/factory/items/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		var cmd FactoryCommand
		if !factoryDecode(w, r, &cmd) {
			return
		}
		// The command's kind and the caller's request id are the two facts the
		// edge cannot see: they are in the body this handler just decoded, and
		// neither the body nor anything else in it is kept (who-did-what D4).
		noteRequestDetail(r, cmd.Kind, cmd.RequestID)
		item, err := api.Command(r.Context(), id, cmd)
		if err != nil {
			current := uint64(0)
			if errors.Is(err, ErrFactoryConflict) {
				if now, getErr := api.Get(id); getErr == nil {
					current = now.Version
				}
			}
			factoryWriteError(w, err, id, current)
			return
		}
		writeJSON(w, 200, map[string]any{"item": item})
	})
	// What pressing Merge stack on an item covers, in merge order, and what
	// blocks it. It is derived from the journal and reads no forge.
	s.mux.HandleFunc("GET /api/factory/items/{id}/merge-stack", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.controller == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		preview, err := concrete.controller.factoryStackPreview(id)
		if err != nil {
			factoryWriteError(w, err, id, 0)
			return
		}
		writeJSON(w, 200, preview)
	})
	// One approval to merge a stack of items in order. It is a person's press:
	// no agent's credential is admitted.
	s.mux.HandleFunc("POST /api/factory/merge-stack", func(w http.ResponseWriter, r *http.Request) {
		if s.threadReadyRefusesAgent(w, r) {
			return
		}
		var req FactoryStackMergeRequest
		if !factoryDecode(w, r, &req) {
			return
		}
		noteRequestDetail(r, "merge_stack", req.RequestID)
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.controller == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		answer, err := concrete.controller.AuthorizeStackMerge(req, studioPrincipal(r.Context()))
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		writeJSON(w, 200, answer)
	})
	// Ends a stack merge for every item whose merge has not been sent.
	s.mux.HandleFunc("POST /api/factory/merge-stack/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		if s.threadReadyRefusesAgent(w, r) {
			return
		}
		id := r.PathValue("id")
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.controller == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), id, 0)
			return
		}
		answer, err := concrete.controller.StopStackMerge(id, studioPrincipal(r.Context()))
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		writeJSON(w, 200, answer)
	})
	// The version a review displays and an approval echoes back is composed
	// from the project's settings and the control session's reported defaults.
	// It is served from the same method an approval checks against, so a client
	// can never build a version the bridge would compare differently.
	s.mux.HandleFunc("GET /api/factory/settings-version", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		root := strings.TrimSpace(r.URL.Query().Get("projectRoot"))
		if root == "" || !filepath.IsAbs(root) {
			factoryWriteError(w, fmt.Errorf("%w: projectRoot must be an absolute path", errFactoryInput), "", 0)
			return
		}
		if !s.factoryRequireRegisteredProject(w, root) {
			return
		}
		version, err := concrete.factorySettingsVersion(r.Context(), root)
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		writeJSON(w, 200, map[string]any{"settingsVersion": version})
	})
	// What a draft inherits in one project, answered by the same function the
	// factory_defaults tool calls, so the Studio and an MCP client cannot be
	// told different things. The root is validated as the settings-version
	// route validates it.
	//
	// The Studio holds no client grant, so no grant narrows the repositories
	// listed: every registered one is offered, with the project's intake
	// repository marked as where a draft's work lands by default.
	s.mux.HandleFunc("GET /api/factory/defaults", func(w http.ResponseWriter, r *http.Request) {
		reader, ok := api.(factoryDefaultsReader)
		if !ok {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		root := strings.TrimSpace(r.URL.Query().Get("projectRoot"))
		if root == "" || !filepath.IsAbs(root) {
			factoryWriteError(w, fmt.Errorf("%w: projectRoot must be an absolute path", errFactoryInput), "", 0)
			return
		}
		if !s.factoryRequireRegisteredProject(w, root) {
			return
		}
		view, err := reader.Defaults(r.Context(), root, nil)
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		writeJSON(w, 200, view)
	})
	// The host's factory settings are the store's, kept beside its journal
	// rather than in it: they are the host's, not an item's history. A stored
	// lane count above the host's agent-slot limit is honoured as the limit
	// and reported as such.
	s.mux.HandleFunc("GET /api/factory/host-settings", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		settings, etag, err := concrete.store.HostSettings()
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		var controller *FactoryController
		if concrete.controller != nil {
			controller = concrete.controller
		}
		w.Header().Set("ETag", `"`+etag+`"`)
		writeJSON(w, 200, controller.factoryHostSettingsState(settings, etag))
	})
	// Each host's last capacity report the home holds, in the order placement
	// reads the hosts (multi-host factory design H5): what the Floor's group
	// says each host can run, read from the host's own answer rather than
	// measured again here (multi-host factory design H9).
	s.mux.HandleFunc("GET /api/factory/hosts/capacity", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var controller *FactoryController
		if concrete.controller != nil {
			controller = concrete.controller
		}
		hosts := []FactoryHostCapacity{}
		if controller != nil {
			hosts = controller.HostCapacities()
		}
		writeJSON(w, 200, map[string]any{"hosts": hosts})
	})
	// The queue is the journal read through the scheduler: the lanes the host
	// runs, the lanes an item holds now, and one entry per owned item saying
	// whether it holds a lane and why it waits (spec §7.1). It is derived on
	// every read, so it never reports a lane the scheduler would not count.
	s.mux.HandleFunc("GET /api/factory/queue", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var controller *FactoryController
		if concrete.controller != nil {
			controller = concrete.controller
		}
		writeJSON(w, 200, controller.Queue())
	})
	s.mux.HandleFunc("PUT /api/factory/host-settings", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var body FactoryHostSettings
		if !factoryDecode(w, r, &body) {
			return
		}
		ifMatch := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), `"`)
		// The write returns the settings it replaced, read under the same lock
		// that wrote them, so the record names the fields this write changed
		// (D8) and not one another writer could race.
		prev, settings, etag, err := concrete.store.putHostSettings(body, ifMatch)
		if err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				// A stale If-Match is the caller's read having moved on. It
				// carries the tag that is stored now, so a client can retry
				// against it rather than discovering the change with a GET.
				w.Header().Set("ETag", `"`+etag+`"`)
				writeJSON(w, http.StatusPreconditionFailed,
					map[string]string{"error": "host settings changed since the If-Match ETag", "code": "conflict"})
				return
			}
			factoryWriteError(w, err, "", 0)
			return
		}
		noteRequestChanges(r, settingsChanges("PUT /api/factory/host-settings", prev, settings))
		if factoryRelevantHostChange(prev, settings) {
			concrete.scheduleFollow()
		}
		var controller *FactoryController
		if concrete.controller != nil {
			controller = concrete.controller
		}
		w.Header().Set("ETag", `"`+etag+`"`)
		writeJSON(w, 200, controller.factoryHostSettingsState(settings, etag))
	})
	// A bulk route change re-points the named model routes on every item in
	// flight, one durable write per item and one result per item (spec D3). It
	// is not a transaction: an item that cannot be written is refused on its
	// own and the rest still change. An invalid route changes nothing, because
	// validation runs before the first write.
	s.mux.HandleFunc("POST /api/factory/routes", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var body contract.FactoryRouteChangeRequest
		if !factoryDecode(w, r, &body) {
			return
		}
		result, err := concrete.changeFactoryRoutes(r.Context(), body)
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		writeJSON(w, 200, result)
	})
	// A pause is a person's decision about the whole host, held beside the
	// journal: no new step is prepared into dispatch while it is set, and work
	// already in flight settles normally. It is not a settings edit, so it takes
	// no If-Match — two people reaching for the same switch both mean it, and
	// the last write is the one in force.
	s.mux.HandleFunc("POST /api/factory/pause", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var body factoryPauseBody
		if !factoryDecode(w, r, &body) {
			return
		}
		state, err := concrete.setFactoryPause(true, body.By, body.Reason)
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		w.Header().Set("ETag", `"`+state.ETag+`"`)
		writeJSON(w, 200, state)
	})
	s.mux.HandleFunc("POST /api/factory/resume", func(w http.ResponseWriter, r *http.Request) {
		concrete, ok := api.(*factoryAPI)
		if !ok || concrete.store == nil {
			factoryWriteError(w, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable), "", 0)
			return
		}
		var body factoryPauseBody
		if !factoryDecode(w, r, &body) {
			return
		}
		state, err := concrete.setFactoryPause(false, "", body.Reason)
		if err != nil {
			factoryWriteError(w, err, "", 0)
			return
		}
		w.Header().Set("ETag", `"`+state.ETag+`"`)
		writeJSON(w, 200, state)
	})
}

// factoryPauseBody is what the pause and resume routes take. A pause records
// who set it; a resume needs no name, because it clears the record rather than
// making one.
type factoryPauseBody struct {
	By     string `json:"by,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// auditHostAction records one host-scoped factory decision in the fleet's audit
// log. A failure is logged rather than returned: the decision is already
// durable, and a client is not told its pause failed because a log line did.
func (a *factoryAPI) auditHostAction(event, reason, by string) {
	if a.fleet == nil {
		return
	}
	a.fleet.auditf(AuditEvent{
		Event:  event,
		Origin: "operator",
		Reason: strings.TrimSpace(reason),
		Detail: strings.TrimSpace(by),
	})
}

// factoryRequireRegisteredProject refuses a project root the fleet does not know,
// the same way the sibling project-scoped routes scope their reads
// (factory-polish R13). It is called only after the root is known to be an
// absolute path.
func (s *Server) factoryRequireRegisteredProject(w http.ResponseWriter, root string) bool {
	if s.fleet == nil || s.fleet.ws == nil {
		return true
	}
	if err := s.fleet.registeredProject(root); err != nil {
		factoryWriteError(w, fmt.Errorf("%w: project is not registered", ErrFactoryNotFound), "", 0)
		return false
	}
	return true
}

func factoryDecode(w http.ResponseWriter, r *http.Request, dst any) bool {
	return factoryDecodeLimit(w, r, dst, factoryRequestLimit)
}

// factoryDecodeLimit decodes a factory request body under limit. The routes
// that create or update a draft pass factoryCreateBodyLimit, so the pictures a
// draft may carry beside its text fit; every other route keeps the request limit.
func factoryDecodeLimit(w http.ResponseWriter, r *http.Request, dst any, limit int) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if len(raw) > limit {
		factoryWriteError(w, fmt.Errorf("%w: body exceeds %d MiB", errFactoryTooLarge, limit>>20), "", 0)
		return false
	}
	if err != nil {
		// A read failure is not the body being over the limit: the old
		// decoder reported both as "body exceeds 2 MiB" (factory-polish R12).
		factoryWriteError(w, fmt.Errorf("%w: the request body could not be read", errFactoryInput), "", 0)
		return false
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		factoryWriteError(w, fmt.Errorf("%w: malformed JSON", errFactoryInput), "", 0)
		return false
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		factoryWriteError(w, fmt.Errorf("%w: trailing JSON", errFactoryInput), "", 0)
		return false
	}
	return true
}
func factoryWriteError(w http.ResponseWriter, err error, id string, expected uint64) {
	status, code := 400, "invalid_input"
	switch {
	case errors.Is(err, ErrFactoryNotFound):
		status, code = 404, "not_found"
	case errors.Is(err, ErrFactoryConflict):
		status, code = 409, "conflict"
	case errors.Is(err, errFactoryTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "too_large"
	case errors.Is(err, errFactoryConfig), errors.Is(err, ErrFactoryForgeUnsupported):
		status, code = 422, "unsupported"
	case errors.Is(err, ErrFactoryUnavailable), errors.Is(err, ErrFactoryLocked), errors.Is(err, ErrFactoryCorrupt):
		status, code = 503, "unavailable"
	}
	body := map[string]any{"error": err.Error(), "code": code}
	if id != "" {
		body["itemId"] = id
	}
	// A refusal says why, and about which field. The reason is the bridge's own
	// sentence and the error member is the refusal's text, so a cause that
	// carries a path, a remote's output or a credential name never reaches the
	// body — the 400 and 422 answers used to pass err.Error() through, which
	// for a normalisation error was the inner error's words.
	if refusal, ok := factoryRefusalOf(err); ok {
		body["error"] = refusal.Error()
		if status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
			body["reason"] = refusal.Reason
			if refusal.Field != "" {
				body["field"] = refusal.Field
			}
		}
	}
	if status == 409 {
		// Every refusal says why, beside the version the item is at now: a
		// client that sent a stale version reads the item again and says what
		// changed, and a client whose version was current has only this reason
		// to give the person.
		body["reason"] = factoryConflictReason(err)
		// A stale version is the one refusal that is the client's own read
		// having moved on, and its reason is the version numbers: a client that
		// can say what changed says that instead.
		if stale := (*factoryStaleError)(nil); errors.As(err, &stale) {
			body["stale"] = true
		}
		if expected != 0 {
			body["currentVersion"] = expected
		}
	}
	writeJSON(w, status, body)
}

// factoryConflictReasonFallback is what a refusal says when the code that
// raised it named no reason. Every command refusal names one; this is the net
// under a new one that forgets.
const factoryConflictReasonFallback = "the item no longer allows this command"

// factoryConflictReason is the words a conflict carries after the sentinel's
// own text: "factory conflict: the item is recovering" is "the item is
// recovering".
func factoryConflictReason(err error) string {
	msg := err.Error()
	if _, after, ok := strings.Cut(msg, ErrFactoryConflict.Error()+": "); ok && strings.TrimSpace(after) != "" {
		return strings.TrimSpace(after)
	}
	if strings.TrimSpace(msg) == "" || msg == ErrFactoryConflict.Error() {
		return factoryConflictReasonFallback
	}
	return msg
}
