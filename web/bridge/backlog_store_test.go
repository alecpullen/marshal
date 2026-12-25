package bridge

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

var backlogTestTime = time.Date(2026, 12, 4, 9, 30, 0, 0, time.UTC)

// backlogTestClock is a fake clock: every mutation must take its timestamp from
// this function, so a restart can prove that times are loaded, not redated.
func backlogTestClock() func() time.Time {
	return func() time.Time { return backlogTestTime }
}

func openBacklogStore(t *testing.T) (*BacklogStore, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "backlog")
	s, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatalf("open backlog store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, dir
}

const backlogTestRoot = "/projects/alpha"

var backlogTestPerson = BacklogSource{Kind: backlogSourcePerson}

func backlogTestCreate(requestID, title string) BacklogEntryCreate {
	return BacklogEntryCreate{RequestID: requestID, ProjectRoot: backlogTestRoot, Title: title, Notes: "notes for " + title}
}

func backlogTestJournalPath(dir string) string { return filepath.Join(dir, backlogJournalName) }

func backlogTestJournalLines(t *testing.T, dir string) [][]byte {
	t.Helper()
	b, err := os.ReadFile(backlogTestJournalPath(dir))
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	b = bytes.TrimSuffix(b, []byte("\n"))
	if len(b) == 0 {
		return nil
	}
	return bytes.Split(b, []byte("\n"))
}

// backlogTestTitles is a list's titles in order, which is what a rank says.
func backlogTestTitles(t *testing.T, s *BacklogStore, projectRoot string) []string {
	t.Helper()
	list, err := s.List(projectRoot)
	if err != nil {
		t.Fatalf("list %s: %v", projectRoot, err)
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		out = append(out, e.Title)
	}
	return out
}

func backlogTestWantTitles(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("list order is %v, want %v", got, want)
	}
}

// backlogTestTags answers n distinct tags, none of them over the limit.
func backlogTestTags(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = factoryRankDigits[i%len(factoryRankDigits):][:1] + "-tag"
	}
	return out
}

// backlogTestLinks answers n distinct issue links, none of them over the limit.
func backlogTestLinks(n int) []BacklogLink {
	out := make([]BacklogLink, n)
	for i := range out {
		out[i] = BacklogLink{Kind: backlogLinkIssue, Ref: "issue-" + factoryRankDigits[i%len(factoryRankDigits):][:1]}
	}
	return out
}

