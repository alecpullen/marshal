package bridge

// The host's pause as the store keeps it: one durable write, read back by the
// same path as the rest of the host settings, and never cleared by an edit that
// does not mention it.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hostSettingsRaw reads the stored settings file's bytes.
func hostSettingsRaw(t *testing.T, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, factoryHostSettingsFile))
	if err != nil {
		t.Fatalf("read host settings: %v", err)
	}
	return raw
}

// TestFactorySetPauseRoundTrips: a pause written through the store is read back
// with its four fields, and the tag it answers names the bytes on disk.
func TestFactorySetPauseRoundTrips(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	written, etag, err := s.SetFactoryPause(true, "  alec  ", "  investigating the disk  ")
	if err != nil {
		t.Fatalf("set pause: %v", err)
	}
	if !written.Paused {
		t.Fatal("the written record does not say it is paused")
	}
	if written.PausedBy != "alec" || written.PausedReason != "investigating the disk" {
		t.Fatalf("written pause = %+v, want the by and reason trimmed", written)
	}
	if _, err := time.Parse(time.RFC3339, written.PausedAt); err != nil {
		t.Fatalf("paused at %q is not RFC3339: %v", written.PausedAt, err)
	}
	raw := hostSettingsRaw(t, dir)
	if etag != factoryDigest(raw) {
		t.Fatalf("etag %q does not name the bytes on disk %q", etag, factoryDigest(raw))
	}

	read, readTag, err := s.HostSettings()
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !read.Paused || read.PausedAt != written.PausedAt || read.PausedBy != written.PausedBy || read.PausedReason != written.PausedReason {
		t.Fatalf("read back = %+v, want the pause just written", read)
	}
	if readTag != etag {
		t.Fatalf("read tag %q, want the written tag %q", readTag, etag)
	}
}

// TestFactorySetPauseIsIdempotentAtTheStore: setting the switch twice leaves
// one record, and resuming a host that was never paused succeeds and clears the
// fields.
func TestFactorySetPauseIsIdempotentAtTheStore(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	if _, _, err := s.SetFactoryPause(true, "alec", "first"); err != nil {
		t.Fatalf("first pause: %v", err)
	}
	if _, _, err := s.SetFactoryPause(true, "alec", "second"); err != nil {
		t.Fatalf("second pause: %v", err)
	}
	raw := hostSettingsRaw(t, dir)
	// The file is replaced, not appended: one settings object, and the pause's
	// own keys appear once each.
	var one map[string]any
	if err := json.Unmarshal(raw, &one); err != nil {
		t.Fatalf("the settings file is not one JSON object: %v (%q)", err, raw)
	}
	for _, key := range []string{`"paused"`, `"pausedAt"`, `"pausedBy"`, `"pausedReason"`} {
		if got := strings.Count(string(raw), key); got != 1 {
			t.Fatalf("%s appears %d times in %q, want once", key, got, raw)
		}
	}
	if paused, _ := one["paused"].(bool); !paused {
		t.Fatalf("the stored record after two pauses = %q", raw)
	}

	// Resuming a host that is not paused is a successful write that clears the
	// three companions, not an error.
	fresh, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	resumed, _, err := fresh.SetFactoryPause(false, "alec", "anything")
	if err != nil {
		t.Fatalf("resuming an unpaused host: %v", err)
	}
	if resumed.Paused || resumed.PausedAt != "" || resumed.PausedBy != "" || resumed.PausedReason != "" {
		t.Fatalf("resumed record = %+v, want every pause field empty", resumed)
	}
	// And resuming a paused host clears them too.
	if _, _, err := s.SetFactoryPause(false, "", ""); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if read, _, err := s.HostSettings(); err != nil || read.Paused || read.PausedAt != "" || read.PausedBy != "" || read.PausedReason != "" {
		t.Fatalf("after resume = %+v %v", read, err)
	}
}

// TestFactoryPutHostSettingsKeepsThePause: a settings edit that does not
// mention the pause cannot resume a halted factory by omission.
func TestFactoryPutHostSettingsKeepsThePause(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	paused, _, err := s.SetFactoryPause(true, "alec", "hold the line")
	if err != nil {
		t.Fatalf("set pause: %v", err)
	}
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 4}, ""); err != nil {
		t.Fatalf("edit the settings: %v", err)
	}
	read, _, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if read.Lanes != 4 {
		t.Fatalf("lanes = %d, want the edited 4", read.Lanes)
	}
	if !read.Paused || read.PausedAt != paused.PausedAt || read.PausedBy != paused.PausedBy || read.PausedReason != paused.PausedReason {
		t.Fatalf("the settings edit cleared the pause: %+v", read)
	}
}

// TestFactorySetPauseIsDurableAcrossReopen: the pause is a file, not a
// process's state.
func TestFactorySetPauseIsDurableAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	written, _, err := s.SetFactoryPause(true, "alec", "across a restart")
	if err != nil {
		t.Fatalf("set pause: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	read, _, err := reopened.HostSettings()
	if err != nil {
		t.Fatalf("read after reopen: %v", err)
	}
	if !read.Paused || read.PausedAt != written.PausedAt || read.PausedBy != "alec" || read.PausedReason != "across a restart" {
		t.Fatalf("after reopen = %+v, want the pause written before the close", read)
	}
}

// TestFactorySetPauseRefusesWhenTheStoreIsReadOnly: a store that cannot take a
// write answers ErrFactoryUnavailable and leaves the file alone.
func TestFactorySetPauseRefusesWhenTheStoreIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 2}, ""); err != nil {
		t.Fatalf("seed the settings: %v", err)
	}
	before := hostSettingsRaw(t, dir)
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	if _, _, err := s.SetFactoryPause(true, "alec", "should not land"); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("a refused store answered %v, want ErrFactoryUnavailable", err)
	}
	after := hostSettingsRaw(t, dir)
	if string(after) != string(before) {
		t.Fatalf("the refused write changed the file: %q -> %q", before, after)
	}
}
