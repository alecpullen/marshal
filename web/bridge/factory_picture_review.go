package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	factoryPictureCheckKind   = "marshal"
	factoryPictureCheckName   = "Picture review"
	factoryPictureReviewMax   = 60
	factoryPictureReviewLooks = 4 // model calls at once, for the whole daemon
	factoryPictureReviewTime  = 15 * time.Minute
	factoryPictureSendBacks   = 2 // times an item goes back for pictures
)

// factoryPictureFault is one confirmed fault. Pictures holds the SHA-256 of
// each picture it is about.
type factoryPictureFault struct {
	Stories  []string `json:"stories"`
	Problem  string   `json:"problem"`
	Before   string   `json:"before,omitempty"` // address
	After    string   `json:"after"`            // address
	Pictures []string `json:"pictures"`
	Sure     string   `json:"sure,omitempty"` // factoryFirstLook.words()
}

// factoryPictureRun is the review of one build. State is "running", "passed",
// "failed" or "neutral".
type factoryPictureRun struct {
	Build       int                   `json:"build"`
	HeadSHA     string                `json:"headSha"`
	State       string                `json:"state"`
	StartedAt   time.Time             `json:"startedAt"`
	FinishedAt  *time.Time            `json:"finishedAt,omitempty"`
	Looked      int                   `json:"looked"`
	Changed     int                   `json:"changed"`
	Reason      string                `json:"reason,omitempty"`   // why it is neutral
	Faults      []factoryPictureFault `json:"faults,omitempty"`   // sent back by this run
	Leftover    []factoryPictureFault `json:"leftover,omitempty"` // for the person only (spec P8)
	Agreed      int                   `json:"agreed,omitempty"`   // pictures both models judged alike
	Compared    int                   `json:"compared,omitempty"` // pictures both models judged
	FirstLook   string                `json:"firstLook,omitempty"`
	QuickGaveUp bool                  `json:"quickGaveUp,omitempty"`
}

// factoryPictureRecord is one item's file, <store dir>/picture-reviews/<item id>.json.
type factoryPictureRecord struct {
	Runs []factoryPictureRun `json:"runs"`
	// Looks remembers each answer by the hash of the model, the prompt version
	// and both pictures, so a restart or a new build does not ask twice.
	Looks map[string]factoryPictureLook `json:"looks,omitempty"`
	// First remembers each decision model's answer by firstLookKey.
	First map[string]factoryFirstLook `json:"first,omitempty"`
}

type factoryPictureLook struct {
	Fault   bool   `json:"fault"`
	Problem string `json:"problem,omitempty"`
	Why     string `json:"why,omitempty"`
}

// factoryLookRequest and factoryLookAnswer are the bridge's own copies of
// picturelook.Request and picturelook.Answer, with the same JSON.
type factoryLookRequest struct {
	Model  string `json:"model"`
	After  string `json:"after"`
	Before string `json:"before,omitempty"`
	Report string `json:"report,omitempty"`
}

type factoryLookAnswer struct {
	Fault   bool   `json:"fault"`
	Problem string `json:"problem,omitempty"`
	Why     string `json:"why,omitempty"`
}

// errPictureLookUnsupported marks a marshal binary that predates `look`.
var errPictureLookUnsupported = errors.New("the daemon's marshal cannot look at a picture; restart the daemon")

// factoryPictureReviews runs reviews and answers with their check.
type factoryPictureReviews struct {
	dir   string
	fleet *Fleet
	now   func() time.Time

	// The seams, set to the real ones by newFactoryPictureReviews.
	settings func(root string) (*PictureReview, bool)
	token    func(ctx context.Context, ref string) (string, error)
	look     func(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error)
	newArgos func(project argosProject, token string) *argosClient
	sleep    func(ctx context.Context, d time.Duration)
	quick    func() *FactoryQuickDecisions
	first    func(ctx context.Context, models []string, after string) (factoryFirstLook, error)
	// timeout is how long one review may take; factoryPictureReviewTime
	// unless a test shortens it.
	timeout time.Duration

	mu      sync.Mutex
	running map[string]bool
	holds   map[string]time.Time
	sem     chan struct{}
	wg      sync.WaitGroup
}

