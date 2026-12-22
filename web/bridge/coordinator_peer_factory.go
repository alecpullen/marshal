package bridge

// coordinator_peer_factory.go is the worker host's half of the factory family
// of the peer interface (multi-host factory design H4): the routes a home calls
// to run the factory's host operations on this daemon, and the durable receipts
// that make every operation run once.
//
// The family sits under CoordinatorPeerFactoryPrefix, inside the assignment
// interface's own prefix, so it is served on the daemon's socket alone: the
// browser forwarding surface refuses it and no containerized viewer may call it.
//
// Every request is authenticated by the grant its origin presents, and the grant
// must carry the FactoryWorker authority, which is independent of the three
// assignment authorities. One route is registered per factoryHost operation;
// each operation is named here, and one that is not named has no route at all.
// An operation with a side effect is keyed by (origin, item, effect) and
// fingerprinted: its receipt is written before the side effect, so a repeated
// or reconciled request reads the receipt rather than running it a second time,
// and a changed payload under one key is a conflict. Observe is read-only and
// keyless, and so are the reads and the idempotent controls beside it. Two
// keyless controls — reattach and settle-lost — change this host, so they take
// no receipt but are serialized by their item.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// coordinatorPeerFactoryBodyLimit bounds one factory request this host
	// will read. Its item carries the home's approved plan and specification
	// (up to 1 MiB together) plus the approved selection, so the bound is
	// larger than the 1 MiB answer bound of the assignment interface.
	coordinatorPeerFactoryBodyLimit = 8 << 20
	// coordinatorPeerFactoryResponseLimit bounds one answer this home reads.
	coordinatorPeerFactoryResponseLimit = 8 << 20
)

// coordinatorPeerFactoryKeyless are the operations that write no receipt:
// Observe is read-only and keyless (design H4, decision 2), and so are the
// other reads — checkout-state, worker-live, mirror-tips, live-worker-runtimes
// and continuation-evidence — and the controls that are idempotent under
// their own identity: stop, cancel and cancel-children.
var coordinatorPeerFactoryKeyless = map[string]bool{
	"observe":               true,
	"capacity":              true,
	"observe-workers":       true,
	"observe-children":      true,
	"continuation-evidence": true,
	"checkout-state":        true,
	"worker-live":           true,
	"mirror-tips":           true,
	"live-worker-runtimes":  true,
	"pending-question":      true,
	"stop":                  true,
	"cancel":                true,
	"cancel-children":       true,
}

// coordinatorPeerFactorySerialized are the keyless controls that change this
// host: reattach and settle-lost. They write no receipt either, so they are
// serialized by their item rather than by a key (coordinatorPeerFactoryControlKey),
// and each ignores a state that already satisfies it — reattach a worker whose
// runtime is live or that is parked, and settle-lost a worker that is already
// parked. They are keyless, so they are also listed here rather than only in
// coordinatorPeerFactoryKeyless.
var coordinatorPeerFactorySerialized = map[string]bool{
	"reattach":    true,
	"settle-lost": true,
}

// coordinatorPeerFactoryControlKey is the lock one serialized control holds:
// the origin, the item and the operation, so a repeated request waits for
// the first rather than racing it.
func coordinatorPeerFactoryControlKey(origin, itemID, op string) string {
	return strings.Join([]string{"control", origin, itemID, op}, "\x00")
}

// coordinatorPeerFactoryService is the bridge's factory family: its durable
// receipts, the per-key locks that serialize resolution, and the routes.
type coordinatorPeerFactoryService struct {
	store   *coordinatorPeerFactoryStore
	openErr error
	now     func() time.Time
	// fleet is the host's own: the operations run on this daemon's fleet,
	// under its trust, sandbox, workspaces and slot limit.
	fleet *Fleet
	locks sync.Mutex
	// byKey holds one lock per receipt key, so a repeated request racing its
	// original resolves once and the second reads the first's receipt.
	byKey map[string]*sync.Mutex
}

