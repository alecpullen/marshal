package extagent_test

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

// modelAndEffort builds a scripted agent offering a model and an effort, with
// the effort list for haiku lacking "max".
func modelAndEffort() []extagenttest.Option {
	return []extagenttest.Option{
		{
			ID: "model", Category: "model", Name: "Model", Current: "opus",
			Values: []extagenttest.OptionValue{
				{Value: "opus", Name: "Opus"},
				{Value: "sonnet", Name: "Sonnet"},
				{Value: "haiku", Name: "Haiku"},
			},
		},
		{
			ID: "thought_level", Category: "thought_level", Name: "Effort", Current: "high",
			Values: []extagenttest.OptionValue{
				{Value: "low", Name: "Low"},
				{Value: "high", Name: "High"},
				{Value: "max", Name: "Max"},
			},
			ModelValues: map[string][]extagenttest.OptionValue{
				"haiku": {{Value: "low", Name: "Low"}, {Value: "high", Name: "High"}},
			},
		},
	}
}

// setChoice sets one saved choice in the fixture's store.
func (f *fixture) setChoice(optionID, value string) {
	f.t.Helper()
	f.mu.Lock()
	if f.store.options == nil {
		f.store.options = map[string]string{}
	}
	f.store.options[optionID] = value
	f.mu.Unlock()
}

type configCall struct {
	ConfigID string `json:"configId"`
	Value    string `json:"value"`
}

func configCalls(agent *extagenttest.Agent) []configCall {
	var out []configCall
	for _, call := range calls(agent, "session/set_config_option") {
		var p configCall
		if err := json.Unmarshal(call.Params, &p); err != nil {
			continue
		}
		out = append(out, p)
	}
	return out
}

func messagesText(messages []session.Message) string {
	var b strings.Builder
	for _, m := range messages {
		fmt.Fprintf(&b, "%s: %s\n", m.Role, m.Content)
	}
	return b.String()
}

// promptIndex is the call index of the n-th session/prompt.
func promptIndex(agent *extagenttest.Agent, n int) int {
	seen := 0
	for i, call := range agent.Calls() {
		if call.Method == "session/prompt" {
			if seen == n {
				return i
			}
			seen++
		}
	}
	return -1
}

// setConfigIndex is the call index of the first set_config_option for configID.
func setConfigIndex(agent *extagenttest.Agent, configID string) int {
	for i, call := range agent.Calls() {
		if call.Method != "session/set_config_option" {
			continue
		}
		var p configCall
		if err := json.Unmarshal(call.Params, &p); err != nil {
			continue
		}
		if p.ConfigID == configID {
			return i
		}
	}
	return -1
}

// TestStoredChoiceIsSetBeforeTheFirstPrompt: a choice saved with the session
// is applied to the agent before its first prompt, in that order on the wire.
func TestStoredChoiceIsSetBeforeTheFirstPrompt(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = modelAndEffort()
	f.setChoice("model", "sonnet")

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	got := configCalls(f.agent)
	if len(got) != 1 || got[0].ConfigID != "model" || got[0].Value != "sonnet" {
		t.Fatalf("set_config_option calls = %+v, want model=sonnet only", got)
	}
	set := setConfigIndex(f.agent, "model")
	prompt := promptIndex(f.agent, 0)
	if set < 0 || prompt < 0 || set > prompt {
		t.Fatalf("the model was set at %d and the prompt sent at %d, want the model first", set, prompt)
	}
}

// TestAnUnchangedChoiceSendsNothing: a choice the agent already has is not
// sent.
func TestAnUnchangedChoiceSendsNothing(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = modelAndEffort()
	f.setChoice("model", "opus")

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := configCalls(f.agent); len(got) != 0 {
		t.Fatalf("set_config_option calls = %+v, want none", got)
	}
}