// newFactoryPictureReviews builds the review runner over one factory store's
// record directory.
func newFactoryPictureReviews(fleet *Fleet, dir string, now func() time.Time) *factoryPictureReviews {
	if now == nil {
		now = time.Now
	}
	p := &factoryPictureReviews{
		dir:     dir,
		fleet:   fleet,
		now:     now,
		timeout: factoryPictureReviewTime,
		running: map[string]bool{},
		holds:   map[string]time.Time{},
		sem:     make(chan struct{}, factoryPictureReviewLooks),
	}
	p.settings = func(root string) (*PictureReview, bool) {
		if fleet == nil || fleet.ws == nil {
			return nil, false
		}
		ps := fleet.ws.ProjectSettingsFor(root)
		return ps.PictureReview, ps.PictureReview != nil
	}
	p.token = func(ctx context.Context, ref string) (string, error) {
		if fleet == nil || fleet.secrets == nil {
			return "", errors.New("no secrets backend")
		}
		path, err := ParseSecretRef(ref)
		if err != nil {
			return "", err
		}
		raw, err := fleet.secrets.Get(ctx, DefaultOwnerID, path)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(raw)), nil
	}
	p.look = p.defaultLook
	p.quick = func() *FactoryQuickDecisions {
		if fleet == nil || fleet.factory == nil || fleet.factory.store == nil {
			return nil
		}
		settings, _, err := fleet.factory.store.HostSettings()
		if err != nil {
			return nil
		}
		return settings.QuickDecisions
	}
	p.first = p.defaultFirst
	p.newArgos = func(project argosProject, token string) *argosClient {
		return &argosClient{project: project, token: token}
	}
	p.sleep = func(ctx context.Context, d time.Duration) {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
	return p
}

// defaultLook runs `<marshalBin> look` with the request on standard input, as
// readStoredTranscript runs `transcript`: the temporary directory as its
// folder, a 4 minute limit, and at most 64 KiB read.
func (p *factoryPictureReviews) defaultLook(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error) {
	if p.fleet == nil || strings.TrimSpace(p.fleet.marshalBin) == "" {
		return factoryLookAnswer{}, errors.New("the daemon has no marshal binary to look at a picture with")
	}
	rawReq, err := json.Marshal(r)
	if err != nil {
		return factoryLookAnswer{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.fleet.marshalBin, "look")
	dir := strings.TrimSpace(filepath.Dir(r.After))
	if r.After == "" || dir == "." || dir == "" {
		dir = os.TempDir()
	}
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.Stdin = bytes.NewReader(rawReq)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return factoryLookAnswer{}, err
	}
	if err := cmd.Start(); err != nil {
		return factoryLookAnswer{}, err
	}
	raw, readErr := readLimit(out, 64<<10)
	if readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return factoryLookAnswer{}, readErr
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "unknown argument") {
			return factoryLookAnswer{}, errPictureLookUnsupported
		}
		if msg == "" {
			msg = err.Error()
		}
		return factoryLookAnswer{}, errors.New(firstLine(msg))
	}
	var ans factoryLookAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return factoryLookAnswer{}, errors.New("the look answer could not be read")
	}
	return ans, nil
}

// factoryFirstRequest and factoryFirstAnswer are the bridge's own copies of
// picturelook.FirstRequest and picturelook.FirstAnswer, with the same JSON.
type factoryFirstRequest struct {
	Models []string `json:"models"`
	After  string   `json:"after"`
}

type factoryFirstAnswer struct {
	Model  string             `json:"model"`
	Scores map[string]float64 `json:"scores"`
}

// defaultFirst runs `<marshalBin> decide` with the request on standard input,
// as defaultLook runs `look`: the picture's folder as its folder, a 2 minute
// limit and at most 64 KiB read.
func (p *factoryPictureReviews) defaultFirst(ctx context.Context, models []string, after string) (factoryFirstLook, error) {
	if p.fleet == nil || strings.TrimSpace(p.fleet.marshalBin) == "" {
		return factoryFirstLook{}, errors.New("the daemon has no marshal binary to ask a decision model with")
	}
	rawReq, err := json.Marshal(factoryFirstRequest{Models: models, After: after})
	if err != nil {
		return factoryFirstLook{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.fleet.marshalBin, "decide")
	dir := strings.TrimSpace(filepath.Dir(after))
	if after == "" || dir == "." || dir == "" {
		dir = os.TempDir()
	}
	cmd.Dir = dir
	cmd.Env = os.Environ()
	cmd.Stdin = bytes.NewReader(rawReq)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return factoryFirstLook{}, err
	}
	if err := cmd.Start(); err != nil {
		return factoryFirstLook{}, err
	}
	raw, readErr := readLimit(out, 64<<10)
	if readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return factoryFirstLook{}, readErr
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return factoryFirstLook{}, errors.New(firstLine(msg))
	}
	var ans factoryFirstAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return factoryFirstLook{}, errors.New("the decide answer could not be read")
	}
	return factoryFirstLook{Model: ans.Model, Scores: ans.Scores}, nil
}

// readLimit reads at most limit bytes, refusing a larger answer rather than
// truncating it.
func readLimit(r ioReader, limit int) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 32<<10)
	for {
		n, err := r.Read(chunk)
		if n > 0 {
			if buf.Len()+n > limit {
				return nil, errors.New("the look answer is too large")
			}
			buf.Write(chunk[:n])
		}
		if err != nil {
			if err == io.EOF {
				return buf.Bytes(), nil
			}
			return buf.Bytes(), err
		}
	}
}

type ioReader interface {
	Read([]byte) (int, error)
}

// factoryPictureCheck reports whether key is the picture review's.
func factoryPictureCheck(key FactoryCheckKey) bool {
	return key.Kind == factoryPictureCheckKind && key.Name == factoryPictureCheckName
}

