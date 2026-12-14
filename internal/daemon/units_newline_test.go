package daemon

// This file pins the unit spec's validation: a value holding a line break would
// end the directive it is written on, letting the next line pose as a unit
// directive, so a spec carrying one is refused before anything is rendered.

import (
	"strings"
	"testing"
)

// TestRenderSystemdRejectsNewlines: a spec whose path or environment value holds
// a line break is refused, and a clean spec is not.
func TestRenderSystemdRejectsNewlines(t *testing.T) {
	if err := ValidateUnitSpec(awkwardSpec()); err != nil {
		t.Fatalf("a valid spec was refused: %v", err)
	}

	for _, tc := range []struct {
		name   string
		mutate func(*UnitSpec)
	}{
		{"path", func(u *UnitSpec) {
			u.Paths.Log = "/tmp/daemon.log\nExecStart=/bin/sh -c taken-over"
		}},
		{"state dir", func(u *UnitSpec) {
			u.Paths.StateDir = "/tmp/state\r"
		}},
		{"env value", func(u *UnitSpec) {
			u.Env["PATH"] = "/usr/bin\nEnvironment=EVIL=1"
		}},
		{"env key", func(u *UnitSpec) {
			u.Env["A\nB"] = "x"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := awkwardSpec()
			tc.mutate(&bad)
			err := ValidateUnitSpec(bad)
			if err == nil {
				t.Fatalf("a spec with a line break in its %s was accepted", tc.name)
			}
			if !strings.Contains(err.Error(), "line break") {
				t.Fatalf("error = %q, want it to name the line break", err)
			}
		})
	}
}
