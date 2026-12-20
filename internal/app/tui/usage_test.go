package tui

import (
	"context"
	"errors"
	"sync"
	"testing"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
)

// usageFakeHost is an acpclient.Host whose ProviderUsage answers a canned
// result or error and records the providers it was asked for. The embedded
// interface supplies the methods these tests never call.
type usageFakeHost struct {
	acpclient.Host
	mu     sync.Mutex
	asked  []string
	result acpwire.ProviderUsageResult
	err    error
}

func (h *usageFakeHost) ProviderUsage(_ context.Context, provider string) (acpwire.ProviderUsageResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, provider)
	if h.err != nil {
		return acpwire.ProviderUsageResult{}, h.err
	}
	return h.result, nil
}

func (h *usageFakeHost) askedProviders() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.asked...)
}

// TestUsageTickAsksForTheActiveProvider: a usage tick returns a command,
// and the ask it makes carries the active route's provider.
func TestUsageTickAsksForTheActiveProvider(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "opencode-go"})
	fake := &usageFakeHost{result: acpwire.ProviderUsageResult{
		Providers: []acpwire.ProviderUsage{{Provider: "opencode-go"}},
	}}
	m.host = fake

	_, cmd := m.Update(usageTickMsg{})
	if cmd == nil {
		t.Fatal("a usage tick returned no command")
	}

	// Drive the ask itself: the tick's command waits a minute.
	ask := m.askUsage()
	if ask == nil {
		t.Fatal("askUsage returned no command")
	}
	for _, msg := range runCallCmds(ask) {
		m = feedCallMsg(t, m, msg)
	}
	if got := fake.askedProviders(); len(got) != 1 || got[0] != "opencode-go" {
		t.Fatalf("asked providers = %v, want [opencode-go]", got)
	}
	if m.usage == nil || m.usage.Provider != "opencode-go" {
		t.Fatalf("m.usage = %+v, want the opencode-go reading", m.usage)
	}
}

// TestUsageProviderChangeClearsTheReading: moving to another provider
// clears the reading the previous one left and numbers the new one.
func TestUsageProviderChangeClearsTheReading(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "a"})
	m.host = &usageFakeHost{}
	m.usage = &acpwire.ProviderUsage{Provider: "a", Plan: "plus"}
	m.usageProvider = "a"
	gen := m.usageGen

	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "b"})
	m.askUsage()
	if m.usage != nil {
		t.Fatalf("m.usage = %+v after a provider change, want nil", m.usage)
	}
	if m.usageGen != gen+1 {
		t.Fatalf("usageGen = %d after a provider change, want %d", m.usageGen, gen+1)
	}
	if m.usageProvider != "b" {
		t.Fatalf("usageProvider = %q, want b", m.usageProvider)
	}
}

// TestUsageFailedCallKeepsTheLastReading: a call that fails leaves the
// reading the model already holds in place.
func TestUsageFailedCallKeepsTheLastReading(t *testing.T) {
	m := newStatusTestModel(t)
	stateOf(m).SetActiveRoute(session.RouteInfo{Active: true, Model: "m", Provider: "a"})
	fake := &usageFakeHost{err: errors.New("transport gone")}
	m.host = fake
	last := &acpwire.ProviderUsage{Provider: "a", Plan: "plus"}
	m.usage = last
	m.usageProvider = "a"

	ask := m.askUsage()
	if ask == nil {
		t.Fatal("askUsage returned no command")
	}
	for _, msg := range runCallCmds(ask) {
		m = feedCallMsg(t, m, msg)
	}
	if len(fake.askedProviders()) != 1 {
		t.Fatalf("asked %v, want one ask", fake.askedProviders())
	}
	if m.usage != last {
		t.Fatalf("m.usage = %+v after a failed call, want the last reading", m.usage)
	}
}

// TestUsageSupersededGenerationIsDropped: an answer for a generation the
// model has left is dropped and the current reading stays.
func TestUsageSupersededGenerationIsDropped(t *testing.T) {
	m := newStatusTestModel(t)
	m.usageGen = 2
	last := &acpwire.ProviderUsage{Provider: "a", Plan: "plus"}
	m.usage = last
	m.handleUsage(1, &acpwire.ProviderUsage{Provider: "a", Plan: "other"})
	if m.usage != last {
		t.Fatalf("m.usage = %+v after a superseded answer, want the last reading", m.usage)
	}
}