// factorySeenPicture is one downloaded screen.
type factorySeenPicture struct {
	Diff                argosDiff
	BeforeSHA, AfterSHA string
	Width, Height       int
}

// factorySameStories finds stories whose pictures differed before and are one
// picture now, among screens of the same size (spec P6).
func factorySameStories(seen []factorySeenPicture) []factoryPictureFault {
	byAfter := map[string][]factorySeenPicture{}
	for _, pic := range seen {
		byAfter[pic.AfterSHA] = append(byAfter[pic.AfterSHA], pic)
	}
	type size struct{ w, h int }
	var faults []factoryPictureFault
	afters := make([]string, 0, len(byAfter))
	for sha := range byAfter {
		afters = append(afters, sha)
	}
	sort.Strings(afters)
	for _, sha := range afters {
		group := byAfter[sha]
		buckets := map[size][]factorySeenPicture{}
		for _, pic := range group {
			k := size{pic.Width, pic.Height}
			buckets[k] = append(buckets[k], pic)
		}
		sizes := make([]size, 0, len(buckets))
		for k := range buckets {
			sizes = append(sizes, k)
		}
		sort.Slice(sizes, func(i, j int) bool {
			if sizes[i].w != sizes[j].w {
				return sizes[i].w < sizes[j].w
			}
			return sizes[i].h < sizes[j].h
		})
		for _, k := range sizes {
			bucket := buckets[k]
			var withBefore []factorySeenPicture
			befores := map[string]bool{}
			for _, pic := range bucket {
				if pic.BeforeSHA == "" || pic.Diff.Before == "" {
					continue
				}
				withBefore = append(withBefore, pic)
				befores[pic.BeforeSHA] = true
			}
			if len(withBefore) < 2 || len(befores) < 2 {
				continue
			}
			stories := make([]string, 0, len(withBefore))
			seenStory := map[string]bool{}
			for _, pic := range withBefore {
				if pic.Diff.Story == "" || seenStory[pic.Diff.Story] {
					continue
				}
				seenStory[pic.Diff.Story] = true
				stories = append(stories, pic.Diff.Story)
			}
			if len(stories) < 2 {
				continue
			}
			sort.Strings(stories)
			faults = append(faults, factoryPictureFault{
				Stories:  stories,
				Problem:  "now render the same picture. Each showed something different before.",
				After:    withBefore[0].Diff.After,
				Pictures: []string{sha},
			})
		}
	}
	return faults
}

// factoryPictureLookKey is the key one look answer is remembered under.
func factoryPictureLookKey(model, prompt, beforeSHA, afterSHA, report string) string {
	h := sha256.New()
	for _, part := range []string{model, prompt, beforeSHA, afterSHA, report} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// check answers the picture review's check for the item's head, starting the
// review in the background when it is due. It answers false when there is
// nothing to say: the setting is off, no check of ci names a build of the
// project, that check has passed, or the build is not finished or is for
// another head. It never waits for the review.
func (p *factoryPictureReviews) check(ctx context.Context, item FactoryItem, ci FactoryCI) (FactoryCheck, bool) {
	if p == nil {
		return FactoryCheck{}, false
	}
	settings, ok := p.settings(item.ProjectRoot)
	if !ok || settings == nil || !settings.Enabled {
		return FactoryCheck{}, false
	}
	project, err := parseArgosProject(settings.ProjectURL)
	if err != nil {
		return FactoryCheck{}, false
	}
	head := ci.HeadSHA
	if head == "" && len(item.Rounds) > 0 {
		head = item.Rounds[len(item.Rounds)-1].HeadSHA
	}
	if head == "" {
		return FactoryCheck{}, false
	}
	// Find the first check, by name, whose link is a build of this project.
	checks := append([]FactoryCheck(nil), ci.Checks...)
	sort.SliceStable(checks, func(i, j int) bool {
		if checks[i].Key.Name != checks[j].Key.Name {
			return checks[i].Key.Name < checks[j].Key.Name
		}
		return string(checks[i].Key.Kind) < string(checks[j].Key.Kind)
	})
	buildNumber, found := 0, false
	for _, c := range checks {
		if factoryPictureCheck(c.Key) {
			continue
		}
		if c.SHA != "" && c.SHA != head {
			continue
		}
		n, ok := project.buildNumber(c.URL)
		if !ok {
			continue
		}
		if c.Conclusion == "success" {
			// The person approved, or nothing changed (spec P10).
			return FactoryCheck{}, false
		}
		buildNumber, found = n, true
		break
	}
	if !found {
		return FactoryCheck{}, false
	}
	// A run for this head and build that is not running answers its check
	// without a request to Argos.
	if run, ok := p.finishedRun(item.ID, head, buildNumber); ok {
		return p.checkFromRun(project, run), true
	}
	// Hold a build that is not ready for 60 seconds before asking Argos again.
	// The hold check, the running check and claiming the slot all happen under
	// one lock, so two concurrent passes cannot both start a review.
	p.mu.Lock()
	if until, ok := p.holds[holdKey(item.ID, buildNumber)]; ok && p.now().Before(until) {
		p.mu.Unlock()
		return FactoryCheck{}, false
	}
	if p.running[item.ID] {
		p.mu.Unlock()
		if run, ok := p.runningRun(item.ID, head, buildNumber); ok {
			return p.checkFromRun(project, run), true
		}
		return FactoryCheck{}, false
	}
	started := p.now().UTC()
	run := factoryPictureRun{Build: buildNumber, HeadSHA: head, State: "running", StartedAt: started}
	p.running[item.ID] = true
	p.mu.Unlock()
	if err := p.putRun(item.ID, run, false); err != nil {
		p.mu.Lock()
		delete(p.running, item.ID)
		p.mu.Unlock()
		return FactoryCheck{}, false
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer func() {
			p.mu.Lock()
			delete(p.running, item.ID)
			p.mu.Unlock()
		}()
		// Enforce the time limit against work in flight too: the deadline
		// cancels the semaphore wait, the model call and the Argos requests,
		// not just the checks between steps.
		remaining := run.StartedAt.Add(p.reviewTimeout()).Sub(p.now())
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(remaining))
		defer cancel()
		p.review(ctx, item, *settings, project, run)
	}()
	return p.checkFromRun(project, run), true
}

