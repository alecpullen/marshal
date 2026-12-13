package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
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

// usageChildFleet is a fleet whose control agent and one running project child
// are fakes the test answers for, with a session tracked on the child.
func usageChildFleet(t *testing.T, now *time.Time) (*Server, *Fleet, *fakeAgent, *fakeAgent) {
	t.Helper()
	ctl := newFakeAgent()
	f := ctlFleet(t, ctl)
	f.clock = func() time.Time { return *now }
	child := newFakeAgent()
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{Transport: child}, nil
	}
	root := t.TempDir()
	pc, err := f.projectChildFor(context.Background(), root)
	if err != nil {
		t.Fatalf("projectChildFor: %v", err)
	}
	pc.reg.TrackFleet("s-child", AgentPath(root))
	return NewServer(f), f, ctl, child
}

// TestModelsUsageMergesACodexAChildAndAnOllamaTheControlAgent pins decision 2:
// a reading a project child's sessions saw and one the control agent polled
// both reach the Studio, and the child never polls — its call carries noPoll.
func TestModelsUsageMergesACodexAChildAndAnOllamaTheControlAgent(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("ollama-cloud", "2026-12-13T10:04:00Z", 0.2)},
	}
	child.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:30Z", 0.5)},
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	var got struct {
		Providers []struct {
			Provider string `json:"provider"`
		} `json:"providers"`
	}
	decodeBody(t, rec, &got)
	if len(got.Providers) != 2 {
		t.Fatalf("providers = %+v, want the child's codex and the control's ollama", got.Providers)
	}
	if got.Providers[0].Provider != "codex" || got.Providers[1].Provider != "ollama-cloud" {
		t.Fatalf("order = %+v, want codex then ollama-cloud", got.Providers)
	}
	calls := child.calls("config/provider_usage")
	if len(calls) != 1 || !strings.Contains(calls[0], `"noPoll":true`) {
		t.Fatalf("child calls = %v, want one asking from responses alone", calls)
	}
}

// TestModelsUsageNewerReadingWins pins decision 1: of two readings for one
// provider, the one observed later is the answer, whichever agent reported it.
func TestModelsUsageNewerReadingWins(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:30Z", 0.5)},
	}
	child.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:00:00Z", 0.1)},
	}

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	var got struct {
		Providers []struct {
			Windows []struct {
				Used float64 `json:"used"`
			} `json:"windows"`
		} `json:"providers"`
	}
	decodeBody(t, rec, &got)
	if len(got.Providers) != 1 {
		t.Fatalf("providers = %+v, want one", got.Providers)
	}
	if used := got.Providers[0].Windows[0].Used; used != 0.5 {
		t.Fatalf("used = %v, want the later reading's 0.5", used)
	}
}

// TestModelsUsageSkipsAStoppedChild pins task 2: a child that is not running is
// not called, because no session of its can have seen a response.
func TestModelsUsageSkipsAStoppedChild(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, f, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("ollama-cloud", "2026-12-13T10:04:00Z", 0.2)},
	}
	f.projMu.Lock()
	for _, pc := range f.projects {
		pc.stop()
	}
	f.projMu.Unlock()

	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	if calls := child.calls("config/provider_usage"); len(calls) != 0 {
		t.Fatalf("a stopped child was asked %d times, want 0", len(calls))
	}
}

// TestRefreshPlanUsageInsideTheMinuteDoesNothing pins decision 3's second
// caller: the factory's refresh and the route share one ask a minute.
func TestRefreshPlanUsageInsideTheMinuteDoesNothing(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{"providers": []map[string]any{}}

	f.RefreshPlanUsage(context.Background())
	f.RefreshPlanUsage(context.Background())
	if calls := agent.calls("config/provider_usage"); len(calls) != 1 {
		t.Fatalf("config/provider_usage sent %d times, want 1", len(calls))
	}
}

