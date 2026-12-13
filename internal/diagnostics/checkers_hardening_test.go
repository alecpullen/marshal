package diagnostics

import (
	"context"
	"strings"
	"testing"
)

func TestCheckerEmptyCommandDoesNotPanic(t *testing.T) {
	for _, tmpl := range []string{"", "   ", "\t\n "} {
		c := NewChecker(map[string]string{"go": tmpl})
		called := false
		c.runner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
			called = true
			return nil, nil
		}
		out, err := c.Check("/repo", []string{"a.go"}, "go")
		if err != nil {
			t.Fatalf("Check(%q): %v", tmpl, err)
		}
		if out != "" || called {
			t.Fatalf("Check(%q) = %q (ran=%v), want disabled", tmpl, out, called)
		}
	}
}

func TestCheckerPreservesSpacesInPackagePath(t *testing.T) {
	c := NewChecker(map[string]string{"go": "go vet {package}"})
	var gotArgs []string
	c.runner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		gotArgs = args
		return nil, nil
	}
	if _, err := c.Check("/repo", []string{"my dir/a.go"}, "go"); err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []string{"vet", "./my dir"}
	if len(gotArgs) != len(want) {
		t.Fatalf("args = %q, want %q (the package path must stay one argument)", gotArgs, want)
	}
	for i := range want {
		if gotArgs[i] != want[i] {
			t.Fatalf("args = %q, want %q", gotArgs, want)
		}
	}
	if strings.Contains(strings.Join(gotArgs, " "), "  ") {
		t.Fatalf("args lost their shape: %q", gotArgs)
	}
}
