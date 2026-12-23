package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/db"
	"marshal/internal/recall"
)

// openProjectReadDB opens the receiving child's project DB read-only and
// returns its project ID. An absent DB/project returns nil, zero, nil.
//
// It takes no path from the request: the project is the directory this child
// was started in, so a caller can neither redirect the read nor create a
// database by asking.
func (h *agentHost) openProjectReadDB() (*db.DB, int64, error) {
	if h.projectRoot == "" {
		return nil, 0, nil
	}
	path := db.Path(h.projectRoot)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	database, err := db.OpenReadOnly(path)
	if err != nil {
		return nil, 0, err
	}
	// The database anchors at the repo root the path resolved to, so the
	// lookup resolves the same way; a row registered under the raw directory
	// is still found.
	root := db.Root(h.projectRoot)
	project, err := database.GetProjectByRoot(root)
	if err != nil && root != h.projectRoot && errors.Is(err, db.ErrProjectNotFound) {
		project, err = database.GetProjectByRoot(h.projectRoot)
	}
	if err != nil {
		_ = database.Close()
		if errors.Is(err, db.ErrProjectNotFound) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	return database, project.ID, nil
}

// projectRecall searches stored history without selecting a runtime. An
// absent store returns an empty complete result, other failures are errors.
func (h *agentHost) projectRecall(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ProjectRecallParams
	if err := decodeParams(params, &p, acpwire.MethodProjectRecall); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	phrase := strings.TrimSpace(p.Query)
	if phrase == "" {
		return nil, invalidParamsError("recall query is required")
	}
	database, projectID, err := h.openProjectReadDB()
	if err != nil {
		return nil, err
	}
	if database == nil {
		return acpwire.RecallResult{}, nil
	}
	defer database.Close()
	return service.SearchProjectRecall(ctx, database, projectID, phrase, p.Cursor)
}

// projectRecallContext rechecks source and edge and returns bounded context
// or a coded unavailable error, with no transcript text on rejection.
func (h *agentHost) projectRecallContext(ctx context.Context, params json.RawMessage) (any, error) {
	var p acpwire.ProjectRecallContextParams
	if err := decodeParams(params, &p, acpwire.MethodProjectRecallContext); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	loadMore := p.LoadMore
	if loadMore != "" && loadMore != "before" && loadMore != "after" {
		return nil, invalidParamsError("loadMore must be before or after")
	}
	if loadMore == "" && p.Edge != nil {
		return nil, invalidParamsError("an edge is only accepted with loadMore before or after")
	}
	if loadMore != "" && p.Edge == nil {
		return nil, invalidParamsError("loadMore requires an edge")
	}
	database, projectID, err := h.openProjectReadDB()
	if err != nil {
		return nil, err
	}
	if database == nil {
		return nil, projectRecallError(recall.ErrSourceUnavailable)
	}
	defer database.Close()

	if loadMore == "" {
		resp, err := service.ReadProjectRecallContext(ctx, database, projectID, p.Ref, "")
		if err != nil {
			return nil, projectRecallError(err)
		}
		return resp, nil
	}
	// Expansion re-resolves the original hit first, so an edge is only opened
	// once the caller still has access to the result's own source and the edge
	// stays inside that same session, corpus and generation.
	center, err := service.ReadProjectRecallContext(ctx, database, projectID, p.Ref, "")
	if err != nil {
		return nil, projectRecallError(err)
	}
	edge := *p.Edge
	if !sameRecallCorpus(center.Ref, edge) {
		return nil, projectRecallError(recall.ErrSourceUnavailable)
	}
	resp, err := service.ReadProjectRecallContext(ctx, database, projectID, edge, loadMore)
	if err != nil {
		return nil, projectRecallError(err)
	}
	return resp, nil
}

// sameRecallCorpus reports whether edge names a turn in the same session,
// corpus (live or archived) and archived generation as center.
func sameRecallCorpus(center, edge acpwire.RecallRef) bool {
	if center.SessionID != edge.SessionID || center.Live != edge.Live {
		return false
	}
	if center.Live {
		return true
	}
	return center.GenerationID == edge.GenerationID &&
		center.GenerationSeq == edge.GenerationSeq
}

// projectRecallError maps an unavailable exact source to the coded refusal the
// bridge reports as Source unavailable. Every other error travels as a read
// failure so a storage fault is never mistaken for a missing turn.
func projectRecallError(err error) error {
	if errors.Is(err, recall.ErrSourceUnavailable) {
		return &acpwire.Error{Code: acpwire.CodeRecallSourceUnavailable, Message: "source unavailable"}
	}
	return err
}
