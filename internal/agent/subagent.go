package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/subagentwork"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
	"marshal/internal/watch/watchctx"
	"marshal/internal/worktree"
)

// acquireChildWorkspaceUse takes the shared root-use lease a child holds for its
// whole model lifetime: an owned-child lifecycle mutation at the child's root
// must see a live child even between its tool calls, and because the lease is
// published per repository and root, a shared-mode child in another runtime is
// covered by exactly the same record.
//
// A child with no recorded repository (an explicit non-git fixture) acquires
// nothing: there is no cross-process participant to coordinate with.
func acquireChildWorkspaceUse(ctx context.Context, record subagentwork.Record, executionID string) (*worktree.UseLease, error) {
	repository := strings.TrimSpace(record.Binding.Repository)
	root := strings.TrimSpace(record.Binding.Root)
	if repository == "" || root == "" {
		return nil, nil
	}
	return worktree.AcquireWorkspaceUse(ctx, repository, root, worktree.UseIdentity{
		OwnerSessionID: record.OwnerSessionID,
		ActorID:        record.TaskKey,
		ExecutionID:    executionID,
		Kind:           worktree.UseKindChild,
	})
}

// ownedExecutionControl is the ExecutionControl a synthetic child owns when it
// has a stop group of its own rather than inheriting a parent operation's: an
// agent.run child, a review/pipeline worker whose commands belong to that one
// child. It never touches a parent's registration, so a targeted child stop
// cannot stop the parent's work and a parent turn stop cannot stop the child's
// (the child outlives its parent's turn by design).
type ownedExecutionControl struct {
	stop *session.TurnStopToken
}

func (c ownedExecutionControl) BeginOperation(string) (*session.TurnStopToken, bool) {
	return c.stop, true
}

func (c ownedExecutionControl) StopOperation(token *session.TurnStopToken, cause string) ([]string, error) {
	return token.Stop(cause)
}

// ReleaseOperation reports false on purpose: a child's group is released by the
// child's own completion path (ClearSubagentStopGroup), not by each turn inside
// it, so a later turn of the same child still has a stop target.
func (c ownedExecutionControl) ReleaseOperation(*session.TurnStopToken) bool { return false }

func (c ownedExecutionControl) StopExecution(executionID, cause string) error {
	return c.stop.StopTarget(executionID, cause)
}

// SubagentRequest carries the caller's explicit choices for one agent.run
// child. Agent is "" for an ad-hoc subtask or the name of a configured
// custom agent. Model is an optional "provider/model" pair; "" means use
// the default model selection (the factory's captured base model / the
// named agent's own preset).
//
// Role requests model resolution through the profile's binding for this
// role. It applies only when Model and Agent are both empty, and only
// when the role is explicitly bound in the active profile
// (router.ResolveRoleIfBound); otherwise the default model is used.
// Temperature and Thinking are ad-hoc sampling overrides for the child;
// nil/"" inherit route resolution.
type SubagentRequest struct {
	Agent string
	Model string
	Role  routing.AgentRole
	// Temperature optionally overrides the child's sampling temperature
	// (ad-hoc agent.run parameter). Nil inherits route resolution.
	Temperature *float64
	// Thinking optionally overrides the child's reasoning effort
	// (ad-hoc agent.run parameter). "" inherits route resolution.
	Thinking string
	// System requests system access for the child (ad-hoc agent.run
	// parameter). It is honored only when the parent session already has
	// system access: the factory ANDs the two, so a child can never widen
	// its own scope.
	System bool
	// ActorID is the child's end-gate WorkID: the identity the child's tool
	// writes are attributed to in the session's write ledger.
	ActorID string
	// ActorLabel is the human writer name shown alongside ActorID.
	ActorLabel string
	// TaskKey is the stable identity of this child's owned work, allocated by
	// the dispatcher before the workspace exists. It is opaque: nothing parses
	// it, and it keys the child's workspace record and its isolated ledger.
	TaskKey string
	// Binding is the workspace this child is bound to. The factory never
	// re-derives it from the parent's current workspace, so a later parent
	// rebind cannot retarget a running child. Mode decides whether the child
	// shares the captured checkout or owns an isolated worktree.
	Binding subagentwork.Binding
	// Target is the parent checkout and branch this child's work is destined
	// for. It is recorded with the child's evidence so a later integration
	// names the same target the dispatch captured.
	Target subagentwork.Target
}

// SubagentModelPreview describes what model a subagent will use before it
// runs, so the handler can ask for user consent when the cost differs from
// the parent's model. PricingKnown says whether Pricing is a stated rate at
// all: an unpriced model (no override, no built-in entry) must not be read as
// free, so the resolver reports knownness beside the rates.
type SubagentModelPreview struct {
	Model        string
	Provider     string
	Pricing      pricing.ModelPricing
	PricingKnown bool
}

// SubagentModelResolver resolves the model a SubagentRequest would use
// without building a full child runner. Returns the resolved model name,
// provider name, and pricing rates. When the request uses the parent's
// default model (no explicit model, no bound role, no named agent), the
// returned preview matches the parent's model.
type SubagentModelResolver func(req SubagentRequest) (SubagentModelPreview, error)

// SubagentRunnerFactory builds a fresh Runner bound to a fresh child
// session state. The factory deliberately does NOT take the prompt as an
// argument: the caller (agent.run) constructs the runner with the parent's
// provider, session config, and shared policy engine, and then passes the
// prompt to RunTask on the returned runner. This keeps the per-session
// construction (provider resolution, route, registry view sizing, role
// binding) in one place while leaving the prompt fetching/decoding to the
// tool handler.
type SubagentRunnerFactory func(req SubagentRequest) (*Runner, *session.State, error)

// runSubagentChild is the default runner runtime the agent.run tool uses to
// execute a child runner. It is a small wrapper around RunTask that returns
// the task summary and any salvage reason for tool-result rendering; tests
// inject a stub via SubagentOptionWithExec to avoid spinning a real provider.
func runSubagentChild(ctx context.Context, child *Runner, prompt string) (summary, salvagedReason string, err error) {
	if child == nil {
		return "", "", errors.New("agent.run: child runner is nil")
	}
	if prompt == "" {
		return "", "", errors.New("agent.run: prompt is required")
	}
	// RunTask can return a task alongside an error: a child that wrote its
	// final answer and then failed (a turn-end hook, a cancel) still has a
	// report, and the parent should see it next to the failure.
	task, err := child.RunTask(ctx, prompt)
	if task == nil {
		return "", "", err
	}
	return task.Summary, task.SalvagedReason, err
}

