package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func factoryReq() FactoryCreate {
	return FactoryCreate{RequestID: "create", Title: "title", Plan: " plan\n", Spec: "spec", Config: FactoryConfig{RepoID: "repo", Native: true, NoRequiredCIAcknowledged: true}}
}
func TestFactoryStoreReplayAndCommandIdentity(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	req := factoryReq()
	a, e := s.Create(req, now)
	if e != nil {
		t.Fatal(e)
	}
	cmd := json.RawMessage(`{"kind":"approve","x":1}`)
	b, e := s.Update(a.ID, "approve", 1, cmd, func(i *FactoryItem) error {
		i.Approvals = append(i.Approvals, FactoryApproval{Revision: 1, Plan: i.Draft.Plan, Spec: i.Draft.Spec, PlanHash: FactoryPlanHash(i.Draft.Plan, i.Draft.Spec), Config: i.Draft.Config, ApprovedAt: now})
		i.State = "queued"
		return nil
	}, now)
	if e != nil {
		t.Fatal(e)
	}
	replay, e := s.Update(a.ID, "approve", 1, json.RawMessage(`{ "x":1, "kind":"approve" }`), nil, now)
	if e != nil || replay.Version != b.Version {
		t.Fatalf("replay: %v %+v", e, replay)
	}
	if _, e = s.Update(a.ID, "approve", 1, json.RawMessage(`{"kind":"stop"}`), nil, now); !errors.Is(e, ErrFactoryConflict) {
		t.Fatal(e)
	}
	if _, e = s.Update(a.ID, "stale", 1, cmd, nil, now); !errors.Is(e, ErrFactoryConflict) {
		t.Fatal(e)
	}
	s.Close()
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	got, _ := s.Get(a.ID)
	x, _ := json.Marshal(got)
	y, _ := json.Marshal(b)
	if string(x) != string(y) {
		t.Fatal("snapshot changed")
	}
	c, e := s.Create(req, now)
	if e != nil || c.Version != 1 {
		t.Fatal(e)
	}
	got.Approvals[0].Plan = "changed"
	got.Draft.Config.ImplementerRouting = json.RawMessage(`{}`)
	again, _ := s.Get(a.ID)
	if again.Approvals[0].Plan != req.Plan {
		t.Fatal("aliased")
	}
}
func TestFactoryStoreInterruptedAppendAndCorruption(t *testing.T) {
	for _, tail := range []string{"partial", "{}\n", "invalid\n"} {
		t.Run(tail, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := OpenFactoryStore(dir)
			s.Create(factoryReq(), time.Now())
			s.Close()
			p := filepath.Join(dir, "journal.jsonl")
			f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0600)
			f.WriteString(tail)
			f.Close()
			s, e := OpenFactoryStore(dir)
			if tail == "partial" {
				if e != nil {
					t.Fatal(e)
				}
				s.Close()
			} else if !errors.Is(e, ErrFactoryCorrupt) {
				t.Fatal(e)
			}
		})
	}
	for _, failure := range []string{"write", "sync"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := OpenFactoryStore(t.TempDir())
			defer s.Close()
			a, _ := s.Create(factoryReq(), time.Now())
			if failure == "write" {
				s.write = func([]byte) (int, error) { return 0, os.ErrPermission }
			} else {
				s.sync = func() error { return os.ErrPermission }
			}
			_, e := s.Update(a.ID, "fail", 1, json.RawMessage(`{}`), func(i *FactoryItem) error { i.Title = "bad"; return nil }, time.Now())
			if !errors.Is(e, ErrFactoryUnavailable) {
				t.Fatal(e)
			}
			b, _ := s.Get(a.ID)
			if b.Title != a.Title || b.Version != 1 {
				t.Fatal("published failure")
			}
			// The disk is still failing, so the write that follows is refused
			// again; a store that has recovered would say so by accepting it
			// once the seam works (TestFactoryStoreRecoversFromAFailedAppend).
			if _, e = s.Create(factoryReqNamed("retry", "retry"), time.Now()); !errors.Is(e, ErrFactoryUnavailable) {
				t.Fatal(e)
			}
		})
	}
}
func TestFactoryStoreExclusiveOwner(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = OpenFactoryStore(dir); !errors.Is(e, ErrFactoryLocked) {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	// Closing released the lock, so the next opener takes the store: a lock
	// file with no holder is the unlocked state.
	s, e = OpenFactoryStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	dir = t.TempDir()
	s, _ = OpenFactoryStore(dir)
	os.Remove(filepath.Join(dir, "owner.lock"))
	os.WriteFile(filepath.Join(dir, "owner.lock"), []byte("replacement"), 0600)
	s.Close()
	if _, e = os.Stat(filepath.Join(dir, "owner.lock")); e != nil {
		t.Fatal("removed foreign lock")
	}
}
func TestFactoryStoreValidation(t *testing.T) {
	s, _ := OpenFactoryStore(t.TempDir())
	defer s.Close()
	now := time.Now()
	for _, n := range []int{-1, -100} {
		r := factoryReq()
		r.Config.MaxRounds = n
		if _, e := s.Create(r, now); e == nil {
			t.Fatal("accepted negative")
		}
	}
	r := factoryReq()
	r.Plan = strings.Repeat("x", factoryImportLimit+1)
	if _, e := s.Create(r, now); e == nil {
		t.Fatal("accepted oversized plan")
	}
	if len(s.List()) != 0 {
		t.Fatal("invalid write")
	}
	a, e := s.Create(factoryReq(), now)
	if e != nil || a.Draft.Config.MaxRounds != 5 || a.Draft.Config.CIPollSeconds != 15 || a.Draft.Config.CIWaitSeconds != 1800 {
		t.Fatal(e, a)
	}
	_, e = s.Update(a.ID, "huge", 1, json.RawMessage(`"`+strings.Repeat("x", factoryRequestLimit)+`"`), nil, now)
	if e == nil {
		t.Fatal("oversized request")
	}
	_, e = s.Update(a.ID, "record", 1, json.RawMessage(`{}`), func(i *FactoryItem) error {
		i.History = []FactoryEvent{{Message: strings.Repeat("x", factoryRecordLimit)}}
		return nil
	}, now)
	if e == nil {
		t.Fatal("oversized record")
	}
	b, _ := s.Get(a.ID)
	if b.Version != 1 {
		t.Fatal("invalid published")
	}
}

func TestFactoryStoreRejectsCompleteCorruption(t *testing.T) {
	for _, kind := range []string{"checksum", "format", "sequence", "version", "middle"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := OpenFactoryStore(dir)
			s.Create(factoryReq(), time.Now())
			s.Close()
			path := filepath.Join(dir, "journal.jsonl")
			line, _ := os.ReadFile(path)
			var r factoryRecord
			json.Unmarshal(line, &r)
			var p factoryPayload
			json.Unmarshal(r.Payload, &p)
			switch kind {
			case "checksum":
				r.Checksum = "wrong"
			case "format":
				p.Format = 99
			case "sequence":
				p.Sequence = 4
			case "version":
				p.Item.Version = 2
			case "middle":
				os.WriteFile(path, append([]byte("partial\n"), line...), 0600)
			}
			if kind != "middle" {
				if kind != "checksum" {
					r.Payload, _ = json.Marshal(p)
					r.Checksum = factoryDigest(r.Payload)
				}
				b, _ := json.Marshal(r)
				os.WriteFile(path, append(b, '\n'), 0600)
			}
			if _, e := OpenFactoryStore(dir); !errors.Is(e, ErrFactoryCorrupt) {
				t.Fatal(e)
			}
		})
	}
}
func TestFactoryStoreInvalidMutationAndCopy(t *testing.T) {
	s, _ := OpenFactoryStore(t.TempDir())
	defer s.Close()
	r := factoryReq()
	r.Config.ImplementerRouting = json.RawMessage(`{"model":"chosen"}`)
	a, _ := s.Create(r, time.Now())
	a.Draft.Config.ImplementerRouting[2] = 'X'
	list := s.List()
	list[0].Draft.Config.ImplementerRouting[2] = 'Y'
	b, _ := s.Get(a.ID)
	if string(b.Draft.Config.ImplementerRouting) != `{"model":"chosen"}` {
		t.Fatal("raw message aliased")
	}
	for _, kind := range []string{"mutator", "identity", "state", "effects"} {
		_, e := s.Update(a.ID, kind, 1, json.RawMessage(`{}`), func(i *FactoryItem) error {
			switch kind {
			case "mutator":
				i.Title = "changed"
				return errors.New("no")
			case "identity":
				i.ID = "other"
			case "state":
				i.State = "unknown"
			case "effects":
				i.Effects = []FactoryEffect{{Status: "prepared"}, {Status: "uncertain"}}
			}
			return nil
		}, time.Now())
		if e == nil {
			t.Fatal("accepted", kind)
		}
	}
	b, _ = s.Get(a.ID)
	if b.Version != 1 || b.Title != r.Title {
		t.Fatal("invalid mutation published")
	}
}

