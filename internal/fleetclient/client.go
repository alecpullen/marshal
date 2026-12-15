// Package fleetclient reads one bridge's fleet and keeps it live from the
// fleet stream (P5 F3).
package fleetclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

// readTimeout bounds every snapshot read, so a wedged bridge cannot hold the
// connect open.
const readTimeout = 10 * time.Second

// streamPath is the fleet stream's path and query.
const streamPath = "/api/events?stream=fleet"

// Transport is how the client reaches one bridge.
type Transport struct {
	Server  string       // the name the screen shows: `local`, or a host's
	BaseURL string       // "http://daemon" on the socket
	HTTP    *http.Client // no overall timeout: the stream is long-lived
	// Local marks the local daemon: GET /api/daemon is read.
	Local bool
}

// Socket is the local daemon's transport on the unix socket at path.
func Socket(path string) Transport {
	return Transport{
		Server:  "local",
		BaseURL: "http://daemon",
		// Every request goes to the socket regardless of the host in the URL:
		// the address is a name, not a lookup.
		HTTP: &http.Client{
			Transport: &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", path)
				},
			},
		},
		Local: true,
	}
}

// Client is one bridge's fleet, read and kept live.
type Client struct {
	transport Transport

	now          func() time.Time
	backoffFirst time.Duration
	backoffMax   time.Duration
	resetAfter   time.Duration
	downAfter    time.Duration
	refetchEvery time.Duration
	daemonEvery  time.Duration

	// The factory's poll (Floor D6): how often it is read while the Floor is
	// shown and while it is not, and how long the statuses, health and queue may
	// go unread while the summaries do not change.
	factoryShown  time.Duration
	factoryHidden time.Duration
	factoryDetail time.Duration
	// floorShown is whether the Floor is on screen: the poll is quick only then.
	// It is written from the screen's goroutine and read by the poll's, so it is
	// atomic rather than under mu.
	floorShown atomic.Bool
	// timelineShown is whether the Floor's Timeline view is on screen, so each
	// item's spans are read only while somebody is looking at them (Floor D5).
	// It is atomic for the same reason floorShown is.
	timelineShown atomic.Bool
	// factoryNudge asks the poll to read now instead of at its next tick.
	factoryNudge chan struct{}

	changed chan struct{}
	done    chan struct{}

	mu          sync.Mutex
	state       acpclient.FleetState
	refetchedAt time.Time
	started     bool
	closed      bool
	cancel      context.CancelFunc
	// factoryETag is the validator the last summary read left, and
	// factoryDetailsAt is when the statuses, health and queue were last read.
	factoryETag      string
	factoryDetailsAt time.Time
	// factoryTimelinesAt is when each item's timeline was last read, so the
	// spans are refreshed with the summaries rather than on every tick.
	factoryTimelinesAt time.Time

	// lastEventID is the position a reconnect resumes from: the id of the last
	// frame the client applied. Only the run goroutine reads and writes it.
	lastEventID string
}

// Option configures a Client.
type Option func(*Client)

// WithBackoff sets the reconnect waits. It is a test seam; production uses the
// defaults.
func WithBackoff(first, max time.Duration) Option {
	return func(c *Client) {
		c.backoffFirst = first
		c.backoffMax = max
	}
}

// WithResetAfter sets how long a stream must stay up before the backoff resets.
// It is a test seam; production uses the default.
func WithResetAfter(d time.Duration) Option {
	return func(c *Client) { c.resetAfter = d }
}

// WithDownAfter sets how long attempts must fail before the state goes down.
// It is a test seam; production uses the default.
func WithDownAfter(d time.Duration) Option {
	return func(c *Client) { c.downAfter = d }
}

// WithRefetchEvery sets the agents refetch limit the inbox path obeys. It is a
// test seam; production uses the default.
func WithRefetchEvery(d time.Duration) Option {
	return func(c *Client) { c.refetchEvery = d }
}

// WithDaemonEvery sets how often the local daemon is reread. It is a test seam;
// production uses the default.
func WithDaemonEvery(d time.Duration) Option {
	return func(c *Client) { c.daemonEvery = d }
}

// WithNow replaces the clock the client stamps rows with. A nil clock is
// ignored.
func WithNow(now func() time.Time) Option {
	return func(c *Client) {
		if now != nil {
			c.now = now
		}
	}
}

