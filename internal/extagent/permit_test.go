package extagent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// permitFixture is permits over a fresh session whose workspace is a temp
// directory, with the calls the transcript would have described.
type permitFixture struct {
	state *session.State
	p     *permits
	dir   string
	known map[string]toolCall
}

func newPermitFixture(t *testing.T, cfg config.Config) *permitFixture {
	t.Helper()
	f := &permitFixture{dir: t.TempDir(), known: map[string]toolCall{}}
	f.state = session.New(cfg, f.dir, time.Unix(1000, 0), session.Persistence{})
	f.p = newPermits(f.state, func() time.Time { return time.Unix(1000, 0) }, func(id string) (toolCall, bool) {
		call, ok := f.known[id]
		return call, ok
	})
	return f
}

// ask sets the session's interaction mode.
func (f *permitFixture) ask(t *testing.T) {
	t.Helper()
	mode := interaction.ModeAsk
	if _, err := f.state.ApplyInteraction(interaction.Patch{Mode: &mode}); err != nil {
		t.Fatalf("set Ask: %v", err)
	}
}

// verify grants the Ask session the build-and-test grant.
func (f *permitFixture) verify(t *testing.T) {
	t.Helper()
	on := true
	if _, err := f.state.ApplyInteraction(interaction.Patch{Verify: &on}); err != nil {
		t.Fatalf("grant verify: %v", err)
	}
}

// auto turns Full Auto on, which includes System.
func (f *permitFixture) auto(t *testing.T) {
	t.Helper()
	on := true
	if _, err := f.state.ApplyInteraction(interaction.Patch{Auto: &on}); err != nil {
		t.Fatalf("set Auto: %v", err)
	}
}

// optionID is the id a test's request offers for a kind.
func optionID(kind string) string {
	switch kind {
	case "allow_once":
		return "allow-once"
	case "allow_always":
		return "allow-always"
	case "reject_once":
		return "reject-once"
	case "reject_always":
		return "reject-always"
	}
	return kind
}

// permissionParams builds one session/request_permission's params, offering an
// option per kind given.
func permissionParams(t *testing.T, toolCall map[string]any, kinds ...string) json.RawMessage {
	t.Helper()
	if kinds == nil {
		kinds = []string{"allow_once", "reject_once"}
	}
	options := make([]any, 0, len(kinds))
	for _, kind := range kinds {
		options = append(options, map[string]any{
			"optionId": optionID(kind),
			"name":     kind,
			"kind":     kind,
		})
	}
	raw, err := json.Marshal(map[string]any{
		"sessionId": "s1",
		"toolCall":  toolCall,
		"options":   options,
	})
	if err != nil {
		t.Fatalf("marshal permission params: %v", err)
	}
	return raw
}

// result is one permission call's answer.
type result struct {
	answer any
	err    error
}

// goPermission answers the request on its own goroutine, so the test can answer
// the approval or question it raises.
func (f *permitFixture) goPermission(raw json.RawMessage) <-chan result {
	done := make(chan result, 1)
	go func() {
		answer, err := f.p.permission(context.Background(), raw)
		done <- result{answer: answer, err: err}
	}()
	return done
}

// permission answers the request inline, failing when it does not return.
func (f *permitFixture) permission(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	done := f.goPermission(raw)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("permission: %v", got.err)
		}
		return got.answer
	case <-time.After(2 * time.Second):
		t.Fatal("permission did not return")
		return nil
	}
}

// waitResult waits for an answer.
func waitResult(t *testing.T, done <-chan result) any {
	t.Helper()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("permission: %v", got.err)
		}
		return got.answer
	case <-time.After(2 * time.Second):
		t.Fatal("permission did not return")
		return nil
	}
}

// awaitApproval waits for the approval the call raised.
func (f *permitFixture) awaitApproval(t *testing.T) *session.PendingToolCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := f.state.PendingApproval(); pending != nil {
			return pending
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no approval was shown")
	return nil
}