// TestAChoiceDuringATurnAppliesToTheNextOne: a choice made while a turn runs
// is not sent in that turn, and is sent before the next prompt.
func TestAChoiceDuringATurnAppliesToTheNextOne(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = modelAndEffort()
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		if text == "first" {
			if _, err := f.engine.SetOption("model", "sonnet"); err != nil {
				t.Errorf("SetOption: %v", err)
			}
		}
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if got := configCalls(f.agent); len(got) != 0 {
		t.Fatalf("the first turn sent %+v, want nothing while it ran", got)
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	got := configCalls(f.agent)
	if len(got) != 1 || got[0].ConfigID != "model" || got[0].Value != "sonnet" {
		t.Fatalf("set_config_option calls = %+v, want model=sonnet once", got)
	}
	if set, prompt := setConfigIndex(f.agent, "model"), promptIndex(f.agent, 1); set > prompt {
		t.Fatalf("the model was set at %d and the second prompt sent at %d", set, prompt)
	}
}

// TestANewEngineAppliesTheChoiceAfterALoad: a choice saved by one engine is
// applied by a new engine over the same store after session/load.
func TestANewEngineAppliesTheChoiceAfterALoad(t *testing.T) {
	first := newFixture(t)
	first.agent.Options = modelAndEffort()
	first.agent.LoadSession = true
	if err := first.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	binding, _ := first.store.get()
	if _, err := first.engine.SetOption("model", "sonnet"); err != nil {
		t.Fatalf("SetOption: %v", err)
	}
	saved, _ := first.store.LoadOptions()

	second := newFixture(t)
	second.agent = first.agent
	second.agent.Options = modelAndEffort()
	second.store.seed(binding)
	for k, v := range saved {
		second.setChoice(k, v)
	}
	if err := second.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := len(calls(second.agent, "session/load")); got != 1 {
		t.Fatalf("%d sessions were loaded, want 1", got)
	}
	// The first engine's SetOption happened after its turn; only the second
	// engine's apply sends the choice on the wire.
	got := configCalls(second.agent)
	if len(got) != 1 || got[0].ConfigID != "model" || got[0].Value != "sonnet" {
		t.Fatalf("set_config_option calls = %+v, want model=sonnet", got)
	}
}

// TestAnEffortTheNewModelLacksIsDropped: choosing a model whose effort list
// lacks the chosen effort drops the effort with a notice naming it.
func TestAnEffortTheNewModelLacksIsDropped(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = modelAndEffort()
	f.setChoice("model", "haiku")
	f.setChoice("thought_level", "max")

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := configCalls(f.agent)
	if len(got) != 1 || got[0].ConfigID != "model" || got[0].Value != "haiku" {
		t.Fatalf("set_config_option calls = %+v, want only model=haiku", got)
	}
	if !hasSystem(f.state, "does not offer max any more") || !hasSystem(f.state, "High") {
		t.Errorf("the transcript does not say the effort was dropped: %s", messagesText(f.state.Messages()))
	}
	saved, _ := f.store.LoadOptions()
	if _, ok := saved["thought_level"]; ok {
		t.Errorf("the dropped effort is still saved: %v", saved)
	}
	if saved["model"] != "haiku" {
		t.Errorf("the model choice was lost: %v", saved)
	}
}

// TestApplyOptionsNeverSendsTheMode: the permission mode stays Marshal's; the
// agent options never include or set it.
func TestApplyOptionsNeverSendsTheMode(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act", "ask"}
	f.agent.ModeOption = false
	f.agent.Options = modelAndEffort()
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.ActMode = "act" })
	f.setChoice("model", "sonnet")

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, call := range configCalls(f.agent) {
		if call.ConfigID == "mode" {
			t.Fatalf("applyOptions sent the mode: %+v", call)
		}
	}
	if got := configCalls(f.agent); len(got) != 1 || got[0].ConfigID != "model" {
		t.Fatalf("set_config_option calls = %+v", got)
	}
}

// TestSetOptionRefusesWhatIsNotOffered: an option or a value the agent does
// not offer is refused, naming it, and nothing is saved.
func TestSetOptionRefusesWhatIsNotOffered(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = modelAndEffort()
	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := f.engine.SetOption("temperature", "hot"); err == nil || !strings.Contains(err.Error(), "temperature") {
		t.Fatalf("SetOption(unknown option) = %v, want a refusal naming it", err)
	}
	if _, err := f.engine.SetOption("model", "giant"); err == nil || !strings.Contains(err.Error(), "giant") {
		t.Fatalf("SetOption(unknown value) = %v, want a refusal naming it", err)
	}
	saved, _ := f.store.LoadOptions()
	if len(saved) != 0 {
		t.Fatalf("a refused choice was saved: %v", saved)
	}
	options, err := f.engine.SetOption("model", "sonnet")
	if err != nil {
		t.Fatalf("SetOption: %v", err)
	}
	found := false
	for _, option := range options {
		if option.ID == "model" {
			found = true
			if option.Current != "sonnet" {
				t.Errorf("model current = %q, want sonnet", option.Current)
			}
		}
	}
	if !found {
		t.Fatalf("Options() = %+v, want the model option", options)
	}
	_ = extagent.Engine{}
}

