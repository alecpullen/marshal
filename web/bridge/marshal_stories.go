package bridge

// Each work item's story in the bridge's own words (docs/studio-transcripts
// M1 to M4, M7 and M14 to M16). A story is worked out from the item's journal
// on every read; nothing new is stored and no model is called.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// marshalStoryRoundLine is the line a round's start makes, from the round's
// first recorded cause. ok is false for a cause that is not news to a person.
func marshalStoryRoundLine(r FactoryRound) (contract.MarshalStoryLine, bool) {
	if r.StartedAt.IsZero() {
		return contract.MarshalStoryLine{}, false
	}
	cause := ""
	if len(r.Causes) > 0 {
		cause = r.Causes[0]
	} else if r.Number == 1 {
		cause = "first"
	}
	line := contract.MarshalStoryLine{
		At: r.StartedAt,
		By: contract.MarshalStoryByFactory,
	}
	switch cause {
	case "first":
		line.Kind, line.Text = contract.MarshalStoryStarted, "Work started"
	case "review":
		line.Kind, line.Text = contract.MarshalStorySentBack, "The reviewer sent it back"
	case "ci":
		line.Kind, line.Text = contract.MarshalStoryChecks, "Its checks failed, so it is being repaired"
	case "conflict":
		line.Kind, line.Text = contract.MarshalStoryConflict, "It conflicted with its target, so it is being repaired"
	default:
		return contract.MarshalStoryLine{}, false
	}
	return line, true
}

// marshalStoryEventLine is the line one journal entry makes. effects maps an
// effect's id to its kind. ok is false for every entry the table does not name.
func marshalStoryEventLine(ev FactoryEvent, effects map[string]string) (contract.MarshalStoryLine, bool) {
	line := contract.MarshalStoryLine{At: ev.At}
	switch ev.Kind {
	case "approve":
		line.Kind, line.Text, line.By = contract.MarshalStoryApproved, "Approved", marshalStoryBy(ev)
	case "answer", "accept":
		line.Kind, line.Text, line.By = contract.MarshalStoryAnswered, "Answered", marshalStoryBy(ev)
	case "answer_by_policy":
		line.Kind, line.Text, line.By = contract.MarshalStoryAnswered, "The factory took the recommended answer", contract.MarshalStoryByFactory
	case "retry":
		line.Kind, line.Text, line.By = contract.MarshalStoryRetried, "Tried again", marshalStoryBy(ev)
	case "stop_requested":
		line.Kind, line.Text = contract.MarshalStoryPaused, "Paused"
		if ev.Auto {
			line.By = contract.MarshalStoryByFactory
		} else {
			line.By = marshalStoryBy(ev)
		}
	case "effect_completed":
		if effects[ev.EffectID] != "set_ready" {
			return contract.MarshalStoryLine{}, false
		}
		line.Kind, line.Text, line.By = contract.MarshalStoryReady, "Ready to merge", contract.MarshalStoryByFactory
	case "ci_fresh_failed":
		line.Kind, line.Text, line.By = contract.MarshalStoryChecks, "Its checks failed again after a fresh run, so it is being repaired", contract.MarshalStoryByFactory
	case "completion_merge_confirmed":
		line.Kind, line.Text, line.By = contract.MarshalStoryMerged, "Merged", contract.MarshalStoryByPerson
	case "pr_closed":
		line.Kind, line.Text, line.By = contract.MarshalStoryClosed, "Closed without merging", contract.MarshalStoryByPerson
		if strings.HasPrefix(ev.Message, "external PR merged") {
			line.Kind, line.Text = contract.MarshalStoryMerged, "Merged"
		}
	case "closed_by_person":
		line.Kind, line.Text, line.By = contract.MarshalStoryClosed, "Closed", contract.MarshalStoryByPerson
	case "revision_authorized":
		line.Kind, line.Text, line.By = contract.MarshalStoryPlanChangeApproved, "Plan change approved", marshalStoryBy(ev)
	case "revision_rejected":
		line.Kind, line.Text, line.By = contract.MarshalStoryPlanChangeDeclined, "Plan change declined", marshalStoryBy(ev)
	default:
		if ev.EffectID != "" || !factoryTimelineDecisionKinds[ev.Kind] {
			return contract.MarshalStoryLine{}, false
		}
		switch ev.Kind {
		case "recovery", "ci_unavailable", "delivery_decision":
			// The factory settles the first two itself, and the third follows
			// a merge the story already tells.
			return contract.MarshalStoryLine{}, false
		case "question":
			line.Kind, line.Text, line.By = contract.MarshalStoryNeedsYou, "It asked a question", contract.MarshalStoryByFactory
		default:
			line.Kind, line.Text, line.By = contract.MarshalStoryNeedsYou, "It stopped and needs you", contract.MarshalStoryByFactory
		}
	}
	return line, true
}