func TestFactoryStoreReplaysNarrationItem(t *testing.T) {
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
	narrated, err := s.Update(a.ID, "narrate", a.Version, json.RawMessage(`{"narrate":true}`), func(i *FactoryItem) error {
		i.Rounds = []FactoryRound{{Number: 1, HeadSHA: "head", Implementation: &FactoryReport{OperationID: "op", Outcome: "complete", Narration: &FactoryNarration{Issue: "the issue", Approach: "the approach", Verification: "tests pass", Excerpts: []FactoryExcerpt{{Path: "web/bridge/x.go", Lang: "go", Code: "func A() {}"}}}}}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.Get(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := json.Marshal(got)
	y, _ := json.Marshal(narrated)
	if string(x) != string(y) {
		t.Fatal("narrated item did not replay identically")
	}
	narration := got.Rounds[0].Implementation.Narration
	if narration == nil || narration.Issue != "the issue" || len(narration.Excerpts) != 1 || narration.Excerpts[0].Path != "web/bridge/x.go" {
		t.Fatalf("narration lost on replay: %+v", narration)
	}
}

// TestFactoryHostSettingsDefaultIsOneLane pins the host that never wrote a
// setting: it runs one lane, its tag is the digest of the default's own bytes,
// and reading it does not materialise a file.
func TestFactoryHostSettingsDefaultIsOneLane(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, etag, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Lanes != 1 {
		t.Fatalf("default lanes = %d, want 1", got.Lanes)
	}
	want := factoryDigest([]byte(`{"lanes":1}`))
	if etag != want {
		t.Fatalf("default etag = %q, want the digest of the default's bytes %q", etag, want)
	}
	// A default is not materialised by reading it: the host writes its settings
	// only when a person does.
	if _, err := os.Stat(filepath.Join(dir, "host-settings.json")); !os.IsNotExist(err) {
		t.Fatalf("reading the default wrote a settings file: %v", err)
	}
	// The default's tag conditions a first write, and that write is stored
	// beside the journal exactly as it will be read back.
	next, tag, err := s.PutHostSettings(FactoryHostSettings{Lanes: 3}, etag)
	if err != nil {
		t.Fatalf("first write with the default's tag: %v", err)
	}
	if next.Lanes != 3 || tag != factoryDigest([]byte(`{"lanes":3}`)) {
		t.Fatalf("written = %+v %q", next, tag)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "host-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"lanes":3}` {
		t.Fatalf("stored bytes = %q", raw)
	}
	again, againTag, err := s.HostSettings()
	if err != nil || again.Lanes != 3 || againTag != tag {
		t.Fatalf("re-read = %+v %q %v", again, againTag, err)
	}
	// The stored value survives a restart: it is a file, not a process's state.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if restarted, restartedTag, err := reopened.HostSettings(); err != nil || restarted.Lanes != 3 || restartedTag != tag {
		t.Fatalf("after restart = %+v %q %v", restarted, restartedTag, err)
	}
}

// TestFactoryHostSettingsRefusesAStaleETag pins the conditional write: a tag
// that no longer names the stored bytes is a conflict and changes nothing, and
// a lane count below one is refused.
func TestFactoryHostSettingsRefusesAStaleETag(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, first, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PutHostSettings(FactoryHostSettings{Lanes: 2}, first); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PutHostSettings(FactoryHostSettings{Lanes: 5}, first); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stale tag = %v, want ErrFactoryConflict", err)
	}
	kept, tag, err := s.HostSettings()
	if err != nil {
		t.Fatal(err)
	}
	if kept.Lanes != 2 {
		t.Fatalf("the refused write changed the settings to %+v", kept)
	}
	// An empty If-Match is the unconditional write, as it is for the bridge's
	// other settings.
	if _, _, err = s.PutHostSettings(FactoryHostSettings{Lanes: 4}, ""); err != nil {
		t.Fatalf("unconditional write: %v", err)
	}
	if _, _, err = s.PutHostSettings(FactoryHostSettings{Lanes: 0}, tag); err == nil {
		t.Fatal("accepted zero lanes")
	}
	if now, _, err := s.HostSettings(); err != nil || now.Lanes != 4 {
		t.Fatalf("settings after the refused zero = %+v %v", now, err)
	}
}

// TestFactoryHostSettingsBundleLimit pins bundleLimit as a host setting (design
// H3): absent is the 2 GiB default, a stored value is kept, and a negative one
// — not a size any transfer could be held to — is refused.
func TestFactoryHostSettingsBundleLimit(t *testing.T) {
	if got := factoryBundleLimitFor(factoryDefaultHostSettings); got != int64(2)<<30 {
		t.Fatalf("default bundle limit = %d, want the 2 GiB default %d", got, factoryBundleLimitDefault)
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, BundleLimit: -1}, ""); err == nil {
		t.Fatal("accepted a negative bundle limit")
	}
	stored, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1, BundleLimit: 64 << 20}, "")
	if err != nil {
		t.Fatalf("store a bundle limit: %v", err)
	}
	if got := factoryBundleLimitFor(stored); got != int64(64)<<20 {
		t.Fatalf("stored bundle limit reads as %d, want %d", got, int64(64)<<20)
	}
}

