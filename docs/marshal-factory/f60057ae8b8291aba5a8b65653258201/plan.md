# Unified usage tracking — TUI plan

Spec: [`../usage-ui-design.md`](../usage-ui-design.md) §1, §2.1–§2.4, §3.4 and
§4 (the TUI half); the reading itself is the first plan,
[`2026-12-20-opencode-go-usage-plan.md`](2026-12-20-opencode-go-usage-plan.md),
whose Task 5 adds the `acpclient.Host.ProviderUsage` method this plan calls.
The Studio's surfaces are
[`2026-12-20-usage-studio-plan.md`](2026-12-20-usage-studio-plan.md).

Authored against: `main` at the working tree of 2026-12-20 (cgo, Go toolchain).

## Goal

With this plan's tasks committed, the TUI draws one reading for the active
provider wherever it drew Codex's turn quota: the bottom line shows that
provider's **shortest** window, the agents roster lists **every** window, and
`/usage` prints the active provider in full with one line per other provider
that reports a reading. The reading is asked for on startup, on a provider
change and on a one-minute tick, so it no longer goes stale between turns.

## Non-goals

- Anything on the agent side: the readers, `limited` on the wire, and the
  client method are the first plan.
- `st.Quota` (`session.Status.Quota`), which stays for `turn_metrics` and other
  ACP clients. This TUI stops drawing it.
- `/usage` arguments (`all`, a provider name), and any Studio work.

## Assumptions

- `internal/acpclient.Host.ProviderUsage` exists (plan 1, Task 5). Tests in this
  plan reach it through a fake host that embeds `acpclient.Host`, the way
  `fakeHost` in `internal/app/tui/seam_test.go:232` does, so the other methods
  stay unimplemented.
- `acpwire.ProviderUsage` is `{Provider, Plan, ObservedAt, Source, Windows,
  Balances, Error}` and `acpwire.UsageWindow` is `{Label, Used, ResetAt,
  Limited}` — plan 1's Task 1 put `Limited` on the wire.
- `acpwire.Time(s)` parses an RFC 3339 string into an `acpwire.Time`
  (`internal/app/tui/model.go:4836` uses it for `StartedAt`), so a reading's
  `ObservedAt` and a window's `ResetAt` both go through it.
- `strutil.CompactDuration` is the TUI's duration dresser
  (`internal/app/tui/status.go:666` uses it).
- The model's clock is `m.now()` (`internal/app/tui/model.go:4836`), so
  countdowns and ages are testable without sleeping.

## Contracts

```go
// internal/app/tui/usage.go — new file, Task 1

// usageRefreshInterval is how often the TUI asks the host for the active
// provider's plan usage. A provider's own hold is a minute, so a shorter tick
// would only answer from the host's cache.
const usageRefreshInterval = time.Minute

// usageStaleAfter is the age at which a reading is stale (design U5). A stale
// reading is shown, with its age in place of the countdown.
const usageStaleAfter = 10 * time.Minute

// usageTickMsg asks again for the active provider's usage.
type usageTickMsg struct{}

// usageTickCmd asks for the active provider's usage after delay. Startup passes
// zero, so the first ask travels the same path as every later one.
func usageTickCmd(delay time.Duration) tea.Cmd

// usageWindowRank orders the labels a reading carries: the shortest window
// first, then week, then month. A label this build does not know ranks after
// every known one.
func usageWindowRank(label string) int

// shortestUsageWindow returns the window the status line draws: the shortest
// labelled window of u, or nil when u has none.
func shortestUsageWindow(u *acpwire.ProviderUsage) *acpwire.UsageWindow

// usageSegment renders the active provider's shortest window for the status
// line, or "" when there is none: "⚡ 61% 4h7m plus".
func usageSegment(u *acpwire.ProviderUsage, now time.Time) string

// seg renders one window as the roster's footer draws it:
// "5 hours 61% (4h7m)", or "" when there is no reset to show.
func usageWindowLine(w acpwire.UsageWindow, now time.Time) string

// internal/app/tui/model.go — Task 1, on Model

usage         *acpwire.ProviderUsage // the active provider's newest reading
usageProvider string                // the provider usage is for
usageGen      uint64                // bumped when the active provider changes

// askUsage enqueues an ask for the active provider's usage; handleUsage files
// the answer.
func (m *Model) askUsage() tea.Cmd
func (m *Model) handleUsage(gen uint64, reading *acpwire.ProviderUsage) tea.Cmd

// internal/app/tui/agents/panel.go — Task 3, replacing SetQuota

func (p *Panel) SetUsage(u *acpwire.ProviderUsage)

// internal/commands/commands.go — Task 4

{Name: "usage", Description: "Show plan usage for the active provider, and the
 other providers that report it", Group: groupSettings, TUIOnly: true}
```

