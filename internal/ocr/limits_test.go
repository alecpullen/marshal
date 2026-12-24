package ocr

import (
	"strings"
	"testing"
	"time"
)

func TestLimitsDefaults(t *testing.T) {
	got := Limits{}.resolved()
	if got.MaxTokens != 150000 || got.Concurrency != 2 || got.Timeout != MaxWallTime {
		t.Fatalf("resolved() = %+v, want 150000 / 2 / %s", got, MaxWallTime)
	}
	if MaxWallTime != 10*time.Minute {
		t.Fatalf("MaxWallTime = %s, want 10m", MaxWallTime)
	}
	// A set field is not overwritten by the default.
	set := Limits{MaxTokens: 4000000, Concurrency: 5, Timeout: 20 * time.Minute}.resolved()
	if set.MaxTokens != 4000000 || set.Concurrency != 5 || set.Timeout != 20*time.Minute {
		t.Fatalf("resolved() = %+v", set)
	}
}

func TestLimitsBounds(t *testing.T) {
	base := Limits{MaxTokens: 150000, Concurrency: 2, Timeout: 10 * time.Minute}
	cases := []struct {
		name string
		mut  func(*Limits)
		ok   bool
	}{
		{"max_tokens at minimum", func(l *Limits) { l.MaxTokens = MinMaxTokens }, true},
		{"max_tokens below minimum", func(l *Limits) { l.MaxTokens = MinMaxTokens - 1 }, false},
		{"max_tokens at maximum", func(l *Limits) { l.MaxTokens = MaxMaxTokens }, true},
		{"max_tokens above maximum", func(l *Limits) { l.MaxTokens = MaxMaxTokens + 1 }, false},
		{"concurrency at minimum", func(l *Limits) { l.Concurrency = 1 }, true},
		{"concurrency below minimum", func(l *Limits) { l.Concurrency = 0 }, false},
		{"concurrency at maximum", func(l *Limits) { l.Concurrency = MaxConcurrency }, true},
		{"concurrency above maximum", func(l *Limits) { l.Concurrency = MaxConcurrency + 1 }, false},
		{"timeout at minimum", func(l *Limits) { l.Timeout = time.Minute }, true},
		{"timeout below minimum", func(l *Limits) { l.Timeout = time.Minute - time.Nanosecond }, false},
		{"timeout at maximum", func(l *Limits) { l.Timeout = MaxTimeout }, true},
		{"timeout above maximum", func(l *Limits) { l.Timeout = MaxTimeout + time.Nanosecond }, false},
	}
	if MaxTimeout != 60*time.Minute {
		t.Fatalf("MaxTimeout = %s, want 60m", MaxTimeout)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := base
			tc.mut(&l)
			err := l.validate()
			if tc.ok && err != nil {
				t.Fatalf("validate(%+v) = %v, want nil", l, err)
			}
			if !tc.ok {
				if err == nil {
					t.Fatalf("validate(%+v) = nil, want %s", l, CodeInvalidRequest)
				}
				wantCode(t, err, CodeInvalidRequest)
			}
		})
	}
}

// TestALimitAboveTheBoundIsRefused pins the widened C3 bounds and refuses one
// step past each of them.
func TestALimitAboveTheBoundIsRefused(t *testing.T) {
	if MaxMaxTokens != 40_000_000 {
		t.Fatalf("MaxMaxTokens = %d, want 40000000", MaxMaxTokens)
	}
	if MaxTimeout != 60*time.Minute {
		t.Fatalf("MaxTimeout = %s, want 60m", MaxTimeout)
	}
	if MaxLeaseWait != 20*time.Minute {
		t.Fatalf("MaxLeaseWait = %s, want 20m", MaxLeaseWait)
	}
	atBound := Limits{MaxTokens: MaxMaxTokens, Concurrency: 2, Timeout: MaxTimeout}
	if err := atBound.validate(); err != nil {
		t.Fatalf("validate(at bound) = %v, want nil", err)
	}
	overTokens := atBound
	overTokens.MaxTokens = MaxMaxTokens + 1
	if err := overTokens.validate(); CodeOf(err) != CodeInvalidRequest {
		t.Fatalf("validate(max_tokens + 1) = %v, want %s", err, CodeInvalidRequest)
	}
	overTimeout := atBound
	overTimeout.Timeout = MaxTimeout + time.Second
	if err := overTimeout.validate(); CodeOf(err) != CodeInvalidRequest {
		t.Fatalf("validate(timeout + 1s) = %v, want %s", err, CodeInvalidRequest)
	}
}

// digestFixtureSpec is a fixed, filesystem-independent profile spec whose
// digest is pinned to the value computed before limits were added.
func digestFixtureSpec() ProfileSpec {
	return ProfileSpec{
		Alias:        "local",
		Binary:       "/opt/ocr/bin/ocr",
		BinarySHA256: strings.Repeat("a", 64),
		Version:      "1.0.0",
		Provider:     "local",
		Model:        "qwen3-coder",
		Endpoint:     "http://127.0.0.1:11434/v1",
		SecretEnv:    "OCR_TEST_API_KEY",
		Rule:         "/home/user/rule.json",
		RuleSHA256:   strings.Repeat("b", 64),
		Projects:     []string{"/home/user/src/app"},
	}
}

func TestDigestUnchangedWithoutLimits(t *testing.T) {
	const want = "e32a760efc68f77105cbf8bca0e4a918a10ae70a9df869d26271ab7e7316f6b5"
	spec := digestFixtureSpec()
	if got := spec.Digest(); got != want {
		t.Fatalf("digest without limits = %s, want pinned %s", got, want)
	}
	// An explicitly zero Limits resolves to the same defaults and digest.
	spec.Limits = Limits{}
	if got := spec.Digest(); got != want {
		t.Fatalf("digest with zero Limits = %s, want pinned %s", got, want)
	}
	// Defaults set explicitly are the same digest too.
	spec.Limits = Limits{MaxTokens: 150000, Concurrency: 2, Timeout: MaxWallTime}
	if got := spec.Digest(); got != want {
		t.Fatalf("digest with explicit defaults = %s, want pinned %s", got, want)
	}
}

func TestDigestChangesWithEachLimit(t *testing.T) {
	base := digestFixtureSpec().Digest()
	cases := []struct {
		name   string
		limits Limits
	}{
		{"max_tokens", Limits{MaxTokens: 4000000}},
		{"concurrency", Limits{Concurrency: 5}},
		{"timeout", Limits{Timeout: 20 * time.Minute}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := digestFixtureSpec()
			spec.Limits = tc.limits
			if got := spec.Digest(); got == base {
				t.Fatalf("digest unchanged when %s changed", tc.name)
			}
		})
	}
}
