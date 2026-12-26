package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func cleanDecision() factoryFirstLook {
	return factoryFirstLook{Model: "d/clef-2", Scores: map[string]float64{
		"fault": 0.05, "cutoff": 0.04, "overlap": 0.03, "contrast": 0.02,
	}}
}

// firstSeams wires the decision seams on f and counts calls. fn answers one
// picture by its SHA-256.
func (f *pictureReviewFixture) firstSeams(qd *FactoryQuickDecisions, calls *atomic.Int32, fn func(sha string) (factoryFirstLook, error)) {
	f.p.quick = func() *FactoryQuickDecisions { return qd }
	f.p.first = func(ctx context.Context, models []string, after string) (factoryFirstLook, error) {
		calls.Add(1)
		data, err := os.ReadFile(after)
		if err != nil {
			return factoryFirstLook{}, err
		}
		sum := sha256.Sum256(data)
		return fn(hex.EncodeToString(sum[:]))
	}
}

func TestFirstLookOffChangesNothing(t *testing.T) {
	f := newPictureReviewFixture(t)
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return cleanDecision(), nil
	})
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if calls.Load() != 0 {
		t.Fatalf("decision model was asked %d times", calls.Load())
	}
	if f.lookCalls != 1 {
		t.Fatalf("look calls = %d, want 1", f.lookCalls)
	}
	if strings.Contains(final.LogTail, "Quick decisions") {
		t.Fatalf("off log mentions quick decisions: %q", final.LogTail)
	}
	raw, err := os.ReadFile(filepath.Join(f.p.dir, "item-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"first"`, `"firstLook"`, `"compared"`, `"agreed"`, `"sure"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("off record carries %s: %s", key, raw)
		}
	}
}

func TestFirstLookRecordChangesNoResult(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookRecord
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return cleanDecision(), nil
	})
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{Fault: true, Problem: "the Save button is cut off"}
	f.second[afterSHA] = factoryLookAnswer{Fault: true}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "failure" {
		t.Fatalf("check = %+v, want failure", final)
	}
	if !strings.Contains(final.LogTail, "the Save button is cut off") {
		t.Fatalf("result changed: %q", final.LogTail)
	}
	if !strings.Contains(final.LogTail, "Quick decisions agreed on 0 of 1 pictures. Nothing was decided by them.") {
		t.Fatalf("log = %q", final.LogTail)
	}
	if strings.Contains(final.LogTail, "(broken") || strings.Contains(final.LogTail, "(cut off") {
		t.Fatalf("record only added sure words: %q", final.LogTail)
	}
	if f.lookCalls != 2 {
		t.Fatalf("look calls = %d, want 2", f.lookCalls)
	}
}

func TestFirstLookRecordCountsAgreement(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookRecord
	var calls atomic.Int32
	var agreeSHA, disagreeSHA string
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(sha string) (factoryFirstLook, error) {
		if sha == agreeSHA {
			flagged := factoryFirstLook{Model: "d/clef-2", Scores: map[string]float64{"fault": 0.9}}
			return flagged, nil
		}
		return cleanDecision(), nil
	})
	_, agreeSHA, _ = f.addScreen("one.png", "one", "changed", 2, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	_, disagreeSHA, _ = f.addScreen("two.png", "two", "changed", 1, picturePNG(t, 4, 4, 3), picturePNG(t, 4, 4, 4))
	f.first[agreeSHA] = factoryLookAnswer{Fault: true, Problem: "broken"}
	f.second[agreeSHA] = factoryLookAnswer{Fault: false}
	f.first[disagreeSHA] = factoryLookAnswer{Fault: true, Problem: "broken"}
	f.second[disagreeSHA] = factoryLookAnswer{Fault: false}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if !strings.Contains(final.LogTail, "Quick decisions agreed on 1 of 2 pictures. Nothing was decided by them.") {
		t.Fatalf("log = %q", final.LogTail)
	}
	rec := f.p.readRecord("item-1")
	if len(rec.Runs) != 1 || rec.Runs[0].Compared != 2 || rec.Runs[0].Agreed != 1 {
		t.Fatalf("run = %+v", rec.Runs)
	}
}