// TestPlanUsageReadingReportsStaleness pins decision 5: the factory is told
// whether the reading it is handed is fresh, so a stale one never makes it wait
// on a reset that already happened.
func TestPlanUsageReadingReportsStaleness(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}
	f.RefreshPlanUsage(context.Background())

	if _, fresh := f.PlanUsageReading("codex"); !fresh {
		t.Fatal("a reading a minute old was reported as stale")
	}
	if _, fresh := f.PlanUsageReading("ghost"); fresh {
		t.Fatal("a provider with no reading was reported as fresh")
	}

	now = now.Add(planUsageFresh)
	if _, fresh := f.PlanUsageReading("codex"); fresh {
		t.Fatalf("a reading %v old was reported as fresh", planUsageFresh)
	}
}

// usageErrors asks the route and returns the error each provider's entry
// carries, by provider name.
func usageErrors(t *testing.T, s *Server) map[string]string {
	t.Helper()
	rec := doReq(t, s, http.MethodGet, "/api/models/usage", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Providers []struct {
			Provider string `json:"provider"`
			Error    string `json:"error"`
		} `json:"providers"`
	}
	decodeBody(t, rec, &got)
	out := make(map[string]string, len(got.Providers))
	for _, entry := range got.Providers {
		out[entry.Provider] = entry.Error
	}
	return out
}

// TestModelsUsageClearsTheErrorOnASuccessfulReAnswer pins decision 4's "the
// last error if the newest attempt failed": when the agent that supplied a
// reading answers cleanly with the same reading — the ordinary case for a
// response reader on an idle child, whose reading does not advance between
// responses — the failure is no longer the newest attempt, and its sentence
// goes. Without this a single transient ask marks a healthy reading for good.
func TestModelsUsageClearsTheErrorOnASuccessfulReAnswer(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}
	if err := usageErrors(t, s)["codex"]; err != "" {
		t.Fatalf("the first answer reported %q, want no error", err)
	}

	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/provider_usage" {
			return nil, &rpcError{Code: -32603, Message: "the endpoint answered 503"}, true
		}
		return nil, nil, false
	}
	now = now.Add(planUsageInterval)
	if err := usageErrors(t, s)["codex"]; err == "" {
		t.Fatal("the failed ask reported no error beside the reading it kept")
	}

	// The agent answers again, cleanly, with the reading it already had.
	agent.handler = nil
	now = now.Add(planUsageInterval)
	if err := usageErrors(t, s)["codex"]; err != "" {
		t.Fatalf("a successful re-answer still reported %q", err)
	}
}

// TestModelsUsageChildsMethodNotFoundIsNotAFailure pins the plan's tolerance
// for an agent without the method on both paths: a project child that does not
// answer config/provider_usage has nothing to report, exactly as the control
// agent does not, rather than a failure recorded against the reading it
// supplied earlier.
func TestModelsUsageChildsMethodNotFoundIsNotAFailure(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	s, _, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{"providers": []map[string]any{}}
	child.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}
	if err := usageErrors(t, s)["codex"]; err != "" {
		t.Fatalf("the first answer reported %q, want no error", err)
	}

	child.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/provider_usage" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	now = now.Add(planUsageInterval)
	if err := usageErrors(t, s)["codex"]; err != "" {
		t.Fatalf("a child's method-not-found reply recorded %q", err)
	}
}

// TestAskPlanUsageTreatsCancellationAsNoNews pins the route's politeness: the
// refresh runs on the HTTP request's context, so a Studio tab that closes
// mid-ask cancels it. That is not a failure of the provider whose reading is
// held, and recording it would leave "context canceled" beside a good reading.
func TestAskPlanUsageTreatsCancellationAsNoNews(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}
	f.RefreshPlanUsage(context.Background())

	f.askPlanUsage(context.Background(), planUsageControl, func(context.Context) (json.RawMessage, error) {
		return nil, fmt.Errorf("bridge: request: %w", context.Canceled)
	})
	reading, _ := f.PlanUsageReading("codex")
	if reading.Error != "" {
		t.Fatalf("a canceled ask recorded %q against the reading", reading.Error)
	}
}
