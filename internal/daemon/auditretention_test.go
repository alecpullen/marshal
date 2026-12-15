package daemon

import (
	"testing"
	"time"
)

// auditRetentionSpec is a unit that could write the audit retention flag, with
// nothing else set that would change its arguments.
func auditRetentionSpec(days *int) UnitSpec {
	return UnitSpec{
		Webbridge:          "/bin/webbridge",
		Marshal:            "/bin/marshal",
		Paths:              Paths{Socket: "/d/marshal.sock", StateDir: "/d/state", Registry: "/d/fleet.json"},
		IdleSessionTimeout: time.Minute,
		AuditRetentionDays: days,
	}
}

// TestArgsWriteAnAuditRetentionThatKeepsEverything: zero is the operator's
// "keep every record", and it has to reach the daemon. An absent flag means the
// daemon's own 90 days, so a unit that drops a zero sweeps records the operator
// asked to keep (who-did-what D4).
func TestArgsWriteAnAuditRetentionThatKeepsEverything(t *testing.T) {
	zero := 0
	got, ok := flagIn(auditRetentionSpec(&zero).Args(), "--audit-retention-days")
	if !ok {
		t.Fatalf("--audit-retention-days is absent for a unit that keeps everything: %q", auditRetentionSpec(&zero).Args())
	}
	if got != "0" {
		t.Errorf("--audit-retention-days = %q, want 0", got)
	}
}

// TestArgsWriteANonDefaultAuditRetention pins the ordinary case: a window the
// operator chose is written as it stands.
func TestArgsWriteANonDefaultAuditRetention(t *testing.T) {
	days := 30
	got, ok := flagIn(auditRetentionSpec(&days).Args(), "--audit-retention-days")
	if !ok || got != "30" {
		t.Fatalf("--audit-retention-days = %q (present %v), want 30", got, ok)
	}
}

// TestArgsLeaveTheAuditRetentionOutWhereItSaysNothing: a unit that names no
// value, and one that names the daemon's own default, write no flag — so a
// unit installed before the setting existed renders byte-for-byte what it
// always did.
func TestArgsLeaveTheAuditRetentionOutWhereItSaysNothing(t *testing.T) {
	def := 90
	for name, spec := range map[string]UnitSpec{
		"unset":   auditRetentionSpec(nil),
		"default": auditRetentionSpec(&def),
	} {
		if _, ok := flagIn(spec.Args(), "--audit-retention-days"); ok {
			t.Errorf("%s: the unit writes --audit-retention-days: %q", name, spec.Args())
		}
	}
}

// TestSpecFromArgsKeepsAnAuditRetentionZero: reading an installed unit back
// keeps zero as zero rather than as "no value", so a re-render writes the flag
// again instead of silently restoring the 90-day default.
func TestSpecFromArgsKeepsAnAuditRetentionZero(t *testing.T) {
	home := t.TempDir()
	argv := []string{
		"/bin/webbridge",
		"--socket", "/d/marshal.sock",
		"--state-dir", "/d/state",
		"--workspace", "/d/fleet.json",
		"--audit-retention-days", "0",
		"--oauth-refresh",
		"--tunnels",
	}
	spec, err := specFromArgs(DefaultInstance, argv, home)
	if err != nil {
		t.Fatalf("specFromArgs: %v", err)
	}
	if spec.AuditRetentionDays == nil {
		t.Fatal("a unit's --audit-retention-days 0 was read as no value")
	}
	if *spec.AuditRetentionDays != 0 {
		t.Fatalf("AuditRetentionDays = %d, want 0", *spec.AuditRetentionDays)
	}
	if got, ok := flagIn(spec.Args(), "--audit-retention-days"); !ok || got != "0" {
		t.Fatalf("re-rendered --audit-retention-days = %q (present %v), want 0", got, ok)
	}
}

// TestSpecFromArgsKeepsAnAbsentAuditRetentionAbsent: a unit written before the
// setting existed carries no flag, and a re-render must not invent one. Writing
// 0 here would flip the daemon from 90 days to keeping everything.
func TestSpecFromArgsKeepsAnAbsentAuditRetentionAbsent(t *testing.T) {
	home := t.TempDir()
	argv := []string{
		"/bin/webbridge",
		"--socket", "/d/marshal.sock",
		"--state-dir", "/d/state",
		"--workspace", "/d/fleet.json",
		"--oauth-refresh",
		"--tunnels",
	}
	spec, err := specFromArgs(DefaultInstance, argv, home)
	if err != nil {
		t.Fatalf("specFromArgs: %v", err)
	}
	if spec.AuditRetentionDays != nil {
		t.Fatalf("a unit with no flag was read as %d days", *spec.AuditRetentionDays)
	}
	if _, ok := flagIn(spec.Args(), "--audit-retention-days"); ok {
		t.Fatalf("a re-render invented --audit-retention-days: %q", spec.Args())
	}
}