// New builds a client for t. It does not connect: Start does.
func New(t Transport, opts ...Option) *Client {
	c := &Client{
		transport:     t,
		now:           time.Now,
		backoffFirst:  time.Second,
		backoffMax:    30 * time.Second,
		resetAfter:    time.Minute,
		downAfter:     time.Minute,
		refetchEvery:  time.Second,
		daemonEvery:   5 * time.Second,
		factoryShown:  factoryFastPace,
		factoryHidden: factorySlowPace,
		factoryDetail: factoryDetailPace,
		factoryNudge:  make(chan struct{}, 1),
		changed:       make(chan struct{}, 1),
		done:          make(chan struct{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.now == nil {
		c.now = time.Now
	}
	c.state = acpclient.FleetState{
		Server: t.Server,
		Conn:   acpclient.FleetConnecting,
		// Gates is non-nil from the start, so a caller can index it.
		Gates: make(map[string]contract.GateRecord),
	}
	return c
}

// Start connects in the background and keeps the stream until ctx ends or
// Close is called. It returns at once.
func (c *Client) Start(ctx context.Context) {
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return
	}
	c.started = true
	runCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.mu.Unlock()

	go c.run(runCtx)
}

// Close ends the stream, every timer and the client's goroutine, and waits for
// the goroutine to return. Calling it twice is a no-op.
//
// The change signal is closed too, so a reader waiting on it learns there is
// nothing more to wait for.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	cancel, started := c.cancel, c.started
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if started {
		<-c.done
	}
	c.closeChanged()
	return nil
}

// State is the fleet as the client last read it. Every slice and map is the
// caller's own copy.
func (c *Client) State() acpclient.FleetState {
	c.mu.Lock()
	defer c.mu.Unlock()
	return copyState(c.state)
}

// Changed fires after anything State returns may have changed. It coalesces: a
// signal already waiting is not queued twice, and a send never blocks. It is
// closed when the client closes.
func (c *Client) Changed() <-chan struct{} {
	return c.changed
}

// fire signals Changed without blocking. It is a coalescing signal, so a
// second change with a signal already waiting is dropped. A closed client
// signals nothing.
func (c *Client) fire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// closeChanged closes the change signal, so a reader stops waiting. It holds
// the lock the send does, so a signal can never race the close.
func (c *Client) closeChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	close(c.changed)
}

// httpClient is the transport's HTTP client, or the default one.
func (c *Client) httpClient() *http.Client {
	if c.transport.HTTP != nil {
		return c.transport.HTTP
	}
	return http.DefaultClient
}

// errStreamEnded is what ends an attempt when the stream closes without an
// error.
var errStreamEnded = errors.New("the fleet stream ended")

// run connects, and reconnects when the stream ends, until ctx is done or
// Close is called.
func (c *Client) run(ctx context.Context) {
	defer close(c.done)

	// failures counts the attempts that have failed since the backoff last
	// reset; a stream that stayed up for resetAfter resets it.
	failures := 0
	// failingSince is when the current run of failures began. Every attempt
	// that connects restarts it; once the failures have lasted downAfter, the
	// state goes down.
	var failingSince time.Time

	for {
		upAt, err := c.attempt(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errStreamEnded
		}

		// A stream that stayed up long enough earns a fresh backoff; any
		// connect at all restarts the clock the down state is measured from.
		if !upAt.IsZero() {
			failingSince = time.Time{}
			if c.now().Sub(upAt) >= c.resetAfter {
				failures = 0
			}
		}
		if failingSince.IsZero() {
			failingSince = c.now()
		}
		failures++

		down := c.now().Sub(failingSince) >= c.downAfter
		c.fail(down, err)

		wait := c.backoffWait(failures)
		if down {
			// Down keeps retrying for as long as the failures last: every
			// attempt waits the maximum.
			wait = c.backoffMax
		}
		if waitCtx(ctx, wait) != nil {
			return
		}
	}
}

// attempt is one connect: it opens the stream, reads the fleet, applies what
// arrived while it read, and consumes the stream until it ends. It reports
// when the stream came up (zero when it never did) and why the attempt ended;
// a nil error means the stream closed cleanly.
func (c *Client) attempt(ctx context.Context) (time.Time, error) {
	resp, err := c.openStream(ctx)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()

	src := newFrameSource()
	go src.read(resp.Body)

	snap, err := c.readSnapshot(ctx)
	if err != nil {
		return time.Time{}, err
	}
	c.install(snap)

	// The deltas that arrived while the reads were in flight are applied after
	// them, in arrival order: the reads are the snapshot, the deltas are what
	// happened since it was taken.
	frames, _, _ := src.take()
	for _, f := range frames {
		c.observe(f)
		c.applyFrame(ctx, f.Data)
	}

	c.connected()
	upAt := c.now()

	// The local daemon's info is kept current while the stream is up, and so is
	// the factory: it has no event stream of its own, so it is polled (Floor D6).
	stopDaemon := c.watchDaemon(ctx)
	stopFactory := c.watchFactory(ctx)
	err = c.consume(ctx, src)
	stopFactory()
	stopDaemon()

	return upAt, err
}

