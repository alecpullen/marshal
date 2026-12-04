package bridge

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
type factorySubmission struct {
	ID        string
	RequestID string
	Title     string
	Plans     []factorySubmissionPlan
	Principal factoryPrincipal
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
	size := len(sub.Plans)
	// The call's items, in the call's order: a plan already written by an
	// earlier attempt contributes its stored item, and a plan this call writes
	// contributes the draft built here until the append answers it.
	items := make([]FactoryItem, size)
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

	for at, plan := range sub.Plans {
		request := factorySubmissionPlanRequest(sub.RequestID, plan.Key)
		create := plan.Create
		create.RequestID = request
		raw, e := json.Marshal(create)
		if e != nil {
			return nil, e
		}
		canonical, e := factoryCanonical(raw)
		if e != nil {
			return nil, e
		}
		hash := factoryDigest(append([]byte("create:"), canonical...))
		if written, ok, e := s.replayRequest(request, "", hash); ok {
			if e != nil {
				return nil, e
			}
			ids[plan.Key] = written.ID
			items[at] = written
			continue
		}
		needs, e := factorySubmissionEdges(plan.Key, "need", plan.Needs, ids)
		if e != nil {
			return nil, e
		}
		notAlongside, e := factorySubmissionEdges(plan.Key, "not-alongside", plan.NotAlongside, ids)
		if e != nil {
			return nil, e
		}
		resolved := plan.Resolved
		resolved.RequestID = request
		resolved.Needs, resolved.NotAlongside = needs, notAlongside
		if e := factoryNormalize(&resolved); e != nil {
			return nil, e
		}
		idBytes := make([]byte, 16)
		if _, e := rand.Read(idBytes); e != nil {
			return nil, e
		}
		id := hex.EncodeToString(idBytes)
		draft := FactoryItem{ID: id, Title: resolved.Title, State: "draft", Version: 1, Draft: resolved, RepoID: resolved.Config.RepoID, ProjectRoot: resolved.Config.ProjectRoot, HostID: resolved.Config.HostID, Branch: "marshal/factory/" + id, CreatedAt: now, UpdatedAt: now, Submission: &contract.FactorySubmissionRef{ID: sub.ID, Title: sub.Title, Position: at + 1, Size: size}}
		draft.Needs, draft.NotAlongside = factoryEdges(resolved.Needs), factoryEdges(resolved.NotAlongside)
		draft.BacklogEntryID = resolved.BacklogEntryID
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
