package bridge

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStatusAwaitsAPerson(t *testing.T) {
	const decision = "328 added — waiting for your decision"
	cases := []struct {
		name        string
		state       string
		description string
		want        string
	}{
		{"decision", "failure", decision, decision},
		{"decision upper case", "FAILURE", strings.ToUpper(decision), strings.ToUpper(decision)},
		{"awaiting approval", "pending", "Awaiting approval", "Awaiting approval"},
		{"success never waits", "success", decision, ""},
		{"rejected", "failure", "3 changes rejected", ""},
		{"empty description", "failure", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryStatusAwaits(tc.state, tc.description); got != tc.want {
				t.Fatalf("factoryStatusAwaits(%q, %q) = %q, want %q", tc.state, tc.description, got, tc.want)
			}
		})
	}
}

func TestStatusAwaitsIsCut(t *testing.T) {
	// The phrase puts the cut in the middle of a two-byte rune, so a cut that
	// did not respect rune boundaries would leave invalid UTF-8.
	description := "waiting for approval " + strings.Repeat("é", 300)
	got := factoryStatusAwaits("failure", description)
	if len(got) > 512 {
		t.Fatalf("cut to %d bytes, want at most 512", len(got))
	}
	if len(got) != 511 {
		t.Fatalf("cut to %d bytes, want 511 on the rune boundary", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("cut description is not valid UTF-8: %q", got)
	}
	if !strings.HasPrefix(got, "waiting for approval") {
		t.Fatalf("cut description lost its words: %q", got)
	}
}
