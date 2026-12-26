package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// How quick decisions take part in a review's nits (spec O3, O4).
const (
	factoryNitRaised     = 0.8
	factoryNitsPerReview = 24
	factoryNitsTimeout   = 20 * time.Second
	// factoryNitsConcurrent is how many nit questions are in flight at once.
	factoryNitsConcurrent = 4
)

// factorySecondLookRecord is <store dir>/second-looks/<item id>.json.
type factorySecondLookRecord struct {
	Round    int                    `json:"round"`
	EffectID string                 `json:"effectId"`
	Model    string                 `json:"model"`
	Nits     []FactoryNitSecondLook `json:"nits"`
	Screens  *FactoryScreensLook    `json:"screens,omitempty"`
}

// factoryNitRequest and factoryNitAnswer are the bridge's own copies of
// quickdecide.NitRequest and quickdecide.NitAnswer, with the same JSON.
type factoryNitRequest struct {
	Models []string `json:"models"`
	Title  string   `json:"title"`
	Body   string   `json:"body"`
}

type factoryNitAnswer struct {
	Model   string  `json:"model"`
	Serious float64 `json:"serious"`
}

// factorySecondLookPath is the record's path: beside the shots, one file per
// item.
func factorySecondLookPath(storeDir, itemID string) string {
	return filepath.Join(storeDir, "second-looks", itemID+".json")
}

// factoryWriteSecondLook writes the record once by a temporary file and a
// rename, replacing any earlier record.
func factoryWriteSecondLook(storeDir, itemID string, rec factorySecondLookRecord) error {
	if storeDir == "" || itemID == "" {
		return errors.New("factory: second-look store unavailable")
	}
	path := factorySecondLookPath(storeDir, itemID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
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
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// factoryReadSecondLook answers the record an item has, or false when there is
// none.
func factoryReadSecondLook(storeDir, itemID string) (factorySecondLookRecord, bool, error) {
	if storeDir == "" || itemID == "" {
		return factorySecondLookRecord{}, false, nil
	}
	raw, err := os.ReadFile(factorySecondLookPath(storeDir, itemID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return factorySecondLookRecord{}, false, nil
		}
		return factorySecondLookRecord{}, false, err
	}
	var rec factorySecondLookRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return factorySecondLookRecord{}, false, err
	}
	return rec, true, nil
}

// factorySecondLookSweep removes the records of items the store no longer
// lists, as factoryPictureReviewSweep does for the picture review records.
func factorySecondLookSweep(storeDir string, itemIDs []string) {
	if storeDir == "" {
		return
	}
	factoryPictureReviewSweep(filepath.Join(storeDir, "second-looks"), itemIDs)
}

// secondLookNits asks about the nits of a review and keeps the answers. It
// returns when all are answered or the time is out, keeps what it has, and only
// logs an error.
func (h *factoryLocalHost) secondLookNits(ctx context.Context, item FactoryItem, effect FactoryEffect, report *FactoryReport) {
	if h == nil || h.fleet == nil || h.fleet.factory == nil || h.fleet.factory.store == nil {
		return
	}
	if report == nil || report.Outcome != "complete" {
		return
	}
	mode := h.secondLookMode(item.ProjectRoot)
	if mode != "record" && mode != "on" {
		return
	}
	// A review's effect carries no round; the round it belongs to is the one
	// the bridge resolves for it, as everywhere else.
	round, ok := factoryRoundForEffect(item, effect)
	if !ok {
		slog.Default().Warn("webbridge: no round for a review's second look", "item", item.ID, "effect", effect.ID)
		return
	}
	roundNumber := round.Number
	store := h.fleet.factory.store
	settings, _, err := store.HostSettings()
	if err != nil || settings.QuickDecisions == nil {
		return
	}
	models := quickDecisionModels(settings.QuickDecisions)
	if len(models) == 0 {
		return
	}
	type nitJob struct {
		index int
		title string
		body  string
	}
	var jobs []nitJob
	for index, finding := range report.Findings {
		if finding.Severity != "nit" {
			continue
		}
		jobs = append(jobs, nitJob{index: index, title: finding.Title, body: finding.Body})
		if len(jobs) >= factoryNitsPerReview {
			break
		}
	}
	if len(jobs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, factoryNitsTimeout)
	defer cancel()
	var mu sync.Mutex
	answers := map[int]factoryNitAnswer{}
	work := make(chan nitJob)
	var wg sync.WaitGroup
	for i := 0; i < factoryNitsConcurrent && i < len(jobs); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range work {
				ans, err := h.askSecondLookNit(ctx, factoryNitRequest{Models: models, Title: job.title, Body: job.body})
				if err != nil {
					if ctx.Err() == nil {
						slog.Default().Warn("webbridge: asking about a review nit",
							"item", item.ID, "round", roundNumber, "index", job.index, "err", err)
					}
					continue
				}
				mu.Lock()
				answers[job.index] = ans
				mu.Unlock()
			}
		}()
	}
	for _, job := range jobs {
		select {
		case work <- job:
		case <-ctx.Done():
			goto done
		}
	}
