package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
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
	s.mux.HandleFunc("PUT /api/external-agents/{name}/accounts/{account}", s.externalAgentAccountSet)
	s.mux.HandleFunc("DELETE /api/external-agents/{name}/accounts/{account}", s.externalAgentAccountDelete)
	s.mux.HandleFunc("PUT /api/external-agents/{name}/owner", s.externalAgentOwnerSet)
	s.externalAgentRegistryRoutes()
}

// externalAgentRegistryFetchTimeout bounds a fetch of the ACP registry. It is
// the one route here that waits on the network: the child downloads the
// protocol's list, and a slow machine still answers inside this.
const externalAgentRegistryFetchTimeout = 90 * time.Second

// The codes of the child's two registry refusals (internal/acp/agent_registry.go):
// the registry moved on since the person was shown it, and another install is
// running on this machine. The bridge reads them from the error's data — never
// from its prose — and answers 409, so a client acts on the code.
const (
	codeRegistryChanged = "registry_changed"
	codeInstallRunning  = "install_running"
)

// externalAgentRegistryRoutes registers the ACP registry's surface: the list as
// this machine has it, a fetch when a person asks for one, the one install that
// may run, and the way back to the version it replaced. They hang off /api/, so
// /mcp can never reach one.
func (s *Server) externalAgentRegistryRoutes() {
	s.mux.HandleFunc("GET /api/external-agents/registry", s.externalAgentRegistry)
	s.mux.HandleFunc("POST /api/external-agents/registry/fetch", s.externalAgentRegistryFetch)
	s.mux.HandleFunc("POST /api/external-agents/registry/install", s.externalAgentRegistryInstall)
	s.mux.HandleFunc("GET /api/external-agents/registry/install", s.externalAgentInstallStatus)
	s.mux.HandleFunc("DELETE /api/external-agents/registry/install", s.externalAgentInstallCancel)
	s.mux.HandleFunc("POST /api/external-agents/registry/rollback", s.externalAgentRollback)
}

// externalAgentRegistry answers GET /api/external-agents/registry: the registry
// as it was last fetched, and what can be installed here. It fetches nothing —
// browsing is an act, and opening a screen is not one.
func (s *Server) externalAgentRegistry(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.controlCall(r.Context(), "config/agent_registry", map[string]any{}, false)
	if err != nil {
		s.writeRegistryErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// externalAgentRegistryFetch answers POST /api/external-agents/registry/fetch:
// the registry, fetched afresh. It is a state-changing request — it writes the
// cache — so the web guard covers it, and it is bounded because it waits on the
// network.
func (s *Server) externalAgentRegistryFetch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), externalAgentRegistryFetchTimeout)
	defer cancel()
	raw, err := s.fleet.controlCall(ctx, "config/agent_registry",
		map[string]any{"fetch": true}, false)
	if err != nil {
		s.writeRegistryErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// externalAgentRegistryInstall answers POST /api/external-agents/registry/install:
// the one entry a person confirmed, forwarded as it was sent, answered at once
// with the install's first progress. The install itself runs on the child, so a
// lost answer is followed by reading the progress, never by sending this again.
func (s *Server) externalAgentRegistryInstall(w http.ResponseWriter, r *http.Request) {
	var body contract.AgentInstallRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	// An install is a side effect the bridge starts on its own: it downloads an
	// archive, verifies it and writes an entry under the data directory. It
	// therefore reserves with the drain coordinator before the child is asked for
	// anything, so a fenced bridge starts no install at all.
	res, gateErr := s.fleet.admitEffect(intakeKey{Surface: intakeSurfaceInstall, ID: "install:" + body.ID + "@" + body.Version})
	if gateErr != nil {
		s.writeRegistryErr(w, gateErr)
		return
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/install_external_agent",
		map[string]any{"id": body.ID, "version": body.Version,
			"archive": body.Archive, "sha256": body.SHA256}, false)
	if err != nil {
		s.fleet.settleEffect(res)
		s.writeRegistryErr(w, err)
		return
	}
	// The child accepted the install; it has not finished one. That answer is the
	// provably resumable boundary this launch releases at: the install is now the
	// child's own record, which config/agent_install reports and the status route
	// audits, so a drain that follows can say what the work was without the bridge
	// holding it in memory. The audit is written when the status route first sees
	// it done, so a download that fails or is cancelled is never recorded as an
	// installed agent.
	s.fleet.settleEffect(res)
	s.rememberInstall(body, raw)
	writeRaw(w, raw)
}

// The states an install ends in, as the child names them: the one that wrote
// an entry, and the two that never became an install.
const (
	stateInstallDone      = "done"
	stateInstallFailed    = "failed"
	stateInstallCancelled = "cancelled"
)

// acceptedInstall is one install this bridge forwarded and has not yet seen
// end: the version it was for, and the line its audit will carry.
type acceptedInstall struct {
	Version string
	Detail  string // the entry, its version, and the start of the checksum
}

// installProgress is the part of an install's answer the bridge reads: which
// install it is, and how far it has got.
type installProgress struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	State   string `json:"state"`
}

