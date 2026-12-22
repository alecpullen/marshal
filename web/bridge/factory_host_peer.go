package bridge

// factory_host_peer.go is the peer implementation of the factory host seam
// (multi-host factory design H4, decision 7): it calls the factory family on
// a worker host through the host's tunnel socket, with the credential the
// home stored privately when the host's owner issued the grant.
//
// A host that cannot be reached at all is ErrFactoryUnreachable. A refusal
// from the host is ErrFactoryRefused: nothing ran there. A request that was
// sent and whose answer was lost is ErrFactoryUncertain: the host may have
// run it, so the home repeats the same key and reads its receipt rather
// than sending a second worker.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"

	"marshal/web/bridge/contract"
)

// ErrFactoryUnreachable reports a host that could not be reached at all: its
// tunnel or socket refused the dial. Nothing was sent, so its item waits on
// that host (multi-host factory design H7).
var ErrFactoryUnreachable = errors.New("factory: host unreachable")

// factoryEffectIDKey carries the journal effect a host operation belongs to,
// so a peer host can key its request by (origin, item, effect) (design H4).
type factoryEffectIDKey struct{}

// factoryLossKey carries the host loss a returning host's release is keyed by
// (multi-host factory design H7, decision 4).
type factoryLossKey struct{}

// withFactoryLoss keys a lost host's release by the loss that recorded it: the
// peer request carries the loss's key as its effect, and the host marks the
// worker's receipt abandoned (design H7, decision 4).
func withFactoryLoss(ctx context.Context, key string) context.Context {
	if key == "" {
		return ctx
	}
	ctx = withFactoryEffect(ctx, key)
	return context.WithValue(ctx, factoryLossKey{}, key)
}

// factoryLossFrom reads the loss key a context carries.
func factoryLossFrom(ctx context.Context) string {
	key, _ := ctx.Value(factoryLossKey{}).(string)
	return key
}

// withFactoryEffect attaches one effect's identity to a context.
func withFactoryEffect(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, factoryEffectIDKey{}, id)
}

// factoryEffectIDFrom reads the effect identity a context carries.
func factoryEffectIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(factoryEffectIDKey{}).(string)
	return id
}

// factoryPeerHost is a factoryHost calling another daemon's factory family.
type factoryPeerHost struct {
	srv        *Server
	hostID     string // the host id the journal records
	instanceID string // the destination daemon's instance identity
	projectID  string // the destination project the grant covers
}

// newFactoryPeerHost builds the peer host one home names: the host id its
// journal records, and the destination instance and project that daemon's
// owner granted (multi-host factory design H4). The credential is the one the
// home's private store holds for that instance and project, and the tunnel
// is the one its fleet.toml keeps to that alias.
func newFactoryPeerHost(srv *Server, hostID, instanceID, projectID string) *factoryPeerHost {
	return &factoryPeerHost{srv: srv, hostID: hostID, instanceID: instanceID, projectID: projectID}
}

// factoryPeerRequest builds the family request one operation sends: the item
// as the home's journal holds it, and the operation's own arguments.
func (h *factoryPeerHost) factoryPeerRequest(ctx context.Context, op string, item FactoryItem, payload any) (contract.CoordinatorPeerFactoryRequest, error) {
	var body json.RawMessage
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return contract.CoordinatorPeerFactoryRequest{}, fmt.Errorf("%w: the operation's arguments are not encodable", ErrFactoryRefused)
		}
		body = raw
	}
	itemJSON, err := json.Marshal(item)
	if err != nil {
		return contract.CoordinatorPeerFactoryRequest{}, fmt.Errorf("%w: the item is not encodable", ErrFactoryRefused)
	}
	return contract.CoordinatorPeerFactoryRequest{
		Origin: h.srv.instanceIdentity(), Host: h.instanceID, ProjectID: h.projectID,
		ItemID: item.ID, EffectID: factoryEffectIDFrom(ctx), Operation: op,
		Item: itemJSON, Payload: body,
	}, nil
}

// factoryPeerCall sends one factory JSON call and decodes its result.
func (h *factoryPeerHost) factoryPeerCall(ctx context.Context, op string, item FactoryItem, payload, out any) error {
	req, err := h.factoryPeerRequest(ctx, op, item, payload)
	if err != nil {
		return err
	}
	receipt, err := h.srv.coordinatorPeerFactoryRequest(ctx, h.instanceID, h.projectID, op, req)
	if err != nil {
		return err
	}
	if out != nil && len(receipt.Result) > 0 {
		if err := json.Unmarshal(receipt.Result, out); err != nil {
			return fmt.Errorf("%w: the host's answer is not readable", ErrFactoryUncertain)
		}
	}
	return nil
}

