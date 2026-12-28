package bridge

// thread_items.go is what a thread knows about the work items its plans made
// (docs/marshal-threads T30, T34): each item's state, outcome and newest story
// line, kept between reads and reread only when the journal says an item
// changed. It is worked out from the factory's journal on every read; nothing
// new is stored and no model is called.

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// threadItem is one item of a thread as the daemon keeps it between reads.
type threadItem struct {
	view     contract.ThreadItem
	story    contract.MarshalStory
	hasStory bool
	openedAt time.Time
	version  uint64
	held     bool             // a person holds the item (factoryHeld)
	decision *FactoryDecision // a copy; nil when the item asks nothing
}

// threadItemCache keeps the items threads made, by thread. It rereads only what
// the journal says changed, and keeps nothing for an item no thread made. Its
// zero value is ready.
type threadItemCache struct {
	mu       sync.Mutex
	seq      uint64
	byItem   map[string]string                // item ID to thread ID
	items    map[string]map[string]threadItem // thread ID to its items
	revision uint64                           // counts changes to any kept item
}

// copyFactoryDecision is a decision the caller may keep without touching the
// journalled one.
func copyFactoryDecision(d FactoryDecision) FactoryDecision {
	out := d
	if d.NeedIDs != nil {
		out.NeedIDs = append([]string(nil), d.NeedIDs...)
	}
	if d.Choices != nil {
		out.Choices = append([]FactoryChoice(nil), d.Choices...)
	}
	if d.WorkerRequest != nil {
		request := *d.WorkerRequest
		out.WorkerRequest = &request
	}
	return out
}

// copyThreadItem is one item the caller may change without touching the cached
// one.
func copyThreadItem(item threadItem) threadItem {
	out := item
	if item.hasStory {
		out.story = copyMarshalStory(item.story)
	}
	if item.decision != nil {
		decision := copyFactoryDecision(*item.decision)
		out.decision = &decision
	}
	return out
}

// threadItemOf is one item as a thread shows it, and the thread that made it.
// ok is false for an item no thread made and for a discarded one.
func threadItemOf(item FactoryItem) (threadID string, out threadItem, ok bool) {
	if item.State == "discarded" || len(item.History) == 0 {
		return "", threadItem{}, false
	}
	provenance := item.History[0].Provenance
	if provenance == nil || strings.TrimSpace(provenance.ThreadID) == "" {
		return "", threadItem{}, false
	}
	threadID = provenance.ThreadID
	view := contract.ThreadItem{
		ID:    item.ID,
		Title: strings.TrimSpace(item.Title),
		State: item.State,
	}
	if view.Title == "" {
		view.Title = strings.TrimSpace(item.Draft.Title)
	}
	out = threadItem{
		version:  item.Version,
		held:     factoryHeld(item),
		openedAt: item.History[0].At,
	}
	view.UpdatedAt = item.History[len(item.History)-1].At
	if story, has := marshalStoryOf(item); has {
		out.story = story
		out.hasStory = true
		if n := len(story.Lines); n > 0 {
			view.Line = story.Lines[n-1].Text
		}
	}
	if item.State == "closed" {
		view.Outcome = contract.ThreadItemClosed
		if out.hasStory {
			for _, line := range out.story.Lines {
				if line.Kind == contract.MarshalStoryMerged {
					view.Outcome = contract.ThreadItemMerged
					break
				}
			}
		}
	}
	if len(item.PRs) > 0 {
		pr := item.PRs[len(item.PRs)-1]
		view.PullRequest = pr.Number
		view.PullRequestURL = pr.URL
	}
	if item.Decision != nil {
		decision := copyFactoryDecision(*item.Decision)
		out.decision = &decision
	} else if wake := factoryBriefWake(item); wake != nil {
		// A person's change wakes the thread that wrote the draft, without
		// journalling a decision on the item: Factory watch is never handed it.
		out.decision = wake
	}
	out.view = view
	return threadID, out, true
}

// threadItemSame reports whether two kept items say the same thing.
func threadItemSame(a, b threadItem) bool {
	return reflect.DeepEqual(a.view, b.view) &&
		a.hasStory == b.hasStory &&
		reflect.DeepEqual(a.story, b.story) &&
		a.version == b.version &&
		a.held == b.held &&
		a.openedAt.Equal(b.openedAt) &&
		reflect.DeepEqual(a.decision, b.decision)
}