// TestBacklogStoreReplaysAfterRestart holds every field a mutation wrote to the
// journal it came from: an entry, its edit, its move, its tombstone, its start
// and its settlement all survive a restart with their versions and timestamps,
// and a retry still replays what it originally answered.
func TestBacklogStoreReplaysAfterRestart(t *testing.T) {
	s, dir := openBacklogStore(t)
	first, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := s.Create(backlogTestCreate("create-2", "second"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	third, err := s.Create(BacklogEntryCreate{
		RequestID: "create-3", ProjectRoot: backlogTestRoot, Title: "third",
		Tags: []string{"ui", "polish"}, Links: []BacklogLink{{Kind: backlogLinkIssue, Ref: "42", Title: "the issue"}},
	}, BacklogSource{Kind: backlogSourceClient, ClientID: "client-7"})
	if err != nil {
		t.Fatalf("create third: %v", err)
	}
	if first.State != backlogOpen || first.Version != 1 || first.Rank == "" {
		t.Fatalf("unexpected new entry: %+v", first)
	}
	if !first.CreatedAt.Equal(backlogTestTime) || !first.UpdatedAt.Equal(backlogTestTime) {
		t.Fatalf("create used the wall clock: %v", first)
	}

	title, notes := "second, renamed", "a longer note"
	tags := []string{"api"}
	links := []BacklogLink{{Kind: backlogLinkPR, Ref: "17", Title: "the pull request"}, {Kind: backlogLinkURL, Ref: "https://example.test/x"}}
	if _, err := s.Update(second.ID, BacklogEntryUpdate{
		RequestID: "update-1", ExpectedVersion: 1,
		Title: &title, Notes: &notes, Tags: &tags, Links: &links, Before: first.ID,
	}); err != nil {
		t.Fatalf("update second: %v", err)
	}
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "update-2", ExpectedVersion: 1, State: backlogDropped}); err != nil {
		t.Fatalf("drop third: %v", err)
	}
	if _, err := s.Start(first.ID, "start-1", 1, BacklogStart{DraftID: "draft-1"}); err != nil {
		t.Fatalf("start first: %v", err)
	}
	done, err := s.Settle(first.ID, BacklogStart{DraftID: "draft-1", ItemID: "item-1"}, backlogDone, "")
	if err != nil {
		t.Fatalf("settle first: %v", err)
	}
	if done.State != backlogDone || done.Started == nil || done.Started.ItemID != "item-1" {
		t.Fatalf("settle did not move the start record to the item: %+v", done)
	}
	if _, err := s.Delete(second.ID, "delete-1", 2); err != nil {
		t.Fatalf("delete second: %v", err)
	}
	// A second project proves List's project scoping survives the restart too.
	elsewhere, err := s.Create(BacklogEntryCreate{RequestID: "create-beta", ProjectRoot: "/projects/beta", Title: "beta"}, backlogTestPerson)
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}
	before := backlogTestTitles(t, s, backlogTestRoot)
	if len(before) != 2 {
		t.Fatalf("live list is %v", before)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	// Released, not removed: on Unix the kernel's flock is the ownership and
	// the lock file stays in place.
	if lockHeld(t, filepath.Join(dir, backlogLockName)) {
		t.Fatal("close left the ownership lock held")
	}
	// The store is private to the user: no group or other access at all.
	for path, want := range map[string]os.FileMode{dir: 0700, backlogTestJournalPath(dir): 0600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if fi.Mode().Perm() != want {
			t.Fatalf("%s has mode %v, want %v", path, fi.Mode().Perm(), want)
		}
	}

	// A later clock proves that replayed times are loaded, not redated.
	later := func() time.Time { return backlogTestTime.Add(48 * time.Hour) }
	reopened, err := OpenBacklogStore(dir, later)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	if other, err := OpenBacklogStore(dir, backlogTestClock()); !errors.Is(err, ErrFactoryLocked) || other != nil {
		t.Fatalf("second owner opened the store: %v %+v", err, other)
	}

	got, err := reopened.Get(first.ID)
	if err != nil {
		t.Fatalf("get after restart: %v", err)
	}
	if got.State != backlogDone || got.Version != 3 || got.Started == nil || got.Started.ItemID != "item-1" {
		t.Fatalf("restarted entry lost its identity: %+v", got)
	}
	if !got.UpdatedAt.Equal(done.UpdatedAt) || !got.CreatedAt.Equal(backlogTestTime) {
		t.Fatalf("restarted entry was redated: %v created %v", got.UpdatedAt, got.CreatedAt)
	}
	if got.Rank != first.Rank {
		t.Fatalf("restarted entry lost its rank: %q want %q", got.Rank, first.Rank)
	}
	gotThird, err := reopened.Get(third.ID)
	if err != nil {
		t.Fatalf("get third after restart: %v", err)
	}
	if gotThird.State != backlogDropped || gotThird.Title != "third" || len(gotThird.Tags) != 2 ||
		len(gotThird.Links) != 1 || gotThird.Source.Kind != backlogSourceClient || gotThird.Source.ClientID != "client-7" {
		t.Fatalf("restarted entry lost its parts: %+v", gotThird)
	}
	gotSecond, err := reopened.Get(second.ID)
	if err != nil {
		t.Fatalf("get the tombstone after restart: %v", err)
	}
	if gotSecond.State != backlogDeleted || gotSecond.Title != title || gotSecond.Notes != notes {
		t.Fatalf("restarted tombstone lost what it was: %+v", gotSecond)
	}
	backlogTestWantTitles(t, backlogTestTitles(t, reopened, backlogTestRoot), before)
	if list, err := reopened.List("/projects/beta"); err != nil || len(list) != 1 || list[0].ID != elsewhere.ID {
		t.Fatalf("list the other project after restart: %v %+v", err, list)
	}

	// An identical retry replays its original result after a restart, and a
	// reused request ID with different content still conflicts.
	replayed, err := reopened.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil || replayed.ID != first.ID || replayed.Version != 1 {
		t.Fatalf("create replay after restart: %v %+v", err, replayed)
	}
	if _, err := reopened.Create(backlogTestCreate("create-1", "something else"), backlogTestPerson); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("reused request id after restart: %v", err)
	}

	// Close is idempotent, and a closed store serves nothing.
	if err := reopened.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if _, err := reopened.Get(first.ID); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("get on a closed store: %v", err)
	}
	if _, err := reopened.List(backlogTestRoot); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("list on a closed store: %v", err)
	}
	if _, err := reopened.Create(backlogTestCreate("create-closed", "third"), backlogTestPerson); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("create on a closed store: %v", err)
	}

	// Releasing ownership lets the directory be owned again.
	last, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatalf("reopen after close: %v", err)
	}
	defer last.Close()
	if _, err := last.Get(first.ID); err != nil {
		t.Fatalf("get from the new owner: %v", err)
	}
}