// marshalStoryBy is who a journal entry was by: Marshal when the bridge's own
// limits admitted it, an agent when a client or a session made the request, and
// otherwise the person.
func marshalStoryBy(ev FactoryEvent) string {
	p := ev.Provenance
	if marshalOwnProvenance(p) {
		return contract.MarshalStoryByMarshal
	}
	if p != nil && (p.ClientID != "" || p.SessionID != "") {
		return contract.MarshalStoryByAgent
	}
	return contract.MarshalStoryByPerson
}

// marshalOwnProvenance reports whether a journal entry's provenance is the
// bridge's own act: an operation the bridge's own limits admitted, or a press
// of a card Marshal itself raised.
func marshalOwnProvenance(p *FactoryProvenance) bool {
	if p == nil {
		return false
	}
	return p.AuthorityOrigin == factoryAuthorityOriginMarshalLimits ||
		strings.HasPrefix(p.RequestID, "marshal-answer-")
}

// marshalStoryOf is one item's story from its journal alone. ok is false when
// nothing in it is worth a line, and for a discarded item.
func marshalStoryOf(item FactoryItem) (contract.MarshalStory, bool) {
	if item.State == "discarded" {
		return contract.MarshalStory{}, false
	}
	effects := make(map[string]string, len(item.Effects))
	for _, e := range item.Effects {
		effects[e.ID] = e.Kind
	}
	lines := make([]contract.MarshalStoryLine, 0, len(item.Rounds)+len(item.History)+len(item.Effects))
	repairs := 0
	for _, round := range item.Rounds {
		if len(round.Causes) > 0 {
			switch round.Causes[0] {
			case "review", "ci", "conflict":
				repairs++
			}
		}
		if line, ok := marshalStoryRoundLine(round); ok {
			lines = append(lines, line)
		}
	}
	for _, e := range item.Effects {
		if e.Kind != "review" {
			continue
		}
		lines = append(lines, contract.MarshalStoryLine{
			At:   e.CreatedAt,
			Kind: contract.MarshalStoryReview,
			Text: "Review started",
			By:   contract.MarshalStoryByFactory,
		})
	}
	for _, ev := range item.History {
		if line, ok := marshalStoryEventLine(ev, effects); ok {
			lines = append(lines, line)
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].At.Before(lines[j].At) })
	deduped := make([]contract.MarshalStoryLine, 0, len(lines))
	for _, line := range lines {
		if n := len(deduped); n > 0 && deduped[n-1].Kind == line.Kind && deduped[n-1].Text == line.Text {
			continue
		}
		deduped = append(deduped, line)
	}
	if len(deduped) > marshalStoryLineLimit {
		deduped = deduped[len(deduped)-marshalStoryLineLimit:]
	}
	if len(deduped) == 0 {
		return contract.MarshalStory{}, false
	}
	story := contract.MarshalStory{
		ID:        item.ID,
		Title:     item.Title,
		ItemID:    item.ID,
		OpenedAt:  deduped[0].At,
		UpdatedAt: deduped[len(deduped)-1].At,
		Repairs:   repairs,
		Lines:     deduped,
	}
	if item.State == "closed" {
		settled := story.UpdatedAt
		story.SettledAt = &settled
	}
	return story, true
}

// The bounds one stories answer keeps.
const (
	marshalStoriesDefaultWindow = 24 * time.Hour
	marshalStoriesMaxWindow     = 30 * 24 * time.Hour
	marshalStoriesLimit         = 300 // stories one answer carries
	marshalStoryLineLimit       = 60  // lines one story carries, the newest kept
)

// marshalStoryCache keeps each item's story, and rereads only the items the
// journal says changed. Its zero value is ready.
type marshalStoryCache struct {
	mu      sync.Mutex
	seq     uint64
	stories map[string]contract.MarshalStory
}

