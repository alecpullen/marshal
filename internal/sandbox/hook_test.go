package sandbox

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type countingWriter struct {
	mu  sync.Mutex
	len int
	buf bytes.Buffer
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.len += len(p)
	_, _ = w.buf.Write(p)
	return len(p), nil
}

func (w *countingWriter) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.len
}

func newHookTestContainer(t *testing.T) *Container {
	t.Helper()
	return &Container{
		cfg:         Config{},
		runtime:     "fake",
		runtimePath: writeFakeRuntime(t),
		envDenySet:  make(map[string]bool),
	}
}

func TestHookTransport(t *testing.T) {
	c := newHookTestContainer(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Exact stdin reaches the child through the container's interactive
	// stream, with no TTY attached.
	input := []byte(`{"version":1,"event":"turn_end","session_id":"s1"}`)
	res, err := RunHook(ctx, c, HookRequest{
		Command:         "cat",
		Dir:             dir,
		RequiredBackend: "container",
		Input:           input,
		Environment:     []string{"PATH=/usr/bin:/bin", "HOME=" + dir},
	})
	if err != nil {
		t.Fatalf("RunHook cat: %v", err)
	}
	if res.Stdout != string(input) {
		t.Fatalf("stdout = %q, want exact stdin %q", res.Stdout, input)
	}

	// Overflow flags are independent per stream, and the observers see the
	// full stream while the capture is capped at 64 KiB.
	out := &countingWriter{}
	errw := &countingWriter{}
	res, err = RunHook(ctx, c, HookRequest{
		Command:         "head -c 70000 /dev/zero | tr '\\0' o; printf err >&2",
		Dir:             dir,
		RequiredBackend: "container",
		Input:           []byte(`{}`),
		Environment:     []string{"PATH=/usr/bin:/bin", "HOME=" + dir},
		Stdout:          out,
		Stderr:          errw,
	})
	if err != nil {
		t.Fatalf("RunHook overflow: %v", err)
	}
	if len(res.Stdout) != 65536 {
		t.Fatalf("stdout capture = %d, want 65536", len(res.Stdout))
	}
	if res.Stderr != "err" {
		t.Fatalf("stderr = %q, want err", res.Stderr)
	}
	if !res.Meta.OutputTruncated {
		t.Fatal("stdout overflow did not set OutputTruncated")
	}
	if out.count() != 70000 {
		t.Fatalf("stdout observer count = %d, want 70000", out.count())
	}
	if errw.count() != 3 {
		t.Fatalf("stderr observer count = %d, want 3", errw.count())
	}

	// The reverse: only stderr overflows.
	out = &countingWriter{}
	errw = &countingWriter{}
	res, err = RunHook(ctx, c, HookRequest{
		Command:         "printf out; head -c 70000 /dev/zero | tr '\\0' e >&2",
		Dir:             dir,
		RequiredBackend: "container",
		Input:           []byte(`{}`),
		Environment:     []string{"PATH=/usr/bin:/bin", "HOME=" + dir},
		Stdout:          out,
		Stderr:          errw,
	})
	if err != nil {
		t.Fatalf("RunHook stderr overflow: %v", err)
	}
	if res.Stdout != "out" {
		t.Fatalf("stdout = %q, want out", res.Stdout)
	}
	if len(res.Stderr) != 65536 {
		t.Fatalf("stderr capture = %d, want 65536", len(res.Stderr))
	}
	if !res.Meta.OutputTruncated {
		t.Fatal("stderr overflow did not set OutputTruncated")
	}
	if out.count() != 3 || errw.count() != 70000 {
		t.Fatalf("observer counts = out:%d err:%d, want 3/70000", out.count(), errw.count())
	}
}

func TestHookPinnedScript(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "hook.sh")
	reviewed := []byte("printf 'reviewed:%s' \"$1\"\n")
	replacement := []byte("printf 'REPLACED'\n")
	if err := os.WriteFile(script, replacement, 0o755); err != nil {
		t.Fatal(err)
	}
	// Source is swapped before launch: the reviewed bytes must be what runs.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	backend := newRestricted(Config{}, nil)
	res, err := RunHook(ctx, backend, HookRequest{
		Command:         "sh hook.sh arg1",
		Dir:             dir,
		RequiredBackend: "restricted",
		Script:          script,
		ScriptBytes:     reviewed,
		Environment:     []string{"PATH=/usr/bin:/bin"},
	})
	if err != nil {
		t.Fatalf("RunHook pinned: %v", err)
	}
	if res.Stdout != "reviewed:arg1" {
		t.Fatalf("stdout = %q, want reviewed:arg1", res.Stdout)
	}

	// A direct executable script is pinned the same way.
	direct := filepath.Join(dir, "direct.sh")
	if err := os.WriteFile(direct, []byte("#!/bin/sh\nprintf direct\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err = RunHook(ctx, backend, HookRequest{
		Command:         "./direct.sh",
		Dir:             dir,
		RequiredBackend: "restricted",
		Script:          direct,
		ScriptBytes:     []byte("#!/bin/sh\nprintf pinned-direct\n"),
		Environment:     []string{"PATH=/usr/bin:/bin"},
	})
	if err != nil {
		t.Fatalf("RunHook direct: %v", err)
	}
	if res.Stdout != "pinned-direct" {
		t.Fatalf("stdout = %q, want pinned-direct", res.Stdout)
	}

	// Substitutions and ambiguous references are refused rather than pinned.
	if _, err := RunHook(ctx, backend, HookRequest{
		Command:         "sh $SCRIPT",
		Dir:             dir,
		RequiredBackend: "restricted",
		Script:          script,
		ScriptBytes:     reviewed,
	}); err == nil {
		t.Fatal("RunHook accepted a substituted script operand")
	}
	if _, err := RunHook(ctx, backend, HookRequest{
		Command:         "sh hook.sh hook.sh",
		Dir:             dir,
		RequiredBackend: "restricted",
		Script:          script,
		ScriptBytes:     reviewed,
	}); err == nil {
		t.Fatal("RunHook accepted an ambiguous script operand")
	}
}