// awaitQuestion waits for the question the call raised.
func (f *permitFixture) awaitQuestion(t *testing.T) *session.PendingQuestion {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := f.state.PendingQuestion(); pending != nil {
			return pending
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no question was asked")
	return nil
}

// outcome is the answer's outcome word.
func outcome(t *testing.T, answer any) string {
	t.Helper()
	a, ok := answer.(permissionAnswer)
	if !ok {
		t.Fatalf("answer = %#v, want a permission answer", answer)
	}
	return a.Outcome.Outcome
}

// selected is the option id a selecting answer names.
func selected(t *testing.T, answer any) string {
	t.Helper()
	a, ok := answer.(permissionAnswer)
	if !ok {
		t.Fatalf("answer = %#v, want a permission answer", answer)
	}
	if a.Outcome.Outcome != "selected" {
		t.Fatalf("outcome = %q, want selected", a.Outcome.Outcome)
	}
	return a.Outcome.OptionID
}

// hasSystemMessage reports whether a system message contains text.
func hasSystemMessage(state *session.State, text string) bool {
	for _, m := range state.Messages() {
		if m.Role == session.RoleSystem && strings.Contains(m.Content, text) {
			return true
		}
	}
	return false
}

// editCall is an edit of one path, as an agent asks about it.
func editCall(id, path string) map[string]any {
	return map[string]any{
		"toolCallId": id,
		"kind":       "edit",
		"title":      "Edit a file",
		"locations":  []any{map[string]any{"path": path}},
	}
}

// executeCall is a command, as an agent asks about it.
func executeCall(id, command string) map[string]any {
	return map[string]any{
		"toolCallId": id,
		"kind":       "execute",
		"title":      "Run " + command,
		"rawInput":   map[string]any{"command": command},
	}
}

// readCall is a read of one path.
func readCall(id, path string) map[string]any {
	return map[string]any{
		"toolCallId": id,
		"kind":       "read",
		"title":      "Read a file",
		"locations":  []any{map[string]any{"path": path}},
	}
}

// TestAskRefusesAWrite: Ask rejects every write, and the registry is what
// tells the engine a write is a write. Removing the registry makes this test
// fail.
func TestAskRefusesAWrite(t *testing.T) {
	// The registry the engine is given names these risks; without it every
	// tool reads as read-only to the engine.
	for name, risk := range map[string]registry.RiskLevel{
		"file.write":  registry.RiskWorkspaceWrite,
		"shell.run":   registry.RiskWorkspaceWrite,
		"ext.other":   registry.RiskWorkspaceWrite,
		"web.fetch":   registry.RiskNetwork,
		"file.read":   registry.RiskReadOnly,
		"repo.search": registry.RiskReadOnly,
		"ext.think":   registry.RiskReadOnly,
	} {
		tool, ok := permitRegistry().Lookup(name)
		if !ok {
			t.Fatalf("the permission registry holds no %q", name)
		}
		if tool.Risk != risk {
			t.Errorf("%s risk = %q, want %q", name, tool.Risk, risk)
		}
	}

	f := newPermitFixture(t, config.Default())
	f.ask(t)
	answer := f.permission(t, permissionParams(t, editCall("c1", filepath.Join(f.dir, "a.go"))))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask answered a write with %q, want the reject option", got)
	}
	if !hasSystemMessage(f.state, "Marshal's rules refused: Edit a file (") {
		t.Fatalf("no refusal was recorded: %+v", f.state.Messages())
	}
}

// TestAskRefusesAnUnknownKind: a kind this engine does not know is
// workspace-write, so Ask refuses it too.
func TestAskRefusesAnUnknownKind(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	answer := f.permission(t, permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "spawn_widget",
		"title":      "Spawn a widget",
	}))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask answered an unknown kind with %q, want the reject option", got)
	}
}

// TestAskRefusesACommandThatIsNotARead: Ask admits only proven reads.
func TestAskRefusesACommandThatIsNotARead(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	answer := f.permission(t, permissionParams(t, executeCall("c1", "go build ./...")))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask answered a build with %q, want the reject option", got)
	}
}

// TestVerifyAllowsATest: with the grant, a check whose writes stay outside the
// checkout runs without asking anyone.
func TestVerifyAllowsATest(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	f.verify(t)
	answer := f.permission(t, permissionParams(t, executeCall("c1", "go test ./internal/db/")))
	if got := selected(t, answer); got != optionID("allow_once") {
		t.Fatalf("Ask+verify answered a test with %q, want allow_once", got)
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("an approval was shown: %+v", pending)
	}
}

// TestVerifyRefusesAnEdit: the grant widens the shell ceiling and nothing
// else: an edit inside the workspace is still refused.
func TestVerifyRefusesAnEdit(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	f.verify(t)
	answer := f.permission(t, permissionParams(t, editCall("c1", filepath.Join(f.dir, "a.go"))))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask+verify answered an edit with %q, want the reject option", got)
	}
}

// TestVerifyRefusesACommandThatWritesTheCheckout: a command that writes into
// the checkout is refused even with the grant.
func TestVerifyRefusesACommandThatWritesTheCheckout(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	f.verify(t)
	answer := f.permission(t, permissionParams(t, executeCall("c1", "rm internal/db/db.go")))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask+verify answered a checkout write with %q, want the reject option", got)
	}
}