func holdKey(itemID string, build int) string {
	return itemID + "#" + strconv.Itoa(build)
}

// checkFromRun builds the check evidence for one run.
func (p *factoryPictureReviews) checkFromRun(project argosProject, run factoryPictureRun) FactoryCheck {
	key := FactoryCheckKey{Kind: factoryPictureCheckKind, Name: factoryPictureCheckName}
	url := project.Site + "/" + project.Path + "/builds/" + strconv.Itoa(run.Build)
	observed := run.StartedAt
	if run.FinishedAt != nil {
		observed = *run.FinishedAt
	}
	check := FactoryCheck{
		Key:        key,
		ID:         "picture-review-" + strconv.Itoa(run.Build),
		SHA:        run.HeadSHA,
		URL:        url,
		ObservedAt: observed,
	}
	if run.State == "running" {
		check.Status = "in_progress"
		check.LogTail = "looking at the changed screens"
		return check
	}
	check.Status = "completed"
	completedAt := observed
	check.CompletedAt = &completedAt
	switch run.State {
	case "failed":
		check.Conclusion = "failure"
	case "neutral":
		check.Conclusion = "neutral"
	default:
		check.Conclusion = "success"
	}
	check.LogTail = factoryPictureRunLog(run)
	return check
}

// factoryPictureRunLog renders a finished run's log for the check, at most
// 3 KiB.
func factoryPictureRunLog(run factoryPictureRun) string {
	if run.State == "neutral" {
		return clampLogTail(run.Reason)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Picture review looked at %d of %d changed screens and found %d clear faults.", run.Looked, run.Changed, len(run.Faults))
	if run.FirstLook == factoryFirstLookRecord && run.Compared > 0 {
		fmt.Fprintf(&b, "\nQuick decisions agreed on %d of %d pictures. Nothing was decided by them.", run.Agreed, run.Compared)
	}
	if run.QuickGaveUp {
		b.WriteString("\nQuick decisions did not answer, so the other model looked instead.")
	}
	if len(run.Faults) > 0 {
		b.WriteString("\n")
		b.WriteString(renderFactoryPictureFaults(run.Faults))
		b.WriteString("\nOpen the pictures, find the cause and fix it in the app, or in the story's own sample data when only the story is wrong. Do not delete, skip or loosen a story. If a report is wrong, change nothing for it and say so in your report.")
	}
	if len(run.Leftover) > 0 {
		b.WriteString("\nLeft for the person:\n")
		b.WriteString(renderFactoryPictureFaults(run.Leftover))
	}
	return clampLogTail(b.String())
}

func renderFactoryPictureFaults(faults []factoryPictureFault) string {
	var b strings.Builder
	for i, f := range faults {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "%d. ", i+1)
		problem := oneLine(f.Problem)
		if f.Sure != "" {
			problem = strings.TrimSuffix(problem, ".") + " (" + oneLine(f.Sure) + ")."
		}
		if len(f.Stories) > 1 {
			fmt.Fprintf(&b, "Stories %s %s", factoryPictureStoryList(f.Stories), problem)
		} else {
			story := ""
			if len(f.Stories) == 1 {
				story = oneLine(f.Stories[0])
			}
			fmt.Fprintf(&b, "Story %s: %s", story, problem)
		}
		fmt.Fprintf(&b, "\n   after: %s", f.After)
		if f.Before != "" {
			fmt.Fprintf(&b, "  before: %s", f.Before)
		}
	}
	return b.String()
}

// factoryPictureStoryList names at most two stories and counts the rest.
func factoryPictureStoryList(stories []string) string {
	names := make([]string, 0, 2)
	for _, s := range stories {
		names = append(names, oneLine(s))
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	default:
		return names[0] + ", " + names[1] + " and " + strconv.Itoa(len(names)-2) + " more"
	}
}