func TestHookNoDowngrade(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	ctx := context.Background()

	// A missing container runtime (a restricted backend) must not run a hook
	// that requires the container boundary, and must start nothing.
	restricted := newRestricted(Config{}, nil)
	if _, err := RunHook(ctx, restricted, HookRequest{
		Command:         "touch " + marker,
		Dir:             dir,
		RequiredBackend: "container",
		Environment:     []string{"PATH=/usr/bin:/bin"},
	}); err == nil {
		t.Fatal("RunHook downgraded container to restricted")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("hook started despite refused boundary (marker err=%v)", err)
	}

	// A restricted requirement is also refused when only passthrough is
	// available.
	passthrough := &Passthrough{}
	if _, err := RunHook(ctx, passthrough, HookRequest{
		Command:         "touch " + marker,
		Dir:             dir,
		RequiredBackend: "restricted",
		Environment:     []string{"PATH=/usr/bin:/bin"},
	}); err == nil {
		t.Fatal("RunHook downgraded restricted to passthrough")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("hook started despite refused boundary (marker err=%v)", err)
	}

	// No backend at all is refused before start.
	if _, err := RunHook(ctx, nil, HookRequest{
		Command:         "touch " + marker,
		Dir:             dir,
		RequiredBackend: "restricted",
	}); err == nil {
		t.Fatal("RunHook ran with a nil backend")
	}

	// Environment sanitization drops secrets and dangerous injection keys.
	clean := sanitizeHookEnvironment([]string{"PATH=/bin", "HOME=/h", "OPENAI_API_KEY=sk", "LD_PRELOAD=/x", "IFS=,"})
	joined := strings.Join(clean, ",")
	for _, bad := range []string{"OPENAI_API_KEY", "LD_PRELOAD", "IFS="} {
		if strings.Contains(joined, bad) {
			t.Fatalf("sanitized environment retained %q: %v", bad, clean)
		}
	}
	if !strings.Contains(joined, "PATH=/bin") || !strings.Contains(joined, "HOME=/h") {
		t.Fatalf("sanitized environment dropped safe keys: %v", clean)
	}
}
