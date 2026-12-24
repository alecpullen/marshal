package ocr

import (
	"bytes"
	"context"
	"os"
	"testing"
	"time"
)

// TestRunInvocationKeepsTheWholeOutput: a review's result is the last thing its
// program writes before it exits, so none of it may be lost to the exit.
func TestRunInvocationKeepsTheWholeOutput(t *testing.T) {
	if !platformSupported() {
		t.Skip("the runner does not support this platform")
	}
	inv := &invocation{
		argv: []string{"/bin/sh", "-c", `head -c 60000 /dev/zero | tr '\0' x; echo END`},
		root: t.TempDir(),
		env:  os.Environ(),
	}
	for n := range 150 {
		out := runInvocation(context.Background(), inv, time.Minute, MaxStdoutBytes, MaxStderrBytes)
		if out.code != CodeNone || out.exitCode != 0 {
			t.Fatalf("run %d: code %q, exit %d", n, out.code, out.exitCode)
		}
		if len(out.stdout) != 60004 || !bytes.HasSuffix(out.stdout, []byte("END\n")) {
			t.Fatalf("run %d kept %d of 60004 bytes", n, len(out.stdout))
		}
	}
}