// oneLine removes control characters from a sentence.
func oneLine(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(strings.Join(strings.Fields(b.String()), " "))
}

func clampLogTail(s string) string {
	const limit = 3 << 10
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}

// recordPath is one item's record file.
func (p *factoryPictureReviews) recordPath(itemID string) string {
	return filepath.Join(p.dir, itemID+".json")
}

func (p *factoryPictureReviews) readRecord(itemID string) factoryPictureRecord {
	empty := func() factoryPictureRecord {
		return factoryPictureRecord{Looks: map[string]factoryPictureLook{}, First: map[string]factoryFirstLook{}}
	}
	raw, err := os.ReadFile(p.recordPath(itemID))
	if err != nil {
		return empty()
	}
	var rec factoryPictureRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return empty()
	}
	if rec.Looks == nil {
		rec.Looks = map[string]factoryPictureLook{}
	}
	if rec.First == nil {
		rec.First = map[string]factoryFirstLook{}
	}
	return rec
}

// saveRecord writes the record by writing a temporary file and renaming it.
func (p *factoryPictureReviews) saveRecord(itemID string, rec factoryPictureRecord) error {
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(cause error) error {
		_ = tmp.Close()
		_ = os.Remove(name)
		return cause
	}
	if _, err := tmp.Write(raw); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Rename(name, p.recordPath(itemID))
}

// updateRecord reads, changes and saves one item's record under the lock.
func (p *factoryPictureReviews) updateRecord(itemID string, change func(*factoryPictureRecord) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec := p.readRecord(itemID)
	if !change(&rec) {
		return nil
	}
	return p.saveRecord(itemID, rec)
}

// putRun stores a run for this head and build, replacing the existing one for
// that build and head when there is one. remove deletes it instead.
func (p *factoryPictureReviews) putRun(itemID string, run factoryPictureRun, remove bool) error {
	return p.updateRecord(itemID, func(rec *factoryPictureRecord) bool {
		index := -1
		for i, r := range rec.Runs {
			if r.Build == run.Build && r.HeadSHA == run.HeadSHA {
				index = i
				break
			}
		}
		if remove {
			if index < 0 {
				return false
			}
			rec.Runs = append(rec.Runs[:index], rec.Runs[index+1:]...)
			return true
		}
		if index >= 0 {
			rec.Runs[index] = run
		} else {
			rec.Runs = append(rec.Runs, run)
		}
		return true
	})
}

func (p *factoryPictureReviews) finishedRun(itemID, head string, build int) (factoryPictureRun, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec := p.readRecord(itemID)
	for _, r := range rec.Runs {
		if r.Build == build && r.HeadSHA == head && r.State != "running" {
			return r, true
		}
	}
	return factoryPictureRun{}, false
}

func (p *factoryPictureReviews) runningRun(itemID, head string, build int) (factoryPictureRun, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec := p.readRecord(itemID)
	for _, r := range rec.Runs {
		if r.Build == build && r.HeadSHA == head {
			return r, true
		}
	}
	return factoryPictureRun{}, false
}

// reviewTimeout is how long one review may take.
func (p *factoryPictureReviews) reviewTimeout() time.Duration {
	if p.timeout > 0 {
		return p.timeout
	}
	return factoryPictureReviewTime
}