func TestBacklogStoreRefusesAStaleVersion(t *testing.T) {
	s, dir := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	title := "written against a version that is gone"
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{RequestID: "update-stale", ExpectedVersion: 2, Title: &title}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stale update: %v", err)
	}
	if _, err := s.Delete(entry.ID, "delete-stale", 7); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if _, err := s.Start(entry.ID, "start-stale", 0, BacklogStart{DraftID: "draft-1"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stale start: %v", err)
	}
	got, err := s.Get(entry.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Version != 1 || got.Title != "first" || got.State != backlogOpen {
		t.Fatalf("a refused write changed the entry: %+v", got)
	}
	if lines := backlogTestJournalLines(t, dir); len(lines) != 1 {
		t.Fatalf("a refused write was journalled: %d records", len(lines))
	}
	// The version a caller read is what a real write needs.
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{RequestID: "update-1", ExpectedVersion: 1, Title: &title}); err != nil {
		t.Fatalf("update at the current version: %v", err)
	}
}

func TestBacklogStoreReplaysARepeatedRequest(t *testing.T) {
	s, dir := openBacklogStore(t)
	create := backlogTestCreate("create-1", "first")
	first, err := s.Create(create, backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	replay, err := s.Create(create, backlogTestPerson)
	if err != nil || replay.ID != first.ID || replay.Version != 1 {
		t.Fatalf("create replay: %v %+v", err, replay)
	}
	if lines := backlogTestJournalLines(t, dir); len(lines) != 1 {
		t.Fatalf("a replay was journalled: %d records", len(lines))
	}
	// The same request ID asking for something else is a conflict, not a replay.
	changed := create
	changed.Title = "something else"
	if _, err := s.Create(changed, backlogTestPerson); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("request id reused with different content: %v", err)
	}

	title := "renamed"
	update := BacklogEntryUpdate{RequestID: "update-1", ExpectedVersion: 1, Title: &title}
	edited, err := s.Update(first.ID, update)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	replay, err = s.Update(first.ID, update)
	if err != nil || replay.Version != edited.Version || replay.Title != title {
		t.Fatalf("update replay: %v %+v", err, replay)
	}
	notes := "other"
	if _, err := s.Update(first.ID, BacklogEntryUpdate{RequestID: "update-1", ExpectedVersion: 2, Notes: &notes}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("update request id reused with different content: %v", err)
	}

	started, err := s.Start(first.ID, "start-1", edited.Version, BacklogStart{DraftID: "draft-1"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	replay, err = s.Start(first.ID, "start-1", edited.Version, BacklogStart{DraftID: "draft-1"})
	if err != nil || replay.ID != started.ID || replay.Version != started.Version {
		t.Fatalf("start replay: %v %+v", err, replay)
	}
	if _, err := s.Start(first.ID, "start-1", started.Version, BacklogStart{DraftID: "draft-2"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("start request id reused with another draft: %v", err)
	}

	deleted, err := s.Delete(first.ID, "delete-1", started.Version)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	replay, err = s.Delete(first.ID, "delete-1", started.Version)
	if err != nil || replay.Version != deleted.Version || replay.State != backlogDeleted {
		t.Fatalf("delete replay: %v %+v", err, replay)
	}
	if _, err := s.Delete(first.ID, "delete-2", started.Version); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a second delete: %v", err)
	}
}

func TestBacklogStoreRanksAndMoves(t *testing.T) {
	s, _ := openBacklogStore(t)
	first, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := s.Create(backlogTestCreate("create-2", "second"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	third, err := s.Create(backlogTestCreate("create-3", "third"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create third: %v", err)
	}
	// A new entry ranks at the bottom of its project's list.
	backlogTestWantTitles(t, backlogTestTitles(t, s, backlogTestRoot), []string{"first", "second", "third"})
	if !(first.Rank < second.Rank && second.Rank < third.Rank) {
		t.Fatalf("ranks do not ascend with creation: %q %q %q", first.Rank, second.Rank, third.Rank)
	}

	// Before names the neighbour the entry goes above.
	moved, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-1", ExpectedVersion: 1, Before: first.ID})
	if err != nil {
		t.Fatalf("move third before first: %v", err)
	}
	if moved.Rank >= first.Rank {
		t.Fatalf("third ranks %q, not above first's %q", moved.Rank, first.Rank)
	}
	backlogTestWantTitles(t, backlogTestTitles(t, s, backlogTestRoot), []string{"third", "first", "second"})
	// A move rewrites one record: only the moved entry's version changed.
	for _, unchanged := range []BacklogEntry{first, second} {
		got, err := s.Get(unchanged.ID)
		if err != nil {
			t.Fatalf("get %s: %v", unchanged.ID, err)
		}
		if got.Version != unchanged.Version || got.Rank != unchanged.Rank {
			t.Fatalf("a move renumbered %q: %+v", unchanged.Title, got)
		}
	}

	// After names the neighbour the entry goes below.
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-2", ExpectedVersion: 2, After: second.ID}); err != nil {
		t.Fatalf("move third after second: %v", err)
	}
	backlogTestWantTitles(t, backlogTestTitles(t, s, backlogTestRoot), []string{"first", "second", "third"})

	// Both, in order, names the two bounds.
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-3", ExpectedVersion: 3, After: first.ID, Before: second.ID}); err != nil {
		t.Fatalf("move third between first and second: %v", err)
	}
	backlogTestWantTitles(t, backlogTestTitles(t, s, backlogTestRoot), []string{"first", "third", "second"})

	// A neighbour that does not exist, or belongs to another project, is not a
	// place to move to.
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-4", ExpectedVersion: 4, Before: "no-such-entry"}); !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("move beside a missing entry: %v", err)
	}
	beta, err := s.Create(BacklogEntryCreate{RequestID: "create-beta", ProjectRoot: "/projects/beta", Title: "beta"}, backlogTestPerson)
	if err != nil {
		t.Fatalf("create beta: %v", err)
	}
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-5", ExpectedVersion: 4, Before: beta.ID}); !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("move beside another project's entry: %v", err)
	}
	// Two bounds that are the wrong way round have no place between them.
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-6", ExpectedVersion: 4, Before: first.ID, After: second.ID}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("move between an inverted pair: %v", err)
	}
	if _, err := s.Update(third.ID, BacklogEntryUpdate{RequestID: "move-7", ExpectedVersion: 4, Before: second.ID, After: second.ID}); err == nil {
		t.Fatal("a move named one entry as both bounds")
	}
	if got, err := s.Get(third.ID); err != nil || got.Version != 4 {
		t.Fatalf("a refused move wrote: %v %+v", err, got)
	}
}

