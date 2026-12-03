package app

import (
	"marshal/internal/agent"
	"marshal/internal/imagepayload"
	"marshal/internal/llm/provider/modelcache"
)

// visionWiring is everything a runner needs to carry images: the store that
// resolves its refs at send time, and the shared record of which
// provider/model pairs have refused image input.
//
// It lives on the routedProviderResolver because every runner that is not the
// conversation's root — agent.run children, swarm and pipeline role runners,
// the plan author — is built from that resolver. A runner built without it has
// a nil ImageSource, and a request that carries an image with a nil source
// fails in the encoder with ErrVisionUnsupported before anything is sent,
// which reads as a provider refusal. One copy, applied in one place, so a new
// runner builder cannot quietly leave a field out.
type visionWiring struct {
	// images is the content-addressed store image.view writes to. nil leaves
	// the runner's ImageSource unset rather than wrapping a nil pointer in a
	// non-nil interface.
	images *imagepayload.Store
	// overrides is the registry the root runner and the router read; a
	// rejection a child learns is the same fact the next turn resolves against.
	overrides *modelcache.Registry
	// save persists overrides; nil when the runtime has no data directory.
	save func(modelcache.CapabilityOverrides) error
	// configHash must be the root runner's function: the write has to match
	// the router's read or a learned rejection never expires with a repointed
	// endpoint.
	configHash func(providerName string) string
}

// apply wires a runner. Nil-safe: a construction-only fixture that carries no
// wiring leaves the runner as it was.
func (v *visionWiring) apply(r *agent.Runner) {
	if v == nil || r == nil {
		return
	}
	if v.images != nil {
		r.ImageSource = v.images
	}
	r.VisionOverrides = v.overrides
	r.SaveVisionOverrides = v.save
	r.ProviderConfigHash = v.configHash
}

// applyVision wires a runner this resolver built a route for. Nil-safe on both
// the resolver and its wiring.
func (r *routedProviderResolver) applyVision(run *agent.Runner) {
	if r == nil {
		return
	}
	r.vision.apply(run)
}
