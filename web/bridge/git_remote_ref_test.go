package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// remoteRefRunner builds a git runner whose exec seam answers one fixed
// output and error, recording the arguments git would have been given.
func remoteRefRunner(out string, err error, seen *[]string) *gitRunner {
	return &gitRunner{
		bin:        "git",
		askpassBin: "/bin/askpass",
		exec: func(dir string, env []string, args ...string) ([]byte, error) {
			if seen != nil {
				*seen = append(*seen, strings.Join(args, " "))
			}
			return []byte(out), err
		},
	}
}

func TestRemoteRefReadsTheBranch(t *testing.T) {
	var seen []string
	g := remoteRefRunner("abc123\trefs/heads/main\n", nil, &seen)
	got, err := g.remoteRef(context.Background(), Credential{Kind: "none"}, "https://host/r", "main")
	if err != nil {
		t.Fatalf("remoteRef: %v", err)
	}
	if got != "abc123" {
		t.Fatalf("remoteRef = %q, want abc123", got)
	}
	if len(seen) != 1 || !strings.Contains(seen[0], "ls-remote https://host/r refs/heads/main") {
		t.Fatalf("git args = %v, want ls-remote of the branch", seen)
	}
}

func TestRemoteRefOfAnAbsentBranchIsEmpty(t *testing.T) {
	g := remoteRefRunner("def456\trefs/heads/other\n", nil, nil)
	got, err := g.remoteRef(context.Background(), Credential{Kind: "none"}, "https://host/r", "main")
	if err != nil {
		t.Fatalf("remoteRef: %v", err)
	}
	if got != "" {
		t.Fatalf("remoteRef of an absent branch = %q, want empty", got)
	}
}

func TestRemoteRefFailureIsSortedByItsWords(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want factoryObserveClass
	}{
		{"network fault", "fatal: unable to access 'https://x/': Could not resolve host: x\n", observeTransient},
		{"refused sign-in", "fatal: Authentication failed for 'https://x/'\n", observePermanent},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := remoteRefRunner(tc.out, errors.New("exit status 128"), nil)
			_, err := g.remoteRef(context.Background(), Credential{Kind: "none"}, "https://x/", "main")
			if err == nil {
				t.Fatal("remoteRef succeeded, want a failure")
			}
			if !strings.Contains(err.Error(), strings.TrimSpace(tc.out)) {
				t.Fatalf("error %q does not carry git's words", err)
			}
			if got, _ := classifyObservationFailure(context.Background(), err, time.Now()); got != tc.want {
				t.Fatalf("classified %d, want %d", got, tc.want)
			}
		})
	}
}

func TestRemoteRefHidesAPassword(t *testing.T) {
	const address = "https://name:word@host/r"
	out := "fatal: unable to access '" + address + "/': Could not resolve host: host\n"
	execErr := errors.New("git ls-remote " + address + " refs/heads/main: exit status 128")
	g := remoteRefRunner(out, execErr, nil)
	_, err := g.remoteRef(context.Background(), Credential{Kind: "none"}, address, "main")
	if err == nil {
		t.Fatal("remoteRef succeeded, want a failure")
	}
	msg := err.Error()
	if strings.Contains(msg, "name") || strings.Contains(msg, "word") {
		t.Fatalf("error leaks the address's credentials: %q", msg)
	}
	if !strings.Contains(msg, "host") {
		t.Fatalf("error lost the host: %q", msg)
	}
}

// A cancelled context keeps its own error through the failure, so a caller can
// still tell a killed git from one that refused.
func TestRemoteRefFailureKeepsTheContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g := remoteRefRunner("", errors.New("signal: killed"), nil)
	_, err := g.remoteRef(ctx, Credential{Kind: "none"}, "https://host/r", "main")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v does not match context.Canceled", err)
	}
}

func TestGitFailureDetailIsShort(t *testing.T) {
	long := strings.Repeat("é", 5000) // 10,000 bytes of two-byte characters
	got := gitFailureDetail([]byte(long))
	if got == "" {
		t.Fatal("gitFailureDetail dropped everything")
	}
	if len(got) > gitFailureDetailLimit {
		t.Fatalf("gitFailureDetail kept %d bytes, want at most %d", len(got), gitFailureDetailLimit)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("gitFailureDetail cut inside a character: %q", got)
	}
	if !strings.HasSuffix(long, got) {
		t.Fatal("gitFailureDetail did not keep the end of git's output")
	}
	if multiline := gitFailureDetail([]byte("one\ntwo\r\nthree\n")); multiline != "one two three" {
		t.Fatalf("gitFailureDetail joined lines as %q", multiline)
	}
}