// TestExternalAgentIsNeverContained: an external agent runs its own commands,
// so the verify grant never contains or admits one (B9).
func TestExternalAgentIsNeverContained(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	f.verify(t)
	for _, command := range []string{"node --version", "sed -i s/a/b/ f.go"} {
		answer := f.permission(t, permissionParams(t, executeCall("c1", command)))
		if got := selected(t, answer); got != optionID("reject_once") {
			t.Fatalf("Ask+verify answered an external agent's %q with %q, want the reject option", command, got)
		}
	}
}

// TestVerifyRefusesAModeSwitch: a mode switch is the user's to make whatever
// the grant says.
func TestVerifyRefusesAModeSwitch(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	f.verify(t)
	answer := f.permission(t, permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "switch_mode",
		"title":      "Switch to Act",
	}))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask+verify answered a mode switch with %q, want the reject option", got)
	}
}

// TestAskWithoutVerifyStillRefusesATest: the grant is what admits the check;
// without it Ask refuses as it always did.
func TestAskWithoutVerifyStillRefusesATest(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	answer := f.permission(t, permissionParams(t, executeCall("c1", "go test ./internal/db/")))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask without verify answered a test with %q, want the reject option", got)
	}
}

// TestAskAllowsARead: a read is Ask's ordinary work.
func TestAskAllowsARead(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.ask(t)
	answer := f.permission(t, permissionParams(t, readCall("c1", filepath.Join(f.dir, "a.go"))))
	if got := selected(t, answer); got != optionID("allow_once") {
		t.Fatalf("Ask answered a read with %q, want allow_once", got)
	}
}

// TestAPartialRequestIsJudgedOnTheKnownCall: the command came in the
// tool_call, and a deny rule still refuses what the request only names by id.
func TestAPartialRequestIsJudgedOnTheKnownCall(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = []string{"git push"}
	f := newPermitFixture(t, cfg)
	f.auto(t)
	f.known["c1"] = toolCall{ID: "c1", Kind: "execute", Title: "Run git push", Command: "git push --force"}

	answer := f.permission(t, permissionParams(t, map[string]any{"toolCallId": "c1"}))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("a partial request answered %q, want the reject option: the known command was not judged", got)
	}
}

// TestACommandMarshalCannotSeeIsConfirmedInAct: an execute with no command has
// no subject Marshal can place, so Act asks rather than assumes.
func TestACommandMarshalCannotSeeIsConfirmedInAct(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "execute",
		"title":      "Run something",
	}))

	pending := f.awaitApproval(t)
	if pending.Name != "ext.execute" {
		t.Errorf("approval name = %q, want ext.execute", pending.Name)
	}
	if !pending.ExactCommandApproval {
		t.Error("the approval offers a standing choice")
	}
	pending.Respond(session.UserApprovalDecision{Approved: true})

	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("approved answer = %q, want allow_once", got)
	}
}

// TestAnUnknownKindIsConfirmedInAct: a kind this engine does not know is
// something Marshal can see neither the shape nor the target of, so Act asks
// the user rather than allowing it silently. Ask, which admits only proven
// reads, refuses it.
func TestAnUnknownKindIsConfirmedInAct(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "other",
		"title":      "Do something Marshal cannot see",
	}))

	pending := f.awaitApproval(t)
	if pending.Name != "ext.other" {
		t.Errorf("approval name = %q, want ext.other", pending.Name)
	}
	pending.Respond(session.UserApprovalDecision{Approved: true})

	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("approved answer = %q, want allow_once", got)
	}

	// Ask never lets an unknown kind through.
	refusing := newPermitFixture(t, config.Default())
	refusing.ask(t)
	answer := refusing.permission(t, permissionParams(t, map[string]any{
		"toolCallId": "c2",
		"kind":       "other",
		"title":      "Do something Marshal cannot see",
	}))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("Ask answered an unknown kind with %q, want the reject option", got)
	}
}

// TestAnEditWithNoLocationIsConfirmedInAct: the same for an edit with no
// location.
func TestAnEditWithNoLocationIsConfirmedInAct(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "edit",
		"title":      "Edit a file",
	}))

	pending := f.awaitApproval(t)
	if pending.Name != "ext.edit" {
		t.Errorf("approval name = %q, want ext.edit", pending.Name)
	}
	pending.Respond(session.UserApprovalDecision{Approved: false})

	if got := selected(t, waitResult(t, done)); got != optionID("reject_once") {
		t.Fatalf("refused answer = %q, want the reject option", got)
	}
}

