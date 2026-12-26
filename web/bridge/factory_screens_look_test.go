package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type screensFixture struct {
	t      *testing.T
	w      *factoryWorkers
	store  *FactoryStore
	root   string
	item   FactoryItem
	effect FactoryEffect
}

func newScreensFixture(t *testing.T, mode, model string, first func(context.Context, []string, string) (factoryFirstLook, error), look func(context.Context, factoryLookRequest) (factoryLookAnswer, error)) *screensFixture {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1, QuickDecisions: &FactoryQuickDecisions{Model: "d/quick"}}, ""); err != nil {
		t.Fatalf("host settings: %v", err)
	}
	ws := &Workspace{projectSettings: map[string]ProjectSettings{}}
	root := t.TempDir()
	if mode != "" || model != "" {
		ws.projectSettings[root] = ProjectSettings{QuickChecks: &QuickChecks{Screens: mode, ScreensModel: model}}
	}
	fx := &factoryEffects{pictures: &factoryPictureReviews{first: first, look: look}}
	fleet := &Fleet{ws: ws, factory: &FactoryController{store: store, effects: fx}}
	w := &factoryWorkers{fleet: fleet, pictures: &store.pictures}
	item := FactoryItem{ID: "item-1", ProjectRoot: root, Rounds: []FactoryRound{{Number: 1, StartedAt: time.Unix(100, 0)}}}
	effect := FactoryEffect{ID: "review-1", Kind: "review", CreatedAt: time.Unix(200, 0)}
	return &screensFixture{t: t, w: w, store: store, root: root, item: item, effect: effect}
}

func screensShotsShot(screen, c string, width int, theme, before, after string) FactoryShot {
	return FactoryShot{Screen: screen, Case: c, Width: width, Theme: theme, Before: before, After: after}
}

func TestChangedShots(t *testing.T) {
	shots := []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "b1", "a1"),
		screensShotsShot("a", "ready", 390, "dark", "a2", "a2"),
		screensShotsShot("a", "ready", 390, "dark", "", ""),
		screensShotsShot("b", "ready", 390, "dark", "", "b2"),
	}
	changed := factoryChangedShots(shots)
	if len(changed) != 2 || changed[0].After != "a1" || changed[1].After != "b2" {
		t.Fatalf("changed = %+v", changed)
	}
}

func TestScreensLookOffAsksNothing(t *testing.T) {
	var firstCalls, lookCalls atomic.Int32
	f := newScreensFixture(t, "", "d/model",
		func(context.Context, []string, string) (factoryFirstLook, error) {
			firstCalls.Add(1)
			return factoryFirstLook{Model: "d/quick", Scores: map[string]float64{"fault": 0.1}}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			lookCalls.Add(1)
			return factoryLookAnswer{}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "", "a1"),
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.w.screensLook(context.Background(), f.item, f.effect); got != nil {
		t.Fatalf("look = %+v, want nil when off", got)
	}
	if firstCalls.Load() != 0 || lookCalls.Load() != 0 {
		t.Fatalf("asked first=%d look=%d, want none", firstCalls.Load(), lookCalls.Load())
	}
	if _, found, err := factoryReadSecondLook(f.store.dir, f.item.ID); err != nil || found {
		t.Fatalf("record = %v, found %v, want none", err, found)
	}
}

func TestScreensLookSkipsUnchanged(t *testing.T) {
	var firstCalls atomic.Int32
	f := newScreensFixture(t, "on", "d/model",
		func(context.Context, []string, string) (factoryFirstLook, error) {
			firstCalls.Add(1)
			return factoryFirstLook{}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			return factoryLookAnswer{}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "same", "same"),
		screensShotsShot("a", "ready", 390, "light", "", ""),
	}); err != nil {
		t.Fatal(err)
	}
	got := f.w.screensLook(context.Background(), f.item, f.effect)
	if got == nil || got.Changed != 0 || got.Looked != 0 || len(got.Faults) != 0 {
		t.Fatalf("look = %+v, want nothing changed", got)
	}
	if firstCalls.Load() != 0 {
		t.Fatalf("asked %d times, want none", firstCalls.Load())
	}
}

