package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// A quick look at the screens a worker made (own screens V1-V8).
const (
	factoryScreensTimeout = 90 * time.Second // spec V7
	factoryScreensAtOnce  = 4
)

// factoryChangedShots is the shots with an after picture that is new or
// differs from its before.
func factoryChangedShots(shots []FactoryShot) []FactoryShot {
	var changed []FactoryShot
	for _, shot := range shots {
		if shot.After == "" || shot.After == shot.Before {
			continue
		}
		changed = append(changed, shot)
	}
	return changed
}

// screensLook looks at the pictures of the round effect reviews, keeps the
// result in the item's second-look record, and answers it. It answers nil when
// the mode is off, no model is set or there is no picture store. Pictures kept
// from another round count as none. An error is logged and costs that picture.
func (w *factoryWorkers) screensLook(ctx context.Context, item FactoryItem, effect FactoryEffect) *FactoryScreensLook {
	if w == nil || w.fleet == nil || w.fleet.factory == nil || w.fleet.factory.store == nil {
		return nil
	}
	if w.pictures == nil || w.pictures.dir == "" || w.fleet.ws == nil {
		return nil
	}
	ps := w.fleet.ws.ProjectSettingsFor(item.ProjectRoot)
	if ps.QuickChecks == nil {
		return nil
	}
	mode := strings.TrimSpace(ps.QuickChecks.Screens)
	if mode != "record" && mode != "on" {
		return nil
	}
	model := strings.TrimSpace(ps.QuickChecks.ScreensModel)
	if model == "" {
		return nil
	}
	if _, _, ok := parseBridgeModelRef(model); !ok {
		return nil
	}
	settings, _, err := w.fleet.factory.store.HostSettings()
	if err != nil || settings.QuickDecisions == nil {
		return nil
	}
	models := quickDecisionModels(settings.QuickDecisions)
	if len(models) == 0 {
		return nil
	}
	round, ok := factoryRoundForEffect(item, effect)
	if !ok {
		return nil
	}
	storeDir := w.fleet.factory.store.dir
	if rec, found, err := factoryReadSecondLook(storeDir, item.ID); err == nil && found &&
		rec.Screens != nil && rec.Screens.Round == round.Number && rec.Screens.Mode == mode {
		return rec.Screens
	}
	shotsRound, shots, err := factoryReadShots(w.pictures, item.ID)
	if err != nil {
		slog.Default().Warn("webbridge: reading an item's round pictures for a screens look",
			"item", item.ID, "round", round.Number, "err", err)
		shots = nil
	}
	if shotsRound != round.Number {
		shots = nil
	}
	changed := factoryChangedShots(shots)
	sort.SliceStable(changed, func(i, j int) bool {
		a, b := changed[i], changed[j]
		if a.Screen != b.Screen {
			return a.Screen < b.Screen
		}
		if a.Case != b.Case {
			return a.Case < b.Case
		}
		if a.Width != b.Width {
			return a.Width < b.Width
		}
		if a.Theme != b.Theme {
			return a.Theme < b.Theme
		}
		return a.After < b.After
	})
	look := &FactoryScreensLook{
		Mode:    mode,
		Round:   round.Number,
		Changed: len(changed),
		Faults:  []FactoryScreensFault{},
	}
	type screensJob struct {
		shot  FactoryShot
		group []FactoryShot
	}
	var jobs []screensJob
	byAfter := map[string]int{}
	for _, shot := range changed {
		if index, seen := byAfter[shot.After]; seen {
			jobs[index].group = append(jobs[index].group, shot)
			continue
		}
		byAfter[shot.After] = len(jobs)
		jobs = append(jobs, screensJob{shot: shot, group: []FactoryShot{shot}})
	}
	if len(jobs) > 0 {
		p := w.screensReviewer()
		first, lookAt := p.first, p.look
		if first == nil {
			first = p.defaultFirst
		}
		if lookAt == nil {
			lookAt = p.defaultLook
		}
		dir := w.pictures.dir
		runCtx, cancel := context.WithTimeout(ctx, factoryScreensTimeout)
		defer cancel()
		type screensResult struct {
			looked int
			fault  *FactoryScreensFault
		}
		results := make(chan screensResult, len(jobs))
		work := make(chan screensJob)
		for i := 0; i < factoryScreensAtOnce; i++ {
			go func() {
				for job := range work {
					var res screensResult
					ans, err := first(runCtx, models, filepath.Join(dir, job.shot.After))
					if err != nil {
						if runCtx.Err() == nil {
							slog.Default().Warn("webbridge: a screens look at a picture",
								"item", item.ID, "round", round.Number, "shot", job.shot.After, "err", err)
						}
						results <- res
						continue
					}
					res.looked = len(job.group)
					if ans.flagged() {
						req := factoryLookRequest{
							Model:  model,
							After:  filepath.Join(dir, job.shot.After),
							Report: ans.report(),
						}
						if job.shot.Before != "" {
							req.Before = filepath.Join(dir, job.shot.Before)
						}
						second, err := lookAt(runCtx, req)
						if err != nil {
							if runCtx.Err() == nil {
								slog.Default().Warn("webbridge: confirming a screens look fault",
									"item", item.ID, "round", round.Number, "shot", job.shot.After, "err", err)
							}
						} else if second.Fault {
							problem := strings.TrimSpace(second.Problem)
							if problem == "" {
								problem = ans.report()
							}
							res.fault = &FactoryScreensFault{
								Shot:    job.shot,
								Problem: problem,
								Sure:    ans.words(),
							}
						}
					}
					results <- res
				}
			}()
		}
		go func() {
			defer close(work)
			for _, job := range jobs {
				select {
				case work <- job:
				case <-runCtx.Done():
					return
				}
			}
		}()
		remaining := len(jobs)
		for remaining > 0 {
			select {
			case res := <-results:
				remaining--
				look.Looked += res.looked
				if res.fault != nil {
					look.Faults = append(look.Faults, *res.fault)
				}
			case <-runCtx.Done():
				remaining = 0
			}
		}
		cancel()
	}
	sort.SliceStable(look.Faults, func(i, j int) bool {
		a, b := look.Faults[i].Shot, look.Faults[j].Shot
		if a.Screen != b.Screen {
			return a.Screen < b.Screen
		}
		if a.Case != b.Case {
			return a.Case < b.Case
		}
		if a.Width != b.Width {
			return a.Width < b.Width
		}
		if a.Theme != b.Theme {
			return a.Theme < b.Theme
		}
		return a.After < b.After
	})
	if err := factorySaveScreensLook(storeDir, item.ID, look); err != nil {
		slog.Default().Warn("webbridge: keeping a screens look", "item", item.ID, "round", round.Number, "err", err)
	}
	return look
}

