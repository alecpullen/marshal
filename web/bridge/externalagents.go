package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"time"

	"marshal/web/bridge/contract"
)

// externalAgentProbeTimeout bounds one test of an agent. A probe starts the
// program, opens a session and throws it away, so a program that hangs must
// not hold the request open.
const externalAgentProbeTimeout = 60 * time.Second

// externalAgentRoutes registers the external-agent surface: the entries
// Marshal holds and the ones it detected, one test of an agent, and the two
// writes that change what a project's next start may run on. Every route hangs
// off /api/, so /mcp can never reach one: a model-facing tool cannot widen what
// a project runs.
func (s *Server) externalAgentRoutes() {
	s.mux.HandleFunc("GET /api/external-agents", s.externalAgentsGet)
	s.mux.HandleFunc("PUT /api/external-agents", s.externalAgentsPut)
	s.mux.HandleFunc("POST /api/external-agents/probe", s.externalAgentProbe)
	s.mux.HandleFunc("PUT /api/external-agents/projects", s.externalAgentsAllow)
	s.mux.HandleFunc("PUT /api/external-agents/{name}/secrets/{variable}", s.externalAgentSecretSet)
	s.mux.HandleFunc("DELETE /api/external-agents/{name}/secrets/{variable}", s.externalAgentSecretDelete)
}

