package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type pictureReviewClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *pictureReviewClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *pictureReviewClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type pictureReviewArgos struct {
	mu       sync.Mutex
	build    argosBuild
	diffs    []argosDiff
	pictures map[string][]byte
	refused  bool
	requests int
}

type pictureReviewFixture struct {
	t      *testing.T
	p      *factoryPictureReviews
	clock  *pictureReviewClock
	server *httptest.Server
	argos  *pictureReviewArgos

	settings PictureReview
	token    string

	lookMu    sync.Mutex
	lookCalls int
	looked    []string
	first     map[string]factoryLookAnswer
	second    map[string]factoryLookAnswer
	lookErr   error
	lookHook  func(afterSHA string)
}

func newPictureReviewFixture(t *testing.T) *pictureReviewFixture {
	t.Helper()
	clock := &pictureReviewClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	f := &pictureReviewFixture{
		t:     t,
		clock: clock,
		argos: &pictureReviewArgos{
			build:    argosBuild{Number: 5, HeadSHA: "h1", BaseSHA: "base-1", Status: "finished"},
			pictures: map[string][]byte{},
		},
		settings: PictureReview{
			Enabled:    true,
			ProjectURL: "https://app.argos-ci.com/team/site",
			TokenRef:   "vault:argos/team-site",
			Model:      "test/vision",
		},
		token:  "secret-token",
		first:  map[string]factoryLookAnswer{},
		second: map[string]factoryLookAnswer{},
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serveArgos))
	t.Cleanup(f.server.Close)

	p := newFactoryPictureReviews(nil, filepath.Join(t.TempDir(), "picture-reviews"), clock.now)
	p.settings = func(root string) (*PictureReview, bool) {
		pr := f.settings
		return &pr, true
	}
	p.token = func(ctx context.Context, ref string) (string, error) {
		if f.token == "" {
			return "", ErrSecretNotFound
		}
		return f.token, nil
	}
	if _, err := parseArgosProject(f.settings.ProjectURL); err != nil {
		t.Fatal(err)
	}
	p.newArgos = func(project argosProject, token string) *argosClient {
		return &argosClient{
			project: argosProject{Site: project.Site, API: f.server.URL + "/v2", Path: project.Path},
			token:   token,
			http:    f.server.Client(),
		}
	}
	p.sleep = func(ctx context.Context, d time.Duration) {}
	p.look = f.look
	f.p = p
	return f
}

