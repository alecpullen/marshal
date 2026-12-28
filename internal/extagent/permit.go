package extagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/pathutil"
	"marshal/internal/redact"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// permits answers the agent's permission requests and questions from the
// session's policy and its user.
//
// It carries a policy engine of its own rather than the session's: an external
// agent's call is not one of Marshal's tools, so it is judged against the
// session's rules and configuration through a registry that names only the
// names this file classifies.
type permits struct {
	state *session.State
	now   func() time.Time
	// known is the call as the transcript has described it so far. A request
	// may carry only part of it.
	known func(toolCallID string) (toolCall, bool)
	// allowRead, when set, allows a read Marshal makes itself, without the
	// session's rules or the person: Antigravity reading a tool's description
	// in its own folder.
	allowRead func(toolCall) bool
	// adjustCall, when set, finishes reading the request's call after the
	// known one is folded in: Antigravity names its MCP calls itself.
	adjustCall func(toolCallUpdate, *toolCall)

	auth *policy.Authorizer

	// engine is the policy engine auth evaluates through. A Marshal tool is
	// judged here directly, without the mode's own preauthorization: the tool
	// server decides whether the change runs or asks, and permits.approval
	// answers Auto itself.
	engine *policy.PolicyEngine

	// mu shows one approval at a time: the session has one approval slot, and
	// an agent may ask from more than one goroutine.
	mu sync.Mutex
}

// newPermits builds the answerer for one session's turns. known answers what
// the transcript holds for a tool call, so a partial request is judged on the
// whole call.
func newPermits(state *session.State, now func() time.Time, known func(toolCallID string) (toolCall, bool)) *permits {
	if now == nil {
		now = time.Now
	}
	engine := policy.NewEngine(&state.Config, nil)
	engine.SetConfigSource(state.PolicySnapshot)
	// The registry is always installed. Without it the engine has no risk for
	// any of these names and reads a write as a read, which Ask would allow.
	engine.WithRegistry(permitRegistry())
	return &permits{
		state:  state,
		now:    now,
		known:  known,
		auth:   policy.NewAuthorizer(engine, state.InteractionAuthority()),
		engine: engine,
	}
}

// marshalVerdict judges one Marshal tool by the session's MCP policy and its
// rules alone. It does not let the mode preauthorize the change: in Edit an
// unconfigured tool asks, in Auto permits.approval answers itself, and in Ask
// a change is refused.
func (p *permits) marshalVerdict(tool string, args map[string]any) verdict {
	if p.state.InteractionState().Mode == interaction.ModeAsk {
		return verdict{decision: policy.DecisionDeny, reason: "this tool requires Act"}
	}
	ev, err := p.engine.EvaluateInput(policy.Input{
		ToolName:      marshalStudioToolPrefix + tool,
		Args:          args,
		ActorState:    interaction.State{},
		WorkspaceRoot: p.state.Workspace().ActiveRoot,
	})
	if err != nil {
		return verdict{decision: policy.DecisionConfirm, reason: "the policy could not be read"}
	}
	return verdict{decision: ev.Decision, reason: reasonOf(ev)}
}

// permitRegistry is the risk table a permission request is judged against. The
// names are Marshal's own: an agent's kind is translated to one of them, so the
// policy engine judges it as a tool it knows. Nothing is dispatched through
// this registry — it exists so the engine can read a risk — so every handler
// refuses.
func permitRegistry() *registry.Registry {
	reg := registry.New()
	for _, tool := range []struct {
		name string
		risk registry.RiskLevel
	}{
		{"file.read", registry.RiskReadOnly},
		{"repo.search", registry.RiskReadOnly},
		{"ext.think", registry.RiskReadOnly},
		{"web.fetch", registry.RiskNetwork},
		{"file.write", registry.RiskWorkspaceWrite},
		{"ext.other", registry.RiskWorkspaceWrite},
		{"shell.run", registry.RiskWorkspaceWrite},
	} {
		// A static name, risk and schema: registration cannot fail.
		_ = reg.Register(registry.Tool{
			Name:        tool.name,
			Description: tool.name,
			Schema:      json.RawMessage(`{"type":"object"}`),
			Risk:        tool.risk,
			Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
				return registry.ToolResult{}, errors.New("external agent: nothing is dispatched through the permission registry")
			},
		})
	}
	return reg
}

