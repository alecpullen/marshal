package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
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
