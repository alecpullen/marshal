package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"marshal/web/bridge/contract"
)

// ErrThreadPermission is a thread's message refused because external agents may not run in
// one or more of its projects.
type ErrThreadPermission struct {
	Title string
	Roots []string // never empty
}

// Error is "<title> may not run in <folder> yet.", with " and N other projects" after the
// folder when there are more ("1 other project" for one).
func (e ErrThreadPermission) Error() string {
	if len(e.Roots) == 0 {
		return fmt.Sprintf("%s may not run here yet.", e.Title)
	}
	if len(e.Roots) == 1 {
		return fmt.Sprintf("%s may not run in %s yet.", e.Title, e.Roots[0])
	}
	others := len(e.Roots) - 1
	word := "projects"
	if others == 1 {
		word = "project"
	}
	return fmt.Sprintf("%s may not run in %s and %d other %s yet.", e.Title, e.Roots[0], others, word)
}

// checkThreadPermission answers nil when external agents may run in every root, and an
// ErrThreadPermission naming each one where they may not. It reads nothing and answers nil
// for Marshal's own agent ("" or contract.MarshalAgent) and for no roots. A list or a
// permission it cannot read is that error, classed as checkAccountOwner classes it.
func (f *Fleet) checkThreadPermission(ctx context.Context, agent string, roots []string) error {
	if agent == "" || agent == contract.MarshalAgent || len(roots) == 0 {
		return nil
	}
	raw, err := f.controlCall(ctx, "config/external_agents", map[string]any{}, false)
	if err != nil {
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
	title := agent
	if entry, ok := answer.Agents[agent]; ok && entry.Title != "" {
		title = entry.Title
	}
	allowed := map[string]bool{}
	for _, root := range answer.Projects {
		allowed[root] = true
	}
	var refused []string
	for _, root := range roots {
		if allowed[root] {
			continue
		}
		raw, err := f.controlCall(ctx, "config/external_agents", map[string]any{"root": root}, false)
		if err != nil {
			var unsupported ErrUnsupported
			if errors.As(err, &unsupported) {
				return err
			}
			return fmt.Errorf("%w: %v", ErrCoordinatorUnavailable, err)
		}
		var one contract.ExternalAgents
		if err := json.Unmarshal(raw, &one); err != nil {
			return fmt.Errorf("%w: decode the external agents answer: %v", ErrCoordinatorUnavailable, err)
		}
		if !one.Allowed {
			refused = append(refused, root)
		}
	}
	if len(refused) == 0 {
		return nil
	}
	return ErrThreadPermission{Title: title, Roots: refused}
}

// threadProjectIDs are the projects a thread reads: ids, or every project registered on
// this daemon when ids is empty. It is empty without a workspace store.
func (s *Server) threadProjectIDs(ids []string) []string {
	if len(ids) > 0 {
		return ids
	}
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	var out []string
	for _, root := range s.fleet.ws.Projects() {
		if id, ok := s.fleet.ws.ProjectID(root); ok {
			out = append(out, id)
		}
	}
	return out
}

// checkThreadSender answers whether by may send a message on a thread with this runner and
// these projects: first the account's owner (checkAccountOwner), then the projects'
// permission (checkThreadPermission). It answers nil without a fleet.
func (s *Server) checkThreadSender(ctx context.Context, runner string, projectIDs []string, by *Actor) error {
	if s == nil || s.fleet == nil {
		return nil
	}
	if err := s.fleet.checkAccountOwner(ctx, runner, by); err != nil {
		return err
	}
	return s.fleet.checkThreadPermission(ctx, runner, s.threadPermissionRoots(s.threadProjectIDs(projectIDs)))
}

// threadPermissionRoots are the roots a thread's projects resolve to on this
// daemon, in the thread's order with duplicates dropped. Unlike
// projectRootsForSession it applies no cap: every project a thread reads counts
// for its permission, not only the eight a session may be handed as additional
// directories. It is empty without a workspace store.
func (s *Server) threadPermissionRoots(projectIDs []string) []string {
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, id := range projectIDs {
		root, ok := s.fleet.ws.ProjectRootByID(id)
		if !ok || root == "" || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, root)
	}
	return out
}
