package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeMarshal writes an executable standing in for the marshal binary and
// returns its path.
func fakeMarshal(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "marshal")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestStoredTranscriptIsReadByTheMarshalBinaryInTheProject(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reply := string(stackJSON(t, "sess-impl-1"))
	f := testFleet(t)
	// The script answers only when asked for this session, from the worker's
	// own project directory.
	f.marshalBin = fakeMarshal(t, `[ "$1" = transcript ] && [ "$2" = sess-impl-1 ] && [ "$(pwd -P)" = "$MARSHAL_TEST_DIR" ] || exit 3
printf '%s' '`+reply+`'`)
	t.Setenv("MARSHAL_TEST_DIR", dir)

	raw, err := f.readStoredTranscript(t.Context(), dir, "sess-impl-1")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(raw) != reply {
		t.Fatalf("read %q, want %q", raw, reply)
	}
}

func TestStoredTranscriptFromAnOlderMarshalIsSaidPlainly(t *testing.T) {
	f := testFleet(t)
	f.marshalBin = fakeMarshal(t, `echo 'marshal: unknown argument "transcript"' >&2; exit 1`)
	_, err := f.readStoredTranscript(t.Context(), t.TempDir(), "s")
	if err == nil || !strings.Contains(err.Error(), "predates `marshal transcript`") {
		t.Fatalf("err = %v", err)
	}

	f.marshalBin = ""
	if _, err := f.readStoredTranscript(t.Context(), t.TempDir(), "s"); err == nil {
		t.Fatal("no binary must be an error the caller turns into unavailable")
	}
}
