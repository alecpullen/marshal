package bridge

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// TestRefusalIsItsSentinel: every errors.Is check the bridge already makes
// keeps working, on both sentinels, whether the caller holds the refusal or an
// error that wraps it.
func TestRefusalIsItsSentinel(t *testing.T) {
	config := factoryConfigRefusal("config.implementerRouting", "explicit implementer model required", nil)
	input := factoryInputRefusal("title", "title required")
	for _, tc := range []struct {
		name    string
		err     error
		match   error
		notThis error
	}{
		{"configuration", config, errFactoryConfig, errFactoryInput},
		{"input", input, errFactoryInput, errFactoryConfig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !errors.Is(tc.err, tc.match) {
				t.Fatalf("%v is not its sentinel %v", tc.err, tc.match)
			}
			if errors.Is(tc.err, tc.notThis) {
				t.Fatalf("%v matches the other sentinel %v", tc.err, tc.notThis)
			}
			// The sentinel is found through one more wrapping layer too,
			// because a caller may see the error through fmt.Errorf("%w").
			wrapped := fmt.Errorf("wrapped: %w", tc.err)
			if !errors.Is(wrapped, tc.match) {
				t.Fatalf("a wrapped refusal is not its sentinel: %v", wrapped)
			}
		})
	}
}

// TestRefusalUnwrapsItsCause: the underlying error is kept — for errors.Is and
// for the log — while a refusal without one unwraps to the sentinel alone.
func TestRefusalUnwrapsItsCause(t *testing.T) {
	cause := fmt.Errorf("%w: /tmp/secret-checkout is not a repository", ErrTrustUnavailable)
	refusal := factoryConfigRefusal("config.workspace", "workspace unavailable", cause)
	if !errors.Is(refusal, cause) {
		t.Fatal("the refusal does not unwrap to its cause")
	}
	if !errors.Is(refusal, ErrTrustUnavailable) {
		t.Fatal("the refusal does not unwrap through its cause")
	}
	plain := factoryConfigRefusal("config.workspace", "workspace unavailable", nil)
	if got := len(plain.(*factoryRefusal).Unwrap()); got != 1 {
		t.Fatalf("a refusal without a cause unwraps to %d errors, want the sentinel alone", got)
	}
}

// TestRefusalErrorNamesOnlyTheReason: what a client reads is the sentinel and
// the bridge's own sentence, and never the cause's text.
func TestRefusalErrorNamesOnlyTheReason(t *testing.T) {
	cause := errors.New("open /home/somebody/private/checkout/.marshal/workspaces/w.toml: permission denied")
	for _, tc := range []struct {
		name string
		err  error
		want string
		leak string
	}{
		{"configuration", factoryConfigRefusal("config.workspace", "workspace unavailable", cause),
			errFactoryConfig.Error() + ": workspace unavailable", "permission denied"},
		{"input", factoryInputRefusal("plan", "plan and spec together exceed 1 MiB"),
			errFactoryInput.Error() + ": plan and spec together exceed 1 MiB", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Fatalf("Error() = %q, want %q", got, tc.want)
			}
			if tc.leak != "" && strings.Contains(tc.err.Error(), tc.leak) {
				t.Fatalf("Error() carries the cause's text: %q", tc.err.Error())
			}
		})
	}
}

// TestRefusalInPrefixesTheField: a refusal rewritten for one plan of a
// submission names that plan's position, an empty field becomes the prefix,
// and an error that is not a refusal is left exactly as it was.
func TestRefusalInPrefixesTheField(t *testing.T) {
	prefixed := factoryRefusalIn(factoryInputRefusal("plan", "plan required"), "plans[2]")
	refusal, ok := factoryRefusalOf(prefixed)
	if !ok || refusal.Field != "plans[2].plan" {
		t.Fatalf("prefixed field = %+v, want plans[2].plan", refusal)
	}
	if !errors.Is(prefixed, errFactoryInput) || refusal.Reason != "plan required" {
		t.Fatalf("prefixing lost the refusal's classification or reason: %v", prefixed)
	}
	// The original is untouched: a refusal is a value, and one caller's
	// rewrite must not move the field another caller sees.
	if original, _ := factoryRefusalOf(factoryInputRefusal("plan", "plan required")); original.Field != "plan" {
		t.Fatalf("the source refusal moved to %q", original.Field)
	}
	if got, _ := factoryRefusalOf(factoryRefusalIn(factoryConfigRefusal("", "fleet unavailable", nil), "plans[0]")); got.Field != "plans[0]" {
		t.Fatalf("an empty field became %q, want the prefix alone", got.Field)
	}
	plain := errors.New("not a refusal")
	if got := factoryRefusalIn(plain, "plans[1]"); got != plain {
		t.Fatalf("a plain error was rewritten to %v", got)
	}
}