// externalAgentsGet answers GET /api/external-agents[?root=]: the entries, what
// this machine has, the projects permitted to use one, and — when the request
// names a root — whether that root is one of them.
func (s *Server) externalAgentsGet(w http.ResponseWriter, r *http.Request) {
	params := map[string]any{}
	if root := r.URL.Query().Get("root"); root != "" {
		params["root"] = root
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/external_agents", params, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// externalAgentsPut answers PUT /api/external-agents: the whole set, one entry
// per name, a null removing it. The body is the method's params verbatim — the
// engine owns validation — and it takes the routing lock, because which
// program a start runs on and the routing a turn uses are resolved together.
func (s *Server) externalAgentsPut(w http.ResponseWriter, r *http.Request) {
	params, ok := externalAgentParams(w, r)
	if !ok {
		return
	}
	s.fleet.routingMu.Lock()
	raw, err := s.fleet.controlCall(r.Context(), "config/set_external_agents", params, false)
	s.fleet.routingMu.Unlock()
	if err != nil {
		writeErr(w, err)
		return
	}
	// No detail: a command line can hold anything, and AuditEvent has no field
	// that could hold what one holds.
	s.fleet.auditf(AuditEvent{Event: AuditExternalAgentsChanged, OwnerID: DefaultOwnerID})
	writeRaw(w, raw)
}

// externalAgentProbe answers POST /api/external-agents/probe: a name, or a
// candidate entry that is not stored yet. It runs outside the routing lock and
// on its own bounded context: a probe starts a program, and holding the lock
// for that would stall every other routing edit until it returned.
func (s *Server) externalAgentProbe(w http.ResponseWriter, r *http.Request) {
	params, ok := externalAgentParams(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), externalAgentProbeTimeout)
	defer cancel()
	raw, err := s.fleet.controlCall(ctx, "config/probe_external_agent", params, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// externalAgentsAllow answers PUT /api/external-agents/projects: whether one
// project's own starts may run on an external agent. The root must be a project
// this daemon holds, so the Studio cannot permit a directory nobody added.
func (s *Server) externalAgentsAllow(w http.ResponseWriter, r *http.Request) {
	var body contract.ExternalAgentsAllow
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := s.fleet.registeredProject(body.Root); err != nil {
		writeErr(w, err)
		return
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/allow_external_agents",
		map[string]any{"root": body.Root, "allowed": body.Allowed}, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	event := AuditExternalAgentsRevoked
	if body.Allowed {
		event = AuditExternalAgentsAllowed
	}
	s.fleet.auditf(AuditEvent{Event: event, OwnerID: DefaultOwnerID, Detail: body.Root})
	writeRaw(w, raw)
}

// externalAgentSecretSet answers PUT /api/external-agents/{name}/secrets/{variable}.
func (s *Server) externalAgentSecretSet(w http.ResponseWriter, r *http.Request) {
	var body contract.ExternalAgentSecret
	if !decodeJSON(w, r, &body) {
		return
	}
	s.setExternalAgentSecret(w, r, body.Value)
}

// externalAgentSecretDelete answers the same DELETE: it carries no body,
// because a value is what a PUT adds.
func (s *Server) externalAgentSecretDelete(w http.ResponseWriter, r *http.Request) {
	s.setExternalAgentSecret(w, r, "")
}

// setExternalAgentSecret forwards one variable, and records which one it was.
// The value goes one way: it reaches the child and nothing else — not the
// audit record, and not an answer the caller could read it back from. An empty
// value is the delete the child already understands.
func (s *Server) setExternalAgentSecret(w http.ResponseWriter, r *http.Request, value string) {
	name, variable := r.PathValue("name"), r.PathValue("variable")
	raw, err := s.fleet.controlCall(r.Context(), "config/set_external_agent_secret",
		map[string]any{"name": name, "variable": variable, "value": value}, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	event := AuditExternalAgentSecretSet
	if value == "" {
		event = AuditExternalAgentSecretDeleted
	}
	s.fleet.auditf(AuditEvent{Event: event, OwnerID: DefaultOwnerID, Detail: name + ":" + variable})
	writeRaw(w, raw)
}

// externalAgentNamePattern is the shape plan 1's engine accepts for an entry's
// name: lower-case, digits and dashes, at most 32 characters. A project default
// and a request are held to it because the engine would refuse the name they
// spelled otherwise.
var externalAgentNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ErrSpawnAgent is a spawn refused for its agent, before any side effect: the
// code lets a client branch on the reason (permission, missing program, an old
// marshal) without parsing the sentence.
type ErrSpawnAgent struct{ Code, Message string }

func (e ErrSpawnAgent) Error() string { return e.Message }

// spawnAgentChoice resolves a person's choice: the request's, else the
// project's, with MarshalAgent and "" both Marshal's own.
func spawnAgentChoice(requested, projectDefault string) string {
	choice := requested
	if choice == "" {
		choice = projectDefault
	}
	if choice == contract.MarshalAgent {
		return ""
	}
	return choice
}

// checkSpawnAgent answers the agent's title, or an ErrSpawnAgent refusing the
// start before anything is created.
//
// The answer is read first because the title it reports is what the refusals
// below name the agent by; the rules are then applied in the order that answers
// the person best — a project that runs in a workspace cannot run an external
// agent whatever the entry says, an old marshal cannot answer at all, and only
// then is the entry itself the reason. Any other failure of the call is
// returned as it is: the bridge could not learn what it needs, and that is not
// a refusal about the agent.
func (f *Fleet) checkSpawnAgent(ctx context.Context, root, agent, workspace string) (string, error) {
	if agent == "" || agent == contract.MarshalAgent {
		return "", nil
	}
	if workspace == "" {
		workspace = f.ws.ProjectSettingsFor(root).Workspace
	}
	raw, callErr := f.controlCall(ctx, "config/external_agents", map[string]any{"root": root}, false)
	var answer contract.ExternalAgents
	if callErr == nil {
		if err := json.Unmarshal(raw, &answer); err != nil {
			return "", fmt.Errorf("bridge: decode the external agents answer: %w", err)
		}
	}
	entry, configured := answer.Agents[agent]
	// The name stands in for the title when the answer does not carry one: a
	// refusal still has to say which agent it is about.
	title := entry.Title
	if title == "" {
		title = agent
	}
	if workspace != "" {
		return "", ErrSpawnAgent{Code: contract.SpawnAgentWorkspace,
			Message: title + " runs on this machine only. This project's agents run in a workspace."}
	}
	if callErr != nil {
		var unsupported ErrUnsupported
		if errors.As(callErr, &unsupported) {
			return "", ErrSpawnAgent{Code: contract.SpawnAgentUnsupported,
				Message: "This daemon's marshal cannot run external agents yet."}
		}
		return "", callErr
	}
	if !configured {
		return "", ErrSpawnAgent{Code: contract.SpawnAgentUnknown, Message: agent + " is not configured."}
	}
	if entry.Problem != "" {
		return "", ErrSpawnAgent{Code: contract.SpawnAgentUnknown, Message: entry.Problem}
	}
	if !answer.Allowed {
		return "", ErrSpawnAgent{Code: contract.SpawnAgentNotAllowed,
			Message: title + " may not run in " + filepath.Base(root) + " yet."}
	}
	return title, nil
}

// externalAgentParams reads a body as the method's params verbatim, as the
// models routes do: the engine owns validation, so the bridge does not restate
// the schema. It writes 400 and returns false on a body that is not JSON.
func externalAgentParams(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	var body map[string]json.RawMessage
	if !decodeJSON(w, r, &body) {
		return nil, false
	}
	params := make(map[string]any, len(body))
	for k, v := range body {
		params[k] = v
	}
	return params, true
}
