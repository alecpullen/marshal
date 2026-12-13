package contract

// FactoryPause is a person's halt of a host's factory: whether it is set, when
// it was set, who set it and why. It is nil on a health read when the factory
// is not paused.
type FactoryPause struct {
	Paused bool   `json:"paused"`
	At     string `json:"at,omitempty"` // RFC3339, UTC
	By     string `json:"by,omitempty"` // empty records "operator"
	Reason string `json:"reason,omitempty"`
}
