package acpwire

import "context"

// UsageDriver is the trusted dispatch metadata that attributes provider usage
// to Factory work: the item, the approval revision it ran under, the effect
// that dispatched the turn, and the phase of the item's lifecycle.
//
// It is sent on the supervising connection only (the bridge); a viewer's input
// carrying it is refused. A manual turn carries none, so it is never charged
// to an effect.
type UsageDriver struct {
	ItemID           string `json:"itemId,omitempty"`
	ApprovalRevision uint64 `json:"approvalRevision,omitempty"`
	EffectID         string `json:"effectId,omitempty"`
	Phase            string `json:"phase,omitempty"`
}

// The lifecycle phases a Factory item's usage is attributed to. A continuation
// keeps the phase of the effect it continues.
const (
	UsagePhaseImplement = "implement"
	UsagePhaseReview    = "review"
	UsagePhaseSynthesis = "synthesis"
)

// IsZero reports whether the metadata names nothing.
func (d UsageDriver) IsZero() bool {
	return d.ItemID == "" && d.ApprovalRevision == 0 && d.EffectID == "" && d.Phase == ""
}

type usageDriverKey struct{}

// WithUsageDriver attaches d to ctx so a turn started from that context carries
// the attribution into its metrics. A zero driver changes nothing.
func WithUsageDriver(ctx context.Context, d UsageDriver) context.Context {
	if d.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, usageDriverKey{}, d)
}

// UsageDriverFromContext returns the dispatch metadata attached to ctx, when
// there is one.
func UsageDriverFromContext(ctx context.Context) (UsageDriver, bool) {
	if ctx == nil {
		return UsageDriver{}, false
	}
	d, ok := ctx.Value(usageDriverKey{}).(UsageDriver)
	return d, ok && !d.IsZero()
}