// permissionOption is one answer a permission request offers.
type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

// permissionRequest is one session/request_permission. Its toolCall is an
// update: every field but the id may be absent, having come in the tool_call
// before it.
type permissionRequest struct {
	SessionID string             `json:"sessionId"`
	ToolCall  toolCallUpdate     `json:"toolCall"`
	Options   []permissionOption `json:"options"`
}

// permissionAnswer is what session/request_permission answers.
type permissionAnswer struct {
	Outcome permissionOutcome `json:"outcome"`
}

// permissionOutcome names the option chosen, or that the request was cancelled.
type permissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId,omitempty"`
}

// permission answers the agent's permission request: Marshal's rules decide,
// and what they leave to the user is an approval.
func (p *permits) permission(ctx context.Context, raw json.RawMessage) (any, error) {
	var req permissionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("session/request_permission: %v", err)
	}
	call := p.call(req.ToolCall)

	// A mode switch is the user's to make in Marshal, never the agent's: it is
	// refused whatever the rules would say, and Auto does not answer it.
	if call.Kind == "switch_mode" {
		p.notice(fmt.Sprintf("%s asked to change its mode. Change the session's mode instead.", callTitle(call)))
		return refusePermission(req.Options), nil
	}

	// A read Marshal makes itself is allowed without asking.
	if p.allowRead != nil && p.allowRead(call) {
		if option, ok := optionOfKind(req.Options, "allow_once"); ok {
			return selectPermission(option), nil
		}
	}

	verdict := p.decide(ctx, call)
	switch verdict.decision {
	case policy.DecisionDeny:
		p.notice(fmt.Sprintf("Marshal's rules refused: %s (%s)", callTitle(call), verdict.reason))
		return refusePermission(req.Options), nil
	case policy.DecisionAllow:
		if option, ok := optionOfKind(req.Options, "allow_once"); ok {
			return selectPermission(option), nil
		}
	}

	// A confirm, or an allow the request offers no allow_once for, is the
	// user's.
	approved, interrupted := p.approval(ctx, call, verdict.reason)
	if interrupted {
		return cancelledPermission(), nil
	}
	if !approved {
		// As a denial, without the system message: the user refused it, not
		// Marshal's rules.
		return refusePermission(req.Options), nil
	}
	if option, ok := optionOfKind(req.Options, "allow_once"); ok {
		return selectPermission(option), nil
	}
	return cancelledPermission(), nil
}

// notice writes a system message into the session, so a refusal is visible in
// the transcript and not only to the agent.
func (p *permits) notice(text string) {
	p.state.AddMessage(session.RoleSystem, redact.Secrets(text), session.ContentTypePlain)
}

// call is the request's tool call over what the transcript knows: a field the
// request gives wins, and one it leaves out is the known one.
func (p *permits) call(u toolCallUpdate) toolCall {
	var call toolCall
	if p.known != nil {
		if known, ok := p.known(u.ToolCallID); ok {
			call = known
		}
	}
	call.ID = u.ToolCallID
	if u.Kind != nil {
		call.Kind = *u.Kind
	}
	if u.Title != nil {
		call.Title = *u.Title
	}
	if u.Locations != nil {
		paths := make([]string, 0, len(u.Locations))
		for _, location := range u.Locations {
			if location.Path != "" {
				paths = append(paths, location.Path)
			}
		}
		call.Paths = paths
	}
	if u.RawInput != nil {
		call.Command = rawInputCommand(u.RawInput)
	}
	if u.Content != nil {
		if _, diff := renderContent(u.Content); diff != "" {
			call.Diff = diff
		}
	}
	if p.adjustCall != nil {
		p.adjustCall(u, &call)
	}
	return call
}

// verdict is the strictest decision a request reached, and why.
type verdict struct {
	decision policy.Decision
	reason   string
}

// decide judges the call and answers the strictest decision its locations
// reached: deny, then confirm, then allow.
func (p *permits) decide(ctx context.Context, call toolCall) verdict {
	strictest := verdict{decision: policy.DecisionAllow}
	for _, c := range p.calls(call) {
		v := p.judge(ctx, c)
		if decisionRank(v.decision) > decisionRank(strictest.decision) {
			strictest = v
		}
	}
	return strictest
}

