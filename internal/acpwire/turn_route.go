package acpwire

// TurnRouting is one turn's own model route, carried on session/prompt by a
// supervising connection (the Factory bridge) for a turn admitted on one route
// of an approved provider pool: the turn runs on that route while the session
// keeps its own route and identity (factory provider pools design). A viewer's
// prompt carrying one is refused.
type TurnRouting struct {
	// Model is the canonical "<provider>/<model>" the turn runs on.
	Model string `json:"model"`
	// Thinking is the effort the turn starts at ("" for none).
	Thinking string `json:"thinking,omitempty"`
}
