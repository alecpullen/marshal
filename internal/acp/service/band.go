package service

import (
	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/strutil"
)

// BandEvidence is the optional supervision evidence the band carries, read
// from the selected source state. It copies no child state, workspace
// internals or prompt, and a field the source does not know stays nil or
// empty: unknown evidence is omitted, never guessed.
type BandEvidence struct {
	Children        *[]acpwire.WireChildSummary
	Model, Provider string
	Effort          string
	EstimatedTokens *int
	MaxTokens       *int
	// Waiting are the messages a person sent that the agent has not read yet,
	// oldest first; nil when there are none.
	Waiting []string
}

// BandEvidenceOf reads the band's optional evidence from src. The child
// roster is always reported for a live source, so a confirmed empty roster
// is an empty list rather than nil. A route that names no model and a
// context pack with no usage report nothing at all.
func BandEvidenceOf(src *session.State) BandEvidence {
	if src == nil {
		return BandEvidence{}
	}
	subs := SubagentsOf(src.Subagents())
	children := make([]acpwire.WireChildSummary, 0, len(subs))
	for _, v := range subs {
		children = append(children, acpwire.WireChildSummary{
			ID:        v.ID,
			Status:    v.Status,
			Label:     strutil.ScrubText(v.Label),
			Headline:  strutil.ScrubText(v.Headline),
			Model:     v.Model,
			Provider:  v.Provider,
			Drillable: v.Drill != nil,
		})
	}
	ev := BandEvidence{Children: &children}
	if route, ok := src.DisplayRoute(); ok {
		ev.Model, ev.Provider = route.Model, route.Provider
		if src.IsExternalRoute() {
			ev.Effort = route.Thinking
		}
	}
	usage := src.ContextPack().TokenUsage
	if usage.EstimatedTokens > 0 {
		estimated := usage.EstimatedTokens
		ev.EstimatedTokens = &estimated
	}
	if usage.MaxTokens > 0 {
		maxTokens := usage.MaxTokens
		ev.MaxTokens = &maxTokens
	}
	for _, text := range src.WaitingSteering() {
		ev.Waiting = append(ev.Waiting, strutil.ScrubText(text))
	}
	return ev
}

// ApplyBandEvidence sets the evidence on the tree's band node. The band is
// the node with the fixed ID outside roots; a tree without one is left as it
// is.
func ApplyBandEvidence(tree *acpwire.WireTree, ev BandEvidence) {
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		if n.ID != acpwire.BandID || n.Band == nil {
			continue
		}
		n.Band.Children = ev.Children
		n.Band.Model = ev.Model
		n.Band.Provider = ev.Provider
		n.Band.Effort = ev.Effort
		n.Band.EstimatedTokens = ev.EstimatedTokens
		n.Band.MaxTokens = ev.MaxTokens
		n.Band.Waiting = ev.Waiting
		return
	}
}