func TestBacklogStoreRefusesInvalidEntries(t *testing.T) {
	overRef := strings.Repeat("y", backlogRefRunes+1)
	cases := map[string]BacklogEntryCreate{
		"no title":              {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "  "},
		"title too long":        {RequestID: "r", ProjectRoot: backlogTestRoot, Title: strings.Repeat("t", backlogTitleRunes+1)},
		"notes too long":        {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Notes: strings.Repeat("n", backlogNotesBytes+1)},
		"too many tags":         {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Tags: backlogTestTags(backlogTagCount + 1)},
		"tag too long":          {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Tags: []string{strings.Repeat("g", backlogTagRunes+1)}},
		"too many links":        {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Links: backlogTestLinks(backlogLinkCount + 1)},
		"unknown link kind":     {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Links: []BacklogLink{{Kind: "email", Ref: "a@b.test"}}},
		"link without ref":      {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Links: []BacklogLink{{Kind: backlogLinkIssue, Ref: "  "}}},
		"link ref too long":     {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Links: []BacklogLink{{Kind: backlogLinkIssue, Ref: overRef}}},
		"url link is not https": {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Links: []BacklogLink{{Kind: backlogLinkURL, Ref: "http://example.test/x"}}},
		"url link is not a url": {RequestID: "r", ProjectRoot: backlogTestRoot, Title: "t", Links: []BacklogLink{{Kind: backlogLinkURL, Ref: "example.test/x"}}},
		"no request id":         {ProjectRoot: backlogTestRoot, Title: "t"},
		"no project root":       {RequestID: "r", Title: "t"},
	}
	for name, create := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := openBacklogStore(t)
			if _, err := s.Create(create, backlogTestPerson); err == nil {
				t.Fatalf("create accepted %q: %+v", name, create)
			}
			list, err := s.List(backlogTestRoot)
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if len(list) != 0 {
				t.Fatalf("a refused entry was stored: %+v", list)
			}
		})
	}

	// The source is the caller's, and an unattributable one is refused.
	s, _ := openBacklogStore(t)
	if _, err := s.Create(backlogTestCreate("create-1", "first"), BacklogSource{Kind: backlogSourceClient}); err == nil {
		t.Fatal("a client source with no client id was accepted")
	}
	if _, err := s.Create(backlogTestCreate("create-1", "first"), BacklogSource{Kind: "importer"}); err == nil {
		t.Fatal("an unknown source kind was accepted")
	}

	// The limits are upper bounds, not approximations: an entry written at every
	// one of them is stored.
	atRef := "https://example.test/" + strings.Repeat("y", backlogRefRunes-len("https://example.test/"))
	at := BacklogEntryCreate{
		RequestID: "create-limits", ProjectRoot: backlogTestRoot,
		Title: strings.Repeat("t", backlogTitleRunes),
		Notes: strings.Repeat("n", backlogNotesBytes),
		Tags:  backlogTestTags(backlogTagCount),
		Links: append(backlogTestLinks(backlogLinkCount-1), BacklogLink{Kind: backlogLinkURL, Ref: atRef}),
	}
	if _, err := s.Create(at, backlogTestPerson); err != nil {
		t.Fatalf("create at every limit: %v", err)
	}

	// An edit is held to the same limits as a create.
	entry, err := s.Create(backlogTestCreate("create-2", "second"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	long := strings.Repeat("t", backlogTitleRunes+1)
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{RequestID: "update-long", ExpectedVersion: 1, Title: &long}); err == nil {
		t.Fatal("an edit past the title limit was accepted")
	}
	badLinks := []BacklogLink{{Kind: backlogLinkURL, Ref: "ftp://example.test/x"}}
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{RequestID: "update-url", ExpectedVersion: 1, Links: &badLinks}); err == nil {
		t.Fatal("an edit adding a non-https url link was accepted")
	}
	if got, err := s.Get(entry.ID); err != nil || got.Version != 1 || got.Title != "second" || len(got.Links) != 0 {
		t.Fatalf("a refused edit wrote: %v %+v", err, got)
	}
}