// TestAnUnreadableCommandIsConfirmedInAct: a command the analyzer cannot read
// is a confirm permission makes itself, so Act never turns it into an allow.
func TestAnUnreadableCommandIsConfirmedInAct(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, executeCall("c1", "echo 'unclosed")))

	pending := f.awaitApproval(t)
	if !strings.Contains(pending.Reason, "could not be read") {
		t.Errorf("approval reason = %q, want the unreadable command's", pending.Reason)
	}
	pending.Respond(session.UserApprovalDecision{Approved: true})

	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("approved answer = %q, want allow_once", got)
	}
}

// TestActAllowsAnEditInsideTheWorkspace: Act's ordinary work needs no
// approval.
func TestActAllowsAnEditInsideTheWorkspace(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	answer := f.permission(t, permissionParams(t, editCall("c1", filepath.Join(f.dir, "a.go"))))
	if got := selected(t, answer); got != optionID("allow_once") {
		t.Fatalf("Act answered a workspace edit with %q, want allow_once", got)
	}
}

// TestActConfirmsAWriteOutsideTheWorkspace: a write outside the workspace
// needs System, so Act asks.
func TestActConfirmsAWriteOutsideTheWorkspace(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	outside := filepath.Join(t.TempDir(), "elsewhere.go")
	done := f.goPermission(permissionParams(t, editCall("c1", outside)))

	pending := f.awaitApproval(t)
	// An edit has no command of its own, so the approval is named by its
	// title and the path travels in the arguments.
	if pending.Command != "Edit a file" {
		t.Errorf("approval command = %q, want the title %q", pending.Command, "Edit a file")
	}
	if !strings.Contains(pending.Args, outside) {
		t.Errorf("approval args = %q, want the path %q", pending.Args, outside)
	}
	pending.Respond(session.UserApprovalDecision{Approved: false})

	if got := selected(t, waitResult(t, done)); got != optionID("reject_once") {
		t.Fatalf("refused answer = %q, want the reject option", got)
	}
}

// TestADeniedCommandIsRejected: a configured deny rule refuses the command,
// and Auto does not lift a denial.
func TestADeniedCommandIsRejected(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = []string{"git push"}
	f := newPermitFixture(t, cfg)
	f.auto(t)

	answer := f.permission(t, permissionParams(t, executeCall("c1", "git push --force")))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("a denied command answered %q, want the reject option", got)
	}
	if !hasSystemMessage(f.state, "Marshal's rules refused:") {
		t.Fatalf("no refusal was recorded: %+v", f.state.Messages())
	}
}

// TestADeniedCommandLineIsRefused: Antigravity names the command CommandLine,
// and a configured deny refuses it without asking.
func TestADeniedCommandLineIsRefused(t *testing.T) {
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = []string{"touch b.txt"}
	f := newPermitFixture(t, cfg)
	f.auto(t)

	call := map[string]any{
		"toolCallId": "c1",
		"kind":       "execute",
		"title":      "Run touch b.txt",
		"rawInput": map[string]any{
			"CommandLine":       "touch b.txt",
			"WaitMsBeforeAsync": 5000,
			"toolSummary":       "Run a command",
		},
	}
	answer := f.permission(t, permissionParams(t, call))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("a denied CommandLine answered %q, want the reject option", got)
	}
	if !hasSystemMessage(f.state, "Marshal's rules refused:") {
		t.Fatalf("no refusal was recorded: %+v", f.state.Messages())
	}
}

// TestACallWithNoCommandStillAsks: an execute command the engine cannot read
// raises an approval rather than running unasked.
func TestACallWithNoCommandStillAsks(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "execute",
		"title":      "Run something",
		"rawInput":   map[string]any{"WaitMsBeforeAsync": 5000},
	}))

	pending := f.awaitApproval(t)
	pending.Respond(session.UserApprovalDecision{Approved: true})
	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("approved answer = %q, want allow_once", got)
	}
}

// TestTheStrictestLocationWins: a request with several locations is judged
// once for each, and the strictest decision is the answer.
func TestTheStrictestLocationWins(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	call := map[string]any{
		"toolCallId": "c1",
		"kind":       "edit",
		"title":      "Edit two files",
		"locations": []any{
			map[string]any{"path": filepath.Join(f.dir, "a.go")},
			map[string]any{"path": filepath.Join(t.TempDir(), "elsewhere.go")},
		},
	}
	done := f.goPermission(permissionParams(t, call))

	// The inside location is allowed; the outside one is not, and the outside
	// one is the answer.
	pending := f.awaitApproval(t)
	pending.Respond(session.UserApprovalDecision{Approved: true})

	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("answer = %q, want allow_once", got)
	}
}