// factoryPeerEndpointToken resolves this host's tunnel endpoint and the
// credential the home's private store holds for its instance and project.
func (h *factoryPeerHost) factoryPeerEndpointToken(ctx context.Context) (coordinatorPeerEndpoint, string, error) {
	endpoint, unreachable := h.srv.coordinatorPeerEndpointFor(ctx, h.instanceID)
	if unreachable != "" {
		return coordinatorPeerEndpoint{}, "", fmt.Errorf("%w: %s", ErrFactoryUnreachable, unreachable)
	}
	token, held := h.srv.coordinatorPeerCredential(h.instanceID, h.projectID)
	if !held {
		return coordinatorPeerEndpoint{}, "", fmt.Errorf("%w: this home holds no credential for that host and project", ErrFactoryRefused)
	}
	return endpoint, token, nil
}

// coordinatorPeerFactoryCallError classifies a request that got no answer: a
// dial that never opened sent nothing, so the host is unreachable; anything
// else was sent and its answer was lost, so the outcome is uncertain.
func coordinatorPeerFactoryCallError(err error) error {
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" || errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: %v", ErrFactoryUnreachable, err)
	}
	return fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
}

// coordinatorPeerFactoryUncertainStatus reports whether the host's answer
// status leaves its operation's outcome unknown: it did not finish an answer,
// so nothing it says proves the operation did not run. A gateway timeout is
// in the set for the same reason as the others.
func coordinatorPeerFactoryUncertainStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// coordinatorPeerFactoryStatusError classifies a non-200 answer the host gave.
func coordinatorPeerFactoryStatusError(op string, code int, data []byte) error {
	if coordinatorPeerFactoryUncertainStatus(code) {
		return fmt.Errorf("%w: status %d", ErrFactoryUncertain, code)
	}
	var refusal struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(data, &refusal)
	return fmt.Errorf("%w: the host refused %s: %s",
		ErrFactoryRefused, op, firstNonEmpty(refusal.Error, fmt.Sprintf("status %d", code)))
}

// coordinatorPeerFactoryRequest sends one factory JSON request to the host
// named by its instance and project, with the credential the home's private
// store holds, and answers the receipt the host wrote.
//
// A dial that never opened is unreachable: nothing was sent. A call that was
// sent and whose answer was lost is uncertain: the host may have run it, so
// the home repeats the same key. A refusal from the host is a refusal.
func (s *Server) coordinatorPeerFactoryRequest(ctx context.Context, instanceID, projectID, op string, req contract.CoordinatorPeerFactoryRequest) (contract.CoordinatorPeerFactoryReceipt, error) {
	endpoint, unreachable := s.coordinatorPeerEndpointFor(ctx, instanceID)
	if unreachable != "" {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: %s", ErrFactoryUnreachable, unreachable)
	}
	token, held := s.coordinatorPeerCredential(instanceID, projectID)
	if !held {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: this home holds no credential for that host and project", ErrFactoryRefused)
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: the request is not encodable", ErrFactoryRefused)
	}
	callCtx, cancel := context.WithTimeout(ctx, coordinatorPeerTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, "http://daemon"+contract.CoordinatorPeerFactoryPrefix+op, bytes.NewReader(payload))
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(contract.CoordinatorPeerTokenHeader, token)
	client := &http.Client{Transport: s.hostTransport(endpoint.Socket)}
	resp, err := client.Do(httpReq)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, coordinatorPeerFactoryCallError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, coordinatorPeerFactoryResponseLimit))
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
	}
	if resp.StatusCode != http.StatusOK {
		return contract.CoordinatorPeerFactoryReceipt{}, coordinatorPeerFactoryStatusError(op, resp.StatusCode, data)
	}
	var receipt contract.CoordinatorPeerFactoryReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
	}
	switch receipt.State {
	case contract.CoordinatorPeerFactoryDone:
		return receipt, nil
	case contract.CoordinatorPeerFactoryRefused, contract.CoordinatorPeerFactoryRevoked:
		if err := coordinatorPeerFactoryRestackAnswer(receipt); err != nil {
			return receipt, err
		}
		return receipt, fmt.Errorf("%w: %s", ErrFactoryRefused, firstNonEmpty(receipt.Failure, receipt.State))
	case contract.CoordinatorPeerFactoryUncertain:
		if err := coordinatorPeerFactoryRestackAnswer(receipt); err != nil {
			return receipt, err
		}
		return receipt, fmt.Errorf("%w: the host's answer is %s", ErrFactoryUncertain, receipt.State)
	default:
		return receipt, fmt.Errorf("%w: the host's answer is %s", ErrFactoryUncertain, receipt.State)
	}
}