// lock serializes one receipt key's resolution and returns the release.
func (f *coordinatorPeerFactoryService) lock(key string) func() {
	f.locks.Lock()
	lock, ok := f.byKey[key]
	if !ok {
		lock = &sync.Mutex{}
		f.byKey[key] = lock
	}
	f.locks.Unlock()
	lock.Lock()
	return lock.Unlock
}

// coordinatorPeerFactoryAvailable reports the factory service and its store, or
// why this daemon cannot answer the family.
func (s *Server) coordinatorPeerFactoryAvailable() (*coordinatorPeerFactoryService, error) {
	if s == nil || s.coordinatorPeers == nil || s.coordinatorPeers.factory == nil {
		return nil, ErrCoordinatorUnavailable
	}
	f := s.coordinatorPeers.factory
	if f.openErr != nil || f.store == nil || f.fleet == nil {
		return nil, ErrCoordinatorUnavailable
	}
	return f, nil
}

// coordinatorPeerFactoryRoute serves one factoryHost operation's route. The
// route names the operation; a body that names another is refused rather than
// taken as the route's.
func (s *Server) coordinatorPeerFactoryRoute(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.coordinatorPeerFactoryAvailable(); err != nil {
			writeCoordinatorPeerError(w, err)
			return
		}
		var req contract.CoordinatorPeerFactoryRequest
		if !coordinatorPeerFactoryDecode(w, r, &req) {
			return
		}
		receipt, err := s.coordinatorPeerFactoryCall(r.Context(), op, req, coordinatorPeerToken(r))
		if err != nil {
			writeCoordinatorPeerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, receipt)
	}
}

// coordinatorPeerFactoryDecode reads one factory request, bounded by the
// family's own body limit rather than the bridge's.
func coordinatorPeerFactoryDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, coordinatorPeerFactoryBodyLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "body must contain a single JSON value"})
		return false
	}
	return true
}