func TestBacklogStoreStartsOnlyOpenEntries(t *testing.T) {
	s, _ := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	started, err := s.Start(entry.ID, "start-1", 1, BacklogStart{DraftID: "draft-1"})
	if err != nil {
		t.Fatalf("start an open entry: %v", err)
	}
	if started.State != backlogStarted || started.Started == nil || started.Started.DraftID != "draft-1" || started.Version != 2 {
		t.Fatalf("start: %+v", started)
	}
	// A started entry cannot be started again.
	if _, err := s.Start(entry.ID, "start-2", started.Version, BacklogStart{DraftID: "draft-2"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("start a started entry: %v", err)
	}
	if _, err := s.Start(entry.ID, "start-3", started.Version, BacklogStart{}); err == nil {
		t.Fatal("a start record naming nothing was accepted")
	}
	// Update may not set a state the reconciler owns.
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{RequestID: "update-state", ExpectedVersion: 2, State: backlogDropped}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("drop a started entry: %v", err)
	}

	done, err := s.Settle(entry.ID, BacklogStart{ItemID: "item-1"}, backlogDone, "")
	if err != nil {
		t.Fatalf("settle done: %v", err)
	}
	if done.State != backlogDone || done.Started == nil || done.Started.ItemID != "item-1" || done.Version != 3 {
		t.Fatalf("settle done: %+v", done)
	}
	// Settling to what the entry already is writes nothing, so a reconciler
	// that runs twice is harmless.
	again, err := s.Settle(entry.ID, BacklogStart{ItemID: "item-1"}, backlogDone, "")
	if err != nil || again.Version != done.Version {
		t.Fatalf("repeated settle: %v %+v", err, again)
	}
	// A done entry cannot be started, and only a started one settles.
	if _, err := s.Start(entry.ID, "start-4", done.Version, BacklogStart{DraftID: "draft-3"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("start a done entry: %v", err)
	}
	if _, err := s.Settle(entry.ID, BacklogStart{ItemID: "item-1"}, backlogStarted, ""); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("settle a done entry: %v", err)
	}
	if _, err := s.Settle(entry.ID, BacklogStart{DraftID: "draft-1"}, backlogDropped, ""); err == nil {
		t.Fatal("settle accepted a state the reconciler does not set")
	}

	// A dropped entry cannot be started either; reopening it, which is an
	// Update state change, makes it startable again.
	second, err := s.Create(backlogTestCreate("create-2", "second"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if _, err := s.Update(second.ID, BacklogEntryUpdate{RequestID: "drop-1", ExpectedVersion: 1, State: backlogDropped}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := s.Start(second.ID, "start-dropped", 2, BacklogStart{DraftID: "draft-4"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("start a dropped entry: %v", err)
	}
	reopened, err := s.Update(second.ID, BacklogEntryUpdate{RequestID: "reopen-1", ExpectedVersion: 2, State: backlogOpen})
	if err != nil || reopened.State != backlogOpen {
		t.Fatalf("reopen: %v %+v", err, reopened)
	}
	restarted, err := s.Start(second.ID, "start-reopened", reopened.Version, BacklogStart{ItemID: "item-2"})
	if err != nil || restarted.State != backlogStarted || restarted.Started.ItemID != "item-2" {
		t.Fatalf("start a reopened entry: %v %+v", err, restarted)
	}
	// The reconciler returns an entry to open with a note, clearing the record
	// of what it became.
	back, err := s.Settle(second.ID, BacklogStart{}, backlogOpen, "Its item closed on 4 Dec")
	if err != nil {
		t.Fatalf("settle open: %v", err)
	}
	if back.State != backlogOpen || back.Started != nil || back.Note != "Its item closed on 4 Dec" {
		t.Fatalf("settle open: %+v", back)
	}
}

func TestBacklogStoreListLeavesOutTombstones(t *testing.T) {
	s, _ := openBacklogStore(t)
	first, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := s.Create(backlogTestCreate("create-2", "second"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create second: %v", err)
	}
	if _, err := s.Create(backlogTestCreate("create-3", "third"), backlogTestPerson); err != nil {
		t.Fatalf("create third: %v", err)
	}
	tombstone, err := s.Delete(second.ID, "delete-1", 1)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if tombstone.State != backlogDeleted || tombstone.Version != 2 {
		t.Fatalf("delete wrote %+v", tombstone)
	}
	backlogTestWantTitles(t, backlogTestTitles(t, s, backlogTestRoot), []string{"first", "third"})
	// Get still answers with the tombstone, so a client can compare its own copy
	// with the recorded deletion.
	got, err := s.Get(second.ID)
	if err != nil || got.State != backlogDeleted {
		t.Fatalf("get the tombstone: %v %+v", err, got)
	}
	// Nothing resurrects it: not an edit, not a start, not a second delete.
	if _, err := s.Update(second.ID, BacklogEntryUpdate{RequestID: "update-1", ExpectedVersion: 2, State: backlogOpen}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("reopen a tombstone: %v", err)
	}
	if _, err := s.Start(second.ID, "start-1", 2, BacklogStart{DraftID: "draft-1"}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("start a tombstone: %v", err)
	}
	if _, err := s.Delete(second.ID, "delete-2", 2); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("delete a tombstone: %v", err)
	}
	// A deleted entry is not where a move lands either.
	if _, err := s.Update(first.ID, BacklogEntryUpdate{RequestID: "move-1", ExpectedVersion: 1, After: second.ID}); !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("move beside a tombstone: %v", err)
	}
	// A missing entry is not found rather than absent silently.
	if _, err := s.Get("no-such-entry"); !errors.Is(err, ErrFactoryNotFound) {
		t.Fatalf("get a missing entry: %v", err)
	}
}

func TestBacklogStoreFactorySourceRoundTrips(t *testing.T) {
	s, dir := openBacklogStore(t)
	created, err := s.Create(
		BacklogEntryCreate{RequestID: "factory-1", ProjectRoot: backlogTestRoot, Title: "name it plainly"},
		BacklogSource{Kind: backlogSourceFactory},
	)
	if err != nil {
		t.Fatalf("create with a factory source: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	entry, err := reopened.Get(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Source != (BacklogSource{Kind: backlogSourceFactory}) {
		t.Fatalf("source = %+v, want factory", entry.Source)
	}
	if err := backlogCheckSource(BacklogSource{Kind: "reviewer"}); err == nil {
		t.Fatal("an unknown source kind was accepted")
	}
}

// TestBacklogStoreStoresPriority: an entry carries the priority a work item
// does, normalised the same way (normal stores as empty, so an entry without a
// priority — including every record a journal written before priorities existed
// holds — replays byte for byte), and its rank, not its priority, is still what
// orders the list.
func TestBacklogStoreStoresPriority(t *testing.T) {
	s, dir := openBacklogStore(t)
	first, err := s.Create(BacklogEntryCreate{
		RequestID: "priority-1", ProjectRoot: backlogTestRoot, Title: "first", Priority: contract.FactoryPriorityHigh,
	}, backlogTestPerson)
	if err != nil {
		t.Fatalf("create at high: %v", err)
	}
	if first.Priority != contract.FactoryPriorityHigh {
		t.Fatalf("created priority = %q, want %q", first.Priority, contract.FactoryPriorityHigh)
	}
	second, err := s.Create(BacklogEntryCreate{
		RequestID: "priority-2", ProjectRoot: backlogTestRoot, Title: "second", Priority: contract.FactoryPriorityNormal,
	}, backlogTestPerson)
	if err != nil {
		t.Fatalf("create at normal: %v", err)
	}
	if second.Priority != "" {
		t.Fatalf("normal priority stored as %q, want empty", second.Priority)
	}
	// Normal is omitted from the journal record, so an entry created without
	// one keeps the bytes a pre-priority entry has.
	lines := backlogTestJournalLines(t, dir)
	if len(lines) != 2 {
		t.Fatalf("journal has %d records, want 2", len(lines))
	}
	if bytes.Contains(lines[1], []byte(`"priority"`)) {
		t.Fatalf("a normal entry wrote a priority field: %s", lines[1])
	}

	// An edit sets the priority and another edit back to normal clears it.
	low := contract.FactoryPriorityLow
	edited, err := s.Update(first.ID, BacklogEntryUpdate{RequestID: "priority-3", ExpectedVersion: 1, Priority: &low})
	if err != nil {
		t.Fatalf("edit to low: %v", err)
	}
	if edited.Priority != contract.FactoryPriorityLow {
		t.Fatalf("edited priority = %q, want low", edited.Priority)
	}
	normal := contract.FactoryPriorityNormal
	cleared, err := s.Update(first.ID, BacklogEntryUpdate{RequestID: "priority-4", ExpectedVersion: 2, Priority: &normal})
	if err != nil {
		t.Fatalf("edit back to normal: %v", err)
	}
	if cleared.Priority != "" {
		t.Fatalf("normal edit stored %q, want empty", cleared.Priority)
	}

	// An unknown value is refused naming the field, and writes nothing.
	bad := "whenever"
	if _, err := s.Update(first.ID, BacklogEntryUpdate{RequestID: "priority-5", ExpectedVersion: 3, Priority: &bad}); err == nil {
		t.Fatal("an edit to an unknown priority was accepted")
	}
	if got, err := s.Get(first.ID); err != nil || got.Priority != "" || got.Version != 3 {
		t.Fatalf("a refused priority edit wrote: %v %+v", err, got)
	}
	if _, err := s.Create(BacklogEntryCreate{
		RequestID: "priority-6", ProjectRoot: backlogTestRoot, Title: "third", Priority: "whenever",
	}, backlogTestPerson); err == nil || !strings.Contains(err.Error(), "priority") {
		t.Fatalf("create at an unknown priority = %v, want a refusal naming priority", err)
	}

	// The order is still the rank's: an urgent entry added last is last.
	if _, err := s.Create(BacklogEntryCreate{
		RequestID: "priority-7", ProjectRoot: backlogTestRoot, Title: "urgent last",
		Priority: contract.FactoryPriorityUrgent,
	}, backlogTestPerson); err != nil {
		t.Fatalf("create at urgent: %v", err)
	}
	backlogTestWantTitles(t, backlogTestTitles(t, s, backlogTestRoot), []string{"first", "second", "urgent last"})

	// The priority survives a restart from the journal.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	list, err := reopened.List(backlogTestRoot)
	if err != nil {
		t.Fatalf("list after restart: %v", err)
	}
	if len(list) != 3 || list[2].Priority != contract.FactoryPriorityUrgent {
		t.Fatalf("priorities after restart = %+v, want urgent last", list)
	}
}

func TestBacklogDropKeepsItsReason(t *testing.T) {
	s, _ := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	reason := "  the finding was fixed in another change  "
	dropped, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "drop-1", ExpectedVersion: 1, State: backlogDropped, Note: &reason,
	})
	if err != nil {
		t.Fatalf("drop with a reason: %v", err)
	}
	if dropped.State != backlogDropped || dropped.Note != strings.TrimSpace(reason) {
		t.Fatalf("dropped entry = %+v, want a trimmed reason", dropped)
	}
	got, err := s.Get(entry.ID)
	if err != nil || got.Note != strings.TrimSpace(reason) {
		t.Fatalf("stored entry = %+v, want the reason kept: %v", got, err)
	}
}

func TestBacklogReopenClearsTheReason(t *testing.T) {
	s, _ := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	reason := "not worth doing"
	dropped, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "drop-1", ExpectedVersion: 1, State: backlogDropped, Note: &reason,
	})
	if err != nil || dropped.Note != reason {
		t.Fatalf("drop: %v %+v", err, dropped)
	}
	reopened, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "reopen-1", ExpectedVersion: dropped.Version, State: backlogOpen,
	})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.State != backlogOpen || reopened.Note != "" {
		t.Fatalf("reopened entry = %+v, want its reason cleared", reopened)
	}
}