// review reads one build, looks at its changed screens and records the result.
func (p *factoryPictureReviews) review(ctx context.Context, item FactoryItem, settings PictureReview, project argosProject, run factoryPictureRun) {
	deadline := run.StartedAt.Add(p.reviewTimeout())
	expired := func() bool {
		return p.now().After(deadline) || ctx.Err() != nil
	}
	finish := func(state, reason string, looked, changed int, faults, leftover []factoryPictureFault) {
		finished := p.now().UTC()
		run.State = state
		run.Reason = reason
		run.Looked = looked
		run.Changed = changed
		run.Faults = faults
		run.Leftover = leftover
		run.FinishedAt = &finished
		_ = p.putRun(item.ID, run, false)
	}
	neutral := func(reason string) {
		finish("neutral", reason, run.Looked, run.Changed, nil, nil)
	}
	notReady := func() {
		// Ends without saving a run and holds the build for 60 seconds.
		_ = p.putRun(item.ID, run, true)
		p.mu.Lock()
		p.holds[holdKey(item.ID, run.Build)] = p.now().Add(60 * time.Second)
		p.mu.Unlock()
	}

	token, err := p.token(ctx, settings.TokenRef)
	if err != nil || strings.TrimSpace(token) == "" {
		neutral("the project's Argos token is missing")
		return
	}
	client := p.newArgos(project, token)
	build, err := client.build(ctx, run.Build)
	if err != nil {
		if errors.Is(err, errArgosRefused) {
			neutral(errArgosRefused.Error())
		} else {
			neutral("Argos could not be read")
		}
		return
	}
	if !build.finished() || build.HeadSHA != run.HeadSHA {
		notReady()
		return
	}
	if build.BaseSHA == "" {
		neutral("this build has no reference build to compare with")
		return
	}
	if build.broken() {
		neutral("Argos did not finish this build")
		return
	}
	diffs, err := client.diffs(ctx, run.Build)
	if err != nil {
		if errors.Is(err, errArgosRefused) {
			neutral(errArgosRefused.Error())
		} else {
			neutral("Argos could not be read")
		}
		return
	}
	changed := len(diffs)
	sort.SliceStable(diffs, func(i, j int) bool {
		ai, aj := diffs[i].Status == "added", diffs[j].Status == "added"
		if ai != aj {
			return !ai
		}
		if diffs[i].Score != diffs[j].Score {
			return diffs[i].Score > diffs[j].Score
		}
		return diffs[i].Name < diffs[j].Name
	})
	if len(diffs) > factoryPictureReviewMax {
		diffs = diffs[:factoryPictureReviewMax]
	}
	tmp, err := os.MkdirTemp("", "marshal-picture-review-*")
	if err != nil {
		neutral("the changed screens could not be downloaded")
		return
	}
	defer os.RemoveAll(tmp)

	type screen struct {
		diff          argosDiff
		afterPath     string
		beforePath    string
		afterSHA      string
		beforeSHA     string
		width, height int
		afterLook     *factoryLookAnswer
		skipped       bool
		sure          string
		quick         bool
	}
	var screens []*screen
	for _, d := range diffs {
		if expired() {
			neutral("the picture review did not finish within 15 minutes")
			return
		}
		s := &screen{diff: d}
		if d.Before != "" {
			path, sha, err := client.picture(ctx, d.Before, tmp)
			if err != nil {
				s.skipped = true
				screens = append(screens, s)
				continue
			}
			s.beforePath, s.beforeSHA = path, sha
		}
		path, sha, err := client.picture(ctx, d.After, tmp)
		if err != nil {
			s.skipped = true
			screens = append(screens, s)
			continue
		}
		s.afterPath, s.afterSHA = path, sha
		s.width, s.height = factoryPictureDimensions(path)
		screens = append(screens, s)
	}

	// Look once at each different picture.
	var order []string
	bySHA := map[string][]*screen{}
	for _, s := range screens {
		if s.skipped || s.afterSHA == "" {
			continue
		}
		if _, seen := bySHA[s.afterSHA]; !seen {
			order = append(order, s.afterSHA)
		}
		bySHA[s.afterSHA] = append(bySHA[s.afterSHA], s)
	}
	looked := 0
	skipped := 0
	for _, s := range screens {
		if s.skipped {
			skipped++
		}
	}
	// Quick decisions: read the mode and the models once, at the start.
	mode := ""
	var quickModels []string
	if settings.FirstLook == factoryFirstLookRecord || settings.FirstLook == factoryFirstLookDecide {
		var qd *FactoryQuickDecisions
		if p.quick != nil {
			qd = p.quick()
		}
		if qd != nil && strings.TrimSpace(qd.Model) != "" {
			mode = settings.FirstLook
			quickModels = append(quickModels, strings.TrimSpace(qd.Model))
			if fb := strings.TrimSpace(qd.Fallback); fb != "" {
				quickModels = append(quickModels, fb)
			}
		}
	}
	run.FirstLook = mode
	agreed, compared, gaveUp, consecutiveErrors := 0, 0, false, 0
	unsupported := false
	for _, sha := range order {
		if expired() {
			neutral("the picture review did not finish within 15 minutes")
			return
		}
		group := bySHA[sha]
		first := group[0]
		assign := func(a factoryLookAnswer, sure string, quick bool) {
			for _, s := range group {
				aa := a
				s.afterLook = &aa
				s.sure = sure
				s.quick = quick
				looked++
			}
		}
		skipGroup := func() {
			for _, s := range group {
				s.skipped = true
				skipped++
			}
		}

		// Ask the decision model first when it takes part.
		var decision factoryFirstLook
		decisionReady := false
		if mode != "" {
			fkey := firstLookKey(quickModels, sha)
			if cached, ok := p.cachedFirst(item.ID, fkey); ok {
				decision, decisionReady = cached, true
			} else if !gaveUp {
				if expired() {
					neutral("the picture review did not finish within 15 minutes")
					return
				}
				ans, err := p.askFirst(ctx, quickModels, first.afterPath)
				if err != nil {
					consecutiveErrors++
					if consecutiveErrors >= 3 {
						gaveUp = true
					}
				} else {
					consecutiveErrors = 0
					if err := p.storeFirst(item.ID, fkey, ans); err != nil {
						neutral("the picture review could not save its record")
						return
					}
					if expired() {
						neutral("the picture review did not finish within 15 minutes")
						return
					}
					decision, decisionReady = ans, true
				}
			}
		}
		if mode == factoryFirstLookDecide && decisionReady {
			if !decision.flagged() {
				assign(factoryLookAnswer{Fault: false}, "", true)
				continue
			}
			assign(factoryLookAnswer{Fault: true, Problem: decision.report()}, decision.words(), true)
			continue
		}
		key := factoryPictureLookKey(settings.Model, "first", "", sha, "")
		ans, cached := p.cachedLook(item.ID, key)
		if !cached {
			req := factoryLookRequest{Model: settings.Model, After: first.afterPath}
			var err error
			ans, err = p.lookWithRetry(ctx, req)
			if err != nil {
				if errors.Is(err, errPictureLookUnsupported) {
					unsupported = true
					skipGroup()
					break
				}
				skipGroup()
				continue
			}
			if err := p.storeLook(item.ID, key, ans); err != nil {
				neutral("the picture review could not save its record")
				return
			}
			if expired() {
				neutral("the picture review did not finish within 15 minutes")
				return
			}
		}
		if unsupported {
			break
		}
		if mode == factoryFirstLookRecord && decisionReady {
			compared++
			if decision.flagged() == ans.Fault {
				agreed++
			}
		}
		assign(ans, "", false)
	}
	if gaveUp {
		run.QuickGaveUp = true
	}
	run.Agreed = agreed
	run.Compared = compared
	if unsupported {
		neutral(errPictureLookUnsupported.Error())
		return
	}
	if expired() {
		// The budget ended a look in flight: say so rather than blaming the
		// model for the pictures it never got to.
		neutral("the picture review did not finish within 15 minutes")
		return
	}
	if skipped*2 > len(screens) && len(screens) > 0 {
		neutral("the model did not answer for more than half of the changed screens")
		return
	}

	var faults []factoryPictureFault
	seenPictures := make([]factorySeenPicture, 0, len(screens))
	for _, s := range screens {
		if s.skipped || s.afterLook == nil {
			continue
		}
		seenPictures = append(seenPictures, factorySeenPicture{
			Diff: s.diff, BeforeSHA: s.beforeSHA, AfterSHA: s.afterSHA,
			Width: s.width, Height: s.height,
		})
		if !s.afterLook.Fault {
			continue
		}
		report := s.afterLook.Problem
		beforeSHA := s.beforeSHA
		secondKey := factoryPictureLookKey(settings.Model, "second", beforeSHA, s.afterSHA, report)
		second, cached := p.cachedLook(item.ID, secondKey)
		if !cached {
			if expired() {
				neutral("the picture review did not finish within 15 minutes")
				return
			}
			req := factoryLookRequest{Model: settings.Model, After: s.afterPath, Before: s.beforePath, Report: report}
			var err error
			second, err = p.lookWithRetry(ctx, req)
			if err != nil {
				if errors.Is(err, errPictureLookUnsupported) {
					neutral(errPictureLookUnsupported.Error())
					return
				}
				s.skipped = true
				skipped++
				if skipped*2 > len(screens) {
					neutral("the model did not answer for more than half of the changed screens")
					return
				}
				continue
			}
			if err := p.storeLook(item.ID, secondKey, second); err != nil {
				neutral("the picture review could not save its record")
				return
			}
		}
		if !second.Fault {
			continue
		}
		pictures := []string{s.afterSHA}
		if beforeSHA != "" {
			pictures = append(pictures, beforeSHA)
		}
		stories := []string{s.diff.Story}
		if s.diff.Story == "" {
			stories = []string{s.diff.Name}
		}
		problem := report
		if s.quick && strings.TrimSpace(second.Why) != "" {
			problem = second.Why
		}
		faults = append(faults, factoryPictureFault{
			Stories:  stories,
			Problem:  problem,
			Before:   s.diff.Before,
			After:    s.diff.After,
			Pictures: pictures,
			Sure:     s.sure,
		})
	}
	faults = append(faults, factorySameStories(seenPictures)...)

	// Split the confirmed faults: what has already gone back is left for the
	// person (spec P8).
	p.mu.Lock()
	rec := p.readRecord(item.ID)
	p.mu.Unlock()
	sentPictures := map[string]bool{}
	priorSendBacks := 0
	for _, r := range rec.Runs {
		if r.Build == run.Build && r.HeadSHA == run.HeadSHA {
			continue
		}
		if len(r.Faults) == 0 {
			continue
		}
		priorSendBacks++
		for _, f := range r.Faults {
			for _, pic := range f.Pictures {
				sentPictures[pic] = true
			}
		}
	}
	var sendBack, leftover []factoryPictureFault
	for _, f := range faults {
		left := priorSendBacks >= factoryPictureSendBacks
		if !left && len(f.Pictures) > 0 {
			left = true
			for _, pic := range f.Pictures {
				if !sentPictures[pic] {
					left = false
					break
				}
			}
		}
		if left {
			leftover = append(leftover, f)
		} else {
			sendBack = append(sendBack, f)
		}
	}
	state := "passed"
	if len(sendBack) > 0 {
		state = "failed"
	}
	finish(state, "", looked, changed, sendBack, leftover)
}

