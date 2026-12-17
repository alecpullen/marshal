package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestHostSettingsChangeIsRecordedWithItsFields is task 4's first proof: a
// host-settings PUT changing lanes and disk floor leaves one record whose
// summary names the host settings and whose changes carry both fields with
// their new values.
func TestHostSettingsChangeIsRecordedWithItsFields(t *testing.T) {
	f := testFleet(t)
	f.audit = NewAuditLog(t.TempDir())
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	controller := NewFactoryController(store, nil, nil)
	s := NewServer(f, NewFactoryAPI(store, controller, f))

	raw, err := json.Marshal(map[string]any{"lanes": 16, "diskFloor": "50%"})
	if err != nil {
		t.Fatal(err)
	}
	req := testRequest(http.MethodPut, "/api/factory/host-settings", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.SocketHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("host settings: status %d, body %s", rec.Code, rec.Body)
	}

	got := records(t, f.audit)
	if len(got) != 1 {
		t.Fatalf("one host-settings change left %d records, want 1: %+v", len(got), got)
	}
	r := got[0]
	if r.Route != "PUT /api/factory/host-settings" {
		t.Fatalf("route = %q, want PUT /api/factory/host-settings", r.Route)
	}
	if r.Summary != "changed the factory's host settings" {
		t.Fatalf("summary = %q, want the host settings' fragment", r.Summary)
	}
	if r.Actor != (Actor{Kind: ActorOwner}) {
		t.Fatalf("actor = %+v, want the owner on the socket", r.Actor)
	}
	values := map[string]string{}
	for _, change := range r.Changes {
		if change.Value == nil {
			t.Errorf("%q carries no value, want one: it is on the allowlist", change.Field)
			continue
		}
		values[change.Field] = *change.Value
	}
	if len(values) != 2 || values["lanes"] != "16" || values["diskFloor"] != "50%" {
		t.Fatalf("changes = %+v, want lanes=16 and diskFloor=50%% with no unchanged field", r.Changes)
	}
}

// TestDestinationsChangeNamesFieldsWithNoValues is task 4's second proof: a
// destinations PUT reads back the field names and no values, because no
// destination field is on the allowlist.
func TestDestinationsChangeNamesFieldsWithNoValues(t *testing.T) {
	f := testFleet(t)
	f.audit = NewAuditLog(t.TempDir())
	s := NewServer(f)

	rec := doReq(t, s, http.MethodPut, "/api/operator/destinations?requestId=dest-1", map[string]any{
		"kind": "item", "id": "w-1", "project": "/p", "title": "Fix tests",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("destinations: status %d, body %s", rec.Code, rec.Body)
	}

	got := records(t, f.audit)
	if len(got) != 1 {
		t.Fatalf("one destinations change left %d records, want 1: %+v", len(got), got)
	}
	r := got[0]
	if r.Route != "PUT /api/operator/destinations" {
		t.Fatalf("route = %q, want PUT /api/operator/destinations", r.Route)
	}
	if r.Summary != "remembered a destination" {
		t.Fatalf("summary = %q, want the destinations fragment", r.Summary)
	}
	want := []string{"id", "kind", "project", "title"}
	if len(r.Changes) != len(want) {
		t.Fatalf("changes = %+v, want the fields %v with no values", r.Changes, want)
	}
	for i, field := range want {
		if r.Changes[i].Field != field {
			t.Fatalf("change %d names %q, want %q (all: %+v)", i, r.Changes[i].Field, field, r.Changes)
		}
		if r.Changes[i].Value != nil {
			t.Fatalf("%q carries a value (%q), want named only", field, *r.Changes[i].Value)
		}
	}
}
