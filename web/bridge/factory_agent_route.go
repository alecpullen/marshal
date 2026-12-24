package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// factoryAgentRoute is an implementer route that names an external agent
// instead of a model: {"agent": "claude", "options": {"model": "haiku"}}.
type factoryAgentRoute struct {
	// Agent is the entry's name in the user's [external_agents] table.
	Agent string `json:"agent"`
	// Options are the agent's own options for the worker's session, option id
	// to value. Empty leaves the agent on its own settings.
	Options map[string]string `json:"options,omitempty"`
}

// factoryAgentRouteOf reads the external agent a route names. ok is false for
// a route that is absent, not an object, or names no agent.
func factoryAgentRouteOf(route json.RawMessage) (agent factoryAgentRoute, ok bool) {
	if len(bytes.TrimSpace(route)) == 0 {
		return factoryAgentRoute{}, false
	}
	var raw struct {
		Agent   string                     `json:"agent"`
		Options map[string]json.RawMessage `json:"options"`
	}
	if json.Unmarshal(route, &raw) != nil {
		return factoryAgentRoute{}, false
	}
	name := strings.TrimSpace(raw.Agent)
	if name == "" {
		return factoryAgentRoute{}, false
	}
	out := factoryAgentRoute{Agent: name}
	if len(raw.Options) > 0 {
		options := make(map[string]string, len(raw.Options))
		for id, value := range raw.Options {
			var text string
			if json.Unmarshal(value, &text) != nil {
				continue
			}
			options[id] = text
		}
		if len(options) > 0 {
			out.Options = options
		}
	}
	return out, true
}

// label names the agent for a person: "claude", or "claude (haiku, low)" with
// its option values, model first, then effort, then the rest by id.
func (r factoryAgentRoute) label() string {
	if len(r.Options) == 0 {
		return r.Agent
	}
	ids := make([]string, 0, len(r.Options))
	for id := range r.Options {
		if id == "model" || id == "effort" {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	ordered := make([]string, 0, len(r.Options))
	if value, ok := r.Options["model"]; ok {
		ordered = append(ordered, value)
	}
	if value, ok := r.Options["effort"]; ok {
		ordered = append(ordered, value)
	}
	for _, id := range ids {
		ordered = append(ordered, r.Options[id])
	}
	return r.Agent + " (" + strings.Join(ordered, ", ") + ")"
}

// factoryAgentRouteShape checks an agent route on its own: it may name no
// model, thinking level or profile beside the agent, and an option needs an id
// and a value.
func factoryAgentRouteShape(route json.RawMessage) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(route, &fields) != nil || fields == nil {
		return fmt.Errorf("must be a routing object")
	}
	var name string
	if raw, ok := fields["agent"]; !ok || json.Unmarshal(raw, &name) != nil || strings.TrimSpace(name) == "" {
		return fmt.Errorf("must name an agent")
	}
	for _, key := range []string{"model", "thinking", "profile"} {
		if raw, ok := fields[key]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fmt.Errorf("a route names an agent or a model, not both")
		}
	}
	if raw, ok := fields["options"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		var options map[string]json.RawMessage
		if json.Unmarshal(raw, &options) != nil {
			return fmt.Errorf("an option needs an id and a value")
		}
		for id, value := range options {
			var text string
			if strings.TrimSpace(id) == "" || json.Unmarshal(value, &text) != nil || strings.TrimSpace(text) == "" {
				return fmt.Errorf("an option needs an id and a value")
			}
		}
	}
	return nil
}

// factoryImplementerAgent is what an implementer worker on an external agent
// needs to start: the agent, its title, its own options and the project root
// its session works for.
type factoryImplementerAgent struct {
	Agent   string
	Title   string
	Options map[string]string
	Project string
}

// factoryRouteAgentLabel is the label a route's agent is known by, or "" for a
// route that names a model or nothing.
func factoryRouteAgentLabel(route json.RawMessage) string {
	agent, ok := factoryAgentRouteOf(route)
	if !ok {
		return ""
	}
	return agent.label()
}