// installEnded reports whether a state is one an install does not leave.
func installEnded(state string) bool {
	switch state {
	case stateInstallDone, stateInstallFailed, stateInstallCancelled:
		return true
	}
	return false
}

// rememberInstall keeps an accepted install until the status route sees it
// end. An answer that is already over is not kept: there is nothing left to
// audit, and one that was refused before it began leaves no record either.
func (s *Server) rememberInstall(req contract.AgentInstallRequest, raw []byte) {
	if req.ID == "" {
		return
	}
	s.installsMu.Lock()
	defer s.installsMu.Unlock()
	if s.acceptedInstalls == nil {
		s.acceptedInstalls = make(map[string]acceptedInstall)
	}
	var answer installProgress
	if err := json.Unmarshal(raw, &answer); err != nil || installEnded(answer.State) {
		delete(s.acceptedInstalls, req.ID)
		return
	}
	// The audit names the entry, its version and the start of the checksum
	// that was confirmed: no full checksum, and no archive address to hold on
	// to.
	s.acceptedInstalls[req.ID] = acceptedInstall{Version: req.Version, Detail: installDetail(req)}
}

// auditEndedInstall writes the audit of an accepted install the first time the
// status route reports it done, and forgets the install once it has ended.
// A failed or cancelled install is dropped unaudited.
func (s *Server) auditEndedInstall(raw []byte) {
	var answer installProgress
	if err := json.Unmarshal(raw, &answer); err != nil || answer.ID == "" {
		return
	}
	s.installsMu.Lock()
	pending, ok := s.acceptedInstalls[answer.ID]
	if ok && installEnded(answer.State) {
		delete(s.acceptedInstalls, answer.ID)
	}
	s.installsMu.Unlock()
	if !ok || answer.State != stateInstallDone || answer.Version != pending.Version {
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditExternalAgentInstalled,
		OwnerID: DefaultOwnerID, Detail: pending.Detail})
}

// externalAgentInstallStatus answers GET /api/external-agents/registry/install:
// the running install, or the last one this process ran, or null. An install
// this bridge forwarded is audited here, when it is first seen done.
func (s *Server) externalAgentInstallStatus(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.controlCall(r.Context(), "config/agent_install", map[string]any{}, false)
	if err != nil {
		s.writeRegistryErr(w, err)
		return
	}
	s.auditEndedInstall(raw)
	writeRaw(w, raw)
}

