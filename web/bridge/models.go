package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"marshal/web/bridge/contract"
)

// Section names recorded in the models_changed audit event's Detail.
const (
	sectionProviders   = "providers"
	sectionProviderKey = "provider_key"
	sectionRouting     = "routing"
	sectionOverrides   = "overrides"
)

// codeProviderExists is the refusal code a create-only provider write
// answers when the name is already taken. It is acpwire.CodeProviderExists,
// which web/ may not import.
const codeProviderExists = "provider_exists"

func (s *Server) modelsGet(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.controlCall(r.Context(), "config/get", nil, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// modelsMutation proxies one config/set_* method. The body is the
// method's params verbatim: the engine owns validation, so the bridge does
// not restate the schema.
//
// Only the section name reaches the audit log. Provider bodies can carry
// secrets, and AuditEvent has no field that could hold one.
func (s *Server) modelsMutation(section, method string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if !decodeJSON(w, r, &body) {
			return
		}
		params := make(map[string]any, len(body))
		for k, v := range body {
			params[k] = v
		}
		s.fleet.routingMu.Lock()
		raw, err := s.fleet.controlCall(r.Context(), method, params, false)
		s.fleet.routingMu.Unlock()
		if err != nil {
			writeErr(w, err)
			return
		}
		s.fleet.auditf(AuditEvent{Event: AuditModelsChanged, OwnerID: DefaultOwnerID, Detail: section})
		writeRaw(w, raw)
	}
}

func (s *Server) modelsProviderKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key string `json:"key"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	name := r.PathValue("name")
	if name == "" || body.Key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider name and key are required"})
		return
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/set_provider_key",
		map[string]any{"name": name, "key": body.Key}, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	// The provider name identifies what changed; the key is never logged.
	s.fleet.auditf(AuditEvent{Event: AuditModelsChanged, OwnerID: DefaultOwnerID,
		Detail: sectionProviderKey + ":" + name})
	writeRaw(w, raw)
}

// modelsTemplates relays the agent's provider catalog. The catalog is built
// into the agent, so it is read on every request rather than cached here; an
// agent too old to hold the method answers an empty list, which a client
// reads as "offer the blank form", not as broken.
//
// The read addresses the control session (`session = true`): on the agent,
// config/provider_templates is a settings method like the rest, and one that
// carries no sessionId is refused with invalid params (-32602), which would
// turn every catalog read into a 400 rather than the list.
func (s *Server) modelsTemplates(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.controlCall(r.Context(), "config/provider_templates", nil, true)
	if err != nil {
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			writeJSON(w, http.StatusOK, []contract.ProviderTemplate{})
			return
		}
		writeErr(w, err)
		return
	}
	var templates []contract.ProviderTemplate
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &templates); err != nil {
			writeErr(w, fmt.Errorf("bridge: decode the provider catalog: %w", err))
			return
		}
	}
	if templates == nil {
		templates = []contract.ProviderTemplate{}
	}
	writeJSON(w, http.StatusOK, templates)
}

// modelsCreateProvider answers POST /api/models/providers: one create-only
// write of a provider profile, credentials and static headers included. The
// body is the method's params verbatim — the engine owns validation, so the
// bridge does not restate the schema. A duplicate name is a 409 conflict and
// leaves the existing provider untouched.
func (s *Server) modelsCreateProvider(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if !decodeJSON(w, r, &body) {
		return
	}
	var name string
	if raw, ok := body["name"]; ok {
		if err := json.Unmarshal(raw, &name); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider name must be a string"})
			return
		}
	}
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider name is required"})
		return
	}
	params := make(map[string]any, len(body))
	for k, v := range body {
		params[k] = v
	}
	s.fleet.routingMu.Lock()
	raw, err := s.fleet.controlCall(r.Context(), "config/create_provider", params, false)
	s.fleet.routingMu.Unlock()
	if err != nil {
		var coded *childError
		if errors.As(err, &coded) {
			if code, message, ok := coded.refusal(); ok && code == codeProviderExists {
				writeJSON(w, http.StatusConflict, map[string]string{"error": message, "code": code})
				return
			}
		}
		writeErr(w, err)
		return
	}
	// The provider name identifies what changed; neither the key nor header
	// values are logged.
	s.fleet.auditf(AuditEvent{Event: AuditModelsChanged, OwnerID: DefaultOwnerID,
		Detail: sectionProviders + ":" + name})
	writeRaw(w, raw)
}

func (s *Server) modelsProbe(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if !decodeJSON(w, r, &body) {
		return
	}
	params := make(map[string]any, len(body))
	for k, v := range body {
		params[k] = v
	}
	raw, err := s.fleet.controlCall(r.Context(), "config/probe_provider", params, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

func (s *Server) modelsRoutes() {
	s.mux.HandleFunc("GET /api/models", s.modelsGet)
	s.mux.HandleFunc("POST /api/models/providers", s.modelsCreateProvider)
	s.mux.HandleFunc("PUT /api/models/providers", s.modelsMutation(sectionProviders, "config/set_providers"))
	s.mux.HandleFunc("PUT /api/models/providers/{name}/key", s.modelsProviderKey)
	s.mux.HandleFunc("PUT /api/models/routing", s.modelsMutation(sectionRouting, "config/set_routing"))
	s.mux.HandleFunc("PUT /api/models/overrides", s.modelsMutation(sectionOverrides, "config/set_overrides"))
	s.mux.HandleFunc("GET /api/models/templates", s.modelsTemplates)
	s.mux.HandleFunc("POST /api/models/probe", s.modelsProbe)
	s.mux.HandleFunc("GET /api/models/usage", s.modelsUsage)
	s.mux.HandleFunc("GET /api/models/providers/{name}/sign-in", s.modelsSignIn)
	s.mux.HandleFunc("POST /api/models/providers/{name}/sign-in", s.modelsSignIn)
	s.mux.HandleFunc("DELETE /api/models/providers/{name}/sign-in", s.modelsSignIn)
}

// modelsSignIn answers GET, POST and DELETE /api/models/providers/{name}/sign-in
// for one subscription provider. GET reads where the sign-in stands, POST
// starts one (a waiting one is answered with its own code), and DELETE cancels
// a waiting sign-in or otherwise signs the provider out. The agent owns the
// words; the bridge relays its answer unchanged.
func (s *Server) modelsSignIn(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "provider name is required"})
		return
	}
	action := "status"
	switch r.Method {
	case http.MethodPost:
		action = "start"
	case http.MethodDelete:
		raw, err := s.fleet.controlCall(r.Context(), "config/sign_in",
			map[string]any{"name": name, "action": "status"}, false)
		if err != nil {
			writeErr(w, err)
			return
		}
		var st contract.ProviderSignIn
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &st)
		}
		if st.State == "waiting" {
			action = "cancel"
		} else {
			action = "sign_out"
		}
	}
	s.fleet.routingMu.Lock()
	raw, err := s.fleet.controlCall(r.Context(), "config/sign_in",
		map[string]any{"name": name, "action": action}, false)
	s.fleet.routingMu.Unlock()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// modelsUsage answers the plan usage each configured model provider
// reports, straight from the session's host. The bridge keeps no cache: the
// agent's one-minute hold per provider is the rate limit.
//
// The read addresses the control session (`session = true`): on the agent,
// config/provider_usage is a settings method like the rest, and one that
// carries no sessionId is refused with invalid params (-32602), which would
// turn every usage read into a 400.
func (s *Server) modelsUsage(w http.ResponseWriter, r *http.Request) {
	raw, err := s.fleet.controlCall(r.Context(), "config/provider_usage", nil, true)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}