// TestFactoryHostSettingsAboveTheSlotLimitIsCapped pins the cap: a stored lane
// count above what the host's slots can run is honoured as the ceiling and
// reported as such, and the stored value is kept, so raising the limit restores
// it.
func TestFactoryHostSettingsAboveTheSlotLimitIsCapped(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c := NewFactoryController(s, nil, nil)
	c.SetSlotLimit(2)
	settings, etag, err := s.PutHostSettings(FactoryHostSettings{Lanes: 6}, "")
	if err != nil {
		t.Fatal(err)
	}
	state := c.factoryHostSettingsState(settings, etag)
	if state.Settings.Lanes != 6 {
		t.Fatalf("stored lanes = %d, want the written 6", state.Settings.Lanes)
	}
	// Two slots hold one work item of two workers, so the host runs one lane
	// however many were stored.
	if state.SlotLimit != 2 || state.LaneCeiling != 1 || state.Effective != 1 {
		t.Fatalf("state = %+v, want slot limit 2, ceiling 1 and 1 effective lane", state)
	}
	if state.EffectiveReason == "" {
		t.Fatal("a stored count above the ceiling was capped without saying why")
	}
	if state.ETag != etag {
		t.Fatalf("state etag = %q, want %q", state.ETag, etag)
	}
	// A value below the ceiling runs as it stands, and nothing explains it.
	settings, etag, err = s.PutHostSettings(FactoryHostSettings{Lanes: 1}, etag)
	if err != nil {
		t.Fatal(err)
	}
	if state = c.factoryHostSettingsState(settings, etag); state.Effective != 1 {
		t.Fatalf("state = %+v, want 1 effective lane", state)
	}
	if state.EffectiveReason != "" {
		t.Fatalf("a count nothing capped was explained: %q", state.EffectiveReason)
	}
	// A controller that was never told the limit reports the fleet's default,
	// capped by the same rule.
	plain := NewFactoryController(s, nil, nil).factoryHostSettingsState(FactoryHostSettings{Lanes: 9}, etag)
	if plain.SlotLimit != factoryDefaultSlotLimit {
		t.Fatalf("a controller with no slot limit did not default to %d", factoryDefaultSlotLimit)
	}
	if want := factoryDefaultSlotLimit / factoryMaxWorkersPerItem; plain.Effective != want {
		t.Fatalf("effective lanes = %d with no slot limit set, want %d", plain.Effective, want)
	}
}

