package session

// Waiting messages outlive the process that accepted them.
//
// A person's message typed while an agent works waits in memory until the next
// model request carries it. That wait can be long, and a restart during it used
// to lose the message silently. It is written to the session's database when it
// is accepted and removed when a model request has carried it, when the person
// takes it back, or when it is cleared. A session that starts again loads what
// was still waiting, so the next turn reads it in order.

// saveSteering writes every message a person sent that no model request has
// carried: those staged for the running turn, then those still queued. A
// session without a database writes nothing. A failed write is logged: the
// message still waits in memory. Callers hold neither steeringMu nor mu.
//
// steeringSaveMu is held across the read and the write together, so an older
// list can never be written over a newer one by two racing callers.
func (s *State) saveSteering() {
	if s == nil {
		return
	}
	s.steeringSaveMu.Lock()
	defer s.steeringSaveMu.Unlock()

	waiting := s.WaitingSteering()
	if s.db == nil || s.sessionID == "" {
		return
	}
	if err := s.db.SaveSteeringQueue(s.sessionID, waiting); err != nil {
		if s.logger != nil {
			s.logger.Warn("failed to save waiting messages", "error", err, "session_id", s.sessionID)
		}
	}
}

// WaitingSteering returns those same messages, oldest first, for a page to
// draw. It drains nothing.
func (s *State) WaitingSteering() []string {
	if s == nil {
		return nil
	}
	s.steeringMu.Lock()
	s.mu.Lock()
	out := make([]string, 0, len(s.steering.stagedMsgs)+len(s.steeringQueue))
	for i := range s.steering.stagedMsgs {
		st := &s.steering.stagedMsgs[i]
		if st.submitted || st.archived {
			continue
		}
		out = append(out, st.msg.Text)
	}
	for _, e := range s.steeringQueue {
		out = append(out, e.Text)
	}
	s.mu.Unlock()
	s.steeringMu.Unlock()
	if len(out) == 0 {
		return nil
	}
	return out
}