func TestFirstLookOnSkipsCleanPictures(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return cleanDecision(), nil
	})
	for i := 0; i < 60; i++ {
		f.addScreen("screen.png", "story", "changed", float64(60-i), nil, picturePNG(t, 2, 2, i+1))
	}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "success" {
		t.Fatalf("check = %+v, want success", final)
	}
	if f.lookCalls != 0 {
		t.Fatalf("chat model looked %d times, want none", f.lookCalls)
	}
	if calls.Load() != 60 {
		t.Fatalf("decision calls = %d, want 60", calls.Load())
	}
	if !strings.Contains(final.LogTail, "looked at 60 of 60 changed screens") {
		t.Fatalf("log = %q", final.LogTail)
	}
}

func TestFirstLookOnConfirmsWhatItFlags(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return factoryFirstLook{Model: "d/clef-2", Scores: map[string]float64{
			"fault": 0.3, "cutoff": 0.96, "overlap": 0.1, "contrast": 0.1,
		}}, nil
	})
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.second[afterSHA] = factoryLookAnswer{Fault: true, Why: "the text is cut off at the right edge"}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "failure" {
		t.Fatalf("check = %+v, want failure", final)
	}
	if f.lookCalls != 1 {
		t.Fatalf("look calls = %d, want 1 (second look only)", f.lookCalls)
	}
	if !strings.Contains(final.LogTail, "the text is cut off at the right edge (cut off: 96%).") {
		t.Fatalf("log = %q", final.LogTail)
	}
	if strings.Contains(final.LogTail, "Something on this screen looks clearly broken.") {
		t.Fatalf("fault sentence was included beside another: %q", final.LogTail)
	}
}

func TestFirstLookWhySurvivesCache(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return factoryFirstLook{Model: "d/clef-2", Scores: map[string]float64{"cutoff": 0.96}}, nil
	})
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.second[afterSHA] = factoryLookAnswer{Fault: true, Why: "the text is cut off at the right edge"}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("first check was false")
	}
	const want = "the text is cut off at the right edge (cut off: 96%)."
	if !strings.Contains(final.LogTail, want) {
		t.Fatalf("log = %q", final.LogTail)
	}

	// Restart: the second look is read from the record, and its why must
	// survive so the check reads the same.
	restarted := newFactoryPictureReviews(nil, f.p.dir, f.clock.now)
	restarted.settings = f.p.settings
	restarted.token = f.p.token
	restarted.newArgos = f.p.newArgos
	restarted.sleep = f.p.sleep
	restarted.look = f.p.look
	restarted.quick = f.p.quick
	restarted.first = f.p.first
	restartedP := f.p
	f.p = restarted
	f.argos.mu.Lock()
	f.argos.build = argosBuild{Number: 6, HeadSHA: "h2", BaseSHA: "base-2", Status: "finished"}
	f.argos.mu.Unlock()
	second, ok := f.review(f.item("h2"), f.ci("h2", 6, ""))
	f.p = restartedP
	if !ok {
		t.Fatal("second check was false")
	}
	if f.lookCalls != 1 {
		t.Fatalf("look calls after restart = %d, want 1", f.lookCalls)
	}
	if !strings.Contains(second.LogTail, want) {
		t.Fatalf("cached second look lost its why: %q", second.LogTail)
	}
}

func TestFirstLookOnDropsWhatTheSecondLookRejects(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return factoryFirstLook{Model: "d/clef-2", Scores: map[string]float64{"fault": 0.9}}, nil
	})
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.second[afterSHA] = factoryLookAnswer{Fault: false}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "success" {
		t.Fatalf("check = %+v, want success", final)
	}
	if f.lookCalls != 1 {
		t.Fatalf("look calls = %d, want 1", f.lookCalls)
	}
}

func TestFirstLookFallsBackPerPicture(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	var goodSHA string
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(sha string) (factoryFirstLook, error) {
		if sha == goodSHA {
			return cleanDecision(), nil
		}
		return factoryFirstLook{}, errors.New("decision model is down")
	})
	_, _, _ = f.addScreen("one.png", "one", "changed", 2, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	_, goodSHA, _ = f.addScreen("two.png", "two", "changed", 1, picturePNG(t, 4, 4, 3), picturePNG(t, 4, 4, 4))
	f.first[goodSHA] = factoryLookAnswer{}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "success" {
		t.Fatalf("check = %+v, want success", final)
	}
	// The chat model took the first look only at the picture whose decision
	// failed; the clean one was skipped.
	if f.lookCalls != 1 {
		t.Fatalf("chat look calls = %d, want 1", f.lookCalls)
	}
	if calls.Load() != 2 {
		t.Fatalf("decision calls = %d, want 2", calls.Load())
	}
	if strings.Contains(final.LogTail, "did not answer") {
		t.Fatalf("gave up too early: %q", final.LogTail)
	}
}