## Task 1: the model holds the active provider's reading and asks for it

**Goal.** `internal/app/tui/usage.go` exists with the reading's helpers, and the
Model asks the host for the active provider's usage on startup, on a provider
change and on a one-minute tick, keeping the last reading when a call fails and
dropping an answer for a provider the session has left. **Parallel-safe with:
nothing.**

**Files.**
- new `internal/app/tui/usage.go`
- new `internal/app/tui/usage_test.go`
- `internal/app/tui/model.go`

**Steps (exact edits).**

1. Create `internal/app/tui/usage.go` with exactly:

   ```go
   package tui

   import (
   	"fmt"
   	"math"
   	"time"

   	tea "charm.land/bubbletea/v2"

   	"marshal/internal/acpwire"
   	"marshal/internal/strutil"
   )

   // usageRefreshInterval is how often the TUI asks the host for the active
   // provider's plan usage. A provider's own hold is a minute, so a shorter
   // tick would only answer from the host's cache.
   const usageRefreshInterval = time.Minute

   // usageStaleAfter is the age at which a reading is stale (subscription usage
   // design U5). A stale reading is shown, with its age in place of the
   // countdown.
   const usageStaleAfter = 10 * time.Minute

   // usageTickMsg asks again for the active provider's usage.
   type usageTickMsg struct{}

   // usageTickCmd asks for the active provider's usage after delay. Startup
   // passes zero, so the first ask travels the same path as every later one.
   func usageTickCmd(delay time.Duration) tea.Cmd {
   	return tea.Tick(delay, func(time.Time) tea.Msg { return usageTickMsg{} })
   }

   // usageWindowRank orders the labels a reading carries: the shortest window
   // first, then week, then month (design §5.2). A label this build does not
   // know ranks after every known one, in the provider's own order.
   func usageWindowRank(label string) int {
   	switch label {
   	case "5 hours":
   		return 0
   	case "week":
   		return 1
   	case "month":
   		return 2
   	}
   	return 3
   }

   // shortestUsageWindow returns the window the status line draws: the shortest
   // labelled window of u, or nil when u has none. Ties take the provider's
   // first.
   func shortestUsageWindow(u *acpwire.ProviderUsage) *acpwire.UsageWindow {
   	if u == nil || len(u.Windows) == 0 {
   		return nil
   	}
   	best := 0
   	for i := 1; i < len(u.Windows); i++ {
   		if usageWindowRank(u.Windows[i].Label) < usageWindowRank(u.Windows[best].Label) {
   			best = i
   		}
   	}
   	return &u.Windows[best]
   }

   // usageAge is how long ago the reading was observed, or zero when the
   // reading carries no observation time.
   func usageAge(u *acpwire.ProviderUsage, now time.Time) time.Duration {
   	observed := acpwire.Time(u.ObservedAt)
   	if observed.IsZero() {
   		return 0
   	}
   	if age := now.Sub(observed.Time()); age > 0 {
   		return age
   	}
   	return 0
   }

   // usageCountdown is the time until w resets, or zero when the window
   // reported no reset or its reset has passed.
   func usageCountdown(w acpwire.UsageWindow, now time.Time) time.Duration {
   	if w.ResetAt == "" {
   		return 0
   	}
   	reset := acpwire.Time(w.ResetAt)
   	if reset.IsZero() {
   		return 0
   	}
   	if left := reset.Time().Sub(now); left > 0 {
   		return left
   	}
   	return 0
   }

   // usageSegment renders the active provider's shortest window for the status
   // line, or "" when there is no window to draw: "⚡ 61% 4h7m plus". A
   // limited window appends the word, and a stale reading swaps the countdown
   // for its age (design §3.4).
   func usageSegment(u *acpwire.ProviderUsage, now time.Time) string {
   	w := shortestUsageWindow(u)
   	if w == nil {
   		return ""
   	}
   	seg := fmt.Sprintf("⚡ %d%%", int(math.Round(w.Used*100)))
   	if w.Limited != nil && *w.Limited {
   		seg += " limited"
   	}
   	if usageAge(u, now) >= usageStaleAfter {
   		seg += " " + strutil.CompactDuration(usageAge(u, now)) + " ago"
   	} else if left := usageCountdown(*w, now); left > 0 {
   		seg += " " + strutil.CompactDuration(left)
   	}
   	if u.Plan != "" {
   		seg += " " + u.Plan
   	}
   	return seg
   }

   // usageWindowLine renders one window as the roster's footer draws it:
   // "5 hours 61% (4h7m)", with " limited" after the percent when the window
   // reported its limit used up. A window with no reset to show carries no
   // parenthesised time.
   func usageWindowLine(w acpwire.UsageWindow, now time.Time) string {
   	line := fmt.Sprintf("%s %d%%", w.Label, int(math.Round(w.Used*100)))
   	if w.Limited != nil && *w.Limited {
   		line += " limited"
   	}
   	if left := usageCountdown(w, now); left > 0 {
   		line += " (" + strutil.CompactDuration(left) + ")"
   	}
   	return line
   }
   ```