func TestScreensLookConfirmsBeforeItCounts(t *testing.T) {
	var mu sync.Mutex
	var requests []factoryLookRequest
	f := newScreensFixture(t, "on", "d/model",
		func(_ context.Context, models []string, after string) (factoryFirstLook, error) {
			if len(models) != 1 || models[0] != "d/quick" {
				t.Errorf("models = %v", models)
			}
			if strings.HasSuffix(after, "quiet") {
				return factoryFirstLook{Model: "d/quick", Scores: map[string]float64{"fault": 0.1}}, nil
			}
			return factoryFirstLook{Model: "d/quick", Scores: map[string]float64{"cutoff": 0.96}}, nil
		},
		func(_ context.Context, r factoryLookRequest) (factoryLookAnswer, error) {
			mu.Lock()
			requests = append(requests, r)
			mu.Unlock()
			if strings.HasSuffix(r.After, "unconfirmed") {
				return factoryLookAnswer{Fault: false}, nil
			}
			return factoryLookAnswer{Fault: true, Problem: "The button is cut off."}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("work item", "ready", 390, "dark", "before-1", "confirmed"),
		screensShotsShot("work item", "empty", 390, "dark", "", "quiet"),
		screensShotsShot("work item", "stale", 390, "dark", "", "unconfirmed"),
	}); err != nil {
		t.Fatal(err)
	}
	got := f.w.screensLook(context.Background(), f.item, f.effect)
	if got == nil {
		t.Fatal("look = nil")
	}
	if got.Changed != 3 || got.Looked != 3 {
		t.Fatalf("changed=%d looked=%d, want 3 and 3", got.Changed, got.Looked)
	}
	if len(got.Faults) != 1 {
		t.Fatalf("faults = %+v, want one confirmed", got.Faults)
	}
	fault := got.Faults[0]
	if fault.Shot.After != "confirmed" || fault.Shot.Case != "ready" || fault.Problem != "The button is cut off." {
		t.Fatalf("fault = %+v", fault)
	}
	if !strings.Contains(fault.Sure, "cut off") || !strings.Contains(fault.Sure, "96%") {
		t.Fatalf("sure = %q", fault.Sure)
	}
	if len(requests) != 2 {
		t.Fatalf("second look requests = %+v, want two", requests)
	}
	for _, r := range requests {
		if r.Model != "d/model" {
			t.Fatalf("second look model = %q", r.Model)
		}
		if !strings.Contains(r.Report, "cut off") {
			t.Fatalf("report = %q", r.Report)
		}
		if strings.HasSuffix(r.After, "/confirmed") && !strings.HasSuffix(r.Before, "before-1") {
			t.Fatalf("before = %q", r.Before)
		}
	}
	rec, found, err := factoryReadSecondLook(f.store.dir, f.item.ID)
	if err != nil || !found || rec.Screens == nil || len(rec.Screens.Faults) != 1 {
		t.Fatalf("record = %+v, found %v, err %v", rec, found, err)
	}
}

func TestScreensLookStopsAtItsTime(t *testing.T) {
	f := newScreensFixture(t, "on", "d/model",
		func(ctx context.Context, _ []string, after string) (factoryFirstLook, error) {
			if strings.HasSuffix(after, "quick") {
				return factoryFirstLook{Model: "d/quick", Scores: map[string]float64{"fault": 0.9}}, nil
			}
			<-ctx.Done()
			return factoryFirstLook{}, ctx.Err()
		},
		func(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error) {
			if strings.HasSuffix(r.After, "quick") {
				return factoryLookAnswer{Fault: true, Problem: "Overlaps."}, nil
			}
			<-ctx.Done()
			return factoryLookAnswer{}, ctx.Err()
		})
	var shots []FactoryShot
	for _, name := range []string{"quick", "slow1", "slow2", "slow3", "slow4"} {
		shots = append(shots, screensShotsShot("a", name, 390, "dark", "", name))
	}
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, shots); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	got := f.w.screensLook(ctx, f.item, f.effect)
	if got == nil || got.Changed != 5 {
		t.Fatalf("look = %+v", got)
	}
	if got.Looked != 1 || len(got.Faults) != 1 {
		t.Fatalf("looked=%d faults=%+v, want what was found kept", got.Looked, got.Faults)
	}
	rec, found, err := factoryReadSecondLook(f.store.dir, f.item.ID)
	if err != nil || !found || rec.Screens == nil || rec.Screens.Looked != 1 {
		t.Fatalf("record = %+v, found %v, err %v", rec, found, err)
	}
}

func TestScreensLookOtherRound(t *testing.T) {
	var firstCalls atomic.Int32
	f := newScreensFixture(t, "on", "d/model",
		func(context.Context, []string, string) (factoryFirstLook, error) {
			firstCalls.Add(1)
			return factoryFirstLook{}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			return factoryLookAnswer{}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 2, []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "", "a1"),
	}); err != nil {
		t.Fatal(err)
	}
	got := f.w.screensLook(context.Background(), f.item, f.effect)
	if got == nil || got.Round != 1 || got.Changed != 0 || got.Looked != 0 {
		t.Fatalf("look = %+v, want round 1 with no pictures", got)
	}
	if firstCalls.Load() != 0 {
		t.Fatalf("asked %d times, want none", firstCalls.Load())
	}
}

