package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// Server is the MCP server Marshal gives an ordinary session's agent. It is
// named ThreadServer (plan 3), so it takes the place of a server the person
// configured as "marshal".
type Server struct {
	Command string
	Args    []string
	// Prepare is called before each new agent process. It never fails the
	// session: its answer is a sentence for the transcript, "" when every tool
	// is there.
	Prepare func(ctx context.Context) string
	// Connected waits until the agent has listed the server's tools.
	Connected func(ctx context.Context) error
}

// ErrToolDenied is a call the session's rules or the person refused.
var ErrToolDenied = errors.New("external agent: the call was refused")

// marshalStudioToolPrefix is the policy name a Marshal tool is judged under,
// the same name an MCP tool of the built-in Studio client carries for Marshal's
// own agents.
const marshalStudioToolPrefix = "mcp.marshal-studio."

// serverParams adds the one MCP server an ordinary session is given to a
// session/new or session/load call's params, and no _meta: the agent keeps its
// own tools, and only the server is Marshal's. serverName is what this engine
// calls the server: ThreadServer for most agents, a name of its own for one
// that renames a client's server.
func (s *Server) serverParams(serverName string, params map[string]any) {
	args := s.Args
	if args == nil {
		args = []string{}
	}
	params["mcpServers"] = []any{map[string]any{
		"name": serverName, "command": s.Command, "args": args, "env": []any{},
	}}
}

// AdmitTool decides one call of a tool that changes something, by the session's
// mode and rules. It returns nil to run it. title is what the approval card
// says.
func (e *Engine) AdmitTool(ctx context.Context, tool, title string, args json.RawMessage) error {
	if e == nil {
		return fmt.Errorf("%w: No turn is running.", ErrToolDenied)
	}
	e.mu.Lock()
	turnCtx := e.turnCtx
	e.mu.Unlock()
	if turnCtx == nil {
		return fmt.Errorf("%w: No turn is running.", ErrToolDenied)
	}
	// Cancelling either the call's or the turn's context withdraws the
	// approval: the card is the turn's, and a turn that ended takes it with it.
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(turnCtx, cancel)
	defer stop()

	call := marshalToolCall(tool, args)
	verdict := e.permits.marshalVerdict(tool, call.Args)
	switch verdict.decision {
	case policy.DecisionDeny:
		e.permits.notice(fmt.Sprintf("Marshal's rules refused: %s (%s)", title, verdict.reason))
		return fmt.Errorf("%w: Marshal's rules refused this: %s", ErrToolDenied, verdict.reason)
	case policy.DecisionAllow:
		return nil
	}
	approved, interrupted := e.permits.approvalCard(waitCtx,
		marshalStudioToolPrefix+tool, title, title, string(registry.RiskWorkspaceWrite), "", verdict.reason)
	if interrupted || !approved {
		return fmt.Errorf("%w: The person refused this.", ErrToolDenied)
	}
	return nil
}

// marshalToolCall is one Marshal tool a session's agent calls, as the session's
// policy judges it: under the name an MCP tool of the built-in Studio client
// carries, with the arguments the agent sent.
func marshalToolCall(tool string, raw json.RawMessage) policy.Call {
	args := map[string]any{}
	if len(strings.TrimSpace(string(raw))) > 0 {
		_ = json.Unmarshal(raw, &args)
	}
	if args == nil {
		args = map[string]any{}
	}
	return policy.Call{
		InvocationID: marshalStudioToolPrefix + tool,
		ToolName:     marshalStudioToolPrefix + tool,
		Args:         args,
	}
}

// serverConnectBound is how long a session waits for its agent to list the
// server's tools before it goes on without them.
const serverConnectBound = 5 * time.Second

// serverPrepareBound bounds the Prepare call before each new agent process.
const serverPrepareBound = 10 * time.Second