// TestAConfirmBecomesAnApproval: the approval is an ordinary one, naming the
// external tool and offering only exact decisions.
func TestAConfirmBecomesAnApproval(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	outside := filepath.Join(t.TempDir(), "elsewhere.go")
	call := editCall("c1", outside)
	call["content"] = []any{map[string]any{
		"type":    "diff",
		"path":    outside,
		"oldText": "one",
		"newText": "two",
	}}
	done := f.goPermission(permissionParams(t, call))

	pending := f.awaitApproval(t)
	if pending.Name != "ext.edit" {
		t.Errorf("approval name = %q, want ext.edit", pending.Name)
	}
	if !pending.ExactCommandApproval {
		t.Error("the approval offers a standing choice")
	}
	if !strings.Contains(pending.Diff, "+++ b/") {
		t.Errorf("approval diff = %q, want the tool call's diff", pending.Diff)
	}
	if pending.Reason == "" {
		t.Error("the approval carries no reason")
	}
	pending.Respond(session.UserApprovalDecision{Approved: false})
	waitResult(t, done)
}

// TestAnApprovalAnswersAllowOnce: an approved request is allowed once.
func TestAnApprovalAnswersAllowOnce(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, editCall("c1", filepath.Join(t.TempDir(), "elsewhere.go"))))

	f.awaitApproval(t).Respond(session.UserApprovalDecision{Approved: true})

	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("approved answer = %q, want allow_once", got)
	}
}

// TestARefusalAnswersRejectOnce: a refusal answers the request's own reject
// option, and says nothing in the transcript about Marshal's rules.
func TestARefusalAnswersRejectOnce(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goPermission(permissionParams(t, editCall("c1", filepath.Join(t.TempDir(), "elsewhere.go"))))

	f.awaitApproval(t).Respond(session.UserApprovalDecision{Approved: false})

	if got := selected(t, waitResult(t, done)); got != optionID("reject_once") {
		t.Fatalf("refused answer = %q, want the reject option", got)
	}
	if hasSystemMessage(f.state, "Marshal's rules refused") {
		t.Fatalf("a user's refusal was recorded as Marshal's: %+v", f.state.Messages())
	}
}

// TestAutoAnswersAConfirm: Auto approves what it would approve for a Marshal
// agent, and never shows the prompt.
func TestAutoAnswersAConfirm(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.auto(t)

	answer := f.permission(t, permissionParams(t, executeCall("c1", "echo 'unclosed")))
	if got := selected(t, answer); got != optionID("allow_once") {
		t.Fatalf("Auto answered a confirm with %q, want allow_once", got)
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("Auto left an approval on screen: %+v", pending)
	}
}

// TestAllowAlwaysIsNeverChosen: a standing answer is Marshal's to keep, so an
// offered allow_always is never the one chosen.
func TestAllowAlwaysIsNeverChosen(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	answer := f.permission(t, permissionParams(t, readCall("c1", filepath.Join(f.dir, "a.go")),
		"allow_always", "allow_once", "reject_once"))
	if got := selected(t, answer); got != optionID("allow_once") {
		t.Fatalf("allow answered %q, want allow_once rather than allow_always", got)
	}

	done := f.goPermission(permissionParams(t,
		editCall("c1", filepath.Join(t.TempDir(), "elsewhere.go")), "allow_always", "allow_once", "reject_once"))
	f.awaitApproval(t).Respond(session.UserApprovalDecision{Approved: true})
	if got := selected(t, waitResult(t, done)); got != optionID("allow_once") {
		t.Fatalf("approved answer = %q, want allow_once rather than allow_always", got)
	}
}

// TestAModeSwitchIsRefused: an agent may not change its own mode, even when it
// offers an allow option and Auto is on.
func TestAModeSwitchIsRefused(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.auto(t)

	answer := f.permission(t, permissionParams(t, map[string]any{
		"toolCallId": "c1",
		"kind":       "switch_mode",
		"title":      "Switch to bypassPermissions",
	}))
	if got := selected(t, answer); got != optionID("reject_once") {
		t.Fatalf("a mode switch answered %q, want the reject option", got)
	}
	if !hasSystemMessage(f.state, "asked to change its mode. Change the session's mode instead.") {
		t.Fatalf("no mode-switch notice was recorded: %+v", f.state.Messages())
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("a mode switch reached an approval: %+v", pending)
	}
}

