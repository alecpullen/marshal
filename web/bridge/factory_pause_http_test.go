package bridge

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The pause control's HTTP surface: POST /api/factory/pause halts the host's
// factory and POST /api/factory/resume releases it. Both are an unconditional
// durable write — the switch is a decision, not an edit of a record a client
// read first — and both answer the same FactoryHostSettingsState a GET does.
//
// A pause is a host fact and is audited in the fleet's log, never in an item's
// journal; a repeat of the same request records nothing, so the line that
// mattered is not buried under retries.

// pauseRoute posts one raw body to a pause route, so a case can send JSON a
// typed body could not express.
func pauseRoute(t *testing.T, f *factoryDefaultsFixture, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := testJSONRequest(http.MethodPost, path, body)
	for k, v := range f.headers() {
		req.Header.Set(k, v)
	}
	f.srv.ServeHTTP(rec, req)
	return rec
}

// TestFactoryPauseHTTPAnswersTheState: a pause answers 200 with the settings
// state a GET returns, naming who set it, when, and why, beside the ETag of the
// bytes on disk.
func TestFactoryPauseHTTPAnswersTheState(t *testing.T) {
	f := newFactoryDefaultsFixture(t)

	rec := pauseRoute(t, f, "/api/factory/pause", `{"by":"alec","reason":"investigating the disk"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause: status %d, body %s", rec.Code, rec.Body.String())
	}
	var state FactoryHostSettingsState
	decodeBody(t, rec, &state)
	if !state.Settings.Paused {
		t.Fatalf("settings = %+v, want it paused", state.Settings)
	}
	if state.Settings.PausedBy != "alec" || state.Settings.PausedReason != "investigating the disk" {
		t.Fatalf("pause = %+v, want the person and the reason the call named", state.Settings)
	}
	if strings.TrimSpace(state.Settings.PausedAt) == "" {
		t.Fatal("the pause records no time")
	}
	if tag := rec.Header().Get("ETag"); tag == "" || strings.Trim(strings.TrimSpace(tag), `"`) != state.ETag {
		t.Fatalf("ETag header = %q, want the answer's own %q", tag, state.ETag)
	}

	// A GET of the settings reports the same durable record, so the routes cannot
	// disagree about whether the factory is paused.
	read := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	if read.Code != http.StatusOK {
		t.Fatalf("host settings: status %d, body %s", read.Code, read.Body.String())
	}
	var readState FactoryHostSettingsState
	decodeBody(t, read, &readState)
	if !readState.Settings.Paused || readState.Settings.PausedBy != "alec" {
		t.Fatalf("the settings read %+v, want the pause the route just wrote", readState.Settings)
	}
}

// pauseAuditEvents counts the audit lines of one event kind, so "one line for
// one decision" is a count and not an impression.
func pauseAuditEvents(t *testing.T, f *factoryDefaultsFixture, event string) int {
	t.Helper()
	if f.fleet.audit == nil {
		t.Fatal("the fixture has no audit log")
	}
	events, err := f.fleet.audit.Tail(64)
	if err != nil {
		t.Fatalf("read the audit log: %v", err)
	}
	count := 0
	for _, e := range events {
		if e.Event == event {
			count++
		}
	}
	return count
}

// TestFactoryPauseHTTPIsIdempotent: pausing a paused host succeeds and answers
// the same state, and the repeat records no second audit line — the switch is a
// state, not a running count of requests.
func TestFactoryPauseHTTPIsIdempotent(t *testing.T) {
	f := newFactoryDefaultsFixture(t)

	first := pauseRoute(t, f, "/api/factory/pause", `{"by":"alec","reason":"investigating the disk"}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first pause: status %d, body %s", first.Code, first.Body.String())
	}
	var once FactoryHostSettingsState
	decodeBody(t, first, &once)

	second := pauseRoute(t, f, "/api/factory/pause", `{"by":"alec","reason":"investigating the disk"}`)
	if second.Code != http.StatusOK {
		t.Fatalf("second pause: status %d, body %s", second.Code, second.Body.String())
	}
	var twice FactoryHostSettingsState
	decodeBody(t, second, &twice)
	if !twice.Settings.Paused || twice.Settings.PausedBy != once.Settings.PausedBy || twice.Settings.PausedReason != once.Settings.PausedReason {
		t.Fatalf("the second pause answered %+v, want the first's %+v", twice.Settings, once.Settings)
	}
	if got := pauseAuditEvents(t, f, "factory_pause"); got != 1 {
		t.Fatalf("two pauses recorded %d audit lines, want one", got)
	}
}

// TestFactoryResumeHTTPClearsThePause: a resume answers 200 with the pause
// cleared and its companions emptied, and it is audited once. A resume of a host
// that is not paused succeeds and records nothing, because nothing changed.
func TestFactoryResumeHTTPClearsThePause(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	if rec := pauseRoute(t, f, "/api/factory/pause", `{"by":"alec","reason":"holding the line"}`); rec.Code != http.StatusOK {
		t.Fatalf("pause: status %d, body %s", rec.Code, rec.Body.String())
	}

	rec := pauseRoute(t, f, "/api/factory/resume", `{"reason":"the disk is fine"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume: status %d, body %s", rec.Code, rec.Body.String())
	}
	var state FactoryHostSettingsState
	decodeBody(t, rec, &state)
	if state.Settings.Paused {
		t.Fatalf("settings = %+v, want it resumed", state.Settings)
	}
	if state.Settings.PausedAt != "" || state.Settings.PausedBy != "" || state.Settings.PausedReason != "" {
		t.Fatalf("a resume left the pause's companions: %+v", state.Settings)
	}
	if got := pauseAuditEvents(t, f, "factory_resume"); got != 1 {
		t.Fatalf("the resume recorded %d audit lines, want one", got)
	}

	// Resuming a host that is not paused changes nothing and records nothing.
	if rec := pauseRoute(t, f, "/api/factory/resume", `{"reason":"again"}`); rec.Code != http.StatusOK {
		t.Fatalf("second resume: status %d, body %s", rec.Code, rec.Body.String())
	}
	if got := pauseAuditEvents(t, f, "factory_resume"); got != 1 {
		t.Fatalf("a repeat resume recorded %d audit lines, want one", got)
	}
}

// TestFactoryPauseHTTPDecodesStrictly: the body is decoded strictly, so a
// misspelled field and a second JSON document are both refused as malformed
// input rather than quietly ignored.
func TestFactoryPauseHTTPDecodesStrictly(t *testing.T) {
	f := newFactoryDefaultsFixture(t)

	for name, tc := range map[string]struct {
		path string
		body string
	}{
		"unknown field": {"/api/factory/pause", `{"reason":"hold","operators":["alec"]}`},
		"trailing JSON": {"/api/factory/pause", `{"reason":"hold"}{}`},
		"resume unknown": {"/api/factory/resume",
			`{"reason":"ok","extra":true}`},
	} {
		t.Run(name, func(t *testing.T) {
			rec := pauseRoute(t, f, tc.path, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body.String())
			}
			if code := routesRefusal(t, rec); code != "invalid_input" {
				t.Fatalf("code = %q, want invalid_input", code)
			}
		})
	}

	// None of the refused requests paused the host.
	read := doReq(t, f.srv, http.MethodGet, "/api/factory/host-settings", nil, f.headers())
	var state FactoryHostSettingsState
	decodeBody(t, read, &state)
	if state.Settings.Paused {
		t.Fatalf("a malformed request paused the host: %+v", state.Settings)
	}
}
