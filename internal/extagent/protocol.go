package extagent

import "encoding/json"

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
	ID, Category string
	Current      string `json:"currentValue"`
	Options      []struct {
		Value string
		Name  string
	}
}

// UnmarshalJSON reads an option, flattening a select's groups into its
// options so that a mode set reads the same however an agent grouped them.
func (o *configOption) UnmarshalJSON(data []byte) error {
	var wire struct {
		ID       string `json:"id"`
		Category string `json:"category"`
		Current  string `json:"currentValue"`
		Options  []struct {
			Value   string `json:"value"`
			Name    string `json:"name"`
			Options []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"options"`
		} `json:"options"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}

	o.ID = wire.ID
	o.Category = wire.Category
	o.Current = wire.Current
	o.Options = nil
	for _, entry := range wire.Options {
		if entry.Value == "" && len(entry.Options) > 0 {
			// A group: its options are the option's.
			for _, nested := range entry.Options {
				o.Options = append(o.Options, struct{ Value, Name string }{nested.Value, nested.Name})
			}
			continue
		}
		o.Options = append(o.Options, struct{ Value, Name string }{entry.Value, entry.Name})
	}
	return nil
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
