package bridge

// coordinator_peer_factory_bundle.go is the streamed pair of the factory
// family (multi-host factory design H4, decision 3): a bundle uploaded to the
// host's mirror, and a worker's result downloaded from it.
//
// A bundle is hundreds of megabytes (plan 3), so neither fits the family's
// JSON calls. Each transfer is one stream: the header as one line of JSON
// (CoordinatorPeerFactoryBundle), then the bundle's bytes in the same body.
// The host's bundleLimit bounds the transfer, and the time bound is scaled to
// that limit rather than the ten-second call bound of the other operations.
//
// A partial transfer leaves nothing applied. The receiving side checks the
// length and checksum it claimed and git verifies the bundle before fetching
// any ref, so a stream cut short is refused and the receiver's mirror keeps
// exactly what it had. A retry starts the transfer again from the start: the
// bundle route is keyed by (origin, item, effect) with its receipt written
// before the fetch, so a retry that follows a lost answer reads the receipt
// rather than fetching twice, and one that follows a partial transfer runs the
// fetch again.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// coordinatorPeerFactoryBundleTimeoutMin is the least time one bundle
	// transfer is allowed, however small its limit: a short bundle over a
	// slow tunnel still needs a moment to arrive.
	coordinatorPeerFactoryBundleTimeoutMin = 2 * time.Minute
	// coordinatorPeerFactoryBundleRate is how many bytes one second of the
	// scaled time bound carries: a transfer's bound grows with the size the
	// host's bundleLimit admits, so a large bundle is never cut off by a
	// bound chosen for a small one.
	coordinatorPeerFactoryBundleRate = int64(1) << 20 // 1 MiB/s
)

// coordinatorPeerFactoryBundleTimeout is the time bound of one bundle
// transfer, scaled to the bundle limit (design H4, decision 3). It is never
// the ten-second bound of a JSON call: a transfer is measured in minutes.
func coordinatorPeerFactoryBundleTimeout(limit int64) time.Duration {
	if limit <= 0 {
		limit = factoryBundleLimitDefault
	}
	d := time.Duration(limit/coordinatorPeerFactoryBundleRate) * time.Second
	if d < coordinatorPeerFactoryBundleTimeoutMin {
		d = coordinatorPeerFactoryBundleTimeoutMin
	}
	return d
}

// coordinatorPeerFactoryBundleFingerprint is the canonical identity of one
// bundle transfer's metadata: the header without its length and checksum, so
// the same offer twice is the same request whatever bytes it grew.
func coordinatorPeerFactoryBundleFingerprint(header contract.CoordinatorPeerFactoryBundle) string {
	payload, _ := json.Marshal(struct {
		Origin    string          `json:"origin"`
		ProjectID string          `json:"projectId"`
		ItemID    string          `json:"itemId"`
		EffectID  string          `json:"effectId,omitempty"`
		Operation string          `json:"operation,omitempty"`
		Offer     json.RawMessage `json:"offer,omitempty"`
		Worker    *FactoryWorker  `json:"worker,omitempty"`
		Base      string          `json:"base,omitempty"`
	}{header.Origin, header.ProjectID, header.ItemID, header.EffectID, header.Operation, header.Offer, header.Worker, header.Base})
	return coordinatorDigestBytes(payload)
}

// coordinatorPeerFactoryPool wraps one bundle offer's fields for the stream.
func coordinatorPeerFactoryStreamOffer(offer factoryBundleOffer) (json.RawMessage, error) {
	raw, err := json.Marshal(offer)
	if err != nil {
		return nil, fmt.Errorf("%w: the bundle offer is not encodable", ErrCoordinatorUnavailable)
	}
	return raw, nil
}

// coordinatorPeerFactoryParseOffer decodes one streamed header's offer.
func coordinatorPeerFactoryParseOffer(raw json.RawMessage) (factoryBundleOffer, error) {
	var offer factoryBundleOffer
	if len(raw) == 0 {
		return offer, fmt.Errorf("%w: the bundle transfer names no offer", ErrCoordinatorInput)
	}
	if err := json.Unmarshal(raw, &offer); err != nil {
		return offer, fmt.Errorf("%w: the bundle offer is not readable", ErrCoordinatorInput)
	}
	return offer, nil
}

