package app

import (
	"context"
	"time"

	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/interaction"
	"marshal/internal/tools/registry"
	"marshal/internal/watch"
)

// conversationRole is what a runtime was composed as. It never changes after the start.
type conversationRole string

const (
	conversationProject     conversationRole = ""
	conversationCoordinator conversationRole = "coordinator"
	conversationThread      conversationRole = "thread"
)

// composeConversation limits a newly built runner and registry to the runtime's role and
// returns the registry to install. Every build goes through it: the start, a reload and a
// new session. A thread whose project tools cannot be built gets an error, never the
// standard tools.
func composeConversation(role conversationRole, projects []PlanningProject, cfg config.Config,
	runner *agent.Runner, reg *registry.Registry) (*registry.Registry, error) {
	switch role {
	case conversationCoordinator:
		reg = CoordinationRegistry(reg)
		if runner != nil {
			runner.Registry = reg
			runner.Role = CoordinatorRole
			runner.SystemPromptAddendum = withCoordinationAddendum(runner.SystemPromptAddendum)
		}
	case conversationThread:
		planningReg, err := PlanningRegistry(reg, projects, cfg)
		if err != nil {
			empty := registry.New()
			if runner != nil {
				runner.Registry = empty
			}
			return empty, err
		}
		reg = planningReg
		if runner != nil {
			runner.Registry = reg
			runner.Role = agent.RoleThread
			runner.SystemPromptAddendum = planningPrompt(projects)
			if runner.State != nil {
				auto := false
				system := false
				if _, err := runner.State.ApplyInteraction(interaction.Patch{Auto: &auto, System: &system}); err != nil {
					return reg, err
				}
			}
		}
	}
	return reg, nil
}

// closeCandidateRunner releases the private resources of a rebuild whose
// composeConversation failed, so the previous configuration can stay with
// nothing leaked.
func closeCandidateRunner(runner *agent.Runner, mcp MCPCloser, watchMgr *watch.Manager, desktop func()) {
	if mcp != nil {
		_ = mcp.Close()
	}
	if watchMgr != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = watchMgr.Close(ctx)
		cancel()
	}
	if runner != nil && runner.Rollover != nil && runner.Rollover.Controller != nil {
		_ = runner.Rollover.Close(context.Background())
	}
	if desktop != nil {
		desktop()
	}
}