// factoryWorkerAgent resolves the external agent a worker's approved route
// names, for either role. ok is false for a route that names no agent, and for
// a role that may not use one (the route rules refused it before approval).
// The check is the same one a person's own start makes (D4): a configured
// agent that may not run now is an ErrFactoryUnsupported refusal carrying the
// agent's own words, and any other failure is returned as it is.
func factoryWorkerAgent(ctx context.Context, fleet *Fleet, conf FactoryConfig, role string, route json.RawMessage) (*factoryImplementerAgent, bool, error) {
	if role != "implementer" && role != "reviewer" {
		return nil, false, nil
	}
	agent, ok := factoryAgentRouteOf(route)
	if !ok {
		return nil, false, nil
	}
	if fleet == nil {
		return nil, true, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnsupported)
	}
	entry, err := fleet.checkExternalAgent(ctx, conf.ProjectRoot, agent.Agent, conf.Workspace)
	if err != nil {
		var refused ErrSpawnAgent
		if errors.As(err, &refused) {
			return nil, true, fmt.Errorf("%w: %s", ErrFactoryUnsupported, refused.Message)
		}
		return nil, true, err
	}
	title := entry.Title
	if title == "" {
		title = agent.Agent
	}
	// A reviewer runs in Ask and is refused changes by Marshal; an agent with
	// no mode for asking first would never ask (V3). The check runs again here,
	// at the start, because the entry's ask mode may have been cleared between
	// approval and spawn (or between a park and a fresh resume).
	if role == "reviewer" && strings.TrimSpace(entry.AskMode) == "" {
		return nil, true, fmt.Errorf("%w: %s has no mode for asking first, so it cannot review", ErrFactoryUnsupported, title)
	}
	return &factoryImplementerAgent{
		Agent:   agent.Agent,
		Title:   title,
		Options: agent.Options,
		Project: conf.ProjectRoot,
	}, true, nil
}

// factoryValidateAgentRoute applies D2 to D4 to one route that names an agent.
func (a *factoryAPI) factoryValidateAgentRoute(ctx context.Context, role, field string, route json.RawMessage, conf FactoryConfig) error {
	if err := factoryAgentRouteShape(route); err != nil {
		return factoryConfigRefusal(field, err.Error(), nil)
	}
	parsed, _ := factoryAgentRouteOf(route)
	if conf.HostID != "" && conf.HostID != "local" {
		return factoryConfigRefusal(field, "an external agent runs on this machine only", nil)
	}
	if a == nil || a.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	entry, err := a.fleet.checkExternalAgent(ctx, conf.ProjectRoot, parsed.Agent, conf.Workspace)
	if err != nil {
		var refused ErrSpawnAgent
		if errors.As(err, &refused) {
			return factoryConfigRefusal(field, refused.Message, nil)
		}
		return fmt.Errorf("%w: %v", ErrFactoryUnavailable, err)
	}
	title := entry.Title
	if title == "" {
		title = parsed.Agent
	}
	// A reviewer runs in Ask and is refused changes by Marshal; an agent with
	// no mode for asking first would never ask (V3).
	if role == "reviewer" || role == "follow-up reviewer" {
		if strings.TrimSpace(entry.AskMode) == "" {
			return factoryConfigRefusal(field, fmt.Sprintf("%s has no mode for asking first, so it cannot review", title), nil)
		}
	}
	if len(entry.Options) == 0 || len(parsed.Options) == 0 {
		// An entry that has never listed its options accepts any: only what the
		// agent is known not to offer is refused.
		return nil
	}
	ids := make([]string, 0, len(parsed.Options))
	for id := range parsed.Options {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		value := parsed.Options[id]
		offered := false
		for _, option := range entry.Options {
			if option.ID != id {
				continue
			}
			for _, candidate := range option.Values {
				if candidate.Value == value {
					offered = true
					break
				}
			}
			break
		}
		if !offered {
			return factoryConfigRefusal(field, fmt.Sprintf("%s does not offer %s %q", title, id, value), nil)
		}
	}
	return nil
}