// coordinatorPeerFactoryCall owns one factory operation: it authenticates the
// request, writes the receipt before any side effect, runs the operation on this
// host's own fleet, and answers the receipt as it now stands.
func (s *Server) coordinatorPeerFactoryCall(ctx context.Context, op string, req contract.CoordinatorPeerFactoryRequest, token string) (contract.CoordinatorPeerFactoryReceipt, error) {
	svc, err := s.coordinatorPeerFactoryAvailable()
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	// Identity first: this daemon answers for itself and for nothing else.
	if host := s.instanceIdentity(); host == "" || strings.TrimSpace(req.Host) != host {
		return contract.CoordinatorPeerFactoryReceipt{}, errCoordinatorPeerWrongHost
	}
	if opName := strings.TrimSpace(req.Operation); opName != "" && opName != op {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: the request names another operation", ErrCoordinatorInput)
	}
	req.Operation = op
	req.Origin = strings.TrimSpace(req.Origin)
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.ItemID = strings.TrimSpace(req.ItemID)
	req.EffectID = strings.TrimSpace(req.EffectID)
	grant, err := s.coordinatorPeers.store.AuthorizeFactory(s.instanceIdentity(), token, req.Origin, req.ProjectID)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	now := svc.now().UTC()
	fresh := contract.CoordinatorPeerFactoryReceipt{
		Origin: req.Origin, Host: s.instanceIdentity(), ProjectID: req.ProjectID,
		ItemID: req.ItemID, EffectID: req.EffectID, Operation: op,
		State: contract.CoordinatorPeerFactoryDispatched, CreatedAt: now, UpdatedAt: now,
	}
	if coordinatorPeerFactorySerialized[op] {
		// A control that changes this host is keyless — no receipt is written
		// — so it is serialized by its item instead: two of them at once
		// never both run, and the second reads the state the first satisfied
		// and ignores it.
		release := svc.lock(coordinatorPeerFactoryControlKey(req.Origin, req.ItemID, op))
		defer release()
	}
	if coordinatorPeerFactoryKeyless[op] || coordinatorPeerFactorySerialized[op] {
		// Read-only or idempotent control: nothing is keyed and no receipt is
		// written, so the operation never has a side effect to record.
		result, err := s.coordinatorPeerFactoryRun(ctx, op, grant, req)
		if err != nil {
			return contract.CoordinatorPeerFactoryReceipt{}, err
		}
		fresh.State, fresh.Result, fresh.UpdatedAt = contract.CoordinatorPeerFactoryDone, result, svc.now().UTC()
		return fresh, nil
	}
	key, err := coordinatorPeerFactoryKey(req.Origin, req.ItemID, req.EffectID, op)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	fingerprint := coordinatorPeerFactoryFingerprint(req)
	release := svc.lock(key)
	defer release()
	rec, created, err := svc.store.BeginReceipt(coordinatorPeerFactoryReceiptRecord{Receipt: fresh}, fingerprint)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	if !created && rec.Receipt.State != contract.CoordinatorPeerFactoryDispatched {
		// The same key with the same payload is the same operation: the receipt
		// the first request wrote is the answer, so nothing runs twice.
		return rec.Receipt, nil
	}
	// A fresh receipt, or one an earlier attempt wrote and never settled: the
	// operations are idempotent under the key, so resuming completes the one
	// operation rather than starting a second worker.
	result, runErr := s.coordinatorPeerFactoryRun(ctx, op, grant, req)
	if runErr != nil {
		// The detail stays with this host's operator: the origin reads only
		// the code and, for a restack, the classification its decision
		// needs — the branch's base and merge-tree paths, or git's masked
		// stderr tail. Repository URLs never leave here.
		slog.Default().Warn("webbridge: a peer factory operation was refused",
			"operation", op, "item", req.ItemID, "effect", req.EffectID, "err", runErr)
		state, failure := contract.CoordinatorPeerFactoryRefused, coordinatorPeerFactoryFailureCode(runErr)
		if errors.Is(runErr, ErrFactoryUncertain) {
			state = contract.CoordinatorPeerFactoryUncertain
		}
		detail := coordinatorPeerFactoryRestackFailure(op, runErr)
		updated, uerr := svc.store.UpdateReceipt(req.Origin, req.ItemID, req.EffectID, op, func(r *coordinatorPeerFactoryReceiptRecord) bool {
			r.Receipt.State, r.Receipt.Failure = state, failure
			r.Receipt.Result = detail
			return true
		})
		if uerr != nil {
			return contract.CoordinatorPeerFactoryReceipt{}, uerr
		}
		return updated.Receipt, nil
	}
	updated, uerr := svc.store.UpdateReceipt(req.Origin, req.ItemID, req.EffectID, op, func(r *coordinatorPeerFactoryReceiptRecord) bool {
		state := contract.CoordinatorPeerFactoryDone
		if op == "release" && coordinatorPeerFactoryAbandoned(req.Payload) {
			// The home releases a worker it recorded lost on a returning
			// host: the host stopped it, released its checkout, and the
			// receipt says abandoned (multi-host factory design H7,
			// decision 4).
			state = contract.CoordinatorPeerFactoryAbandoned
		}
		r.Receipt.State, r.Receipt.Failure, r.Receipt.Result = state, "", result
		return true
	})
	if uerr != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, uerr
	}
	return updated.Receipt, nil
}

// coordinatorPeerFactoryAbandoned reports whether a release request abandons a
// worker the home recorded lost on a returning host (design H7, decision 4).
func coordinatorPeerFactoryAbandoned(raw json.RawMessage) bool {
	var args struct {
		Abandoned bool `json:"abandoned"`
	}
	return len(raw) > 0 && json.Unmarshal(raw, &args) == nil && args.Abandoned
}

// coordinatorPeerFactoryFailureCode is the machine-readable reason a refused
// operation's receipt carries. It is one word out of a fixed set, so the origin
// can tell a missing slot from a refusal it should not retry.
func coordinatorPeerFactoryFailureCode(err error) string {
	switch {
	case errors.Is(err, ErrFactoryNoSlot):
		return "no_slot"
	case errors.Is(err, ErrNoAgentSlot):
		return "no_slot"
	case errors.Is(err, ErrCoordinatorInput):
		return "invalid_input"
	default:
		return "refused"
	}
}