// TestFactoryLanesAreCappedByTheWorkersAnItemHolds is task 2 of the factory
// reliability plan: the lanes a host runs are its slots divided by the workers
// one item can hold at once, never below one, because a lane that promised the
// slot count would promise the host more workers than it has slots — 16 lanes on
// 16 slots asked for up to 32 agents and the pass that asked for them blocked
// (finding 2).
func TestFactoryLanesAreCappedByTheWorkersAnItemHolds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		slots   int
		stored  int
		lanes   int
		ceiling int
	}{
		{name: "one slot still runs one lane", slots: 1, stored: 4, lanes: 1, ceiling: 1},
		{name: "two slots are one item", slots: 2, stored: 4, lanes: 1, ceiling: 1},
		{name: "three slots are one item", slots: 3, stored: 4, lanes: 1, ceiling: 1},
		{name: "four slots are two items", slots: 4, stored: 4, lanes: 2, ceiling: 2},
		{name: "eight slots are four items", slots: 8, stored: 8, lanes: 4, ceiling: 4},
		{name: "the incident's sixteen", slots: 16, stored: 16, lanes: 8, ceiling: 8},
		{name: "a stored count under the ceiling stands", slots: 16, stored: 3, lanes: 3, ceiling: 8},
		{name: "one stored lane stands", slots: 16, stored: 1, lanes: 1, ceiling: 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			c := NewFactoryController(s, nil, nil)
			c.SetSlotLimit(tc.slots)
			if got := c.effectiveLanes(tc.stored); got != tc.lanes {
				t.Fatalf("%d slots run %d lanes for a stored %d, want %d", tc.slots, got, tc.stored, tc.lanes)
			}
			state := c.factoryHostSettingsState(FactoryHostSettings{Lanes: tc.stored}, "etag")
			if state.LaneCeiling != tc.ceiling {
				t.Fatalf("%d slots report a ceiling of %d, want %d", tc.slots, state.LaneCeiling, tc.ceiling)
			}
			// The cap reduces the count that runs, never the count stored.
			if state.Settings.Lanes != tc.stored {
				t.Fatalf("the stored %d lanes became %d", tc.stored, state.Settings.Lanes)
			}
			capped := tc.stored > tc.lanes
			if capped != (state.EffectiveReason != "") {
				t.Fatalf("capped=%v with reason %q", capped, state.EffectiveReason)
			}
		})
	}
}

