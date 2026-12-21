package skilldraft

import (
	"fmt"
	"strings"
	"testing"
)

// fakeLearner scripts a bounded repository view. Search returns matches by
// pattern (or err by pattern); ReadFile returns excerpts by path (or err).
type fakeLearner struct {
	matches   map[string][]Match
	searchErr map[string]error
	reads     map[string]FileExcerpt
	readErr   map[string]error
	searches  int
}

func (f *fakeLearner) Search(pattern string, limit int) ([]Match, error) {
	f.searches++
	if err := f.searchErr[pattern]; err != nil {
		return nil, err
	}
	ms := f.matches[pattern]
	if len(ms) > limit {
		ms = ms[:limit]
	}
	return ms, nil
}

func (f *fakeLearner) ReadFile(path string, startLine, endLine int) (FileExcerpt, error) {
	if err := f.readErr[path]; err != nil {
		return FileExcerpt{}, err
	}
	if ex, ok := f.reads[path]; ok {
		return ex, nil
	}
	return FileExcerpt{Path: path, StartLine: startLine, EndLine: endLine, Text: "line\n"}, nil
}

func TestGatherStopsAtTheSearchCap(t *testing.T) {
	f := &fakeLearner{matches: map[string][]Match{}}
	res := Gather(f, []string{"a", "b", "c", "d", "e"})
	if res.Searches != MaxSearches {
		t.Fatalf("Searches = %d, want %d", res.Searches, MaxSearches)
	}
	if f.searches != MaxSearches {
		t.Fatalf("learner searched %d times, want %d", f.searches, MaxSearches)
	}
}

func TestGatherStopsAtTheFileCap(t *testing.T) {
	matches := make([]Match, 0, MaxFiles+2)
	for i := 0; i < MaxFiles+2; i++ {
		matches = append(matches, Match{Path: fmt.Sprintf("file%d.go", i), Line: 1})
	}
	f := &fakeLearner{matches: map[string][]Match{"seed": matches}}
	res := Gather(f, []string{"seed"})
	if len(res.Files) != MaxFiles {
		t.Fatalf("len(Files) = %d, want %d", len(res.Files), MaxFiles)
	}
	if res.FilesRead != MaxFiles {
		t.Fatalf("FilesRead = %d, want %d", res.FilesRead, MaxFiles)
	}
	if res.Searches != 1 {
		t.Fatalf("Searches = %d, want 1", res.Searches)
	}
}

func TestGatherStopsAtTheByteCap(t *testing.T) {
	const perFile = 6000
	text := strings.Repeat("x", perFile)
	matches := []Match{
		{Path: "a.go", Line: 1},
		{Path: "b.go", Line: 1},
		{Path: "c.go", Line: 1},
	}
	reads := map[string]FileExcerpt{}
	for _, m := range matches {
		reads[m.Path] = FileExcerpt{Path: m.Path, StartLine: 1, EndLine: 1, Text: text}
	}
	f := &fakeLearner{matches: map[string][]Match{"seed": matches}, reads: reads}
	res := Gather(f, []string{"seed"})
	if len(res.Files) != 2 {
		t.Fatalf("len(Files) = %d, want 2 (third excerpt exceeds the 16 KiB cap)", len(res.Files))
	}
	if res.Bytes != 2*perFile || res.Bytes > MaxExcerptBytes {
		t.Fatalf("Bytes = %d, want %d and at most %d", res.Bytes, 2*perFile, MaxExcerptBytes)
	}
	if res.FilesRead != 2 {
		t.Fatalf("FilesRead = %d, want 2", res.FilesRead)
	}
	if res.Failed != "" {
		t.Fatalf("Failed = %q, want empty", res.Failed)
	}
}

func TestGatherNamesAFailedSearchAndKeepsEarlierExcerpts(t *testing.T) {
	f := &fakeLearner{
		matches:   map[string][]Match{"good": {{Path: "good.go", Line: 2}}},
		searchErr: map[string]error{"bad": fmt.Errorf("boom")},
	}
	res := Gather(f, []string{"good", "bad", "later"})
	if !strings.Contains(res.Failed, `search "bad"`) {
		t.Fatalf("Failed = %q, want it to name the failed search", res.Failed)
	}
	if len(res.Files) != 1 || res.Files[0].Path != "good.go" {
		t.Fatalf("Files = %+v, want the earlier excerpt kept", res.Files)
	}
	if res.Searches != 2 {
		t.Fatalf("Searches = %d, want 2 (it stopped at the failure)", res.Searches)
	}
}