// coordinatorPeerFactoryLocalHost builds this host's own factory host over this
// daemon's fleet: the operation runs under the host's trust, sandbox,
// workspaces and slot limit, because it is the same code the daemon runs its
// own factory with. The origin is the home's instance identity, which the
// host's agents carry so the host's own Studio shows whose work they are
// (design H4, decision 4).
func (s *Server) coordinatorPeerFactoryLocalHost(origin string) (factoryHost, error) {
	if s == nil || s.fleet == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrCoordinatorUnavailable)
	}
	fx, ok := NewFactoryEffects(s.fleet).(*factoryEffects)
	if !ok {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrCoordinatorUnavailable)
	}
	h, ok := fx.localHost().(*factoryLocalHost)
	if !ok {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrCoordinatorUnavailable)
	}
	h.origin = origin
	return h, nil
}

// coordinatorPeerFactoryItem rewrites the item the home sent onto this host's
// own project: the grant binds the project by its ID, so the project root and
// its repository are the host's own (design H4, decision 4). A project the
// grant names that this daemon does not hold is refused.
func coordinatorPeerFactoryItem(fleet *Fleet, grant contract.CoordinatorPeerGrant, raw json.RawMessage) (FactoryItem, error) {
	var item FactoryItem
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &item); err != nil {
			return FactoryItem{}, fmt.Errorf("%w: the item is not readable", ErrCoordinatorInput)
		}
	}
	root, ok := fleet.ws.ProjectRootByID(grant.ProjectID)
	if !ok {
		return FactoryItem{}, errCoordinatorUnknownProject
	}
	// The host's own repository for the project: the home's repository id names
	// nothing here. A project that names no repository keeps the home's id, as
	// a local host would.
	repoID := fleet.projectRepoID(root)
	if repoID == "" {
		repoID = item.RepoID
	}
	item.ProjectRoot, item.RepoID = root, repoID
	for n := range item.Approvals {
		item.Approvals[n].Config.ProjectRoot = root
		item.Approvals[n].Config.RepoID = repoID
	}
	item.Draft.Config.ProjectRoot = root
	item.Draft.Config.RepoID = repoID
	return item, nil
}

// coordinatorPeerFactoryPayload decodes one operation's arguments.
func coordinatorPeerFactoryPayload(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return fmt.Errorf("%w: the operation names no arguments", ErrCoordinatorInput)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%w: the operation's arguments are not readable", ErrCoordinatorInput)
	}
	return nil
}

// coordinatorPeerFactoryResult encodes one operation's result.
func coordinatorPeerFactoryResult(v any) (json.RawMessage, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%w: the operation's result is not encodable", ErrCoordinatorUnavailable)
	}
	return raw, nil
}

// coordinatorPeerFactorySpawnWorker finds a worker a repeated spawn already
// started on this host: the agent tagged with the item, the effect and the role
// is the worker, which is the same tag the recovery scan reads.
func coordinatorPeerFactorySpawnWorker(fleet *Fleet, item FactoryItem, role, effectID, origin string) (FactoryWorker, bool) {
	for _, a := range fleet.ws.Agents() {
		if a.FactoryItemID != item.ID || a.FactorySpawnEffectID != effectID || a.FactoryRole != role {
			continue
		}
		// Two homes may reuse one item ID and one effect ID, and each one's
		// worker is its own: the origin on the agent tells them apart.
		if a.FactoryOrigin != origin {
			continue
		}
		return FactoryWorker{
			AgentID: a.ID, SessionID: a.SessionID, Role: a.FactoryRole, SpawnEffectID: effectID,
			Parked: a.FactoryParked, Host: item.HostID,
		}, true
	}
	return FactoryWorker{}, false
}

