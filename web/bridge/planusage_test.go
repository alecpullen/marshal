package bridge

import (
	"context"
	"encoding/json"
	"fmt"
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

// planUsageFleet is a fleet whose control agent is the returned fake, with its
// clock pinned so a reading's age is what the test says it is.
func planUsageFleet(t *testing.T, now *time.Time) (*Server, *Fleet, *fakeAgent) {
	t.Helper()
	s, f, agent := libraryServer(t)
	f.clock = func() time.Time { return *now }
	return s, f, agent
}

func TestPlanUsageAnswersTheControlAgentsReadings(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}

	got := f.PlanUsage(context.Background())
	if len(got.Providers) != 1 {
		t.Fatalf("providers = %+v, want one", got.Providers)
	}
	entry := got.Providers[0]
	if entry.Provider != "codex" || entry.Plan != "plus" || entry.Source != "response" {
		t.Errorf("entry = %+v, want the codex reading", entry)
	}
	if entry.ObservedAt != "2026-12-13T10:04:00Z" {
		t.Errorf("observedAt = %q, want the agent's own time", entry.ObservedAt)
	}
	if len(entry.Windows) != 1 || entry.Windows[0].Used != 0.5 {
		t.Errorf("windows = %+v, want the 5-hour window at 0.5", entry.Windows)
	}
}

// TestPlanUsageWithoutTheMethodHasNoReading pins the bridge's tolerance: an
// agent that does not answer config/provider_usage at all has nothing to report.
func TestPlanUsageWithoutTheMethodHasNoReading(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, agent := planUsageFleet(t, &now)
	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/provider_usage" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}

	f.RefreshPlanUsage(context.Background())
	if got := f.PlanUsage(context.Background()); len(got.Providers) != 0 {
		t.Fatalf("providers = %+v, want an empty list", got.Providers)
	}
}

// TestRefreshPlanUsageInsideTheMinuteDoesNothing pins decision 3: the agent's
// one ask a minute per host is the rate limit, and the bridge keeps no cache
// beside it.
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

// TestPlanUsageMergesAChildAndTheControlAgent pins decision 2: a reading a
// project child's sessions saw and one the control agent polled both reach the
// Studio, and the child never polls — its call carries noPoll.
func TestPlanUsageMergesAChildAndTheControlAgent(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("ollama-cloud", "2026-12-13T10:04:00Z", 0.2)},
	}
	child.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:30Z", 0.5)},
	}

	got := f.PlanUsage(context.Background())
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

// TestPlanUsageNewerReadingWins pins decision 1: of two readings for one
// provider, the one observed later is the answer, whichever agent reported it.
func TestPlanUsageNewerReadingWins(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:30Z", 0.5)},
	}
	child.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:00:00Z", 0.1)},
	}

	got := f.PlanUsage(context.Background())
	if len(got.Providers) != 1 {
		t.Fatalf("providers = %+v, want one", got.Providers)
	}
	if used := got.Providers[0].Windows[0].Used; used != 0.5 {
		t.Fatalf("used = %v, want the later reading's 0.5", used)
	}
}

// TestPlanUsageSkipsAStoppedChild pins task 2: a child that is not running is
// not called, because no session of its can have seen a response.
func TestPlanUsageSkipsAStoppedChild(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, ctl, child := usageChildFleet(t, &now)
	ctl.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("ollama-cloud", "2026-12-13T10:04:00Z", 0.2)},
	}
	f.projMu.Lock()
	for _, pc := range f.projects {
		pc.stop()
	}
	f.projMu.Unlock()

	if got := f.PlanUsage(context.Background()); len(got.Providers) != 1 {
		t.Fatalf("providers = %+v, want the control agent's reading", got.Providers)
	}
	if calls := child.calls("config/provider_usage"); len(calls) != 0 {
		t.Fatalf("a stopped child was asked %d times, want 0", len(calls))
	}
}

// usageErrors returns the error each provider's entry carries, by provider name.
func usageErrors(t *testing.T, f *Fleet) map[string]string {
	t.Helper()
	got := f.PlanUsage(context.Background())
	out := make(map[string]string, len(got.Providers))
	for _, entry := range got.Providers {
		out[entry.Provider] = entry.Error
	}
	return out
}

// TestPlanUsageClearsTheErrorOnASuccessfulReAnswer pins decision 4's "the last
// error if the newest attempt failed": when the agent that supplied a reading
// answers cleanly with the same reading, the failure is no longer the newest
// attempt, and its sentence goes.
func TestPlanUsageClearsTheErrorOnASuccessfulReAnswer(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 5, 0, 0, time.UTC)
	_, f, agent := planUsageFleet(t, &now)
	agent.results["config/provider_usage"] = map[string]any{
		"providers": []map[string]any{usageReading("codex", "2026-12-13T10:04:00Z", 0.5)},
	}
	if err := usageErrors(t, f)["codex"]; err != "" {
		t.Fatalf("the first answer reported %q, want no error", err)
	}

	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/provider_usage" {
			return nil, &rpcError{Code: -32603, Message: "the endpoint answered 503"}, true
		}
		return nil, nil, false
	}
	now = now.Add(planUsageInterval)
	if err := usageErrors(t, f)["codex"]; err == "" {
		t.Fatal("the failed ask reported no error beside the reading it kept")
	}

	// The agent answers again, cleanly, with the reading it already had.
	agent.handler = nil
	now = now.Add(planUsageInterval)
	if err := usageErrors(t, f)["codex"]; err != "" {
		t.Fatalf("a successful re-answer still reported %q", err)
	}
}

// TestAskPlanUsageTreatsCancellationAsNoNews pins the ask's politeness: a
// canceled ask is not a failure of the provider whose reading is held, and
// recording it would leave "context canceled" beside a good reading.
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
