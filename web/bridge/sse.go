package bridge

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
)

// streamRequest derives a stream's request context from the service shutdown
// context. Cleanup unregisters the callback and cancels the derived context so
// no later shutdown reaches a request that has already finished.
func (s *Server) streamRequest(r *http.Request) (*http.Request, func()) {
	if s == nil || s.streamShutdown == nil {
		return r, func() {}
	}
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(s.streamShutdown, cancel)
	if s.streamShutdown.Err() != nil {
		// An already canceled service context must stop the stream now, not
		// after AfterFunc schedules its callback.
		cancel()
	}
	return r.WithContext(ctx), func() {
		stop()
		cancel()
	}
}

// ServeSSE streams one session's events as Server-Sent Events on
// GET /api/events?sessionId=.... On connect, retained events after the
// client's Last-Event-ID (header, or lastEventId query parameter) are
// replayed first; when that position has fallen out of the ring a
// synthetic replay_overflow event is sent so the SPA refetches state
// via the load endpoint. Live events follow. Idle connections receive
// comment heartbeats every HeartbeatInterval (default 25s).
func (l *EventLog) ServeSSE(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("sessionId")
	if sessionID == "" {
		http.Error(w, "bridge: sessionId query parameter is required", http.StatusBadRequest)
		return
	}
	l.ServeSSEKey(w, r, sessionID)
}

// ServeSSEKey streams one log key, including replay and live events.
func (l *EventLog) ServeSSEKey(w http.ResponseWriter, r *http.Request, key string) {
	l.serveSSEKey(w, r, key, false)
}

// ServeSSEKeyFromStart is ServeSSEKey for logs a client reads from the
// beginning, like a build log: a fresh connect replays every retained
// event before going live, where ServeSSEKey sends live events only.
func (l *EventLog) ServeSSEKeyFromStart(w http.ResponseWriter, r *http.Request, key string) {
	l.serveSSEKey(w, r, key, true)
}

func (l *EventLog) serveSSEKey(w http.ResponseWriter, r *http.Request, key string, fromStart bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "bridge: streaming unsupported", http.StatusInternalServerError)
		return
	}
	ctx := r.Context()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// Subscribe before the stream says it is open. The flush below is what tells
	// the client its request is answered, so an event appended after the client
	// has seen that must be able to reach it: subscribing afterwards leaves a
	// window in which the event goes to no subscriber and is lost to a client
	// that asked for no replay. Subscribing before the replay also keeps the
	// property that events appended during the replay land on the channel, with
	// IDs at or below the replayed window dropped as duplicates when drained.
	ch, unsub := l.Subscribe(key)
	defer unsub()
	if ctx.Err() != nil {
		return
	}
	w.WriteHeader(http.StatusOK)
	// A stream with nothing to say yet is silent until its first heartbeat, so
	// a freshly opened connection looks exactly like one that never answered: a
	// client counts a line as contact, and the fleet stream replays nothing to a
	// fresh client. One comment line says the stream is open.
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	afterID := lastEventID(r)
	var replay []Event
	var overflowed bool
	if fromStart && afterID == 0 {
		replay = l.Tail(key)
	} else {
		replay, overflowed = l.Replay(key, afterID)
	}
	if ctx.Err() != nil {
		return
	}
	if overflowed {
		writeSSE(w, Event{ID: 0, SessionID: key, Data: overflowNudgePayload})
	}
	lastID := afterID
	if overflowed {
		// The client's position is not one of this log's, so it says nothing
		// about which events are duplicates. Kept, a position ahead of the log
		// would drop every live event until the ids passed it.
		lastID = 0
	}
	for _, ev := range replay {
		if ctx.Err() != nil {
			return
		}
		writeSSE(w, ev)
		lastID = ev.ID
	}
	if ctx.Err() != nil {
		return
	}
	flusher.Flush()

	interval := l.HeartbeatInterval
	if interval <= 0 {
		interval = 25 * time.Second
	}
	hb := time.NewTicker(interval)
	defer hb.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			if ctx.Err() != nil {
				return
			}
			lastID = writeLive(w, ev, lastID)
			// Drain any buffered events before flushing, so a burst
			// costs one network flush instead of one per frame.
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-ch:
					if !ok {
						if ctx.Err() != nil {
							return
						}
						flusher.Flush()
						return
					}
					if ctx.Err() != nil {
						return
					}
					lastID = writeLive(w, ev, lastID)
				default:
					goto flushed
				}
			}
		flushed:
			if ctx.Err() != nil {
				return
			}
			flusher.Flush()
		case <-hb.C:
			if ctx.Err() != nil {
				return
			}
			fmt.Fprint(w, ": hb\n\n")
			flusher.Flush()
		}
	}
}

// lastEventID extracts the reconnect position from the Last-Event-ID
// header or the lastEventId query parameter. Zero means fresh connect.
func lastEventID(r *http.Request) int64 {
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("lastEventId")
	}
	n, _ := strconv.ParseInt(raw, 10, 64)
	return n
}

// writeLive writes one live event unless it duplicates the replayed
// window, and returns the updated last-seen id. Synthetic events
// (ID 0) do not advance the position.
func writeLive(w io.Writer, ev Event, lastID int64) int64 {
	if ev.ID != 0 && ev.ID <= lastID {
		return lastID // duplicate from the replay window
	}
	writeSSE(w, ev)
	if ev.ID != 0 {
		return ev.ID
	}
	return lastID
}

// writeSSE writes one event frame. Synthetic events (ID 0) omit the id
// line so a native EventSource client's lastEventId is not clobbered.
func writeSSE(w io.Writer, ev Event) {
	if ev.ID != 0 {
		fmt.Fprintf(w, "id: %d\n", ev.ID)
	}
	for _, line := range bytes.Split(ev.Data, []byte("\n")) {
		fmt.Fprintf(w, "data: %s\n", line)
	}
	fmt.Fprint(w, "\n")
}
