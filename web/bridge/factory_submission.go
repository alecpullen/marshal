package bridge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// A submission is one MCP call's set of plans: a feature's plans, in the order
// they are to be approved, with their needs and not-alongside edges written
// against each other by key. Keys exist only inside the call — the ids the
// store gives the drafts are random and are made later (specification §2.1) —
// so a plan names an earlier plan of its own submission as "key:<key>", and an
// item the journal already holds by that item's id.
//
// The shape is checked before any store is touched, so a malformed call
// refuses whole and writes nothing (see factoryCheckSubmissionShape).

// factorySubmissionKeyPrefix marks an edge that names another plan of the same
// submission rather than an item the journal already holds.
const factorySubmissionKeyPrefix = "key:"

const (
	// factorySubmissionMaxPlans bounds one call: enough for a feature's plan
	// set, small enough that a submission's drafts stay one readable unit.
	factorySubmissionMaxPlans = 32
	// factorySubmissionKeyLimit bounds a key, which is a label a person reads
	// in a refusal and a client writes in an edge.
	factorySubmissionKeyLimit = 64
)

// factorySubmissionPlan is one plan of a submission.
//
// Create is the plan exactly as the client sent it and is the replay identity:
// a repeat after a crash is matched by hashing this, with its edges still
// written as keys, so it matches whatever random ids the first attempt made
// (plan 6 finding 2). Resolved is the same create with its configuration
// resolved; its edges are still keys, and are turned into ids at write time.
//
// Needs and NotAlongside are the plan's edges as sent: the same lists Create
// carries, kept beside the replay identity so resolution can rewrite Resolved
// without touching what a repeat must hash.
type factorySubmissionPlan struct {
	Key          string
	Create       FactoryCreate // as sent: the replay identity
	Resolved     FactoryCreate // configuration resolved, edges still keys
	Needs        []string      // "key:<key>" or an item id
	NotAlongside []string
}

// factorySubmission is one call's plans, under the identity a repeat names and
// the principal whose grant admitted it.
//
// Append marks a call that grows an existing submission instead of starting one
// (spec 4 D5). ID is then that submission's own id, not one this call derives:
// the digest that names a submission is the call that made it, and an append is
// a different call. Its replay identity is therefore its own request id,
// namespaced by the submission it grows (factorySubmissionAppendRequest), so one
// request id used against two submissions is two calls.
type factorySubmission struct {
	ID        string
	RequestID string
	Title     string
	Plans     []factorySubmissionPlan
	Principal factoryPrincipal
	Append    bool
}

// ProjectRoot answers the project this call's plans belong to. One call's plans
// are resolved against one project, so the first plan's root speaks for all of
// them.
func (sub factorySubmission) ProjectRoot() string {
	if len(sub.Plans) == 0 {
		return ""
	}
	return sub.Plans[0].Create.Config.ProjectRoot
}

// submissionFirstPlan answers the position the journal recorded for this call's
// first plan, when it already holds it: a repeat of a partly written append
// starts where its own first plan was put, not past the drafts the earlier
// attempt wrote, which are members now (decision 2). The caller holds the
// store's lock.
func (s *FactoryStore) submissionFirstPlan(sub factorySubmission) (int, bool) {
	if len(sub.Plans) == 0 {
		return 0, false
	}
	entry, ok := s.requests[factorySubmissionPlanRequest(sub.RequestID, sub.Plans[0].Key)]
	if !ok {
		return 0, false
	}
	item, e := s.itemForEntry(entry)
	if e != nil || item.Submission == nil || item.Submission.ID != sub.ID {
		return 0, false
	}
	return item.Submission.Position, true
}

// factorySubmissionAppendRequest namespaces one append's request identity by the
// submission it grows. Two appends of one submission may not share a request id,
// and one append and the submission it grows may not either, so the request that
// keys each of the call's plans is derived from both.
func factorySubmissionAppendRequest(submissionID, requestID string) string {
	return "append:" + submissionID + ":" + requestID
}

// submissionMembers answers the journal's items that belong to one submission
// in one project, in the order their positions give, discarded members
// included: positions are order, not a count, so a member that was discarded
// still holds the place it was written at and the next append continues past it
// (spec 4 D6, decision 2).
//
// The caller holds the store's lock.
func (s *FactoryStore) submissionMembers(id, root string) []FactoryItem {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	var members []FactoryItem
	for _, item := range s.items {
		if item.Submission == nil || item.Submission.ID != id || item.ProjectRoot != root {
			continue
		}
		members = append(members, factoryCopy(item))
	}
	sort.SliceStable(members, func(a, b int) bool {
		return members[a].Submission.Position < members[b].Submission.Position
	})
	return members
}