done:
	close(work)
	wg.Wait()
	if len(answers) == 0 {
		return
	}
	titles := make(map[int]string, len(jobs))
	for _, job := range jobs {
		titles[job.index] = job.title
	}
	indexes := make([]int, 0, len(answers))
	for index := range answers {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	rec := factorySecondLookRecord{Round: roundNumber, EffectID: effect.ID}
	if existing, found, err := factoryReadSecondLook(store.dir, item.ID); err != nil {
		// An unreadable record is not reset: writing would lose its screens
		// look, so the nits this review answered are left for the next one.
		slog.Default().Warn("webbridge: reading a second-look record before keeping nits",
			"item", item.ID, "round", roundNumber, "err", err)
		return
	} else if found {
		rec.Screens = existing.Screens
	}
	nits := make([]FactoryNitSecondLook, 0, len(indexes))
	for _, index := range indexes {
		ans := answers[index]
		if rec.Model == "" {
			rec.Model = ans.Model
		}
		nits = append(nits, FactoryNitSecondLook{
			Index:   index,
			Title:   titles[index],
			Serious: ans.Serious,
			Raised:  ans.Serious >= factoryNitRaised,
		})
	}
	rec.Nits = nits
	if err := factoryWriteSecondLook(store.dir, item.ID, rec); err != nil {
		slog.Default().Warn("webbridge: keeping a review's second look", "item", item.ID, "round", roundNumber, "err", err)
	}
}

// quickDecisionModels answers the models to try in order: the model, then the
// fallback when one is set.
func quickDecisionModels(qd *FactoryQuickDecisions) []string {
	if qd == nil {
		return nil
	}
	var models []string
	if model := strings.TrimSpace(qd.Model); model != "" {
		models = append(models, model)
	}
	if fb := strings.TrimSpace(qd.Fallback); fb != "" {
		models = append(models, fb)
	}
	return models
}

// secondLookMode reads the project's second-look mode now.
func (h *factoryLocalHost) secondLookMode(root string) string {
	if h == nil || h.fleet == nil || h.fleet.ws == nil {
		return ""
	}
	ps := h.fleet.ws.ProjectSettingsFor(root)
	if ps.QuickChecks == nil {
		return ""
	}
	return strings.TrimSpace(ps.QuickChecks.Nits)
}

// askSecondLookNit asks the decision seam, or runs `<marshalBin> decide nit`
// when no test seam replaced it.
func (h *factoryLocalHost) askSecondLookNit(ctx context.Context, r factoryNitRequest) (factoryNitAnswer, error) {
	if h.secondLook != nil {
		return h.secondLook(ctx, r)
	}
	return h.defaultSecondLookNit(ctx, r)
}

// defaultSecondLookNit runs `<marshalBin> decide nit` with the request on
// standard input, as defaultFirst runs `decide`: the temporary directory as its
// folder, the caller's limit and at most 64 KiB read.
func (h *factoryLocalHost) defaultSecondLookNit(ctx context.Context, r factoryNitRequest) (factoryNitAnswer, error) {
	if h == nil || h.fleet == nil || strings.TrimSpace(h.fleet.marshalBin) == "" {
		return factoryNitAnswer{}, errors.New("the daemon has no marshal binary to ask a decision model with")
	}
	rawReq, err := json.Marshal(r)
	if err != nil {
		return factoryNitAnswer{}, err
	}
	cmd := exec.CommandContext(ctx, h.fleet.marshalBin, "decide", "nit")
	cmd.Dir = os.TempDir()
	cmd.Env = os.Environ()
	cmd.Stdin = bytes.NewReader(rawReq)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return factoryNitAnswer{}, err
	}
	if err := cmd.Start(); err != nil {
		return factoryNitAnswer{}, err
	}
	raw, readErr := readLimit(out, 64<<10)
	if readErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return factoryNitAnswer{}, readErr
	}
	if err := cmd.Wait(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return factoryNitAnswer{}, errors.New(firstLine(msg))
	}
	var ans factoryNitAnswer
	if err := json.Unmarshal(raw, &ans); err != nil {
		return factoryNitAnswer{}, errors.New("the decide answer could not be read")
	}
	return ans, nil
}