// TestSetOptionBeforeTheAgentRunsAnswersTheRememberedOptions: a choice made
// from the start composer, before the agent has run, is validated against the
// remembered options and answers that list with the choice in it, not an empty
// list.
func TestSetOptionBeforeTheAgentRunsAnswersTheRememberedOptions(t *testing.T) {
	f := newFixture(t)
	seen := extagent.NewSeenOptions(filepath.Join(f.dir, "agent-options.json"))
	remembered := make([]acpwire.AgentOption, 0, len(modelAndEffort()))
	for _, option := range modelAndEffort() {
		values := make([]acpwire.AgentOptionValue, 0, len(option.Values))
		for _, value := range option.Values {
			values = append(values, acpwire.AgentOptionValue{Value: value.Value, Name: value.Name})
		}
		remembered = append(remembered, acpwire.AgentOption{
			ID: option.ID, Category: option.Category, Name: option.Name, Values: values,
		})
	}
	if err := seen.Set("claude-code", "claude", nil, remembered); err != nil {
		t.Fatalf("Seen.Set: %v", err)
	}

	if got := f.engine.Options(); len(got) != 2 {
		t.Fatalf("Options() before the agent runs = %+v, want the remembered model and effort", got)
	}
	options, err := f.engine.SetOption("model", "sonnet")
	if err != nil {
		t.Fatalf("SetOption: %v", err)
	}
	if len(options) != 2 || options[0].ID != "model" || options[0].Current != "sonnet" {
		t.Fatalf("SetOption answered %+v, want the remembered list with model at sonnet", options)
	}
	if got := configCalls(f.agent); len(got) != 0 {
		t.Fatalf("SetOption started the agent and sent %+v", got)
	}
}

// TestAChangedAgentConfigurationForgetsTheOfferedOptions: a re-dial under a
// changed command starts a different agent, whose answer names no agent
// options; the previous agent's options must not survive as this session's.
func TestAChangedAgentConfigurationForgetsTheOfferedOptions(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = modelAndEffort()

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if got := f.engine.Options(); len(got) != 2 {
		t.Fatalf("Options() after the first agent ran = %+v, want model and effort", got)
	}
	if _, err := f.engine.SetOption("model", "sonnet"); err != nil {
		t.Fatalf("SetOption: %v", err)
	}

	// The entry's command changes: a new agent that offers no agent options.
	f.agent.Options = nil
	f.setCfg(func(c *config.ExternalAgentConfig) { c.Command = "other-agent" })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := f.engine.Options(); len(got) != 0 {
		t.Fatalf("Options() after a re-dial as a different agent = %+v, want none", got)
	}
	if _, err := f.engine.SetOption("model", "sonnet"); err == nil {
		t.Fatal("SetOption was accepted against the previous agent's options")
	}
	if _, ok := f.state.DisplayRoute(); ok {
		t.Fatal("the session still names the previous agent's model as its route")
	}
}

