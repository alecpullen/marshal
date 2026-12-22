package preferences

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestNormalizeTrimsAndCollapsesWhitespace(t *testing.T) {
	got := Normalize("  Prefer\tTerse   Answers\n")
	if got != "prefer terse answers" {
		t.Fatalf("Normalize = %q", got)
	}
}

func TestNormalizeKeepsPunctuationDistinct(t *testing.T) {
	if Normalize("Prefer terse.") == Normalize("Prefer terse") {
		t.Fatal("punctuation must stay significant")
	}
	if Normalize("Prefer terse!") == Normalize("Prefer terse?") {
		t.Fatal("distinct punctuation must stay distinct")
	}
}

func TestFingerprintIsHexSha256(t *testing.T) {
	got := Fingerprint("  Prefer Terse  Answers ")
	sum := sha256.Sum256([]byte("prefer terse answers"))
	want := hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("Fingerprint = %q, want %q", got, want)
	}
	if len(got) != 64 {
		t.Fatalf("fingerprint length = %d, want 64", len(got))
	}
	if got != Fingerprint("prefer terse answers") {
		t.Fatal("fingerprint is not stable under normalization")
	}
}