// consume applies the stream's frames until it ends. It returns why the stream
// ended: nil means it ended cleanly, or that ctx ended the attempt.
func (c *Client) consume(ctx context.Context, src *frameSource) error {
	for {
		frames, done, err := src.take()
		for _, f := range frames {
			c.observe(f)
			c.applyFrame(ctx, f.Data)
		}
		if done {
			if ctx.Err() != nil {
				return nil
			}
			if err != nil {
				return err
			}
			return errStreamEnded
		}
		if err := src.wait(ctx); err != nil {
			return nil
		}
	}
}

// observe records the position a reconnect resumes from: a frame carries its
// own id, and the overflow nudge carries none.
func (c *Client) observe(f eventFrame) {
	if f.ID != "" {
		c.lastEventID = f.ID
	}
}

// backoffWait is the wait after failures consecutive failures: backoffFirst,
// then doubling, capped at backoffMax.
func (c *Client) backoffWait(failures int) time.Duration {
	wait := c.backoffFirst
	for i := 1; i < failures; i++ {
		if wait >= c.backoffMax {
			break
		}
		wait *= 2
	}
	if wait > c.backoffMax {
		wait = c.backoffMax
	}
	return wait
}

// waitCtx waits for d, and returns early when ctx ends. A zero or negative
// wait is no wait at all.
func waitCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// applyFrame applies one event payload and performs the refetch it asks for.
func (c *Client) applyFrame(ctx context.Context, payload []byte) {
	out := c.applyDelta(payload)
	if out.changed {
		c.fire()
	}
	switch out.refetch {
	case refetchEverything:
		c.refetchEverything(ctx)
	case refetchAgents:
		c.refetchAgents(ctx)
	case refetchBudgets:
		c.refetchBudgets(ctx)
	}
}

// statusError is a non-200 answer.
type statusError struct {
	msg string
}

// Error is the answer's message.
func (e *statusError) Error() string { return e.msg }

// openStream opens GET /api/events?stream=fleet. Only a 200 answer is a
// connected stream.
func (c *Client) openStream(ctx context.Context) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.transport.BaseURL+streamPath, nil)
	if err != nil {
		return nil, fmt.Errorf("fleet stream: %w", err)
	}
	req.Header.Set("Accept", "text/event-stream")
	if c.lastEventID != "" {
		// A reconnect resumes from the last frame applied: the bridge replays
		// what happened after it.
		req.Header.Set("Last-Event-ID", c.lastEventID)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fleet stream: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		detail := responseDetail(resp)
		return nil, &statusError{
			msg: fmt.Sprintf("fleet stream: %s: %s", resp.Status, detail),
		}
	}
	return resp, nil
}

// get reads one GET answer, bounded by ctx.
func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.transport.BaseURL+path, nil)
	if err != nil {
		return fmt.Errorf("fleet request: %w", err)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("fleet read %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return &statusError{
			msg: fmt.Sprintf("fleet read %s: %s: %s", path, resp.Status, responseDetail(resp)),
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("fleet read %s: %w", path, err)
	}
	return nil
}

// responseDetail is the answer's body, trimmed, for an error message.
func responseDetail(resp *http.Response) string {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	return strings.TrimSpace(string(body))
}

// read is one snapshot read, bounded by readTimeout.
func (c *Client) read(ctx context.Context, path string, out any) error {
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	return c.get(rctx, path, out)
}

// snapshot is everything the connect reads.
type snapshot struct {
	agents   []contract.AgentStatus
	inbox    contract.Inbox
	projects []contract.ProjectStatus
	budgets  *contract.BudgetReport
	daemon   *contract.DaemonInfo

	// ok reports which of the optional reads succeeded; the connect fails on
	// anything but budgets, but an overflow keeps what it could read.
	agentsOK   bool
	inboxOK    bool
	projectsOK bool
	daemonOK   bool
}

// readSnapshot reads everything the connect reads. A failed budgets read leaves
// Budgets nil and does not fail the connect; any other failed read fails it.
func (c *Client) readSnapshot(ctx context.Context) (snapshot, error) {
	var snap snapshot

	if err := c.read(ctx, "/api/agents", &snap.agents); err != nil {
		return snapshot{}, err
	}
	snap.agentsOK = true

	if err := c.read(ctx, "/api/inbox", &snap.inbox); err != nil {
		return snapshot{}, err
	}
	snap.inboxOK = true

	if err := c.read(ctx, "/api/projects", &snap.projects); err != nil {
		return snapshot{}, err
	}
	snap.projectsOK = true

	var budgets contract.BudgetReport
	if err := c.read(ctx, "/api/budgets", &budgets); err == nil {
		snap.budgets = &budgets
	}

	if c.transport.Local {
		var daemon contract.DaemonInfo
		if err := c.read(ctx, "/api/daemon", &daemon); err != nil {
			return snapshot{}, err
		}
		snap.daemon, snap.daemonOK = &daemon, true
	}

	return snap, nil
}