// coordinatorPeerFactoryWriteStream writes one bundle transfer: the header as
// one line of JSON, then the bundle's bytes.
func coordinatorPeerFactoryWriteStream(w io.Writer, header contract.CoordinatorPeerFactoryBundle, body io.Reader) error {
	line, err := json.Marshal(header)
	if err != nil {
		return fmt.Errorf("%w: the bundle header is not encodable", ErrCoordinatorUnavailable)
	}
	if _, err := w.Write(append(line, '\n')); err != nil {
		return err
	}
	_, err = io.Copy(w, body)
	return err
}

// coordinatorPeerFactoryReadStream reads one bundle transfer's header and
// answers the stream of its bytes. The header line is bounded by the family's
// own bound: a stream that never ends its line is refused while it is read
// rather than buffered whole.
func coordinatorPeerFactoryReadStream(r io.Reader) (contract.CoordinatorPeerFactoryBundle, io.Reader, error) {
	var header contract.CoordinatorPeerFactoryBundle
	br := bufio.NewReaderSize(r, 64<<10)
	line, err := coordinatorPeerFactoryReadHeaderLine(br)
	if err != nil {
		return header, nil, err
	}
	if err := json.Unmarshal(line, &header); err != nil {
		return header, nil, fmt.Errorf("%w: the bundle header is not readable", ErrCoordinatorInput)
	}
	return header, br, nil
}

// coordinatorPeerFactoryReadHeaderLine reads one bundle transfer's header line
// a chunk at a time, refusing a line that grows past limit without ever
// buffering it whole.
func coordinatorPeerFactoryReadHeaderLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(line)+len(chunk) > coordinatorPeerFactoryBodyLimit {
			return nil, fmt.Errorf("%w: the bundle header exceeds %d bytes", ErrCoordinatorInput, coordinatorPeerFactoryBodyLimit)
		}
		line = append(line, chunk...)
		if err == nil {
			return line, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, fmt.Errorf("%w: the bundle header is not readable", ErrCoordinatorInput)
	}
}

// coordinatorPeerFactoryStreamBody is the reading half of a streamed response:
// the bytes the bufio.Reader held after the header, and the response body that
// closes it.
type coordinatorPeerFactoryStreamBody struct {
	io.Reader
	closer io.Closer
}

func (b *coordinatorPeerFactoryStreamBody) Close() error {
	if b.closer == nil {
		return nil
	}
	return b.closer.Close()
}

// coordinatorPeerFactoryReceiveBundleRoute answers POST
// /api/coordinator/peers/factory/receive-bundle: one bundle uploaded to this
// host's mirror. The header is the transfer's first line; its bytes follow in
// the same body.
func (s *Server) coordinatorPeerFactoryReceiveBundleRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerFactoryAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	defer r.Body.Close()
	limit := s.fleet.factoryBundleLimit()
	// The whole stream is bounded by the host's bundle limit plus the room
	// its header needs, so a stream that never ends costs one bound.
	reader := http.MaxBytesReader(w, r.Body, limit+coordinatorPeerFactoryBodyLimit)
	header, rest, err := coordinatorPeerFactoryReadStream(reader)
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	receipt, err := s.coordinatorPeerFactoryReceiveBundle(r.Context(), svc, header, rest, coordinatorPeerToken(r))
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

