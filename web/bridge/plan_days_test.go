package bridge

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func planSydney(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatalf("load Australia/Sydney: %v", err)
	}
	return loc
}

func planAt(loc *time.Location, y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, loc)
}

func planReading(provider, label string, used float64, reset time.Time) contract.ProviderUsage {
	return contract.ProviderUsage{
		Provider: provider,
		Windows: []contract.UsageWindow{{
			Label:   label,
			Used:    used,
			ResetAt: reset.UTC().Format(time.RFC3339),
		}},
	}
}

func planNear(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestPlanDaysLeft(t *testing.T) {
	loc := planSydney(t)
	cases := []struct {
		name  string
		now   time.Time
		reset time.Time
		want  int
	}{
		{
			name:  "reset at 11:00 on the last date counts that date",
			now:   planAt(loc, 2026, 12, 29, 12, 0),
			reset: planAt(loc, 2027, 1, 5, 11, 0),
			want:  8,
		},
		{
			name:  "reset at 05:00 on the last date does not count it",
			now:   planAt(loc, 2026, 12, 29, 12, 0),
			reset: planAt(loc, 2027, 1, 5, 5, 0),
			want:  7,
		},
		{
			name:  "reset at midnight does not count its date",
			now:   planAt(loc, 2026, 12, 29, 12, 0),
			reset: planAt(loc, 2027, 1, 5, 0, 0),
			want:  7,
		},
		{
			name:  "today is the last day",
			now:   planAt(loc, 2027, 1, 4, 12, 0),
			reset: planAt(loc, 2027, 1, 4, 23, 0),
			want:  1,
		},
		{
			name:  "the day the clocks change",
			now:   planAt(loc, 2026, 10, 1, 12, 0),
			reset: planAt(loc, 2026, 10, 10, 11, 0),
			want:  10,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := planDaysLeft(tc.now, tc.reset, loc); got != tc.want {
				t.Fatalf("planDaysLeft = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPlanDayShareFollowsUse(t *testing.T) {
	loc := planSydney(t)
	d := openPlanDays("", loc)
	reset := planAt(loc, 2027, 1, 4, 11, 0)
	day1 := planAt(loc, 2026, 12, 29, 9, 0)
	day2 := planAt(loc, 2026, 12, 30, 9, 0)
	day3 := planAt(loc, 2026, 12, 31, 9, 0)

	d.observe(planReading("codex", "week", 0, reset), day1)
	d.observe(planReading("codex", "week", 0.15, reset), day1.Add(time.Hour))
	d.observe(planReading("codex", "week", 0.15, reset), day2)
	d.observe(planReading("codex", "week", 0.25, reset), day2.Add(time.Hour))

	day, ok := d.day("codex", "", day3)
	if !ok {
		t.Fatal("day answered no window")
	}
	if day.DaysLeft != 5 {
		t.Fatalf("DaysLeft = %d, want 5", day.DaysLeft)
	}
	planNear(t, "Share", day.Share, 0.15)
	planNear(t, "Today", day.Today, 0)
	if len(day.Past) != 2 {
		t.Fatalf("Past = %+v, want two days", day.Past)
	}
	planNear(t, "Past[0].Used", day.Past[0].Used, 0.15)
	planNear(t, "Past[1].Used", day.Past[1].Used, 0.10)
}

func TestPlanDayMore(t *testing.T) {
	loc := planSydney(t)
	d := openPlanDays("", loc)
	reset := planAt(loc, 2027, 1, 4, 11, 0)
	now := planAt(loc, 2026, 12, 29, 9, 0)
	d.observe(planReading("codex", "week", 0, reset), now)

	if !d.choose("codex", contract.ProviderShareMore, now) {
		t.Fatal("choose more refused")
	}
	if !d.choose("codex", contract.ProviderShareMore, now) {
		t.Fatal("choose more refused twice")
	}
	day, ok := d.day("codex", "", now)
	if !ok {
		t.Fatal("day answered no window")
	}
	if day.Added != 2 {
		t.Fatalf("Added = %d, want 2", day.Added)
	}
	planNear(t, "Room", day.Room, math.Min(1, day.Share*3))

	next := planAt(loc, 2026, 12, 30, 9, 0)
	d.observe(planReading("codex", "week", 0, reset), next)
	tomorrow, _ := d.day("codex", "", next)
	if tomorrow.Added != 0 {
		t.Fatalf("tomorrow Added = %d, want 0", tomorrow.Added)
	}
	planNear(t, "tomorrow Room", tomorrow.Room, tomorrow.Share)
}

func TestPlanDayIgnoreEndsAtTheReset(t *testing.T) {
	loc := planSydney(t)
	d := openPlanDays("", loc)
	reset := planAt(loc, 2027, 1, 4, 11, 0)
	now := planAt(loc, 2026, 12, 29, 9, 0)
	d.observe(planReading("codex", "week", 0, reset), now)
	if !d.choose("codex", contract.ProviderShareIgnore, now) {
		t.Fatal("choose ignore refused")
	}
	day, _ := d.day("codex", "", now.Add(time.Hour))
	if !day.Ignored {
		t.Fatal("Ignored = false before the reset")
	}
	after, _ := d.day("codex", "", reset.Add(time.Minute))
	if after.Ignored {
		t.Fatal("Ignored = true at the reset")
	}
}

func TestPlanDayNewWindow(t *testing.T) {
	loc := planSydney(t)
	reset := planAt(loc, 2027, 1, 4, 11, 0)
	now := planAt(loc, 2026, 12, 29, 9, 0)

	t.Run("passed reset", func(t *testing.T) {
		d := openPlanDays("", loc)
		d.observe(planReading("codex", "week", 0.3, reset), now)
		passed := reset.Add(time.Hour)
		newReset := planAt(loc, 2027, 1, 8, 11, 0)
		d.observe(planReading("codex", "week", 0.1, newReset), passed)
		day, _ := d.day("codex", "", passed)
		if len(day.Past) != 0 {
			t.Fatalf("Past = %+v, want none", day.Past)
		}
		planNear(t, "Today", day.Today, 0.1)
	})

	t.Run("moved reset", func(t *testing.T) {
		d := openPlanDays("", loc)
		d.observe(planReading("codex", "week", 0.3, reset), now)
		moved := reset.Add(24 * time.Hour)
		d.observe(planReading("codex", "week", 0.1, moved), now.Add(time.Hour))
		day, _ := d.day("codex", "", now.Add(time.Hour))
		if len(day.Past) != 0 {
			t.Fatalf("Past = %+v, want none", day.Past)
		}
		planNear(t, "Today", day.Today, 0.1)
	})

	t.Run("reset shifts by a minute", func(t *testing.T) {
		d := openPlanDays("", loc)
		d.observe(planReading("codex", "week", 0, reset), now)
		d.observe(planReading("codex", "week", 0.2, reset), now.Add(time.Hour))
		shifted := reset.Add(time.Minute)
		d.observe(planReading("codex", "week", 0.2, shifted), now.Add(2*time.Hour))
		day, _ := d.day("codex", "", now.Add(2*time.Hour))
		if len(day.Past) != 0 {
			t.Fatalf("Past = %+v, want none", day.Past)
		}
		planNear(t, "Today", day.Today, 0.2)
	})
}

func TestPlanDayFirstReading(t *testing.T) {
	loc := planSydney(t)
	d := openPlanDays("", loc)
	reset := planAt(loc, 2027, 1, 4, 11, 0)
	now := planAt(loc, 2026, 12, 29, 9, 0)
	d.observe(planReading("codex", "week", 0.4, reset), now)
	day, ok := d.day("codex", "", now)
	if !ok {
		t.Fatal("day answered no window")
	}
	planNear(t, "Today", day.Today, 0)
	planNear(t, "Share", day.Share, 0.6/7)
}

func TestPlanDayTieBreakIsDeterministic(t *testing.T) {
	loc := planSydney(t)
	now := planAt(loc, 2026, 12, 29, 9, 0)
	reset := planAt(loc, 2027, 1, 5, 11, 0)
	for i := 0; i < 50; i++ {
		d := openPlanDays("", loc)
		d.observe(contract.ProviderUsage{
			Provider: "antigravity",
			Windows: []contract.UsageWindow{
				{Label: "week", Used: 0.5, ResetAt: reset.UTC().Format(time.RFC3339)},
				{Label: "week, Claude and GPT", Used: 0.5, ResetAt: reset.UTC().Format(time.RFC3339)},
			},
		}, now)
		day, ok := d.day("antigravity", "", now)
		if !ok {
			t.Fatal("day answered no window")
		}
		if day.Window != "week" {
			t.Fatalf("Window = %q, want week on an equal-room tie", day.Window)
		}
	}
}

func TestPlanDayPicksTheTighterWindow(t *testing.T) {
	loc := planSydney(t)
	d := openPlanDays("", loc)
	now := planAt(loc, 2026, 12, 29, 9, 0)
	weekReset := planAt(loc, 2027, 1, 5, 11, 0)
	monthReset := planAt(loc, 2027, 2, 1, 11, 0)
	d.observe(contract.ProviderUsage{
		Provider: "codex",
		Windows: []contract.UsageWindow{
			{Label: "week", Used: 0.9, ResetAt: weekReset.UTC().Format(time.RFC3339)},
			{Label: "month", Used: 0.2, ResetAt: monthReset.UTC().Format(time.RFC3339)},
		},
	}, now)
	day, ok := d.day("codex", "", now)
	if !ok {
		t.Fatal("day answered no window")
	}
	if day.Window != "week" {
		t.Fatalf("Window = %q, want week", day.Window)
	}
}

func TestPlanDaySkipsAPassedWindow(t *testing.T) {
	loc := planSydney(t)
	d := openPlanDays("", loc)
	now := planAt(loc, 2026, 12, 29, 9, 0)
	weekReset := now.Add(2 * time.Hour)
	monthReset := planAt(loc, 2027, 1, 20, 11, 0)
	d.observe(contract.ProviderUsage{
		Provider: "codex",
		Windows: []contract.UsageWindow{
			{Label: "week", Used: 0.9, ResetAt: weekReset.UTC().Format(time.RFC3339)},
			{Label: "month", Used: 0.2, ResetAt: monthReset.UTC().Format(time.RFC3339)},
		},
	}, now)

	later := weekReset.Add(time.Minute)
	day, ok := d.day("codex", "", later)
	if !ok {
		t.Fatal("day answered no window")
	}
	if day.Window != "month" {
		t.Fatalf("Window = %q, want month once the week reset has passed", day.Window)
	}
	if !d.choose("codex", contract.ProviderShareIgnore, later) {
		t.Fatal("choose ignore refused")
	}
	after, _ := d.day("codex", "", later)
	if !after.Ignored {
		t.Fatal("Ignored = false after ignoring a provider whose week passed")
	}
	if after.DaysLeft <= 1 {
		t.Fatalf("DaysLeft = %d, want the month's days", after.DaysLeft)
	}
}

func TestPlanDaysSurviveARestart(t *testing.T) {
	loc := planSydney(t)
	dir := t.TempDir()
	reset := planAt(loc, 2027, 1, 4, 11, 0)
	now := planAt(loc, 2026, 12, 29, 9, 0)

	d := openPlanDays(dir, loc)
	d.observe(planReading("codex", "week", 0, reset), now)
	d.observe(planReading("codex", "week", 0.2, reset), now.Add(time.Hour))
	d.choose("codex", contract.ProviderShareMore, now.Add(time.Hour))

	reopened := openPlanDays(dir, loc)
	day, ok := reopened.day("codex", "", now.Add(2*time.Hour))
	if !ok {
		t.Fatal("day answered no window after a restart")
	}
	planNear(t, "Today", day.Today, 0.2)
	if day.Added != 1 {
		t.Fatalf("Added = %d, want 1", day.Added)
	}
}

func TestPlanDaysDamagedFile(t *testing.T) {
	loc := planSydney(t)
	dir := t.TempDir()
	path := filepath.Join(dir, planDaysFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write damaged ledger: %v", err)
	}
	d := openPlanDays(dir, loc)
	if _, ok := d.day("codex", "", time.Now()); ok {
		t.Fatal("damaged ledger answered a window")
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Fatalf("damaged ledger was not moved aside: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("damaged ledger still at %s", path)
	}
}
