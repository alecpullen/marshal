package bridge

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron is a parsed five-field schedule in UTC: minute, hour, day of month,
// month, day of week.
type Cron struct {
	min, hour, dom, month, dow uint64
	// domAny and dowAny record a field that was `*`, for the POSIX rule:
	// when both day fields are restricted a day matches either.
	domAny, dowAny bool
}

var cronAliases = map[string]string{
	"@hourly":   "0 * * * *",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@weekly":   "0 0 * * 0",
	"@monthly":  "0 0 1 * *",
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
}

// cronMonthNames and cronDayNames are the three-letter names the month and
// day-of-week fields accept in place of their numbers. They are matched
// without regard to case.
var (
	cronMonthNames = map[string]int{
		"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
		"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
	}
	cronDayNames = map[string]int{
		"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
	}
)

// ParseCron parses a five-field cron expression. Each field supports `*`,
// lists, ranges and `/step`; the month and day-of-week fields also take the
// three-letter names `JAN`-`DEC` and `SUN`-`SAT` in either case. `@hourly`,
// `@daily`, `@midnight`, `@weekly`, `@monthly`, `@yearly` and `@annually`
// are aliases. Day of week is 0-6 with 0 as Sunday (7 also means Sunday).
func ParseCron(expr string) (Cron, error) {
	expr = strings.TrimSpace(expr)
	if a, ok := cronAliases[strings.ToLower(expr)]; ok {
		expr = a
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return Cron{}, fmt.Errorf("cron: want 5 fields, got %d", len(fields))
	}
	var c Cron
	var err error
	if c.min, _, err = parseCronField(fields[0], 0, 59, "minute", nil); err != nil {
		return Cron{}, err
	}
	if c.hour, _, err = parseCronField(fields[1], 0, 23, "hour", nil); err != nil {
		return Cron{}, err
	}
	if c.dom, c.domAny, err = parseCronField(fields[2], 1, 31, "day of month", nil); err != nil {
		return Cron{}, err
	}
	if c.month, _, err = parseCronField(fields[3], 1, 12, "month", cronMonthNames); err != nil {
		return Cron{}, err
	}
	if c.dow, c.dowAny, err = parseCronField(fields[4], 0, 7, "day of week", cronDayNames); err != nil {
		return Cron{}, err
	}
	if c.dow&(1<<7) != 0 { // 7 is Sunday
		c.dow = c.dow&^(1<<7) | 1
	}
	return c, nil
}

// parseCronValue reads one number or, when names is not nil, one three-letter
// name from it, without regard to case.
func parseCronValue(s string, names map[string]int) (int, error) {
	if s == "" {
		return 0, strconv.ErrSyntax
	}
	if names != nil {
		if v, ok := names[strings.ToUpper(s)]; ok {
			return v, nil
		}
	}
	return strconv.Atoi(s)
}

// parseCronField returns the bitset of allowed values and whether the
// field was an unrestricted `*`.
func parseCronField(s string, lo, hi int, name string, names map[string]int) (uint64, bool, error) {
	var set uint64
	star := false
	for _, part := range strings.Split(s, ",") {
		rng, stepText, hasStep := strings.Cut(part, "/")
		step := 1
		if hasStep {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 {
				return 0, false, fmt.Errorf("cron: bad step %q in %s", stepText, name)
			}
			step = n
		}
		a, b := lo, hi
		switch {
		case rng == "*":
			if !hasStep {
				star = true
			}
		case strings.Contains(rng, "-"):
			from, to, _ := strings.Cut(rng, "-")
			var err1, err2 error
			a, err1 = parseCronValue(from, names)
			b, err2 = parseCronValue(to, names)
			if err1 != nil || err2 != nil {
				return 0, false, fmt.Errorf("cron: bad range %q in %s", rng, name)
			}
		default:
			n, err := parseCronValue(rng, names)
			if err != nil {
				return 0, false, fmt.Errorf("cron: bad value %q in %s", rng, name)
			}
			a, b = n, n
			if hasStep {
				b = hi // "5/15" means 5 through the end, every 15
			}
		}
		if a < lo || b > hi || a > b {
			return 0, false, fmt.Errorf("cron: %s must be within %d-%d", name, lo, hi)
		}
		for v := a; v <= b; v += step {
			set |= 1 << uint(v)
		}
	}
	return set, star, nil
}

func (c Cron) dayMatches(t time.Time) bool {
	domOK := c.dom&(1<<uint(t.Day())) != 0
	dowOK := c.dow&(1<<uint(t.Weekday())) != 0
	switch {
	case c.domAny && c.dowAny:
		return true
	case c.domAny:
		return dowOK
	case c.dowAny:
		return domOK
	default:
		return domOK || dowOK
	}
}

// Next returns the first matching minute strictly after `after`, in UTC.
// It returns the zero time when nothing matches within five years (an
// expression like February 30th).
func (c Cron) Next(after time.Time) time.Time {
	return c.NextIn(after, time.UTC)
}

// NextIn returns the first matching minute strictly after `after`, evaluated
// on the wall clock of loc (UTC when loc is nil), as a UTC instant. It
// returns the zero time when nothing matches within five years.
//
// A wall time a spring-forward transition skips has no instant and is
// skipped; a wall time a fall-back transition repeats matches at each of its
// instants. The instants returned are strictly increasing either way.
func (c Cron) NextIn(after time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	at := after.In(loc)
	// The day is stepped on a calendar in UTC: day's date, month and weekday
	// are the wall date in loc, and wallInstants turns a wall time on it into
	// the real instants that show it.
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	limit := day.AddDate(5, 0, 0)
	for ; day.Before(limit); day = day.AddDate(0, 0, 1) {
		if c.month&(1<<uint(day.Month())) == 0 || !c.dayMatches(day) {
			continue
		}
		for h := 0; h < 24; h++ {
			if c.hour&(1<<uint(h)) == 0 {
				continue
			}
			for m := 0; m < 60; m++ {
				if c.min&(1<<uint(m)) == 0 {
					continue
				}
				for _, inst := range wallInstants(day.Year(), day.Month(), day.Day(), h, m, loc) {
					if inst.After(after) {
						return inst.UTC()
					}
				}
			}
		}
	}
	return time.Time{}
}

// wallInstants returns the UTC instants whose wall clock in loc is
// y-mo-d h:m, earliest first. A wall time a spring-forward transition
// skips has none; a wall time a fall-back transition repeats has two.
func wallInstants(y int, mo time.Month, d, h, m int, loc *time.Location) []time.Time {
	wall := time.Date(y, mo, d, h, m, 0, 0, time.UTC)
	var out []time.Time
	// A day either side of the wall time brackets any offset in force at it:
	// both sides agree unless a transition sits at it, and then they are the
	// offsets before and after it. A candidate is kept only when the instant
	// really shows the wall time asked for, which drops the probe that is not
	// in force at it.
	for _, probe := range [2]time.Time{wall.Add(-26 * time.Hour), wall.Add(26 * time.Hour)} {
		_, off := probe.In(loc).Zone()
		inst := wall.Add(-time.Duration(off) * time.Second)
		ly, lmo, ld := inst.In(loc).Date()
		lh, lm, _ := inst.In(loc).Clock()
		if ly != y || lmo != mo || ld != d || lh != h || lm != m {
			continue
		}
		if len(out) == 0 || !out[0].Equal(inst) {
			out = append(out, inst)
		}
	}
	if len(out) == 2 && out[1].Before(out[0]) {
		out[0], out[1] = out[1], out[0]
	}
	return out
}