// TestAnEndedTurnCancelsItsApproval: the end of the turn cancels the prompt
// and answers the agent as cancelled.
func TestAnEndedTurnCancelsItsApproval(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan result, 1)
	go func() {
		answer, err := f.p.permission(ctx, permissionParams(t, editCall("c1", filepath.Join(t.TempDir(), "elsewhere.go"))))
		done <- result{answer: answer, err: err}
	}()

	f.awaitApproval(t)
	cancel()

	if got := outcome(t, waitResult(t, done)); got != "cancelled" {
		t.Fatalf("outcome = %q, want cancelled", got)
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("the approval outlived the turn: %+v", pending)
	}
}

// TestAWithdrawnRequestClearsItsApproval: an agent that withdraws its request
// with $/cancel_request takes its approval off the screen, over a real
// connection.
func TestAWithdrawnRequestClearsItsApproval(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	client, agentEnd := rpc.Pipe()
	c := newConn(client, "Scripted Agent", connHandlers{
		Request: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method == methodRequestPermission {
				return f.p.permission(ctx, params)
			}
			return nil, rpc.Errorf(-32601, "method not found: %s", method)
		},
	})
	t.Cleanup(func() {
		_ = c.close()
		_ = agentEnd.Close()
	})
	frames := bufio.NewReader(agentEnd)
	send := func(frame string) {
		t.Helper()
		if _, err := io.WriteString(agentEnd, frame+"\n"); err != nil {
			t.Fatalf("write frame: %v", err)
		}
	}

	params := permissionParams(t, editCall("c1", filepath.Join(t.TempDir(), "elsewhere.go")))
	send(`{"jsonrpc":"2.0","id":"perm-1","method":"session/request_permission","params":` + string(params) + `}`)

	f.awaitApproval(t)
	send(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{"id":"perm-1"}}`)

	// The approval is gone, and the agent's answer says the request was not
	// answered.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && f.state.PendingApproval() != nil {
		time.Sleep(time.Millisecond)
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("the withdrawn request's approval is still shown: %+v", pending)
	}

	line, err := frames.ReadString('\n')
	if err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	var frame struct {
		ID     string `json:"id"`
		Result struct {
			Outcome struct {
				Outcome string `json:"outcome"`
			} `json:"outcome"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &frame); err != nil {
		t.Fatalf("decode answer %q: %v", line, err)
	}
	if frame.Result.Outcome.Outcome != "cancelled" {
		t.Fatalf("answer = %s, want a cancelled outcome", line)
	}
}

// ── Questions ──────────────────────────────────────────────────────────

// elicitationParams builds one elicitation/create's params.
func elicitationParams(t *testing.T, schema string, message string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"sessionId":       "s1",
		"mode":            "form",
		"message":         message,
		"requestedSchema": json.RawMessage(schema),
	})
	if err != nil {
		t.Fatalf("marshal elicitation params: %v", err)
	}
	return raw
}

// goElicitation answers an elicitation on its own goroutine.
func (f *permitFixture) goElicitation(raw json.RawMessage) <-chan result {
	done := make(chan result, 1)
	go func() {
		answer, err := f.p.elicitation(context.Background(), raw)
		done <- result{answer: answer, err: err}
	}()
	return done
}

// waitElicitation waits for an elicitation's answer.
func waitElicitation(t *testing.T, done <-chan result) elicitationAnswer {
	t.Helper()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("elicitation: %v", got.err)
		}
		answer, ok := got.answer.(elicitationAnswer)
		if !ok {
			t.Fatalf("answer = %#v, want an elicitation answer", got.answer)
		}
		return answer
	case <-time.After(2 * time.Second):
		t.Fatal("elicitation did not return")
		return elicitationAnswer{}
	}
}

// contentString is one content entry as a string.
func contentString(t *testing.T, content map[string]any, key string) string {
	t.Helper()
	value, ok := content[key]
	if !ok {
		t.Fatalf("content has no %q: %+v", key, content)
	}
	s, ok := value.(string)
	if !ok {
		t.Fatalf("content[%q] = %#v, want a string", key, value)
	}
	return s
}