2. `internal/app/tui/model.go` — in the `Model` struct, after the
   `pendingDraft *Draft` field (`:178`), add:

   ```go
   	// usage is the active provider's newest plan usage reading, and
   	// usageProvider names the provider it is for. usageGen numbers the
   	// providers the session has been on, so an answer for one it has since
   	// left is dropped rather than drawn.
   	usage         *acpwire.ProviderUsage
   	usageProvider string
   	usageGen      uint64
   ```

3. `internal/app/tui/model.go` — append to the file:

   ```go
   // askUsage enqueues an ask for the active provider's plan usage. A provider
   // change clears the reading the previous provider left and numbers the new
   // one, so an answer that arrives for the provider the session has left is
   // dropped. The queue is served by Update's epilogue, so a caller inside a
   // handler needs nothing back from here.
   func (m *Model) askUsage() tea.Cmd {
   	provider := m.sess.Status().ActiveRoute.Provider
   	if provider != m.usageProvider {
   		m.usageProvider = provider
   		m.usage = nil
   		m.usageGen++
   	}
   	if provider == "" {
   		return nil
   	}
   	gen := m.usageGen
   	m.enqueueCall(func(mm *Model) callRun {
   		host := mm.host
   		return func(ctx context.Context) callOutcome {
   			res, err := host.ProviderUsage(ctx, provider)
   			return func(mm *Model) tea.Cmd {
   				return mm.handleUsage(gen, usageReadingOf(res, provider, err))
   			}
   		}
   	})
   	return m.serveCalls()
   }

   // usageReadingOf picks the asked provider's entry out of the answer. A failed
   // call answers nothing, and so does an answer with no entry for the
   // provider: the model keeps the reading it holds.
   func usageReadingOf(res acpwire.ProviderUsageResult, provider string, err error) *acpwire.ProviderUsage {
   	if err != nil {
   		return nil
   	}
   	for i := range res.Providers {
   		if res.Providers[i].Provider == provider {
   			return &res.Providers[i]
   		}
   	}
   	return nil
   }

   // handleUsage files one answer: an answer for a provider the session has
   // left (its generation superseded) is dropped, and so is an answer that
   // carried no reading, which leaves the last one in place.
   func (m *Model) handleUsage(gen uint64, reading *acpwire.ProviderUsage) tea.Cmd {
   	if gen != m.usageGen || reading == nil {
   		return nil
   	}
   	m.usage = reading
   	return nil
   }
   ```

   `model.go` already imports `context`, `tea` and `acpwire`.

4. `internal/app/tui/model.go` — in `Init` (`:1417`), beside
   `cmds = append(cmds, refreshSheetCmd(...))`, add:

   ```go
   	// The first ask for the active provider's plan usage travels the same
   	// tick path as every later one, at zero delay.
   	cmds = append(cmds, usageTickCmd(0))
   ```

