package fleetclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"sync"
	"time"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

// The factory has no event stream of its own (Floor D6), so the client polls
// it, as the Studio's FactoryStore does: the summary list with the validator
// the last read left, quickly while the Floor is shown and slowly otherwise,
// and the statuses, health and queue when the list moved or they have gone
// unread for a while. A 304 costs nothing, so an idle factory is one request a
// tick.
const (
	factoryFastPace   = 5 * time.Second
	factorySlowPace   = 60 * time.Second
	factoryDetailPace = 30 * time.Second

	factorySummaryPath  = "/api/factory/items?view=summary"
	factoryStatusesPath = "/api/factory/statuses"
	factoryHealthPath   = "/api/factory/health"
	factoryQueuePath    = "/api/factory/queue"
	// factoryTimelinePath is one item's journalled spans. The window is not
	// asked for: the bridge answers its own twelve hours and echoes it. The
	// screen draws its own axis from its own clock and re-clips the spans to
	// it, so the echo is informational — the two windows coincide while the
	// bridge's default holds.
	factoryTimelinePath = "/api/factory/items/%s/timeline"
)

// WithFactoryPace sets how often the factory is polled while the Floor is
// shown and while it is hidden, and how long the statuses, health and queue may
// go unread while the summaries do not change. It is a test seam; production
// uses the defaults.
func WithFactoryPace(shown, hidden, detail time.Duration) Option {
	return func(c *Client) {
		if shown > 0 {
			c.factoryShown = shown
		}
		if hidden > 0 {
			c.factoryHidden = hidden
		}
		if detail > 0 {
			c.factoryDetail = detail
		}
	}
}

// ShowFloor says whether the Floor is on screen: the factory is polled quickly
// only while somebody is looking at it (Floor D6), and showing it reads it at
// once rather than at the next slow tick.
func (c *Client) ShowFloor(shown bool) {
	c.floorShown.Store(shown)
	if shown {
		c.nudgeFactory()
	}
}

// nudgeFactory asks the poll to read now instead of at its next tick. It never
// blocks: a read already asked for is the same read.
func (c *Client) nudgeFactory() {
	select {
	case c.factoryNudge <- struct{}{}:
	default:
	}
}

// ShowTimeline says whether the Floor's Timeline view is on screen (Floor D5):
// each item's spans are read only while somebody is looking at them, and the
// first read after the view is shown happens at the next tick rather than at
// the detail interval's end (D6).
func (c *Client) ShowTimeline(shown bool) {
	c.timelineShown.Store(shown)
	if !shown {
		return
	}
	// The spans of a view somebody has just opened are stale whatever the detail
	// interval says, so showing it makes the next poll due.
	c.mu.Lock()
	c.factoryTimelinesAt = time.Time{}
	c.mu.Unlock()
	c.nudgeFactory()
}

// watchFactory starts the factory's poll while the stream is up. The returned
// function stops it and waits for it to finish.
func (c *Client) watchFactory(ctx context.Context) func() {
	watchCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.pollFactory(watchCtx)
	}()
	return func() {
		cancel()
		wg.Wait()
	}
}

// pollFactory rereads the factory on the pace the Floor's visibility chooses,
// and at once when something asks for a read: the Floor opening, or a command
// that moved an item.
func (c *Client) pollFactory(ctx context.Context) {
	for {
		timer := time.NewTimer(c.factoryPace())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-c.factoryNudge:
			timer.Stop()
		case <-timer.C:
		}
		c.readFactory(ctx)
	}
}

// factoryPace is how long the poll waits between reads: quickly while the Floor
// is shown, slowly otherwise.
func (c *Client) factoryPace() time.Duration {
	if c.floorShown.Load() {
		return c.factoryShown
	}
	return c.factoryHidden
}