// TestAnAgentAnswerWithoutAgentOptionsKeepsTheChoices: an update that carries
// no agent option (only the mode, say) must not wipe the offered options, the
// stored choices or the shown route.
func TestAnAgentAnswerWithoutAgentOptionsKeepsTheChoices(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act", "ask"}
	f.agent.ModeOption = true
	f.agent.Options = modelAndEffort()
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		if text == "second" {
			turn.Update(map[string]any{
				"sessionUpdate": "config_option_update",
				"configOptions": []any{map[string]any{
					"id": "mode", "category": "mode", "name": "Mode", "currentValue": "act",
					"type": "select",
					"options": []any{
						map[string]any{"value": "act", "name": "Act"},
						map[string]any{"value": "ask", "name": "Ask"},
					},
				}},
			})
		}
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if _, err := f.engine.SetOption("model", "sonnet"); err != nil {
		t.Fatalf("SetOption: %v", err)
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	options := f.engine.Options()
	if len(options) != 2 || options[0].ID != "model" || options[0].Current != "sonnet" {
		t.Fatalf("Options() after an update naming only the mode = %+v, want the model at sonnet", options)
	}
	saved, _ := f.store.LoadOptions()
	if saved["model"] != "sonnet" {
		t.Fatalf("the choice was dropped by an answer without agent options: %v", saved)
	}
}

// modelAndThoughtLevel offers a model and Antigravity's thinking-level option,
// whose id is thought_level.
func modelAndThoughtLevel() []extagenttest.Option {
	return []extagenttest.Option{
		{
			ID: "model", Category: "model", Name: "Model", Current: "gemini-4-carbon",
			Values: []extagenttest.OptionValue{
				{Value: "gemini-4-carbon", Name: "Gemini 4 Carbon"},
				{Value: "claude-sonnet-4", Name: "Claude Sonnet 4"},
			},
		},
		{
			ID: "thought_level", Category: "thought_level", Name: "Effort", Current: "high",
			Values: []extagenttest.OptionValue{
				{Value: "low", Name: "Low"},
				{Value: "high", Name: "High"},
			},
		},
	}
}

// TestEffortReachesTheThinkingLevel: a choice for effort goes to the agent's
// one thought_level option, is stored under its own id, and reaches the agent.
func TestEffortReachesTheThinkingLevel(t *testing.T) {
	t.Run("stored effort is moved to thought_level", func(t *testing.T) {
		f := newFixture(t)
		f.agent.Options = modelAndThoughtLevel()
		f.setChoice("effort", "low")

		if err := f.run("go"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got := configCalls(f.agent)
		if len(got) != 1 || got[0].ConfigID != "thought_level" || got[0].Value != "low" {
			t.Fatalf("set_config_option calls = %+v, want thought_level=low", got)
		}
		saved, _ := f.store.LoadOptions()
		if saved["thought_level"] != "low" {
			t.Errorf("saved choices = %v, want thought_level=low", saved)
		}
		if _, ok := saved["effort"]; ok {
			t.Errorf("saved choices still hold effort: %v", saved)
		}
	})

	t.Run("SetOption effort is stored as thought_level", func(t *testing.T) {
		f := newFixture(t)
		f.agent.Options = modelAndThoughtLevel()
		if err := f.run("first"); err != nil {
			t.Fatalf("first Run: %v", err)
		}
		options, err := f.engine.SetOption("effort", "low")
		if err != nil {
			t.Fatalf("SetOption: %v", err)
		}
		found := false
		for _, option := range options {
			if option.ID == "thought_level" {
				found = true
				if option.Current != "low" {
					t.Errorf("thought_level current = %q, want low", option.Current)
				}
			}
		}
		if !found {
			t.Fatalf("SetOption answered %+v, want the thought_level option", options)
		}
		saved, _ := f.store.LoadOptions()
		if saved["thought_level"] != "low" {
			t.Errorf("saved choices = %v, want thought_level=low", saved)
		}
		if _, ok := saved["effort"]; ok {
			t.Errorf("saved choices hold effort: %v", saved)
		}
		if err := f.run("second"); err != nil {
			t.Fatalf("second Run: %v", err)
		}
		got := configCalls(f.agent)
		if len(got) != 1 || got[0].ConfigID != "thought_level" || got[0].Value != "low" {
			t.Fatalf("set_config_option calls = %+v, want thought_level=low", got)
		}
	})
}

// TestAnAgentOfferingEffortKeepsIt: an agent with an option actually called
// effort keeps the choice under effort, even when it also offers another
// thought_level option.
func TestAnAgentOfferingEffortKeepsIt(t *testing.T) {
	f := newFixture(t)
	f.agent.Options = []extagenttest.Option{
		{
			ID: "model", Category: "model", Name: "Model", Current: "m1",
			Values: []extagenttest.OptionValue{{Value: "m1", Name: "M1"}},
		},
		{
			ID: "effort", Category: "thought_level", Name: "Effort", Current: "high",
			Values: []extagenttest.OptionValue{{Value: "low", Name: "Low"}, {Value: "high", Name: "High"}},
		},
		{
			ID: "thought_level", Category: "thought_level", Name: "Other", Current: "high",
			Values: []extagenttest.OptionValue{{Value: "low", Name: "Low"}, {Value: "high", Name: "High"}},
		},
	}
	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if _, err := f.engine.SetOption("effort", "low"); err != nil {
		t.Fatalf("SetOption: %v", err)
	}
	saved, _ := f.store.LoadOptions()
	if saved["effort"] != "low" {
		t.Errorf("saved choices = %v, want effort=low", saved)
	}
	if _, ok := saved["thought_level"]; ok {
		t.Errorf("the choice was moved to thought_level: %v", saved)
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	got := configCalls(f.agent)
	if len(got) != 1 || got[0].ConfigID != "effort" || got[0].Value != "low" {
		t.Fatalf("set_config_option calls = %+v, want effort=low", got)
	}
}