func TestFirstLookGivesUpAfterThreeErrors(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return factoryFirstLook{}, errors.New("decision model is down")
	})
	for i := 0; i < 4; i++ {
		_, sha, _ := f.addScreen("screen.png", "story", "changed", float64(4-i), nil, picturePNG(t, 2, 2, i+1))
		f.first[sha] = factoryLookAnswer{}
	}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "success" {
		t.Fatalf("check = %+v, want success", final)
	}
	if calls.Load() != 3 {
		t.Fatalf("decision calls = %d, want 3", calls.Load())
	}
	if f.lookCalls != 4 {
		t.Fatalf("chat look calls = %d, want 4", f.lookCalls)
	}
	if !strings.Contains(final.LogTail, "Quick decisions did not answer, so the other model looked instead.") {
		t.Fatalf("log = %q", final.LogTail)
	}
}

func TestFirstLookWithNoModelIsOff(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(nil, &calls, func(string) (factoryFirstLook, error) {
		return cleanDecision(), nil
	})
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if calls.Load() != 0 {
		t.Fatalf("decision model was asked %d times", calls.Load())
	}
	if f.lookCalls != 1 {
		t.Fatalf("look calls = %d, want 1", f.lookCalls)
	}
	if strings.Contains(final.LogTail, "Quick decisions") {
		t.Fatalf("log mentions quick decisions: %q", final.LogTail)
	}
}

func TestFirstLookIsNotAskedTwice(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.FirstLook = factoryFirstLookDecide
	var calls atomic.Int32
	f.firstSeams(&FactoryQuickDecisions{Model: "d/clef-2"}, &calls, func(string) (factoryFirstLook, error) {
		return cleanDecision(), nil
	})
	_, _, _ = f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	if _, ok := f.review(f.item("h1"), f.ci("h1", 5, "")); !ok {
		t.Fatal("first check was false")
	}
	if calls.Load() != 1 {
		t.Fatalf("decision calls = %d, want 1", calls.Load())
	}

	// Restart: a fresh runner over the same record directory.
	restarted := newFactoryPictureReviews(nil, f.p.dir, f.clock.now)
	restarted.settings = f.p.settings
	restarted.token = f.p.token
	restarted.newArgos = f.p.newArgos
	restarted.sleep = f.p.sleep
	restarted.look = f.p.look
	restarted.quick = f.p.quick
	restarted.first = func(ctx context.Context, models []string, after string) (factoryFirstLook, error) {
		calls.Add(1)
		return cleanDecision(), nil
	}
	restartedP := f.p
	f.p = restarted
	f.argos.mu.Lock()
	f.argos.build = argosBuild{Number: 6, HeadSHA: "h2", BaseSHA: "base-2", Status: "finished"}
	f.argos.mu.Unlock()
	if _, ok := f.review(f.item("h2"), f.ci("h2", 6, "")); !ok {
		t.Fatal("second check was false")
	}
	f.p = restartedP
	if calls.Load() != 1 {
		t.Fatalf("decision calls after restart = %d, want 1", calls.Load())
	}
}

func TestFirstLookWords(t *testing.T) {
	at := factoryFirstLook{Scores: map[string]float64{"fault": 0.35}}
	if !at.flagged() {
		t.Fatal("0.35 is not flagged")
	}
	below := factoryFirstLook{Scores: map[string]float64{"fault": 0.349}}
	if below.flagged() {
		t.Fatal("0.349 is flagged")
	}
	if at.words() != "broken: 35%" {
		t.Fatalf("words = %q", at.words())
	}
	many := factoryFirstLook{Scores: map[string]float64{"fault": 0.5, "cutoff": 0.96, "overlap": 0.41, "contrast": 0.1}}
	if got, want := many.words(), "cut off: 96%, broken: 50%, overlapping: 41%"; got != want {
		t.Fatalf("words = %q, want %q", got, want)
	}
	if got, want := many.report(), "Text or a control is cut off by an edge or runs out of its box. Two elements overlap, so one covers the other's text."; got != want {
		t.Fatalf("report = %q, want %q", got, want)
	}
	alone := factoryFirstLook{Scores: map[string]float64{"fault": 0.9}}
	if got, want := alone.report(), "Something on this screen looks clearly broken."; got != want {
		t.Fatalf("fault report = %q, want %q", got, want)
	}
}