func TestScreensLookIsNotRepeated(t *testing.T) {
	var firstCalls atomic.Int32
	f := newScreensFixture(t, "on", "d/model",
		func(context.Context, []string, string) (factoryFirstLook, error) {
			firstCalls.Add(1)
			return factoryFirstLook{}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			return factoryLookAnswer{}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "", "a1"),
	}); err != nil {
		t.Fatal(err)
	}
	first := f.w.screensLook(context.Background(), f.item, f.effect)
	if first == nil || first.Looked != 1 {
		t.Fatalf("first look = %+v", first)
	}
	if firstCalls.Load() != 1 {
		t.Fatalf("asked %d times, want 1", firstCalls.Load())
	}
	second := f.w.screensLook(context.Background(), f.item, f.effect)
	if second == nil || second.Looked != 1 || firstCalls.Load() != 1 {
		t.Fatalf("second look = %+v, asked %d times, want kept", second, firstCalls.Load())
	}
	// A different mode asks again.
	f.w.fleet.ws.projectSettings[f.root] = ProjectSettings{QuickChecks: &QuickChecks{Screens: "record", ScreensModel: "d/model"}}
	third := f.w.screensLook(context.Background(), f.item, f.effect)
	if third == nil || third.Mode != "record" || firstCalls.Load() != 2 {
		t.Fatalf("third look = %+v, asked %d times, want a new look", third, firstCalls.Load())
	}
}

