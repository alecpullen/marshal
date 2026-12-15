package acp

import (
	"context"
	"errors"
	"sync"
)

// askHub carries a listening agent's outbound permission and question asks
// across connections. A turn outlives the connection that sent its prompt, so
// an ask it is waiting on outlives that connection too: the ask stays pending
// here, and the next connection is asked again, with a new JSON-RPC request id
// and the same session and tool-call identity. The first answer on any
// connection settles the original wait (fast restart, R2).
//
// A stdio agent has no hub: its connection is its life, so an ask that
// connection cannot answer fails with it, exactly as it always has.
type askHub struct {
	mu   sync.Mutex
	conn *Server
	// changed is closed and replaced whenever conn changes, so a waiter wakes
	// on the connection it was told about rather than on every change.
	changed chan struct{}
}

func newAskHub() *askHub { return &askHub{changed: make(chan struct{})} }

// attach makes srv the connection asks are sent on.
func (h *askHub) attach(srv *Server) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.conn = srv
	h.broadcastLocked()
	h.mu.Unlock()
}

// detach ends srv's turn as the ask connection. A waiter whose ask was sent on
// it keeps the ask pending and will be woken to send it on the next one.
func (h *askHub) detach(srv *Server) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.conn == srv {
		h.conn = nil
		h.broadcastLocked()
	}
	h.mu.Unlock()
}

// broadcastLocked wakes every waiter. The caller holds h.mu.
func (h *askHub) broadcastLocked() {
	close(h.changed)
	h.changed = make(chan struct{})
}

// request sends one ask and returns its answer, keeping the ask pending while
// no connection can answer it. A connection that closes with the ask in flight
// does not fail it: the next connection is asked instead. Any other error —
// the client's own refusal, or the caller's context ending, which is how a
// session cancel drains a held ask — is returned as it always was.
func (h *askHub) request(ctx context.Context, method string, params any, out any) error {
	for {
		h.mu.Lock()
		conn, changed := h.conn, h.changed
		h.mu.Unlock()

		if conn != nil {
			err := conn.Request(ctx, method, params, out)
			if err == nil {
				return nil
			}
			if !errors.Is(err, ErrConnectionClosed) {
				return err
			}
			// The connection went away with the ask pending. Wait for the
			// next one before asking again, so the retry is driven by an
			// attach rather than by the failure itself.
			select {
			case <-changed:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}

		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// hubPermissionClient is the production PermissionClient on a listening agent:
// every ask goes through the host's hub, so a connection closing mid-ask does
// not answer it.
type hubPermissionClient struct{ hub *askHub }

func (c *hubPermissionClient) RequestPermission(ctx context.Context, req PermissionRequest) (PermissionDecision, error) {
	var decision PermissionDecision
	if err := c.hub.request(ctx, "session/request_permission", req, &decision); err != nil {
		return PermissionDecision{}, err
	}
	return decision, nil
}

// hubQuestionClient is the question half of the same arrangement.
type hubQuestionClient struct{ hub *askHub }

func (c *hubQuestionClient) RequestQuestion(ctx context.Context, req QuestionRequest) (QuestionResponse, error) {
	var resp QuestionResponse
	if err := c.hub.request(ctx, "session/request_question", req, &resp); err != nil {
		return QuestionResponse{}, err
	}
	return resp, nil
}
