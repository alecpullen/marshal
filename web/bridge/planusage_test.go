package bridge

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// usageReading is one provider's answer as an agent sends it.
func usageReading(provider, observedAt string, used float64) map[string]any {
	return map[string]any{
		"provider":   provider,
		"plan":       "plus",
		"windows":    []map[string]any{{"label": "5 hours", "used": used}},
		"observedAt": observedAt,
		"source":     "response",
	}
}

// usageFleet is a fleet whose control agent is the returned fake, with its
// clock pinned so a reading's age is what the test says it is.
func planUsageFleet(t *testing.T, now *time.Time) (*Server, *Fleet, *fakeAgent) {
	t.Helper()
	s, f, agent := libraryServer(t)
	f.clock = func() time.Time { return *now }
	return s, f, agent
}

func TestModelsUsageAnswersTheControlAgentsReadings(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Providers []struct {
			Provider   string `json:"provider"`
			Plan       string `json:"plan"`
			AgeSeconds int64  `json:"ageSeconds"`
			Source     string `json:"source"`
			Windows    []struct {
				Label string  `json:"label"`
				Used  float64 `json:"used"`
			} `json:"windows"`
		} `json:"providers"`
	}
	decodeBody(t, rec, &got)
	if len(got.Providers) != 1 {
		t.Fatalf("providers = %+v, want one", got.Providers)
	}
	entry := got.Providers[0]
	if entry.Provider != "codex" || entry.Plan != "plus" || entry.Source != "response" {
		t.Errorf("entry = %+v, want the codex reading", entry)
	}
	if entry.AgeSeconds != 60 {
		t.Errorf("ageSeconds = %d, want 60", entry.AgeSeconds)
	}
	if len(entry.Windows) != 1 || entry.Windows[0].Used != 0.5 {
		t.Errorf("windows = %+v, want the 5-hour window at 0.5", entry.Windows)
	}
}

// TestModelsUsageAsksOnceAMinute pins decision 3: whoever asks, a host's agents
// are asked no more than once a minute, so a Studio tab polling the route does
// not spend a provider's own limit.
func TestModelsUsageAsksOnceAMinute(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}

	for i := 0; i < 3; i++ {
		if rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil); rec.Code != http.StatusOK {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if calls := agent.calls("config/provider_usage"); len(calls) != 1 {
		t.Fatalf("config/provider_usage sent %d times, want 1", len(calls))
	}

	// A minute later the holdings are stale and the agents are asked again.
	now = now.Add(planUsageInterval)
	if rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("after the minute: %d %s", rec.Code, rec.Body.String())
	}
	if calls := agent.calls("config/provider_usage"); len(calls) != 2 {
		t.Fatalf("config/provider_usage sent %d times, want 2", len(calls))
	}
}

// TestModelsUsageWithoutTheMethodAnswersAnEmptyList pins decision 4's tolerance:
// an agent that does not answer config/provider_usage at all is not an error,
// it simply has nothing to report.
func TestModelsUsageWithoutTheMethodAnswersAnEmptyList(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, agent := planUsageFleet(t, &now)
	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/provider_usage" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Providers []json.RawMessage `json:"providers"`
	}
	decodeBody(t, rec, &got)
	if len(got.Providers) != 0 {
		t.Fatalf("providers = %s, want an empty list", rec.Body.String())
	}
}

// TestModelsUsageKeepsTheLastGoodReadingOnFailure pins decision 4's error
// answer: a call that fails keeps the reading it last succeeded with, and says
// what went wrong beside it.
func TestModelsUsageKeepsTheLastGoodReadingOnFailure(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}
	if rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("first answer: %d %s", rec.Code, rec.Body.String())
	}

	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/provider_usage" {
			return nil, &rpcError{Code: -32603, Message: "the endpoint answered 503"}, true
		}
		return nil, nil, false
	}
	now = now.Add(planUsageInterval)
	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	var got struct {
		Providers []struct {
			Provider   string `json:"provider"`
			AgeSeconds int64  `json:"ageSeconds"`
			Error      string `json:"error"`
			Windows    []struct {
				Used float64 `json:"used"`
			} `json:"windows"`
		} `json:"providers"`
	}
	decodeBody(t, rec, &got)
	if len(got.Providers) != 1 || got.Providers[0].Provider != "codex" {
		t.Fatalf("providers = %+v, want the codex reading kept", got.Providers)
	}
	entry := got.Providers[0]
	if entry.Error == "" {
		t.Error("the failed call left no error beside the last good reading")
	}
	if len(entry.Windows) != 1 || entry.Windows[0].Used != 0.5 {
		t.Errorf("windows = %+v, want the last good reading", entry.Windows)
	}
	if entry.AgeSeconds <= 60 {
		t.Errorf("ageSeconds = %d, want the reading to have aged", entry.AgeSeconds)
	}
}