// coordinatorPeerFactoryReceiveBundle owns one uploaded bundle: it authenticates
// the request, writes its receipt before the fetch, and fetches the bundle
// into this host's mirror. A partial transfer is refused and nothing is
// applied.
func (s *Server) coordinatorPeerFactoryReceiveBundle(ctx context.Context, svc *coordinatorPeerFactoryService, header contract.CoordinatorPeerFactoryBundle, body io.Reader, token string) (contract.CoordinatorPeerFactoryReceipt, error) {
	if header.Operation != "" && header.Operation != "receive-bundle" {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: the request names another operation", ErrCoordinatorInput)
	}
	header.Operation = "receive-bundle"
	header.Origin = strings.TrimSpace(header.Origin)
	header.ProjectID = strings.TrimSpace(header.ProjectID)
	header.ItemID = strings.TrimSpace(header.ItemID)
	header.EffectID = strings.TrimSpace(header.EffectID)
	host := s.instanceIdentity()
	if host == "" || strings.TrimSpace(header.Host) != host {
		return contract.CoordinatorPeerFactoryReceipt{}, errCoordinatorPeerWrongHost
	}
	if _, err := s.coordinatorPeers.store.AuthorizeFactory(host, token, header.Origin, header.ProjectID); err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	offer, err := coordinatorPeerFactoryParseOffer(header.Offer)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	if offer.RepoID == "" {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: the bundle names no repository", ErrCoordinatorInput)
	}
	key, err := coordinatorPeerFactoryKey(header.Origin, header.ItemID, header.EffectID, "receive-bundle")
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	now := svc.now().UTC()
	fresh := contract.CoordinatorPeerFactoryReceipt{
		Origin: header.Origin, Host: host, ProjectID: header.ProjectID,
		ItemID: header.ItemID, EffectID: header.EffectID, Operation: "receive-bundle",
		State: contract.CoordinatorPeerFactoryDispatched, CreatedAt: now, UpdatedAt: now,
	}
	release := svc.lock(key)
	defer release()
	rec, created, err := svc.store.BeginReceipt(coordinatorPeerFactoryReceiptRecord{Receipt: fresh}, coordinatorPeerFactoryBundleFingerprint(header))
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	if !created && rec.Receipt.State == contract.CoordinatorPeerFactoryDone {
		// The same bundle again: the receipt says the mirror already has it,
		// so the fetch is not repeated.
		return rec.Receipt, nil
	}
	mirror := s.fleet.mirrorDirForSource(offer.RepoID)
	res := factoryBundleResult{Offer: offer, Size: header.Size, SHA256: header.SHA256, Body: io.NopCloser(body)}
	if err := factoryReceiveBundle(ctx, s.fleet.git, mirror, res, s.fleet.factoryBundleLimit()); err != nil {
		updated, uerr := svc.store.UpdateReceipt(header.Origin, header.ItemID, header.EffectID, "receive-bundle", func(r *coordinatorPeerFactoryReceiptRecord) bool {
			r.Receipt.State, r.Receipt.Failure = contract.CoordinatorPeerFactoryRefused, "bundle_refused"
			return true
		})
		if uerr != nil {
			return contract.CoordinatorPeerFactoryReceipt{}, uerr
		}
		// The header's grant is checked, but the refusal is the bundle's: it
		// travels in the receipt so the home reads why.
		return updated.Receipt, nil
	}
	updated, err := svc.store.UpdateReceipt(header.Origin, header.ItemID, header.EffectID, "receive-bundle", func(r *coordinatorPeerFactoryReceiptRecord) bool {
		r.Receipt.State, r.Receipt.Failure = contract.CoordinatorPeerFactoryDone, ""
		return true
	})
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	return updated.Receipt, nil
}

// coordinatorPeerFactoryProduceResultRoute answers POST
// /api/coordinator/peers/factory/produce-result: this host reads one worker's
// result and streams it back as a bundle. The request is one JSON
// CoordinatorPeerFactoryRequest; the answer is one streamed header and bytes.
func (s *Server) coordinatorPeerFactoryProduceResultRoute(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorPeerFactoryAvailable()
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	var req contract.CoordinatorPeerFactoryRequest
	if !coordinatorPeerFactoryDecode(w, r, &req) {
		return
	}
	header, body, err := s.coordinatorPeerFactoryProduceResult(r.Context(), svc, req, coordinatorPeerToken(r))
	if err != nil {
		writeCoordinatorPeerError(w, err)
		return
	}
	// The bundle is closed however the transfer ends: its Close removes the
	// temporary file, so a broken pipe or an aborted download leaves none.
	defer func() { _ = body.Close() }()
	w.Header().Set("Content-Type", "application/x-marshal-factory-bundle")
	w.WriteHeader(http.StatusOK)
	if err := coordinatorPeerFactoryWriteStream(w, header, body); err != nil {
		// The header is written first: a stream that fails mid-transfer is a
		// partial bundle, which the home refuses and retries from the start.
		return
	}
}