// readFactory is one poll: the summary list conditionally, and the statuses,
// health and queue when the list moved or they are due. A failed read keeps the
// last good state and records why.
func (c *Client) readFactory(ctx context.Context) {
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()

	c.mu.Lock()
	etag := c.factoryETag
	detailsDue := c.now().Sub(c.factoryDetailsAt) >= c.factoryDetail
	c.mu.Unlock()

	var page contract.FactoryItemPage
	status, next, err := c.factoryGet(rctx, factorySummaryPath, etag, &page)
	if err != nil {
		if c.setFactoryError(err) {
			c.fire()
		}
		return
	}

	switch status {
	case http.StatusNotFound:
		// The host serves no factory: an older daemon, or one with none
		// configured. That is an answer about the host, not a failed read.
		if c.setFactoryAbsent() {
			c.fire()
		}
	case http.StatusNotModified:
		// The list is the one held. The details are read only when their own
		// interval has come round, so an idle factory costs one 304 a tick.
		changed := false
		if detailsDue {
			detailChanged, failed := c.readFactoryDetails(rctx)
			changed = detailChanged
			if !failed {
				changed = c.clearFactoryError() || changed
			}
		} else {
			// The 304 is the last read, and it succeeded, so a summary
			// failure's message goes. A detail failure's message goes with it:
			// the error names the last read, not the age of what that read did
			// not touch, so the error can be gone while the statuses, health
			// and queue are up to the detail interval old. Holding it instead
			// would name staleness the field does not claim to name, and a
			// screen that draws health from a stale read is the detail
			// interval's business, not this message's.
			changed = c.clearFactoryError()
		}
		// The Timeline view's spans are refreshed with the summaries, not on
		// every tick: an unchanged list still leaves an open span's right edge
		// moving, so they are read again when their own interval comes round.
		if c.readTimelines(rctx, false) {
			changed = true
		}
		if changed {
			c.fire()
		}
	default:
		// A 200: the list moved or the validator expired, and the details are
		// read with it — the summaries alone do not say who has the next move.
		changed := c.setFactoryItems(page.Items, next)
		detailChanged, failed := c.readFactoryDetails(rctx)
		if detailChanged {
			changed = true
		}
		if !failed {
			changed = c.clearFactoryError() || changed
		}
		// A moved list is a moved journal: the spans are read with it.
		if c.readTimelines(rctx, true) {
			changed = true
		}
		if changed {
			c.fire()
		}
	}
}

// readFactoryDetails reads the statuses, the health and the queue, and reports
// whether what the Floor draws changed and whether any of the three reads
// failed. A read that fails leaves the last good value and records why.
func (c *Client) readFactoryDetails(ctx context.Context) (changed, failed bool) {
	var statuses contract.FactoryStatuses
	if _, _, err := c.factoryGet(ctx, factoryStatusesPath, "", &statuses); err != nil {
		if c.setFactoryError(err) {
			changed = true
		}
		failed = true
	} else if c.setFactoryStatuses(statuses.Statuses) {
		changed = true
	}

	var health contract.FactoryHealth
	status, _, err := c.factoryGet(ctx, factoryHealthPath, "", &health)
	switch {
	case err != nil:
		if c.setFactoryError(err) {
			changed = true
		}
		failed = true
	case status == http.StatusNotFound:
		// The bridge does not say. That is not the same as a healthy factory,
		// so Health stays nil and the screen says it does not know.
		if c.setFactoryHealth(nil) {
			changed = true
		}
	default:
		if c.setFactoryHealth(&health) {
			changed = true
		}
	}

	var queue contract.FactoryQueueStatus
	if _, _, err := c.factoryGet(ctx, factoryQueuePath, "", &queue); err != nil {
		if c.setFactoryError(err) {
			changed = true
		}
		failed = true
	} else if c.setFactoryQueue(&queue) {
		changed = true
	}

	c.mu.Lock()
	c.factoryDetailsAt = c.now()
	c.mu.Unlock()
	return changed, failed
}

// readTimelines reads each item's spans while the Timeline view is shown (Floor
// D5), and reports whether what the view draws changed. It reads nothing while
// the view is hidden, which is the whole point of the seam saying so.
//
// A read is due when the summary list moved, when nothing is held yet, or when
// the detail interval has come round: an open span runs to the axis's right
// edge, so an idle item's row still moves with the clock. Every item's read
// shares the poll's own deadline, so one slow item cannot hold the poll open
// past it.
func (c *Client) readTimelines(ctx context.Context, listMoved bool) bool {
	if !c.timelineShown.Load() {
		return false
	}

	c.mu.Lock()
	due := listMoved || len(c.state.Factory.Timelines) == 0 ||
		c.now().Sub(c.factoryTimelinesAt) >= c.factoryDetail
	var ids []string
	if due {
		ids = make([]string, 0, len(c.state.Factory.Items))
		for _, item := range c.state.Factory.Items {
			ids = append(ids, item.ID)
		}
	}
	c.mu.Unlock()
	if !due {
		return false
	}

	timelines := make(map[string]contract.FactoryTimeline, len(ids))
	for _, id := range ids {
		var timeline contract.FactoryTimeline
		status, _, err := c.factoryGet(ctx, fmt.Sprintf(factoryTimelinePath, url.PathEscape(id)), "", &timeline)
		if err != nil {
			// A failed read leaves the spans held before it in place and names
			// why, as the details' own reads do.
			if c.setFactoryError(err) {
				c.fire()
			}
			return false
		}
		if status == http.StatusNotFound {
			// An item the bridge's journal does not hold has no spans to draw,
			// which is not a failure: its row is drawn empty.
			continue
		}
		timelines[id] = timeline
	}

	c.mu.Lock()
	c.factoryTimelinesAt = c.now()
	c.mu.Unlock()
	return c.setFactoryTimelines(timelines)
}

