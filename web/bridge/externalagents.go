package bridge

import (
	"context"
	"encoding/json"
	"net/http"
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