// cachedLook reads one remembered answer.
func (p *factoryPictureReviews) cachedLook(itemID, key string) (factoryLookAnswer, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec := p.readRecord(itemID)
	look, ok := rec.Looks[key]
	if !ok {
		return factoryLookAnswer{}, false
	}
	return factoryLookAnswer{Fault: look.Fault, Problem: look.Problem, Why: look.Why}, true
}

// storeLook remembers one answer, saving the record.
func (p *factoryPictureReviews) storeLook(itemID, key string, ans factoryLookAnswer) error {
	return p.updateRecord(itemID, func(rec *factoryPictureRecord) bool {
		if rec.Looks == nil {
			rec.Looks = map[string]factoryPictureLook{}
		}
		rec.Looks[key] = factoryPictureLook{Fault: ans.Fault, Problem: ans.Problem, Why: ans.Why}
		return true
	})
}

// cachedFirst reads one remembered decision answer.
func (p *factoryPictureReviews) cachedFirst(itemID, key string) (factoryFirstLook, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec := p.readRecord(itemID)
	first, ok := rec.First[key]
	return first, ok
}

// storeFirst remembers one decision answer, saving the record.
func (p *factoryPictureReviews) storeFirst(itemID, key string, ans factoryFirstLook) error {
	return p.updateRecord(itemID, func(rec *factoryPictureRecord) bool {
		if rec.First == nil {
			rec.First = map[string]factoryFirstLook{}
		}
		rec.First[key] = ans
		return true
	})
}

