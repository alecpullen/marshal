package contract

import "fmt"

// The daemon–agent control protocol level (fast restart, R3), on the daemon's
// side of the boundary.
//
// ControlProtocolLevel is the level this bridge speaks, and
// LowestAgentControlLevel is the oldest agent level it can still drive. Those
// are two different facts, which is why the daemon reports both: a release that
// raises the level but keeps driving old agents can hand over to a daemon of the
// new level while the agents in front of it stay where they are.
//
// The agent-side half of the pair lives in marshal/internal/acpwire, because
// everything under web/ is standard-library only and may not import it.
// TestControlLevelsMatchAcrossTheBoundary holds the two declarations equal, so a
// change to one cannot drift from the other unnoticed.
//
// A hand-over is refused — and the full drain is taken, as before — when a live
// agent reports a level below LowestAgentControlLevel or above
// ControlProtocolLevel, or reports none at all: a build staged before the levels
// existed names no level, and silence is never read as compatibility
// (docs/daemon/fast-restart.md, R3).
const ControlProtocolLevel = 1

// LowestAgentControlLevel is the oldest agent control level this bridge can
// drive. A release raises ControlProtocolLevel without raising this one when a
// newer daemon still drives older agents; it raises both when it does not.
const LowestAgentControlLevel = 1

// ControlVersionLine is the line this bridge's --version output carries the
// control levels on: the level it speaks and the oldest agent level it drives.
//
// It is a separate line rather than a suffix on the banner because the banner's
// second word is the build's version, and every reader of that word must keep
// finding it there.
func ControlVersionLine() string {
	return fmt.Sprintf("acp-control %d (accepts %d)", ControlProtocolLevel, LowestAgentControlLevel)
}