// TestAQuestionIsAskedAndAnswered: one property of a form becomes one
// question, whose answer is the value the option stands for.
func TestAQuestionIsAskedAndAnswered(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"db": {"type": "string", "description": "Which database?", "enum": ["postgres", "mysql"]}
		}
	}`, "Pick a database"))

	question := f.awaitQuestion(t)
	if len(question.Questions) != 1 {
		t.Fatalf("%d questions, want 1", len(question.Questions))
	}
	if got := question.Questions[0].Question; got != "Pick a database" {
		t.Fatalf("question = %q, want the request's message for a single question", got)
	}
	question.Respond([]session.Answer{{Question: "Pick a database", Answer: "postgres"}})

	answer := waitElicitation(t, done)
	if answer.Action != "accept" {
		t.Fatalf("action = %q, want accept", answer.Action)
	}
	if got := contentString(t, answer.Content, "db"); got != "postgres" {
		t.Fatalf("content db = %q, want postgres", got)
	}
}

// TestAMultiQuestionAnswersAnArray: an array of choices is a Multi question,
// and its answer is an array.
func TestAMultiQuestionAnswersAnArray(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"tags": {"type": "array", "description": "Which tags?", "items": {"enum": ["a", "b", "c"]}}
		}
	}`, "Tags"))

	question := f.awaitQuestion(t)
	if !question.Questions[0].Multi {
		t.Fatal("an array of choices was not asked as a Multi question")
	}
	question.Respond([]session.Answer{{Question: "Which tags?", Answer: "a, c"}})

	answer := waitElicitation(t, done)
	values, ok := answer.Content["tags"].([]any)
	if !ok {
		t.Fatalf("content tags = %#v, want an array", answer.Content["tags"])
	}
	if len(values) != 2 || values[0] != "a" || values[1] != "c" {
		t.Fatalf("content tags = %#v, want [a c]", values)
	}
}

// TestQuestionsKeepTheSchemasOrder: the properties are asked in the order the
// schema gave them.
func TestQuestionsKeepTheSchemasOrder(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"first": {"type": "string", "title": "First"},
			"second": {"type": "string", "title": "Second"},
			"third": {"type": "string", "title": "Third"}
		}
	}`, "Three"))

	question := f.awaitQuestion(t)
	want := []string{"First", "Second", "Third"}
	if len(question.Questions) != len(want) {
		t.Fatalf("%d questions, want %d", len(question.Questions), len(want))
	}
	for i, text := range want {
		if got := question.Questions[i].Question; got != text {
			t.Errorf("question %d = %q, want %q", i, got, text)
		}
	}
	question.Respond([]session.Answer{
		{Answer: "one"}, {Answer: "two"}, {Answer: "three"},
	})

	answer := waitElicitation(t, done)
	if answer.Action != "accept" {
		t.Fatalf("action = %q, want accept", answer.Action)
	}
}

// TestACompanionIsNotAsked: the "<key>_custom" property beside "<key>" is
// where free text goes, not a question of its own.
func TestACompanionIsNotAsked(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"choice": {"type": "string", "description": "Which one?", "enum": ["one", "two"]},
			"choice_custom": {"type": "string"}
		}
	}`, "Choose"))

	question := f.awaitQuestion(t)
	if len(question.Questions) != 1 {
		t.Fatalf("%d questions, want 1: the companion must not be asked", len(question.Questions))
	}
	question.Respond([]session.Answer{{Question: "Which one?", Answer: "one"}})

	answer := waitElicitation(t, done)
	if got := contentString(t, answer.Content, "choice"); got != "one" {
		t.Fatalf("content choice = %q, want one", got)
	}
	if _, ok := answer.Content["choice_custom"]; ok {
		t.Fatalf("content carries a companion that was not answered: %+v", answer.Content)
	}
}

// TestFreeTextGoesToTheCompanion: an answer no option covers is sent as the
// companion, and the property itself is left out.
func TestFreeTextGoesToTheCompanion(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"choice": {"type": "string", "description": "Which one?", "enum": ["one", "two"]},
			"choice_custom": {"type": "string"}
		}
	}`, "Choose"))

	question := f.awaitQuestion(t)
	question.Respond([]session.Answer{{Question: "Which one?", Answer: "something else"}})

	answer := waitElicitation(t, done)
	if answer.Action != "accept" {
		t.Fatalf("action = %q, want accept", answer.Action)
	}
	if got := contentString(t, answer.Content, "choice_custom"); got != "something else" {
		t.Fatalf("content choice_custom = %q, want the typed answer", got)
	}
	if _, ok := answer.Content["choice"]; ok {
		t.Fatalf("content carries an option the user did not pick: %+v", answer.Content)
	}
}

// TestAnUnansweredRequiredQuestionDeclines: a required property the user
// skipped declines the whole form.
func TestAnUnansweredRequiredQuestionDeclines(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	done := f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"db": {"type": "string", "description": "Which database?", "enum": ["postgres", "mysql"]}
		},
		"required": ["db"]
	}`, "Pick a database"))

	question := f.awaitQuestion(t)
	question.Respond([]session.Answer{{Question: "Which database?", Answer: session.AnswerUnanswered}})

	if answer := waitElicitation(t, done); answer.Action != "decline" {
		t.Fatalf("action = %q, want decline", answer.Action)
	}
}