// coordinatorPeerFactoryProduceResult owns one result download: it
// authenticates the request, reads the worker's result from this host's own
// fleet, and answers the streamed header and bundle. It has no side effect on
// this host — the checkout is only read — so nothing is keyed and a partial
// or lost download is retried from the start.
func (s *Server) coordinatorPeerFactoryProduceResult(ctx context.Context, svc *coordinatorPeerFactoryService, req contract.CoordinatorPeerFactoryRequest, token string) (contract.CoordinatorPeerFactoryBundle, io.ReadCloser, error) {
	var header contract.CoordinatorPeerFactoryBundle
	if op := strings.TrimSpace(req.Operation); op != "" && op != "produce-result" {
		return header, nil, fmt.Errorf("%w: the request names another operation", ErrCoordinatorInput)
	}
	req.Origin = strings.TrimSpace(req.Origin)
	req.ProjectID = strings.TrimSpace(req.ProjectID)
	req.ItemID = strings.TrimSpace(req.ItemID)
	host := s.instanceIdentity()
	if host == "" || strings.TrimSpace(req.Host) != host {
		return header, nil, errCoordinatorPeerWrongHost
	}
	grant, err := s.coordinatorPeers.store.AuthorizeFactory(host, token, req.Origin, req.ProjectID)
	if err != nil {
		return header, nil, err
	}
	item, err := coordinatorPeerFactoryItem(s.fleet, grant, req.Item)
	if err != nil {
		return header, nil, err
	}
	var args struct {
		Worker *FactoryWorker `json:"worker"`
		Base   string         `json:"base"`
	}
	if err := coordinatorPeerFactoryPayload(req.Payload, &args); err != nil {
		return header, nil, err
	}
	if args.Worker == nil {
		return header, nil, fmt.Errorf("%w: the operation names no worker", ErrCoordinatorInput)
	}
	host2, err := s.coordinatorPeerFactoryLocalHost(req.Origin)
	if err != nil {
		return header, nil, err
	}
	res, err := host2.ProduceResult(ctx, item, *args.Worker, args.Base)
	if err != nil {
		return header, nil, factoryPeerFactoryRefusal(err)
	}
	if !factoryCommitPattern.MatchString(res.HeadSHA) || !factoryCommitPattern.MatchString(res.TreeSHA) {
		return header, nil, fmt.Errorf("%w: the result names no full commit", ErrFactoryRefused)
	}
	// The result bundle is made from the worker's checkout: the product of
	// produce_result above is the head it stands on, and the bundle carries
	// the commits from the base the home named up to it.
	a, ok := s.fleet.ws.Agent(args.Worker.AgentID)
	if !ok {
		return header, nil, fmt.Errorf("%w: the worker's checkout is gone", ErrFactoryRefused)
	}
	bundle, err := factoryHostResultBundle(ctx, s.fleet.git, a.Project, args.Base, res.HeadSHA, s.fleet.factoryBundleLimit(), s.fleet.stateDir)
	if err != nil {
		return header, nil, fmt.Errorf("%w: %v", ErrFactoryRefused, err)
	}
	offer, err := coordinatorPeerFactoryStreamOffer(bundle.Offer)
	if err != nil {
		_ = bundle.Body.Close()
		return header, nil, err
	}
	header = contract.CoordinatorPeerFactoryBundle{
		Origin: req.Origin, Host: host, ProjectID: req.ProjectID, ItemID: req.ItemID,
		EffectID: req.EffectID, Operation: "produce-result", Offer: offer,
		Size: bundle.Size, SHA256: bundle.SHA256,
		Worker: args.Worker, Base: args.Base, HeadSHA: res.HeadSHA, TreeSHA: res.TreeSHA,
	}
	return header, bundle.Body, nil
}

