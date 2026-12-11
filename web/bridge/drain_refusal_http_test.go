package bridge

// This file pins the HTTP boundary's answer for a drain refusal.
//
// A refused start — a spawn, an attach, a project child — is decided before its
// first side effect: nothing was built, published or persisted, and the same
// request succeeds once the drain settles. So the route answers it as a
// retryable unavailability rather than a gateway fault, with the code an owner
// answers the same decision with (acpwire.CodeDraining, repeated in intake.go
// because web/ may not import it). Every other failure keeps the status it had.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestDrainRefusalHTTP drives the refusal through the route a Studio client
// calls, and pins the mapping writeErr applies to it.
func TestDrainRefusalHTTP(t *testing.T) {
	t.Run("a refused spawn answers 503 with a retry", func(t *testing.T) {
		x := newDrainOwnerFixture(t)
		root := t.TempDir()
		if err := x.f.ws.AddProject(root); err != nil {
			t.Fatal(err)
		}
		srv := NewServer(x.f)
		body := map[string]any{"project": root, "prompt": "Fix the login redirect"}

		// The gate is open and its account answers no reservation: the child this
		// start would run on cannot be accounted for, so the start is refused
		// before anything is created. The caller keeps its draft and retries the
		// same request.
		x.refuseReservations.Store(true)
		rec := doReq(t, srv, http.MethodPost, "/api/agents", body, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("a refused spawn answered %d %s, want 503", rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Retry-After"); got == "" {
			t.Fatal("a refused spawn answered no Retry-After")
		}
		var doc map[string]any
		decodeBody(t, rec, &doc)
		if doc["code"] != intakeCodeDraining {
			t.Fatalf("a refused spawn answered code %v, want %q", doc["code"], intakeCodeDraining)
		}
		if agents := agentsOf(x.f, root); len(agents) != 0 {
			t.Fatalf("a refused spawn left %d agent(s) behind", len(agents))
		}

		// The same request starts once the account can reserve again.
		x.refuseReservations.Store(false)
		rec = doReq(t, srv, http.MethodPost, "/api/agents", body, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("the retried spawn answered %d %s, want it created", rec.Code, rec.Body)
		}
	})

	t.Run("an unrelated failure keeps its status", func(t *testing.T) {
		rec := httptest.NewRecorder()
		writeErr(rec, errors.New("the child answered nonsense"))
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("an unrelated error answered %d, want 502", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "" {
			t.Fatalf("an unrelated error answered Retry-After %q", got)
		}

		rec = httptest.NewRecorder()
		writeErr(rec, fmt.Errorf("%w: gone", ErrUnknownAgent))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("an unknown agent answered %d, want 404", rec.Code)
		}
	})

	t.Run("the sentinel alone is a retryable refusal too", func(t *testing.T) {
		// A caller that unwraps the typed refusal and keeps only the sentinel
		// still answers the same decision the same way.
		rec := httptest.NewRecorder()
		writeErr(rec, fmt.Errorf("%w: a %s was deferred", ErrIntakeDraining, intakeSurfaceSubmission))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("a deferred submission answered %d, want 503", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got == "" {
			t.Fatal("a deferred submission answered no Retry-After")
		}
		var doc map[string]string
		decodeBody(t, rec, &doc)
		if doc["code"] != intakeCodeDraining {
			t.Fatalf("a deferred submission answered code %q, want %q", doc["code"], intakeCodeDraining)
		}
	})
}