// judge evaluates one call against the live policy.
func (p *permits) judge(ctx context.Context, call policy.Call) verdict {
	_, ev, err := p.auth.Evaluate(ctx, call)
	if err != nil || unreadable(ev) {
		// A command the analyzer cannot read is a confirm permission makes
		// itself, after the policy: Act without Auto never turns it into an
		// allow, and Ask denies it.
		if p.state.InteractionState().Mode == interaction.ModeAsk {
			return verdict{decision: policy.DecisionDeny, reason: "the command could not be read"}
		}
		return verdict{decision: policy.DecisionConfirm, reason: "the command could not be read"}
	}
	return verdict{decision: ev.Decision, reason: reasonOf(ev)}
}

// calls is the request as the policy engine judges it: one call per location,
// under the name Marshal has for what the agent is doing.
func (p *permits) calls(call toolCall) []policy.Call {
	root := p.state.Workspace().ActiveRoot
	switch call.Kind {
	case "execute":
		if call.Command != "" {
			return []policy.Call{{
				InvocationID: call.ID,
				ToolName:     "shell.run",
				Args:         map[string]any{"command": call.Command},
				// An agent's shell may have changed directory since, which
				// Marshal cannot see: it is read as if it runs at the root.
				Shell: &registry.CommandFacts{
					Command:       call.Command,
					Dir:           root,
					WorkspaceRoot: root,
					HomeDir:       p.state.HomeDir(),
					ScratchRoots:  []string{os.TempDir()},
					Env:           agentShellEnv(),
				},
			}}
		}
		return []policy.Call{unseenCall(call.ID)}
	case "read":
		return p.locations(call, root, "file.read")
	case "search":
		return []policy.Call{{InvocationID: call.ID, ToolName: "repo.search"}}
	case "edit", "delete", "move":
		if len(call.Paths) > 0 {
			return p.locations(call, root, "file.write")
		}
		return []policy.Call{unseenCall(call.ID)}
	case "fetch":
		return []policy.Call{{InvocationID: call.ID, ToolName: "web.fetch"}}
	case "think":
		return []policy.Call{{InvocationID: call.ID, ToolName: "ext.think"}}
	}
	// A kind this engine does not know is something Marshal cannot see the
	// shape of, or its target: D4 treats it as outside the workspace, so Act
	// never allows it without the user.
	return []policy.Call{unseenCall(call.ID)}
}

// unseenCall is an operation whose subject Marshal cannot see. Its one target
// is of unknown scope, so Act does not allow it silently.
func unseenCall(id string) policy.Call {
	return policy.Call{
		InvocationID: id,
		ToolName:     "ext.other",
		Targets:      []policy.ShellTarget{{Scope: policy.ShellScopeUnknown}},
	}
}

// locations is one call per place the call acts on.
func (p *permits) locations(call toolCall, root, toolName string) []policy.Call {
	paths := call.Paths
	if len(paths) == 0 {
		// A located kind with no location still gets judged, rather than
		// skipped: there is nothing to be strict about otherwise.
		paths = []string{""}
	}
	calls := make([]policy.Call, 0, len(paths))
	for _, path := range paths {
		calls = append(calls, policy.Call{
			InvocationID: call.ID,
			ToolName:     toolName,
			Args:         map[string]any{"path": path},
			Targets:      []policy.ShellTarget{locationTarget(path, root, p.state.HomeDir())},
		})
	}
	return calls
}

// agentShellEnv is what the analyzer may know of an agent's shell: its
// temporary directory, which the agent is started with (inheritedEnv). Without
// it, "$TMPDIR/base" is a place Marshal cannot name, and work in the agent's own
// folder asks the user.
func agentShellEnv() map[string]string {
	if tmp := os.Getenv("TMPDIR"); tmp != "" {
		return map[string]string{"TMPDIR": tmp}
	}
	return nil
}