// read answers every item's story as of now, as copies the caller may change.
func (c *marshalStoryCache) read(changes factoryChangesReader) []contract.MarshalStory {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stories == nil {
		c.stories = map[string]contract.MarshalStory{}
	}
	items, seq, _ := changes.ChangedSince(c.seq)
	if seq < c.seq {
		// The journal is another one: nothing read from the old one stands.
		c.stories = map[string]contract.MarshalStory{}
		c.seq = 0
		items, seq, _ = changes.ChangedSince(0)
	}
	for _, item := range items {
		if story, ok := marshalStoryOf(item); ok {
			c.stories[item.ID] = story
		} else {
			delete(c.stories, item.ID)
		}
	}
	c.seq = seq
	out := make([]contract.MarshalStory, 0, len(c.stories))
	for _, story := range c.stories {
		out = append(out, copyMarshalStory(story))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// copyMarshalStory is a story the caller may change without touching the
// cached one.
func copyMarshalStory(story contract.MarshalStory) contract.MarshalStory {
	out := story
	if story.SettledAt != nil {
		settled := *story.SettledAt
		out.SettledAt = &settled
	}
	if story.Lines != nil {
		out.Lines = append([]contract.MarshalStoryLine(nil), story.Lines...)
	}
	return out
}

// marshalStoriesSince is the start of the window a request asks for: its RFC 3339
// since, or the default window, held to the longest one. A time that does not parse
// is an error.
func marshalStoriesSince(raw string, now time.Time) (time.Time, error) {
	since := now.Add(-marshalStoriesDefaultWindow)
	if strings.TrimSpace(raw) != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
		if err != nil {
			return time.Time{}, err
		}
		since = at
	}
	if floor := now.Add(-marshalStoriesMaxWindow); since.Before(floor) {
		since = floor
	}
	return since, nil
}

// marshalStories answers GET /api/marshal/stories.
func (s *Server) marshalStories(w http.ResponseWriter, r *http.Request) {
	store, err := s.marshalWatchAvailable()
	if err != nil {
		writeMarshalWatchError(w, err)
		return
	}
	now := s.coordinatorNow()
	since, err := marshalStoriesSince(r.URL.Query().Get("since"), now)
	if err != nil {
		writeMarshalWatchError(w, fmt.Errorf("%w: since must be an RFC 3339 time", errMarshalWatchInput))
		return
	}
	changes, ok := any(s.factory).(factoryChangesReader)
	if !ok || changes == nil || s.coordinator == nil {
		writeMarshalWatchError(w, errMarshalWatchUnavailable)
		return
	}

	stories := s.coordinator.stories.read(changes)
	byItem := make(map[string]int, len(stories))
	for i, story := range stories {
		if story.ItemID != "" {
			byItem[story.ItemID] = i
		}
	}

	// Marshal's own actions are lines of their item's story (M4).
	for _, action := range store.RecentActions() {
		itemID := strings.TrimSpace(action.ItemID)
		if itemID == "" {
			continue
		}
		idx, ok := byItem[itemID]
		if !ok {
			idx = len(stories)
			stories = append(stories, contract.MarshalStory{
				ID:     itemID,
				Title:  action.Title,
				ItemID: itemID,
				Lines:  []contract.MarshalStoryLine{},
			})
			byItem[itemID] = idx
		}
		// A retried line by Marshal within a minute of the action says the
		// same thing without its reason; the action line carries it instead.
		kept := make([]contract.MarshalStoryLine, 0, len(stories[idx].Lines)+1)
		for _, line := range stories[idx].Lines {
			if line.Kind == contract.MarshalStoryRetried && line.By == contract.MarshalStoryByMarshal &&
				!line.At.Before(action.At.Add(-time.Minute)) && !line.At.After(action.At.Add(time.Minute)) {
				continue
			}
			kept = append(kept, line)
		}
		stories[idx].Lines = append(kept, contract.MarshalStoryLine{
			At:   action.At,
			Kind: contract.MarshalStoryMarshal,
			Text: marshalActionText(action),
			By:   contract.MarshalStoryByMarshal,
		})
	}

	// A report about no item gets a story of its own (M14): the factory
	// stopping, told as the scheduler line it is.
	for _, update := range store.Snapshot().Watching.Updates {
		if update.Cause != contract.MarshalUpdateFactoryStopped {
			continue
		}
		stories = append(stories, contract.MarshalStory{
			ID:    update.ID,
			Title: "The factory",
			Lines: []contract.MarshalStoryLine{{
				At:   update.At,
				Kind: contract.MarshalStoryScheduler,
				Text: "The factory stopped, or a pass was stuck",
				By:   contract.MarshalStoryByFactory,
			}},
		})
	}

	for i := range stories {
		lines := stories[i].Lines
		if len(lines) == 0 {
			stories[i].OpenedAt, stories[i].UpdatedAt = time.Time{}, time.Time{}
			continue
		}
		sort.SliceStable(lines, func(a, b int) bool { return lines[a].At.Before(lines[b].At) })
		if len(lines) > marshalStoryLineLimit {
			// Marshal's own actions are added after the journal's lines, so
			// the cap is applied again to the story as served.
			lines = lines[len(lines)-marshalStoryLineLimit:]
		}
		stories[i].Lines = lines
		stories[i].OpenedAt = lines[0].At
		stories[i].UpdatedAt = lines[len(lines)-1].At
	}

	kept := make([]contract.MarshalStory, 0, len(stories))
	for _, story := range stories {
		if story.UpdatedAt.Before(since) {
			continue
		}
		kept = append(kept, story)
	}
	sort.Slice(kept, func(i, j int) bool {
		if !kept[i].UpdatedAt.Equal(kept[j].UpdatedAt) {
			return kept[i].UpdatedAt.After(kept[j].UpdatedAt)
		}
		return kept[i].ID < kept[j].ID
	})
	if len(kept) > marshalStoriesLimit {
		kept = kept[:marshalStoriesLimit]
	}
	writeJSON(w, http.StatusOK, contract.MarshalStories{Since: since, Stories: kept})
}

// marshalActionText is the story line for one action Marshal took without
// being asked, the action's own reason after it when there is one.
func marshalActionText(action contract.MarshalAction) string {
	text := "Marshal acted on it"
	switch action.Kind {
	case "retry":
		text = "Marshal tried it again"
	case "reconcile":
		text = "Marshal checked it again"
	case "create_draft":
		text = "Marshal wrote this plan"
	}
	if reason := strings.TrimSpace(action.Reason); reason != "" {
		text += ": " + reason
	}
	return text
}
