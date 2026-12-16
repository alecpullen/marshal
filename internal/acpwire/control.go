package acpwire

import "fmt"

// The daemon–agent control protocol level (fast restart, R3).
//
// Two builds can hand work over only when the daemon that comes next can drive
// the agents the daemon that is leaving was driving. That is a fact about the
// protocol the two sides speak, not about their version words: a bridge-only fix
// and a fix that added a control method can both bump a commit, and only the
// second one changes what the pair can do.
//
// Both binaries therefore report a level with --version. This constant is the
// level `marshal` speaks; contract.ControlProtocolLevel is the level `webbridge`
// speaks, and contract.LowestAgentControlLevel the oldest agent level a
// release's bridge can still drive. The two halves live in different packages
// because everything under web/ is standard-library only and may not import
// this one; TestControlLevelsMatchAcrossTheBoundary holds them equal, and that
// test is the thing that keeps a change to one from silently drifting from the
// other.
//
// It starts at 1, and a change that a daemon of the previous level could not
// drive raises it. Recording a higher level on an agent is what makes an older
// daemon refuse the hand-over and take the full drain instead
// (docs/daemon/fast-restart.md, R3).
const ControlProtocolLevel = 1

// ControlVersionLine is the line both binaries' --version output carries the
// control level on, and which a staging reads back with the version word.
//
// It is a separate line rather than a suffix on the banner because the banner's
// second word is the build's version, and every reader of that word — staging,
// the restart sweep, an operator's grep — must keep finding it there.
func ControlVersionLine() string {
	return fmt.Sprintf("acp-control %d", ControlProtocolLevel)
}