// locationTarget places one location the way policy places a write target: a
// relative path is joined to the workspace root the tool would resolve it
// against, and both sides are then resolved and compared. The join is what
// makes the comparison meaningful for a relative path — taking a relative
// location as inside the workspace by construction would let "../../.ssh/…"
// out of the workspace without ever passing the outside-workspace gate. A
// location that cannot be placed is unknown, and policy treats that as outside
// the workspace rather than assuming the best.
//
// A location in the agent's own temporary directory is scratch, as it is for
// the agent's shell. With no home directory to keep out of it, nothing is.
func locationTarget(path, root, home string) policy.ShellTarget {
	target := policy.ShellTarget{Path: path}
	if path == "" || root == "" {
		target.Scope = policy.ShellScopeUnknown
		return target
	}
	candidate := path
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	resolved, err := pathutil.ResolveAbsolute(candidate)
	if err != nil {
		resolved = filepath.Clean(candidate)
	}
	resolvedRoot, rerr := pathutil.ResolveAbsolute(root)
	if rerr != nil {
		resolvedRoot = filepath.Clean(root)
	}
	rel, relErr := filepath.Rel(resolvedRoot, resolved)
	if relErr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
		target.Scope = policy.ShellScopeWorkspace
		return target
	}
	target.Scope = policy.ShellScopeExternal
	if home != "" && policy.InScratch(candidate, home, []string{os.TempDir()}) {
		target.Scope = policy.ShellScopeScratch
	}
	return target
}

// decisionRank orders the decisions by strictness.
func decisionRank(d policy.Decision) int {
	switch d {
	case policy.DecisionDeny:
		return 3
	case policy.DecisionConfirm:
		return 2
	default:
		return 1
	}
}

// unreadable reports an evaluation of a command the analyzer could not read.
func unreadable(ev policy.Evaluation) bool {
	for _, reason := range ev.Reasons {
		if reason.Code == policy.ReasonUnknownPayload {
			return true
		}
	}
	return false
}

// reasonOf is the evaluation's reasons as one sentence.
func reasonOf(ev policy.Evaluation) string {
	seen := map[string]bool{}
	parts := make([]string, 0, len(ev.Reasons))
	for _, reason := range ev.Reasons {
		if reason.Message == "" || seen[reason.Message] {
			continue
		}
		seen[reason.Message] = true
		parts = append(parts, reason.Message)
	}
	if len(parts) == 0 {
		return "no reason given"
	}
	return strings.Join(parts, "; ")
}

// callTitle is how a refusal or an approval names the call: what the agent
// titled it, else what it runs, else the name Marshal has for its kind.
func callTitle(call toolCall) string {
	for _, candidate := range []string{call.Title, call.Command} {
		if strings.TrimSpace(candidate) != "" {
			return redact.Secrets(candidate)
		}
	}
	return extToolName(call.Kind)
}