// coordinatorPeerFactoryRun performs one operation against the host's own fleet
// and encodes its result.
func (s *Server) coordinatorPeerFactoryRun(ctx context.Context, op string, grant contract.CoordinatorPeerGrant, req contract.CoordinatorPeerFactoryRequest) (json.RawMessage, error) {
	origin := strings.TrimSpace(req.Origin)
	host, err := s.coordinatorPeerFactoryLocalHost(origin)
	if err != nil {
		return nil, err
	}
	item, err := coordinatorPeerFactoryItem(s.fleet, grant, req.Item)
	if err != nil {
		return nil, err
	}
	switch op {
	case "spawn":
		var args struct {
			Role string `json:"role"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		// A repeated request never starts a second worker: a worker this host
		// already holds under the item and the effect is the one the first
		// request started.
		// The host's own trust decides, as it does for a draft created here:
		// a project that has its own config and is not trusted refuses the
		// spawn (multi-host factory design H4, decision 4).
		trust, terr := s.fleet.projectTrustStatus(ctx, item.ProjectRoot)
		if terr != nil {
			return nil, fmt.Errorf("%w: the project's trust could not be obtained: %v", ErrFactoryRefused, terr)
		}
		if trust.HasConfig && !trust.Trusted {
			return nil, fmt.Errorf("%w: trusted registered project required", ErrFactoryRefused)
		}
		if w, ok := coordinatorPeerFactorySpawnWorker(s.fleet, item, args.Role, req.EffectID, origin); ok {
			return coordinatorPeerFactoryResult(struct {
				Worker FactoryWorker `json:"worker"`
			}{w})
		}
		w, err := host.Spawn(ctx, item, args.Role, req.EffectID)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(fmt.Errorf("spawn: %w", err))
		}
		return coordinatorPeerFactoryResult(struct {
			Worker FactoryWorker `json:"worker"`
		}{w})
	case "capacity":
		// The host's own capacity report for the grant's project (design H5,
		// decision 1). The item was rewritten onto this host's project, so
		// the projects answered are the grant's alone.
		capacity, err := host.Capacity(ctx, item)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		capacity.InstanceID = s.instanceIdentity()
		if item.ProjectRoot != "" {
			capacity.Projects = []string{item.ProjectRoot}
		}
		return coordinatorPeerFactoryResult(struct {
			Capacity FactoryHostCapacity `json:"capacity"`
		}{capacity})
	case "observe":
		o, err := host.Observe(ctx, item)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Observation FactoryObservation `json:"observation"`
		}{o})
	case "observe-workers":
		o, err := host.ObserveWorkers(ctx, item)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Observation FactoryObservation `json:"observation"`
		}{o})
	case "execute-turn", "continue-turn", "collect-turn":
		var args struct {
			Effect *FactoryEffect `json:"effect"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Effect == nil {
			return nil, fmt.Errorf("%w: the operation names no effect", ErrCoordinatorInput)
		}
		var out FactoryOutcome
		switch op {
		case "execute-turn":
			out, err = host.ExecuteTurn(ctx, item, *args.Effect)
		case "continue-turn":
			out, err = host.ContinueTurn(ctx, item, *args.Effect)
		default:
			out, err = host.CollectTurn(ctx, item, *args.Effect)
		}
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Outcome FactoryOutcome `json:"outcome"`
		}{out})
	case "observe-children":
		var args struct {
			Delegated *FactoryDelegatedTurn `json:"delegated"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Delegated == nil {
			return nil, fmt.Errorf("%w: the operation names no delegated turn", ErrCoordinatorInput)
		}
		child, err := host.ObserveChildren(ctx, item, *args.Delegated)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Child FactoryChildSession `json:"child"`
		}{child})
	case "cancel-children":
		if err := host.CancelChildren(ctx, item); err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return nil, nil
	case "pending-question", "answer-question":
		questions, ok := host.(factoryWorkerQuestions)
		if !ok {
			return nil, fmt.Errorf("%w: this host cannot answer a worker's question", ErrFactoryRefused)
		}
		var args struct {
			Worker     *FactoryWorker `json:"worker"`
			QuestionID string         `json:"questionId"`
			Answers    *Answers       `json:"answers"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
		}
		if op == "pending-question" {
			q, ok, err := questions.PendingQuestion(ctx, item, *args.Worker)
			if err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			if !ok {
				return coordinatorPeerFactoryResult(struct{}{})
			}
			return coordinatorPeerFactoryResult(struct {
				Question *factoryWorkerQuestion `json:"question,omitempty"`
			}{&q})
		}
		if args.QuestionID == "" {
			return nil, fmt.Errorf("%w: the answer names no question", ErrCoordinatorInput)
		}
		if args.Answers == nil {
			return nil, fmt.Errorf("%w: the answer names no answers", ErrCoordinatorInput)
		}
		if err := questions.AnswerQuestion(ctx, item, *args.Worker, args.QuestionID, *args.Answers); err != nil {
			if errors.Is(err, ErrGone) {
				// The question is already gone, so the answer has nothing
				// left to resolve: the home clears its decision as it does
				// when the local host answers ErrGone.
				return nil, nil
			}
			return nil, factoryPeerFactoryRefusal(err)
		}
		return nil, nil
	case "continuation-evidence":
		var args struct {
			Effect *FactoryEffect `json:"effect"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Effect == nil {
			return nil, fmt.Errorf("%w: the operation names no effect", ErrCoordinatorInput)
		}
		evidence, err := host.ContinuationEvidence(ctx, item, *args.Effect)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Evidence factoryContinuationEvidence `json:"evidence"`
		}{evidence})
	case "park", "resume", "resume-fresh", "settle-lost", "reattach", "seed", "release", "checkout-state", "worker-live", "commit-session":
		var args struct {
			Worker  *FactoryWorker `json:"worker"`
			Message string         `json:"message,omitempty"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
		}
		switch op {
		case "park":
			if err := host.Park(ctx, item, *args.Worker); err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return nil, nil
		case "resume":
			if err := host.Resume(ctx, item, *args.Worker); err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return nil, nil
		case "resume-fresh":
			w, err := host.ResumeFresh(ctx, item, *args.Worker)
			if err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return coordinatorPeerFactoryResult(struct {
				Worker FactoryWorker `json:"worker"`
			}{w})
		case "settle-lost":
			// A worker already parked here is settled: a repeated request
			// changes nothing, so no second settlement runs.
			if a, ok := s.fleet.ws.Agent(args.Worker.AgentID); ok && a.FactoryParked {
				return nil, nil
			}
			if err := host.SettleLost(ctx, item, *args.Worker); err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return nil, nil
		case "reattach":
			// A worker whose runtime is already live is reattached: a
			// repeated request changes nothing, so no second runtime starts.
			if host.WorkerLive(ctx, item, *args.Worker) {
				return nil, nil
			}
			if err := host.Reattach(ctx, item, *args.Worker); err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return nil, nil
		case "seed":
			head, tree, err := host.Seed(ctx, item, *args.Worker)
			if err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return coordinatorPeerFactoryResult(struct {
				Head string `json:"head"`
				Tree string `json:"tree"`
			}{head, tree})
		case "release":
			if err := host.Release(ctx, item, *args.Worker); err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return nil, nil
		case "checkout-state":
			state, err := host.CheckoutState(ctx, item, *args.Worker)
			if err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return coordinatorPeerFactoryResult(struct {
				Checkout factoryCheckoutState `json:"checkout"`
			}{state})
		case "worker-live":
			live := host.WorkerLive(ctx, item, *args.Worker)
			return coordinatorPeerFactoryResult(struct {
				Live bool `json:"live"`
			}{live})
		default:
			if err := host.CommitSession(ctx, item, *args.Worker, args.Message); err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return nil, nil
		}
	case "stop", "live-worker-runtimes":
		if op == "stop" {
			names, err := host.Stop(ctx, item)
			if err != nil {
				return nil, factoryPeerFactoryRefusal(err)
			}
			return coordinatorPeerFactoryResult(struct {
				Names []string `json:"names,omitempty"`
			}{names})
		}
		names, err := host.LiveWorkerRuntimes(ctx, item)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Names []string `json:"names,omitempty"`
		}{names})
	case "cancel":
		if err := host.Cancel(ctx, item); err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return nil, nil
	case "pre-push":
		var args struct {
			Effect *FactoryEffect `json:"effect"`
			Worker *FactoryWorker `json:"worker"`
			Base   string         `json:"base"`
			Head   string         `json:"head,omitempty"`
			Tree   string         `json:"tree,omitempty"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Effect == nil || args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no effect or worker", ErrCoordinatorInput)
		}
		run, err := host.PrePush(ctx, item, *args.Effect, *args.Worker, args.Base, args.Head, args.Tree)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Run factoryPrePushRun `json:"prePush"`
		}{run})
	case "restack":
		var args struct {
			Worker  *FactoryWorker `json:"worker"`
			OldBase string         `json:"oldBase"`
			NewBase string         `json:"newBase"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
		}
		head, tree, conflicts, err := host.Restack(ctx, item, *args.Worker, args.OldBase, args.NewBase)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Head      string   `json:"head"`
			Tree      string   `json:"tree"`
			Conflicts []string `json:"conflicts,omitempty"`
		}{head, tree, conflicts})
	case "review-carried":
		var args struct {
			Worker  *FactoryWorker `json:"worker"`
			OldBase string         `json:"oldBase"`
			OldHead string         `json:"oldHead"`
			NewBase string         `json:"newBase"`
			NewHead string         `json:"newHead"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
		}
		carried, err := host.ReviewCarried(ctx, item, *args.Worker, args.OldBase, args.OldHead, args.NewBase, args.NewHead)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Carried bool `json:"carried"`
		}{carried})
	case "merge-target":
		var args struct {
			Worker *FactoryWorker `json:"worker"`
			Head   string         `json:"head"`
			Target string         `json:"target"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
		}
		head, tree, conflicts, err := host.MergeTarget(ctx, item, *args.Worker, args.Head, args.Target)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Head      string   `json:"head"`
			Tree      string   `json:"tree"`
			Conflicts []string `json:"conflicts,omitempty"`
		}{head, tree, conflicts})
	case "undo-target-merge":
		var args struct {
			Worker *FactoryWorker `json:"worker"`
			Head   string         `json:"head"`
		}
		if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
			return nil, err
		}
		if args.Worker == nil {
			return nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
		}
		if err := host.UndoTargetMerge(ctx, item, *args.Worker, args.Head); err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return nil, nil
	case "mirror-tips":
		tips, err := host.MirrorTips(ctx, item)
		if err != nil {
			return nil, factoryPeerFactoryRefusal(err)
		}
		return coordinatorPeerFactoryResult(struct {
			Tips factoryMirrorTips `json:"tips"`
		}{tips})
	}
	return nil, fmt.Errorf("%w: unsupported operation %q", ErrCoordinatorInput, op)
}

