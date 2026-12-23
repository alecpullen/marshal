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

// frictionExampleRef decodes the FrictionRef nested under the params' "ref"
// key, matching the wire shape the bridge forwards. The pointer index keeps a
// missing index distinguishable from index 0.
type frictionExampleRef struct {
	SessionID string `json:"sessionId"`
	Revision  string `json:"revision"`
	Signal    string `json:"signal"`
	Index     *int   `json:"index"`
}

// frictionExampleParams is project/friction_example's params: the selector
// under "ref", as the bridge's HTTP request carries it.
type frictionExampleParams struct {
	Ref frictionExampleRef `json:"ref"`
}

// projectFrictionExample reads one verified example; it sends no text if unavailable.
func (h *agentHost) projectFrictionExample(ctx context.Context, params json.RawMessage) (any, error) {
	var p frictionExampleParams
	if err := decodeParams(params, &p, acpwire.MethodProjectFrictionExample); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	ref := p.Ref
	signal := postmortem.FrictionSignal(ref.Signal)
	if ref.SessionID == "" || ref.Revision == "" {
		return nil, invalidParamsError("sessionId and revision are required")
	}
	if ref.Index == nil || *ref.Index < 0 {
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
		SessionID: ref.SessionID,
		Revision:  ref.Revision,
		Signal:    signal,
		Index:     *ref.Index,
	})
}