// factoryRestackPeerFailure is the restack answer a peer host carries in the
// receipt's Result: the code alone cannot name the branch's base, the paths a
// merge conflicts in, or whether the branch merged that base, and a failed
// rebase's bounded, masked stderr tail is what the decision needs to say why.
// It rides the existing Result field on a refused or uncertain receipt, so no
// wire or stored field changes; a receipt written before it carries none and
// answers as it always did.
type factoryRestackPeerFailure struct {
	OffBase bool     `json:"offBase,omitempty"`
	OldBase string   `json:"oldBase,omitempty"`
	Paths   []string `json:"paths,omitempty"`
	Merged  bool     `json:"merged,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// coordinatorPeerFactoryRestackFailure encodes the restack classification one
// failed restack carries across the peer receipt, or nil for another operation
// or a failure the origin can classify from its code alone.
func coordinatorPeerFactoryRestackFailure(op string, err error) json.RawMessage {
	if op != "restack" || err == nil {
		return nil
	}
	var offBase *factoryRestackOffBase
	if errors.As(err, &offBase) {
		raw, merr := json.Marshal(factoryRestackPeerFailure{
			OffBase: true, OldBase: offBase.OldBase, Paths: offBase.Paths, Merged: offBase.Merged,
		})
		if merr == nil {
			return raw
		}
		return nil
	}
	var failed *factoryRestackRebaseFailed
	if errors.As(err, &failed) {
		raw, merr := json.Marshal(factoryRestackPeerFailure{Error: failed.Error()})
		if merr == nil {
			return raw
		}
	}
	return nil
}

// coordinatorPeerFactoryRestackAnswer rebuilds the restack answer a peer host
// carried in its receipt's Result, because the adapter's typed answer cannot
// cross the boundary: an off-base branch becomes the same typed error the local
// host answers, so the item settles as the implementer's merge with its
// merge-tree paths, and a failed rebase becomes an error whose text carries
// git's bounded, masked stderr tail, so the effect stays uncertain and the
// decision says why. A receipt with no such result answers as before.
func coordinatorPeerFactoryRestackAnswer(receipt contract.CoordinatorPeerFactoryReceipt) error {
	if receipt.Operation != "restack" || len(receipt.Result) == 0 {
		return nil
	}
	var detail factoryRestackPeerFailure
	if err := json.Unmarshal(receipt.Result, &detail); err != nil {
		return nil
	}
	if detail.OffBase {
		return fmt.Errorf("%w: %w", ErrFactoryRefused, &factoryRestackOffBase{
			OldBase: detail.OldBase, Paths: detail.Paths, Merged: detail.Merged,
		})
	}
	if detail.Error != "" {
		return errors.New(detail.Error)
	}
	return nil
}

func (h *factoryPeerHost) Spawn(ctx context.Context, item FactoryItem, role, effectID string) (FactoryWorker, error) {
	// The spawn names its effect in the call: the receipt is keyed by it, and
	// the spawn effect's identity is the one the family carries.
	ctx = withFactoryEffect(ctx, effectID)
	var out struct {
		Worker FactoryWorker `json:"worker"`
	}
	if err := h.factoryPeerCall(ctx, "spawn", item, struct {
		Role string `json:"role"`
	}{role}, &out); err != nil {
		return FactoryWorker{}, err
	}
	out.Worker.Host = h.hostID
	return out.Worker, nil
}

func (h *factoryPeerHost) Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	var out struct {
		Observation FactoryObservation `json:"observation"`
	}
	if err := h.factoryPeerCall(ctx, "observe", item, nil, &out); err != nil {
		return FactoryObservation{}, err
	}
	return out.Observation, nil
}

func (h *factoryPeerHost) ObserveWorkers(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	var out struct {
		Observation FactoryObservation `json:"observation"`
	}
	if err := h.factoryPeerCall(ctx, "observe-workers", item, nil, &out); err != nil {
		return FactoryObservation{}, err
	}
	return out.Observation, nil
}

func (h *factoryPeerHost) turn(ctx context.Context, op string, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	ctx = withFactoryEffect(ctx, effect.ID)
	var out struct {
		Outcome FactoryOutcome `json:"outcome"`
	}
	if err := h.factoryPeerCall(ctx, op, item, struct {
		Effect *FactoryEffect `json:"effect"`
	}{&effect}, &out); err != nil {
		return FactoryOutcome{}, err
	}
	return out.Outcome, nil
}

func (h *factoryPeerHost) ExecuteTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	return h.turn(ctx, "execute-turn", item, effect)
}

func (h *factoryPeerHost) ContinueTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	return h.turn(ctx, "continue-turn", item, effect)
}

func (h *factoryPeerHost) CollectTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	return h.turn(ctx, "collect-turn", item, effect)
}

func (h *factoryPeerHost) ObserveChildren(ctx context.Context, item FactoryItem, delegated FactoryDelegatedTurn) (FactoryChildSession, error) {
	var out struct {
		Child FactoryChildSession `json:"child"`
	}
	if err := h.factoryPeerCall(ctx, "observe-children", item, struct {
		Delegated *FactoryDelegatedTurn `json:"delegated"`
	}{&delegated}, &out); err != nil {
		return FactoryChildSession{}, err
	}
	return out.Child, nil
}

func (h *factoryPeerHost) CancelChildren(ctx context.Context, item FactoryItem) error {
	return h.factoryPeerCall(ctx, "cancel-children", item, nil, nil)
}

func (h *factoryPeerHost) ContinuationEvidence(ctx context.Context, item FactoryItem, effect FactoryEffect) (factoryContinuationEvidence, error) {
	ctx = withFactoryEffect(ctx, effect.ID)
	var out struct {
		Evidence factoryContinuationEvidence `json:"evidence"`
	}
	if err := h.factoryPeerCall(ctx, "continuation-evidence", item, struct {
		Effect *FactoryEffect `json:"effect"`
	}{&effect}, &out); err != nil {
		return factoryContinuationEvidence{}, err
	}
	return out.Evidence, nil
}

type factoryPeerWorkerArgs struct {
	Worker  *FactoryWorker `json:"worker"`
	Message string         `json:"message,omitempty"`
	// Abandoned is true when the home releases a worker it recorded lost on
	// a returning host: the host stops it, releases its checkout, and the
	// receipt says abandoned (multi-host factory design H7, decision 4).
	Abandoned bool `json:"abandoned,omitempty"`
}

func (h *factoryPeerHost) workerCall(ctx context.Context, op string, item FactoryItem, worker FactoryWorker, payload, out any) error {
	if payload == nil {
		payload = factoryPeerWorkerArgs{Worker: &worker}
	}
	return h.factoryPeerCall(ctx, op, item, payload, out)
}

func (h *factoryPeerHost) Park(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	return h.workerCall(ctx, "park", item, worker, nil, nil)
}

func (h *factoryPeerHost) Resume(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	return h.workerCall(ctx, "resume", item, worker, nil, nil)
}

func (h *factoryPeerHost) ResumeFresh(ctx context.Context, item FactoryItem, worker FactoryWorker) (FactoryWorker, error) {
	var out struct {
		Worker FactoryWorker `json:"worker"`
	}
	if err := h.workerCall(ctx, "resume-fresh", item, worker, nil, &out); err != nil {
		return FactoryWorker{}, err
	}
	out.Worker.Host = h.hostID
	return out.Worker, nil
}

func (h *factoryPeerHost) Stop(ctx context.Context, item FactoryItem) ([]string, error) {
	var out struct {
		Names []string `json:"names,omitempty"`
	}
	if err := h.factoryPeerCall(ctx, "stop", item, nil, &out); err != nil {
		return nil, err
	}
	return out.Names, nil
}

func (h *factoryPeerHost) LiveWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error) {
	var out struct {
		Names []string `json:"names,omitempty"`
	}
	if err := h.factoryPeerCall(ctx, "live-worker-runtimes", item, nil, &out); err != nil {
		return nil, err
	}
	return out.Names, nil
}

func (h *factoryPeerHost) Cancel(ctx context.Context, item FactoryItem) error {
	return h.factoryPeerCall(ctx, "cancel", item, nil, nil)
}

func (h *factoryPeerHost) SettleLost(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	return h.workerCall(ctx, "settle-lost", item, worker, nil, nil)
}

func (h *factoryPeerHost) Reattach(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	return h.workerCall(ctx, "reattach", item, worker, nil, nil)
}

func (h *factoryPeerHost) WorkerLive(ctx context.Context, item FactoryItem, worker FactoryWorker) bool {
	var out struct {
		Live bool `json:"live"`
	}
	if err := h.workerCall(ctx, "worker-live", item, worker, nil, &out); err != nil {
		return false
	}
	return out.Live
}

func (h *factoryPeerHost) Seed(ctx context.Context, item FactoryItem, worker FactoryWorker) (head, tree string, err error) {
	var out struct {
		Head string `json:"head"`
		Tree string `json:"tree"`
	}
	if err := h.workerCall(ctx, "seed", item, worker, nil, &out); err != nil {
		return "", "", err
	}
	return out.Head, out.Tree, nil
}

func (h *factoryPeerHost) CommitSession(ctx context.Context, item FactoryItem, worker FactoryWorker, message string) error {
	return h.workerCall(ctx, "commit-session", item, worker, factoryPeerWorkerArgs{Worker: &worker, Message: message}, nil)
}

func (h *factoryPeerHost) CheckoutState(ctx context.Context, item FactoryItem, worker FactoryWorker) (factoryCheckoutState, error) {
	var out struct {
		Checkout factoryCheckoutState `json:"checkout"`
	}
	if err := h.workerCall(ctx, "checkout-state", item, worker, nil, &out); err != nil {
		return factoryCheckoutState{}, err
	}
	return out.Checkout, nil
}

func (h *factoryPeerHost) PrePush(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, base, head, tree string) (factoryPrePushRun, error) {
	ctx = withFactoryEffect(ctx, effect.ID)
	var out struct {
		Run factoryPrePushRun `json:"prePush"`
	}
	payload := struct {
		Effect *FactoryEffect `json:"effect"`
		Worker *FactoryWorker `json:"worker"`
		Base   string         `json:"base"`
		Head   string         `json:"head,omitempty"`
		Tree   string         `json:"tree,omitempty"`
	}{&effect, &worker, base, head, tree}
	if err := h.factoryPeerCall(ctx, "pre-push", item, payload, &out); err != nil {
		return factoryPrePushRun{}, err
	}
	return out.Run, nil
}

func (h *factoryPeerHost) Restack(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, newBase string) (head, tree string, conflicts []string, err error) {
	var out struct {
		Head      string   `json:"head"`
		Tree      string   `json:"tree"`
		Conflicts []string `json:"conflicts,omitempty"`
	}
	payload := struct {
		Worker  *FactoryWorker `json:"worker"`
		OldBase string         `json:"oldBase"`
		NewBase string         `json:"newBase"`
	}{&worker, oldBase, newBase}
	if err := h.factoryPeerCall(ctx, "restack", item, payload, &out); err != nil {
		return "", "", nil, err
	}
	return out.Head, out.Tree, out.Conflicts, nil
}

func (h *factoryPeerHost) ReviewCarried(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, oldHead, newBase, newHead string) (bool, error) {
	var out struct {
		Carried bool `json:"carried"`
	}
	payload := struct {
		Worker  *FactoryWorker `json:"worker"`
		OldBase string         `json:"oldBase"`
		OldHead string         `json:"oldHead"`
		NewBase string         `json:"newBase"`
		NewHead string         `json:"newHead"`
	}{&worker, oldBase, oldHead, newBase, newHead}
	if err := h.factoryPeerCall(ctx, "review-carried", item, payload, &out); err != nil {
		return false, err
	}
	return out.Carried, nil
}

func (h *factoryPeerHost) MergeTarget(ctx context.Context, item FactoryItem, worker FactoryWorker, head, target string) (newHead, tree string, conflicts []string, err error) {
	var out struct {
		Head      string   `json:"head"`
		Tree      string   `json:"tree"`
		Conflicts []string `json:"conflicts,omitempty"`
	}
	payload := struct {
		Worker *FactoryWorker `json:"worker"`
		Head   string         `json:"head"`
		Target string         `json:"target"`
	}{&worker, head, target}
	if err := h.factoryPeerCall(ctx, "merge-target", item, payload, &out); err != nil {
		return "", "", nil, err
	}
	return out.Head, out.Tree, out.Conflicts, nil
}

func (h *factoryPeerHost) UndoTargetMerge(ctx context.Context, item FactoryItem, worker FactoryWorker, head string) error {
	payload := struct {
		Worker *FactoryWorker `json:"worker"`
		Head   string         `json:"head"`
	}{&worker, head}
	return h.factoryPeerCall(ctx, "undo-target-merge", item, payload, nil)
}

func (h *factoryPeerHost) ProduceResult(ctx context.Context, item FactoryItem, worker FactoryWorker, base string) (factoryHostResult, error) {
	endpoint, token, err := h.factoryPeerEndpointToken(ctx)
	if err != nil {
		return factoryHostResult{}, err
	}
	req, err := h.factoryPeerRequest(ctx, "produce-result", item, struct {
		Worker *FactoryWorker `json:"worker"`
		Base   string         `json:"base"`
	}{&worker, base})
	if err != nil {
		return factoryHostResult{}, err
	}
	return h.srv.coordinatorPeerFactoryDownloadResult(ctx, endpoint, token, req, factoryBundleLimitDefault)
}

func (h *factoryPeerHost) MirrorTips(ctx context.Context, item FactoryItem) (factoryMirrorTips, error) {
	var out struct {
		Tips factoryMirrorTips `json:"tips"`
	}
	if err := h.factoryPeerCall(ctx, "mirror-tips", item, nil, &out); err != nil {
		return factoryMirrorTips{}, err
	}
	return out.Tips, nil
}

func (h *factoryPeerHost) ReceiveBundle(ctx context.Context, item FactoryItem, bundle factoryBundleResult) error {
	endpoint, token, err := h.factoryPeerEndpointToken(ctx)
	if err != nil {
		return err
	}
	offer, err := coordinatorPeerFactoryStreamOffer(bundle.Offer)
	if err != nil {
		return err
	}
	req, err := h.factoryPeerRequest(ctx, "receive-bundle", item, nil)
	if err != nil {
		return err
	}
	header := contract.CoordinatorPeerFactoryBundle{
		Origin: req.Origin, Host: h.instanceID, ProjectID: h.projectID,
		ItemID: item.ID, EffectID: req.EffectID, Operation: "receive-bundle",
		Offer: offer, Size: bundle.Size, SHA256: bundle.SHA256,
	}
	_, err = h.srv.coordinatorPeerFactoryUploadBundle(ctx, endpoint, token, header, bundle, factoryBundleLimitDefault)
	return err
}

func (h *factoryPeerHost) Release(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	if factoryLossFrom(ctx) != "" {
		return h.workerCall(ctx, "release", item, worker, factoryPeerWorkerArgs{Worker: &worker, Abandoned: true}, nil)
	}
	return h.workerCall(ctx, "release", item, worker, nil, nil)
}

// Capacity asks the worker host for its read-only capacity report under the
// home's credential for the host and its project (multi-host factory design
// H5, decision 1). The host answers with its own instance identity and the
// project and workspaces the grant lets it run for the home.
func (h *factoryPeerHost) Capacity(ctx context.Context, item FactoryItem) (FactoryHostCapacity, error) {
	var out struct {
		Capacity FactoryHostCapacity `json:"capacity"`
	}
	if err := h.factoryPeerCall(ctx, "capacity", item, nil, &out); err != nil {
		return FactoryHostCapacity{}, err
	}
	out.Capacity.Host = h.hostID
	if out.Capacity.InstanceID == "" {
		out.Capacity.InstanceID = h.instanceID
	}
	return out.Capacity, nil
}

// SetPeerHost names one peer host on the adapter: the host id the journal
// records, and the destination daemon's instance identity and the project its
// owner granted (multi-host factory design H4). A home reaches it through the
// tunnel socket its instance is enrolled on, with the credential its private
// store holds. The call order is kept as the order the operator listed the
// hosts in, which placement's last tie-break reads (design H5, choice order 3).
func (f *factoryEffects) SetPeerHost(srv *Server, hostID, instanceID, projectID string) {
	if f.hosts == nil {
		f.hosts = map[string]factoryHost{factoryHostLocal: f.localHost()}
	}
	f.hosts[hostID] = newFactoryPeerHost(srv, hostID, instanceID, projectID)
	f.hostOrder = factoryHostOrderAppend(f.hostOrder, hostID)
}