// readOverflow reads everything the connect reads, keeping what it can: a
// failed budgets read leaves Budgets nil, and the others keep their previous
// value.
func (c *Client) readOverflow(ctx context.Context) snapshot {
	var snap snapshot

	if err := c.read(ctx, "/api/agents", &snap.agents); err == nil {
		snap.agentsOK = true
	}
	if err := c.read(ctx, "/api/inbox", &snap.inbox); err == nil {
		snap.inboxOK = true
	}
	if err := c.read(ctx, "/api/projects", &snap.projects); err == nil {
		snap.projectsOK = true
	}
	var budgets contract.BudgetReport
	if err := c.read(ctx, "/api/budgets", &budgets); err == nil {
		snap.budgets = &budgets
	}
	if c.transport.Local {
		var daemon contract.DaemonInfo
		if err := c.read(ctx, "/api/daemon", &daemon); err == nil {
			snap.daemon, snap.daemonOK = &daemon, true
		}
	}
	return snap
}

// install puts a read snapshot into the state.
func (c *Client) install(snap snapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if snap.agentsOK {
		c.state.Agents = snap.agents
	}
	if snap.inboxOK {
		c.state.Inbox = snap.inbox
	}
	if snap.projectsOK {
		c.state.Projects = snap.projects
	}
	c.state.Budgets = snap.budgets
	if snap.daemonOK {
		c.state.Daemon = snap.daemon
	}
}

// connected marks the first full read landed and the stream up.
func (c *Client) connected() {
	c.mu.Lock()
	c.state.Loaded = true
	c.state.Epoch++
	c.state.Conn = acpclient.FleetConnected
	c.state.ConnErr = ""
	c.mu.Unlock()
	c.fire()
}

// fail records why an attempt ended: the state is reconnecting while the
// failures have lasted less than downAfter, and down once they have lasted
// longer. The retries never stop on their own.
func (c *Client) fail(down bool, err error) {
	c.mu.Lock()
	if down {
		c.state.Conn = acpclient.FleetDown
	} else {
		c.state.Conn = acpclient.FleetReconnecting
	}
	c.state.ConnErr = err.Error()
	c.mu.Unlock()
	c.fire()
}

// watchDaemon starts the local daemon's reread while the stream is up. The
// returned function stops it and waits for it to finish.
func (c *Client) watchDaemon(ctx context.Context) func() {
	if !c.transport.Local || c.daemonEvery <= 0 {
		return func() {}
	}
	watchCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.pollDaemon(watchCtx)
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}

// pollDaemon rereads GET /api/daemon on the interval. A failed reread leaves
// the info as it was and tries again on the next tick.
func (c *Client) pollDaemon(ctx context.Context) {
	ticker := time.NewTicker(c.daemonEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		var info contract.DaemonInfo
		if err := c.read(ctx, "/api/daemon", &info); err != nil {
			continue
		}
		if c.setDaemon(&info) {
			c.fire()
		}
	}
}

// setDaemon replaces the daemon's info when the answer differs from the one
// held, and reports whether it did.
func (c *Client) setDaemon(info *contract.DaemonInfo) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reflect.DeepEqual(c.state.Daemon, info) {
		return false
	}
	c.state.Daemon = info
	return true
}

// refetchAgents replaces every row with the snapshot's, which wins over
// anything a delta set. A failed refetch leaves the rows alone.
func (c *Client) refetchAgents(ctx context.Context) {
	var rows []contract.AgentStatus
	if err := c.read(ctx, "/api/agents", &rows); err != nil {
		return
	}
	c.mu.Lock()
	c.state.Agents = rows
	c.mu.Unlock()
	c.fire()
}

// refetchBudgets replaces the report. A failed refetch leaves it as it was.
func (c *Client) refetchBudgets(ctx context.Context) {
	var report contract.BudgetReport
	if err := c.read(ctx, "/api/budgets", &report); err != nil {
		return
	}
	c.mu.Lock()
	c.state.Budgets = &report
	c.mu.Unlock()
	c.fire()
}

// refetchEverything rereads everything the connect read, after a
// replay_overflow, and bumps the epoch.
func (c *Client) refetchEverything(ctx context.Context) {
	snap := c.readOverflow(ctx)
	c.install(snap)
	c.mu.Lock()
	c.state.Epoch++
	c.mu.Unlock()
	c.fire()
}

