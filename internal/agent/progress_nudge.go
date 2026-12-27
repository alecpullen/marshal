package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// workspaceDigest identifies the content of dir's working tree: its commit,
// its difference from that commit, and each untracked file's path, size and
// modification time. It is "" when git cannot answer within five seconds. It
// writes nothing, the index included.
func workspaceDigest(dir string) string {
	if dir == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	head, err := gitOutput(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		// No commit, no repository or no git: never read as a change.
		return ""
	}
	h := sha256.New()
	h.Write(head)
	h.Write([]byte{0})
	// Stream the diff into the hash: it can be large, and nothing needs it
	// whole. --no-optional-locks keeps git from taking the index lock a
	// concurrent command of the builder's may hold.
	diff := exec.CommandContext(ctx, "git", "--no-optional-locks", "-C", dir,
		"diff", "HEAD", "--no-ext-diff", "--no-textconv", "--binary")
	diff.Stdout = h
	if err := diff.Run(); err != nil {
		return ""
	}
	h.Write([]byte{0})
	others, err := gitOutput(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return ""
	}
	for _, p := range bytes.Split(others, []byte{0}) {
		if len(p) == 0 {
			continue
		}
		h.Write(p)
		h.Write([]byte{0})
		info, err := os.Lstat(filepath.Join(dir, string(p)))
		if err != nil {
			// The file went between the listing and the stat; skip it.
			continue
		}
		fmt.Fprintf(h, "%d\x00%d\x00", info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(h.Sum(nil))
}

// gitOutput runs git with the index lock left alone and returns its stdout.
func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", dir}, args...)...)
	return cmd.Output()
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
// capturing the workspace digest the turn starts from, and clears any change
// flag left by a previous turn.
func (r *Runner) startProgressNudge() *progressNudge {
	r.resetProgressChange()
	if !r.progressNudgeAllowed() {
		return nil
	}
	root := r.workspaceRoot()
	return newProgressNudge(func() string { return workspaceDigest(root) })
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