// factorySubmissionJoin answers the ref a draft takes when it joins an existing
// submission: the next position after the submission's last member, under the
// submission's own title, with the size the submission reaches with this write
// (spec 4 D5, D6). An id this project does not hold is refused as not found, so
// one project's submission id can never be used to learn what another holds.
//
// The caller holds the store's lock, so no other write can land between the
// position this draft is given and the member it follows.
func (s *FactoryStore) factorySubmissionJoin(id, root string) (*contract.FactorySubmissionRef, error) {
	members := s.submissionMembers(id, root)
	if len(members) == 0 {
		return nil, fmt.Errorf("%w: submission %s is not in this project", ErrFactoryNotFound, id)
	}
	at := factorySubmissionNextPosition(members)
	return &contract.FactorySubmissionRef{ID: id, Title: members[0].Submission.Title, Position: at, Size: at}, nil
}

// factorySubmissionNextPosition answers the position a submission's next member
// takes: one past the highest stored position, so an append continues the order
// the earlier call wrote.
func factorySubmissionNextPosition(members []FactoryItem) int {
	next := 1
	for _, member := range members {
		if member.Submission == nil {
			continue
		}
		if at := member.Submission.Position; at >= next {
			next = at + 1
		}
	}
	return next
}

// factorySubmissionID is the identity of one client's submission. It is a
// digest of the client, the project and the client's own request id, so the
// same call made twice names one submission — which is how a repeat finds, and
// finishes, the drafts the first attempt wrote. Every part is in the digest
// and the parts are NUL-separated, so no two different calls can name one
// submission.
func factorySubmissionID(clientID, projectID, requestID string) string {
	h := sha256.Sum256([]byte(strings.Join([]string{clientID, projectID, requestID}, "\x00")))
	return "sub-" + hex.EncodeToString(h[:])
}

// factoryCheckSubmissionShape refuses a submission the store cannot write:
// none, or too many plans; a key that is empty, too long, outside the
// characters a key may hold, or already used; a need that names no plan of the
// submission, the plan itself, or a plan that is not earlier in the list; a
// not-alongside that names no plan or the plan itself; and no title.
//
// It reads the submission value only. Every rule is about the call's own
// content, so nothing here depends on the journal; the store checks the edges'
// targets against what it already holds when it writes (task 2). Refusals wrap
// ErrFactoryConflict and name the plan's key, as the queue's edge refusals do,
// so the MCP tool answers them as invalid input.
//
// A key need must point backwards because the list is also the approval order:
// a cycle among plans would be an order that cannot exist, and a plan approved
// before the plan it needs would be approved against a base that is not there.
// A not-alongside key may point either way, because sharing a lane is a fact
// about a pair, not about an order.
func factoryCheckSubmissionShape(sub factorySubmission) error {
	if len(sub.Plans) == 0 {
		return fmt.Errorf("%w: a submission names no plans", ErrFactoryConflict)
	}
	if len(sub.Plans) > factorySubmissionMaxPlans {
		return fmt.Errorf("%w: a submission names %d plans, and at most %d plans may be submitted in one call", ErrFactoryConflict, len(sub.Plans), factorySubmissionMaxPlans)
	}

	// The position of each plan, by key, in the order the list gives it: a key
	// need may name only a position before its own.
	positions := make(map[string]int, len(sub.Plans))
	for at, plan := range sub.Plans {
		if err := factoryCheckSubmissionKey(at, plan.Key); err != nil {
			return err
		}
		if _, taken := positions[plan.Key]; taken {
			return fmt.Errorf("%w: plan %q is used by more than one plan, and a key names one plan of the submission", ErrFactoryConflict, plan.Key)
		}
		positions[plan.Key] = at
	}

	// The entry each plan starts, by the entry's id: one entry is one piece of
	// work, and two plans that start it would write the whole submission and
	// then fail the second start, so the call is refused here — before anything
	// is written — naming the plan that repeats it.
	started := make(map[string]string, len(sub.Plans))
	for _, plan := range sub.Plans {
		entryID := strings.TrimSpace(plan.Create.BacklogEntryID)
		if entryID == "" {
			continue
		}
		if first, taken := started[entryID]; taken {
			return fmt.Errorf("%w: plan %q starts backlog entry %s, which plan %q already starts, and one entry becomes one plan", ErrFactoryConflict, plan.Key, entryID, first)
		}
		started[entryID] = plan.Key
	}

	for at, plan := range sub.Plans {
		for _, need := range plan.Needs {
			key, ok := factorySubmissionKeyTarget(need)
			if !ok {
				// An item id: the store checks it against the journal.
				continue
			}
			other, known := positions[key]
			switch {
			case !known:
				return fmt.Errorf("%w: plan %q needs key %q, which names no plan of this submission", ErrFactoryConflict, plan.Key, key)
			case other == at:
				return fmt.Errorf("%w: plan %q cannot need itself", ErrFactoryConflict, plan.Key)
			case other > at:
				return fmt.Errorf("%w: plan %q needs key %q, which is not an earlier plan of the submission", ErrFactoryConflict, plan.Key, key)
			}
		}
		for _, alongside := range plan.NotAlongside {
			key, ok := factorySubmissionKeyTarget(alongside)
			if !ok {
				// An item id: the store checks it against the journal.
				continue
			}
			if _, known := positions[key]; !known {
				return fmt.Errorf("%w: plan %q is not-alongside key %q, which names no plan of this submission", ErrFactoryConflict, plan.Key, key)
			}
			if key == plan.Key {
				return fmt.Errorf("%w: plan %q cannot be not-alongside itself", ErrFactoryConflict, plan.Key)
			}
		}
	}

	if strings.TrimSpace(sub.Title) == "" {
		return fmt.Errorf("%w: a submission needs a title", ErrFactoryConflict)
	}
	return nil
}

