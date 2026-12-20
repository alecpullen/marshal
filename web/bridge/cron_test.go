package bridge

import (
	"testing"
	"time"
)

func utc(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestCronNext(t *testing.T) {
	cases := []struct{ expr, after, want string }{
		{"* * * * *", "2026-01-01 00:00", "2026-01-01 00:01"},
		{"*/15 * * * *", "2026-01-01 00:14", "2026-01-01 00:15"},
		{"*/15 * * * *", "2026-01-01 00:45", "2026-01-01 01:00"},
		{"5 4 * * *", "2026-01-01 04:05", "2026-01-02 04:05"},
		{"0 9-17/4 * * *", "2026-01-01 10:00", "2026-01-01 13:00"},
		{"0,30 8 * * *", "2026-01-01 08:00", "2026-01-01 08:30"},
		{"0 0 1 * *", "2026-01-15 12:00", "2026-02-01 00:00"},
		{"0 0 * 3 *", "2026-04-01 00:00", "2027-03-01 00:00"},
		{"30 23 31 12 *", "2026-12-31 23:30", "2027-12-31 23:30"},
		// 2026-01-04 is a Sunday.
		{"0 0 * * 0", "2026-01-01 00:00", "2026-01-04 00:00"},
		{"0 0 * * 7", "2026-01-01 00:00", "2026-01-04 00:00"},
		{"@hourly", "2026-01-01 00:10", "2026-01-01 01:00"},
		{"@daily", "2026-01-01 00:10", "2026-01-02 00:00"},
		{"@weekly", "2026-01-01 00:10", "2026-01-04 00:00"},
		// Both day fields restricted: the 15th OR a Monday (POSIX).
		{"0 0 15 * 1", "2026-01-01 00:00", "2026-01-05 00:00"},
		{"0 0 15 * 1", "2026-01-12 00:00", "2026-01-15 00:00"},
		// Leap day rollover.
		{"0 0 29 2 *", "2026-01-01 00:00", "2028-02-29 00:00"},
	}
	for _, c := range cases {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Errorf("%q: %v", c.expr, err)
			continue
		}
		if got := cr.Next(utc(c.after)); !got.Equal(utc(c.want)) {
			t.Errorf("%q after %s = %s, want %s", c.expr, c.after, got.Format("2006-01-02 15:04"), c.want)
		}
	}
}

func TestCronNextIsStrictlyAfter(t *testing.T) {
	cr, _ := ParseCron("0 * * * *")
	at := utc("2026-01-01 05:00")
	if got := cr.Next(at); !got.Equal(utc("2026-01-01 06:00")) {
		t.Fatalf("Next(05:00) = %v", got)
	}
}

func TestCronNextImpossible(t *testing.T) {
	cr, err := ParseCron("0 0 30 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if got := cr.Next(utc("2026-01-01 00:00")); !got.IsZero() {
		t.Fatalf("Feb 30 matched %v", got)
	}
}

func TestParseCronNamesAndAliases(t *testing.T) {
	cases := []struct{ expr, after, want string }{
		{"@midnight", "2026-01-01 00:10", "2026-01-02 00:00"},
		{"@monthly", "2026-01-15 12:00", "2026-02-01 00:00"},
		{"@yearly", "2026-01-01 00:10", "2027-01-01 00:00"},
		{"@annually", "2026-01-01 00:10", "2027-01-01 00:00"},
		// 2026-01-02 is a Friday; the next weekday is Monday the 5th.
		{"0 9 * * MON-FRI", "2026-01-02 09:10", "2026-01-05 09:00"},
		{"0 9 * * mon-fri", "2026-01-02 09:10", "2026-01-05 09:00"},
		{"0 9 * * MON-FRI/2", "2026-01-05 09:10", "2026-01-07 09:00"},
		{"0 8 1 JAN,JUL *", "2026-02-01 00:00", "2026-07-01 08:00"},
		{"0 8 1 Jan,Jul *", "2026-07-01 08:00", "2027-01-01 08:00"},
		{"0 8 * DEC sun", "2026-01-01 00:00", "2026-12-06 08:00"},
	}
	for _, c := range cases {
		cr, err := ParseCron(c.expr)
		if err != nil {
			t.Errorf("%q: %v", c.expr, err)
			continue
		}
		if got := cr.Next(utc(c.after)); !got.Equal(utc(c.want)) {
			t.Errorf("%q after %s = %s, want %s", c.expr, c.after, got.Format("2006-01-02 15:04"), c.want)
		}
	}
	for _, expr := range []string{
		"0 9 * * FUNDAY", "0 9 * * MON-FOO", "0 8 1 JANUARY *", "0 8 1 J *",
		"0 8 1 JAN-FOO *", "0 8 1 1 JAN", "@annual", "@yearly 5",
	} {
		if _, err := ParseCron(expr); err == nil {
			t.Errorf("%q parsed, want an error", expr)
		}
	}
}

func TestCronNextInTimezoneAndDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	syd, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	cases := []struct {
		name  string
		expr  string
		loc   *time.Location
		after string
		want  []string
	}{
		// EST through Friday, then EDT on Monday the 9th, after the
		// spring-forward transition on the 8th.
		{"new york across spring-forward", "0 9 * * MON-FRI", ny, "2026-03-05 12:00",
			[]string{"2026-03-05 14:00", "2026-03-06 14:00", "2026-03-09 13:00"}},
		// AEDT through Thursday and Friday, then AEST on Monday the 6th,
		// after the fall-back transition on the 5th.
		{"sydney across fall-back", "0 9 * * MON-FRI", syd, "2026-04-01 00:00",
			[]string{"2026-04-01 22:00", "2026-04-02 22:00", "2026-04-05 23:00"}},
		// 02:30 on 2026-03-08 does not exist in New York: the fire is
		// skipped rather than moved, so the next is Monday the 9th.
		{"new york spring-forward gap", "30 2 * * *", ny, "2026-03-07 12:00",
			[]string{"2026-03-09 06:30", "2026-03-10 06:30"}},
		// 02:30 on 2026-04-05 happens twice in Sydney: each of its
		// instants fires, then the next day's once.
		{"sydney fall-back repeat", "30 2 * * *", syd, "2026-04-04 12:00",
			[]string{"2026-04-04 15:30", "2026-04-04 16:30", "2026-04-05 16:30"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cr, err := ParseCron(c.expr)
			if err != nil {
				t.Fatal(err)
			}
			at := utc(c.after)
			for i, want := range c.want {
				got := cr.NextIn(at, c.loc)
				if got.IsZero() || !got.Equal(utc(want)) {
					t.Fatalf("%q fire %d after %s = %s, want %s", c.expr, i, at.Format("2006-01-02 15:04"),
						got.Format("2006-01-02 15:04"), want)
				}
				if got.Location() != time.UTC {
					t.Fatalf("%q returned a %s time, want UTC", c.expr, got.Location())
				}
				if !got.After(at) {
					t.Fatalf("%q fire %d = %s is not after %s", c.expr, i, got, at)
				}
				at = got
			}
		})
	}
	// A schedule whose wall time never exists still ends inside five years
	// rather than looping.
	cr, err := ParseCron("0 0 30 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if got := cr.NextIn(utc("2026-01-01 00:00"), ny); !got.IsZero() {
		t.Fatalf("February 30 in New York matched %v", got)
	}
}

func TestParseCronInvalid(t *testing.T) {
	for _, expr := range []string{
		"", "* * * *", "* * * * * *", "60 * * * *", "* 24 * * *", "* * 0 * *",
		"* * 32 * *", "* * * 13 *", "* * * * 8", "a * * * *", "*/0 * * * *",
		"5-1 * * * *", "1- * * * *", "*/x * * * *", "@annual",
	} {
		if _, err := ParseCron(expr); err == nil {
			t.Errorf("%q parsed, want an error", expr)
		}
	}
}