// subagentReportImages takes the child's most recent image-bearing tool
// result and labels every ref with the child that produced it, so the parent
// reads "snapshotter: screenshot of /tmp/ui.png" rather than an unattributed
// picture in the middle of its own conversation.
//
// The name is the one the parent's transcript already uses for this child —
// its description — falling back to the named custom agent when no
// description was given. A ref that carries no label of its own is labelled
// with the name alone.
func subagentReportImages(args agentRunArgs, child *Runner) []schema.ImageRef {
	if child == nil {
		return nil
	}
	refs := child.TakeToolImages()
	if len(refs) == 0 {
		return nil
	}
	name := args.Description
	if name == "" {
		name = args.Agent
	}
	// Copy before relabelling: the refs are the child's, and the report must
	// not rewrite what the child's own transcript recorded.
	out := make([]schema.ImageRef, len(refs))
	copy(out, refs)
	if name == "" {
		return out
	}
	for i := range out {
		if out[i].Label == "" {
			out[i].Label = name
			continue
		}
		out[i].Label = name + ": " + out[i].Label
	}
	return out
}

// SubtaskScopeView returns a registry view for a subtask child. It excludes
// the background-work family (agent.run, agent.await, agent.kill, agent.steer
// — a subtask's own session has no subagents to wait on, peek at, cancel, or
// steer), deferred tools (MCP tools above the disclosure threshold and
// low-use native tools — the child should not auto-load arbitrary tool
// surfaces during an ad-hoc task), and question.ask (a subtask runs in its
// own orphaned child session.State that no ACP client or TUI ever sees —
// there is no live user who could answer a question, so the call would block
// forever).
//
// It also excludes the tools that would let a child escape the workspace its
// dispatcher bound it to: mode.request and tools.select widen a child's own
// surface, workspace.worktree and workspace.finish rebind a checkout or merge
// it (the parent owns integration), and shell.sudo is privileged execution. A
// child asks its parent; it never re-targets itself.
//
// agent.integrate and agent.discard belong to the same rule for the same
// reason: they mutate work the PARENT owns on behalf of the parent's review, and
// a child acting on a sibling's task key would integrate or destroy work it
// never reviewed. A child reports; the parent decides.
//
// All other tools are visible so the child can perform implementation work;
// their own Risk levels and the shared policy engine still gate approval for
// writes, commands, and destructive tools. The list lives HERE and nowhere
// else: the app applies this one view to the fully assembled child registry,
// so native registration and inherited session tools are filtered by the same
// rule and no second, narrower copy of the exclusion set can drift.
func SubtaskScopeView(src *registry.Registry) *registry.Registry {
	view := registry.New()
	for _, tool := range src.List() {
		if tool.Deferred {
			continue
		}
		switch tool.Name {
		case "agent.run", "agent.await", "agent.kill", "agent.steer", "question.ask",
			subagentIntegrateTool, subagentDiscardTool,
			"mode.request", "tools.select",
			"workspace.worktree", "workspace.finish",
			"shell.sudo":
			continue
		}
		_ = view.Register(tool)
	}
	return view
}

// SubagentOption configures NewSubagentTool in tests.
type SubagentOption func(*subagentToolConfig)

type subagentToolConfig struct {
	exec           func(ctx context.Context, child *Runner, prompt string) (summary, salvagedReason string, err error)
	resolver       SubagentModelResolver
	parentModel    string
	parentProvider string
	parentPricing  pricing.ModelPricing
	// parentPricingKnown records whether parentPricing is a stated rate
	// (pricing.Known). An unpriced parent model must not be read as free:
	// zero plus unknown says nothing about cost, and the consent gate stays
	// quiet rather than inventing a paid-model upgrade.
	parentPricingKnown bool

	// consentMu serializes model-consent approvals. State.PendingApproval
	// is a single slot; two concurrent agent.run calls that both need
	// consent would overwrite each other and strand the first caller's
	// ResponseChan. The tool handler is shared across the parent runner's
	// parallel batch, so the mutex lives on the config (not the handler).
	consentMu sync.Mutex

	// workspaces is the owned-workspace half of this build: the conversation's
	// one allocation/observation service and the backend's own linked-worktree
	// capability. Unwired builds keep the pre-cutover captured-checkout binding.
	workspaces subagentWorkspaceConfig
}

// WithSubagentExec overrides the default child runner executor. Used in
// tests so the suite does not need a live provider/model stub.
func WithSubagentExec(exec func(ctx context.Context, child *Runner, prompt string) (summary, salvagedReason string, err error)) SubagentOption {
	return func(cfg *subagentToolConfig) {
		cfg.exec = exec
	}
}

// WithSubagentModelResolver sets the model resolver used to preview the
// child's model before execution. When set, the handler checks whether the
// child's model has different cost implications and asks for user consent
// if so. When nil (test default), the consent gate is skipped.
func WithSubagentModelResolver(resolver SubagentModelResolver) SubagentOption {
	return func(cfg *subagentToolConfig) {
		cfg.resolver = resolver
	}
}

// WithSubagentParentModel records the parent runner's model and pricing so
// the consent gate can compare against the child's resolved model.
func WithSubagentParentModel(model string, p pricing.ModelPricing) SubagentOption {
	return func(cfg *subagentToolConfig) {
		cfg.parentModel = model
		cfg.parentPricing = p
	}
}

// WithSubagentParentProvider records the parent runner's provider name so
// the consent gate can require approval whenever the child resolves to a
// different provider, even when the two providers' pricing tables are equal
// or unknown (both zero). A provider switch is a different billing system,
// which the user should always be asked about.
func WithSubagentParentProvider(provider string) SubagentOption {
	return func(cfg *subagentToolConfig) {
		cfg.parentProvider = provider
	}
}

// WithSubagentParentPricingKnown records whether the parent model has a
// stated rate (pricing.Known). Without it the parent's zero rate stays
// unknown — unpriced, not free — and the cost gate does not claim a paid
// upgrade the prices cannot support.
func WithSubagentParentPricingKnown(known bool) SubagentOption {
	return func(cfg *subagentToolConfig) {
		cfg.parentPricingKnown = known
	}
}

