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

// factoryValidateAgentRoute applies D2 to D4 to one route that names an agent.
func (a *factoryAPI) factoryValidateAgentRoute(ctx context.Context, role, field string, route json.RawMessage, conf FactoryConfig) error {
	if role != "implementer" {
		return factoryConfigRefusal(field, fmt.Sprintf("a %s cannot run on an external agent", role), nil)
	}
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
	if len(entry.Options) == 0 || len(parsed.Options) == 0 {
		// An entry that has never listed its options accepts any: only what the
		// agent is known not to offer is refused.
		return nil
	}
	title := entry.Title
	if title == "" {
		title = parsed.Agent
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