func TestScreensLookKeepsTheNits(t *testing.T) {
	f := newScreensFixture(t, "on", "d/model",
		func(context.Context, []string, string) (factoryFirstLook, error) {
			return factoryFirstLook{}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			return factoryLookAnswer{}, nil
		})
	if err := factoryWriteSecondLook(f.store.dir, f.item.ID, factorySecondLookRecord{
		Round: 1, EffectID: "review-1", Model: "d/quick",
		Nits: []FactoryNitSecondLook{{Index: 0, Title: "Rename it", Serious: 0.9, Raised: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "", "a1"),
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.w.screensLook(context.Background(), f.item, f.effect); got == nil {
		t.Fatal("look = nil")
	}
	rec, found, err := factoryReadSecondLook(f.store.dir, f.item.ID)
	if err != nil || !found {
		t.Fatalf("record = %+v, found %v, err %v", rec, found, err)
	}
	if len(rec.Nits) != 1 || rec.Nits[0].Title != "Rename it" {
		t.Fatalf("nits = %+v, want kept", rec.Nits)
	}
	if rec.Screens == nil {
		t.Fatalf("screens = nil")
	}
}

func TestScreensLookErrorCostsThatPicture(t *testing.T) {
	f := newScreensFixture(t, "on", "d/model",
		func(_ context.Context, _ []string, after string) (factoryFirstLook, error) {
			if strings.HasSuffix(after, "bad") {
				return factoryFirstLook{}, errors.New("boom")
			}
			return factoryFirstLook{}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			return factoryLookAnswer{}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("a", "ready", 390, "dark", "", "bad"),
		screensShotsShot("a", "empty", 390, "dark", "", "good"),
	}); err != nil {
		t.Fatal(err)
	}
	got := f.w.screensLook(context.Background(), f.item, f.effect)
	if got == nil || got.Changed != 2 || got.Looked != 1 {
		t.Fatalf("look = %+v, want 1 of 2 looked", got)
	}
}

func TestScreensLookOlderRoundKeepsNewer(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	if err := factoryWriteSecondLook(dir, "item-1", factorySecondLookRecord{
		Round: 2, EffectID: "review-2",
		Screens: &FactoryScreensLook{Mode: "on", Round: 2, Changed: 5, Looked: 5, Faults: []FactoryScreensFault{}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := factorySaveScreensLook(dir, "item-1", &FactoryScreensLook{Mode: "on", Round: 1, Changed: 1, Looked: 1, Faults: []FactoryScreensFault{}}); err != nil {
		t.Fatal(err)
	}
	rec, found, err := factoryReadSecondLook(dir, "item-1")
	if err != nil || !found || rec.Screens == nil || rec.Screens.Round != 2 || rec.Screens.Changed != 5 {
		t.Fatalf("record = %+v, found %v, err %v, want round 2 kept", rec, found, err)
	}
}

func TestScreensLookUnreadableRecordIsNotReset(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	if err := os.MkdirAll(filepath.Join(dir, "second-looks"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := factorySecondLookPath(dir, "item-1")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := factorySaveScreensLook(dir, "item-1", &FactoryScreensLook{Mode: "on", Round: 1, Faults: []FactoryScreensFault{}}); err == nil {
		t.Fatal("save over an unreadable record: err = nil, want error")
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "{not json" {
		t.Fatalf("record = %q, err %v, want left alone", raw, err)
	}
}

func TestSecondLookRouteHasScreens(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	item := FactoryItem{
		ID: "item-1",
		Rounds: []FactoryRound{
			{Number: 1, Review: &FactoryReport{OperationID: "review-1", Outcome: "complete"}},
		},
	}
	rec := factorySecondLookRecord{
		Round: 1, EffectID: "review-1", Model: "d/quick",
		Screens: &FactoryScreensLook{Round: 1, Mode: "on", Changed: 2, Looked: 2,
			Faults: []FactoryScreensFault{{Shot: FactoryShot{Screen: "a", Case: "ready", Width: 390, Theme: "dark"}, Problem: "Cut off."}}},
	}
	if err := factoryWriteSecondLook(dir, item.ID, rec); err != nil {
		t.Fatal(err)
	}
	got := factorySecondLookAnswer(dir, item, "")
	if got.Screens == nil || got.Screens.Round != 1 || len(got.Screens.Faults) != 1 {
		t.Fatalf("answer = %+v, want screens served whatever the mode now is", got)
	}
	// A record from an older round is not served once the item moved on.
	moved := item
	moved.Rounds = append(moved.Rounds, FactoryRound{Number: 2})
	got = factorySecondLookAnswer(dir, moved, "on")
	if got.Screens != nil {
		t.Fatalf("screens = %+v, want none for an older round", got.Screens)
	}
}

func TestQuickChecksScreensSetting(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	for _, mode := range []string{"", "record", "on"} {
		model := ""
		if mode != "" {
			model = "d/model"
		}
		if _, _, err := f.fleet.validateProjectSettings(f.root, ProjectSettings{QuickChecks: &QuickChecks{Screens: mode, ScreensModel: model}}); err != nil {
			t.Errorf("mode %q refused: %v", mode, err)
		}
	}
	if _, _, err := f.fleet.validateProjectSettings(f.root, ProjectSettings{QuickChecks: &QuickChecks{Screens: "sometimes", ScreensModel: "d/model"}}); err == nil || !strings.Contains(err.Error(), "quickChecks.screens") {
		t.Fatalf("bad mode: err = %v", err)
	}
	if _, _, err := f.fleet.validateProjectSettings(f.root, ProjectSettings{QuickChecks: &QuickChecks{Screens: "on"}}); err == nil || !strings.Contains(err.Error(), "quickChecks.screensModel") {
		t.Fatalf("missing model: err = %v", err)
	}
	if _, _, err := f.fleet.validateProjectSettings(f.root, ProjectSettings{QuickChecks: &QuickChecks{Screens: "on", ScreensModel: "not-a-ref"}}); err == nil || !strings.Contains(err.Error(), "quickChecks.screensModel") {
		t.Fatalf("bad model: err = %v", err)
	}
}

func screensReviewPromptFixture(t *testing.T, screen string) (FactoryItem, FactoryEffect, string) {
	t.Helper()
	i := loopItem()
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1"}}
	e := factoryNext(&i, "review", "reviewer", 1, time.Now())
	prompt, err := buildFactoryPromptWithCheckout(i, *e, nil, nil, false, "", "", "", "", true, nil, screen)
	if err != nil {
		t.Fatal(err)
	}
	return i, *e, prompt
}

func TestReviewerIsToldWhereToLook(t *testing.T) {
	f := newScreensFixture(t, "on", "d/model",
		func(context.Context, []string, string) (factoryFirstLook, error) {
			return factoryFirstLook{Model: "d/quick", Scores: map[string]float64{"cutoff": 0.96}}, nil
		},
		func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
			return factoryLookAnswer{Fault: true, Problem: "Text or a control is cut off by an edge or runs out of its box."}, nil
		})
	if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
		screensShotsShot("work item", "ready", 390, "dark", "", "a1"),
	}); err != nil {
		t.Fatal(err)
	}
	look := f.w.screensLook(context.Background(), f.item, f.effect)
	if look == nil {
		t.Fatal("look = nil")
	}
	_, _, prompt := screensReviewPromptFixture(t, factoryScreensPrompt(look))
	want := "- work item, ready, 390, dark: Text or a control is cut off by an edge or runs out of its box. (cut off: 96%)"
	if !strings.Contains(prompt, want) {
		t.Fatalf("reviewer prompt misses %q:\n%s", want, prompt)
	}
}

func TestReviewerPromptUnchangedWithoutFaults(t *testing.T) {
	_, _, baseline := screensReviewPromptFixture(t, "")
	if got := factoryScreensPrompt(nil); got != "" {
		t.Fatalf("nil prompt = %q", got)
	}
	noFaults := factoryScreensPrompt(&FactoryScreensLook{Mode: "on", Round: 1, Changed: 2, Looked: 2})
	_, _, with := screensReviewPromptFixture(t, noFaults)
	if baseline != with {
		t.Fatalf("prompt bytes changed for a look without faults")
	}
}

func TestReviewerPromptUnchangedInRecordOnly(t *testing.T) {
	_, _, baseline := screensReviewPromptFixture(t, "")
	look := &FactoryScreensLook{
		Mode: "record", Round: 1, Changed: 1, Looked: 1,
		Faults: []FactoryScreensFault{{Shot: FactoryShot{Screen: "work item", Case: "ready", Width: 390, Theme: "dark"}, Problem: "Cut off."}},
	}
	_, _, with := screensReviewPromptFixture(t, factoryScreensPrompt(look))
	if baseline != with {
		t.Fatalf("record only changed the prompt bytes")
	}
}

func TestScreensLookNeverFailsAReview(t *testing.T) {
	t.Run("a seam that errors", func(t *testing.T) {
		f := newScreensFixture(t, "on", "d/model",
			func(context.Context, []string, string) (factoryFirstLook, error) {
				return factoryFirstLook{}, errors.New("no answer")
			},
			func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
				return factoryLookAnswer{}, errors.New("no answer")
			})
		if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
			screensShotsShot("a", "ready", 390, "dark", "", "a1"),
		}); err != nil {
			t.Fatal(err)
		}
		look := f.w.screensLook(context.Background(), f.item, f.effect)
		if look == nil || look.Looked != 0 || len(look.Faults) != 0 {
			t.Fatalf("look = %+v", look)
		}
		_, _, prompt := screensReviewPromptFixture(t, factoryScreensPrompt(look))
		if !strings.Contains(prompt, "Approved spec:") {
			t.Fatalf("review prompt did not build")
		}
	})
	t.Run("a seam that hangs past the time", func(t *testing.T) {
		block := make(chan struct{})
		defer close(block)
		f := newScreensFixture(t, "on", "d/model",
			func(context.Context, []string, string) (factoryFirstLook, error) {
				<-block
				return factoryFirstLook{}, nil
			},
			func(context.Context, factoryLookRequest) (factoryLookAnswer, error) {
				return factoryLookAnswer{}, nil
			})
		if err := factoryWriteShots(f.w.pictures, f.item.ID, 1, []FactoryShot{
			screensShotsShot("a", "ready", 390, "dark", "", "a1"),
		}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		start := time.Now()
		look := f.w.screensLook(ctx, f.item, f.effect)
		if time.Since(start) > 3*time.Second {
			t.Fatalf("screens look held the review up for %v", time.Since(start))
		}
		if look == nil || look.Changed != 1 || look.Looked != 0 {
			t.Fatalf("look = %+v", look)
		}
	})
}

func TestFactoryScreensPrompt(t *testing.T) {
	if got := factoryScreensPrompt(nil); got != "" {
		t.Fatalf("nil prompt = %q", got)
	}
	if got := factoryScreensPrompt(&FactoryScreensLook{Mode: "record", Faults: []FactoryScreensFault{{Problem: "x"}}}); got != "" {
		t.Fatalf("record prompt = %q", got)
	}
	if got := factoryScreensPrompt(&FactoryScreensLook{Mode: "on"}); got != "" {
		t.Fatalf("no-fault prompt = %q", got)
	}
	var faults []FactoryScreensFault
	for i := 0; i < 12; i++ {
		faults = append(faults, FactoryScreensFault{
			Shot:    FactoryShot{Screen: "work item", Case: "ready", Width: 390, Theme: "dark"},
			Problem: "Text or a control is cut off by an edge or runs out of its box.",
			Sure:    "cut off: 96%",
		})
	}
	got := factoryScreensPrompt(&FactoryScreensLook{Mode: "on", Changed: 12, Looked: 12, Faults: faults})
	if !strings.Contains(got, "- work item, ready, 390, dark: Text or a control is cut off by an edge or runs out of its box. (cut off: 96%)\n") {
		t.Fatalf("prompt misses the line:\n%s", got)
	}
	if strings.Count(got, "- work item") != 10 || !strings.Contains(got, "- and 2 more") {
		t.Fatalf("prompt names more than ten or misses the count:\n%s", got)
	}
}