// agentRunArgs captures the JSON payload the agent passes to agent.run.
// Description is a short human label used in the tool result summary so the
// parent agent can identify which subtask produced which artefact.
// Agent is an optional custom-agent name; when set, the factory resolves
// the named agent's overrides. Model is an optional "provider/model" pair
// that overrides the default model selection (or the named agent's own
// preset).
type agentRunArgs struct {
	Prompt      string   `json:"prompt"`
	Description string   `json:"description"`
	Agent       string   `json:"agent,omitempty"`
	Model       string   `json:"model,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	Thinking    string   `json:"thinking,omitempty"`
	System      bool     `json:"system,omitempty"`
	// Workspace selects how the child is bound to files. A pointer
	// distinguishes "the caller said nothing" (nil, which means isolated)
	// from an explicit empty string, which is rejected like any other unknown
	// value rather than quietly read as the default.
	Workspace *string `json:"workspace,omitempty"`
	// BaseCommit starts an isolated child at an exact existing commit instead
	// of the captured parent HEAD. Shared mode rejects it: a shared child
	// works in the captured checkout as it is.
	BaseCommit string `json:"base_commit,omitempty"`
}

// NewSubagentTool returns the registry.Tool entry for agent.run. The
// factory builds a fresh subagent runner; the state enforces the depth and
// concurrency guards.
func NewSubagentTool(factory SubagentRunnerFactory, resolver SubagentModelResolver, reg *registry.Registry, state *session.State, opts ...SubagentOption) registry.Tool {
	cfg := subagentToolConfig{
		exec:     runSubagentChild,
		resolver: resolver,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	// State the configured cap, not a hardcoded number: the session enforces
	// exactly this, and a stale description teaches the model to batch the
	// wrong number of parallel calls. The description must also teach the
	// async contract — a model that assumes a synchronous result will
	// hallucinate completions.
	concurrency := state.SubagentMaxConcurrency()
	tool := registry.Tool{
		Name:        "agent.run",
		Description: fmt.Sprintf("Delegate a scoped subtask to a fresh child agent. It runs in the background: this returns a handle (subagent N) immediately and the report arrives later as a [subagent N finished] message. Do not treat the task as done until then; use agent.await to wait or peek, agent.steer to redirect, agent.kill to stop. Up to %d run at once; writes across agents are serialized. By default the child works in its own git worktree and branch created from your committed HEAD, and commits its own scoped work there: commit what it needs before you dispatch, then integrate its branch yourself. \"workspace\": \"shared\" puts it in your checkout instead and leaves commits to you. \"base_commit\" (isolated only) starts it at an exact existing commit. The child has your tools except agent.run and question.ask. \"model\" (provider/model) overrides the model; \"agent\" names a configured custom agent (not a role binding from the agent profiles table).", concurrency),
		Schema: json.RawMessage(
			`{"type":"object","properties":{"prompt":{"type":"string","description":"the subtask, passed verbatim"},"description":{"type":"string","description":"short label"},"agent":{"type":"string","description":"configured custom agent name"},"model":{"type":"string","description":"provider/model pair"},"temperature":{"type":"number","description":"sampling temperature override"},"thinking":{"type":"string","description":"reasoning effort override (low/medium/high)"},"system":{"type":"boolean","description":"grant system access (parent must have it)"},"workspace":{"type":"string","enum":["isolated","shared"],"description":"isolated (default): the child owns a worktree and branch from your committed HEAD and commits its own work; shared: it works in your checkout and you commit"},"base_commit":{"type":"string","description":"isolated only: exact existing commit the child starts from (default: your current HEAD)"}},"required":["prompt","description"],"additionalProperties":false}`,
		),
		// The dispatch stays RiskWorkspaceWrite: the child's tool set
		// includes write tools (file.write, file.write_patch, shell.run,
		// etc.), so dispatching a subagent is a workspace-write action that
		// must pass the same approval gate as any other write, even though
		// the handler returns immediately. (C-1 also wires a Snapshotter
		// onto child runners so each child write is individually covered by
		// a pre-write snapshot recorded against the child's session ID.)
		Risk: registry.RiskWorkspaceWrite,
	}
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeAgentRunArgs(tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		// A session that bound child settings at creation enforces them here,
		// before admission, so a refusal spends no concurrency slot and
		// spawns no child. Settings that cannot be honoured are refused
		// rather than silently downgraded.
		//
		// pinnedModel records that the child runs on exactly the model this
		// session's own settings name. Whoever bound them chose that model, so
		// its cost is already decided and the consent gate below asks nothing
		// (reviewer verify D7): asking again parks the turn on a person for a
		// question the session's creation already answered.
		pinnedModel := false
		settings, hasSettings := state.SubagentSettings()
		if hasSettings {
			if serr := session.ValidateSubagentSettings(settings); serr != nil {
				return registry.ToolResult{}, fmt.Errorf("agent.run: %w", serr)
			}
			if !settings.Enabled {
				return registry.ToolResult{}, errors.New("agent.run: delegation is disabled for this session")
			}
			// The session's configured model is the child's default. An
			// explicit per-call model still wins, and an empty configured
			// model keeps normal child routing.
			if args.Model == "" {
				args.Model = settings.Model
			}
			if settings.Pinned {
				// A pinned snapshot is a factory worker's: its approval decided
				// which model its children run on, so any other model is refused
				// here, before admission, and no slot is spent and no child
				// starts (design D7). The refusal names the model it may use, so
				// the worker can retry on that one. The cost gate is no
				// substitute: most fleet models carry no price, so it never
				// fired for them.
				if rerr := refuseChildModel(settings.Model, args.Model, cfg.parentProvider, cfg.parentModel); rerr != nil {
					return registry.ToolResult{}, rerr
				}
				pinnedModel = true
			} else {
				pinnedModel = settings.Model != "" && args.Model == settings.Model
			}
		}
		// System access is never granted upward: a child may only inherit
		// what the parent already has. Reject before admission so the
		// refusal costs no concurrency slot and spawns no child. The factory
		// enforces the same AND at construction; this check exists so the
		// model gets a clean tool error instead of a silent downgrade.
		if args.System && !state.SystemAccess() {
			return registry.ToolResult{}, errors.New("agent.run: system access requested but this session does not have it")
		}
		// The workspace mode is decided before anything is allocated: an
		// explicit empty or unknown value, a base commit on a shared child, or
		// isolated dispatch on a backend that cannot host a linked worktree all
		// fail here, so a refused call costs no slot, no worktree and no
		// provider request.
		mode, err := resolveSubagentWorkspaceMode(args.Workspace, args.BaseCommit)
		if err != nil {
			return registry.ToolResult{}, err
		}
		// Defense in depth: when dispatched through policy/Authorizer, an Ask
		// session permits only shared-workspace delegation. Re-check here in
		// case the owner switched to Ask while model-cost consent waited.
		if policy.InvocationID(ctx) != "" && state.InteractionState().Mode == interaction.ModeAsk && mode != subagentwork.ModeShared {
			return registry.ToolResult{}, errors.New(`agent.run: in Ask mode, "workspace": "shared" is required (isolated worktrees require Act)`)
		}
		if cfg.workspaces.wired() && mode == subagentwork.ModeIsolated && !cfg.workspaces.isolatedSupported {
			return registry.ToolResult{}, errors.New("agent.run: isolated worktrees are unavailable on this execution backend; pass \"workspace\": \"shared\" if the child may work in your checkout")
		}
		// A build with no workspace service cannot allocate the worktree an
		// isolated child needs. The omitted default keeps the pre-cutover
		// binding such builds have always used, but an explicit request for
		// isolation is refused rather than quietly run in the parent's
		// checkout: the caller asked for a different operation, and a shared run
		// that reported success would be a lie about where the work happened.
		if !cfg.workspaces.wired() && mode == subagentwork.ModeIsolated && args.Workspace != nil {
			return registry.ToolResult{}, errors.New("agent.run: isolated workspaces are unavailable in this build (no workspace service is wired); omit \"workspace\" to run the child in the captured checkout")
		}
		// One logical dispatch owns one task. The identity is derived from the
		// execution facts before any workspace exists; a repeat of the same call
		// observes the record it already has and starts nothing.
		taskKey, invocationID, existing, err := cfg.workspaces.lookup(ctx, state)
		if err != nil {
			return registry.ToolResult{}, err
		}
		if existing != nil {
			return duplicateDispatchReceipt(state, *existing, args), nil
		}
		// Admission stays synchronous so cap/depth violations fail the tool
		// call directly. EnterSubagentWork also registers the child's creation
		// with the conversation's end gate and returns that item's id, so the
		// card below names exactly this child. The pairing ExitSubagent moves to
		// the completion goroutine below: the slot must stay held for the child's
		// whole background life, not just the dispatch.
		workID, err := state.EnterSubagentWork()
		if err != nil {
			return registry.ToolResult{}, err
		}

		// Model-cost consent: if a resolver is configured, preview the
		// child's model before building the runner. When the child's model
		// has different cost implications (different provider, paid vs free,
		// or >2x rate change), ask the user for approval via the session's
		// pending-approval mechanism. This bypasses copilot mode's
		// auto-approve because it is a cost-consent issue, not a
		// workspace-write issue. The gate stays synchronous: it fires before
		// spawn, which is already non-blocking from the parent's
		// perspective.
		if cfg.resolver != nil {
			preview, err := cfg.resolver(SubagentRequest{Agent: args.Agent, Model: args.Model})
			if err != nil {
				state.ExitSubagentWork(workID)
				return registry.ToolResult{}, fmt.Errorf("agent.run: resolve model: %w", err)
			}
			parent := modelPrice{rates: cfg.parentPricing, known: cfg.parentPricingKnown}
			child := modelPrice{rates: preview.Pricing, known: preview.PricingKnown}
			if !pinnedModel && modelChangeNeedsConsent(cfg.parentModel, cfg.parentProvider, preview.Model, preview.Provider, parent, child) {
				// Serialize consent on the shared config: State.PendingApproval
				// is a single slot, and two concurrent agent.run calls that
				// both need consent would otherwise overwrite each other and
				// strand the first caller's ResponseChan.
				cfg.consentMu.Lock()
				approved, denied, consentErr := requestSubagentConsent(ctx, state, fmt.Sprintf("Subagent will use %s @ %s (different model/provider/cost than parent %s @ %s). Approve?", preview.Model, preview.Provider, cfg.parentModel, cfg.parentProvider))
				cfg.consentMu.Unlock()
				if !approved {
					state.ExitSubagentWork(workID)
					if denied {
						return registry.ToolResult{}, fmt.Errorf("agent.run: user denied subagent model change to %s @ %s", preview.Model, preview.Provider)
					}
					if consentErr != nil {
						// Wrapping preserves errors.Is, so a steering
						// interruption of this wait reaches the caller as the
						// steering signal instead of a plain consent failure.
						return registry.ToolResult{}, fmt.Errorf("agent.run: consent request cancelled: %w", consentErr)
					}
					return registry.ToolResult{}, fmt.Errorf("agent.run: consent request cancelled")
				}
			}
		}

		actorLabel := "a subagent"
		if args.Description != "" {
			actorLabel = fmt.Sprintf("a subagent (%s)", args.Description)
		}
		// The child is bound to the workspace captured HERE, at dispatch, and
		// never to a pointer the parent keeps moving: a parent that enters or
		// leaves a worktree after this call must not retarget a running child.
		//
		// A build that owns workspaces allocates (or re-observes) the record's
		// workspace from the captured parent checkout, so an isolated child gets
		// its own branch and worktree and a shared child gets the captured root.
		// A build without the service (an embedded fixture) keeps the
		// pre-cutover binding of the parent's own checkout, which is what its
		// tests exercise; production always wires the service.
		var record subagentwork.Record
		binding, target := capturedCheckoutBinding(state)
		if cfg.workspaces.wired() {
			record, err = cfg.workspaces.prepare(ctx, state, args, mode, taskKey, invocationID)
			if err != nil {
				state.ExitSubagentWork(workID)
				return registry.ToolResult{}, fmt.Errorf("agent.run: allocate the owned workspace: %w", err)
			}
			binding, target = record.Binding, record.Target
		}
		child, childState, err := factory(SubagentRequest{
			Agent: args.Agent, Model: args.Model,
			Temperature: args.Temperature, Thinking: args.Thinking, System: args.System,
			ActorID: string(workID), ActorLabel: actorLabel,
			TaskKey: taskKey, Binding: binding, Target: target,
		})
		if err != nil {
			state.ExitSubagentWork(workID)
			// The workspace exists and is retained either way: record why the
			// child was never built instead of leaving it looking prepared.
			cfg.workspaces.complete(ctx, state, record, subagentwork.OutcomeFailed, 0)
			return registry.ToolResult{}, fmt.Errorf("agent.run: build child: %w", err)
		}
		// Register a summary card in the parent transcript in place of the
		// child's full tool log; the drill-down view reaches the live child
		// transcript through the registered Child state. Registration is
		// synchronous so the immediate result carries the ID and the card
		// anchors at the dispatch position.
		meta := session.SubagentMeta{
			Role: RoleSubtask,
			// Preserve the key the dispatcher already allocated. The card, the
			// durable workspace record and the report then name one identity
			// instead of the registration minting a second one; a build with no
			// workspace service leaves it empty and keeps the minting path.
			WorkKey: taskKey,
		}
		// Task 8: record where this child was dispatched from. The turn and
		// step come from the runner's stamped execution origin (the actual
		// originating step, not a provider call id), and the tool-call id is
		// the handler's own call.ID. It is provenance only: it never mints or
		// rewrites the child's creation/end work identity.
		if origin, ok := session.ExecutionOriginFromContext(ctx); ok {
			meta.Origin = session.SubagentOrigin{
				TurnID:     origin.TurnID,
				StepID:     origin.StepID,
				ToolCallID: call.ID,
			}
		}
		if child.Model != "" {
			meta.Model = child.Model
		}
		if child.Provider != nil {
			meta.Provider = child.Provider.Name()
		}
		view := state.RegisterSubagentWithMetaAndWork(workID, args.Description, childState, meta)
		// The actual child session id, when the factory returned a child
		// state: the notice names the same child the card does, never a
		// provider call id.
		childSessionID := ""
		if childState != nil {
			childSessionID = childState.SessionID()
		}
		// The child's context derives from the SESSION, not this tool call:
		// a background child must survive the parent turn ending normally,
		// and turn-cancel (Esc) must not kill it. Session Shutdown still
		// cancels it (State.Context is cancelled by Shutdown).
		childCtx, cancel := context.WithCancel(state.Context())
		// A child launched inside a dispatched Factory turn is part of that
		// turn's work, so it carries the same trusted attribution: the item,
		// approval, effect and phase are proven by the causal link of the
		// tool call that started it. Its own metrics row then counts once as
		// a separate row, never folded into the parent's.
		if driver, ok := acpwire.UsageDriverFromContext(ctx); ok {
			childCtx = acpwire.WithUsageDriver(childCtx, driver)
		}
		// A child launched by scoped exit analysis inherits the analysis epoch's
		// authorization, so its own commands are registered in that epoch and are
		// stopped and joined with it — the analysis cannot leave work behind, and
		// its work can never be mistaken for the conversation's ordinary work.
		if scope, ok := session.ExitAnalysisScopeFromContext(ctx); ok {
			childCtx = session.WithExitAnalysisScope(childCtx, scope)
		}
		// Give the child its own stop group so a TARGETED stop of this child
		// reaches only this child's attached commands. The parent's turn stop
		// never touches it (a child outlives its parent's turn), which is why
		// the group is allocated separately instead of inherited.
		childStop := session.NewTurnStopToken(state.GetTurnStopService(), fmt.Sprintf("subagent-%d", view.ID))
		child.ExecutionControl = ownedExecutionControl{stop: childStop}
		// Register the child's stop group BEFORE its cancel handle, so a
		// targeted stop can never find the handle without the group it must
		// stop first. CancelSubagent (session/subagents.go) is the wrapper that
		// stops the group's attached commands and only then calls this cancel;
		// the child's normal completion below calls the same handle, which is
		// correct because finishing is not being stopped.
		state.RegisterSubagentStopGroup(view.ID, childStop)
		state.SetSubagentCancel(view.ID, cancel)
		// Stamp the subagent owner tag on the child's context so any
		// watch.start call the child makes is attributed to it (the
		// watch.start handler reads it via watch.OwnerFromContext). The
		// tag is "subagent-<id>" matching the view ID assigned above.
		childCtx = watchctx.WithOwner(childCtx, fmt.Sprintf("subagent-%d", view.ID))
		prev := child.UsageObserver
		child.UsageObserver = func(u schema.TokenUsage) {
			if prev != nil {
				prev(u)
			}
			state.AddSubagentTokens(view.ID, u.PromptTokens+u.CompletionTokens)
		}
		// Lease the child's workspace before the goroutine starts, so an admitted
		// child is visible to a lifecycle mutation from its first moment — not
		// only while one of its tool calls happens to run. A refusal here means
		// the workspace is already being rewritten, which is exactly the case the
		// protocol exists to refuse.
		childUse, useErr := acquireChildWorkspaceUse(childCtx, record, string(workID))
		if useErr != nil {
			cancel()
			// The card is already registered above, so this refusal has to settle
			// it: leaving the view SubagentRunning would keep a zombie card whose
			// done channel never closes (agent.await on it would block until the
			// session ends) and whose stop group would leak for the life of the
			// conversation. The dispatch never started, so the card fails with the
			// lease error and nothing else happens to it.
			state.ExitSubagentWork(workID)
			cfg.workspaces.complete(ctx, state, record, subagentwork.OutcomeFailed, 0)
			state.FinishSubagent(view.ID, "", fmt.Errorf("agent.run: lease the child workspace: %w", useErr))
			state.ClearSubagentStopGroup(view.ID)
			return registry.ToolResult{}, fmt.Errorf("agent.run: lease the child workspace: %w", useErr)
		}
		// releaseUse drops the child's shared root-use lease exactly once. Every
		// settlement path calls it BEFORE announcing completion (ExitSubagentWork,
		// FinishSubagent, which closes the done channel an agent.await caller is
		// blocked on): a caller told the child is done may immediately run
		// agent.integrate/agent.discard, which take the exclusive target lock and
		// are refused with ErrTargetBusy while this lease is still held. The
		// deferred call below is only a fallback for an early return.
		releaseUse := sync.OnceFunc(func() { _ = childUse.Release(true) })
		go func() {
			defer cancel()
			defer releaseUse()
			// The completion path re-observes and settles its own copy of the
			// record: the dispatch receipt below was built from the record as
			// it stood at allocation, and sharing the variable would race the
			// receipt against this goroutine.
			completed := record
			// I1: a panic in the child (cfg.exec, a tool handler, the SQLite
			// write path) must not crash the whole process. The child now runs
			// on a bare goroutine with no parent-runner panic handling, so
			// recover here and surface the failure as a failed subagent.
			defer func() {
				if r := recover(); r != nil {
					state.Logger().Error("subagent panicked", "id", view.ID, "panic", r)
					panicSummary := fmt.Sprintf("subagent %d (%s) panicked: %v", view.ID, args.Description, r)
					panicReport := fmt.Sprintf("[subagent %d failed] %s", view.ID, panicSummary)
					// Mirror the normal completion path: transcript notice
					// (RoleSystem, for the user) + durable report (RoleUser,
					// survives restart via buildHistoryMessages) + in-memory
					// queue (live delivery). Without the RoleUser persist, a
					// panicked child's failure is lost across restart.
					state.AddMessage(session.RoleSystem, "✗ "+panicSummary, session.ContentTypePlain)
					state.AddMessage(session.RoleUser, panicReport, session.ContentTypeSubagentReport)
					// Task 8: bind the report just appended to the retained
					// work index, before the child's completion is announced
					// (FinishSubagent closes done). A bind failure is logged
					// as evidence, never fatal: the durable report was still
					// appended and the queue delivery below still runs.
					if bindErr := state.BindSubagentReport(view.ID, panicReport); bindErr != nil {
						state.Logger().Error("bind subagent panic report failed", "error", bindErr, "subagent_id", view.ID)
					}
					// The panic path settles the record too: a crashed child is a
					// failed execution whose workspace evidence is retained, and
					// leaving the record looking prepared would make a retained
					// task indistinguishable from one still in flight.
					completed = cfg.workspaces.observe(childCtx, state, completed)
					panicReportID := int64(0)
					if recorded, ok := state.Subagent(view.ID); ok {
						panicReportID = recorded.Report.MessageID
					}
					cfg.workspaces.complete(childCtx, state, completed, subagentwork.OutcomeFailed, panicReportID)
					state.PushSubagentReport(panicReport)
					// Release the workspace lease before the child is announced
					// terminal: the caller unblocked by FinishSubagent may
					// immediately run agent.integrate/agent.discard, which take
					// the exclusive target lock.
					releaseUse()
					state.ExitSubagentWork(workID)
					state.FinishSubagent(view.ID, "", fmt.Errorf("subagent %d panicked: %v", view.ID, r))
					// Mirror the normal completion path: the panicked child's
					// explicit-stop group is done, so dropping the registration
					// keeps a later card that reuses the id from inheriting it
					// (and releases its turn-stop token).
					state.ClearSubagentStopGroup(view.ID)
					// Re-parent the panicked child's once watches and stop its
					// repeat watches, mirroring the normal completion path.
					if child != nil && child.WatchTransferrer != nil {
						child.WatchTransferrer.TransferFromSubagent(fmt.Sprintf("subagent-%d", view.ID))
					}
				}
			}()
			// Required workspace setup runs under the child's bounded actor
			// BEFORE the model: a worktree whose build state could not be
			// established must not spend model tokens, and a refusal here is a
			// failed dispatch rather than a quietly degraded child. The
			// worktree and branch are retained either way.
			var summary, salvagedReason string
			var runErr error
			if setupErr := cfg.workspaces.runSetup(childCtx, state, record, child); setupErr != nil {
				runErr = setupErr
			} else {
				summary, salvagedReason, runErr = cfg.exec(childCtx, child, args.Prompt)
			}
			// The workspace's actual evidence is read once, here: after the
			// child's run and before the report is written, so the report, the
			// retained record and the card name the same candidate.
			//
			// It is a LOCAL, never an assignment to the captured record: the
			// dispatch handler builds its receipt from that record, and this
			// goroutine has no happens-before edge with that read.
			observed := cfg.workspaces.observe(childCtx, state, record)
			// The child's images ride its report, the same way its text does:
			// taken here, once, so nothing between the child settling and the
			// report being persisted can consume or lose them.
			reportImages := subagentReportImages(args, child)
			if salvagedReason != "" {
				state.SetSubagentSalvaged(view.ID, salvagedReason)
			}
			errText := ""
			if runErr != nil {
				errText = runErr.Error()
			}
			summaryLine, content := subagentResultText(view.ID, args.Description, summary, salvagedReason, errText)
			// The report carries the workspace identity the receipt named, so a
			// parent reading the report never has to reconstruct the task key,
			// mode, root, branch, starting commit or integration target.
			if block := subagentWorkspaceBlock(observed); block != "" {
				content += "\n\n" + block
			}
			// Completion delivery is two-channel and unconditional.
			// The transcript notice is for the user and appears immediately
			// (the repaint rides the FinishSubagent broker event). The report
			// push is for the model: RoleSystem transcript messages never
			// replay into the wire (buildHistoryMessages only replays user
			// turns and final answers) and session mail is transcript-only, so
			// the subagent report queue is the one channel that reaches the
			// model from a busy turn (drained as a user message at the next
			// loop-top) and from an idle session (drained at the next turn's
			// start). It is deliberately separate from the human steering
			// queue so a turn-cancel (ClearSteering) or blank-Enter follow-up
			// (PopSteering) can never drop a background child's report.
			mark, verb := "✓", "finished"
			if runErr != nil {
				mark, verb = "✗", "failed"
			}
			state.AddMessage(session.RoleSystem, mark+" "+summaryLine, session.ContentTypeSubagentNotice)
			report := fmt.Sprintf("[subagent %d %s] %s", view.ID, verb, content)
			if salvagedReason != "" {
				// The salvage marker lives on the summary line; fold it into
				// the report message so the model sees the partial-report
				// caveat alongside the report body.
				report = fmt.Sprintf("[subagent %d %s] %s\n\n%s", view.ID, verb, summaryLine, content)
			}
			// I-1: persist the report as a RoleUser message so it survives
			// rollover/restart and is replayed by buildHistoryMessages
			// (which only replays RoleUser and final RoleAssistant, never
			// RoleSystem). The in-memory report queue handles live delivery
			// (drained at loop-top); this persisted copy is the durability
			// backstop for when the session restarts before the queue is
			// drained. The queue drain and the persisted message do not
			// double-deliver: the queue is cleared on drain, and
			// buildHistoryMessages only replays prior-turn messages.
			// Any image the child surfaced rides this message, so the parent
			// sees the picture without the child's whole transcript being
			// replayed.
			state.AddMessageWithImages(session.RoleUser, report, session.ContentTypeSubagentReport, reportImages)
			// Task 8: point the retained work-index entry at the durable
			// report message just appended, before anything announces the
			// child complete. A bind failure is logged as evidence, never
			// fatal, and never blocks the push/finish order below (a
			// WaitSubagent caller unblocks on FinishSubagent's done close and
			// must see the report already queued).
			if bindErr := state.BindSubagentReport(view.ID, report); bindErr != nil {
				state.Logger().Error("bind subagent report failed", "error", bindErr, "subagent_id", view.ID)
			}
			// The execution outcome is settled on the durable record BEFORE the
			// child is announced terminal. A waiter released by FinishSubagent
			// must observe the same outcome, candidate and report the record
			// names; a failed, stopped or partial run is recorded as exactly
			// that and never promoted because its worktree holds commits.
			reportID := int64(0)
			if recorded, ok := state.Subagent(view.ID); ok {
				reportID = recorded.Report.MessageID
			}
			cfg.workspaces.complete(childCtx, state, completed, subagentRecordOutcome(runErr, salvagedReason), reportID)
			// C2: push the report and release the concurrency slot BEFORE
			// FinishSubagent closes the done channel. A WaitSubagent caller
			// (agent.await) unblocks on that close, so it must observe the
			// report already queued and the slot already released — otherwise
			// there is no happens-before edge and the caller can race the
			// report push / ExitSubagent.
			state.PushSubagentReport(report)
			// Release the workspace lease BEFORE the child is announced terminal.
			// A WaitSubagent caller unblocks on FinishSubagent's done close and may
			// immediately run agent.integrate/agent.discard, which take the
			// exclusive target lock this shared lease refuses with ErrTargetBusy.
			releaseUse()
			state.ExitSubagentWork(workID)
			state.FinishSubagent(view.ID, summary, runErr)
			// The child finished on its own, so its explicit-stop group is done:
			// dropping the registration here is what keeps a later card that
			// reuses the id from inheriting it. Nothing is stopped — normal
			// completion never invokes the explicit-stop wrapper.
			state.ClearSubagentStopGroup(view.ID)
			// Re-parent the child's once watches to the parent and stop its
			// repeat watches now that the subagent has ended. The child's
			// runner carries the WatchTransferrer (wired in app.go to the
			// watch manager); the owner tag matches the one stamped on the
			// child's context at dispatch.
			if child != nil && child.WatchTransferrer != nil {
				child.WatchTransferrer.TransferFromSubagent(fmt.Sprintf("subagent-%d", view.ID))
			}
		}()
		return registry.ToolResult{
			Summary: fmt.Sprintf("started as subagent %d — %s", view.ID, args.Description),
			Content: fmt.Sprintf("Subagent %d (%s) is running in the background (%d in flight, max %d). Its report will be delivered to you as a [subagent %d finished] message when it completes. To wait for it, call agent.await with \"id\": %d; to peek at progress, call agent.await with \"id\": %d and \"peek\": true. Do not treat the task as complete until its result arrives.%s",
				view.ID, args.Description, state.SubagentConcurrency(), state.SubagentMaxConcurrency(), view.ID, view.ID, view.ID, workspaceReceiptSuffix(record)),
			// Task 8: a machine-readable reference to the registered child's
			// work, so a consumer can pair this dispatch with the report it
			// later binds. The registered view's canonical key/epoch/id and
			// the actual child session id; empty Text, so it never touches
			// Summary/Content, and no second dispatch result is emitted. The
			// numeric agent.await handle stays in Summary/Content above.
			Notice: &registry.ToolNotice{
				Kind: registry.NoticeSubagentWork,
				Data: map[string]any{
					registry.NoticeSubagentWork: registry.SubagentWorkReference{
						TaskKey:        view.WorkKey,
						RuntimeEpoch:   view.RuntimeEpoch,
						AgentID:        view.ID,
						ChildSessionID: childSessionID,
					},
				},
			},
		}, nil
	}
	return tool
}

// subagentResultText renders a finished subagent's outcome in the two
// shapes the async flow needs: a one-line summary (tool-result summaries,
// transcript notices) and a content body carrying the full report (await
// results, steering injections). The salvage remedy hint lives here so the
// await result and the completion message read identically.
func subagentResultText(id int64, label, summary, salvagedReason, errText string) (summaryLine, content string) {
	if errText != "" {
		content = fmt.Sprintf("subagent %d (%s) failed: %s", id, label, errText)
		if summary != "" {
			content += "\n\n[note: the subagent wrote this report before it failed; it may be incomplete.]\n\n" + summary
		}
		return fmt.Sprintf("subagent %d failed: %s", id, label), content
	}
	if salvagedReason != "" {
		hint := salvageReasonHint(salvagedReason)
		if hint != "" {
			hint += " "
		}
		return fmt.Sprintf("subagent %d completed (salvaged: %s): %s", id, salvagedReason, label),
			fmt.Sprintf("[note: this subagent ended early (%s). %sThe report below is partial.]\n\n%s",
				salvagedReason, hint, summary)
	}
	return fmt.Sprintf("subagent %d completed: %s", id, label), summary
}

// salvageReasonHint returns the human explanation for a salvage reason.
// Only "exhausted" involves the tool-iteration budget; the other reasons
// are behavior detectors that fire regardless of any configured budget,
// so they must not send users hunting for budget settings that do not
// apply.
func salvageReasonHint(reason string) string {
	switch reason {
	case "exhausted":
		return "It used its full tool-iteration budget — raise [agent] subtask_iterations or the custom agent's max_iterations for a longer run."
	case "overhead_exhausted":
		return "It spent too many turns on bookkeeping (planning/steering) relative to real work."
	case "stalled":
		return "It kept repeating similar actions without making progress."
	case "malformed":
		return "Its output could not be parsed into valid tool calls."
	case "empty":
		return "It returned an empty final answer."
	case "unverified":
		return "It finished without completing its verification step."
	default:
		return ""
	}
}

func decodeAgentRunArgs(tool registry.Tool, raw json.RawMessage) (agentRunArgs, error) {
	var args agentRunArgs
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return agentRunArgs{}, fmt.Errorf("decode %s arguments: %w", tool.Name, err)
	}
	if args.Prompt == "" {
		return agentRunArgs{}, fmt.Errorf("%s requires non-empty prompt", tool.Name)
	}
	if args.Description == "" {
		return agentRunArgs{}, fmt.Errorf("%s requires non-empty description", tool.Name)
	}
	return args, nil
}

// refuseChildModel is the refusal a pinned session gives a child that names a
// model other than the one its settings allow (design D7). allowed is the
// snapshot's model, empty when the session's own route is the allowed one; the
// message names whichever model the child may use, so the worker can retry on
// it instead of guessing why nothing ran.
func refuseChildModel(allowed, requested, parentProvider, parentModel string) error {
	if requested == "" || requested == allowed {
		return nil
	}
	if allowed != "" {
		return fmt.Errorf("agent.run: children run on %s; a child may not run on %s", allowed, requested)
	}
	own := "the model this session runs on"
	if parentModel != "" {
		own = parentModel
		if parentProvider != "" {
			own = parentProvider + "/" + parentModel
		}
	}
	return fmt.Errorf("agent.run: children run on %s; a child may not run on %s", own, requested)
}

// modelPrice is one side of a model-cost comparison: the rates Lookup
// returned plus whether anyone actually stated them (a config override or a
// built-in table entry). A zero rate with known == false is unpriced, not
// free.
type modelPrice struct {
	rates pricing.ModelPricing
	known bool
}

// knownFree reports whether this side is a known all-zero-rate model: the
// local-inference case, where nobody is billed per token and the operator has
// said so.
func (p modelPrice) knownFree() bool {
	return p.known && p.rates.InputPerMTokCents == 0 && p.rates.OutputPerMTokCents == 0
}

// knownPaid reports whether this side has a stated, non-zero rate.
func (p modelPrice) knownPaid() bool {
	return p.known && (p.rates.InputPerMTokCents != 0 || p.rates.OutputPerMTokCents != 0)
}

// moreThanDouble reports whether either rate is more than twice the other.
// A zero rate is not a cheap rate, it is an unstated one, so a pair with a
// zero on that side settles nothing.
func moreThanDouble(a, b int64) bool {
	if a == 0 || b == 0 {
		return false
	}
	return b > 2*a || a > 2*b
}

// modelChangeNeedsConsent reports whether switching from the parent's model
// to the child's model has cost implications that warrant asking the user.
//
// Consent is needed when:
//   - The provider differs (different billing system). This is checked
//     first and independently of pricing: two providers may have equal or
//     unknown pricing tables, but a provider switch is still a different
//     billing relationship the user should be asked about.
//   - The parent's price is KNOWN free and the child's is KNOWN paid (a paid
//     model spawned from a free/local one).
//   - Both prices are KNOWN and non-zero, and either rate is more than 2x the
//     other (materially different cost tier on one provider).
//
// Same model string on the same provider never needs consent.
//
// Anything involving an unknown price settles nothing: `pricing.Lookup`
// returns zero both for a genuinely free model and for one nobody priced
// (every model of a flat-fee subscription provider, ollama-cloud included, is
// in the second group — it has no marginal per-token bill, so there is no
// rate to state). Reading that zero as "free" invents a cost claim the
// operator never made and parks a run on an approval nobody expects, so an
// unknown price must neither trigger consent nor suppress the provider rule
// above.
func modelChangeNeedsConsent(parentModel, parentProvider, childModel, childProvider string, parent, child modelPrice) bool {
	if parentModel == childModel && parentProvider == childProvider {
		return false
	}
	if parentProvider != "" && childProvider != "" && parentProvider != childProvider {
		return true
	}
	if parent.knownFree() && child.knownPaid() {
		return true
	}
	if parent.knownPaid() && child.knownPaid() {
		if moreThanDouble(parent.rates.InputPerMTokCents, child.rates.InputPerMTokCents) ||
			moreThanDouble(parent.rates.OutputPerMTokCents, child.rates.OutputPerMTokCents) {
			return true
		}
	}
	return false
}

// subagentConsentIDPrefix starts every consent request's tool-call ID. Match a
// consent by its Risk ("model-cost-consent"), not by this prefix.
const subagentConsentIDPrefix = "subagent-model-consent-"

// newSubagentConsentID returns a tool-call ID no other consent request shares.
// The ID travels over ACP as the permission's toolCallId, and the bridge's
// registry and fleet route an answer by that string alone, so a constant ID
// made every agent's consent look like one request.
func newSubagentConsentID() string {
	return subagentConsentIDPrefix + rand.Text()
}

// requestSubagentConsent registers a consent prompt on the session state and
// blocks until the user answers it. The prompt is registered as a canonical
// approval (RegisterApproval) so it has a settle signal, exactly as an
// ordinary tool approval does; the TUI renders the standard approve/deny panel
// and the consent reason is displayed as the approval reason.
//
// It returns (approved, denied, err): approved is true only for an explicit
// approval, denied is true only for an explicit denial, and err reports why
// the wait ended without an answer. A cancelled prompt is never reported as a
// denial — it comes back as (false, false, cause), so a steering interruption
// reaches the caller as the steering signal and can be settled like any other
// interrupted call rather than surfacing as "the user denied consent".
//
// Auto does not answer it. Auto is the person's standing grant for tool
// approvals — it says the workspace may be written without asking — while this
// prompt is about what the run will cost. Answering it here made the gate
// unreachable for every session with Auto on: on strix a factory implementer
// (started with the approval's implementerAuto) ran a child at 4.4x its own
// rate, the tool call was recorded not_required, and no consent request ever
// appeared. A person's own session with Auto on must see it for the same
// reason. The factory answers its workers' consents itself (design D7).
func requestSubagentConsent(ctx context.Context, state *session.State, reason string) (approved, denied bool, err error) {
	if cause := consentCancelCause(ctx); cause != nil {
		return false, false, cause
	}
	ch := make(chan session.UserApprovalDecision, 1)
	tc := &session.PendingToolCall{
		ID:           newSubagentConsentID(),
		Name:         "agent.run",
		Args:         "",
		Risk:         "model-cost-consent",
		Reason:       reason,
		ResponseChan: ch,
	}
	// Register the consent as a canonical prompt, as an ordinary tool approval
	// is. An unregistered one has no settle signal, so when another screen (the
	// TUI on the same agent) answered it, the permission request already sent
	// to the bridge was never cancelled and stayed parked there.
	// The slot holds one approval: when an ordinary tool approval occupies it,
	// wait for it to clear, as the unregistered form used to replace it.
	var key session.PromptKey
	for {
		var err error
		if key, err = state.RegisterApproval(ctx, tc); err == nil {
			break
		}
		if ctx.Err() != nil || session.SteeringRequested(ctx) {
			return false, false, consentCancelCause(ctx)
		}
		select {
		case <-ctx.Done():
			return false, false, consentCancelCause(ctx)
		case <-time.After(50 * time.Millisecond):
		}
	}
	defer state.ClearPrompt(key)
	for {
		select {
		case d := <-ch:
			if d.Canceled {
				// A cancelled prompt is not a denial: never report it as one.
				// Carry the cause so a steering interruption arrives as the
				// steering signal and the caller settles the call the way every
				// other interrupted call is settled.
				return false, false, consentCancelCause(ctx)
			}
			return d.Approved, !d.Approved, nil
		case <-ctx.Done():
			// Settle the registered prompt as interrupted with the reason the
			// wait ended, so the bridge's permission request is not left parked
			// and its own resolution is not fabricated here.
			cause := consentCancelCause(ctx)
			state.CancelPrompt(key, cause)
			// An answer that already won the claim completes first and is never
			// rolled back by the cancellation above; prefer it.
			select {
			case d := <-ch:
				if !d.Canceled {
					return d.Approved, !d.Approved, nil
				}
			default:
			}
			// Report WHY the wait ended. A steering interruption must come back
			// as the steering signal, not as a generic "consent cancelled", so
			// the caller's steeringStopped check recognises the user's own
			// keystroke and settles the call the way every other interrupted
			// call is settled.
			return false, false, cause
		}
	}
}

// consentCancelCause reports why a consent wait must not continue: the steering
// signal when the user's own interruption cancelled it, otherwise the context's
// own error. Nil means the wait may run.
func consentCancelCause(ctx context.Context) error {
	if err := session.CheckSteering(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return nil
}