// factoryRaisedNits answers the raised nits of round's review, by index, when
// the project's mode is "on" and the record is about that review. Else nil.
func factoryRaisedNits(mode string, record factorySecondLookRecord, round FactoryRound) map[int]float64 {
	if mode != "on" || round.Review == nil || record.Round != round.Number || len(record.Nits) == 0 {
		return nil
	}
	var raised map[int]float64
	for _, nit := range record.Nits {
		if !nit.Raised || nit.Serious < factoryNitRaised {
			continue
		}
		if nit.Index < 0 || nit.Index >= len(round.Review.Findings) {
			continue
		}
		if round.Review.Findings[nit.Index].Severity != "nit" {
			continue
		}
		if raised == nil {
			raised = map[int]float64{}
		}
		raised[nit.Index] = nit.Serious
	}
	return raised
}

// factoryRepairRaisedNits answers the raised nits an implement repair's prompt
// carries: the record's raised nits for the round whose findings the repair
// answers, when the project's mode is "on". Else nil.
func factoryRepairRaisedNits(item FactoryItem, effect FactoryEffect, storeDir, mode string) map[int]float64 {
	if effect.Kind != "implement" || mode != "on" || storeDir == "" {
		return nil
	}
	causes := factoryRoundCausesOf(item, effect.Round, factoryEffectAt(item, effect.ID))
	if causes.FindingsRound <= 0 || causes.Findings == nil {
		return nil
	}
	var round FactoryRound
	found := false
	for _, r := range item.Rounds {
		if r.Number == causes.FindingsRound {
			round, found = r, true
			break
		}
	}
	if !found {
		return nil
	}
	rec, ok, err := factoryReadSecondLook(storeDir, item.ID)
	if err != nil || !ok || rec.Round != round.Number || !factoryRoundCarriesReview(round, rec.EffectID) {
		return nil
	}
	return factoryRaisedNits(mode, rec, round)
}

// factoryLatestReviewedRound answers the item's latest round that has a review.
func factoryLatestReviewedRound(item FactoryItem) (FactoryRound, bool) {
	for i := len(item.Rounds) - 1; i >= 0; i-- {
		if item.Rounds[i].Review != nil {
			return item.Rounds[i], true
		}
	}
	return FactoryRound{}, false
}

// factoryRoundCarriesReview reports whether round's current review is effectID.
// A round can be reviewed twice when the head moves while the reviewer reads
// it; only the review the round carries is the one the record can speak for.
func factoryRoundCarriesReview(round FactoryRound, effectID string) bool {
	return effectID != "" && round.Review != nil && round.Review.OperationID == effectID
}

// factorySecondLookAnswer answers the route's wire value for one item, its
// project's mode and the store dir.
func factorySecondLookAnswer(storeDir string, item FactoryItem, mode string) FactorySecondLook {
	answer := FactorySecondLook{Mode: mode, Nits: []FactoryNitSecondLook{}}
	if len(item.Rounds) == 0 {
		return answer
	}
	rec, found, err := factoryReadSecondLook(storeDir, item.ID)
	if err != nil || !found {
		return answer
	}
	if round, ok := factoryLatestReviewedRound(item); ok && rec.Round == round.Number && factoryRoundCarriesReview(round, rec.EffectID) {
		answer.Round = rec.Round
		if rec.Nits != nil {
			answer.Nits = rec.Nits
		}
	}
	if rec.Screens != nil && rec.Screens.Round == item.Rounds[len(item.Rounds)-1].Number {
		answer.Screens = rec.Screens
	}
	return answer
}