// coordinatorPeerFactoryRevoked stops the origin's running factory workers for
// the project a revoked grant covered, and their receipts say revoked (design
// H4, decision 5). The sweep covers the project's receipted items, plus the
// unparked agents on this host that carry the origin and one of those items,
// so a worker whose receipt never recorded it is not left running; its
// checkout stays for the release pass that follows the grace. An unparked
// agent of the same origin whose item this project's receipts do not name is
// left alone: another project of the origin keeps running.
func (s *Server) coordinatorPeerFactoryRevoked(ctx context.Context, grant contract.CoordinatorPeerGrant) {
	svc, err := s.coordinatorPeerFactoryAvailable()
	if err != nil {
		return
	}
	// The receipts say revoked first: that is durable, and a read shows it
	// whatever the workers' stop does.
	revoked, err := svc.store.Revoke(grant.Origin, grant.ProjectID)
	if err != nil {
		slog.Default().Warn("webbridge: revoked factory receipts could not be marked",
			"grant", grant.ID, "err", err)
	}
	workers := map[string][]FactoryWorker{}
	seen := map[string]bool{}
	add := func(itemID string, w FactoryWorker) {
		key := itemID + "\x00" + w.AgentID
		if itemID == "" || w.AgentID == "" || seen[key] {
			return
		}
		seen[key] = true
		workers[itemID] = append(workers[itemID], w)
	}
	for _, rec := range revoked {
		var out struct {
			Worker *FactoryWorker `json:"worker"`
		}
		if json.Unmarshal(rec.Receipt.Result, &out) == nil && out.Worker != nil {
			add(rec.Receipt.ItemID, *out.Worker)
		}
	}
	// A grant covers one origin and one project: another project of the same
	// origin keeps running. The project is identified by the items its
	// receipts name, because a factory worker's record holds its checkout,
	// not the project root.
	items := svc.store.Items(grant.Origin, grant.ProjectID)
	for _, a := range s.fleet.ws.Agents() {
		if a.FactoryOrigin != grant.Origin || a.FactoryItemID == "" || a.FactoryParked {
			continue
		}
		if !items[a.FactoryItemID] {
			continue
		}
		add(a.FactoryItemID, FactoryWorker{
			AgentID: a.ID, SessionID: a.SessionID, Role: a.FactoryRole,
			SpawnEffectID: a.FactorySpawnEffectID, Parked: a.FactoryParked,
		})
	}
	for itemID, list := range workers {
		item := FactoryItem{ID: itemID, Workers: list}
		if _, err := s.fleet.StopFactoryWorkerRuntimes(ctx, item); err != nil {
			slog.Default().Warn("webbridge: a revoked factory worker could not be stopped",
				"grant", grant.ID, "item", itemID, "err", err)
		}
	}
}