// copyState is the caller's own copy of s: every slice and map, and the values
// the pointers point at.
func copyState(s acpclient.FleetState) acpclient.FleetState {
	out := s

	if s.Agents != nil {
		out.Agents = make([]contract.AgentStatus, len(s.Agents))
		copy(out.Agents, s.Agents)
		for i := range out.Agents {
			if a := out.Agents[i].Access; a != nil {
				access := *a
				out.Agents[i].Access = &access
			}
			if p := out.Agents[i].Pending; p != nil {
				pending := *p
				if p.Params != nil {
					pending.Params = make(json.RawMessage, len(p.Params))
					copy(pending.Params, p.Params)
				}
				out.Agents[i].Pending = &pending
			}
			if w := out.Agents[i].Workspace; w != nil {
				workspace := *w
				out.Agents[i].Workspace = &workspace
			}
			if g := out.Agents[i].GateOverride; g != nil {
				override := *g
				out.Agents[i].GateOverride = &override
			}
			if t := out.Agents[i].PushedAt; t != nil {
				pushed := *t
				out.Agents[i].PushedAt = &pushed
			}
		}
	}
	if s.Projects != nil {
		out.Projects = make([]contract.ProjectStatus, len(s.Projects))
		copy(out.Projects, s.Projects)
		for i := range out.Projects {
			out.Projects[i].OrphanWorktrees = copyStrings(s.Projects[i].OrphanWorktrees)
		}
	}

	out.Inbox = contract.Inbox{
		Groups: contract.InboxGroups{
			NeedsYou: copyStrings(s.Inbox.Groups.NeedsYou),
			Running:  copyStrings(s.Inbox.Groups.Running),
			Ready:    copyStrings(s.Inbox.Groups.Ready),
			Earlier:  copyStrings(s.Inbox.Groups.Earlier),
		},
		Queue: copyQueue(s.Inbox.Queue),
	}

	if s.Gates != nil {
		out.Gates = make(map[string]contract.GateRecord, len(s.Gates))
		for id, record := range s.Gates {
			if r := record.Result; r != nil {
				result := *r
				record.Result = &result
			}
			out.Gates[id] = record
		}
	}

	if s.Budgets != nil {
		budgets := *s.Budgets
		if s.Budgets.Agents != nil {
			budgets.Agents = make([]contract.BudgetAgentSpend, len(s.Budgets.Agents))
			copy(budgets.Agents, s.Budgets.Agents)
		}
		out.Budgets = &budgets
	}

	if s.Daemon != nil {
		daemon := *s.Daemon
		daemon.Projects = copyStrings(s.Daemon.Projects)
		daemon.Pinned = copyStrings(s.Daemon.Pinned)
		if s.Daemon.Children != nil {
			daemon.Children = make([]contract.DaemonChild, len(s.Daemon.Children))
			copy(daemon.Children, s.Daemon.Children)
			for i := range daemon.Children {
				daemon.Children[i].Sessions = copySessions(s.Daemon.Children[i].Sessions)
			}
		}
		if s.Daemon.Refresh != nil {
			refresh := *s.Daemon.Refresh
			daemon.Refresh = &refresh
		}
		out.Daemon = &daemon
	}

	out.Factory = copyFactory(s.Factory)

	return out
}

// copyFactory is the caller's own copy of the factory: the summary list record
// for record, the statuses by item ID, the health line and the queue.
func copyFactory(f acpclient.FactoryState) acpclient.FactoryState {
	out := f

	if f.Items != nil {
		out.Items = make([]contract.FactoryItemSummary, len(f.Items))
		for i, item := range f.Items {
			out.Items[i] = copyFactorySummary(item)
		}
	}
	if f.Statuses != nil {
		out.Statuses = make(map[string]contract.FactoryItemStatus, len(f.Statuses))
		for id, status := range f.Statuses {
			out.Statuses[id] = copyFactoryStatus(status)
		}
	}
	if f.Health != nil {
		health := *f.Health
		if f.Health.ProviderPauses != nil {
			health.ProviderPauses = make([]contract.FactoryProviderPause, len(f.Health.ProviderPauses))
			copy(health.ProviderPauses, f.Health.ProviderPauses)
		}
		if f.Health.Restart != nil {
			restart := *f.Health.Restart
			restart.Reasons = copyStrings(f.Health.Restart.Reasons)
			health.Restart = &restart
		}
		out.Health = &health
	}
	if f.Queue != nil {
		queue := *f.Queue
		if f.Queue.Items != nil {
			queue.Items = make([]contract.FactoryQueueEntry, len(f.Queue.Items))
			copy(queue.Items, f.Queue.Items)
			for i := range queue.Items {
				queue.Items[i].On = copyStrings(queue.Items[i].On)
				if until := queue.Items[i].Until; until != nil {
					at := *until
					queue.Items[i].Until = &at
				}
				if ask := queue.Items[i].Ask; ask != nil {
					copied := *ask
					queue.Items[i].Ask = &copied
				}
			}
		}
		out.Queue = &queue
	}
	if f.Timelines != nil {
		out.Timelines = make(map[string]contract.FactoryTimeline, len(f.Timelines))
		for id, timeline := range f.Timelines {
			copied := timeline
			if timeline.Spans != nil {
				copied.Spans = make([]contract.FactoryTimelineSpan, len(timeline.Spans))
				copy(copied.Spans, timeline.Spans)
			}
			if timeline.Totals != nil {
				copied.Totals = make(map[string]int64, len(timeline.Totals))
				for kind, seconds := range timeline.Totals {
					copied.Totals[kind] = seconds
				}
			}
			out.Timelines[id] = copied
		}
	}

	return out
}