// TestFactoryLanesCapReasonNamesWhatCappedIt holds the sentence to the two
// numbers a person can act on: the host's slots, and the workers one item holds.
func TestFactoryLanesCapReasonNamesWhatCappedIt(t *testing.T) {
	reason := factoryLanesCapReason(16, 8, 16)
	for _, want := range []string{"8 lanes", "16 agent slots", "2 workers", "16 lanes you stored"} {
		if !strings.Contains(reason, want) {
			t.Fatalf("the reason does not name %q: %s", want, reason)
		}
	}
	if got := factoryLanesCapReason(4, 4, 16); got != "" {
		t.Fatalf("an uncapped count was explained: %q", got)
	}
	// A host of one slot says so in the singular, and still names the worker
	// count that made one lane of it.
	one := factoryLanesCapReason(4, 1, 1)
	for _, want := range []string{"runs 1 lane", "1 agent slot", "2 workers"} {
		if !strings.Contains(one, want) {
			t.Fatalf("the one-slot reason does not name %q: %s", want, one)
		}
	}
	if factorySlotsPerLane() != factoryMaxWorkersPerItem {
		t.Fatalf("a lane claims %d slots but an item holds %d workers", factorySlotsPerLane(), factoryMaxWorkersPerItem)
	}
}

func TestFactoryStoreReplaysPreSliceEntryWithoutNarration(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	req := factoryReq()
	config := req.Config
	config.TargetBranch = "main"
	item := FactoryItem{
		ID: "pre-slice-item", Title: req.Title, State: "checking", Version: 1, RepoID: config.RepoID,
		Branch: "marshal/factory/item", BaseSHA: "base", Draft: req,
		Approvals: []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: config, ApprovedAt: now}},
		// A pre-slice report carries no narration: the journal predates the field.
		Rounds:    []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base", Implementation: &FactoryReport{OperationID: "op", Outcome: "complete", Summary: "implemented"}}},
		CreatedAt: now, UpdatedAt: now,
	}
	payload, err := json.Marshal(factoryPayload{Format: 1, Sequence: 1, RequestID: "pre-slice", ItemID: item.ID, CommandHash: "pre-slice", Item: item})
	if err != nil {
		t.Fatal(err)
	}
	line, err := json.Marshal(factoryRecord{Payload: payload, Checksum: factoryDigest(payload)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "journal.jsonl"), append(line, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("pre-slice journal did not open: %v", err)
	}
	defer s.Close()
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != item.State || len(got.Rounds) != 1 || got.Rounds[0].Implementation == nil || got.Rounds[0].Implementation.Summary != "implemented" {
		t.Fatalf("pre-slice entry lost: %+v", got)
	}
	if got.Rounds[0].Implementation.Narration != nil {
		t.Fatalf("pre-slice report gained a narration: %+v", got.Rounds[0].Implementation.Narration)
	}
}

