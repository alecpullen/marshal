package bridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// EgressSidecar is the client side of the control link: it runs inside
// the marshal-egress container, applies each policy the bridge streams,
// ships connection records back, and fetches leaf certificates. It holds
// no CA key.
type EgressSidecar struct {
	proxy  *EgressProxy
	client *http.Client
	base   string // http://egress-control, always over the dialer below

	records chan EgressRecord

	mu    sync.Mutex
	leafs map[string]*tls.Certificate

	// blockedMu guards blockedAt: the last report shipped per
	// (agent, host) pair. A refused proxy request is cheap to produce and
	// can arrive thousands of times a second, while each report is an
	// HTTP POST in its own goroutine; coalescing them keeps a hostile
	// destination from spawning unbounded work.
	blockedMu sync.Mutex
	blockedAt map[string]time.Time
}

// blockedReportWindow is the minimum interval between two blocked reports
// for one (agent, host) pair.
const blockedReportWindow = 30 * time.Second

// blockedReportMaxKeys bounds the dedup map, so a scan across many hosts
// cannot grow it without limit.
const blockedReportMaxKeys = 1024

// controlClient returns an HTTP client that reaches the bridge through
// the control address: "unix:///path" or "tcp://host:port".
func controlClient(addr string) (*http.Client, error) {
	u, err := url.Parse(addr)
	if err != nil {
		return nil, err
	}
	var network, target string
	switch u.Scheme {
	case "unix":
		network, target = "unix", u.Path
	case "tcp":
		network, target = "tcp", u.Host
	default:
		return nil, fmt.Errorf("control address %q: expected unix:///path or tcp://host:port", addr)
	}
	d := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, target)
		},
	}}, nil
}

// NewEgressSidecar builds the sidecar for the given control address.
func NewEgressSidecar(control string) (*EgressSidecar, error) {
	c, err := controlClient(control)
	if err != nil {
		return nil, err
	}
	s := &EgressSidecar{client: c, base: "http://egress-control", records: make(chan EgressRecord, 1024), leafs: map[string]*tls.Certificate{}, blockedAt: map[string]time.Time{}}
	s.proxy = NewEgressProxy(s.leaf, s.records, s.reportBlocked, nil)
	return s, nil
}

// PreviewHandler serves the preview listener from the sidecar's policy.
func (s *EgressSidecar) PreviewHandler() http.Handler { return s.proxy.PreviewHandler() }

// Proxy returns the sidecar's proxy, for serving.
func (s *EgressSidecar) Proxy() *EgressProxy { return s.proxy }

// leaf fetches (and caches) a leaf from the bridge.
func (s *EgressSidecar) leaf(workspace, ca, host string) (*tls.Certificate, error) {
	key := workspace + "|" + ca + "|" + host
	s.mu.Lock()
	if c, ok := s.leafs[key]; ok && c.Leaf != nil && time.Now().Before(c.Leaf.NotAfter.Add(-leafRefreshMargin)) {
		s.mu.Unlock()
		return c, nil
	}
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		s.base+"/leaf?workspace="+url.QueryEscape(workspace)+"&ca="+url.QueryEscape(ca)+"&host="+url.QueryEscape(host), nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("leaf for %s: status %d", host, resp.StatusCode)
	}
	var lr leafResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&lr); err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair([]byte(lr.Cert), []byte(lr.Key))
	if err != nil {
		return nil, err
	}
	if cert.Leaf == nil {
		blk, _ := pem.Decode([]byte(lr.Cert))
		if blk == nil {
			return nil, fmt.Errorf("leaf for %s: no certificate", host)
		}
		if cert.Leaf, err = x509.ParseCertificate(blk.Bytes); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	s.leafs[key] = &cert
	s.mu.Unlock()
	return &cert, nil
}

func (s *EgressSidecar) post(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.base+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("POST %s: status %d", path, resp.StatusCode)
	}
	return nil
}

