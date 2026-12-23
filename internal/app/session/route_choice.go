package session

// RouteChoice is the model a person chose for this session, a canonical
// "<provider>/<model>", and the effort to go with it. The zero value is no
// choice. A turn's own TurnRouteOverride comes before it.
type RouteChoice struct {
	Model    string
	Thinking string
}

// RouteChoice returns the model and effort chosen for this session, or the
// zero value when none was chosen.
func (s *State) RouteChoice() RouteChoice {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.routeChoice
}

// SetRouteChoice replaces the session's chosen model and effort; the zero
// value clears it.
func (s *State) SetRouteChoice(c RouteChoice) {
	s.mu.Lock()
	s.routeChoice = c
	s.mu.Unlock()
}