// factoryCheckSubmissionKey refuses a plan key that is not a label the call can
// use: empty, longer than factorySubmissionKeyLimit, or holding a character
// other than a-z, 0-9 and -. Each plan's own title is not checked here; the
// create check that writes the draft answers it.
func factoryCheckSubmissionKey(at int, key string) error {
	switch {
	case key == "":
		return fmt.Errorf("%w: plan %d has no key", ErrFactoryConflict, at+1)
	case len(key) > factorySubmissionKeyLimit:
		return fmt.Errorf("%w: plan key %q is longer than %d characters", ErrFactoryConflict, key, factorySubmissionKeyLimit)
	}
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return fmt.Errorf("%w: plan key %q may hold only a-z, 0-9 and -", ErrFactoryConflict, key)
	}
	return nil
}

// factorySubmissionKeyTarget answers the key an edge names, and false when the
// edge names an item id instead.
func factorySubmissionKeyTarget(edge string) (string, bool) {
	return strings.CutPrefix(strings.TrimSpace(edge), factorySubmissionKeyPrefix)
}

// factorySubmissionPlanRequest is the journal's request identity of one plan of
// a submission: the call's request id and the plan's key. Two plans of one call
// never share it, and a repeat of the same call names the same requests, which
// is how a repeat finds the drafts the interrupted attempt wrote.
func factorySubmissionPlanRequest(subRequestID, key string) string {
	return subRequestID + ":" + key
}

// factorySubmissionEdges answers a plan's edges as the journal stores them: a
// "key:" edge names an earlier plan of the submission and becomes that plan's
// item id, and anything else is an item id already. The keys were resolved in
// the call's order, so the map holds exactly the plans before this one, written
// now or by an earlier attempt; a key that names no earlier plan is a
// submission this store cannot write, and is refused here — before any append —
// naming the plan that wrote it, as the shape check does.
//
// The edges are otherwise returned as sent: which ids exist, and whether they
// are in this repository, is factoryCheckEdges' question.
func factorySubmissionEdges(planKey, kind string, edges []string, ids map[string]string) ([]string, error) {
	if len(edges) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(edges))
	for _, edge := range edges {
		key, isKey := factorySubmissionKeyTarget(edge)
		if !isKey {
			out = append(out, edge)
			continue
		}
		id, ok := ids[key]
		if !ok {
			return nil, fmt.Errorf("%w: plan %q has a %s edge on key %q, which names no earlier plan of the submission", ErrFactoryConflict, planKey, kind, key)
		}
		out = append(out, id)
	}
	return out, nil
}

