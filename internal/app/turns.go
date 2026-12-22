package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/agent"
	"marshal/internal/app/session"
	"marshal/internal/jsonextract"
	"marshal/internal/llm/schema"
)

// verifyProposalPrompt is the proposal subagent's goal, unchanged from the TUI.
const verifyProposalPrompt = "Inspect this repository and return exactly one JSON object with \"build\" and \"test\" fields: the shell commands (argv, no pipes) to compile and test it, or empty strings if a step does not apply. Only propose commands that will actually work."

// preferenceInference reports the configured local learning toggle. It reads
// the current merged config under the runtime's pointer mutex, so a settings
// change takes effect without a restart.
func (rt *Runtime) preferenceInference() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.Config.Learning.PreferenceInference
}

// TurnRunner returns the runtime's current agent runner, or nil while the
// provider is not built. An external session answers the engine that runs its
// turns instead: its turns are the agent's own, so a runtime with no provider
// still has a turn runner. It never returns a typed nil.
func (rt *Runtime) TurnRunner() service.Runner {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.External != nil {
		return rt.External
	}
	if rt.Runner == nil {
		return nil
	}
	return rt.Runner
}

// ToolNames names every tool the runtime's current registry holds, sorted, as
// the session reports them. It reports false while the runtime has no runner or
// no registry: its provider is not built. An external session reports an empty
// list and true: its tools are the agent's own, and Marshal's registry is not
// what runs them.
func (rt *Runtime) ToolNames() ([]string, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.External != nil {
		return []string{}, true
	}
	if rt.Runner == nil || rt.ToolRegistry == nil {
		return nil, false
	}
	tools := rt.ToolRegistry.List()
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names, true
}

// RunReview runs a reviewer subagent over the runtime's current session.
func (rt *Runtime) RunReview(ctx context.Context, params acpwire.ReviewParams) error {
	rt.mu.Lock()
	state := rt.State
	factory := rt.CustomAgentFactory
	rt.mu.Unlock()
	if factory == nil {
		// Review refuses as Prompt does: a coded refusal the TUI can branch on.
		return &acpwire.Error{Code: acpwire.CodeNoRunner, Message: "review: no agent runner"}
	}
	reviewRange := params.Range
	if reviewRange == "" && params.Base != "" {
		reviewRange = "base:" + params.Base
	}
	return runReviewSubagent(ctx, state, factory, params.Focus, params.Model, reviewRange)
}

// RunCustomAgent runs the named custom agent as a subagent of the runtime's
// current session.
func (rt *Runtime) RunCustomAgent(ctx context.Context, params acpwire.AgentRunParams) error {
	rt.mu.Lock()
	state := rt.State
	factory := rt.CustomAgentFactory
	rt.mu.Unlock()
	if factory == nil {
		return &acpwire.Error{Code: acpwire.CodeNoRunner, Message: "run agent: no agent runner"}
	}
	return runCustomAgent(ctx, state, factory, params.Agent, params.Goal)
}

// runCustomAgent runs the named custom agent with goal through runSubagentTask.
func runCustomAgent(ctx context.Context, state *session.State, factory agent.SubagentRunnerFactory, name, goal string) error {
	return runSubagentTask(ctx, state, factory, agent.SubagentRequest{Agent: name}, "run agent", "agent · "+name, goal)
}

// SuggestNextReply asks the runner's model for the user's most likely next
// reply to lastMessage, in at most 10 words. "" means none.
func (rt *Runtime) SuggestNextReply(ctx context.Context, lastMessage string) (string, error) {
	rt.mu.Lock()
	runner := rt.Runner
	rt.mu.Unlock()
	if runner == nil {
		return "", nil
	}
	res, err := runner.Chat(ctx, []schema.ChatMessage{
		{Role: schema.RoleUser, Content: lastMessage},
		{Role: schema.RoleSystem, Content: "Suggest the user's most likely next reply in at most 10 words, or NONE."},
	})
	if err != nil {
		return "", err
	}
	text := strings.TrimSpace(res.Content)
	if strings.EqualFold(text, "NONE") || text == "" {
		return "", nil
	}
	return text, nil
}