// A no-op state on an open entry is not a reopen: it keeps the note the
// reconciler wrote, because only a drop-to-open move clears a reason.
func TestBacklogNoOpReopenKeepsTheReconcilerNote(t *testing.T) {
	s, _ := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	started, err := s.Start(entry.ID, "start-1", 1, BacklogStart{ItemID: "item-1"})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	settled, err := s.Settle(entry.ID, BacklogStart{}, backlogOpen, "Its item was closed on 2024-01-01")
	if err != nil {
		t.Fatalf("settle: %v (started version %d)", err, started.Version)
	}
	if settled.Note == "" {
		t.Fatal("settle wrote no note")
	}
	edited, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "edit-1", ExpectedVersion: settled.Version, State: backlogOpen,
	})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if edited.State != backlogOpen || edited.Note != settled.Note {
		t.Fatalf("edited entry = %+v, want the reconciler note kept", edited)
	}
}

func TestBacklogReasonNeedsADrop(t *testing.T) {
	s, _ := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	reason := "not worth doing"

	// A reason with no state change and with a reopen are both refused.
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "note-1", ExpectedVersion: 1, Note: &reason,
	}); err == nil {
		t.Fatal("a reason without a drop was accepted")
	}
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "note-2", ExpectedVersion: 1, State: backlogOpen, Note: &reason,
	}); err == nil {
		t.Fatal("a reason with reopen was accepted")
	}

	// A reason over 500 runes is refused, and writes nothing.
	long := strings.Repeat("é", backlogNoteRunes+1)
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "note-3", ExpectedVersion: 1, State: backlogDropped, Note: &long,
	}); err == nil {
		t.Fatal("a reason over the limit was accepted")
	}
	if got, err := s.Get(entry.ID); err != nil || got.State != backlogOpen || got.Note != "" || got.Version != 1 {
		t.Fatalf("a refused note wrote: %v %+v", err, got)
	}

	// Exactly the limit is accepted.
	atLimit := strings.Repeat("é", backlogNoteRunes)
	if _, err := s.Update(entry.ID, BacklogEntryUpdate{
		RequestID: "note-4", ExpectedVersion: 1, State: backlogDropped, Note: &atLimit,
	}); err != nil {
		t.Fatalf("a reason at the limit: %v", err)
	}
}

func TestBacklogReasonSurvivesReplay(t *testing.T) {
	s, dir := openBacklogStore(t)
	entry, err := s.Create(backlogTestCreate("create-1", "first"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	reason := "not worth doing"
	drop := BacklogEntryUpdate{
		RequestID: "drop-1", ExpectedVersion: 1, State: backlogDropped, Note: &reason,
	}
	dropped, err := s.Update(entry.ID, drop)
	if err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	got, err := reopened.Get(entry.ID)
	if err != nil || got.State != backlogDropped || got.Note != reason {
		t.Fatalf("entry after restart = %+v, %v", got, err)
	}
	// The same request replays its original answer, reason included.
	replayed, err := reopened.Update(entry.ID, drop)
	if err != nil || replayed.Version != dropped.Version || replayed.Note != reason {
		t.Fatalf("replay after restart = %+v, %v", replayed, err)
	}
}
