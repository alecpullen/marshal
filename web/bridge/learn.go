package bridge

import (
	"net/http"

	"marshal/web/bridge/contract"
)

// The /learn draft and skill-type routes. Each resolves its session through
// librarySession (global scope on the control session, project scope on the
// project's own session), so the project is never taken from the caller.

// libraryDrafts lists the session's /learn drafts, pending and resolved, with
// each citation recomputed now.
func (s *Server) libraryDrafts(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := libraryScope(w, r.URL.Query().Get("scope"), r.URL.Query().Get("project"))
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), scope, project, "session/learn_drafts", map[string]any{"scope": scope})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// libraryDraftManual creates one pending draft with no model call from a named
// template or as a refinement of one refinable project skill.
func (s *Server) libraryDraftManual(w http.ResponseWriter, r *http.Request) {
	var body contract.SkillDraftManualBody
	if !decodeJSON(w, r, &body) {
		return
	}
	scope, project, ok := libraryScope(w, body.Scope, body.Project)
	if !ok {
		return
	}
	params := map[string]any{"scope": scope}
	if body.Template != "" {
		params["template"] = body.Template
	}
	if body.Target != "" {
		params["target"] = body.Target
	}
	raw, err := s.fleet.libraryCall(r.Context(), scope, project, "session/learn_manual", params)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// libraryDraftEdit replaces a pending draft's content or type when its
// revision still matches.
func (s *Server) libraryDraftEdit(w http.ResponseWriter, r *http.Request) {
	var body contract.SkillDraftEditBody
	if !decodeJSON(w, r, &body) {
		return
	}
	scope, project, ok := libraryScope(w, body.Scope, body.Project)
	if !ok {
		return
	}
	params := map[string]any{"id": body.ID, "revision": body.Revision}
	if body.Content != "" {
		params["content"] = body.Content
	}
	if body.Type != "" {
		params["type"] = body.Type
	}
	raw, err := s.fleet.libraryCall(r.Context(), scope, project, "session/learn_draft_edit", params)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// libraryDraftApply writes a pending draft's reviewed content into the trusted
// project's skill store after the person confirms the displayed content and
// destination.
func (s *Server) libraryDraftApply(w http.ResponseWriter, r *http.Request) {
	var body contract.SkillDraftApplyBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Content == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "content is required"})
		return
	}
	scope, project, ok := libraryScope(w, body.Scope, body.Project)
	if !ok {
		return
	}
	params := map[string]any{
		"id":       body.ID,
		"revision": body.Revision,
		"content":  body.Content,
	}
	if body.TargetPath != "" {
		params["targetPath"] = body.TargetPath
	}
	if body.AckStale {
		params["ackStale"] = true
	}
	raw, err := s.fleet.libraryCall(r.Context(), scope, project, "session/learn_draft_apply", params)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// libraryDraftDismiss marks a pending draft dismissed.
func (s *Server) libraryDraftDismiss(w http.ResponseWriter, r *http.Request) {
	s.libraryDraftResolve(w, r, "session/learn_draft_dismiss")
}

// libraryDraftRevert removes an applied new-skill file or restores the bytes a
// refinement replaced, while the target still matches.
func (s *Server) libraryDraftRevert(w http.ResponseWriter, r *http.Request) {
	s.libraryDraftResolve(w, r, "session/learn_draft_revert")
}

func (s *Server) libraryDraftResolve(w http.ResponseWriter, r *http.Request, method string) {
	var body contract.SkillDraftResolveBody
	if !decodeJSON(w, r, &body) {
		return
	}
	scope, project, ok := libraryScope(w, body.Scope, body.Project)
	if !ok {
		return
	}
	raw, err := s.fleet.libraryCall(r.Context(), scope, project, method, map[string]any{"id": body.ID})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}

// librarySkillType sets or changes a Marshal-managed copy's optional type.
func (s *Server) librarySkillType(w http.ResponseWriter, r *http.Request) {
	s.librarySkillTypeMethod(w, r, "session/skills_set_type")
}

// librarySkillUndoType restores the type the last change replaced.
func (s *Server) librarySkillUndoType(w http.ResponseWriter, r *http.Request) {
	s.librarySkillTypeMethod(w, r, "session/skills_undo_type")
}

func (s *Server) librarySkillTypeMethod(w http.ResponseWriter, r *http.Request, method string) {
	var body contract.SkillTypeBody
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Source == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "source is required"})
		return
	}
	scope, project, ok := libraryScope(w, body.Scope, body.Project)
	if !ok {
		return
	}
	if scope != "global" && scope != "project" {
		// A built-in or shared copy is read-only through Marshal; the agent
		// refuses it too and its sentence is what the Studio shows.
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "only Marshal-managed global and project copies can have their type changed",
		})
		return
	}
	params := map[string]any{"scope": scope, "source": body.Source, "type": body.Type}
	raw, err := s.fleet.libraryCall(r.Context(), scope, project, method, params)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeRaw(w, raw)
}