// externalAgentInstallCancel answers DELETE /api/external-agents/registry/install:
// it ends the install that is running, and answers nothing.
func (s *Server) externalAgentInstallCancel(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.controlCall(r.Context(), "config/cancel_agent_install", map[string]any{}, false)
	if err != nil {
		s.writeRegistryErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// externalAgentRollback answers POST /api/external-agents/registry/rollback:
// the agent to point back at the version it replaced.
func (s *Server) externalAgentRollback(w http.ResponseWriter, r *http.Request) {
	var body contract.AgentRollback
	if !decodeJSON(w, r, &body) {
		return
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/rollback_external_agent",
		map[string]any{"agent": body.Agent}, false)
	if err != nil {
		s.writeRegistryErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditExternalAgentRolledBack,
		OwnerID: DefaultOwnerID, Detail: body.Agent})
	writeRaw(w, raw)
}

// writeRegistryErr writes a refusal a registry method names by code as 409, and
// leaves every other error to writeErr as the rest of the routes do.
func (s *Server) writeRegistryErr(w http.ResponseWriter, err error) {
	var coded *childError
	if errors.As(err, &coded) {
		code, message, ok := coded.refusal()
		switch {
		case ok && code == codeRegistryChanged, ok && code == codeInstallRunning:
			writeJSON(w, http.StatusConflict, map[string]string{"error": message, "code": code})
			return
		}
	}
	writeErr(w, err)
}

// installDetail is the audit's one line about a confirmed install: the entry,
// its version, and the first twelve characters of the checksum — enough to tell
// two releases apart, and deliberately not the whole one.
func installDetail(req contract.AgentInstallRequest) string {
	detail := req.ID + " " + req.Version
	if sum := req.SHA256; sum != "" {
		if len(sum) > 12 {
			sum = sum[:12]
		}
		detail += " " + sum
	}
	return detail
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
	// A client cannot name an owner: only the person this request is
	// attributed to is saved as the owner of a personal agent it adds. The
	// current entries are read under the same routing lock as the write, so a
	// concurrent PUT cannot leave a personal entry unowned, and a read that
	// fails refuses the write rather than adding it with no limit.
	s.fleet.routingMu.Lock()
	defer s.fleet.routingMu.Unlock()
	delete(params, "owners")
	owners, err := s.personalAgentOwners(r.Context(), params)
	if err != nil {
		writeErr(w, err)
		return
	}
	if len(owners) > 0 {
		params["owners"] = owners
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/set_external_agents", params, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	// No detail: a command line can hold anything, and AuditEvent has no field
	// that could hold what one holds.
	s.fleet.auditf(AuditEvent{Event: AuditExternalAgentsChanged, OwnerID: DefaultOwnerID})
	writeRaw(w, raw)
}

// personalAgentOwners answers, for each entry params adds, or makes a personal
// agent's command, that is of a personal agent (one whose maker forbids sharing
// a sign-in), the login of the person who asked for it, so the daemon can
// limit it to them in the same write. An entry already a personal agent keeps
// its ownership, because its owner may have turned the limit off. It answers
// nil when the request names no person; a read of the current entries that
// fails is that error.
func (s *Server) personalAgentOwners(ctx context.Context, params map[string]any) (map[string]string, error) {
	actor := requestActor(ctx)
	if actor == nil || actor.Kind != ActorPerson || strings.TrimSpace(actor.Name) == "" {
		return nil, nil
	}
	rawAgents, ok := params["agents"].(json.RawMessage)
	if !ok || len(rawAgents) == 0 {
		return nil, nil
	}
	var writes map[string]json.RawMessage
	if err := json.Unmarshal(rawAgents, &writes); err != nil {
		return nil, nil
	}
	raw, err := s.fleet.controlCall(ctx, "config/external_agents", map[string]any{}, false)
	if err != nil {
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrCoordinatorUnavailable, err)
	}
	var answer contract.ExternalAgents
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, fmt.Errorf("%w: decode the external agents answer: %v", ErrCoordinatorUnavailable, err)
	}
	personalCommand := map[string]bool{}
	for _, detected := range answer.Detected {
		if detected.Personal {
			personalCommand[filepath.Base(strings.TrimSpace(detected.Command))] = true
		}
	}
	for _, entry := range answer.Agents {
		if entry.Personal {
			personalCommand[filepath.Base(strings.TrimSpace(entry.Command))] = true
		}
	}
	owners := map[string]string{}
	for name, rawWrite := range writes {
		if strings.Contains(name, "@") || string(rawWrite) == "null" {
			continue
		}
		var write struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(rawWrite, &write); err != nil {
			continue
		}
		command := filepath.Base(strings.TrimSpace(write.Command))
		if command == "" || command == "." || !personalCommand[command] {
			continue
		}
		if existing, exists := answer.Agents[name]; exists && existing.Personal {
			continue
		}
		owners[name] = actor.Name
	}
	return owners, nil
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
// name: lower-case, digits and dashes, at most 32 characters, optionally @ one
// of its accounts. A project default and a request are held to it because the
// engine would refuse the name they spelled otherwise.
var externalAgentNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}(@[a-z0-9][a-z0-9-]{0,31})?$`)

// externalAgentAccountSet answers PUT /api/external-agents/{name}/accounts/{account}.
// A field the body omits is left as it was stored: decoding into pointers is
// what tells an omitted field from an empty one.
func (s *Server) externalAgentAccountSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Label     *string `json:"label"`
		Person    *string `json:"person"`
		OwnerOnly *bool   `json:"ownerOnly"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.OwnerOnly != nil && *body.OwnerOnly && s.refuseUntrustedOwner(w) {
		return
	}
	s.setExternalAgentAccount(w, r, body.Label, body.Person, body.OwnerOnly, false)
}

// externalAgentOwnerSet answers PUT /api/external-agents/{name}/owner: whose
// the agent's own sign-in is. An omitted field is left as it was.
func (s *Server) externalAgentOwnerSet(w http.ResponseWriter, r *http.Request) {
	var body contract.ExternalAgentOwnerUpdate
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.OwnerOnly != nil && *body.OwnerOnly && s.refuseUntrustedOwner(w) {
		return
	}
	s.setExternalAgentAccount(w, r, nil, body.Person, body.OwnerOnly, false)
}

