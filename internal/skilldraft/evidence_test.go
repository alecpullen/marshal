package skilldraft

import (
	"testing"
	"time"
)

func TestTheCapsAreTheFixedLimits(t *testing.T) {
	if MaxSearches != 3 {
		t.Errorf("MaxSearches = %d, want 3", MaxSearches)
	}
	if MaxFiles != 5 {
		t.Errorf("MaxFiles = %d, want 5", MaxFiles)
	}
	if MaxExcerptBytes != 16*1024 {
		t.Errorf("MaxExcerptBytes = %d, want 16 KiB", MaxExcerptBytes)
	}
	if MaxDrafts != 3 {
		t.Errorf("MaxDrafts = %d, want 3", MaxDrafts)
	}
	if MaxResponseBytes != 8192 {
		t.Errorf("MaxResponseBytes = %d, want 8192", MaxResponseBytes)
	}
	if MaxOutputTokens != 1024 {
		t.Errorf("MaxOutputTokens = %d, want 1024", MaxOutputTokens)
	}
	if Deadline != 60*time.Second {
		t.Errorf("Deadline = %v, want 60s", Deadline)
	}
}