// reportBlocked tells the bridge about a refused request without
// holding up the proxy. Repeated refusals of the same (agent, host) pair
// inside blockedReportWindow are coalesced: the bridge only needs to
// learn that the host is blocked, not once per attempt.
func (s *EgressSidecar) reportBlocked(agentID, host string) {
	key := agentID + "\x00" + host
	now := time.Now()
	s.blockedMu.Lock()
	if last, ok := s.blockedAt[key]; ok && now.Sub(last) < blockedReportWindow {
		s.blockedMu.Unlock()
		return
	}
	if len(s.blockedAt) >= blockedReportMaxKeys {
		// Drop expired entries first; if the table is still full it is
		// because a lot of hosts were refused recently, and starting over
		// is the bounded choice.
		for k, last := range s.blockedAt {
			if now.Sub(last) >= blockedReportWindow {
				delete(s.blockedAt, k)
			}
		}
		if len(s.blockedAt) >= blockedReportMaxKeys {
			s.blockedAt = make(map[string]time.Time, blockedReportMaxKeys)
		}
	}
	s.blockedAt[key] = now
	s.blockedMu.Unlock()

	go func() {
		if err := s.post("/blocked", map[string]string{"agentId": agentID, "host": host}); err != nil {
			slog.Default().Warn("egress: report blocked failed", "err", err)
			// Let the next attempt report again rather than wait out the
			// window for a report that never landed.
			s.blockedMu.Lock()
			delete(s.blockedAt, key)
			s.blockedMu.Unlock()
		}
	}()
}

// Run applies policy updates and ships records until ctx ends. It
// reconnects to the policy stream whenever it drops. Until a policy has
// arrived the proxy refuses everything.
func (s *EgressSidecar) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); s.shipRecords(ctx) }()
	backoff := time.Second
	for ctx.Err() == nil {
		err := s.streamPolicy(ctx)
		if ctx.Err() != nil {
			break
		}
		slog.Default().Warn("egress: policy stream ended", "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}
	wg.Wait()
}

func (s *EgressSidecar) streamPolicy(ctx context.Context) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/policy", nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("policy stream: status %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		var pol EgressPolicy
		if err := json.Unmarshal(sc.Bytes(), &pol); err != nil {
			return err
		}
		s.proxy.SetPolicy(pol)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

// shipRecords posts batches once a second (or at 200 records), and
// drains on shutdown.
func (s *EgressSidecar) shipRecords(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	var batch []EgressRecord
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := s.post("/log", batch); err != nil {
			slog.Default().Warn("egress: ship records failed", "err", err, "records", len(batch))
			if len(batch) > 5000 {
				batch = batch[len(batch)-5000:] // bound memory while the bridge is away
			}
			return
		}
		batch = nil
	}
	for {
		select {
		case r := <-s.records:
			batch = append(batch, r)
			if len(batch) >= 200 {
				flush()
			}
		case <-tick.C:
			flush()
		case <-ctx.Done():
			for len(s.records) > 0 {
				batch = append(batch, <-s.records)
			}
			flush()
			return
		}
	}
}

// ServeEgress runs the sidecar: listen on addr and proxy until ctx ends.
// It backs the `webbridge egress` subcommand.
// previewListen, when non-empty, also serves the preview listener there.
func ServeEgress(ctx context.Context, listen, previewListen, control string) error {
	sc, err := NewEgressSidecar(control)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: sc.Proxy(), ReadHeaderTimeout: 10 * time.Second}
	var psrv *http.Server
	if previewListen != "" {
		pln, err := net.Listen("tcp", previewListen)
		if err != nil {
			ln.Close()
			return err
		}
		psrv = &http.Server{Handler: sc.PreviewHandler(), ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = psrv.Serve(pln) }()
	}
	// The record shipper drains its queue when its context ends, so the
	// sidecar runs under a context this function owns: every exit path
	// cancels it and waits, and the batches a shutdown produced still
	// reach the bridge instead of being dropped with the process.
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); sc.Run(runCtx) }()

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		cancelRun()
		shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		if psrv != nil {
			_ = psrv.Shutdown(shutdown)
		}
		wg.Wait()
		return nil
	case err := <-errc:
		cancelRun()
		if psrv != nil {
			_ = psrv.Close()
		}
		wg.Wait()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