// copyFactorySummary is the caller's own copy of one summary record: every slice
// it holds, and the values every pointer points at. The Floor's later screens
// hand a summary's data around, so none of it may stay shared with the client's
// own state.
func copyFactorySummary(s contract.FactoryItemSummary) contract.FactoryItemSummary {
	out := s

	out.Draft = copyFactoryCreate(s.Draft)
	if s.Approvals != nil {
		out.Approvals = make([]contract.FactoryApproval, len(s.Approvals))
		for i, approval := range s.Approvals {
			approval.PlanFrom = copyFactorySource(approval.PlanFrom)
			approval.SpecFrom = copyFactorySource(approval.SpecFrom)
			approval.Config = copyFactoryConfig(approval.Config)
			approval.EditSnapshot = copyEditSnapshot(approval.EditSnapshot)
			out.Approvals[i] = approval
		}
	}
	if s.Grants != nil {
		out.Grants = make([]contract.FactoryGrant, len(s.Grants))
		copy(out.Grants, s.Grants)
	}
	if s.Rounds != nil {
		out.Rounds = make([]contract.FactoryRound, len(s.Rounds))
		for i, round := range s.Rounds {
			round.CI = copyFactoryCI(round.CI)
			round.Implementation = copyFactoryReport(round.Implementation)
			round.Review = copyFactoryReport(round.Review)
			round.Acceptance = copyFactoryAcceptance(round.Acceptance)
			out.Rounds[i] = round
		}
	}
	if s.Workers != nil {
		out.Workers = make([]contract.FactoryWorker, len(s.Workers))
		copy(out.Workers, s.Workers)
	}
	if s.PRs != nil {
		out.PRs = make([]contract.FactoryPR, len(s.PRs))
		copy(out.PRs, s.PRs)
	}
	if s.Effects != nil {
		out.Effects = make([]contract.FactoryEffect, len(s.Effects))
		for i, effect := range s.Effects {
			effect.Outcome = copyFactoryOutcome(effect.Outcome)
			effect.Worker = copyFactoryWorker(effect.Worker)
			effect.Delegated = copyFactoryDelegatedTurn(effect.Delegated)
			out.Effects[i] = effect
		}
	}
	out.Decision = copyFactoryDecision(s.Decision)
	if s.History != nil {
		out.History = make([]contract.FactoryEvent, len(s.History))
		for i, event := range s.History {
			event.Provenance = copyFactoryProvenance(event.Provenance)
			out.History[i] = event
		}
	}
	out.Completion = copyFactoryCompletion(s.Completion)
	if d := s.Delivery; d != nil {
		delivery := *d
		out.Delivery = &delivery
	}
	out.Needs = copyStrings(s.Needs)
	out.NotAlongside = copyStrings(s.NotAlongside)
	if sub := s.Submission; sub != nil {
		submission := *sub
		out.Submission = &submission
	}
	out.Stack = copyFactoryStack(s.Stack)
	out.PlanTasks = copyInts(s.PlanTasks)
	return out
}

// copyFactoryCreate copies a draft, and the config, snapshot, edges and sources
// it carries.
func copyFactoryCreate(d contract.FactoryCreate) contract.FactoryCreate {
	out := d

	out.Config = copyFactoryConfig(d.Config)
	out.EditSnapshot = copyEditSnapshot(d.EditSnapshot)
	out.Needs = copyStrings(d.Needs)
	out.NotAlongside = copyStrings(d.NotAlongside)
	if s := d.PlanSource; s != nil {
		source := *s
		out.PlanSource = &source
	}
	if s := d.SpecSource; s != nil {
		source := *s
		out.SpecSource = &source
	}
	out.PlanFrom = copyFactorySource(d.PlanFrom)
	out.SpecFrom = copyFactorySource(d.SpecFrom)
	return out
}