// coordinatorPeerFactoryReleaseRevoked releases, after checkoutGrace, every
// factory checkout on this host whose grant was revoked (design H6 on a peer,
// decision 6). The checkout stays after revocation so a person can still look,
// and this pass reclaims it once the grace has passed.
func (s *Server) coordinatorPeerFactoryReleaseRevoked(ctx context.Context, now time.Time) {
	if s == nil || s.fleet == nil || s.coordinatorPeers == nil || s.coordinatorPeers.store == nil {
		return
	}
	grace := factoryDefaultCheckoutGrace
	if c := s.fleet.factory; c != nil {
		grace = c.factoryCheckoutGrace()
	}
	grants, err := s.coordinatorPeers.store.Grants()
	if err != nil {
		return
	}
	type revokedProject struct {
		origin string
		itemID string
	}
	revoked := map[revokedProject]bool{}
	for _, g := range grants {
		if !g.FactoryWorker || !g.Revoked {
			continue
		}
		// A grant revoked before its time was recorded is past its grace: the
		// pass has nothing left to wait for.
		if at := s.coordinatorPeers.store.RevokedAt(g.ID); !at.IsZero() && now.Before(at.Add(grace)) {
			continue
		}
		// The project is carried into the release by the items its receipts
		// name: a factory worker's record holds its checkout, not the project
		// root, and a revoked grant for one project never releases another
		// project's checkout.
		for itemID := range s.coordinatorPeers.factory.store.Items(g.Origin, g.ProjectID) {
			revoked[revokedProject{g.Origin, itemID}] = true
		}
	}
	if len(revoked) == 0 {
		return
	}
	for _, a := range s.fleet.ws.Agents() {
		if a.FactoryItemID == "" || !revoked[revokedProject{a.FactoryOrigin, a.FactoryItemID}] {
			continue
		}
		item := FactoryItem{ID: a.FactoryItemID, State: "closed"}
		worker := FactoryWorker{AgentID: a.ID, SessionID: a.SessionID, Role: a.FactoryRole, SpawnEffectID: a.FactorySpawnEffectID}
		if err := s.fleet.RetireOriginFactoryWorker(ctx, item, worker); err != nil {
			slog.Default().Warn("webbridge: a revoked factory checkout could not be released",
				"agent", a.ID, "item", a.FactoryItemID, "err", err)
		}
	}
}

// factoryPeerFactoryRefusal classifies a host operation's error for the receipt:
// a refusal changed nothing, while an uncertain outcome may have left a side
// effect behind on this host.
func factoryPeerFactoryRefusal(err error) error {
	if errors.Is(err, ErrFactoryUncertain) {
		return err
	}
	// The inner error stays in the chain: a refusal that found no free slot
	// keeps ErrFactoryNoSlot, so the receipt records no_slot rather than
	// refused.
	return fmt.Errorf("%w: %w", ErrFactoryRefused, err)
}