type liveDeltaKey struct {
	itemID  string
	version uint64
	resync  bool
}

type liveDeltaSink struct {
	mu     sync.Mutex
	deltas []contract.FactoryItemDelta
}

func newLiveDeltaSink() *liveDeltaSink { return &liveDeltaSink{} }

func (s *liveDeltaSink) sink(v any) {
	d, ok := v.(contract.FactoryItemDelta)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deltas = append(s.deltas, d)
}

func (s *liveDeltaSink) snapshot() []contract.FactoryItemDelta {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]contract.FactoryItemDelta(nil), s.deltas...)
}

func liveFactoryDeltaKey(d contract.FactoryItemDelta) liveDeltaKey {
	return liveDeltaKey{itemID: d.ItemID, version: d.Version, resync: d.Resync}
}

func liveFactoryItemDelta(id string, version uint64) contract.FactoryItemDelta {
	return contract.FactoryItemDelta{Kind: contract.DeltaFactoryItem, ItemID: id, Version: version}
}

func liveFactoryResyncDelta() contract.FactoryItemDelta {
	return contract.FactoryItemDelta{Kind: contract.DeltaFactoryItem, Resync: true}
}

func liveFactoryDeltaCount(s *liveDeltaSink, want contract.FactoryItemDelta) int {
	n := 0
	for _, got := range s.snapshot() {
		if got == want {
			n++
		}
	}
	return n
}