// refuseUntrustedOwner writes 409 when this listener cannot tell who is asking,
// and answers whether it did: limiting a sign-in to its owner would leave
// nobody able to send on it.
func (s *Server) refuseUntrustedOwner(w http.ResponseWriter) bool {
	trusted, reason := s.webIdentity.Trusted()
	if trusted {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]string{"error": "Marshal cannot tell who is asking here, so nobody could send messages: " + reason})
	return true
}

// externalAgentAccountDelete answers DELETE on the same path: it removes the
// account from the config and keeps its folder.
func (s *Server) externalAgentAccountDelete(w http.ResponseWriter, r *http.Request) {
	s.setExternalAgentAccount(w, r, nil, nil, nil, true)
}

// setExternalAgentAccount forwards one account write and records which account
// it was. Only the fields the caller sent are forwarded.
func (s *Server) setExternalAgentAccount(w http.ResponseWriter, r *http.Request, label, person *string, ownerOnly *bool, remove bool) {
	name, account := r.PathValue("name"), r.PathValue("account")
	params := map[string]any{"name": name, "account": account, "remove": remove}
	if label != nil {
		params["label"] = *label
	}
	if person != nil {
		params["person"] = *person
	}
	if ownerOnly != nil {
		params["ownerOnly"] = *ownerOnly
	}
	s.fleet.routingMu.Lock()
	raw, err := s.fleet.controlCall(r.Context(), "config/set_external_agent_account", params, false)
	s.fleet.routingMu.Unlock()
	if err != nil {
		writeErr(w, err)
		return
	}
	event := AuditExternalAgentAccountSet
	if remove {
		event = AuditExternalAgentAccountRemoved
	}
	detail := name + "@" + account
	if account == "" {
		detail = name
	}
	s.fleet.auditf(AuditEvent{Event: event, OwnerID: DefaultOwnerID, Detail: detail})
	writeRaw(w, raw)
}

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
// start before anything is created. It fills the project's default workspace
// when the start names none, then hands the check to checkExternalAgent, whose
// order of rules answers the person best — a project that runs in a workspace
// cannot run an external agent whatever the entry says, an old marshal cannot
// answer at all, and only then is the entry itself the reason. Any other
// failure of the call is returned as it is: the bridge could not learn what it
// needs, and that is not a refusal about the agent.
func (f *Fleet) checkSpawnAgent(ctx context.Context, root, agent, workspace string) (string, error) {
	if agent == "" || agent == contract.MarshalAgent {
		return "", nil
	}
	if workspace == "" {
		workspace = f.ws.ProjectSettingsFor(root).Workspace
	}
	entry, err := f.checkExternalAgent(ctx, root, agent, workspace)
	if err != nil {
		return "", err
	}
	title := entry.Title
	if title == "" {
		title = agent
	}
	return title, nil
}

// checkExternalAgent answers the named agent's entry, or an ErrSpawnAgent
// refusing it. workspace is the container workspace the start really uses, ""
// for none: unlike checkSpawnAgent it never reads the project's default.
func (f *Fleet) checkExternalAgent(ctx context.Context, root, agent, workspace string) (contract.ExternalAgent, error) {
	raw, callErr := f.controlCall(ctx, "config/external_agents", map[string]any{"root": root}, false)
	var answer contract.ExternalAgents
	if callErr == nil {
		if err := json.Unmarshal(raw, &answer); err != nil {
			return contract.ExternalAgent{}, fmt.Errorf("bridge: decode the external agents answer: %w", err)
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
		return contract.ExternalAgent{}, ErrSpawnAgent{Code: contract.SpawnAgentWorkspace,
			Message: title + " runs on this machine only. This project's agents run in a workspace."}
	}
	if callErr != nil {
		var unsupported ErrUnsupported
		if errors.As(callErr, &unsupported) {
			return contract.ExternalAgent{}, ErrSpawnAgent{Code: contract.SpawnAgentUnsupported,
				Message: "This daemon's marshal cannot run external agents yet."}
		}
		return contract.ExternalAgent{}, callErr
	}
	if !configured {
		return contract.ExternalAgent{}, ErrSpawnAgent{Code: contract.SpawnAgentUnknown, Message: agent + " is not configured."}
	}
	if entry.Problem != "" {
		return contract.ExternalAgent{}, ErrSpawnAgent{Code: contract.SpawnAgentUnknown, Message: entry.Problem}
	}
	if !answer.Allowed {
		return contract.ExternalAgent{}, ErrSpawnAgent{Code: contract.SpawnAgentNotAllowed,
			Message: title + " may not run in " + filepath.Base(root) + " yet."}
	}
	return entry, nil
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
