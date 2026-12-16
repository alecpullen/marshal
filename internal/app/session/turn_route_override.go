package session

// TurnRouteOverride is one turn's own model route, set by the daemon for a
// turn the Factory admitted on one route of an approved provider pool: the
// turn runs on that route while the session keeps its own route and identity
// (factory provider pools design).
type TurnRouteOverride struct {
	// Model is the canonical "<provider>/<model>" the turn runs on.
	Model string
	// Thinking is the effort the turn starts at ("" for none).
	Thinking string
}

// TurnRouteOverride returns the route the turn about to run was admitted on,
// or the zero value when the daemon set none.
func (s *State) TurnRouteOverride() TurnRouteOverride {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnRouteOverride
}

// SetTurnRouteOverride sets (the zero value clears) the route the turn about
// to run runs on: the runner resolves context and the model's reasoning
// controls at that route boundary and clears it once the turn settles.
func (s *State) SetTurnRouteOverride(o TurnRouteOverride) {
	s.mu.Lock()
	s.turnRouteOverride = o
	s.mu.Unlock()
}