5. `internal/app/tui/model.go` — in `Update`, after the `case callDoneMsg:`
   arm (`:2047`), add two arms:

   ```go
   	case usageTickMsg:
   		return m, tea.Batch(m.askUsage(), usageTickCmd(usageRefreshInterval))
   	case usageMsg:
   		return m, m.handleUsage(msg.gen, msg.reading)
   ```

   with `usageMsg` declared in `usage.go` as:

   ```go
   // usageMsg is one answer to an ask, numbered with the generation it was
   // asked for.
   type usageMsg struct {
   	gen     uint64
   	reading *acpwire.ProviderUsage
   }
   ```

   and step 3's outcome simplified to return the message instead of calling
   `handleUsage` directly:

   ```go
   			return func(mm *Model) tea.Cmd {
   				return func() tea.Msg {
   					return usageMsg{gen: gen, reading: usageReadingOf(res, provider, err)}
   				}
   			}
   ```

6. `internal/app/tui/model.go` — at the end of `applyNewConfig` (`:804`), add:

   ```go
   	// A config that moved the active provider is a provider change: the next
   	// ask clears the old provider's reading and numbers the new one.
   	if m.sess.Status().ActiveRoute.Provider != m.usageProvider {
   		m.askUsage()
   	}
   ```

7. Create `internal/app/tui/usage_test.go`. Build the model the way
   `newStatusTestModel` does (`internal/app/tui/status_test.go:25`), then
   replace `m.host` with a `usageFakeHost` — a struct embedding
   `acpclient.Host` whose `ProviderUsage` answers a canned
   `acpwire.ProviderUsageResult` and records the providers it was asked for.
   Write these four tests, one behavior each:

   - `TestUsageTickAsksForTheActiveProvider` — a `usageTickMsg` returns a
     non-nil command, and the ask carries `ActiveRoute.Provider`.
   - `TestUsageProviderChangeClearsTheReading` — the model holds a reading for
     provider A; `askUsage` for provider B clears `m.usage` and bumps
     `m.usageGen`.
   - `TestUsageFailedCallKeepsTheLastReading` — the fake host answers an
     error; `handleUsage` leaves `m.usage` as it was.
   - `TestUsageSupersededGenerationIsDropped` — a reading for generation
     `m.usageGen-1` is dropped and `m.usage` stays as it was.

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/app/tui/ -run 'TestUsage' -count=1
go vet ./internal/app/tui/...
```

Expected: `ok marshal/internal/app/tui`; the four `TestUsage*` tests pass;
`go vet` silent.

## Task 2: the status line draws the shortest window

**Goal.** The bottom line's `⚡` segment draws the active provider's shortest
window from the model's reading instead of `st.Quota`, so opencode-go and Ollama
Cloud appear there and the number refreshes without a turn. **Parallel-safe
with: Task 3** (different files, no shared symbol).

**Files.**
- `internal/app/tui/status.go`
- `internal/app/tui/status_test.go`

**Steps.**

1. `internal/app/tui/status.go` — in `statusLeftSegments` (`:301`), replace the
   `st.Quota` block (its comment through the closing brace of
   `if q := st.Quota; q != nil { … }`, `:415–428`) with:

   ```go
   	// The active provider's shortest plan-usage window. Priority 2 keeps it
   	// beside the context counter: both are consumable budgets that drop
   	// together on narrow terminals.
   	if seg := usageSegment(m.usage, m.now()); seg != "" {
   		segs = append(segs, statusSeg{
   			text:     dimStyle().Render(seg),
   			priority: 2,
   		})
   	}
   ```

2. `internal/app/tui/status.go` — delete `quotaSegment` (`:660`) and its
   comment. `UsageSegment`'s replacement is `usageSegment`, which Task 1 put in
   `usage.go`. Check whether `strutil` is still used elsewhere in `status.go`
   and drop the import if not (`grep -n 'strutil\.' internal/app/tui/status.go`).

3. `internal/app/tui/status_test.go` — the five quota tests become usage
   tests. Delete `TestStatusLineShowsQuota` (`:79`),
   `TestStatusLineOmitsQuotaWhenAbsent` (`:99`),
   `TestStatusLineQuotaClearedByNil` (`:111`),
   `TestQuotaSegmentOmitsZeroReset` (`:127`) and
   `TestQuotaSegmentNilIsEmpty` (`:135`), and append five tests over
   `usageSegment` and the status line:

   - `TestStatusLineShowsUsage` — a model whose `m.usage` holds one `week`
     window at 0.61 renders `⚡ 61%` in `m.statusLeftSegments()`'s joined
     text.
   - `TestStatusLineOmitsUsageWhenAbsent` — `m.usage == nil` draws no `⚡`.
   - `TestUsageSegmentPicksTheShortestWindow` — a reading with `week` 0.74 and
     `5 hours` 0.94 renders `⚡ 94%`, the shorter label winning.
   - `TestUsageSegmentUnknownLabelKeepsProviderOrder` — a reading with two
     labels this build does not know draws the provider's first.
   - `TestUsageSegmentAppendsLimitedAndStale` — a limited window renders
     `⚡ 94% limited …`, and a reading observed twelve minutes before
     `m.now()` renders its age as `… ago` in place of the countdown.

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/app/tui/ -run 'TestUsage|TestStatusLine' -count=1
go vet ./internal/app/tui/...
```