// read brings the cache up to date and answers every thread's items, oldest
// first, as copies, with the cache's revision.
func (c *threadItemCache) read(changes factoryChangesReader) (map[string][]threadItem, uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byItem == nil {
		c.byItem = map[string]string{}
	}
	if c.items == nil {
		c.items = map[string]map[string]threadItem{}
	}
	items, seq, _ := changes.ChangedSince(c.seq)
	if seq < c.seq {
		// The journal is another one: nothing read from the old one stands.
		if len(c.byItem) > 0 || len(c.items) > 0 {
			c.revision++
		}
		c.byItem = map[string]string{}
		c.items = map[string]map[string]threadItem{}
		c.seq = 0
		items, seq, _ = changes.ChangedSince(0)
	}
	for _, item := range items {
		if strings.TrimSpace(item.ID) == "" {
			continue
		}
		threadID, updated, ok := threadItemOf(item)
		oldThread, had := c.byItem[item.ID]
		if !ok {
			if had {
				delete(c.items[oldThread], item.ID)
				if len(c.items[oldThread]) == 0 {
					delete(c.items, oldThread)
				}
				delete(c.byItem, item.ID)
				c.revision++
			}
			continue
		}
		if had && oldThread == threadID {
			if existing, held := c.items[threadID][item.ID]; held && threadItemSame(existing, updated) {
				continue
			}
		} else if had && oldThread != threadID {
			delete(c.items[oldThread], item.ID)
			if len(c.items[oldThread]) == 0 {
				delete(c.items, oldThread)
			}
		}
		if c.items[threadID] == nil {
			c.items[threadID] = map[string]threadItem{}
		}
		c.items[threadID][item.ID] = updated
		c.byItem[item.ID] = threadID
		c.revision++
	}
	c.seq = seq
	out := make(map[string][]threadItem, len(c.items))
	for threadID, kept := range c.items {
		list := make([]threadItem, 0, len(kept))
		for _, item := range kept {
			list = append(list, copyThreadItem(item))
		}
		sort.SliceStable(list, func(i, j int) bool {
			if !list[i].openedAt.Equal(list[j].openedAt) {
				return list[i].openedAt.Before(list[j].openedAt)
			}
			return list[i].view.ID < list[j].view.ID
		})
		out[threadID] = list
	}
	return out, c.revision
}

// threadItemsFor answers one thread's items, oldest first. It is empty when the
// factory keeps no journal.
func (s *Server) threadItemsFor(threadID string) []threadItem {
	if s == nil || s.threads == nil || strings.TrimSpace(threadID) == "" {
		return nil
	}
	changes, ok := any(s.factory).(factoryChangesReader)
	if !ok || changes == nil {
		return nil
	}
	all, _ := s.threads.items.read(changes)
	return all[threadID]
}

// threadItemsDone reports whether there is an item and every one has an outcome.
func threadItemsDone(items []threadItem) bool {
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		if item.view.Outcome == "" {
			return false
		}
	}
	return true
}

// threadItemsLine says in one sentence how the items stand, "" for none.
func threadItemsLine(items []threadItem) string {
	if len(items) == 0 {
		return ""
	}
	var needsInput, ready, inProgress, draft, stopped, merged, closed int
	for _, item := range items {
		switch item.view.Outcome {
		case contract.ThreadItemMerged:
			merged++
			continue
		case contract.ThreadItemClosed:
			closed++
			continue
		}
		switch item.view.State {
		case "needs_input":
			needsInput++
		case "ready":
			ready++
		case "draft":
			draft++
		case "stopped":
			stopped++
		default:
			inProgress++
		}
	}
	parts := []string{}
	if needsInput == 1 {
		parts = append(parts, "1 needs you")
	} else if needsInput > 1 {
		parts = append(parts, fmt.Sprintf("%d need you", needsInput))
	}
	if ready > 0 {
		parts = append(parts, fmt.Sprintf("%d ready to merge", ready))
	}
	if inProgress > 0 {
		parts = append(parts, fmt.Sprintf("%d in progress", inProgress))
	}
	if draft > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for your approval", draft))
	}
	if stopped > 0 {
		parts = append(parts, fmt.Sprintf("%d paused", stopped))
	}
	if merged > 0 {
		parts = append(parts, fmt.Sprintf("%d merged", merged))
	}
	if closed > 0 {
		parts = append(parts, fmt.Sprintf("%d closed", closed))
	}
	return strings.Join(parts, ", ")
}

// threadProgress is GET /api/threads/{id}/progress.
func (s *Server) threadProgress(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	id := r.PathValue("id")
	if _, err := svc.store.Get(id); err != nil {
		writeThreadError(w, err)
		return
	}
	items := s.threadItemsFor(id)
	stories := make([]contract.MarshalStory, 0, len(items))
	for _, item := range items {
		if item.hasStory {
			stories = append(stories, copyMarshalStory(item.story))
		}
	}
	writeJSON(w, http.StatusOK, contract.ThreadProgress{Stories: stories})
}