func (f *pictureReviewFixture) serveArgos(w http.ResponseWriter, r *http.Request) {
	f.argos.mu.Lock()
	defer f.argos.mu.Unlock()
	f.argos.requests++
	if strings.HasPrefix(r.URL.Path, "/p/") {
		data, ok := f.argos.pictures[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
		return
	}
	if f.argos.refused {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/diffs") {
		raw := make([]map[string]any, 0, len(f.argos.diffs))
		for _, d := range f.argos.diffs {
			head := map[string]any{"url": d.After}
			if d.Story != "" {
				head["metadata"] = map[string]any{"story": map[string]any{"id": d.Story}}
			}
			item := map[string]any{"name": d.Name, "status": d.Status, "score": d.Score, "head": head}
			if d.Before != "" {
				item["base"] = map[string]any{"url": d.Before}
			} else {
				item["base"] = nil
			}
			raw = append(raw, item)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": raw})
		return
	}
	if strings.Contains(r.URL.Path, "/builds/") {
		var base any
		if f.argos.build.BaseSHA != "" {
			base = map[string]any{"sha": f.argos.build.BaseSHA}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"head":   map[string]any{"sha": f.argos.build.HeadSHA},
			"base":   base,
			"status": f.argos.build.Status,
		})
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (f *pictureReviewFixture) look(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error) {
	data, err := os.ReadFile(r.After)
	if err != nil {
		return factoryLookAnswer{}, err
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	f.lookMu.Lock()
	f.lookCalls++
	err = f.lookErr
	hook := f.lookHook
	f.lookMu.Unlock()
	if hook != nil {
		hook(sha)
	}
	if err != nil {
		return factoryLookAnswer{}, err
	}
	f.lookMu.Lock()
	defer f.lookMu.Unlock()
	if r.Report == "" {
		f.looked = append(f.looked, sha)
		return f.first[sha], nil
	}
	return f.second[sha], nil
}

func picturePNG(t *testing.T, w, h, seed int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x + seed*7) % 256),
				G: uint8((y + seed*13) % 256),
				B: uint8(seed),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (f *pictureReviewFixture) addPicture(data []byte) (sha, address string) {
	sum := sha256.Sum256(data)
	sha = hex.EncodeToString(sum[:])
	path := "/p/" + sha + ".png"
	f.argos.mu.Lock()
	f.argos.pictures[path] = data
	f.argos.mu.Unlock()
	return sha, f.server.URL + path
}

func (f *pictureReviewFixture) addScreen(name, story, status string, score float64, beforePNG, afterPNG []byte) (beforeSHA, afterSHA string, diff argosDiff) {
	if beforePNG != nil {
		beforeSHA, diff.Before = f.addPicture(beforePNG)
	}
	afterSHA, diff.After = f.addPicture(afterPNG)
	diff.Name = name
	diff.Story = story
	diff.Status = status
	diff.Score = score
	f.argos.mu.Lock()
	f.argos.diffs = append(f.argos.diffs, diff)
	f.argos.mu.Unlock()
	return beforeSHA, afterSHA, diff
}

func (f *pictureReviewFixture) item(head string) FactoryItem {
	return FactoryItem{
		ID:          "item-1",
		ProjectRoot: "/proj",
		Rounds:      []FactoryRound{{HeadSHA: head}},
	}
}

func (f *pictureReviewFixture) ci(head string, build int, conclusion string) FactoryCI {
	check := FactoryCheck{
		Key:    FactoryCheckKey{Kind: "status", Name: "argos"},
		ID:     "1",
		SHA:    head,
		URL:    "https://app.argos-ci.com/team/site/builds/" + pictureItoa(build),
		Status: "pending",
	}
	if conclusion != "" {
		check.Status = "completed"
		check.Conclusion = conclusion
	}
	return FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{check}, ObservedAt: f.clock.now()}
}

func pictureItoa(n int) string { return fmt.Sprintf("%d", n) }

// review starts the review and answers with its final check.
func (f *pictureReviewFixture) review(item FactoryItem, ci FactoryCI) (FactoryCheck, bool) {
	ctx := context.Background()
	if _, ok := f.p.check(ctx, item, ci); !ok {
		return FactoryCheck{}, false
	}
	f.p.wg.Wait()
	return f.p.check(ctx, item, ci)
}

func TestPictureReviewOff(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.settings.Enabled = false
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{}
	if _, ok := f.review(f.item("h1"), f.ci("h1", 5, "")); ok {
		t.Fatal("off setting produced a check")
	}
	if f.lookCalls != 0 {
		t.Fatalf("off setting looked at %d pictures", f.lookCalls)
	}
}

func TestPictureReviewRunsThenPasses(t *testing.T) {
	f := newPictureReviewFixture(t)
	_, _, diff := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	chk, ok := f.p.check(context.Background(), f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if chk.Status != "in_progress" || chk.LogTail != "looking at the changed screens" {
		t.Fatalf("running check = %+v", chk)
	}
	f.p.wg.Wait()
	final, ok := f.p.check(context.Background(), f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("finished check was false")
	}
	if final.Status != "completed" || final.Conclusion != "success" {
		t.Fatalf("finished check = %+v", final)
	}
	if !strings.Contains(final.LogTail, "looked at 1 of 1 changed screens and found 0 clear faults.") {
		t.Fatalf("log = %q", final.LogTail)
	}
	if final.URL != diff.After && final.URL != "https://app.argos-ci.com/team/site/builds/5" {
		t.Fatalf("url = %q", final.URL)
	}
	if final.ID != "picture-review-5" {
		t.Fatalf("id = %q", final.ID)
	}
}

func TestPictureReviewSecondLookDropsAFalseReport(t *testing.T) {
	f := newPictureReviewFixture(t)
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{Fault: true, Problem: "the Save button is cut off"}
	f.second[afterSHA] = factoryLookAnswer{Fault: false}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "success" {
		t.Fatalf("check = %+v, want success", final)
	}
	if f.lookCalls != 2 {
		t.Fatalf("look calls = %d, want 2", f.lookCalls)
	}
	if strings.Contains(final.LogTail, "the Save button is cut off") {
		t.Fatalf("false report reached the log: %q", final.LogTail)
	}
}

func TestPictureReviewFailsWithTheStoryAndFault(t *testing.T) {
	f := newPictureReviewFixture(t)
	_, afterSHA, diff := f.addScreen("pages-invite--email mode-[hd].png", "pages-invite--email", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{Fault: true, Problem: "the text of the \"Save this contact\" button is cut off at the right edge."}
	f.second[afterSHA] = factoryLookAnswer{Fault: true}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "failure" {
		t.Fatalf("check = %+v, want failure", final)
	}
	for _, want := range []string{
		"Story pages-invite--email: the text of the \"Save this contact\" button is cut off at the right edge.",
		"after: " + diff.After,
		"before: " + diff.Before,
		"Open the pictures, find the cause",
	} {
		if !strings.Contains(final.LogTail, want) {
			t.Errorf("log misses %q:\n%s", want, final.LogTail)
		}
	}
}

func TestPictureReviewSkipsAnApprovedBuild(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	if _, ok := f.review(f.item("h1"), f.ci("h1", 5, "success")); ok {
		t.Fatal("approved build produced a check")
	}
	if f.lookCalls != 0 || f.argos.requests != 0 {
		t.Fatalf("approved build was read: look=%d argos=%d", f.lookCalls, f.argos.requests)
	}
}

func TestPictureReviewSkipsABuildWithNoReference(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.argos.build.BaseSHA = ""
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "neutral" || !strings.Contains(final.LogTail, "this build has no reference build to compare with") {
		t.Fatalf("check = %+v", final)
	}
}

func TestPictureReviewSkipsABrokenBuild(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.argos.build.Status = "error"
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "neutral" || !strings.Contains(final.LogTail, "Argos did not finish this build") {
		t.Fatalf("check = %+v", final)
	}
}

func TestPictureReviewWaitsForTheBuild(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.argos.build.Status = "progress"
	f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	if _, ok := f.review(f.item("h1"), f.ci("h1", 5, "")); ok {
		t.Fatal("unfinished build produced a finished check")
	}
	// Asking again before the hold expires does not ask Argos.
	requests := f.argos.requests
	if _, ok := f.p.check(context.Background(), f.item("h1"), f.ci("h1", 5, "")); ok {
		t.Fatal("held build produced a check")
	}
	if f.argos.requests != requests {
		t.Fatalf("held build asked Argos again: %d -> %d", requests, f.argos.requests)
	}
	f.argos.build.Status = "finished"
	f.clock.advance(61 * time.Second)
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok || final.Conclusion != "success" {
		t.Fatalf("ready build check = %+v, %v", final, ok)
	}
}

func TestPictureReviewOtherHead(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.argos.build.HeadSHA = "other"
	f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	if _, ok := f.review(f.item("h1"), f.ci("h1", 5, "")); ok {
		t.Fatal("build for another head produced a check")
	}
	f.argos.build.HeadSHA = "h1"
	f.clock.advance(61 * time.Second)
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok || final.Conclusion != "success" {
		t.Fatalf("other head check = %+v, %v", final, ok)
	}
}

func TestSamePictureIsSentBackOnce(t *testing.T) {
	f := newPictureReviewFixture(t)
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{Fault: true, Problem: "the header overlaps the title"}
	f.second[afterSHA] = factoryLookAnswer{Fault: true}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok || final.Conclusion != "failure" {
		t.Fatalf("first run = %+v, %v", final, ok)
	}
	// A new build of a new head with the same picture: the fault is left for
	// the person instead of going back a second time.
	f.argos.build.HeadSHA = "h2"
	final, ok = f.review(f.item("h2"), f.ci("h2", 6, ""))
	if !ok {
		t.Fatal("second run had no check")
	}
	if final.Conclusion != "success" {
		t.Fatalf("second run check = %+v, want success", final)
	}
	if !strings.Contains(final.LogTail, "Left for the person:") || !strings.Contains(final.LogTail, "Story home: the header overlaps the title") {
		t.Fatalf("leftover log = %q", final.LogTail)
	}
}

func TestThirdSendBackIsLeftForThePerson(t *testing.T) {
	f := newPictureReviewFixture(t)
	runOne := func(head string, build int, seed int) FactoryCheck {
		f.argos.diffs = nil
		f.argos.build.HeadSHA = head
		_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, seed*10), picturePNG(t, 4, 4, seed*10+1))
		f.first[afterSHA] = factoryLookAnswer{Fault: true, Problem: "text spills out"}
		f.second[afterSHA] = factoryLookAnswer{Fault: true}
		final, ok := f.review(f.item(head), f.ci(head, build, ""))
		if !ok {
			t.Fatalf("run %s had no check", head)
		}
		return final
	}
	if got := runOne("h1", 5, 1); got.Conclusion != "failure" {
		t.Fatalf("run 1 = %+v", got)
	}
	if got := runOne("h2", 6, 2); got.Conclusion != "failure" {
		t.Fatalf("run 2 = %+v", got)
	}
	got := runOne("h3", 7, 3)
	if got.Conclusion != "success" {
		t.Fatalf("run 3 = %+v, want success", got)
	}
	if !strings.Contains(got.LogTail, "Left for the person:") {
		t.Fatalf("run 3 log = %q", got.LogTail)
	}
}

func TestPictureReviewSixtyMostChanged(t *testing.T) {
	f := newPictureReviewFixture(t)
	scores := map[string]float64{}
	for i := 0; i < 65; i++ {
		_, sha, _ := f.addScreen(fmt.Sprintf("story-%02d.png", i), fmt.Sprintf("story-%02d", i), "changed", float64(i+1), picturePNG(t, 3, 3, i), picturePNG(t, 3, 3, i+1))
		scores[sha] = float64(i + 1)
	}
	for i := 0; i < 5; i++ {
		_, sha, _ := f.addScreen(fmt.Sprintf("added-%02d.png", i), fmt.Sprintf("added-%02d", i), "added", 0, nil, picturePNG(t, 3, 3, 100+i))
		scores[sha] = 0
	}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if !strings.Contains(final.LogTail, "looked at 60 of 70 changed screens") {
		t.Fatalf("log = %q", final.LogTail)
	}
	if f.lookCalls != 60 {
		t.Fatalf("look calls = %d, want 60", f.lookCalls)
	}
	for _, sha := range f.looked {
		if scores[sha] < 6 {
			t.Errorf("looked at a picture with score %v; the lowest of the top sixty is 6", scores[sha])
		}
	}
}

func TestPictureReviewNeutralWhenTokenRefused(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.token = "s3cret-token"
	f.argos.refused = true
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "neutral" || !strings.Contains(final.LogTail, "Argos refused the token") {
		t.Fatalf("check = %+v", final)
	}
	if strings.Contains(final.LogTail, f.token) {
		t.Fatalf("log carries the token: %q", final.LogTail)
	}
}

func TestPictureReviewNeutralAfterItsTime(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.lookHook = func(string) { f.clock.advance(16 * time.Minute) }
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "neutral" || !strings.Contains(final.LogTail, "15 minutes") {
		t.Fatalf("check = %+v", final)
	}
}

func TestPictureReviewCancelsLookAtItsTime(t *testing.T) {
	f := newPictureReviewFixture(t)
	f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.p.timeout = 50 * time.Millisecond
	// A model call that only returns when its context ends, like a slow one.
	f.p.look = func(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error) {
		<-ctx.Done()
		return factoryLookAnswer{}, ctx.Err()
	}
	start := time.Now()
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "neutral" || !strings.Contains(final.LogTail, "15 minutes") {
		t.Fatalf("check = %+v", final)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("the review waited %s for a look its budget cancelled", elapsed)
	}
}

func TestPictureReviewResumesAfterARestart(t *testing.T) {
	f := newPictureReviewFixture(t)
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	key := factoryPictureLookKey(f.settings.Model, "first", "", afterSHA, "")
	rec := factoryPictureRecord{
		Runs:  []factoryPictureRun{{Build: 5, HeadSHA: "h1", State: "running", StartedAt: f.clock.now()}},
		Looks: map[string]factoryPictureLook{key: {Fault: false}},
	}
	if err := os.MkdirAll(f.p.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(rec)
	if err := os.WriteFile(f.p.recordPath("item-1"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	final, ok := f.review(f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	if final.Conclusion != "success" {
		t.Fatalf("check = %+v", final)
	}
	if f.lookCalls != 0 {
		t.Fatalf("restart looked at %d pictures again", f.lookCalls)
	}
}

func TestSameStories(t *testing.T) {
	diff := func(story, after string) argosDiff {
		return argosDiff{Story: story, Before: "https://before/" + story, After: after}
	}
	// Same after picture, different before pictures and the same size: one fault.
	got := factorySameStories([]factorySeenPicture{
		{Diff: diff("home--morning", "https://after/1"), BeforeSHA: "b1", AfterSHA: "a1", Width: 10, Height: 10},
		{Diff: diff("home--evening", "https://after/1"), BeforeSHA: "b2", AfterSHA: "a1", Width: 10, Height: 10},
	})
	if len(got) != 1 || len(got[0].Stories) != 2 {
		t.Fatalf("same stories = %+v, want one fault naming both", got)
	}
	// The same before picture is not a fault.
	if got := factorySameStories([]factorySeenPicture{
		{Diff: diff("a", "https://after/1"), BeforeSHA: "b1", AfterSHA: "a1", Width: 10, Height: 10},
		{Diff: diff("b", "https://after/1"), BeforeSHA: "b1", AfterSHA: "a1", Width: 10, Height: 10},
	}); len(got) != 0 {
		t.Fatalf("same before was a fault: %+v", got)
	}
	// Different sizes are not a fault.
	if got := factorySameStories([]factorySeenPicture{
		{Diff: diff("a", "https://after/1"), BeforeSHA: "b1", AfterSHA: "a1", Width: 10, Height: 10},
		{Diff: diff("b", "https://after/1"), BeforeSHA: "b2", AfterSHA: "a1", Width: 20, Height: 10},
	}); len(got) != 0 {
		t.Fatalf("different sizes were a fault: %+v", got)
	}
	// An added screen has no before picture to differ from.
	if got := factorySameStories([]factorySeenPicture{
		{Diff: diff("a", "https://after/1"), AfterSHA: "a1", Width: 10, Height: 10},
		{Diff: diff("b", "https://after/1"), BeforeSHA: "b2", AfterSHA: "a1", Width: 10, Height: 10},
	}); len(got) != 0 {
		t.Fatalf("added screen was a fault: %+v", got)
	}
}

func TestPictureReviewCheckIsStable(t *testing.T) {
	f := newPictureReviewFixture(t)
	_, afterSHA, _ := f.addScreen("home.png", "home", "changed", 1, picturePNG(t, 4, 4, 1), picturePNG(t, 4, 4, 2))
	f.first[afterSHA] = factoryLookAnswer{Fault: true, Problem: "overlap"}
	f.second[afterSHA] = factoryLookAnswer{Fault: true}
	if _, ok := f.review(f.item("h1"), f.ci("h1", 5, "")); !ok {
		t.Fatal("check was false")
	}
	a, ok := f.p.check(context.Background(), f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	f.clock.advance(time.Minute)
	b, ok := f.p.check(context.Background(), f.item("h1"), f.ci("h1", 5, ""))
	if !ok {
		t.Fatal("check was false")
	}
	ra, _ := json.Marshal(a)
	rb, _ := json.Marshal(b)
	if string(ra) != string(rb) {
		t.Fatalf("check bytes changed between passes:\n%s\n%s", ra, rb)
	}
}
