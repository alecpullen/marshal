package skilldraft

import "testing"

func TestApplyDiffAppliesACleanUnifiedDiff(t *testing.T) {
	base := "+++\nname = \"fix-build\"\ndescription = \"Fix a built\"\n+++\n\nOld body.\n"
	diff := "--- a/fix-build.md\n+++ b/fix-build.md\n@@ -1,6 +1,7 @@\n +++\n name = \"fix-build\"\n description = \"Fix a built\"\n +++\n \n Old body.\n+New line.\n"
	got, err := ApplyDiff(base, diff)
	if err != nil {
		t.Fatalf("ApplyDiff: %v", err)
	}
	want := "+++\nname = \"fix-build\"\ndescription = \"Fix a built\"\n+++\n\nOld body.\nNew line.\n"
	if got != want {
		t.Fatalf("ApplyDiff = %q, want %q", got, want)
	}
}

func TestApplyDiffRefusesAConflictingDiff(t *testing.T) {
	base := "line one\nline two\nline three\n"
	diff := "--- a/file\n+++ b/file\n@@ -1,3 +1,3 @@\n line one\n-Line two\n+line 2\n line three\n"
	if _, err := ApplyDiff(base, diff); err == nil {
		t.Fatal("ApplyDiff on a conflicting diff = nil error, want an error")
	}
}