// TestAutoDeclinesAQuestion: Auto does not ask.
func TestAutoDeclinesAQuestion(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	f.auto(t)

	answer := waitElicitation(t, f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {"db": {"type": "string", "description": "Which database?", "enum": ["postgres"]}}
	}`, "Pick a database")))
	if answer.Action != "decline" {
		t.Fatalf("action = %q, want decline", answer.Action)
	}
	if pending := f.state.PendingQuestion(); pending != nil {
		t.Fatalf("Auto left a question on screen: %+v", pending)
	}
}

// TestAnAnswerClaimedAsTheTurnEndsIsKept: an answer that claimed the prompt
// just before the turn ended is returned to the agent rather than discarded as
// a cancellation, so the agent hears what the user chose.
//
// The order is the point, and the scheduler decides it: the turn ends first, so
// its cancellation is what wakes the wait, and the answer claims the prompt
// behind it. The wait runs on one thread, so nothing can wake it between the
// two.
func TestAnAnswerClaimedAsTheTurnEndsIsKept(t *testing.T) {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)

	f := newPermitFixture(t, config.Default())
	params := elicitationParams(t, `{
		"type": "object",
		"properties": {
			"db": {"type": "string", "description": "Which database?", "enum": ["postgres", "mysql"]}
		}
	}`, "Pick a database")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan result, 1)
	go func() {
		answer, err := f.p.elicitation(ctx, params)
		done <- result{answer: answer, err: err}
	}()

	// The question is registered before the wait reaches the select its
	// cancellation wakes, so a moment here is what puts it there.
	question := f.awaitQuestion(t)
	time.Sleep(5 * time.Millisecond)

	// The turn ends, and the answer claims the prompt just behind it.
	cancel()
	question.Respond([]session.Answer{{Question: "Pick a database", Answer: "postgres"}})

	answer := waitElicitation(t, done)
	if answer.Action != "accept" {
		t.Fatalf("action = %q, want accept: the answer the prompt had claimed was dropped", answer.Action)
	}
	if got := contentString(t, answer.Content, "db"); got != "postgres" {
		t.Fatalf("content db = %q, want postgres", got)
	}
}

// TestANestedSchemaDeclines: a schema with a nested object is not a form
// Marshal's questions can express.
func TestANestedSchemaDeclines(t *testing.T) {
	f := newPermitFixture(t, config.Default())
	answer := waitElicitation(t, f.goElicitation(elicitationParams(t, `{
		"type": "object",
		"properties": {
			"config": {"type": "object", "properties": {"key": {"type": "string"}}}
		}
	}`, "Configure")))
	if answer.Action != "decline" {
		t.Fatalf("action = %q, want decline", answer.Action)
	}
	if pending := f.state.PendingQuestion(); pending != nil {
		t.Fatalf("a nested schema was asked as a question: %+v", pending)
	}
}

// TestLocationTargetRelativeTraversalAndSymlinkAreExternal: a relative location
// is placed where the tool would resolve it, against the workspace root. A
// path that climbs out with "..", or one that reaches an outside directory
// through a workspace symlink, is outside the workspace; only a location that
// really lands inside it is inside.
func TestLocationTargetRelativeTraversalAndSymlinkAreExternal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks and path separators differ on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	// A link the workspace holds, pointing at a directory that is not in it.
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}

	cases := []struct {
		name string
		path string
		want policy.ShellScope
	}{
		{"a file below the root", "sub/file.go", policy.ShellScopeWorkspace},
		{"the root itself", ".", policy.ShellScopeWorkspace},
		{"one level up", "../outside.txt", policy.ShellScopeExternal},
		{"beyond the workspace", "../../.ssh/authorized_keys", policy.ShellScopeExternal},
		{"through a link out", "escape/outside.txt", policy.ShellScopeExternal},
		{"an absolute path inside", filepath.Join(root, "sub", "file.go"), policy.ShellScopeWorkspace},
		{"an absolute path outside", filepath.Join(outside, "outside.txt"), policy.ShellScopeExternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := locationTarget(tc.path, root, "").Scope; got != tc.want {
				t.Errorf("locationTarget(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}

	// A location that cannot be placed at all stays unknown, which policy
	// treats as outside the workspace rather than assuming the best.
	if got := locationTarget("sub/file.go", "", "").Scope; got != policy.ShellScopeUnknown {
		t.Errorf("locationTarget with no root = %q, want unknown", got)
	}
	if got := locationTarget("", root, "").Scope; got != policy.ShellScopeUnknown {
		t.Errorf("locationTarget with no path = %q, want unknown", got)
	}
}