func liveFactoryUntil(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func liveFactoryWait(t *testing.T, s *liveDeltaSink, want contract.FactoryItemDelta) {
	t.Helper()
	liveFactoryUntil(t, "factory live delta "+string(want.Kind), func() bool {
		return liveFactoryDeltaCount(s, want) > 0
	})
}

func liveFactoryWaitItem(t *testing.T, s *liveDeltaSink, id string, version uint64) {
	t.Helper()
	liveFactoryWait(t, s, liveFactoryItemDelta(id, version))
}

func liveFactoryWaitResync(t *testing.T, s *liveDeltaSink) {
	t.Helper()
	liveFactoryWait(t, s, liveFactoryResyncDelta())
}

func liveFactoryAssertExactly(t *testing.T, s *liveDeltaSink, want ...contract.FactoryItemDelta) {
	t.Helper()
	got := s.snapshot()
	if len(got) != len(want) {
		t.Fatalf("factory live deltas = %+v, want %+v", got, want)
	}
	counts := make(map[liveDeltaKey]int, len(got))
	for _, d := range got {
		counts[liveFactoryDeltaKey(d)]++
	}
	for _, d := range want {
		counts[liveFactoryDeltaKey(d)]--
	}
	for key, n := range counts {
		if n != 0 {
			t.Fatalf("factory live delta %+v appeared %d times too often; got %+v", key, n, got)
		}
	}
}

func liveFactoryClose(t *testing.T, s *FactoryStore) {
	t.Helper()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.liveDone == nil {
		return
	}
	select {
	case <-s.liveDone:
	case <-time.After(5 * time.Second):
		t.Fatal("factory live drain did not stop on Close")
	}
}

func liveFactoryStore(t *testing.T, dirs ...string) (*FactoryStore, *liveDeltaSink) {
	t.Helper()
	dir := t.TempDir()
	if len(dirs) > 0 {
		dir = dirs[0]
	}
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	sink := newLiveDeltaSink()
	s.attachLiveSink(sink.sink)
	return s, sink
}

func TestFactoryLiveDurability(t *testing.T) {
	s, sink := liveFactoryStore(t)
	now := time.Now().UTC()

	draft, err := s.Create(factoryReqNamed("live-create", "live create"), now)
	if err != nil {
		t.Fatal(err)
	}
	liveFactoryWaitItem(t, sink, draft.ID, 1)

	controller := NewFactoryController(s, &loopEffects{store: s}, func() time.Time { return now })
	approved, err := controller.Command(context.Background(), draft.ID, FactoryCommand{
		RequestID: "live-approve", Kind: "approve", ExpectedVersion: draft.Version,
	})
	if err != nil {
		t.Fatal(err)
	}
	liveFactoryWaitItem(t, sink, draft.ID, approved.Version)

	discardable, err := s.Create(factoryReqNamed("live-discard-draft", "live discard draft"), now)
	if err != nil {
		t.Fatal(err)
	}
	liveFactoryWaitItem(t, sink, discardable.ID, 1)
	discarded, err := discardDraft(t, controller, discardable.ID, "live-discard", "the split was wrong")
	if err != nil {
		t.Fatal(err)
	}
	liveFactoryWaitItem(t, sink, discardable.ID, discarded.Version)

	if _, err := controller.Command(context.Background(), draft.ID, FactoryCommand{
		RequestID: "live-stale", Kind: "approve", ExpectedVersion: 1,
	}); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stale command = %v, want ErrFactoryConflict", err)
	}
	replayed, err := s.Create(factoryReqNamed("live-create", "live create"), now)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.ID != draft.ID || replayed.Version != draft.Version {
		t.Fatalf("replayed create = %+v, want %+v", replayed, draft)
	}

	dir := filepath.Dir(s.file.Name())
	liveFactoryClose(t, s)
	liveFactoryAssertExactly(t, sink,
		liveFactoryItemDelta(draft.ID, 1),
		liveFactoryItemDelta(draft.ID, approved.Version),
		liveFactoryItemDelta(discardable.ID, 1),
		liveFactoryItemDelta(discardable.ID, discarded.Version),
	)

	reopened, reopenedSink := liveFactoryStore(t, dir)
	liveFactoryClose(t, reopened)
	liveFactoryAssertExactly(t, reopenedSink)

	unsynced, unsyncedSink := liveFactoryStore(t, dir)
	unsynced.sync = func() error { return errors.New("sync failed") }
	if _, err := unsynced.Create(factoryReqNamed("live-failed-sync", "live failed sync"), now); !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("failed sync = %v, want ErrFactoryUnavailable", err)
	}
	liveFactoryClose(t, unsynced)
	liveFactoryAssertExactly(t, unsyncedSink)

	batch, batchSink := liveFactoryStore(t)
	first := factoryReqNamed("live-batch-first", "live batch first")
	a, err := batch.Create(first, now)
	if err != nil {
		t.Fatal(err)
	}
	second := factoryReqNamed("live-batch-second", "live batch second")
	b, err := batch.Create(second, now)
	if err != nil {
		t.Fatal(err)
	}
	liveFactoryWaitItem(t, batchSink, a.ID, 1)
	liveFactoryWaitItem(t, batchSink, b.ID, 1)
	writes := 0
	realWrite := batch.write
	batch.write = func(line []byte) (int, error) {
		writes++
		if writes == 2 {
			return 0, errors.New("disk full")
		}
		return realWrite(line)
	}
	_, err = batch.Discard(FactoryDiscardRequest{RequestID: "live-batch", Items: []FactoryDiscardItem{
		{ID: a.ID, ExpectedVersion: a.Version},
		{ID: b.ID, ExpectedVersion: b.Version},
	}}, nil, now)
	if !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("partial batch = %v, want ErrFactoryUnavailable", err)
	}
	liveFactoryClose(t, batch)
	liveFactoryAssertExactly(t, batchSink,
		liveFactoryItemDelta(a.ID, 1),
		liveFactoryItemDelta(b.ID, 1),
		liveFactoryItemDelta(a.ID, 2),
	)
}

