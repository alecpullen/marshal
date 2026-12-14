package bridge

import (
	"fmt"
	"strings"

	"marshal/web/bridge/contract"
)

// drainMemberSession is one operation an owner's process admitted, as its drain
// reports it: what it is and the session it runs on.
type drainMemberSession struct {
	Kind      string
	SessionID string
}

// drainAsksNamed bounds how many parked requests one blocker's detail spells
// out; the rest are counted.
const drainAsksNamed = 3

// drainWaitingOnPerson says how many of an owner's admitted operations are parked on
// a person, and names what they wait for.
//
// An operation whose session holds an approval or a question parked in the
// bridge's registry cannot finish by itself: its turn, and any subagent under
// it, sit on the answer. Counting it as running sent an operator looking for
// work to wait out, when the drain needed a person (a deploy sat for hours on
// an approval nobody was told about). A watch is not blocked by its session's
// question, so it stays running.
//
// It returns the number of operations to count as waiting, the blocker's detail
// naming each request and its session, and the session the first request is on,
// so a screen can open it.
func drainWaitingOnPerson(members []drainMemberSession, parked []contract.PendingRequest, instanceID string) (int, string, *contract.WorkRef) {
	if len(members) == 0 || len(parked) == 0 {
		return 0, "", nil
	}
	asksOf := make(map[string][]contract.PendingRequest)
	for _, req := range parked {
		asksOf[req.SessionID] = append(asksOf[req.SessionID], req)
	}
	count := 0
	var sessions []string
	seen := make(map[string]bool)
	for _, m := range members {
		if m.SessionID == "" || len(asksOf[m.SessionID]) == 0 || strings.HasPrefix(m.Kind, "a watch") {
			continue
		}
		count++
		if !seen[m.SessionID] {
			seen[m.SessionID] = true
			sessions = append(sessions, m.SessionID)
		}
	}
	if count == 0 {
		return 0, "", nil
	}
	var named []string
	total := 0
	for _, sid := range sessions {
		for _, req := range asksOf[sid] {
			total++
			if len(named) < drainAsksNamed {
				noun := "an approval"
				if req.Kind == contract.PendingQuestion {
					noun = "a question"
				}
				named = append(named, fmt.Sprintf("%s (%s) in %s", noun, req.ID, sid))
			}
		}
	}
	detail := "waiting on a person: " + strings.Join(named, "; ")
	if total > len(named) {
		detail += fmt.Sprintf("; and %d more", total-len(named))
	}
	work := &contract.WorkRef{InstanceID: instanceID, Kind: contract.WorkKindSession, ID: sessions[0]}
	return count, detail, work
}

// drainPersonAction is the one thing an operator does when the drain is held by
// work that needs a person, and where: the agents that are asking. It is empty
// when no blocker needs one.
func drainPersonAction(st contract.DrainStatus) string {
	var who []string
	asks := 0
	for _, b := range st.Blockers {
		if b.NeedsPerson == 0 {
			continue
		}
		asks += b.NeedsPerson
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = b.Owner
		}
		who = append(who, name)
	}
	if asks == 0 {
		return ""
	}
	return fmt.Sprintf("Answer the approval or question parked on %s (open the agent in the Studio or `marshal fleet`; each blocker below names the request), "+
		"then the drain continues. Or stop that work, or withdraw this deployment.", strings.Join(who, ", "))
}