// screensReviewer answers the picture-review runner the screens look reads
// its first and second look seams from. A host with no picture review runner
// gets a bare one, whose seams run `marshal decide` and `marshal look`.
func (w *factoryWorkers) screensReviewer() *factoryPictureReviews {
	if w != nil && w.fleet != nil && w.fleet.factory != nil {
		if fx, ok := w.fleet.factory.effects.(*factoryEffects); ok && fx != nil && fx.pictures != nil {
			return fx.pictures
		}
	}
	fleet := (*Fleet)(nil)
	if w != nil {
		fleet = w.fleet
	}
	return &factoryPictureReviews{fleet: fleet}
}

// factorySaveScreensLook keeps the look in the item's second-look record,
// preserving the nits record that shares the file. An unreadable record is an
// error rather than a reset, so neither half is silently dropped; a look for a
// round older than the one kept does not replace it.
func factorySaveScreensLook(storeDir, itemID string, look *FactoryScreensLook) error {
	rec, found, err := factoryReadSecondLook(storeDir, itemID)
	if err != nil {
		return err
	}
	if !found {
		rec = factorySecondLookRecord{}
	}
	if rec.Screens != nil && rec.Screens.Round > look.Round {
		return nil
	}
	rec.Screens = look
	return factoryWriteSecondLook(storeDir, itemID, rec)
}

// factoryScreensPrompt is the reviewer's section: "" for nil, for a look that
// ran in the record mode, and for one without faults.
func factoryScreensPrompt(look *FactoryScreensLook) string {
	if look == nil || look.Mode != "on" || len(look.Faults) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("A quick automatic look at the pictures the implementer rendered found places to check. They are hints and may be wrong. Render each one, look yourself, and report a finding only for what you see:\n")
	shown := 0
	for _, f := range look.Faults {
		if shown == 10 {
			break
		}
		fmt.Fprintf(&b, "- %s, %s, %d, %s: %s",
			oneLine(f.Shot.Screen), oneLine(f.Shot.Case), f.Shot.Width, oneLine(f.Shot.Theme), oneLine(f.Problem))
		if strings.TrimSpace(f.Sure) != "" {
			fmt.Fprintf(&b, " (%s)", oneLine(f.Sure))
		}
		b.WriteString("\n")
		shown++
	}
	if rest := len(look.Faults) - shown; rest > 0 {
		fmt.Fprintf(&b, "- and %d more\n", rest)
	}
	return b.String()
}