// hotSetItem appends one item under id at the given state, submission and
// version, so a test can set what the archive and the submission index read.
func hotSetItem(t *testing.T, s *FactoryStore, id, state, submission string, version uint64, at time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	i := FactoryItem{
		ID: id, Title: req.Title, State: state, Version: version,
		Draft: factoryStoredDraft(req), RepoID: req.Config.RepoID,
		Branch: "marshal/factory/" + id, CreatedAt: at, UpdatedAt: at,
	}
	if submission != "" {
		i.Submission = &contract.FactorySubmissionRef{ID: submission, Title: submission, Position: 1, Size: 1}
	}
	got, err := s.append("req-"+id+"-"+state+"-"+strconv.FormatUint(version, 10), "hash-"+id+"-"+strconv.FormatUint(version, 10), i)
	if err != nil {
		t.Fatalf("append %s v%d: %v", id, version, err)
	}
	return got
}

func hotSetIDs(items []FactoryItem) []string {
	ids := make([]string, 0, len(items))
	for _, i := range items {
		ids = append(ids, i.ID)
	}
	return ids
}

// TestListSkipsArchived pins the hot set (spec D2): an item closed more than
// factoryArchiveAfter ago is listed only by ListAll; one closed an hour ago is in
// both, and a live item is never archived however old it is.
func TestListSkipsArchived(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	old := hotSetItem(t, s, "archived", "closed", "", 1, now.Add(-25*time.Hour))
	hotSetItem(t, s, "recent", "closed", "", 1, now.Add(-time.Hour))
	hotSetItem(t, s, "live", "queued", "", 1, now.Add(-48*time.Hour))
	discarded := hotSetItem(t, s, "gone", "discarded", "", 1, now.Add(-25*time.Hour))
	s.now = func() time.Time { return now }

	if got := strings.Join(hotSetIDs(s.List()), ","); got != "live,recent" {
		t.Fatalf("List = %q, want live,recent", got)
	}
	if got := strings.Join(hotSetIDs(s.ListAll()), ","); got != "archived,gone,live,recent" {
		t.Fatalf("ListAll = %q, want every item", got)
	}
	for _, want := range []FactoryItem{old, discarded} {
		got, err := s.Get(want.ID)
		if err != nil || got.ID != want.ID {
			t.Fatalf("Get(%s) = %+v, %v", want.ID, got, err)
		}
	}
}

// TestGetAnswersArchived pins that Get answers an archived item by its id.
func TestGetAnswersArchived(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	old := hotSetItem(t, s, "archived", "closed", "sub-a", 1, now.Add(-25*time.Hour))
	s.now = func() time.Time { return now }
	got, err := s.Get(old.ID)
	if err != nil || got.ID != old.ID || got.Version != old.Version {
		t.Fatalf("Get(%s) = %+v, %v", old.ID, got, err)
	}
	if _, sizes, err := s.GetWithSizes(old.ID); err != nil || sizes["sub-a"] != 1 {
		t.Fatalf("GetWithSizes(%s) = %v, %v", old.ID, sizes, err)
	}
}

// TestSubmissionSizesIndexMatchesCount pins the submission index (spec D3): after
// replay and after a sequence of appends that moves a member's submission and
// discards one, the index equals a count over every item.
func TestSubmissionSizesIndexMatchesCount(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	check := func(where string) {
		t.Helper()
		index := s.SubmissionSizes()
		want := factorySubmissionSizes(s.ListAll())
		if len(index) != len(want) {
			t.Fatalf("%s: index = %v, want %v", where, index, want)
		}
		for id, n := range want {
			if index[id] != n {
				t.Fatalf("%s: index[%s] = %d, want %d", where, id, index[id], n)
			}
		}
	}
	hotSetItem(t, s, "one", "queued", "sub-a", 1, at)
	hotSetItem(t, s, "two", "queued", "sub-a", 1, at)
	hotSetItem(t, s, "three", "queued", "sub-b", 1, at)
	check("after create")
	hotSetItem(t, s, "two", "queued", "sub-b", 2, at)
	check("after moving a member")
	hotSetItem(t, s, "three", "discarded", "sub-b", 2, at)
	check("after a discard")
	hotSetItem(t, s, "one", "closed", "sub-a", 2, at)
	check("after a close")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check("after replay")
}
