package bridge

import (
	"net/http"
	"testing"
)

// TestAStudioActionRecordsThePersonTheProxyNamed is Task 2's whole point: the
// Studio's own mutations used to be journalled with no attribution at all, and
// now an item's history says who discarded it (who-did-what D2, D3).
func TestAStudioActionRecordsThePersonTheProxyNamed(t *testing.T) {
	const header = "X-authentik-username"
	fx := newFactoryMCPFixture(t, fullGrant())
	// A unix web listener is one the identity header can be trusted on, so the
	// name in the header is the name the journal records.
	fx.srv.SetWebIdentity(WebIdentity{Network: "unix", Header: header})

	item := fx.created(t, fx.handoff("create-actor-1"))
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/discard", FactoryDiscardRequest{
		RequestID: "discard-actor-1",
		Items:     []FactoryDiscardItem{{ID: item.ID, ExpectedVersion: item.Version}},
	}, map[string]string{header: "alice"})
	if rec.Code != http.StatusOK {
		t.Fatalf("discard: status %d, body %s", rec.Code, rec.Body.String())
	}

	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatalf("read the discarded item: %v", err)
	}
	var discarded bool
	for _, event := range saved.History {
		if event.Kind != "discarded" {
			continue
		}
		discarded = true
		if event.Provenance == nil || event.Provenance.Actor == nil {
			t.Fatalf("the discard names nobody: %+v", event)
		}
		if got := *event.Provenance.Actor; got.Kind != ActorPerson || got.Name != "alice" {
			t.Fatalf("the discard is attributed to %+v, want person:alice", got)
		}
		// It is attribution, never authority: a Studio request is admitted by
		// nothing, so it claims no client and no action.
		if event.Provenance.ClientID != "" || event.Provenance.Action != "" {
			t.Fatalf("the Studio discard claims MCP authority: %+v", *event.Provenance)
		}
	}
	if !discarded {
		t.Fatalf("the discard journalled no event: %+v", saved.History)
	}
}

// TestAStudioActionOnAnUntrustedListenerIsUnidentified: a header the listener
// cannot believe is not believed, and the record says so rather than naming a
// person anyone could have claimed to be (D2).
func TestAStudioActionOnAnUntrustedListenerIsUnidentified(t *testing.T) {
	const header = "X-authentik-username"
	fx := newFactoryMCPFixture(t, fullGrant())
	// A loopback listener with no proxy secret trusts no identity header.
	fx.srv.SetWebIdentity(WebIdentity{Network: "tcp", Header: header})

	item := fx.created(t, fx.handoff("create-untrusted-1"))
	rec := doReq(t, fx.srv, http.MethodPost, "/api/factory/discard", FactoryDiscardRequest{
		RequestID: "discard-untrusted-1",
		Items:     []FactoryDiscardItem{{ID: item.ID, ExpectedVersion: item.Version}},
	}, map[string]string{header: "mallory"})
	if rec.Code != http.StatusOK {
		t.Fatalf("discard: status %d, body %s", rec.Code, rec.Body.String())
	}
	saved, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatalf("read the discarded item: %v", err)
	}
	for _, event := range saved.History {
		if event.Kind != "discarded" || event.Provenance == nil || event.Provenance.Actor == nil {
			continue
		}
		if got := *event.Provenance.Actor; got.Kind != ActorUnidentified || got.Name != "" {
			t.Fatalf("an untrusted header was believed: %+v", got)
		}
		return
	}
	t.Fatalf("the discard journalled no attributed event: %+v", saved.History)
}