// factorySubmissionNotAlongside answers one plan's not-alongside edges, which
// may point either way: a key naming an earlier plan becomes that plan's item
// id, and a key naming a later plan is left to that plan. The relation is
// symmetric (spec §2.1), so an edge the call could only write forwards is
// recorded on the plan it names, once that plan's own id is known
// (factorySubmissionForward), and this plan's list keeps only the references it
// could resolve.
//
// A key naming no plan of the submission, or the plan itself, is refused here
// naming the plan that wrote it, as the shape check does. positions is the
// place of every plan of the call by key, and at is this plan's own.
func factorySubmissionNotAlongside(planKey string, edges []string, ids map[string]string, positions map[string]int, at int) ([]string, error) {
	if len(edges) == 0 {
		return nil, nil
	}
	var resolved []string
	for _, edge := range edges {
		key, isKey := factorySubmissionKeyTarget(edge)
		if !isKey {
			resolved = append(resolved, edge)
			continue
		}
		if id, ok := ids[key]; ok && key != planKey {
			resolved = append(resolved, id)
			continue
		}
		other, known := positions[key]
		switch {
		case !known:
			return nil, fmt.Errorf("%w: plan %q has a not-alongside edge on key %q, which names no plan of the submission", ErrFactoryConflict, planKey, key)
		case other == at:
			return nil, fmt.Errorf("%w: plan %q cannot be not-alongside itself", ErrFactoryConflict, planKey)
		case other < at:
			// An earlier plan's item id is in ids already, so a key that is not
			// there names a plan this call did not write.
			return nil, fmt.Errorf("%w: plan %q has a not-alongside edge on key %q, which names no earlier plan of the submission", ErrFactoryConflict, planKey, key)
		}
		// A later plan of the call: the edge is recorded on the plan it names
		// once that plan's id is known (factorySubmissionForward), and this
		// plan's own list keeps only the references it could resolve.
	}
	return resolved, nil
}

// factorySubmissionForward records, under the key of each later plan this plan
// named in its not-alongside list, the item id this plan was written as. The
// relation is symmetric (spec §2.1), so an edge a plan could only write
// forwards is written on the plan it names, once that plan's own id is known
// (factorySubmissionNotAlongside).
//
// ids holds every plan written so far, this one included, so a key it resolves
// is an earlier plan's — the plan's own list carries it — and only a key that
// names nothing yet is a forward reference.
func factorySubmissionForward(forward map[string][]string, planKey string, notAlongside []string, ids map[string]string) {
	if len(notAlongside) == 0 {
		return
	}
	id, ok := ids[planKey]
	if !ok {
		return
	}
	for _, edge := range notAlongside {
		key, isKey := factorySubmissionKeyTarget(edge)
		if !isKey || key == planKey {
			continue
		}
		if _, resolved := ids[key]; resolved {
			continue
		}
		forward[key] = append(forward[key], id)
	}
}