// copyFactoryConfig copies a factory config: the raw routing messages, the check
// list, and the subagent overrides it points at.
func copyFactoryConfig(c contract.FactoryConfig) contract.FactoryConfig {
	out := c

	out.ImplementerRouting = copyRaw(c.ImplementerRouting)
	out.ReviewerRouting = copyRaw(c.ReviewerRouting)
	out.FollowUpReviewerRouting = copyRaw(c.FollowUpReviewerRouting)
	if c.ExpectedChecks != nil {
		out.ExpectedChecks = make([]contract.FactoryCheckKey, len(c.ExpectedChecks))
		copy(out.ExpectedChecks, c.ExpectedChecks)
	}
	out.ImplementerSubagents = copyFactorySubagentOverrides(c.ImplementerSubagents)
	out.ReviewerSubagents = copyFactorySubagentOverrides(c.ReviewerSubagents)
	return out
}

// copyFactorySubagentOverrides copies the three override pointers, keeping a nil
// apart from a stated zero.
func copyFactorySubagentOverrides(o *contract.FactorySubagentOverrides) *contract.FactorySubagentOverrides {
	if o == nil {
		return nil
	}
	out := *o
	if o.Enabled != nil {
		enabled := *o.Enabled
		out.Enabled = &enabled
	}
	if o.Model != nil {
		model := *o.Model
		out.Model = &model
	}
	if o.Concurrency != nil {
		concurrency := *o.Concurrency
		out.Concurrency = &concurrency
	}
	return &out
}

// copyRaw copies a JSON message, keeping nil nil.
func copyRaw(v json.RawMessage) json.RawMessage {
	if v == nil {
		return nil
	}
	out := make(json.RawMessage, len(v))
	copy(out, v)
	return out
}

// copyEditSnapshot copies the reviewed selection a draft or approval bound.
func copyEditSnapshot(s *contract.EditSnapshot) *contract.EditSnapshot {
	if s == nil {
		return nil
	}
	out := *s
	if s.Files != nil {
		out.Files = make([]contract.SelectedFile, len(s.Files))
		copy(out.Files, s.Files)
	}
	return &out
}

// copyFactorySource copies where a plan or spec was read from.
func copyFactorySource(s *contract.FactorySource) *contract.FactorySource {
	if s == nil {
		return nil
	}
	out := *s
	return &out
}

// copyFactoryCI copies one round's checks.
func copyFactoryCI(c *contract.FactoryCI) *contract.FactoryCI {
	if c == nil {
		return nil
	}
	out := *c
	if c.Checks != nil {
		out.Checks = make([]contract.FactoryCheck, len(c.Checks))
		copy(out.Checks, c.Checks)
	}
	return &out
}

// copyFactoryReport copies one worker report: its findings, what is left of the
// plan, its choices and the narration with its excerpts.
func copyFactoryReport(r *contract.FactoryReport) *contract.FactoryReport {
	if r == nil {
		return nil
	}
	out := *r
	if r.Findings != nil {
		out.Findings = make([]contract.ReviewFinding, len(r.Findings))
		copy(out.Findings, r.Findings)
	}
	if n := r.Narration; n != nil {
		narration := *n
		if n.Excerpts != nil {
			narration.Excerpts = make([]contract.FactoryExcerpt, len(n.Excerpts))
			copy(narration.Excerpts, n.Excerpts)
		}
		out.Narration = &narration
	}
	if r.Choices != nil {
		out.Choices = make([]contract.FactoryChoice, len(r.Choices))
		copy(out.Choices, r.Choices)
	}
	out.Remaining = copyStrings(r.Remaining)
	return &out
}

// copyFactoryAcceptance copies the person's acceptance of a round's findings.
func copyFactoryAcceptance(a *contract.FactoryAcceptance) *contract.FactoryAcceptance {
	if a == nil {
		return nil
	}
	out := *a
	if a.Findings != nil {
		out.Findings = make([]contract.ReviewFinding, len(a.Findings))
		copy(out.Findings, a.Findings)
	}
	out.Provenance = copyFactoryProvenance(a.Provenance)
	return &out
}

// copyFactoryOutcome copies the result a stopped or finished effect retains.
func copyFactoryOutcome(o *contract.FactoryOutcome) *contract.FactoryOutcome {
	if o == nil {
		return nil
	}
	out := *o
	out.Worker = copyFactoryWorker(o.Worker)
	out.PR = copyFactoryPR(o.PR)
	out.Report = copyFactoryReport(o.Report)
	out.Delegated = copyFactoryDelegatedTurn(o.Delegated)
	out.ChangedPaths = copyStrings(o.ChangedPaths)
	out.StackConflict = copyStrings(o.StackConflict)
	return &out
}