// factoryGet reads one factory route. It answers the status, the validator the
// answer carried, and any error. A 304 and a 404 are answers, not errors: the
// caller decides what they mean.
func (c *Client) factoryGet(ctx context.Context, path, etag string, out any) (status int, next string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.transport.BaseURL+path, nil)
	if err != nil {
		return 0, "", fmt.Errorf("fleet request: %w", err)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("fleet read %s: %w", path, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified, http.StatusNotFound:
		return resp.StatusCode, "", nil
	case http.StatusOK:
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, "", fmt.Errorf("fleet read %s: %w", path, err)
		}
		return resp.StatusCode, resp.Header.Get("ETag"), nil
	default:
		return resp.StatusCode, "", &statusError{
			msg: fmt.Sprintf("fleet read %s: %s: %s", path, resp.Status, responseDetail(resp)),
		}
	}
}

// setFactoryItems installs a summary read and the validator that came with it,
// and reports whether anything the Floor draws changed. A landed read clears
// the last read's error.
func (c *Client) setFactoryItems(items []contract.FactoryItemSummary, etag string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.factoryETag = etag

	f := &c.state.Factory
	if f.Loaded && !f.Absent && f.Err == "" && reflect.DeepEqual(f.Items, items) {
		return false
	}
	f.Items, f.Loaded, f.Absent, f.Err = items, true, false, ""
	return true
}

// setFactoryAbsent records that this host serves no factory. It is an answer
// about the host, so the state says so rather than showing a failure.
func (c *Client) setFactoryAbsent() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.factoryETag = ""
	c.factoryDetailsAt = time.Time{}

	f := &c.state.Factory
	changed := !f.Absent || !f.Loaded || f.Err != "" ||
		f.Items != nil || f.Statuses != nil || f.Health != nil || f.Queue != nil ||
		f.Timelines != nil
	*f = acpclient.FactoryState{Absent: true, Loaded: true}
	return changed
}

// setFactoryStatuses replaces the derived statuses, keeping a nil map nil.
func (c *Client) setFactoryStatuses(statuses map[string]contract.FactoryItemStatus) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reflect.DeepEqual(c.state.Factory.Statuses, statuses) {
		return false
	}
	c.state.Factory.Statuses = statuses
	return true
}

// setFactoryHealth replaces the health line, or clears it when the bridge does
// not say.
func (c *Client) setFactoryHealth(health *contract.FactoryHealth) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reflect.DeepEqual(c.state.Factory.Health, health) {
		return false
	}
	c.state.Factory.Health = health
	return true
}

// setFactoryQueue replaces the queue.
func (c *Client) setFactoryQueue(queue *contract.FactoryQueueStatus) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reflect.DeepEqual(c.state.Factory.Queue, queue) {
		return false
	}
	c.state.Factory.Queue = queue
	return true
}

// setFactoryTimelines replaces the held spans: one entry per item the read
// answered. Items the read did not answer drop their row's spans, so a list that
// lost an item does not keep drawing it.
func (c *Client) setFactoryTimelines(timelines map[string]contract.FactoryTimeline) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reflect.DeepEqual(c.state.Factory.Timelines, timelines) {
		return false
	}
	c.state.Factory.Timelines = timelines
	return true
}

// setFactoryError records why the last poll failed, and reports whether the
// message is new: a failure that repeats is not news.
func (c *Client) setFactoryError(err error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Factory.Err == err.Error() {
		return false
	}
	c.state.Factory.Err = err.Error()
	return true
}

// clearFactoryError drops the last read's error, and reports whether there was
// one to drop.
func (c *Client) clearFactoryError() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.Factory.Err == "" {
		return false
	}
	c.state.Factory.Err = ""
	return true
}

// FactoryItem is one work item in full, with the routing the bridge derived for
// it.
func (c *Client) FactoryItem(ctx context.Context, id string) (acpclient.FactoryItemView, error) {
	var out acpclient.FactoryItemView
	err := c.getAction(ctx, "/api/factory/items/"+url.PathEscape(id), &out)
	return out, err
}

// FactoryCommand sends one command to a work item and answers the item as the
// bridge left it. A refusal is the bridge's own sentence, and either way the
// factory is read again at once rather than at the next tick: a refusal is
// usually this client's read having moved on, and the read is what says so.
func (c *Client) FactoryCommand(ctx context.Context, id string, cmd contract.FactoryCommand) (contract.FactoryItem, error) {
	var out struct {
		Item contract.FactoryItem `json:"item"`
	}
	err := c.post(ctx, "/api/factory/items/"+url.PathEscape(id)+"/commands", cmd, &out)
	c.nudgeFactory()
	return out.Item, err
}