// ReflectOnce is the runtime's tool-free one-shot provider call, bound to
// service.Deps.Reflect. A runtime with no runner returns an error the session
// reports as unavailability without a model call.
func (rt *Runtime) ReflectOnce(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error) {
	rt.mu.Lock()
	runner := rt.Runner
	rt.mu.Unlock()
	if runner == nil {
		return schema.ChatMessage{}, errors.New("reflection: no configured model")
	}
	return runner.ChatOnce(ctx, req)
}

// LearnDraftOnce is the runtime's tool-free one-shot provider call for
// /learn's drafting pass, on the session's configured model. It sends req
// through the runner's ChatOnce with no tools and no working-state tail;
// BuildRequest carries MaxTokens from skilldraft.MaxOutputTokens. A runtime
// with no runner returns the unavailable error the session reports, without
// a model call.
func (rt *Runtime) LearnDraftOnce(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error) {
	rt.mu.Lock()
	runner := rt.Runner
	rt.mu.Unlock()
	if runner == nil {
		return schema.ChatMessage{}, errors.New("learning: no configured model")
	}
	return runner.ChatOnce(ctx, req)
}

// ProposeVerifyCommands runs a one-shot subagent that proposes build and test
// commands, and parses its reply.
func (rt *Runtime) ProposeVerifyCommands(ctx context.Context) (acpwire.VerifyCommands, error) {
	rt.mu.Lock()
	factory := rt.CustomAgentFactory
	rt.mu.Unlock()
	if factory == nil {
		return acpwire.VerifyCommands{}, errors.New("no subagent factory wired")
	}
	return proposeVerifyCommands(ctx, factory)
}

// proposeVerifyCommands runs the proposal subagent and parses its own
// transcript.
func proposeVerifyCommands(ctx context.Context, factory agent.SubagentRunnerFactory) (acpwire.VerifyCommands, error) {
	child, childState, err := factory(agent.SubagentRequest{})
	if err != nil {
		return acpwire.VerifyCommands{}, fmt.Errorf("build proposal runner: %w", err)
	}
	if child == nil {
		return acpwire.VerifyCommands{}, errors.New("proposal runner is nil")
	}
	if _, err := child.RunTask(ctx, verifyProposalPrompt); err != nil {
		return acpwire.VerifyCommands{}, fmt.Errorf("proposal task failed: %w", err)
	}
	return verifyCommandsFrom(childState.Messages())
}

// verifyCommandsFrom returns the newest build and test object in msgs'
// assistant messages.
func verifyCommandsFrom(msgs []session.Message) (acpwire.VerifyCommands, error) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != session.RoleAssistant {
			continue
		}
		raw := msgs[i].Content
		if raw == "" {
			continue
		}
		text, err := jsonextract.Extract(raw)
		if err != nil {
			continue
		}
		var p acpwire.VerifyCommands
		if json.Unmarshal([]byte(text), &p) != nil {
			continue
		}
		return p, nil
	}
	return acpwire.VerifyCommands{}, errors.New("proposal task returned no parseable JSON")
}

// bindTurnDeps points d's runner, its run calls and its pipeline calls at rt.
// Run uses it, and so do the tests that build Deps the way Run does.
func bindTurnDeps(d *service.Deps, rt *Runtime) {
	d.Runner = rt.TurnRunner
	d.Review = rt.RunReview
	d.RunAgent = rt.RunCustomAgent
	d.Suggest = rt.SuggestNextReply
	d.VerifyProposal = rt.ProposeVerifyCommands
	d.Reflect = rt.ReflectOnce
	d.LearnDraft = rt.LearnDraftOnce
	d.Swarm = rt.RunSwarm
	d.NewPlanRun = rt.NewPlanRun
	d.PlanPreflight = rt.PlanPreflight
	d.AuthorPlan = rt.AuthorPlan
	d.End = &endService{rt: rt}
	d.NewSession = rt.NewSession
	d.Preferences = rt.preferencesLedger
	d.PreferenceInference = rt.preferenceInference
}