// copyFactoryWorker copies one worker.
func copyFactoryWorker(w *contract.FactoryWorker) *contract.FactoryWorker {
	if w == nil {
		return nil
	}
	out := *w
	return &out
}

// copyFactoryPR copies one pull request.
func copyFactoryPR(p *contract.FactoryPR) *contract.FactoryPR {
	if p == nil {
		return nil
	}
	out := *p
	return &out
}

// copyFactoryDelegatedTurn copies the turn whose children keep an effect
// waiting.
func copyFactoryDelegatedTurn(d *contract.FactoryDelegatedTurn) *contract.FactoryDelegatedTurn {
	if d == nil {
		return nil
	}
	out := *d
	if d.ChildIDs != nil {
		out.ChildIDs = make([]int64, len(d.ChildIDs))
		copy(out.ChildIDs, d.ChildIDs)
	}
	return &out
}

// copyFactoryDecision copies a decision and the choices it offers.
func copyFactoryDecision(d *contract.FactoryDecision) *contract.FactoryDecision {
	if d == nil {
		return nil
	}
	out := *d
	if d.Choices != nil {
		out.Choices = make([]contract.FactoryChoice, len(d.Choices))
		copy(out.Choices, d.Choices)
	}
	return &out
}

// copyFactoryProvenance copies where a record came from.
func copyFactoryProvenance(p *contract.FactoryProvenance) *contract.FactoryProvenance {
	if p == nil {
		return nil
	}
	out := *p
	return &out
}

// copyFactoryCompletion copies the completion an item carries: its links, its
// assessment, its records and its merge batch.
func copyFactoryCompletion(c *contract.FactoryCompletion) *contract.FactoryCompletion {
	if c == nil {
		return nil
	}
	out := *c
	if c.Links != nil {
		out.Links = make([]contract.FactoryPRLink, len(c.Links))
		copy(out.Links, c.Links)
	}
	if a := c.Assessment; a != nil {
		assessment := *a
		out.Assessment = &assessment
	}
	if c.Records != nil {
		out.Records = make([]contract.FactoryCompletionRecord, len(c.Records))
		for i, record := range c.Records {
			if a := record.Assessment; a != nil {
				assessment := *a
				record.Assessment = &assessment
			}
			if record.Links != nil {
				links := make([]contract.FactoryPRLink, len(record.Links))
				copy(links, record.Links)
				record.Links = links
			}
			out.Records[i] = record
		}
	}
	if b := c.Batch; b != nil {
		batch := *b
		if b.Steps != nil {
			batch.Steps = make([]contract.FactoryMergeStep, len(b.Steps))
			copy(batch.Steps, b.Steps)
		}
		out.Batch = &batch
	}
	return &out
}

// copyFactoryStack copies the stack an item belongs to.
func copyFactoryStack(s *contract.FactoryStack) *contract.FactoryStack {
	if s == nil {
		return nil
	}
	out := *s
	if s.Needs != nil {
		out.Needs = make([]contract.FactoryStackNeed, len(s.Needs))
		copy(out.Needs, s.Needs)
	}
	return &out
}

// copyInts copies an int slice, keeping nil nil.
func copyInts(v []int) []int {
	if v == nil {
		return nil
	}
	out := make([]int, len(v))
	copy(out, v)
	return out
}

// copyFactoryStatus copies one derived status, and the pointers it carries.
func copyFactoryStatus(status contract.FactoryItemStatus) contract.FactoryItemStatus {
	if w := status.Worker; w != nil {
		worker := *w
		status.Worker = &worker
	}
	if h := status.Held; h != nil {
		held := *h
		status.Held = &held
	}
	status.Actions = copyStrings(status.Actions)
	return status
}

// copyStrings copies a string slice, keeping nil nil.
func copyStrings(v []string) []string {
	if v == nil {
		return nil
	}
	out := make([]string, len(v))
	copy(out, v)
	return out
}

// copyQueue copies the inbox queue, keeping a nil slice nil. Each item's
// submission is its own copy.
func copyQueue(v []contract.InboxItem) []contract.InboxItem {
	if v == nil {
		return nil
	}
	out := make([]contract.InboxItem, len(v))
	copy(out, v)
	for i := range out {
		if s := out[i].Submission; s != nil {
			submission := *s
			if s.Auto != nil {
				auto := *s.Auto
				submission.Auto = &auto
			}
			out[i].Submission = &submission
		}
	}
	return out
}

// copySessions copies one daemon child's sessions.
func copySessions(v []contract.DaemonSession) []contract.DaemonSession {
	if v == nil {
		return nil
	}
	out := make([]contract.DaemonSession, len(v))
	copy(out, v)
	return out
}
