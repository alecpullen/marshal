package settings

import (
	"fmt"
	"strconv"
	"strings"

	"marshal/internal/app/tui/picker"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
)

// customAgentsFrame is the settings browser section root for custom agents.
// It mirrors the /agents panel's custom-agent drill but lives in the generic
// settings browser for users who prefer the sidebar navigation.
func customAgentsFrame(s *state) *frame {
	drill := entriesDrillExt("custom_agents", "Custom Agents", "New custom agent name",
		func() []string { return sortedKeys(s.cfg.CustomAgents) },
		func(k string) string {
			ca := s.cfg.CustomAgents[k]
			model := ca.Model
			if model == "" {
				model = ca.Preset
			}
			if model == "" {
				model = "(no model)"
			}
			return fmt.Sprintf("%s  (%s)", k, model)
		},
		func(k string) error {
			if k == "" {
				return fmt.Errorf("name cannot be empty")
			}
			if _, ok := s.cfg.CustomAgents[k]; ok {
				return fmt.Errorf("entry already exists")
			}
			if s.cfg.CustomAgents == nil {
				s.cfg.CustomAgents = map[string]routing.CustomAgent{}
			}
			s.cfg.CustomAgents[k] = routing.CustomAgent{
				Name:  k,
				Model: "",
			}
			return nil
		},
		func(k string) *frame {
			return newFrame(k, func() []*field {
				fields := CustomAgentFields(s, k)
				out := make([]*field, len(fields))
				for i, f := range fields {
					out[i] = f
				}
				return out
			})
		},
		func(k string) { delete(s.cfg.CustomAgents, k) },
		entriesOpts{
			Yank: func(k string) any {
				ca := s.cfg.CustomAgents[k]
				return yankedMapEntry{Key: k, Val: ca}
			},
			Paste: func(_ string, data any) error {
				ye, ok := data.(yankedMapEntry)
				if !ok {
					return fmt.Errorf("nothing yanked")
				}
				existing := map[string]bool{}
				for kk := range s.cfg.CustomAgents {
					existing[kk] = true
				}
				name := uniqueCopyName(ye.Key, existing)
				if s.cfg.CustomAgents == nil {
					s.cfg.CustomAgents = map[string]routing.CustomAgent{}
				}
				ca := ye.Val.(routing.CustomAgent)
				ca.Name = name
				s.cfg.CustomAgents[name] = ca
				return nil
			},
		})
	return rootDrillFrame("Custom Agents", drill)
}