// coordinatorPeerFactoryUploadBundle sends one bundle to a host's mirror over
// the family's streamed route, bounded by the same size and a time scaled to
// it (design H4, decision 3), and answers the receipt the host wrote. A
// partial upload fails and nothing is applied at the host; a retry starts the
// transfer again from the start.
func (s *Server) coordinatorPeerFactoryUploadBundle(ctx context.Context, endpoint coordinatorPeerEndpoint, token string, header contract.CoordinatorPeerFactoryBundle, res factoryBundleResult, limit int64) (contract.CoordinatorPeerFactoryReceipt, error) {
	if limit <= 0 {
		limit = factoryBundleLimitDefault
	}
	callCtx, cancel := context.WithTimeout(ctx, coordinatorPeerFactoryBundleTimeout(limit))
	defer cancel()
	pr, pw := io.Pipe()
	go func() {
		err := coordinatorPeerFactoryWriteStream(pw, header, res.Body)
		_ = pw.CloseWithError(err)
	}()
	defer func() { _ = res.Body.Close() }()
	req, err := http.NewRequestWithContext(callCtx, http.MethodPost, "http://daemon"+contract.CoordinatorPeerFactoryPrefix+"receive-bundle", pr)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, err
	}
	req.Header.Set("Content-Type", "application/x-marshal-factory-bundle")
	if token != "" {
		req.Header.Set(contract.CoordinatorPeerTokenHeader, token)
	}
	client := &http.Client{Transport: s.hostTransport(endpoint.Socket)}
	resp, err := client.Do(req)
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, coordinatorPeerFactoryCallError(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, coordinatorPeerFactoryResponseLimit))
	if err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
	}
	if resp.StatusCode != http.StatusOK {
		return contract.CoordinatorPeerFactoryReceipt{}, coordinatorPeerFactoryStatusError("the bundle", resp.StatusCode, data)
	}
	var receipt contract.CoordinatorPeerFactoryReceipt
	if err := json.Unmarshal(data, &receipt); err != nil {
		return contract.CoordinatorPeerFactoryReceipt{}, fmt.Errorf("%w: decode the bundle receipt: %v", ErrFactoryUncertain, err)
	}
	switch receipt.State {
	case contract.CoordinatorPeerFactoryDone:
		return receipt, nil
	case contract.CoordinatorPeerFactoryRefused, contract.CoordinatorPeerFactoryRevoked:
		return receipt, fmt.Errorf("%w: the destination refused the bundle: %s", ErrFactoryRefused, firstNonEmpty(receipt.Failure, receipt.State))
	default:
		return receipt, fmt.Errorf("%w: the destination's answer is %s", ErrFactoryUncertain, firstNonEmpty(receipt.Failure, receipt.State))
	}
}

// coordinatorPeerFactoryDownloadResult reads one worker's result from a host
// over the family's streamed route and answers its head, tree and bundle
// stream for the home to verify (design H3, decision 2). The stream is
// bounded by the host's size limit, and its time bound is scaled to it.
func (s *Server) coordinatorPeerFactoryDownloadResult(ctx context.Context, endpoint coordinatorPeerEndpoint, token string, req contract.CoordinatorPeerFactoryRequest, limit int64) (factoryHostResult, error) {
	var out factoryHostResult
	if limit <= 0 {
		limit = factoryBundleLimitDefault
	}
	callCtx, cancel := context.WithTimeout(ctx, coordinatorPeerFactoryBundleTimeout(limit))
	defer cancel()
	payload, err := json.Marshal(req)
	if err != nil {
		return out, err
	}
	httpReq, err := http.NewRequestWithContext(callCtx, http.MethodPost, "http://daemon"+contract.CoordinatorPeerFactoryPrefix+"produce-result", strings.NewReader(string(payload)))
	if err != nil {
		return out, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if token != "" {
		httpReq.Header.Set(contract.CoordinatorPeerTokenHeader, token)
	}
	client := &http.Client{Transport: s.hostTransport(endpoint.Socket)}
	resp, err := client.Do(httpReq)
	if err != nil {
		return out, coordinatorPeerFactoryCallError(err)
	}
	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, coordinatorPeerFactoryResponseLimit))
		return out, coordinatorPeerFactoryStatusError("the result", resp.StatusCode, data)
	}
	// The whole answer is bounded: the header line the family allows plus
	// the bundle the host's limit admits, so a hostile host cannot stream
	// past both.
	header, stream, err := coordinatorPeerFactoryReadStream(io.LimitReader(resp.Body, limit+coordinatorPeerFactoryBodyLimit+1))
	if err != nil {
		_ = resp.Body.Close()
		return out, fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
	}
	offer, err := coordinatorPeerFactoryParseOffer(header.Offer)
	if err != nil {
		_ = resp.Body.Close()
		return out, fmt.Errorf("%w: %v", ErrFactoryUncertain, err)
	}
	out.HeadSHA, out.TreeSHA = header.HeadSHA, header.TreeSHA
	out.Bundle = &factoryBundleResult{Offer: offer, Size: header.Size, SHA256: header.SHA256,
		Body: &coordinatorPeerFactoryStreamBody{Reader: stream, closer: resp.Body}}
	return out, nil
}