// Submit writes one call's plans as drafts: every one of them, in the order the
// call gives, or none at all.
//
// The whole submission is validated under this store's lock before the first
// append, so a refusal leaves the journal exactly as it was and no other write
// can land between two drafts of one call. An append that fails part way leaves
// the drafts before it, and a repeat of the call writes the rest.
//
// A plan's replay identity is what the client sent — its edges still written as
// keys — under the journal request <RequestID>:<key>, the same rule a single
// create follows. That is what lets a repeat match whatever random ids the
// interrupted attempt made instead of writing the plans twice: a plan whose
// request already committed with that identity is taken as written, and its
// item is returned in the call's order; one that committed with a different
// identity refuses the whole submission as a conflict.
//
// The keys live only inside the call, so each draft's edges are resolved to the
// item ids of the earlier plans (written now or by an earlier attempt), the
// resolved create is normalized as a single create's is, and every edge is then
// checked by factoryCheckEdges against a view of the journal together with the
// plans this call will write.
func (s *FactoryStore) Submit(sub factorySubmission, now time.Time) ([]FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.unavailable {
		return nil, ErrFactoryUnavailable
	}
	now = now.UTC()
	// start is the position this call's first plan takes: 1 for a submission
	// that starts one, and one past the highest member's for a call that grows
	// an existing submission (spec 4 D5). size is the size the submission
	// reaches with this write (D6).
	start := 1
	if sub.Append {
		members := s.submissionMembers(sub.ID, sub.ProjectRoot())
		if len(members) == 0 {
			// An id this project does not hold is the same answer as an id that
			// names nothing, so a submission id can never be used to learn what
			// another project holds (decision 2).
			return nil, fmt.Errorf("%w: submission %s is not in this project", ErrFactoryNotFound, sub.ID)
		}
		start = factorySubmissionNextPosition(members)
		// The call's title is ignored: the submission keeps the one it was made
		// with (decision 2).
		sub.Title = members[0].Submission.Title
		// A repeat of this call starts where its own first plan was recorded,
		// not past the drafts the earlier attempt wrote: the members now include
		// them, so the next free position is no longer where this call began
		// (decision 2).
		if written, ok := s.submissionFirstPlan(sub); ok {
			start = written
		}
	}
	size := start - 1 + len(sub.Plans)
	// The call's items, in the call's order: a plan already written by an
	// earlier attempt contributes its stored item, and a plan this call writes
	// contributes the draft built here until the append answers it.
	items := make([]FactoryItem, len(sub.Plans))
	// The drafts this call will append, in order, and the place in items each
	// one's stored item goes.
	type submissionAppend struct {
		at      int
		request string
		hash    string
		item    FactoryItem
	}
	var appends []submissionAppend
	// The items built here, by id, so an edge on an earlier plan of this call
	// is checked exactly as an edge on an item the journal already holds.
	built := make(map[string]FactoryItem, size)
	// The item id of every plan before the one being written, by key.
	ids := make(map[string]string, size)
	view := func(id string) (FactoryItem, bool) {
		if draft, ok := built[id]; ok {
			return factoryCopy(draft), true
		}
		found, ok := s.items[id]
		if !ok {
			return FactoryItem{}, false
		}
		return factoryCopy(found), true
	}

	// The place of every plan of the call by key, so a not-alongside edge that
	// names a later plan can be told from one that names nothing.
	positions := make(map[string]int, size)
	for at, plan := range sub.Plans {
		positions[plan.Key] = at
	}
	// forward holds, by key, the item ids of the earlier plans that named it in
	// their not-alongside list. The relation is symmetric (spec §2.1), so a plan
	// that could only write an edge forwards has it recorded on the plan it
	// names once that plan's id is known.
	forward := make(map[string][]string, size)

	for at, plan := range sub.Plans {
		request := factorySubmissionPlanRequest(sub.RequestID, plan.Key)
		create := plan.Create
		create.RequestID = request
		raw, e := json.Marshal(create)
		if e != nil {
			return nil, e
		}
		canonical, e := factoryCanonicalUpTo(raw, factoryCreateBodyLimit)
		if e != nil {
			return nil, e
		}
		hash := factoryDigest(append([]byte("create:"), canonical...))
		if written, ok, e := s.replayRequest(request, "", hash); ok {
			if e != nil {
				return nil, e
			}
			// A repeat is the same call: a plan this request already wrote
			// belongs to a submission of this call's size, at this plan's
			// place — offset by where the call started, which for an append is
			// past the members the submission already had. Anything else is a
			// different plan set under one request id, which the specification
			// refuses as a conflict rather than silently extending the first
			// call (§5.4).
			if ref := written.Submission; ref == nil || ref.ID != sub.ID || ref.Size != size || ref.Position != start+at {
				return nil, fmt.Errorf("%w: plan %q was written by a plan set this call is not, and a repeat submits the same call", ErrFactoryConflict, plan.Key)
			}
			// The plan's own record froze the draft as that append left it. The
			// repeat answers the item the journal holds now, so a plan edited,
			// approved or discarded since reads as it is: a spent request id
			// must not come back as a live draft (spec 1 D5).
			if current, found := s.items[written.ID]; found {
				written = factoryCopy(current)
			}
			ids[plan.Key] = written.ID
			items[at] = written
			factorySubmissionForward(forward, plan.Key, plan.NotAlongside, ids)
			continue
		}
		needs, e := factorySubmissionEdges(plan.Key, "need", plan.Needs, ids)
		if e != nil {
			return nil, e
		}
		notAlongside, e := factorySubmissionNotAlongside(plan.Key, plan.NotAlongside, ids, positions, at)
		if e != nil {
			return nil, e
		}
		// The earlier plans that named this one: their ids are exactly what this
		// plan's own not-alongside list records.
		notAlongside = append(notAlongside, forward[plan.Key]...)
		resolved := plan.Resolved
		resolved.RequestID = request
		resolved.Needs, resolved.NotAlongside = needs, notAlongside
		// A plan of the call keeps the pictures it sent, stored by digest as a
		// single create's are (pictures P1). The append that writes the draft
		// checks the bytes are really in the store.
		if e := factoryStorePictureUploads(&s.pictures, &resolved); e != nil {
			return nil, e
		}
		if e := factoryNormalize(&resolved); e != nil {
			return nil, e
		}
		idBytes := make([]byte, 16)
		if _, e := rand.Read(idBytes); e != nil {
			return nil, e
		}
		id := hex.EncodeToString(idBytes)
		// The journal keeps the request-only source fields out of the draft: what
		// a draft holds is the text they named and the record of where it came
		// from, never the ref the submission named.
		draftCreate := factoryStoredDraft(resolved)
		draft := FactoryItem{ID: id, Title: resolved.Title, State: "draft", Version: 1, Draft: draftCreate, RepoID: resolved.Config.RepoID, ProjectRoot: resolved.Config.ProjectRoot, HostID: factoryLegacyHostID(resolved.Config.HostID), Branch: "marshal/factory/" + id, CreatedAt: now, UpdatedAt: now, Submission: &contract.FactorySubmissionRef{ID: sub.ID, Title: sub.Title, Position: start + at, Size: size}}
		draft.Needs, draft.NotAlongside = factoryEdges(resolved.Needs), factoryEdges(resolved.NotAlongside)
		draft.BacklogEntryID = resolved.BacklogEntryID
		// The drafted tier is copied onto the item, as a single create's is:
		// the draft is what the authoring surface edits, the item is what the
		// scheduler reads, and the two are one value reported twice (queue
		// priority design D5, D6).
		draft.Priority = resolved.Priority
		// A choice made before the draft existed travels onto the item beside
		// the tier, as a single create's does.
		draft.CrewChoice = resolved.CrewChoice
		// The attribution rides the append that creates the draft, as a create's
		// does: a submission is one authenticated call, so every plan it writes
		// carries its provenance in the same record.
		draft.History = append(draft.History, sub.Principal.event("create", "draft created", "", now))
		// Checked before the draft joins the view, so the cycle walk reads the
		// journal and the plans before this one, never the item being written —
		// as a single create checks against the journal alone.
		if e := factoryCheckEdges(view, draft, resolved.Needs, resolved.NotAlongside); e != nil {
			return nil, e
		}
		built[id] = draft
		ids[plan.Key] = id
		items[at] = draft
		factorySubmissionForward(forward, plan.Key, plan.NotAlongside, ids)
		appends = append(appends, submissionAppend{at: at, request: request, hash: hash, item: draft})
	}

	for _, next := range appends {
		stored, e := s.append(next.request, next.hash, next.item)
		if e != nil {
			// The drafts written before this one stay: a repeat of the call
			// takes them as written and writes the rest.
			return nil, e
		}
		items[next.at] = stored
	}
	return items, nil
}

// factorySubmissionSizes counts each submission's live members over a list of
// items: the members that were not discarded.
//
// The stored Size is the call's length at write time, and it cannot stay true
// once a submission grows or a member is discarded (spec 4 D6). Position stays
// as stored — a gap left by a discarded member is kept, because positions are
// order, not a count — and every reader uses the counted value instead. The
// field is left on the journal record so a replay keeps its bytes, and a
// submission's own repeat still compares the call's plans rather than the
// grown set (factory_submission.go's ref.Size comparison).
func factorySubmissionSizes(items []FactoryItem) map[string]int {
	sizes := make(map[string]int)
	for _, item := range items {
		if item.Submission == nil || item.State == "discarded" {
			continue
		}
		sizes[item.Submission.ID]++
	}
	return sizes
}

// factorySizedItem answers one item whose submission states the counted size
// over the set it was read with, rather than the length the call had when the
// draft was written.
func factorySizedItem(item FactoryItem, sizes map[string]int) FactoryItem {
	if item.Submission == nil {
		return item
	}
	size, ok := sizes[item.Submission.ID]
	if !ok {
		return item
	}
	ref := *item.Submission
	ref.Size = size
	item.Submission = &ref
	return item
}