Expected: `ok marshal/internal/app/tui`; the usage tests pass; `go vet` silent.

## Task 3: the agents roster lists every window

**Goal.** The roster's footer lists every window of the active provider's reading
instead of Codex's two quota windows, so opencode-go's three and Ollama Cloud's
month appear there. **Parallel-safe with: Task 2** (different files: this task
touches `internal/app/tui/agents/panel.go`, `internal/app/tui/agents/
panel_test.go` and one line of `internal/app/tui/model.go`; Task 2 touches
`status.go` and `status_test.go`).

**Files.**
- `internal/app/tui/agents/panel.go`
- `internal/app/tui/agents/panel_test.go`
- `internal/app/tui/model.go` (one line)

**Steps.**

1. `internal/app/tui/agents/panel.go` — replace the `quota` field (`:66–69`,
   its comment through `quota *acpwire.Quota`) with:

   ```go
   	// usage is the active provider's newest plan usage reading, when there is
   	// one. A nil reading hides the footer's usage line entirely.
   	usage *acpwire.ProviderUsage
   	// now is the clock the footer's countdowns are drawn from. Nil means
   	// time.Now, and the tests set it rather than sleeping.
   	now func() time.Time
   ```

2. `internal/app/tui/agents/panel.go` — replace `SetQuota` (`:84–87`) with:

   ```go
   // SetUsage supplies the active provider's newest plan usage reading. A nil
   // value hides the footer's usage line, which is the normal case for a
   // provider that reports no plan.
   func (p *Panel) SetUsage(u *acpwire.ProviderUsage) { p.usage = u }
   ```

3. `internal/app/tui/agents/panel.go` — replace the footer's quota block
   (`:729–731`: `if q := p.quota; q != nil { footer += " · " + quotaLine(q) }`)
   with:

   ```go
   	if line := usageLine(p.usage, p.clock()); line != "" {
   		footer += " · " + line
   	}
   ```

   and `quotaLine` (`:751–771`, its doc comment through its closing brace)
   with:

   ```go
   // clock is the panel's clock: the tests' when they set one, time.Now
   // otherwise.
   func (p *Panel) clock() time.Time {
   	if p.now != nil {
   		return p.now()
   	}
   	return time.Now()
   }

   // usageLine renders every window of the active provider's reading for the
   // roster footer: "5 hours 61% (4h7m) · week 74% (3d 4h) · month 61% · plus".
   // The footer is the one place every window is shown — the status line
   // carries the shortest window alone. A reading with no window is "".
   func usageLine(u *acpwire.ProviderUsage, now time.Time) string {
   	if u == nil || len(u.Windows) == 0 {
   		return ""
   	}
   	parts := make([]string, 0, len(u.Windows))
   	for _, w := range u.Windows {
   		parts = append(parts, windowLine(w, now))
   	}
   	line := "⚡ " + strings.Join(parts, " · ")
   	if u.Plan != "" {
   		line += " " + u.Plan
   	}
   	return line
   }

   // windowLine renders one window: "5 hours 61% (4h7m)", with " limited"
   // after the percent when the window reported its limit used up, and no
   // parenthesised time when it reported no reset.
   func windowLine(w acpwire.UsageWindow, now time.Time) string {
   	line := fmt.Sprintf("%s %d%%", w.Label, int(math.Round(w.Used*100)))
   	if w.Limited != nil && *w.Limited {
   		line += " limited"
   	}
   	if w.ResetAt != "" {
   		if reset := acpwire.Time(w.ResetAt); !reset.IsZero() {
   			if left := reset.Time().Sub(now); left > 0 {
   				line += " (" + strutil.CompactDuration(left) + ")"
   			}
   		}
   	}
   	return line
   }
   ```

   The package needs `math`, `time`, `strings` and `strutil` imported; `fmt`,
   `acpwire` and `time` are there already (check with `grep -n '^	"' internal/
   app/tui/agents/panel.go`). `windowLine` is this package's own, separate from
   the TUI's `usageWindowLine` — the `agents` package does not import `tui`.

