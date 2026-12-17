package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Provider request budgets (factory provider pools design, task 2).
//
// A provider profile may carry a capacity budget: how many inference requests
// may be in flight at once. The budget is enforced in the provider's HTTP
// transport, beneath every caller — a session's turns, its subagents and every
// retry — and shared across processes through flock-backed slot leases in one
// private directory. A request slot covers one in-flight exchange: the gate
// takes a lease before the network attempt and returns it exactly once, when
// the response body is closed or reaches EOF, or when the attempt fails before
// a body is handed back.

// RequestBudgetsEnv is the environment variable carrying the operator-controlled
// profile-to-slot mapping a daemon passes to every runtime that can use a capped
// provider profile: a JSON object keyed by provider profile name.
const RequestBudgetsEnv = "MARSHAL_PROVIDER_BUDGETS"

// RequestBudget caps how many inference requests may be in flight at once for one
// provider profile, across every process that shares Dir.
//
// Dir is the profile's lease namespace: one flock-backed lock file per slot,
// created on the host and kept by inode for the life of the host so a restart
// locks the same files. Profiles that share a budget (aliases) share the
// directory.
type RequestBudget struct {
	Dir   string `json:"dir"`
	Slots int    `json:"slots"`
}

// errBudgetLocking reports a platform with no verified advisory-lock binding:
// a capped profile is surfaced as a configuration error rather than silently
// running without its cap.
var errBudgetLocking = errors.New("advisory file locking is not supported on this platform")

