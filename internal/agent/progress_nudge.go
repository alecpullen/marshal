package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/interaction"
	"marshal/internal/llm/schema"
)

// progressNudgeSteps is how many tool-calling model steps may pass without a
// changed file or a finished todo before the turn is told to act.
const progressNudgeSteps = 20

// progressNudgeMax is how many times one turn may be nudged.
const progressNudgeMax = 3

// progressNudgeMessage tells a turn that has stopped changing files to make the
// next change, or to say what blocks it.
const progressNudgeMessage = "You have taken 20 steps without changing a file. You have already read what you need. Make the next change in the plan now. If the plan is finished, stop checking and write your report. If something blocks you, say exactly what it is and finish the turn."

// progressNudge counts model steps that called tools since the last changed
// file, completed todo or nudge. A step that reports a change resets the count;
// when 20 steps have passed since the last change or nudge it returns true, at
// most 3 times a turn.
type progressNudge struct {
	steps    int
	nudges   int
	digest   string
	known    bool
	digestFn func() string
}

// newProgressNudge captures the starting git status digest, so a shell command
// that edits a file without reporting it is still seen as a change.
func newProgressNudge(digestFn func() string) *progressNudge {
	n := &progressNudge{digestFn: digestFn}
	n.refresh()
	return n
}

func (n *progressNudge) refresh() {
	if n.digestFn == nil {
		return
	}
	if d := n.digestFn(); d != "" {
		n.digest, n.known = d, true
	}
}

// step counts one model step that called tools. changed reports a tool result
// in that step that changed a file, or a todo whose status moved to completed.
func (n *progressNudge) step(changed bool) bool {
	if changed {
		n.steps = 0
		n.refresh()
		return false
	}
	n.steps++
	if n.steps < progressNudgeSteps {
		return false
	}
	// A shell command that edits files must count too: compare a cheap git
	// status digest on the 20th step before nudging.
	if n.shellEdits() {
		n.steps = 0
		return false
	}
	n.steps = 0
	if n.nudges >= progressNudgeMax {
		return false
	}
	n.nudges++
	return true
}

// shellEdits compares a cheap git status digest with the last one and treats a
// different digest as a change. Unknown digests (no repository, no git, timeout)
// never count as a change.
func (n *progressNudge) shellEdits() bool {
	if n.digestFn == nil {
		return false
	}
	d := n.digestFn()
	if d == "" {
		return false
	}
	if !n.known {
		n.digest, n.known = d, true
		return false
	}
	if d == n.digest {
		return false
	}
	n.digest = d
	return true
}

// workspaceStatusDigest returns a digest of `git status --porcelain` in dir, or
// "" when it cannot be computed. It is only called on the 20th step, so the git
// process never runs on ordinary steps.
func workspaceStatusDigest(dir string) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(out)
	return hex.EncodeToString(sum[:])
}

// factoryBuilder reports whether this turn is a factory implement step's own:
// a general session at depth 0 whose dispatch names the implement phase. Its
// subagents carry the same dispatch and are not builders.
func (r *Runner) factoryBuilder() bool {
	if r.role() != RoleGeneral || r.State == nil || r.State.SubagentDepth() != 0 {
		return false
	}
	r.statsMu.Lock()
	defer r.statsMu.Unlock()
	if r.stats == nil {
		return false
	}
	return r.stats.m.Driver.Phase == acpwire.UsagePhaseImplement
}

// progressNudgeAllowed reports whether this turn is nudged: only an implementer
// or a factory builder whose mode allows editing. Ask mode, reviewers and
// ordinary conversations never see it.
func (r *Runner) progressNudgeAllowed() bool {
	if r.State == nil {
		return false
	}
	if r.role() != RoleImplementer && !r.factoryBuilder() {
		return false
	}
	return r.State.InteractionState().Mode == interaction.ModeAct
}

// startProgressNudge creates this turn's counter when the turn is eligible,
// capturing the git status digest the turn starts from, and clears any change
// flag left by a previous turn.
func (r *Runner) startProgressNudge() *progressNudge {
	r.resetProgressChange()
	if !r.progressNudgeAllowed() {
		return nil
	}
	root := r.workspaceRoot()
	return newProgressNudge(func() string { return workspaceStatusDigest(root) })
}

// noteProgressChange records that a tool result in this step changed a file or
// moved a todo to completed. Tool calls in one step may run in parallel, so the
// flag is guarded by progressMu.
func (r *Runner) noteProgressChange() {
	r.progressMu.Lock()
	r.progressChanged = true
	r.progressMu.Unlock()
}

func (r *Runner) resetProgressChange() {
	r.progressMu.Lock()
	r.progressChanged = false
	r.progressMu.Unlock()
}

func (r *Runner) takeProgressChange() bool {
	r.progressMu.Lock()
	defer r.progressMu.Unlock()
	changed := r.progressChanged
	r.progressChanged = false
	return changed
}

// progressNudgeAfterStep records whether this step changed anything and, when
// the turn is eligible and 20 steps have passed, returns the nudge message and
// counts it in ProgressNudges.
func (r *Runner) progressNudgeAfterStep(progress *progressNudge) string {
	changed := r.takeProgressChange()
	if progress == nil || !r.progressNudgeAllowed() {
		return ""
	}
	// A builder waiting on a subagent is not stuck: the count does not grow
	// while one it started is still running.
	if !changed && r.State.HasRunningSubagent() {
		return ""
	}
	if !progress.step(changed) {
		return ""
	}
	r.withStats(func(s *turnStats) { s.m.ProgressNudges++ })
	return progressNudgeMessage
}

// appendProgressNudge appends this step's no-change nudge, when due, to the
// wire messages and the session record.
func (r *Runner) appendProgressNudge(messages []schema.ChatMessage, progress *progressNudge) []schema.ChatMessage {
	msg := r.progressNudgeAfterStep(progress)
	if msg == "" {
		return messages
	}
	r.State.AddMessage(session.RoleSystem, msg, session.ContentTypePlain)
	return append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: msg})
}

// completedTodos returns the set of completed todo keys (their ID, else content),
// so a todo that moved to completed can be told from one that was already done.
func completedTodos(todos []db.TodoItem) map[string]bool {
	out := make(map[string]bool, len(todos))
	for _, t := range todos {
		if t.Status != "completed" {
			continue
		}
		key := t.ID
		if key == "" {
			key = t.Content
		}
		out[key] = true
	}
	return out
}

// todoMovedToCompleted reports whether any todo is completed now that was not
// completed in the snapshot before the todo.write.
func todoMovedToCompleted(before map[string]bool, todos []db.TodoItem) bool {
	for _, t := range todos {
		if t.Status != "completed" {
			continue
		}
		key := t.ID
		if key == "" {
			key = t.Content
		}
		if !before[key] {
			return true
		}
	}
	return false
}