4. `internal/app/tui/model.go` — at `:1096`, replace
   `roster.SetQuota(m.sess.Status().Quota)` with:

   ```go
   	roster.SetUsage(m.usage)
   ```

5. `internal/app/tui/agents/panel_test.go` — replace the three quota tests
   (`TestRosterShowsQuotaWhenSet`, `TestRosterOmitsQuotaWhenUnset`,
   `TestRosterQuotaClearedByNil`) with:

   - `TestRosterShowsEveryUsageWindow` — a roster whose `SetUsage` holds three
     windows of the opencode-go shape, with `p.now` set twenty minutes before
     the first reset, draws `5 hours 61% (`, `week 74%`, `month 61%` and the
     plan `go` in `ansi.Strip(p.View(100, 30))`.
   - `TestRosterOmitsUsageWhenUnset` — `usage == nil` leaves no `⚡` in the
     view.
   - `TestRosterUsageClearedByNil` — a reading draws the line, and a following
     `SetUsage(nil)` removes it.
   - `TestRosterUsageLineMarksALimitedWindow` — a window with `Limited` true
     draws `<label> 94% limited `.

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/app/tui/agents/ -run 'TestRoster' -count=1
CGO_ENABLED=1 go test ./internal/app/tui/ -run 'TestAgents' -count=1
go vet ./internal/app/tui/agents/... ./internal/app/tui/...
```

Expected: `ok` for both packages; the roster tests pass; `go vet` silent.

## Task 4: `/usage`

**Goal.** `/usage` is a `TUIOnly` command in the Settings & info group whose
effect asks the host about every configured provider and notes the active
provider in full with one line per other provider that has an entry.
**Parallel-safe with: nothing** (edits `usage.go`, which Task 1 created).

**Files.**
- `internal/commands/commands.go`
- `internal/app/tui/commands_dispatch.go`
- `internal/app/tui/usage.go`
- `internal/app/tui/usage_test.go`

**Steps.**

1. `internal/commands/commands.go` — in the registry's command table, beside the
   `doctor` entry (`:442`–`447`, `Group: groupSettings, TUIOnly: true`), add:

   ```go
   		{
   			Name:        "usage",
   			Description: "Show plan usage for the active provider, and the other providers that report it",
   			Group:       groupSettings,
   			TUIOnly:     true,
   		},
   ```

2. `internal/app/tui/commands_dispatch.go` — in `tuiCommandEffects`
   (`:282`), add an entry:

   ```go
   		"usage": func(m *Model, _ []string) (tea.Model, tea.Cmd) {
   			active := m.sess.Status().ActiveRoute.Provider
   			now := m.now()
   			m.enqueueCall(func(mm *Model) callRun {
   				host := mm.host
   				return func(ctx context.Context) callOutcome {
   					res, err := host.ProviderUsage(ctx, "")
   					return func(mm *Model) tea.Cmd {
   						mm.note(usageReport(active, res, err, now))
   						return nil
   					}
   				}
   			})
   			return m, nil
   		},
   ```

   The command takes no arguments: `/usage` alone is the whole command (design
   §5.2). The queue is served by Update's epilogue, so the effect returns no
   command of its own.

3. `internal/app/tui/usage.go` — append:

   ```go
   // usageReport is what /usage notes: the active provider's entry in full — its
   // plan, a line per window, a line per balance, the age and source of the
   // reading and its error sentence — then one line per other provider that has
   // an entry. A configured provider with no entry is left out. A failed call
   // notes its own sentence instead.
   func usageReport(active string, res acpwire.ProviderUsageResult, err error, now time.Time) string {
   	if err != nil {
   		return "Could not read plan usage: " + err.Error()
   	}
   	var lines, others []string
   	for _, u := range res.Providers {
   		if u.Provider == active {
   			lines = usageBlock(u, now)
   			continue
   		}
   		if len(u.Windows) == 0 && len(u.Balances) == 0 && u.Error == "" {
   			continue
   		}
   		others = append(others, usageSummaryLine(u, now))
   	}
   	if len(lines) == 0 && len(others) == 0 {
   		return "No configured provider reports plan usage."
   	}
   	if len(others) > 0 {
   		lines = append(lines, "Other providers:")
   		lines = append(lines, others...)
   	}
   	return strings.Join(lines, "\n")
   }

   // usageBlock is the active provider's entry in full.
   func usageBlock(u acpwire.ProviderUsage, now time.Time) []string {
   	head := "Plan usage for " + u.Provider
   	if u.Plan != "" {
   		head += " (" + u.Plan + ")"
   	}
   	lines := []string{head}
   	for _, w := range u.Windows {
   		lines = append(lines, "  "+usageWindowLine(w, now))
   	}
   	for _, b := range u.Balances {
   		lines = append(lines, fmt.Sprintf("  %s %.2f %s", b.Label, b.Remaining, b.Currency))
   	}
   	if u.ObservedAt != "" {
   		line := "  read " + strutil.CompactDuration(usageAge(&u, now)) + " ago"
   		if u.Source != "" {
   			line += " from " + u.Source
   		}
   		lines = append(lines, line)
   	}
   	if u.Error != "" {
   		lines = append(lines, "  "+u.Error)
   	}
   	return lines
   }

   // usageSummaryLine is one other provider's single line.
   func usageSummaryLine(u acpwire.ProviderUsage, now time.Time) string {
   	parts := make([]string, 0, len(u.Windows)+len(u.Balances))
   	for _, w := range u.Windows {
   		parts = append(parts, usageWindowLine(w, now))
   	}
   	for _, b := range u.Balances {
   		parts = append(parts, fmt.Sprintf("%s %.2f %s", b.Label, b.Remaining, b.Currency))
   	}
   	line := "  " + u.Provider
   	if len(parts) > 0 {
   		line += " " + strings.Join(parts, " · ")
   	}
   	if u.Error != "" {
   		line += " — " + u.Error
   	}
   	return line
   }
   ```

   `usage.go` gains the `strings` import in this task.

4. `internal/app/tui/usage_test.go` — append two tests:

   - `TestUsageEffectIsRegistered` — `tuiCommandEffects["usage"]` is not nil,
     and `commands`' registry carries a `usage` command with `TUIOnly` true and
     `Group` `groupSettings` (build a `commands.Registry` with
     `commands.RegisterAll`, as `internal/commands/commands_test.go` does, and
     look `"usage"` up).
   - `TestUsageReportPrintsTheActiveProviderInFull` — `usageReport("opencode-go",
     res, nil, now)` with an opencode-go entry (three windows, `rolling`
     limited) and an Ollama Cloud entry returns text holding `Plan usage for
     opencode-go`, `5 hours 100% limited`, `week 74%`, `month 61%`,
     `Other providers:` and `  ollama-cloud `; a call error returns
     `Could not read plan usage: …`; an answer with no entry returns
     `No configured provider reports plan usage.`

**Verify.**

```bash
CGO_ENABLED=1 go test ./internal/app/tui/ -run 'TestUsage' -count=1
CGO_ENABLED=1 go test ./internal/commands/ -count=1
go vet ./internal/app/tui/... ./internal/commands/...
```

Expected: `ok` for both packages; `go vet` silent.

## Final verification

```bash
gofmt -l .
go vet ./...
CGO_ENABLED=1 go test ./internal/app/tui/... ./internal/commands/... ./internal/acpclient/... -count=1
scripts/test.sh quick
```

Expected: `gofmt -l .` prints nothing; `go vet ./...` is silent; the three
packages pass; `scripts/test.sh quick` passes. The three plans together finish
the TUI surfaces — run the Studio plan after this one, then
`scripts/test.sh quick` once more.

Manual check (design Acceptance 1–2): with an opencode-go provider configured
and a key, the bottom line shows `⚡ N% <countdown>` from its `5 hours` window,
`/usage` prints it in full with the other providers one line each, the roster
lists all three windows, and after five minutes idle the number still refreshes.

