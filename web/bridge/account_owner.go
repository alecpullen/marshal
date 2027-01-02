package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"marshal/web/bridge/contract"
)

// ErrAccountOwner is a message refused because only its account's owner may
// send one there (T8).
type ErrAccountOwner struct{ Title, Person string }

// Error is "Only <person> can send messages on <title>."
func (e ErrAccountOwner) Error() string {
	return fmt.Sprintf("Only %s can send messages on %s.", e.Person, e.Title)
}

// samePerson reports whether by is the person whose login is login, without
// case. It is false for an empty login and for any caller that is not a person.
func samePerson(by *Actor, login string) bool {
	if by == nil || by.Kind != ActorPerson || login == "" || by.Name == "" {
		return false
	}
	return strings.EqualFold(by.Name, login)
}

// factoryAgentOwnerRefusal refuses by work on an external agent's sign-in that
// is limited to its owner, with ErrAccountOwner's words. It answers nil for an
// entry that is not limited, for ActorOwner, and for its owner.
func factoryAgentOwnerRefusal(agents map[string]contract.ExternalAgent, name string, by *Actor) error {
	entry, ok := agents[name]
	if !ok || !entry.OwnerOnly {
		return nil
	}
	if by != nil && by.Kind == ActorOwner {
		return nil
	}
	if samePerson(by, entry.Person) {
		return nil
	}
	title := entry.Title
	if title == "" {
		title = name
	}
	return ErrAccountOwner{Title: title, Person: entry.Person}
}

// checkAccountOwner refuses a message from by on the external agent called
// name. It answers nil for Marshal's own agent, for an account with no limit
// and for ActorOwner, and reads nothing for the first and last. A list it
// cannot read is that error.
func (f *Fleet) checkAccountOwner(ctx context.Context, name string, by *Actor) error {
	if name == "" || name == contract.MarshalAgent {
		return nil
	}
	if by != nil && by.Kind == ActorOwner {
		return nil
	}
	raw, err := f.controlCall(ctx, "config/external_agents", map[string]any{}, false)
	if err != nil {
		// An older marshal that cannot answer the list stays unsupported; a
		// read that failed is the coordinator being unavailable, as
		// validateThreadRunner reports the same two.
		var unsupported ErrUnsupported
		if errors.As(err, &unsupported) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrCoordinatorUnavailable, err)
	}
	var answer contract.ExternalAgents
	if err := json.Unmarshal(raw, &answer); err != nil {
		return fmt.Errorf("%w: decode the external agents answer: %v", ErrCoordinatorUnavailable, err)
	}
	entry, ok := answer.Agents[name]
	if !ok || !entry.OwnerOnly {
		return nil
	}
	if samePerson(by, entry.Person) {
		return nil
	}
	title := entry.Title
	if title == "" {
		title = name
	}
	return ErrAccountOwner{Title: title, Person: entry.Person}
}

// checkSessionOwner is checkAccountOwner for the agent behind a session or
// agent id: the fleet agent's record, else the thread that holds the session.
// An id with neither answers nil.
func (s *Server) checkSessionOwner(ctx context.Context, id string, by *Actor) error {
	if s == nil || s.fleet == nil || id == "" {
		return nil
	}
	if a, ok := s.fleet.ws.Agent(id); ok {
		return s.fleet.checkAccountOwner(ctx, a.ExternalAgent, by)
	}
	if agentID := s.fleet.agentIDOf(id); agentID != id {
		if a, ok := s.fleet.ws.Agent(agentID); ok {
			return s.fleet.checkAccountOwner(ctx, a.ExternalAgent, by)
		}
	}
	if s.threads == nil {
		// A daemon without threads has no thread sessions to look in.
		return nil
	}
	svc, err := s.threadAvailable()
	if err != nil {
		// The thread store could not answer, so we cannot tell whether this
		// session belongs to a thread with an owner limit: refuse rather than
		// let the message through.
		return fmt.Errorf("%w: %v", ErrCoordinatorUnavailable, err)
	}
	for _, rec := range svc.store.List() {
		if rec.SessionID == id {
			return s.fleet.checkAccountOwner(ctx, rec.Runner, by)
		}
	}
	return nil
}