// approvalArgs is the small object the approval panel shows, never the agent's
// rawInput as it came.
func approvalArgs(call toolCall) string {
	args := struct {
		Title   string `json:"title,omitempty"`
		Path    string `json:"path,omitempty"`
		Command string `json:"command,omitempty"`
	}{
		Title:   redact.Secrets(call.Title),
		Path:    redact.Secrets(firstPath(call)),
		Command: redact.Secrets(call.Command),
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// firstPath is the call's first location.
func firstPath(call toolCall) string {
	if len(call.Paths) == 0 {
		return ""
	}
	return call.Paths[0]
}

// approval shows the request as an ordinary approval and waits for the user's
// answer. interrupted reports that the turn ended before it was answered.
//
// The wait is the agent runner's approval loop (internal/agent/requests.go):
// Auto approves, an edited command counts as a refusal, and the end of ctx
// cancels the prompt. The loop is written here rather than called because
// permits has no runner and must not reach into another package's unexported
// wait.
func (p *permits) approval(ctx context.Context, call toolCall, reason string) (approved, interrupted bool) {
	command := strings.TrimSpace(call.Command)
	if command == "" {
		command = callTitle(call)
	}
	return p.approvalCard(ctx, extToolName(call.Kind), approvalArgs(call), command, string(permitRisk(call.Kind)), call.Diff, reason)
}

// approvalCard is the approval itself: one card named by name, showing args
// and command, under the given risk and reason. It is the loop permits runs
// for the agent's own calls and for a Marshal tool the session's rules leave to
// the person.
func (p *permits) approvalCard(ctx context.Context, name, args, command, risk, diff, reason string) (approved, interrupted bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	tc := &session.PendingToolCall{
		ID:      fmt.Sprintf("ext_%d", p.now().UnixNano()),
		Name:    name,
		Args:    args,
		Command: command,
		Risk:    risk,
		Reason:  reason,
		Diff:    diff,
		// A standing choice would be Marshal's to keep, and the external tool
		// is not one its rules name.
		ExactCommandApproval: true,
		ResponseChan:         make(chan session.UserApprovalDecision, 1),
	}
	key, err := p.state.RegisterApproval(ctx, tc)
	if err != nil {
		// The slot is occupied, or the operation was already interrupted.
		// Either way the agent is answered as cancelled rather than told it
		// may proceed.
		return false, true
	}
	defer p.state.ClearPrompt(key)

	p.state.SetActivity(session.Activity{
		Kind:      session.ActivityApproval,
		Label:     "waiting for approval: " + firstLineText(command),
		StartedAt: p.now(),
	})
	defer p.state.SetActivity(session.Activity{Kind: session.ActivityIdle})

	for {
		changed := p.state.InteractionChanged()
		if p.state.InteractionState().Auto {
			_, _ = p.state.ResolveApproval(key, session.UserApprovalDecision{Approved: true}, nil)
		}
		select {
		case decision := <-tc.ResponseChan:
			return answered(decision)
		case <-ctx.Done():
			p.state.CancelPrompt(key, ctx.Err())
			if p.state.PromptCause(key) == nil {
				// An answer claimed the request just before this
				// cancellation: honor it rather than discarding a grant the
				// session already acknowledged.
				select {
				case decision := <-tc.ResponseChan:
					return answered(decision)
				default:
				}
			}
			return false, true
		case <-changed:
		}
	}
}

// answered reads one approval decision.
func answered(decision session.UserApprovalDecision) (approved, interrupted bool) {
	if decision.Canceled {
		return false, true
	}
	if decision.Edited != "" {
		// The user changed the command, and this engine can only run what the
		// agent asked: an edit is a refusal.
		return false, false
	}
	return decision.Approved, false
}

// permitRisk is the risk the approval shows for a call of this kind.
func permitRisk(kind string) registry.RiskLevel {
	switch kind {
	case "read", "search", "think":
		return registry.RiskReadOnly
	case "fetch":
		return registry.RiskNetwork
	}
	return registry.RiskWorkspaceWrite
}

// selectPermission is the answer that picks the option.
func selectPermission(option permissionOption) permissionAnswer {
	return permissionAnswer{Outcome: permissionOutcome{Outcome: "selected", OptionID: option.OptionID}}
}

// cancelledPermission is the answer that names no option.
func cancelledPermission() permissionAnswer {
	return permissionAnswer{Outcome: permissionOutcome{Outcome: "cancelled"}}
}

// refusePermission is a refusal: the request's own reject option, else a
// cancelled outcome. Only an option the request offered is ever answered with.
func refusePermission(options []permissionOption) permissionAnswer {
	for _, kind := range []string{"reject_once", "reject_always"} {
		if option, ok := optionOfKind(options, kind); ok {
			return selectPermission(option)
		}
	}
	return cancelledPermission()
}

// optionOfKind is the first option of that kind the request offered.
func optionOfKind(options []permissionOption, kind string) (permissionOption, bool) {
	for _, option := range options {
		if option.Kind == kind {
			return option, true
		}
	}
	return permissionOption{}, false
}

// ── Questions ──────────────────────────────────────────────────────────

// elicitationRequest is one elicitation/create.
type elicitationRequest struct {
	SessionID       string          `json:"sessionId"`
	Mode            string          `json:"mode"`
	Message         string          `json:"message"`
	URL             string          `json:"url"`
	RequestedSchema json.RawMessage `json:"requestedSchema"`
}

// elicitationAnswer is what elicitation/create answers.
type elicitationAnswer struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

// elicitation declines, accepts with content, or is cancelled.
func elicitationDecline() elicitationAnswer { return elicitationAnswer{Action: "decline"} }
func elicitationCancel() elicitationAnswer  { return elicitationAnswer{Action: "cancel"} }

// elicitation asks the user the agent's form questions.
func (p *permits) elicitation(ctx context.Context, raw json.RawMessage) (any, error) {
	var req elicitationRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return elicitationDecline(), nil
	}
	// Auto answers every question the same way the runner's does: it does not
	// ask, it declines.
	if p.state.InteractionState().Auto {
		return elicitationDecline(), nil
	}
	// A url elicitation is not a form, and Marshal opens no page for an agent.
	if req.URL != "" || (req.Mode != "" && req.Mode != "form") {
		return elicitationDecline(), nil
	}
	form, ok := decodeForm(req.RequestedSchema)
	if !ok {
		// A schema with a nested object is not a form of choices and fields.
		return elicitationDecline(), nil
	}

	questions, fields := form.questions(req.Message)
	if len(questions) == 0 {
		return elicitationDecline(), nil
	}
	answers, err := p.questions(ctx, questions)
	if err != nil {
		if ctx.Err() != nil {
			return elicitationCancel(), nil
		}
		// Any other end — Auto turned on mid-wait, or a superseded prompt — is
		// a question the user did not answer.
		return elicitationDecline(), nil
	}
	content, ok := form.content(fields, answers)
	if !ok {
		return elicitationDecline(), nil
	}
	return elicitationAnswer{Action: "accept", Content: content}, nil
}

// questions asks the user, and waits the way the agent runner's question loop
// does: the end of ctx cancels the prompt, and a prompt the session settles
// for another reason is no answer.
func (p *permits) questions(ctx context.Context, questions []session.Question) ([]session.Answer, error) {
	q := &session.PendingQuestion{
		Questions:    questions,
		ResponseChan: make(chan []session.Answer, 1),
	}
	key, err := p.state.RegisterQuestion(ctx, q)
	if err != nil {
		return nil, err
	}
	defer p.state.ClearPrompt(key)

	p.state.SetActivity(session.Activity{
		Kind:      session.ActivityQuestion,
		Label:     "waiting for your answer",
		StartedAt: p.now(),
	})
	defer p.state.SetActivity(session.Activity{Kind: session.ActivityIdle})

	for {
		changed := p.state.InteractionChanged()
		if p.state.InteractionState().Auto {
			p.state.CancelPrompt(key, interaction.ErrQuestionsDisabled)
		}
		select {
		case answers := <-q.ResponseChan:
			if cause := p.state.PromptCause(key); cause != nil {
				return nil, cause
			}
			return answers, nil
		case <-ctx.Done():
			p.state.CancelPrompt(key, ctx.Err())
			if cause := p.state.PromptCause(key); cause != nil {
				return nil, cause
			}
			// The answer claimed the prompt just before the turn ended: return
			// it rather than discarding what the session already recorded.
			select {
			case answers := <-q.ResponseChan:
				return answers, nil
			default:
			}
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

// schemaProperty is one property of a form elicitation's requested schema.
type schemaProperty struct {
	Type        string                     `json:"type"`
	Title       string                     `json:"title"`
	Description string                     `json:"description"`
	Enum        []json.RawMessage          `json:"enum"`
	OneOf       []schemaChoice             `json:"oneOf"`
	AnyOf       []schemaChoice             `json:"anyOf"`
	Items       *schemaProperty            `json:"items"`
	Properties  map[string]json.RawMessage `json:"properties"`
}

// schemaChoice is one const-and-title choice of a oneOf or anyOf.
type schemaChoice struct {
	Const       json.RawMessage `json:"const"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
}

// nested reports a schema that is not a flat form: an object anywhere in it is
// one Marshal's questions cannot express.
func (s schemaProperty) nested() bool {
	if s.Type == "object" || len(s.Properties) > 0 {
		return true
	}
	return s.Items != nil && s.Items.nested()
}

// formProperty is one property of a form, in the schema's own order.
type formProperty struct {
	name        string
	schema      schemaProperty
	required    bool
	companion   string // the "<key>_custom" property beside it, if any
	isCompanion bool
}

// form is one elicitation's requested schema.
type form struct {
	properties []formProperty
	required   []string
}

// decodeForm reads the requested schema, keeping its properties in the order
// they arrived: a Go map would lose it, so the object is walked with a token
// reader. ok is false for a schema with a nested object, or one that does not
// read as a flat object.
func decodeForm(raw json.RawMessage) (*form, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	open, err := dec.Token()
	if err != nil || open != json.Delim('{') {
		return nil, false
	}

	f := &form{}
	for dec.More() {
		keyToken, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, _ := keyToken.(string)
		switch key {
		case "properties":
			open, err := dec.Token()
			if err != nil || open != json.Delim('{') {
				return nil, false
			}
			for dec.More() {
				nameToken, err := dec.Token()
				if err != nil {
					return nil, false
				}
				name, _ := nameToken.(string)
				var property schemaProperty
				if err := dec.Decode(&property); err != nil {
					return nil, false
				}
				if property.nested() {
					return nil, false
				}
				f.properties = append(f.properties, formProperty{name: name, schema: property})
			}
			if _, err := dec.Token(); err != nil {
				return nil, false
			}
		case "required":
			if err := dec.Decode(&f.required); err != nil {
				return nil, false
			}
		default:
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return nil, false
			}
		}
	}
	f.markRequired()
	f.markCompanions()
	return f, true
}

// markRequired flags the properties the schema requires.
func (f *form) markRequired() {
	for _, name := range f.required {
		for i := range f.properties {
			if f.properties[i].name == name {
				f.properties[i].required = true
			}
		}
	}
}

// markCompanions finds the "<key>_custom" property beside a "<key>": it is
// where the agent takes free text for <key>, so it is answered rather than
// asked.
func (f *form) markCompanions() {
	index := make(map[string]int, len(f.properties))
	for i, property := range f.properties {
		index[property.name] = i
	}
	for i := range f.properties {
		name := f.properties[i].name
		if !strings.HasSuffix(name, "_custom") {
			continue
		}
		base := strings.TrimSuffix(name, "_custom")
		bi, ok := index[base]
		if !ok || bi == i {
			continue
		}
		f.properties[bi].companion = name
		f.properties[i].isCompanion = true
	}
}

// formQuestion is one question asked of the user, and what its answer means.
type formQuestion struct {
	name      string
	companion string
	multi     bool
	number    bool
	options   []formOption
}

// formOption is one selectable answer, with the value it stands for.
type formOption struct {
	label       string
	description string
	value       any
}

// valueOf is the value the option with this label stands for.
func (q formQuestion) valueOf(label string) (any, bool) {
	for _, option := range q.options {
		if option.label == label {
			return option.value, true
		}
	}
	return nil, false
}

// labels are the question's option labels.
func (q formQuestion) labels() []string {
	labels := make([]string, 0, len(q.options))
	for _, option := range q.options {
		labels = append(labels, option.label)
	}
	return labels
}

// questions turns the form into questions, one per property in the schema's
// own order, and the fields their answers fill.
func (f *form) questions(message string) ([]session.Question, []formQuestion) {
	var questions []session.Question
	var fields []formQuestion
	for _, property := range f.properties {
		if property.isCompanion {
			continue
		}
		text := property.schema.Description
		if text == "" {
			text = property.schema.Title
		}
		if text == "" {
			text = property.name
		}
		q := session.Question{Question: text}
		field := formQuestion{name: property.name, companion: property.companion}

		switch {
		case property.schema.Type == "boolean":
			q.Options = []session.QuestionOption{
				{Label: "Yes"},
				{Label: "No"},
			}
			field.options = []formOption{
				{label: "Yes", value: true},
				{label: "No", value: false},
			}
		case len(property.schema.Enum) > 0:
			field.options = enumOptions(property.schema.Enum)
		case len(property.schema.OneOf) > 0:
			field.options = choiceOptions(property.schema.OneOf)
		case property.schema.Type == "array" && property.schema.Items != nil:
			items := property.schema.Items
			switch {
			case len(items.Enum) > 0:
				field.options = enumOptions(items.Enum)
			case len(items.AnyOf) > 0:
				field.options = choiceOptions(items.AnyOf)
			case len(items.OneOf) > 0:
				field.options = choiceOptions(items.OneOf)
			}
			field.multi = len(field.options) > 0
		case property.schema.Type == "number" || property.schema.Type == "integer":
			field.number = true
		}

		for _, option := range field.options {
			q.Options = append(q.Options, session.QuestionOption{Label: option.label, Description: option.description})
		}
		q.Multi = field.multi

		questions = append(questions, q)
		fields = append(fields, field)
	}
	if len(questions) == 1 && strings.TrimSpace(message) != "" {
		// One property: the request's message is what the agent is asking.
		questions[0].Question = message
	}
	return questions, fields
}

// enumOptions turns one enum into options, each labelled by its value.
func enumOptions(values []json.RawMessage) []formOption {
	options := make([]formOption, 0, len(values))
	for _, raw := range values {
		options = append(options, formOption{label: valueLabel(raw), value: decodeValue(raw)})
	}
	return options
}

// choiceOptions turns a oneOf or anyOf into options, labelled by their titles.
func choiceOptions(choices []schemaChoice) []formOption {
	options := make([]formOption, 0, len(choices))
	for _, choice := range choices {
		label := choice.Title
		if label == "" {
			label = valueLabel(choice.Const)
		}
		options = append(options, formOption{
			label:       label,
			description: choice.Description,
			value:       decodeValue(choice.Const),
		})
	}
	return options
}

// valueLabel is a const or enum value as a label: a string as itself, anything
// else as the JSON it is written as.
func valueLabel(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

// decodeValue is a const or enum value as the content sends it back.
func decodeValue(raw json.RawMessage) any {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return strings.TrimSpace(string(raw))
	}
	return value
}

// content turns the answers into the content an accept sends. ok is false when
// every property was left out, or one the schema required was.
func (f *form) content(fields []formQuestion, answers []session.Answer) (map[string]any, bool) {
	content := map[string]any{}
	answered := map[string]bool{}
	for i, field := range fields {
		answer := ""
		if i < len(answers) {
			answer = answers[i].Answer
		}
		if answer == "" || answer == session.AnswerUnanswered {
			continue
		}
		switch {
		case field.multi:
			picked, rest := splitLabels(answer, field.labels())
			values := make([]any, 0, len(picked))
			for _, label := range picked {
				if value, ok := field.valueOf(label); ok {
					values = append(values, value)
				}
			}
			if len(values) > 0 {
				content[field.name] = values
				answered[field.name] = true
			}
			if rest != "" && field.companion != "" {
				content[field.companion] = rest
				answered[field.companion] = true
			}
		case len(field.options) > 0:
			if value, ok := field.valueOf(answer); ok {
				content[field.name] = value
				answered[field.name] = true
			} else if field.companion != "" {
				// The user typed an answer of their own, and the agent reads it
				// from the companion field.
				content[field.companion] = answer
				answered[field.companion] = true
			}
		case field.number:
			if value, ok := parseNumber(answer); ok {
				content[field.name] = value
				answered[field.name] = true
			}
		default:
			content[field.name] = answer
			answered[field.name] = true
		}
	}

	if len(content) == 0 {
		return nil, false
	}
	if !f.requiredAnswered(answered) {
		return nil, false
	}
	return content, true
}

// requiredAnswered reports whether every required property was answered, its
// companion standing in for it when the user typed their own answer.
func (f *form) requiredAnswered(answered map[string]bool) bool {
	companionOf := map[string]string{}
	baseOf := map[string]string{}
	for _, property := range f.properties {
		if property.companion != "" {
			companionOf[property.name] = property.companion
		}
		if property.isCompanion {
			baseOf[property.name] = strings.TrimSuffix(property.name, "_custom")
		}
	}
	for _, name := range f.required {
		if answered[name] {
			continue
		}
		if companion := companionOf[name]; companion != "" && answered[companion] {
			continue
		}
		if base := baseOf[name]; base != "" && answered[base] {
			continue
		}
		return false
	}
	return true
}

// splitLabels splits a Multi answer into the option labels it names and the
// rest, the text of an answer no option covers. The answer is the chosen
// labels joined by ", " (internal/app/tui/question.go), so a label is matched
// longest-first at each position: one that holds a comma survives.
func splitLabels(answer string, labels []string) (picked []string, rest string) {
	remaining := answer
	var unmatched []string
	for len(remaining) > 0 {
		if strings.HasPrefix(remaining, ", ") {
			remaining = remaining[2:]
			continue
		}
		best := ""
		for _, label := range labels {
			if label == "" || len(label) <= len(best) || !strings.HasPrefix(remaining, label) {
				continue
			}
			after := remaining[len(label):]
			if after != "" && !strings.HasPrefix(after, ", ") {
				continue
			}
			best = label
		}
		if best == "" {
			next := strings.Index(remaining, ", ")
			if next < 0 {
				unmatched = append(unmatched, remaining)
				break
			}
			unmatched = append(unmatched, remaining[:next])
			remaining = remaining[next:]
			continue
		}
		picked = append(picked, best)
		remaining = remaining[len(best):]
	}
	return picked, strings.Join(unmatched, ", ")
}

// parseNumber reads a number or an integer answer.
func parseNumber(answer string) (any, bool) {
	answer = strings.TrimSpace(answer)
	if n, err := strconv.ParseInt(answer, 10, 64); err == nil {
		return n, true
	}
	if f, err := strconv.ParseFloat(answer, 64); err == nil {
		return f, true
	}
	return nil, false
}
