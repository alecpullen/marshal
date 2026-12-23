package extagent

import (
	"encoding/json"

	"marshal/internal/acpwire"
)

// This file is the ACP v1 subset the engine speaks, and nothing more: the
// answers and notifications a foreign agent sends, with the names ACP gives
// each field.
//
// The fields of the anonymous structs nested in these types carry no tags, as
// the declarations they come from have none: encoding/json matches their ACP
// names (id, name, value) case-insensitively. A field whose ACP name is not
// its own name in any case carries the tag.

// authRequiredCode is the JSON-RPC code ACP gives a call that needs sign-in.
const authRequiredCode = -32000

// initializeResult is the part of initialize's answer the engine reads: the
// version it speaks, what it can do, and what it says it is.
type initializeResult struct {
	ProtocolVersion   int `json:"protocolVersion"`
	AgentCapabilities struct {
		LoadSession         bool `json:"loadSession"`
		SessionCapabilities struct {
			Resume json.RawMessage `json:"resume,omitempty"`
			Close  json.RawMessage `json:"close,omitempty"`
			Delete json.RawMessage `json:"delete,omitempty"`
		} `json:"sessionCapabilities"`
	} `json:"agentCapabilities"`
	AgentInfo struct {
		Name    string `json:"name"`
		Title   string `json:"title,omitempty"`
		Version string `json:"version,omitempty"`
	} `json:"agentInfo"`
}

// sessionResult is the part of session/new's answer the engine reads: the id
// it is on, and how the agent offers its modes.
type sessionResult struct {
	SessionID string `json:"sessionId"`
	Modes     *struct {
		CurrentModeID  string `json:"currentModeId"`
		AvailableModes []struct {
			ID   string
			Name string
		} `json:"availableModes"`
	} `json:"modes,omitempty"`
	ConfigOptions []configOption `json:"configOptions,omitempty"`
}

// configOption is one select the agent offers. Grouped options are flattened:
// a group's own options are the option's, and the group itself is not one.
type configOption struct {
	ID, Category, Name string
	Current            string `json:"currentValue"`
	Options            []configOptionValue
}

// configOptionValue is one value of a select.
type configOptionValue struct {
	Value       string
	Name        string
	Description string
}

// UnmarshalJSON reads an option, flattening a select's groups into its
// options so that a mode set reads the same however an agent grouped them.
func (o *configOption) UnmarshalJSON(data []byte) error {
	var wire struct {
		ID       string `json:"id"`
		Category string `json:"category"`
		Name     string `json:"name"`
		Current  string `json:"currentValue"`
		Options  []struct {
			Value       string `json:"value"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Options     []struct {
				Value       string `json:"value"`
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"options"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	o.ID = wire.ID
	o.Category = wire.Category
	o.Name = wire.Name
	o.Current = wire.Current
	o.Options = nil
	for _, entry := range wire.Options {
		if entry.Value == "" && len(entry.Options) > 0 {
			// A group: its options are the option's.
			for _, nested := range entry.Options {
				o.Options = append(o.Options, configOptionValue{
					Value: nested.Value, Name: nested.Name, Description: nested.Description,
				})
			}
			continue
		}
		o.Options = append(o.Options, configOptionValue{
			Value: entry.Value, Name: entry.Name, Description: entry.Description,
		})
	}
	return nil
}

// optionsOf reads the agent options a session result or an update carries:
// the selects of category "model" or "thought_level", in the agent's order.
// The mode option is never one of them, and neither is a select with no
// values.
func optionsOf(options []configOption) []acpwire.AgentOption {
	out := make([]acpwire.AgentOption, 0, len(options))
	for _, option := range options {
		if option.Category != "model" && option.Category != "thought_level" {
			continue
		}
		if option.ID == "mode" || len(option.Options) == 0 {
			continue
		}
		read := acpwire.AgentOption{
			ID:       option.ID,
			Category: option.Category,
			Name:     option.Name,
			Current:  option.Current,
			Values:   make([]acpwire.AgentOptionValue, 0, len(option.Options)),
		}
		for _, value := range option.Options {
			read.Values = append(read.Values, acpwire.AgentOptionValue{
				Value: value.Value, Name: value.Name, Description: value.Description,
			})
		}
		out = append(out, read)
	}
	return out
}

// modesOffered reports whether a session result says how the agent offers its
// modes: the session's own modes, or a mode config option. An answer with
// neither leaves the modes unknown.
func modesOffered(r sessionResult) bool {
	if r.Modes != nil {
		return true
	}
	for _, option := range r.ConfigOptions {
		if option.ID == "mode" || option.Category == "mode" {
			return true
		}
	}
	return false
}

// modeSet is how a session's mode is read and set, whichever way it is given:
// as a config option, whose select session/set_config_option changes, or as
// the session's own modes, which session/set_mode changes.
type modeSet struct {
	Current  string
	Modes    []struct{ ID, Name string }
	ConfigID string // "" sets with session/set_mode
}

// modesOf prefers a config option named "mode", then the only option of
// category "mode", then modes. An agent with none has an empty set.
func modesOf(r sessionResult) modeSet {
	var named *configOption
	var ofCategory []*configOption
	for i := range r.ConfigOptions {
		option := &r.ConfigOptions[i]
		switch {
		case option.ID == "mode":
			named = option
		case option.Category == "mode":
			ofCategory = append(ofCategory, option)
		}
	}

	chosen := named
	if chosen == nil && len(ofCategory) == 1 {
		chosen = ofCategory[0]
	}
	if chosen != nil {
		set := modeSet{Current: chosen.Current, ConfigID: chosen.ID}
		for _, option := range chosen.Options {
			set.Modes = append(set.Modes, struct{ ID, Name string }{option.Value, option.Name})
		}
		return set
	}

	if r.Modes != nil {
		set := modeSet{Current: r.Modes.CurrentModeID}
		for _, mode := range r.Modes.AvailableModes {
			set.Modes = append(set.Modes, struct{ ID, Name string }{mode.ID, mode.Name})
		}
		return set
	}
	return modeSet{}
}
