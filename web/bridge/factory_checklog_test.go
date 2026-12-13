package bridge

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// checkLogCut is a log longer than checkLogLimit whose last checkLogLimit
// bytes begin inside a three-byte character: the shape a CI log of check marks
// and box-drawing characters takes when a byte cut lands on one.
func checkLogCut() string {
	return strings.Repeat("✓", checkLogLimit/3+10)
}

// checkLogInvalid is a log with invalid bytes in the middle of it, as a binary
// dump in a test's output would leave, that fills the limit exactly.
func checkLogInvalid() string {
	head := strings.Repeat("a", checkLogLimit/2)
	tail := strings.Repeat("b", checkLogLimit-len(head)-3)
	return head + "\xff\xfe\xc3" + tail
}

func requireStoredCheckLog(t *testing.T, name, got string) {
	t.Helper()
	if !utf8.ValidString(got) {
		t.Fatalf("%s: not valid UTF-8", name)
	}
	if len(got) > checkLogLimit {
		t.Fatalf("%s: %d bytes, over the %d limit", name, len(got), checkLogLimit)
	}
	b, _ := json.Marshal(got)
	var back string
	if err := json.Unmarshal(b, &back); err != nil || back != got {
		t.Fatalf("%s: does not survive JSON unchanged (%v)", name, err)
	}
}

func TestTailStringIsValidUTF8WithinTheLimit(t *testing.T) {
	cases := map[string]string{
		"cut inside a character":        checkLogCut(),
		"invalid bytes in the middle":   checkLogInvalid(),
		"invalid bytes, over the limit": checkLogInvalid() + strings.Repeat("c", 100),
		"all invalid":                   strings.Repeat("\xff", checkLogLimit+5),
		"short with invalid bytes":      "ok \xff\xfe done",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			out := tailString(in, checkLogLimit)
			requireStoredCheckLog(t, name, out)
			if strings.Contains(out, "�����") && !strings.Contains(in, "\xff\xff\xff\xff\xff") {
				t.Fatalf("replacement characters multiplied")
			}
		})
	}
	// The tail is still the end of the log.
	in := strings.Repeat("x", checkLogLimit) + "the failing line\n"
	if out := tailString(in, checkLogLimit); !strings.HasSuffix(out, "the failing line\n") || len(out) != checkLogLimit {
		t.Fatalf("an ASCII log is cut by bytes: len %d", len(out))
	}
}

func TestTailStringKeepsOtherCallersInRange(t *testing.T) {
	out := tailString(strings.Repeat("✓", 100), pullLogTailLimit/1000)
	if !utf8.ValidString(out) || len(out) > pullLogTailLimit/1000 {
		t.Fatalf("out = %q", out)
	}
}

func failedCheckRound(log string) []FactoryRound {
	return []FactoryRound{{Number: 1, HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
		Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: "head", Status: "completed", Conclusion: "failure", LogTail: log,
	}}}}}
}

func TestFactoryStoreSavesAFailingChecksLogCutThroughACharacter(t *testing.T) {
	for name, log := range map[string]string{
		"cut inside a character":      tailString(checkLogCut(), checkLogLimit),
		"invalid bytes in the middle": checkLogInvalid(),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := OpenFactoryStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			a, err := s.Create(factoryReq(), now)
			if err != nil {
				t.Fatal(err)
			}
			b, err := s.Update(a.ID, "ci", a.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
				i.Rounds = failedCheckRound(log)
				return nil
			}, now)
			if err != nil {
				t.Fatalf("an update carrying the failing check's log was refused: %v", err)
			}
			requireStoredCheckLog(t, "returned", b.Rounds[0].CI.Checks[0].LogTail)
			// The next scheduler pass reads the item back and writes it again.
			c, err := s.Update(a.ID, "pass", b.Version, json.RawMessage(`{"kind":"pass"}`), func(i *FactoryItem) error {
				i.Title = "touched"
				return nil
			}, now)
			if err != nil {
				t.Fatalf("the next update was refused: %v", err)
			}
			want := c.Rounds[0].CI.Checks[0].LogTail
			requireStoredCheckLog(t, "stored", want)
			s.Close()

			s, err = OpenFactoryStore(dir)
			if err != nil {
				t.Fatalf("reopening the journal: %v", err)
			}
			defer s.Close()
			got, _ := s.Get(a.ID)
			if got.Rounds[0].CI.Checks[0].LogTail != want {
				t.Fatal("the log changed across a journal reload")
			}
			if err := validateFactoryItem(got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// An earlier build journalled a record whose log had grown past the limit when
// the store copied it. That item must open and take further updates rather
// than refuse them for ever.
func TestFactoryStoreRepairsAnOverLimitCheckLogFromTheJournal(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	over := a
	over.Version++
	over.Rounds = failedCheckRound(strings.Repeat("✓", checkLogLimit/3) + "���")
	if len(over.Rounds[0].CI.Checks[0].LogTail) <= checkLogLimit {
		t.Fatal("fixture is not over the limit")
	}
	payload, _ := json.Marshal(factoryPayload{Format: factoryFormatOrdinary, Sequence: 2, RequestID: "old-build", ItemID: over.ID, CommandHash: "hash", Item: over})
	line, _ := json.Marshal(factoryRecord{payload, factoryDigest(payload)})
	f, err := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(append(line, '\n'))
	f.Close()

	s, err = OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("an over-limit check log wedged the journal: %v", err)
	}
	defer s.Close()
	got, _ := s.Get(a.ID)
	requireStoredCheckLog(t, "replayed", got.Rounds[0].CI.Checks[0].LogTail)
	if _, err := s.Update(a.ID, "next", got.Version, json.RawMessage(`{"kind":"next"}`), func(i *FactoryItem) error {
		i.Title = "touched"
		return nil
	}, now); err != nil {
		t.Fatalf("the repaired item refused an update: %v", err)
	}
}

func TestFactoryStoreBoundsAnItemsOverLimitLogOnTheNextUpdate(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, _ := s.Create(factoryReq(), now)
	// A tail already past the limit, as an earlier build left in memory.
	s.items[a.ID] = func() FactoryItem {
		i := factoryCopy(a)
		i.Rounds = failedCheckRound(strings.Repeat("�", checkLogLimit/3+1))
		return i
	}()
	b, err := s.Update(a.ID, "next", a.Version, json.RawMessage(`{"kind":"next"}`), func(i *FactoryItem) error {
		i.Title = "touched"
		return nil
	}, now)
	if err != nil {
		t.Fatalf("the update was refused: %v", err)
	}
	requireStoredCheckLog(t, "bounded", b.Rounds[0].CI.Checks[0].LogTail)
	if !bytes.HasPrefix([]byte(b.Rounds[0].CI.Checks[0].LogTail), []byte("�")) {
		t.Fatal("the tail was not kept")
	}
}