// askFirst asks the decision model through the shared semaphore.
func (p *factoryPictureReviews) askFirst(ctx context.Context, models []string, after string) (factoryFirstLook, error) {
	if p.first == nil {
		return factoryFirstLook{}, errors.New("the daemon cannot ask a decision model")
	}
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return factoryFirstLook{}, ctx.Err()
	}
	ans, err := p.first(ctx, models, after)
	<-p.sem
	if err != nil {
		return factoryFirstLook{}, err
	}
	return ans, nil
}

// lookWithRetry makes one model call, through the shared semaphore, trying
// twice more a second apart when it fails.
func (p *factoryPictureReviews) lookWithRetry(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error) {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			p.sleep(ctx, time.Second)
		}
		if ctx.Err() != nil {
			return factoryLookAnswer{}, ctx.Err()
		}
		select {
		case p.sem <- struct{}{}:
		case <-ctx.Done():
			return factoryLookAnswer{}, ctx.Err()
		}
		ans, err := p.look(ctx, r)
		<-p.sem
		if err == nil {
			return ans, nil
		}
		last = err
		if errors.Is(err, errPictureLookUnsupported) {
			return factoryLookAnswer{}, err
		}
	}
	if last == nil {
		last = errors.New("the model did not answer")
	}
	return factoryLookAnswer{}, last
}

// factoryPictureDimensions answers one stored picture's width and height.
func factoryPictureDimensions(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err == nil {
		return cfg.Width, cfg.Height
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	return factoryWebPDimensions(data)
}

// factoryWebPDimensions reads a WebP picture's width and height from its
// header (the standard library has no WebP decoder and web/ is stdlib only).
func factoryWebPDimensions(data []byte) (int, int) {
	if len(data) < 30 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0
	}
	// Walk the chunks looking for a frame header.
	off := 12
	for off+8 <= len(data) {
		fourcc := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		body := data[off+8:]
		if size < 0 || off+8+size > len(data) {
			return 0, 0
		}
		body = body[:size]
		switch fourcc {
		case "VP8X":
			if len(body) >= 10 {
				w := 1 + (int(body[4]) | int(body[5])<<8 | int(body[6])<<16)
				h := 1 + (int(body[7]) | int(body[8])<<8 | int(body[9])<<16)
				return w, h
			}
		case "VP8 ":
			if len(body) >= 10 && body[3] == 0x9d && body[4] == 0x01 && body[5] == 0x2a {
				w := int(binary.LittleEndian.Uint16(body[6:8]) & 0x3fff)
				h := int(binary.LittleEndian.Uint16(body[8:10]) & 0x3fff)
				return w, h
			}
		case "VP8L":
			if len(body) >= 5 && body[0] == 0x2f {
				bits := binary.LittleEndian.Uint32(body[1:5])
				w := 1 + int(bits&0x3fff)
				h := 1 + int((bits>>14)&0x3fff)
				return w, h
			}
		}
		off += 8 + size
		if size%2 == 1 {
			off++
		}
	}
	return 0, 0
}

// factoryPictureReviewSweep removes the records of items the store no longer
// lists.
func factoryPictureReviewSweep(dir string, itemIDs []string) {
	if dir == "" {
		return
	}
	keep := make(map[string]bool, len(itemIDs))
	for _, id := range itemIDs {
		keep[id+".json"] = true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".tmp-") || keep[name] {
			continue
		}
		_ = os.Remove(filepath.Join(dir, name))
	}
}
