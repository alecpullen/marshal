package service

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/llm/schema"
)

// agentUsageInterval is how long one agent's reading stands before its program
// is asked again, whether or not the last ask worked.
const agentUsageInterval = 5 * time.Minute

// agentUsageTimeout bounds one agent's ask.
const agentUsageTimeout = 10 * time.Second

// agentUsageName is the name a reading is reported under: "agent:claude".
func agentUsageName(agent string) string { return "agent:" + agent }

// agentUsageTarget is one configured agent that reports plan usage, titled the
// way a person reads it.
type agentUsageTarget struct {
	name  string
	title string
	cfg   config.ExternalAgentConfig
}

// agentUsageState is one agent's newest reading, the last ask's failure and
// when it was asked. inflight is closed when an ask that was running ends.
type agentUsageState struct {
	reading  *schema.UsageReading
	failed   bool
	askedAt  time.Time
	inflight chan struct{}
}

// agentUsages holds each configured agent's newest reading.
type agentUsages struct {
	mu     sync.Mutex
	states map[string]*agentUsageState
	// ask asks an agent's own program. It is a field so a test starts no
	// program.
	ask func(ctx context.Context, name string, cfg config.ExternalAgentConfig, dir string) (*schema.UsageReading, error)
	// now and dir are the clock and the directory an ask runs in.
	now func() time.Time
	dir func() string
}

// newAgentUsages builds the host's memory of the agents' readings.
func newAgentUsages(dir func() string) *agentUsages {
	return &agentUsages{
		states: make(map[string]*agentUsageState),
		ask:    extagent.ReadUsage,
		now:    time.Now,
		dir:    dir,
	}
}

// read answers an entry for each configured agent that reports usage, asking
// those whose reading is older than agentUsageInterval. Agents are asked at the
// same time, each for at most ten seconds.
func (u *agentUsages) read(ctx context.Context, cfg config.Config) []acpwire.ProviderUsage {
	targets := agentUsageTargets(cfg)
	u.reconcile(targets)
	if len(targets) == 0 {
		return nil
	}

	results := make([]acpwire.ProviderUsage, len(targets))
	found := make([]bool, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(i int, target agentUsageTarget) {
			defer wg.Done()
			results[i], found[i] = u.entryFor(ctx, target)
		}(i, target)
	}
	wg.Wait()

	out := make([]acpwire.ProviderUsage, 0, len(results))
	for i, entry := range results {
		if found[i] {
			out = append(out, entry)
		}
	}
	return out
}

// agentUsageTargets is every configured agent whose own program reports plan
// usage, in agent-name order.
func agentUsageTargets(cfg config.Config) []agentUsageTarget {
	names := make([]string, 0, len(cfg.ExternalAgents))
	for name := range cfg.ExternalAgents {
		names = append(names, name)
	}
	sort.Strings(names)

	targets := make([]agentUsageTarget, 0, len(names))
	add := func(targetName string, agent config.ExternalAgentConfig) {
		known, ok := extagent.CatalogFor(agent.Command)
		if !ok || known.Usage == "" {
			return
		}
		title := agent.Label
		if title == "" {
			title = known.Title
		}
		if title == "" {
			title = targetName
		}
		targets = append(targets, agentUsageTarget{name: targetName, title: title, cfg: agent})
	}
	for _, name := range names {
		agent := cfg.ExternalAgents[name]
		add(name, agent)
		accounts := make([]string, 0, len(agent.Accounts))
		for account := range agent.Accounts {
			accounts = append(accounts, account)
		}
		sort.Strings(accounts)
		for _, account := range accounts {
			full := name + "@" + account
			resolved, err := cfg.ExternalAgent(full)
			if err != nil {
				continue
			}
			add(full, resolved)
		}
	}
	return targets
}

// reconcile drops the readings of agents no longer configured or no longer
// reporting usage, and creates states for new targets.
func (u *agentUsages) reconcile(targets []agentUsageTarget) {
	current := make(map[string]bool, len(targets))
	for _, target := range targets {
		current[target.name] = true
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for name, state := range u.states {
		if current[name] {
			continue
		}
		if state.inflight != nil {
			close(state.inflight)
			state.inflight = nil
		}
		delete(u.states, name)
	}
	for _, target := range targets {
		if _, ok := u.states[target.name]; !ok {
			u.states[target.name] = &agentUsageState{}
		}
	}
}

// entryFor answers one target's entry, asking its program when the reading is
// older than the interval. The lock is not held while a program runs, and a
// second caller waits for the ask already in flight instead of starting
// another.
func (u *agentUsages) entryFor(ctx context.Context, target agentUsageTarget) (acpwire.ProviderUsage, bool) {
	for {
		u.mu.Lock()
		state := u.states[target.name]
		if state == nil {
			u.mu.Unlock()
			return acpwire.ProviderUsage{}, false
		}
		if state.inflight != nil {
			wait := state.inflight
			u.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return acpwire.ProviderUsage{}, false
			}
		}
		now := u.now()
		if state.askedAt.IsZero() || now.Sub(state.askedAt) >= agentUsageInterval {
			state.askedAt = now
			wait := make(chan struct{})
			state.inflight = wait
			u.mu.Unlock()

			dir := ""
			if u.dir != nil {
				dir = u.dir()
			}
			// The ask is not tied to the caller's request: a caller that
			// hangs up says nothing about the program, so the ask runs to its
			// own deadline and records its result for the next reader.
			askCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentUsageTimeout)
			go func() {
				reading, err := u.ask(askCtx, target.name, target.cfg, dir)
				cancel()

				u.mu.Lock()
				defer u.mu.Unlock()
				if u.states[target.name] != state {
					// Removed while asking: reconcile already closed wait.
					return
				}
				if err != nil {
					// A program that failed is reported; a caller's own
					// cancellation never reaches here because the ask is
					// detached from it.
					state.failed = true
				} else {
					state.failed = false
					if reading != nil {
						copied := *reading
						state.reading = &copied
					} else {
						state.reading = nil
					}
				}
				close(wait)
				state.inflight = nil
			}()

			select {
			case <-wait:
			case <-ctx.Done():
				return acpwire.ProviderUsage{}, false
			}
			u.mu.Lock()
			if u.states[target.name] != state {
				u.mu.Unlock()
				return acpwire.ProviderUsage{}, false
			}
			entry, ok := agentUsageEntry(target, state)
			u.mu.Unlock()
			return entry, ok
		}
		entry, ok := agentUsageEntry(target, state)
		u.mu.Unlock()
		return entry, ok
	}
}

// agentUsageEntry is one agent's wire entry, or false when it has no reading
// yet: a failure with nothing to stand beside is not shown.
func agentUsageEntry(target agentUsageTarget, state *agentUsageState) (acpwire.ProviderUsage, bool) {
	if state.reading == nil {
		return acpwire.ProviderUsage{}, false
	}
	entry := acpwire.ProviderUsage{Provider: agentUsageName(target.name)}
	if state.failed {
		entry.Error = fmt.Sprintf("%s did not report its plan usage", target.title)
	}
	if reading := state.reading; reading != nil {
		entry.Plan = reading.Plan
		entry.ObservedAt = reading.ObservedAt.UTC().Format(time.RFC3339)
		entry.Source = reading.Source
		entry.Windows = usageWindowsWire(reading.Windows)
		entry.Balances = usageBalancesWire(reading.Balances)
	}
	return entry, true
}