// CustomAgentFields returns the field list for editing a single custom agent
// by name. It is shared between the settings browser (customAgentsFrame) and
// the /agents roster panel (agents.Panel.customAgentFrame).
func CustomAgentFields(s *State, name string) []*Field {
	cfg := s.cfg
	ca := cfg.CustomAgents[name]

	// Model picker: a canonical "<provider>/<model>" reference.
	modelField := NewField("custom_agents."+name+".model", "Model", KindPicker)
	SetFieldDesc(modelField, "model for this custom agent · <provider>/<model>")
	SetFieldGetStr(modelField, func() string {
		cur := cfg.CustomAgents[name]
		if cur.Model != "" {
			return cur.Model
		}
		return cur.Preset
	})
	SetFieldPickOptions(modelField, func() []picker.Item { return modelPickerItems(s, true) })
	SetFieldPickAllowCustom(modelField, true)
	SetFieldPickOnPick(modelField, func(v string) error {
		ca2 := cfg.CustomAgents[name]
		return applyModelPick(s, func(ref string) {
			ca2.Model = ref
			// A legacy preset reference would fight the new model.
			ca2.Preset = ""
			cfg.CustomAgents[name] = ca2
		}, v)
	})

	// System prompt.
	promptField := NewField("custom_agents."+name+".system_prompt", "System prompt", KindScalar)
	SetFieldDesc(promptField, "custom system prompt addendum")
	SetFieldGetStr(promptField, func() string { return ca.SystemPrompt })
	SetFieldSetStr(promptField, func(v string) error {
		ca2 := cfg.CustomAgents[name]
		ca2.SystemPrompt = v
		cfg.CustomAgents[name] = ca2
		return nil
	})

	// Tool denylist: comma-separated.
	denylistField := NewField("custom_agents."+name+".tool_denylist", "Tool denylist", KindScalar)
	SetFieldDesc(denylistField, "comma-separated tool names to deny")
	SetFieldGetStr(denylistField, func() string {
		return strings.Join(ca.ToolDenylist, ", ")
	})
	SetFieldSetStr(denylistField, func(v string) error {
		var names []string
		if v != "" {
			for _, part := range strings.Split(v, ",") {
				trimmed := strings.TrimSpace(part)
				if trimmed != "" {
					names = append(names, trimmed)
				}
			}
		}
		ca2 := cfg.CustomAgents[name]
		ca2.ToolDenylist = names
		cfg.CustomAgents[name] = ca2
		return nil
	})

	// Optional interaction mode: absence inherits the parent's mode.
	modeField := NewField("custom_agents."+name+".mode", "Mode", KindEnum)
	SetFieldDesc(modeField, "optional interaction mode; inherit uses the parent mode")
	SetFieldGetStr(modeField, func() string {
		cur := cfg.CustomAgents[name]
		if cur.Mode == nil {
			return "inherit"
		}
		return string(*cur.Mode)
	})
	SetFieldOptions(modeField, func() []string { return []string{"inherit", "ask", "act"} })
	SetFieldSetStr(modeField, func(v string) error {
		ca2 := cfg.CustomAgents[name]
		switch v {
		case "inherit":
			ca2.Mode = nil
		case "ask":
			m := interaction.ModeAsk
			ca2.Mode = &m
			if ca2.Auto != nil && *ca2.Auto {
				off := false
				ca2.Auto = &off
			}
		case "act":
			m := interaction.ModeAct
			ca2.Mode = &m
		default:
			return fmt.Errorf("mode must be inherit, ask, or act")
		}
		cfg.CustomAgents[name] = ca2
		return nil
	})

	// Optional Auto modifier: nil inherits, explicit false is preserved.
	autoField := NewField("custom_agents."+name+".auto", "Auto", KindEnum)
	SetFieldDesc(autoField, "optional Auto modifier; inherit uses the parent value")
	SetFieldGetStr(autoField, func() string {
		cur := cfg.CustomAgents[name]
		if cur.Auto == nil {
			return "inherit"
		}
		if *cur.Auto {
			return "on"
		}
		return "off"
	})
	SetFieldOptions(autoField, func() []string { return []string{"inherit", "on", "off"} })
	SetFieldSetStr(autoField, func(v string) error {
		ca2 := cfg.CustomAgents[name]
		switch v {
		case "inherit":
			ca2.Auto = nil
		case "on":
			on := true
			ca2.Auto = &on
			if ca2.Mode == nil {
				m := interaction.ModeAct
				ca2.Mode = &m
			}
		case "off":
			off := false
			ca2.Auto = &off
		default:
			return fmt.Errorf("auto must be inherit, on, or off")
		}
		cfg.CustomAgents[name] = ca2
		return nil
	})

	// Max iterations.
	iterField := NewField("custom_agents."+name+".max_iterations", "Max iterations", KindScalar)
	SetFieldDesc(iterField, "max tool iterations (0 = inherit)")
	SetFieldGetStr(iterField, func() string {
		if ca.MaxIterations == 0 {
			return "0 (inherit)"
		}
		return fmt.Sprintf("%d", ca.MaxIterations)
	})
	SetFieldSetStr(iterField, func(v string) error {
		n := 0
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
			return fmt.Errorf("must be a number")
		}
		ca2 := cfg.CustomAgents[name]
		ca2.MaxIterations = n
		cfg.CustomAgents[name] = ca2
		return nil
	})

	// Context budget: max_repo_context_tokens.
	ctxField := NewField("custom_agents."+name+".context", "Context (max repo tokens)", KindScalar)
	SetFieldDesc(ctxField, "max repo context tokens (0 = inherit from role)")
	SetFieldGetStr(ctxField, func() string {
		if ca.Context.MaxRepoContextTokens == 0 {
			return "0 (inherit)"
		}
		return strconv.Itoa(ca.Context.MaxRepoContextTokens)
	})
	SetFieldSetStr(ctxField, func(v string) error {
		n := 0
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
			return fmt.Errorf("must be a number")
		}
		ca2 := cfg.CustomAgents[name]
		ca2.Context.MaxRepoContextTokens = n
		cfg.CustomAgents[name] = ca2
		return nil
	})

	return []*Field{
		modelField,
		promptField,
		denylistField,
		modeField,
		autoField,
		iterField,
		ctxField,
	}
}
