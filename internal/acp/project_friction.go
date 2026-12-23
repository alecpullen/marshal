package acp

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/postmortem"
)

// projectFriction reviews the receiving child's project; history failures fail the call.
func (h *agentHost) projectFriction(ctx context.Context, params json.RawMessage) (any, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	database, projectID, err := h.openProjectReadDB()
	if err != nil {
		return nil, err
	}
	if database == nil {
		return postmortem.ReviewFriction(ctx, nil, home, h.projectRoot, time.Now())
	}
	defer database.Close()
	root, err := database.ProjectRoot(projectID)
	if err != nil {
		return nil, err
	}
	return postmortem.ReviewFriction(ctx, database, home, root, time.Now())
}

// frictionExampleParams decodes project/friction_example's FrictionRef with a
// pointer index so a missing index is distinguishable from index 0.
type frictionExampleParams struct {
	SessionID string `json:"sessionId"`
	Revision  string `json:"revision"`
	Signal    string `json:"signal"`
	Index     *int   `json:"index"`
}

// projectFrictionExample reads one verified example; it sends no text if unavailable.
func (h *agentHost) projectFrictionExample(ctx context.Context, params json.RawMessage) (any, error) {
	var p frictionExampleParams
	if err := decodeParams(params, &p, acpwire.MethodProjectFrictionExample); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	signal := postmortem.FrictionSignal(p.Signal)
	if p.SessionID == "" || p.Revision == "" {
		return nil, invalidParamsError("sessionId and revision are required")
	}
	if p.Index == nil || *p.Index < 0 {
		return nil, invalidParamsError("index is required and must not be negative")
	}
	if signal != postmortem.FrictionParseFailure && signal != postmortem.FrictionOutputLimit {
		return nil, invalidParamsError("unsupported friction signal")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	database, projectID, err := h.openProjectReadDB()
	if err != nil {
		return nil, err
	}
	if database == nil {
		return postmortem.FrictionExcerpt{}, nil
	}
	defer database.Close()
	root, err := database.ProjectRoot(projectID)
	if err != nil {
		return nil, err
	}
	return postmortem.ReadFrictionExcerpt(ctx, database, home, root, postmortem.FrictionRef{
		SessionID: p.SessionID,
		Revision:  p.Revision,
		Signal:    signal,
		Index:     *p.Index,
	})
}