// ParseRequestBudgets decodes the profile-to-slot mapping carried by the
// runtime's environment. An empty string names no budgets. A mapping that
// cannot be read is refused rather than half-applied: a runtime that ignored a
// cap would exceed the operator's provider limit.
func ParseRequestBudgets(raw string) (map[string]RequestBudget, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var budgets map[string]RequestBudget
	if err := json.Unmarshal([]byte(raw), &budgets); err != nil {
		return nil, fmt.Errorf("provider request budgets: %w", err)
	}
	out := make(map[string]RequestBudget, len(budgets))
	for profile, budget := range budgets {
		if strings.TrimSpace(profile) == "" || strings.TrimSpace(profile) != profile {
			return nil, fmt.Errorf("provider request budgets: invalid profile name %q", profile)
		}
		if budget.Slots < 0 {
			return nil, fmt.Errorf("provider request budgets: profile %q slots %d", profile, budget.Slots)
		}
		if budget.Slots > 0 && strings.TrimSpace(budget.Dir) == "" {
			return nil, fmt.Errorf("provider request budgets: profile %q needs a slot directory", profile)
		}
		if budget.Slots > 0 {
			out[profile] = budget
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// FormatRequestBudgets encodes a profile-to-slot mapping for the runtime
// environment. A nil or empty mapping encodes as "".
func FormatRequestBudgets(budgets map[string]RequestBudget) (string, error) {
	if len(budgets) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(budgets)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// RequestBudgetsFromEnv reads the profile-to-slot mapping the runtime was
// started with.
func RequestBudgetsFromEnv() (map[string]RequestBudget, error) {
	return ParseRequestBudgets(os.Getenv(RequestBudgetsEnv))
}

// budgetForProfile returns the capped budget of one provider profile, or nil
// when the profile is uncapped.
func budgetForProfile(budgets map[string]RequestBudget, name string) *RequestBudget {
	budget, ok := budgets[name]
	if !ok || budget.Slots <= 0 {
		return nil
	}
	return &RequestBudget{Dir: budget.Dir, Slots: budget.Slots}
}

// slotGate admits one in-flight request at a time per slot.
type slotGate struct {
	dir   string
	slots int
}

// slotLease is one held request slot. Its flock is released exactly once.
type slotLease struct {
	file *os.File
	once sync.Once
}

// release returns the slot. It is safe on a nil lease and safe to call more
// than once, so every release path (EOF, body close, cancellation, failed
// attempt) can call it without coordinating.
func (l *slotLease) release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if l.file != nil {
			_ = releaseSlotFlock(l.file)
			_ = l.file.Close()
			l.file = nil
		}
	})
}

// acquire leases a free slot, waiting contextually while every slot is held. A
// nil gate or one with no slots admits the caller at once with no lease.
func (g *slotGate) acquire(ctx context.Context) (*slotLease, error) {
	if g == nil || g.slots <= 0 {
		return nil, nil
	}
	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return nil, fmt.Errorf("provider request budget: create slot directory: %w", err)
	}
	// A short poll keeps a released stream handing its slot on promptly while
	// costing nothing when the slot is free.
	const poll = 10 * time.Millisecond
	for {
		for n := 0; n < g.slots; n++ {
			lease, err := trySlotLease(g.dir, n)
			if err != nil {
				return nil, err
			}
			if lease != nil {
				return lease, nil
			}
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("provider request budget: waiting for a request slot: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

// trySlotLease attempts slot n without blocking: (nil, nil) when another holder
// has it, an error when the lease cannot be taken at all.
func trySlotLease(dir string, n int) (*slotLease, error) {
	path := filepath.Join(dir, fmt.Sprintf("slot-%d.lock", n))
	file, err := openSlotFile(path)
	if err != nil {
		return nil, fmt.Errorf("provider request budget: open slot %d: %w", n, err)
	}
	ok, err := trySlotFlock(file)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("provider request budget: lock slot %d: %w", n, err)
	}
	if !ok {
		_ = file.Close()
		return nil, nil
	}
	return &slotLease{file: file}, nil
}

// openSlotFile opens a slot lock file, creating it when the directory is
// writable. A workspace worker sees the slot directory mounted read-only with
// the files the host created already there; the file is opened for reading and
// locked on that descriptor, since flock needs no write access to the
// descriptor.
func openSlotFile(path string) (*os.File, error) {
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		return f, nil
	}
	return os.Open(path)
}

// budgetTransport gates every network attempt through a profile's slot gate.
type budgetTransport struct {
	base http.RoundTripper
	gate *slotGate
}

// RoundTrip leases one slot for this attempt and returns it when the exchange
// finishes. The lease is taken separately for each attempt, so a retried call
// and a parallel child each acquire their own slot.
func (t *budgetTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	lease, err := t.gate.acquire(req.Context())
	if err != nil {
		return nil, err
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		lease.release()
		return nil, err
	}
	if resp.Body == nil {
		lease.release()
		return resp, nil
	}
	body := &leaseBody{ReadCloser: resp.Body, lease: lease, released: make(chan struct{})}
	resp.Body = body
	// A cancelled call closes the response body, which returns the slot even
	// when the caller never reads the stream to its end.
	go func() {
		select {
		case <-req.Context().Done():
			_ = body.Close()
		case <-body.released:
		}
	}()
	return resp, nil
}

// leaseBody holds one request slot for the life of one response body. The slot
// is returned exactly once: on EOF, on Close, or when cancellation closes the
// body.
type leaseBody struct {
	io.ReadCloser
	lease    *slotLease
	once     sync.Once
	released chan struct{}
}

func (b *leaseBody) finish() {
	b.once.Do(func() {
		b.lease.release()
		close(b.released)
	})
}

func (b *leaseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.finish()
	}
	return n, err
}

func (b *leaseBody) Close() error {
	err := b.ReadCloser.Close()
	b.finish()
	return err
}

// withRequestBudget returns a client whose transport gates every attempt
// through budget's slot gate. A nil or uncapped budget returns client
// unchanged. A capped budget on a platform without advisory locking, or one
// with no slot directory, is a configuration error: the profile is refused
// rather than run without the cap the operator set.
func withRequestBudget(client *http.Client, budget *RequestBudget) (*http.Client, error) {
	if budget == nil || budget.Slots <= 0 {
		return client, nil
	}
	if strings.TrimSpace(budget.Dir) == "" {
		return nil, fmt.Errorf("request budget of %d slots needs a slot directory", budget.Slots)
	}
	if !slotLockingSupported() {
		return nil, errBudgetLocking
	}
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clone := *client
	clone.Transport = &budgetTransport{base: base, gate: &slotGate{dir: budget.Dir, slots: budget.Slots}}
	return &clone, nil
}
