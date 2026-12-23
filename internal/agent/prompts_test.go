package agent

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/interaction"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/provider/modelcache"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/skills"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func dummyTools() []registry.Tool {
	return []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly, Description: "Read a file."},
		{Name: "shell.run", Risk: registry.RiskCommand, Description: "Run a shell command."},
	}
}

var (
	promptAccessAsk       = interaction.State{Mode: interaction.ModeAsk, Revision: 1}
	promptAccessVerifyAsk = interaction.State{Mode: interaction.ModeAsk, Verify: true, Revision: 1}
	promptAccessAct       = interaction.State{Mode: interaction.ModeAct, Revision: 1}
	promptAccessAuto      = interaction.State{Mode: interaction.ModeAct, Auto: true, Revision: 1}
	promptAccessSystem    = interaction.State{Mode: interaction.ModeAct, System: true, Revision: 1}
)

func TestBuildSystemPromptIncludesToolArgHints(t *testing.T) {
	tools := []registry.Tool{{
		Name:        "file.read",
		Risk:        registry.RiskReadOnly,
		Description: "Read a file.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
	}}
	msg := BuildSystemPrompt(RoleGeneral, tools, nil, nil, false)
	want := "- file.read (read_only): Read a file. — args: path:string"
	if !strings.Contains(msg.Content, want) {
		t.Fatalf("system prompt missing arg hint %q", want)
	}
}

func TestBaseOutputFormatIncludesSearchFewShot(t *testing.T) {
	if !strings.Contains(baseOutputFormat, `"tool": "repo.search"`) {
		t.Fatal("baseOutputFormat missing repo.search few-shot")
	}
}

func TestBuildSystemPromptListsTools(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, []registry.Tool{
		{Name: "file.read", Description: "Read a workspace file.", Risk: registry.RiskReadOnly},
		{Name: "shell.run", Description: "Run a shell command.", Risk: registry.RiskCommand},
	}, nil, nil, false)

	if msg.Role != schema.RoleSystem {
		t.Fatalf("Role = %q, want %q", msg.Role, schema.RoleSystem)
	}
	if !strings.Contains(msg.Content, "file.read") || !strings.Contains(msg.Content, "shell.run") {
		t.Fatalf("system prompt missing tool names: %s", msg.Content)
	}
	if !strings.Contains(msg.Content, "Marshal") {
		t.Fatalf("system prompt missing agent identity: %s", msg.Content)
	}
}

func TestBuildSystemPromptContainsBaseSections(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	content := msg.Content

	if msg.Role != schema.RoleSystem {
		t.Fatalf("Role = %q, want %q", msg.Role, schema.RoleSystem)
	}

	for _, want := range []string{
		"You are Marshal, a local-friendly coding assistant",
		"You receive a context pack with each turn",
		"Prefer small, verifiable changes",
		"Respond with exactly one JSON object",
		"Available tools:",
		"file.read",
		"shell.run",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("prompt missing expected section %q\n%s", want, content)
		}
	}
}

func TestBaseRulesGuideQuestionToolUsage(t *testing.T) {
	for _, want := range []string{"question.ask", "Decide and act", "state the assumption"} {
		if !strings.Contains(baseRules, want) {
			t.Errorf("baseRules ask rule missing %q:\n%s", want, baseRules)
		}
	}
}

func TestBaseRulesOmitSkillLoadCarveOut(t *testing.T) {
	if strings.Contains(baseRules, "skill.load") {
		t.Errorf("baseRules should not mention skill.load (the skillDirective covers it):\n%s", baseRules)
	}
}

func TestBaseRulesOmitDestructiveCommandRule(t *testing.T) {
	if strings.Contains(baseRules, "Destructive or risky commands require explicit user approval") {
		t.Errorf("baseRules should not include the destructive-command rule (policy enforces it):\n%s", baseRules)
	}
}

func TestBaseRulesOmitSummariseRule(t *testing.T) {
	if strings.Contains(baseRules, "Summarise results clearly") {
		t.Errorf("baseRules should not include the generic 'Summarise results clearly' rule:\n%s", baseRules)
	}
}

func TestBaseRulesKeepShellWriteRule(t *testing.T) {
	for _, want := range []string{
		"file.write or file.edit",
		"not shell redirection, heredocs, or tee",
	} {
		if !strings.Contains(baseRules, want) {
			t.Errorf("baseRules must keep the shell-write rule %q:\n%s", want, baseRules)
		}
	}
}

func TestBaseRulesCondensedAskUserRule(t *testing.T) {
	// The ask_user rule should be condensed to ~100 chars, not the 300+ char version
	if strings.Contains(baseRules, "Prefer question.ask when you have multiple related questions") {
		t.Errorf("baseRules ask_user rule should be condensed (no longer includes the options/multi-select guidance):\n%s", baseRules)
	}
	if !strings.Contains(baseRules, "question.ask") {
		t.Errorf("baseRules must still mention question.ask:\n%s", baseRules)
	}
}

func TestBaseRulesMergedReadBeforeEdit(t *testing.T) {
	// "Never invent file contents" and "Do not read a guessed path" should
	// be merged into one rule, not two separate bullets. The old version
	// had them as two separate lines starting with "- Never invent" and
	// "- Do not read a guessed path". The merged version has them on one
	// line: "- Never invent file contents; read before editing. Do not
	// read a guessed path..."
	if strings.Contains(baseRules, "\n- Do not read a guessed path") {
		t.Errorf("baseRules should merge the read-before-edit and guessed-path rules (guessed-path should not be a separate bullet):\n%s", baseRules)
	}
	if !strings.Contains(baseRules, "Never invent file contents; read before editing. If you are not sure a path exists") {
		t.Errorf("baseRules should contain the merged rule:\n%s", baseRules)
	}
}

func TestBaseRulesForbidShellFileWrites(t *testing.T) {
	for _, want := range []string{
		"file.write or file.edit",
		"not shell redirection, heredocs, or tee",
	} {
		if !strings.Contains(baseRules, want) {
			t.Errorf("baseRules missing shell-write rule %q", want)
		}
	}
}

func TestBuildSystemPromptSystemVariant(t *testing.T) {
	opts := SystemPromptOptions{
		Role:   RoleGeneral,
		Tools:  dummyTools(),
		Access: promptAccessSystem,
	}
	content := buildSystemPrompt(opts).Content
	if !strings.Contains(content, systemAccessDirective) {
		t.Errorf("system variant missing systemAccessDirective:\n%s", content)
	}
	if !strings.Contains(content, "- Write files with the file.write or file.edit tools whenever practical") {
		t.Errorf("system variant missing amended file-tools rule:\n%s", content)
	}
	if strings.Contains(content, "not shell redirection, heredocs, or tee") {
		t.Errorf("system variant should not contain the original file-tools rule:\n%s", content)
	}

	opts.Access.System = false
	content = buildSystemPrompt(opts).Content
	if strings.Contains(content, systemAccessDirective) {
		t.Errorf("default variant should not contain systemAccessDirective:\n%s", content)
	}
	if !strings.Contains(content, "not shell redirection, heredocs, or tee") {
		t.Errorf("default variant missing original file-tools rule:\n%s", content)
	}
	if !strings.Contains(content, baseRules) {
		t.Errorf("default variant should embed baseRules byte-identically")
	}
}

func TestSystemAccessDirectiveAppendedAfterModeDirective(t *testing.T) {
	opts := SystemPromptOptions{
		Role:   RoleGeneral,
		Tools:  dummyTools(),
		Access: promptAccessSystem,
	}
	content := buildSystemPrompt(opts).Content
	modeIdx := strings.Index(content, interactionDirective(promptAccessAct))
	sysIdx := strings.Index(content, systemAccessDirective)
	if modeIdx < 0 {
		t.Fatalf("mode directive missing from prompt:\n%s", content)
	}
	if sysIdx < 0 {
		t.Fatalf("system access directive missing from prompt:\n%s", content)
	}
	if sysIdx < modeIdx {
		t.Errorf("system access directive (at %d) should appear after the mode directive (at %d)", sysIdx, modeIdx)
	}
}

func TestBuildSystemPromptPlannerHasCorrectAllowedActions(t *testing.T) {
	msg := BuildSystemPrompt(RolePlanner, dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, "You are a planner") {
		t.Error("planner role focus missing")
	}
	if !strings.Contains(content, "Allowed actions for this role: answer, final") {
		t.Errorf("planner allowed actions incorrect; got:\n%s", content)
	}
}

func TestBuildSystemPromptImplementerHasCorrectAllowedActions(t *testing.T) {
	msg := BuildSystemPrompt(RoleImplementer, dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, "You are an implementer") {
		t.Error("implementer role focus missing")
	}
	if !strings.Contains(content, "Allowed actions for this role: tool_call, patch, final") {
		t.Errorf("implementer allowed actions incorrect; got:\n%s", content)
	}
}

// The model edits through file.edit now, so the shipped system prompt must
// not spend tokens teaching the retired file.write_patch patch syntax — even
// when the internal tool is still registered and listed.
func TestBuildSystemPromptOmitsRetiredPatchFormat(t *testing.T) {
	tools := append(dummyTools(), registry.Tool{
		Name:        "file.write_patch",
		Risk:        registry.RiskWorkspaceWrite,
		Description: "Apply search/replace patch blocks to workspace files.",
	})
	content := BuildSystemPrompt(RoleGeneral, tools, nil, nil, false).Content

	if strings.Contains(content, "## file.write_patch format") {
		t.Errorf("system prompt still teaches the retired patch format:\n%s", content)
	}
}

func TestBuildSystemPromptContainsActionExamples(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	content := msg.Content

	for _, want := range []string{
		`"type": "answer"`,
		`"type": "tool_call"`,
		`"type": "patch"`,
		`"type": "final"`,
		`"type": "ask_user"`,
		"Unified diffs are also accepted but search/replace is preferred",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("system prompt missing expected content %q\n%s", want, content)
		}
	}
}

func TestBuildSystemPromptNativeModeOmitsJSONEnvelopeScaffolding(t *testing.T) {
	msg := BuildSystemPrompt(RoleImplementer, dummyTools(), nil, nil, true)
	content := msg.Content

	for _, want := range []string{
		"You are Marshal, a local-friendly coding assistant",
		"Prefer small, verifiable changes",
		"You are an implementer",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("native prompt missing expected content %q\n%s", want, content)
		}
	}

	for _, unwanted := range []string{
		"Respond with exactly one JSON object",
		`"rationale"`,
		`"action"`,
		`"actions"`,
		"<<<<<<< SEARCH",
		// NOTE: ">>>>>>> REPLACE" is no longer listed here: baseRules
		// now teaches the terminator as a workflow convention, so it is
		// legitimately present in every mode. A real search/replace
		// example block still contains "<<<<<<< SEARCH", which the
		// preceding entry catches.
		"Do not use unified diff syntax",
		"Allowed actions for this role: tool_call, patch, final",
	} {
		if strings.Contains(content, unwanted) {
			t.Errorf("native prompt contains JSON-envelope scaffolding %q\n%s", unwanted, content)
		}
	}

	if !strings.Contains(content, "Allowed actions for this role: tool_call, final") {
		t.Errorf("native implementer allowed actions incorrect; got:\n%s", content)
	}
}

func TestNativeModeOmitsAvailableToolsProseList(t *testing.T) {
	tools := []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly, Description: "Read a file."},
		{Name: "shell.run", Risk: registry.RiskCommand, Description: "Run a shell command."},
	}
	msg := BuildSystemPrompt(RoleGeneral, tools, nil, nil, true)
	content := msg.Content
	if strings.Contains(content, "Available tools:") {
		t.Errorf("native mode should not contain the Available tools prose list\n%s", content)
	}
	// Tool descriptions should not appear as prose in native mode
	if strings.Contains(content, "Read a file.") {
		t.Errorf("native mode should not include tool descriptions as prose\n%s", content)
	}
}

func TestNativeModeOmitsRetiredModeRequestLine(t *testing.T) {
	msg := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, true, promptAccessAsk)
	content := msg.Content
	if strings.Contains(content, "mode.request: Ask the user to switch") {
		t.Errorf("the retired mode.request advertisement line must not be rendered\n%s", content)
	}
}

func TestJSONModeStillIncludesAvailableToolsList(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	content := msg.Content
	if !strings.Contains(content, "Available tools:") {
		t.Errorf("JSON mode must still include the Available tools prose list\n%s", content)
	}
}

func TestJSONModeOmitsRetiredModeRequestLine(t *testing.T) {
	msg := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAsk)
	content := msg.Content
	if strings.Contains(content, "mode.request: Ask the user to switch") {
		t.Errorf("the retired mode.request advertisement line must not be rendered\n%s", content)
	}
}

func TestBuildSystemPromptImplementerIncludesPatchExample(t *testing.T) {
	msg := BuildSystemPrompt(RoleImplementer, dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, `"type": "patch"`) {
		t.Error("implementer role example missing patch action")
	}
	if !strings.Contains(content, "File:") {
		t.Error("implementer role patch example missing File: header")
	}
}

func TestBuildSystemPromptTesterHasCorrectAllowedActions(t *testing.T) {
	msg := BuildSystemPrompt(RoleTester, dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, "You are a tester") {
		t.Error("tester role focus missing")
	}
	if !strings.Contains(content, "Allowed actions for this role: tool_call, final") {
		t.Errorf("tester allowed actions incorrect; got:\n%s", content)
	}
}

func TestBuildSystemPromptReviewerHasCorrectAllowedActions(t *testing.T) {
	msg := BuildSystemPrompt(RoleReviewer, dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, "You are a reviewer") {
		t.Error("reviewer role focus missing")
	}
	if !strings.Contains(content, "Allowed actions for this role: tool_call, final") {
		t.Errorf("reviewer allowed actions incorrect; got:\n%s", content)
	}
}

func TestBuildSystemPromptUnknownRoleFallsBackToGeneral(t *testing.T) {
	msg := BuildSystemPrompt(AgentRole("nonexistent"), dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, "You are the general agent") {
		t.Error("unknown role should fall back to general agent addendum")
	}
	if !strings.Contains(content, "Allowed actions for this role: answer, tool_call, patch, final, ask_user") {
		t.Error("unknown role should fall back to general agent allowed actions")
	}
}

func TestBuildSystemPromptEachRoleHasAllowedActions(t *testing.T) {
	expected := map[AgentRole]string{
		RoleGeneral:     "Allowed actions for this role: answer, tool_call, patch, final, ask_user",
		RolePlanner:     "Allowed actions for this role: answer, final",
		RoleImplementer: "Allowed actions for this role: tool_call, patch, final",
		RoleTester:      "Allowed actions for this role: tool_call, final",
		RoleReviewer:    "Allowed actions for this role: tool_call, final",
		RoleThread:      "Allowed actions for this role: answer, tool_call, final, ask_user",
	}

	for role, want := range expected {
		msg := BuildSystemPrompt(role, dummyTools(), nil, nil, false)
		content := msg.Content

		if !strings.Contains(content, want) {
			t.Errorf("role %q missing allowed actions line %q\n%s", role, want, content)
		}
	}
}

// TestBuildSystemPromptThreadIsNotTheGeneralAgent pins the thread role's own
// prompt entry: a thread is told what it is and may not be handed the general
// agent's identity, patch action or shell example.
func TestBuildSystemPromptThreadIsNotTheGeneralAgent(t *testing.T) {
	for _, nativeTools := range []bool{false, true} {
		content := BuildSystemPrompt(RoleThread, dummyTools(), nil, nil, nativeTools).Content
		if strings.Contains(content, "You are the general agent") {
			t.Errorf("native=%v: thread prompt carries the general agent focus", nativeTools)
		}
		if !strings.Contains(content, "You are a Marshal thread") {
			t.Errorf("native=%v: thread prompt lacks its own focus", nativeTools)
		}
		idx := strings.Index(content, "Allowed actions for this role: ")
		if idx == -1 {
			t.Fatalf("native=%v: no allowed actions line", nativeTools)
		}
		line := content[idx:]
		if nl := strings.Index(line, "\n"); nl != -1 {
			line = line[:nl]
		}
		if strings.Contains(line, "patch") {
			t.Errorf("native=%v: thread allowed actions list patch: %q", nativeTools, line)
		}
		if nativeTools && !strings.Contains(content, "Use the available native tools") {
			t.Errorf("native=%v: thread prompt lacks the native output format", nativeTools)
		}
	}
}

func TestBuildSystemPromptNativeModeOmitsPatchFromAllowedActions(t *testing.T) {
	expected := map[AgentRole]string{
		RoleGeneral:     "Allowed actions for this role: answer, tool_call, final, ask_user",
		RolePlanner:     "Allowed actions for this role: answer, final",
		RoleImplementer: "Allowed actions for this role: tool_call, final",
		RoleTester:      "Allowed actions for this role: tool_call, final",
		RoleReviewer:    "Allowed actions for this role: tool_call, final",
		RoleThread:      "Allowed actions for this role: answer, tool_call, final, ask_user",
	}

	for role, want := range expected {
		msg := BuildSystemPrompt(role, dummyTools(), nil, nil, true)
		content := msg.Content

		if !strings.Contains(content, want) {
			t.Errorf("native role %q missing allowed actions line %q\n%s", role, want, content)
		}
		idx := strings.Index(content, "Allowed actions for this role: ")
		if idx == -1 {
			t.Errorf("native role %q missing allowed actions line\n%s", role, content)
			continue
		}
		actionsLine := content[idx:]
		if nl := strings.Index(actionsLine, "\n"); nl != -1 {
			actionsLine = actionsLine[:nl]
		}
		if strings.Contains(actionsLine, "patch") {
			t.Errorf("native role %q should not list patch in allowed actions line %q", role, actionsLine)
		}
	}
}

func TestBuildPlanningPromptIncludesGoal(t *testing.T) {
	msg := BuildPlanningPrompt("Fix the failing parser test")
	if msg.Role != schema.RoleUser {
		t.Fatalf("Role = %q, want %q", msg.Role, schema.RoleUser)
	}
	if !strings.Contains(msg.Content, "Fix the failing parser test") {
		t.Fatalf("planning prompt missing goal: %s", msg.Content)
	}
}

func TestBuildToolResultMessageIncludesSummaryAndContent(t *testing.T) {
	result := registry.ToolResult{Summary: "read 10 lines", Content: "package main"}
	msg := BuildToolResultMessage("file.read", result)

	if !strings.Contains(msg.Content, "file.read") {
		t.Fatalf("missing tool name: %s", msg.Content)
	}
	if !strings.Contains(msg.Content, "read 10 lines") {
		t.Fatalf("missing summary: %s", msg.Content)
	}
	if !strings.Contains(msg.Content, "package main") {
		t.Fatalf("missing content: %s", msg.Content)
	}
}

func TestBuildToolErrorMessageIncludesReason(t *testing.T) {
	msg := BuildToolErrorMessage("shell.run", "denied by policy: blocked command")
	if !strings.Contains(msg.Content, "shell.run") || !strings.Contains(msg.Content, "denied by policy") {
		t.Fatalf("tool error message = %q", msg.Content)
	}
}

func TestBuildCorrectionMessageIncludesErrorText(t *testing.T) {
	msg := BuildCorrectionMessage(errors.New("no JSON action object found"))
	if !strings.Contains(msg.Content, "no JSON action object found") {
		t.Fatalf("correction message = %q", msg.Content)
	}
	var decoded map[string]any
	if json.Unmarshal([]byte(msg.Content), &decoded) == nil {
		t.Fatal("correction message should be plain instructive text, not JSON")
	}
}

func TestBuildContextPackMessageReturnsFalseForEmptyPack(t *testing.T) {
	msg, ok := BuildContextPackMessage(contextpack.Pack{})
	if ok {
		t.Fatalf("ok = true, want false")
	}
	if msg.Content != "" {
		t.Fatalf("msg.Content = %q, want empty", msg.Content)
	}
}

func TestBuildSystemPromptDescribesParallelActionsArray(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, `"actions"`) {
		t.Error("system prompt missing parallel actions array description")
	}
	if !strings.Contains(content, "parallel read-only work") {
		t.Error("system prompt missing parallel read-only guidance")
	}
	if !strings.Contains(content, "read-only tools are:") {
		t.Error("system prompt missing read-only actions[] rule sentence")
	}
	if !strings.Contains(content, "file.read") {
		t.Error("system prompt read-only list missing file.read")
	}
}

func TestBuildSystemPromptReadOnlyListExcludesWriteTools(t *testing.T) {
	tools := []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly, Description: "Read a file."},
		{Name: "shell.run", Risk: registry.RiskCommand, Description: "Run a shell command."},
	}
	msg := BuildSystemPrompt(RoleGeneral, tools, nil, nil, false)

	const prefix = "read-only tools are: "
	i := strings.Index(msg.Content, prefix)
	if i < 0 {
		t.Fatalf("system prompt missing read-only list: %s", msg.Content)
	}
	const suffix = ". Any tool that is not read-only"
	rest := msg.Content[i+len(prefix):]
	end := strings.Index(rest, suffix)
	if end < 0 {
		t.Fatalf("read-only list missing sentence terminator: %s", rest)
	}
	list := rest[:end]
	if !strings.Contains(list, "file.read") {
		t.Errorf("read-only list %q missing file.read", list)
	}
	if strings.Contains(list, "shell.run") {
		t.Errorf("read-only list %q must not contain shell.run", list)
	}
}

// TestBuildSystemPromptReadOnlyListExcludesSerialTools verifies the
// advertised actions[] list names only tools that are genuinely safe to
// run concurrently. question.ask / mode.request / skill.load
// are read-only but serial-gated by executeActions, and tools.select
// mutates session state a sibling call may be reading; advertising any of
// them invites a parallel call the runner has to serialise or that races.
func TestBuildSystemPromptReadOnlyListExcludesSerialTools(t *testing.T) {
	tools := []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly, Description: "Read a file."},
		{Name: "question.ask", Risk: registry.RiskReadOnly, Description: "Ask."},
		{Name: "mode.request", Risk: registry.RiskReadOnly, Description: "Request a mode."},
		{Name: "skill.load", Risk: registry.RiskReadOnly, Description: "Load a skill."},
		{Name: "tools.select", Risk: registry.RiskReadOnly, Description: "Select tools."},
	}
	msg := BuildSystemPrompt(RoleGeneral, tools, nil, nil, false)

	const prefix = "read-only tools are: "
	i := strings.Index(msg.Content, prefix)
	if i < 0 {
		t.Fatalf("system prompt missing read-only list: %s", msg.Content)
	}
	const suffix = ". Any tool that is not read-only"
	rest := msg.Content[i+len(prefix):]
	end := strings.Index(rest, suffix)
	if end < 0 {
		t.Fatalf("read-only list missing sentence terminator: %s", rest)
	}
	list := rest[:end]
	if !strings.Contains(list, "file.read") {
		t.Errorf("read-only list %q missing file.read", list)
	}
	for _, name := range []string{"question.ask", "mode.request", "skill.load", "tools.select"} {
		if strings.Contains(list, name) {
			t.Errorf("read-only list %q must not advertise %s", list, name)
		}
	}
}

// TestBuildSystemPromptOmitsEmptyReadOnlyList guards the degenerate case:
// a registry with no batch-safe read-only tools must not render a dangling
// "read-only tools are: ." fragment.
func TestBuildSystemPromptOmitsEmptyReadOnlyList(t *testing.T) {
	tools := []registry.Tool{
		{Name: "shell.run", Risk: registry.RiskCommand, Description: "Run a shell command."},
	}
	msg := BuildSystemPrompt(RoleGeneral, tools, nil, nil, false)

	if strings.Contains(msg.Content, "read-only tools are:") {
		t.Errorf("system prompt must omit an empty read-only list:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "Each actions[] entry must be a read-only tool_call.") {
		t.Errorf("system prompt missing the read-only actions[] rule:\n%s", msg.Content)
	}
}

func TestBuildContextPackMessageRendersPack(t *testing.T) {
	msg, ok := BuildContextPackMessage(contextpack.Pack{
		Sections: []contextpack.Section{
			{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4},
		},
		TokenUsage: contextpack.TokenUsage{MaxTokens: 12000, EstimatedTokens: 4},
	})
	if !ok {
		t.Fatalf("ok = false, want true")
	}
	if msg.Role != schema.RoleUser {
		t.Fatalf("Role = %q, want %q", msg.Role, schema.RoleUser)
	}
	if !strings.Contains(msg.Content, "Project context pack:") || !strings.Contains(msg.Content, "Project: marshal") {
		t.Fatalf("context message missing rendered pack:\n%s", msg.Content)
	}
}

func TestBuildSystemPromptIncludesAvailableSkills(t *testing.T) {
	idx := skills.NewIndex()
	msg := BuildSystemPrompt(RoleGeneral, nil, idx, nil, false)
	content := msg.Content

	if !strings.Contains(content, "Skills") {
		t.Fatal("system prompt should contain a Skills section placeholder")
	}
}

func TestBuildSystemPromptWithSkills(t *testing.T) {
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{Name: "debug", Description: "Debugging workflow"})
	idx.Set("deploy", skills.Skill{Name: "deploy", Description: "Deployment workflows"})

	msg := BuildSystemPrompt(RoleGeneral, nil, idx, nil, false)
	content := msg.Content

	if !strings.Contains(content, "`debug`") {
		t.Fatal("system prompt should list debug skill")
	}
	if !strings.Contains(content, "`deploy`") {
		t.Fatal("system prompt should list deploy skill")
	}
	if !strings.Contains(content, "Debugging workflow") {
		t.Fatal("system prompt should include skill descriptions")
	}
	if !strings.Contains(content, "skill.load") {
		t.Fatal("system prompt should mention skill.load")
	}
}

func TestBuildSystemPromptWithActiveSkills(t *testing.T) {
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{Name: "debug", Description: "Debugging workflow"})

	active := []string{"debug"}
	msg := BuildSystemPrompt(RoleGeneral, nil, idx, active, false)
	content := msg.Content

	if !strings.Contains(content, "ACTIVE") {
		t.Fatal("system prompt should mark a loaded skill as active")
	}
	if !strings.Contains(content, "`debug`") {
		t.Fatal("system prompt should list active skill name")
	}
}

// An active skill must not hide the rest of the roster. Skill suites are
// interconnected — one skill routinely tells the model to load another —
// so dropping the list on the first load stranded every remaining skill.
func TestBuildSystemPromptKeepsRosterWhenSkillActive(t *testing.T) {
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{Name: "debug", Description: "Debugging workflow"})
	idx.Set("deploy", skills.Skill{Name: "deploy", Description: "Deployment workflows"})

	content := BuildSystemPrompt(RoleGeneral, nil, idx, []string{"debug"}, false).Content

	if !strings.Contains(content, "`deploy`") || !strings.Contains(content, "Deployment workflows") {
		t.Fatalf("inactive skills must stay listed while another is active:\n%s", content)
	}
	if !strings.Contains(content, "skill.load") {
		t.Fatal("system prompt should still explain skill.load while a skill is active")
	}
}

func TestBuildSystemPromptNoSkills(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, nil, nil, nil, false)
	content := msg.Content

	if !strings.Contains(content, "No skills are available") {
		t.Fatal("system prompt should note no skills when index is nil")
	}
}

func TestBuildSystemPromptEmptySkillIndex(t *testing.T) {
	idx := skills.NewIndex()
	msg := BuildSystemPrompt(RoleGeneral, nil, idx, nil, false)
	content := msg.Content

	if !strings.Contains(content, "No skills are available") {
		t.Fatal("system prompt should note no skills when index is empty")
	}
}

func TestBuildSystemPromptRepoScoutRole(t *testing.T) {
	msg := BuildSystemPrompt(RoleRepoScout, nil, nil, nil, false)
	if !strings.Contains(msg.Content, "repo scout") {
		t.Fatalf("repo scout system prompt missing role focus:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "tool_call, final") {
		t.Fatalf("repo scout system prompt missing allowed actions:\n%s", msg.Content)
	}
}

func TestSDDRoleAddenda(t *testing.T) {
	for _, role := range []AgentRole{RoleSDDImplementer, RoleSDDReviewer, RoleSDDBranchReviewer} {
		msg := BuildSystemPrompt(role, dummyTools(), nil, nil, false)
		if !strings.Contains(msg.Content, "SDD") {
			t.Errorf("role %s: system prompt missing SDD context", role)
		}
		addendum, ok := roleAddenda[role]
		if !ok {
			t.Errorf("role %s: no addendum in roleAddenda map", role)
			continue
		}
		if len(addendum.allowedActions) == 0 {
			t.Errorf("role %s: addendum has no allowed actions", role)
		}
	}
}

func TestSDDPlanAuthorRolePrompt(t *testing.T) {
	msg := BuildSystemPrompt(RoleSDDPlanAuthor, dummyTools(), nil, nil, false)
	if !strings.Contains(msg.Content, "plan author") {
		t.Errorf("plan-author system prompt missing authoring language: %q", msg.Content)
	}
	if !strings.Contains(msg.Content, "approved design") {
		t.Errorf("plan-author system prompt missing approved-design handoff: %q", msg.Content)
	}
	// The role's allowed-actions line must not include ask_user, even though
	// the shared base rules mention it.
	allowed := "Allowed actions for this role:"
	idx := strings.Index(msg.Content, allowed)
	if idx < 0 {
		t.Fatalf("plan-author system prompt missing allowed-actions line")
	}
	line := msg.Content[idx:]
	if end := strings.IndexByte(line, '\n'); end >= 0 {
		line = line[:end]
	}
	if strings.Contains(line, "ask_user") {
		t.Errorf("plan-author allowed actions must exclude ask_user: %q", line)
	}
}

func TestInteractionDirectiveAsk(t *testing.T) {
	d := interactionDirective(promptAccessAsk)
	for _, want := range []string{"Ask mode", "read-only", "mode.request", "require Act"} {
		if !strings.Contains(d, want) {
			t.Errorf("Ask directive missing %q:\n%s", want, d)
		}
	}
	for _, notWant := range []string{"produce a numbered plan", "You are in plan mode", "default mode"} {
		if strings.Contains(d, notWant) {
			t.Errorf("Ask directive should not contain %q:\n%s", notWant, d)
		}
	}
}

func TestInteractionDirectiveAskDoesNotForcePlan(t *testing.T) {
	d := interactionDirective(promptAccessAsk)
	if strings.Contains(d, "ask ALL of them") || strings.Contains(d, "one round of questions") {
		t.Fatalf("Ask directive must not force the retired one-round Q&A workflow:\n%s", d)
	}
	if !strings.Contains(d, "does not force a numbered plan") {
		t.Fatalf("Ask directive should explicitly reject a forced numbered plan:\n%s", d)
	}
}

func TestInteractionDirectiveAskMentionsGrant(t *testing.T) {
	d := interactionDirective(promptAccessAsk)
	if !strings.Contains(d, "Ask mode") {
		t.Errorf("Ask directive %q should mention 'Ask mode'", d)
	}
	if !strings.Contains(d, "mode.request") {
		t.Errorf("Ask directive %q should mention mode.request", d)
	}
}

func TestInteractionDirectiveAct(t *testing.T) {
	d := interactionDirective(promptAccessAct)
	if !strings.Contains(d, "Act mode") {
		t.Errorf("Act directive %q should mention 'Act mode'", d)
	}
	if !strings.Contains(d, "Routine file changes need no per-change approval") {
		t.Errorf("Act directive %q should describe routine edits without per-change approval", d)
	}
	if strings.Contains(d, "mode.request") {
		t.Errorf("Act directive %q should not tell the agent to request a mode switch", d)
	}
}

func TestInteractionDirectiveAuto(t *testing.T) {
	d := interactionDirective(promptAccessAuto)
	if !strings.Contains(d, "Auto is enabled") {
		t.Errorf("Auto directive %q should mention 'Auto is enabled'", d)
	}
	if !strings.Contains(d, "Do not ask clarification questions") {
		t.Errorf("Auto directive %q should forbid clarification questions", d)
	}
	if !strings.Contains(d, "without waiting for user approval") {
		t.Errorf("Auto directive %q must preauthorize review gates", d)
	}
}

func TestNativeOutputFormatOmitsAskUserParagraph(t *testing.T) {
	// The ask_user guidance is in baseRules; nativeOutputFormat should
	// not duplicate it.
	if strings.Contains(nativeOutputFormat, "ask_user") {
		t.Errorf("nativeOutputFormat should not contain ask_user guidance (it's in baseRules):\n%s", nativeOutputFormat)
	}
	if strings.Contains(nativeOutputFormat, "materially different") {
		t.Errorf("nativeOutputFormat should not contain the broad-scope ask_user paragraph:\n%s", nativeOutputFormat)
	}
}

func TestNativeOutputFormatKeepsJSONObjectRule(t *testing.T) {
	for _, want := range []string{
		"single valid JSON object",
		"Do not concatenate multiple JSON objects",
	} {
		if !strings.Contains(nativeOutputFormat, want) {
			t.Errorf("nativeOutputFormat missing JSON-object rule %q:\n%s", want, nativeOutputFormat)
		}
	}
}

func TestAutoModeDirectiveOmitsRetraction(t *testing.T) {
	d := interactionDirective(promptAccessAuto)
	if !strings.Contains(d, "Do not ask clarification questions") {
		t.Errorf("Auto directive must forbid clarification questions:\n%s", d)
	}
	if strings.Contains(d, "do not apply") {
		t.Errorf("auto directive should not contain the retraction sentence:\n%s", d)
	}
}

func TestBuildSystemPromptWithAccessDirectives(t *testing.T) {
	tests := []struct {
		name    string
		access  interaction.State
		want    string // substring the content must contain
		notWant string // substring the content must NOT contain (empty = skip)
	}{
		{
			name:    "ask mode",
			access:  promptAccessAsk,
			want:    "Ask mode",
			notWant: "produce a numbered plan",
		},
		{
			name:    "act mode",
			access:  promptAccessAct,
			want:    "Act mode",
			notWant: "mode.request",
		},
		{
			name:    "act with auto",
			access:  promptAccessAuto,
			want:    "Auto is enabled",
			notWant: "mode.request",
		},
		{
			name:    "act with system",
			access:  promptAccessSystem,
			want:    systemAccessDirective,
			notWant: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, false, tt.access)
			content := msg.Content

			if !strings.Contains(content, tt.want) {
				t.Errorf("BuildSystemPromptWithMode(%+v) content missing %q\n%s", tt.access, tt.want, content)
			}
			if tt.notWant != "" && strings.Contains(content, tt.notWant) {
				t.Errorf("BuildSystemPromptWithMode(%+v) content contains unexpected %q\n%s", tt.access, tt.notWant, content)
			}
		})
	}
}

func TestBuildSystemPromptWithModeAskMentionsModeRequest(t *testing.T) {
	msg := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAsk)
	content := msg.Content

	if !strings.Contains(content, "mode.request") {
		t.Errorf("Ask prompt should mention mode.request\n%s", content)
	}
	if strings.Contains(content, "mode.request: Ask the user to switch") {
		t.Errorf("retired mode.request advertisement line must not be rendered\n%s", content)
	}
}

func TestInteractionPromptUsesAskActAndModifiers(t *testing.T) {
	tests := []struct {
		name    string
		access  interaction.State
		want    []string
		notWant []string
	}{
		{
			name:   "ask",
			access: promptAccessAsk,
			want:   []string{"Ask mode", "read-only", "mode.request", "require Act"},
			// Ask no longer forces the retired plan-mode workflow.
			notWant: []string{"You are in plan mode", "produce a numbered plan"},
		},
		{
			name:    "act",
			access:  promptAccessAct,
			want:    []string{"Act mode", "Routine file changes need no per-change approval"},
			notWant: []string{"Ask mode", "mode.request"},
		},
		{
			name:    "act auto",
			access:  promptAccessAuto,
			want:    []string{"Act mode", "Auto is enabled", "Do not ask clarification questions"},
			notWant: []string{"Ask mode"},
		},
		{
			name:    "act system",
			access:  promptAccessSystem,
			want:    []string{"Act mode", systemAccessDirective},
			notWant: []string{"Auto is enabled"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, false, tt.access).Content
			for _, want := range tt.want {
				if !strings.Contains(content, want) {
					t.Errorf("prompt missing %q:\n%s", want, content)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(content, notWant) {
					t.Errorf("prompt contains unexpected %q:\n%s", notWant, content)
				}
			}
		})
	}
}

func TestFullAutoContinuesThroughSkillReviewGates(t *testing.T) {
	d := interactionDirective(promptAccessAuto)
	for _, want := range []string{"without waiting for user approval", "Complete required skill, spec, plan, and code reviews automatically", "All operation confirmations", "Do not ask clarification questions or request permission"} {
		if !strings.Contains(d, want) {
			t.Fatalf("Full Auto directive missing %q: %s", want, d)
		}
	}
	for _, wrong := range []string{"Auto does not grant System", "review still stops", "Destructive operations need approval"} {
		if strings.Contains(d, wrong) {
			t.Fatalf("Full Auto directive contains obsolete gate %q", wrong)
		}
	}
}

func TestActPlanningWorkflowNeedsNoModeSwitch(t *testing.T) {
	d := interactionDirective(promptAccessAct)
	if strings.Contains(d, "mode.request") || strings.Contains(d, "plan mode") {
		t.Fatalf("Act must not require a mode switch to plan:\n%s", d)
	}
	if !strings.Contains(d, "without permission prompts") {
		t.Fatalf("Act should describe planning work as part of the normal workflow:\n%s", d)
	}
	// Planning is a skill workflow in Act, not a separate prompt mode.
	content := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAct).Content
	if strings.Contains(content, "If you need to make changes, call the mode.request tool") {
		t.Fatalf("Act prompt still tells the agent to request an editing mode:\n%s", content)
	}
}

func TestBuildSystemPromptIncludesWorkingDir(t *testing.T) {
	wantDir := "/Users/alecpullen/projects/marshal"
	msg := BuildSystemPromptWithAddendum(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAct, "", wantDir, "")
	if !strings.Contains(msg.Content, wantDir) {
		t.Fatalf("system prompt missing working dir %q\n%s", wantDir, msg.Content)
	}
	if !strings.Contains(msg.Content, "shell.run executes with this directory as its cwd") {
		t.Errorf("system prompt missing cwd guidance\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "do not prefix paths with .marshal/worktrees/<branch>/ yourself") {
		t.Errorf("system prompt missing worktree-root guidance\n%s", msg.Content)
	}
}

// TestInitialPromptNamesBoundWorkspace pins the first prompt a turn sends: it
// names the root the session is actually bound to. A session in a worktree
// used to keep describing the launch directory, so every relative path the
// model wrote went one tree too far up.
func TestInitialPromptNamesBoundWorkspace(t *testing.T) {
	state := newTestState(t)
	projectRoot := state.WorkingDir
	worktree := t.TempDir()
	state.SetWorkspace(session.Workspace{ProjectRoot: projectRoot, ActiveRoot: worktree, Branch: "feat/bound"})

	r := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.pinPromptAccess()

	msg := r.systemPromptMessage()
	if !strings.Contains(msg.Content, "The workspace root is "+worktree) {
		t.Fatalf("initial prompt does not name the bound workspace %q:\n%s", worktree, msg.Content)
	}
	if strings.Contains(msg.Content, "The workspace root is "+projectRoot) {
		t.Fatalf("initial prompt still names the launch directory %q:\n%s", projectRoot, msg.Content)
	}
}

func TestBuildSystemPromptOmitsWorkingDirWhenEmpty(t *testing.T) {
	msg := BuildSystemPromptWithAddendum(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAct, "", "", "")
	if strings.Contains(msg.Content, "The workspace root is") {
		t.Errorf("empty workingDir should not inject workspace root line\n%s", msg.Content)
	}
}

func TestBuildSystemPromptNativeOmitsRetiredPatchFormat(t *testing.T) {
	tools := append(dummyTools(), registry.Tool{
		Name:        "file.write_patch",
		Risk:        registry.RiskWorkspaceWrite,
		Description: "Apply search/replace patch blocks to workspace files.",
	})
	msg := BuildSystemPromptWithAddendum(RoleGeneral, tools, nil, nil, nil, true, promptAccessAct, "", "/tmp/workspace", "")
	content := msg.Content

	for _, unwanted := range []string{
		"## file.write_patch format",
		"<<<<<<< SEARCH",
		">>>>>>> REPLACE",
	} {
		if strings.Contains(content, unwanted) {
			t.Errorf("native system prompt still teaches the retired patch format %q\n%s", unwanted, content)
		}
	}
}

func TestBuildSystemPromptWithAddendum(t *testing.T) {
	msg := BuildSystemPromptWithAddendum(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAct, "Be extra careful with diffs.", "", "")
	if !strings.Contains(msg.Content, "Be extra careful with diffs.") {
		t.Fatalf("addendum missing from prompt:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, baseRules) {
		t.Fatalf("base rules dropped when addendum present")
	}
}

func TestBaseRulesEncourageEarlyFinal(t *testing.T) {
	for _, want := range []string{
		"only to obtain facts",
		"produce a final answer",
		"Stop after validation",
	} {
		if !strings.Contains(baseRules, want) {
			t.Errorf("baseRules missing %q", want)
		}
	}
}

// The shipped rules must not carry this repository's own workflow: where
// specs live, how to review, and how to merge are product-neutral or belong
// in the repo's AGENTS.md / the relevant tool description.
func TestBaseRulesCarryNoRepoSpecificWorkflow(t *testing.T) {
	for _, rules := range []string{baseRules, baseRulesSystem} {
		for _, banned := range []string{
			".docs-archive",
			"dispatch a reviewer subagent",
			"workspace.finish",
		} {
			if strings.Contains(rules, banned) {
				t.Errorf("base rules must not mention %q:\n%s", banned, rules)
			}
		}
		if strings.Contains(rules, ">>>>>>> REPLACE") {
			t.Errorf("base rules must not teach the retired patch format:\n%s", rules)
		}
	}
}

// TestBaseRulesForbidsContextExhaustionFinalize pins the rule that stops the
// model ending a turn on a false belief that its context is exhausted. Both
// compositions, because the system-access variant drifts independently.
func TestBaseRulesForbidsContextExhaustionFinalize(t *testing.T) {
	for _, rules := range []string{baseRules, baseRulesSystem} {
		if !strings.Contains(rules, "Never end a turn because you believe your context is nearly exhausted") {
			t.Errorf("rules missing the context-exhaustion rule:\n%s", rules)
		}
	}
}

// TestContextRuleIsScopedToContext is the collision guard against
// finalizePressureMessage: the tool-iteration pressure message is a real
// signal, so the new rule must not teach the model to ignore it.
func TestContextRuleIsScopedToContext(t *testing.T) {
	if !strings.Contains(ruleContextBudget, "context") {
		t.Fatalf("ruleContextBudget must mention context:\n%s", ruleContextBudget)
	}
	for _, banned := range []string{"tool", "iteration"} {
		if strings.Contains(ruleContextBudget, banned) {
			t.Errorf("ruleContextBudget must not mention %q — it would collide with the tool-iteration pressure message:\n%s", banned, ruleContextBudget)
		}
	}
}

// The existing ask_user example ("archive or delete") is a narrow binary
// fork. Live testing (Kimi's kimi-for-coding, "improve the retry behavior
// in the provider layer") showed a model treating a broad, open-ended
// request as having one "obvious" interpretation and just implementing it,
// without surfacing that several materially different directions existed.
// A second example matching that exact shape of ambiguity — broad scope,
// multiple valid directions, not a binary fork — should make the existing
// "ask if a decision would materially change the outcome" rule easier for
// a model to generalize to open-ended requests, not just yes/no forks.
func TestBuildSystemPromptContainsBroadScopeAskUserExample(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	content := msg.Content
	for _, want := range []string{
		"broad", "materially different",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("system prompt missing broad-scope ask_user guidance (expected to mention %q)\n%s", want, content)
		}
	}
}

// Native mode gets zero ask_user examples today (nativeOutputFormat has no
// examples block at all, unlike the JSON path's baseOutputFormat) even
// though ask_user is registered as a real tool for RoleGeneral in native
// mode too. Add at least one example so native-mode models have the same
// concrete guidance the JSON path already has.
func TestBuildSystemPromptNativeModeIncludesAskUserExample(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, true)
	content := msg.Content
	if !strings.Contains(content, "ask_user") {
		t.Errorf("native-mode system prompt has no ask_user guidance at all\n%s", content)
	}
}

// TestBuildWorkingStateIncludesBudgetLine pins the live budget line the
// model reads each request. Without it the model has no way to tell how
// much room is left, which is what drove the improvised "my context is
// nearly exhausted" narration.
func TestBuildWorkingStateIncludesBudgetLine(t *testing.T) {
	pack := contextpack.Pack{
		Sections: []contextpack.Section{
			{Kind: contextpack.SectionToolOutput, Title: "Tool Output", Content: "package main", EstimatedTokens: 3},
		},
	}
	msg, ok := BuildWorkingStateMessage(pack, WorkingStateBudget{Used: 485000, Window: 65536, Threshold: 47513})
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if !msg.Volatile {
		t.Fatalf("budget line must ride the volatile tail, got %+v", msg)
	}
	for _, want := range []string{"485000", "65536", "47513", "Context budget"} {
		if !strings.Contains(msg.Content, want) {
			t.Errorf("budget line missing %q:\n%s", want, msg.Content)
		}
	}
	if !strings.HasPrefix(msg.Content, "Context budget:") {
		t.Errorf("budget line must lead the tail:\n%s", msg.Content)
	}
}

// TestBuildWorkingStateOmitsBudgetWhenUnknown guards the unknown-window
// path: no window means no line, never a row of zeros that reads as a
// real budget of nothing.
func TestBuildWorkingStateOmitsBudgetWhenUnknown(t *testing.T) {
	pack := contextpack.Pack{
		Sections: []contextpack.Section{
			{Kind: contextpack.SectionToolOutput, Title: "Tool Output", Content: "package main", EstimatedTokens: 3},
		},
	}
	msg, ok := BuildWorkingStateMessage(pack, WorkingStateBudget{})
	if !ok {
		t.Fatal("ok = false, want true (the pack still renders)")
	}
	if strings.Contains(msg.Content, "Context budget") {
		t.Errorf("unknown window must omit the budget line:\n%s", msg.Content)
	}
	if strings.Contains(msg.Content, "0 window") {
		t.Errorf("unknown window must not render zeros:\n%s", msg.Content)
	}
}

// TestBuildWorkingStateBudgetLineAloneStillRenders covers the tail being
// nothing but the budget line: an empty volatile pack with a known window
// must still produce a message, or the model loses the only budget signal
// on turns with no todos, snippets or tool output.
func TestBuildWorkingStateBudgetLineAloneStillRenders(t *testing.T) {
	msg, ok := BuildWorkingStateMessage(contextpack.Pack{}, WorkingStateBudget{Used: 10, Window: 65536, Threshold: 47513})
	if !ok {
		t.Fatal("ok = false, want true: the budget line alone is a valid tail")
	}
	if strings.TrimSpace(msg.Content) == "" {
		t.Fatal("budget line rendered empty content")
	}
	if !msg.Volatile {
		t.Fatal("tail not marked Volatile")
	}
}

// RoleSubtask's prompt used to claim "You MUST NOT attempt to write, modify,
// patch, or run arbitrary commands" — but SubtaskScopeView deliberately keeps
// shell.run and file.write_patch available (see
// TestSubtaskScopeViewFiltersTools's "implementation tools must be visible
// to child"), so that claim was false. The only restriction that is
// actually enforced (and actually needs to be, since a subtask's child
// session has no user who could ever answer a question) is question.ask.
// The prompt must describe reality, not an aspirational restriction nobody
// enforces.
func TestBuildSystemPromptSubtaskDescribesActualCapabilities(t *testing.T) {
	msg := BuildSystemPrompt(RoleSubtask, dummyTools(), nil, nil, false)
	content := msg.Content

	for _, unwanted := range []string{
		"MUST NOT attempt to write, modify, patch, or run arbitrary commands",
		"read-only subtask",
	} {
		if strings.Contains(content, unwanted) {
			t.Errorf("subtask prompt still claims a restriction that isn't enforced: %q\n%s", unwanted, content)
		}
	}
	if !strings.Contains(content, "question.ask") && !strings.Contains(content, "prompt the user") {
		t.Errorf("subtask prompt lost the one restriction that IS real (cannot ask the user)\n%s", content)
	}
}

// The todo guidance lives in todo.write's own description (Tier 2a moved it
// there from a system-prompt addendum), so the system prompt must not carry
// a second copy of it. That matters beyond redundancy: swarm's
// read-only-scoped roles (planner, scouts, reviewer — ScopeReadOnly) and the
// tester (ScopeTester) are built from registry.ReadOnlyView / TesterView,
// neither of which includes todo.write (RiskWorkspaceWrite), so prompt text
// teaching it would tell those roles to use a tool they do not have.
func TestPromptOmitsTodoWriteGuidanceWithoutTheTool(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	if strings.Contains(msg.Content, "todo.write") {
		t.Errorf("prompt references todo.write but it is not in the tool list\n%s", msg.Content)
	}
}

// Auto's directive must tell the model not to ask the user questions, in
// both native and JSON modes.
func TestBuildSystemPromptAutoModeOverridesAskUserExamples(t *testing.T) {
	for _, native := range []bool{false, true} {
		msg := BuildSystemPromptWithMode(RoleGeneral, dummyTools(), nil, nil, nil, native, promptAccessAuto)
		content := msg.Content
		if !strings.Contains(content, "Do not ask clarification questions") {
			t.Fatalf("native=%v: auto mode prompt missing the no-questions directive\n%s", native, content)
		}
	}
}

// Live evidence (Kimi's kimi-for-coding-highspeed against the real
// marshal source tree): 7 of 17 tool failures in one turn were file.read
// calls against plausible-sounding but nonexistent paths guessed from Go
// naming conventions (e.g. "internal/llm/routing/preset.go" when no such
// file exists anywhere in the repo) -- pure wasted iterations, since no
// amount of fuzzy-matching in file.read's error can suggest a file that
// isn't there. The rule set must explicitly discourage guessing a path
// before verifying it exists.
func TestBuildTruncationMessageNamesToolsAndReason(t *testing.T) {
	msg := BuildTruncationMessage([]string{"file.write_patch"})
	if msg.Role != schema.RoleUser {
		t.Fatalf("Role = %q, want %q — the JSON-action path has no tool-call IDs to answer", msg.Role, schema.RoleUser)
	}
	if !strings.Contains(msg.Content, "file.write_patch") {
		t.Fatalf("content must name the refused tool: %q", msg.Content)
	}
	if !strings.Contains(msg.Content, "truncated") {
		t.Fatalf("content must explain the truncation: %q", msg.Content)
	}
}

func TestBuildSystemPromptDiscouragesGuessingFilePaths(t *testing.T) {
	msg := BuildSystemPrompt(RoleGeneral, dummyTools(), nil, nil, false)
	content := msg.Content
	if !strings.Contains(content, "guessed path") && !strings.Contains(content, "guessing a path") {
		t.Errorf("prompt missing guidance against guessing file paths before verifying they exist\n%s", content)
	}
}

func TestSkillDirectiveIsCondensed(t *testing.T) {
	for _, want := range []string{
		"skill.load",
		"YOUR job",
		"BEFORE acting",
	} {
		if !strings.Contains(skillDirective, want) {
			t.Errorf("skillDirective missing %q:\n%s", want, skillDirective)
		}
	}
	if len(skillDirective) > 400 {
		t.Errorf("skillDirective is %d chars, should be under 400 (was 1041)", len(skillDirective))
	}
}

func TestSkillDirectiveStillMentionsAgentRun(t *testing.T) {
	// The condensed directive should still mention agent.run for
	// skill-driven subagents.
	if !strings.Contains(skillDirective, "agent.run") {
		t.Errorf("skillDirective should still mention agent.run:\n%s", skillDirective)
	}
}

func TestSkillReminderDroppedFromPrompt(t *testing.T) {
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{Name: "debug", Description: "Debugging"})
	content := BuildSystemPrompt(RoleGeneral, nil, idx, nil, false).Content
	if strings.Contains(content, "Reminder: check the Skills list") {
		t.Errorf("skillReminder should not appear in the prompt:\n%s", content)
	}
}

// TestSkillDirectiveFavorsRelevance: the old directive said "When in doubt,
// load it", which drove misfit loads (brainstorming/writing-plans on an
// execute-existing-plan task — postmortem 2026-08-06). The directive must
// now push the other way: load only what directly applies.
func TestSkillDirectiveFavorsRelevance(t *testing.T) {
	if strings.Contains(skillDirective, "When in doubt, load it") {
		t.Fatal("directive still encourages speculative loads")
	}
	if !strings.Contains(skillDirective, "directly matches") {
		t.Fatal("directive should require a direct task match")
	}
}

func TestSkillDirectiveMentionsAgentRun(t *testing.T) {
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{Name: "debug", Description: "debugging", Body: "# Debug\n"})
	msg := BuildSystemPrompt(RoleGeneral, nil, idx, nil, false)
	if !strings.Contains(msg.Content, "agent.run") {
		t.Fatalf("system prompt should tell the model to use agent.run for skill-driven subagents:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "dispatch or spawn a subagent") {
		t.Fatalf("system prompt should mention dispatching/spawning subagents:\n%s", msg.Content)
	}
}

func TestRenderAgentRosterEmpty(t *testing.T) {
	if got := RenderAgentRoster(config.Default()); got != "" {
		t.Fatalf("empty roster = %q, want empty", got)
	}
}

func TestRenderAgentRosterListsModelsAndCustomAgents(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o-mini"
	cfg.CustomAgents = map[string]routing.CustomAgent{
		"reviewer": {Name: "reviewer", Model: "openai/gpt-4o-mini", SystemPrompt: "Read-only reviewer"},
	}
	got := RenderAgentRoster(cfg)
	for _, want := range []string{
		"Custom agents:",
		"reviewer (openai/gpt-4o-mini)",
		"Read-only reviewer",
		"Configured models (valid provider/model pairs):",
		"openai/gpt-4o-mini",
		"model must be a provider/model pair from a configured provider",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("roster missing %q:\n%s", want, got)
		}
	}
}
func TestRenderAgentRosterWithDiscoveredLabelsProbedModels(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o-mini"
	discovered := map[string][]schema.ModelInfo{
		"openai": {{ID: "gpt-5.6-luna"}, {ID: "gpt-4o-mini"}},
	}
	got := RenderAgentRosterWithDiscovered(cfg, discovered)
	for _, want := range []string{
		"Configured models (valid provider/model pairs):",
		"openai/gpt-4o-mini",
		"Also discovered from configured providers",
		"openai/gpt-5.6-luna",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("roster missing %q:\n%s", want, got)
		}
	}
	// The configured model must not be repeated in the discovered section.
	if strings.Count(got, "openai/gpt-4o-mini") != 1 {
		t.Errorf("configured model listed more than once:\n%s", got)
	}
}

// TestRenderAgentRosterWithDiscoveredDeduplicates verifies a discovered
// model that is already a configured preset is not listed twice.
func TestRenderAgentRosterWithDiscoveredDeduplicates(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o-mini"
	discovered := map[string][]schema.ModelInfo{
		"openai": {{ID: "gpt-4o-mini"}, {ID: "gpt-5.6-luna"}},
	}
	got := RenderAgentRosterWithDiscovered(cfg, discovered)
	if n := strings.Count(got, "gpt-4o-mini"); n != 1 {
		t.Errorf("preset model listed %d times, want 1:\n%s", n, got)
	}
}

// TestRenderAgentRosterWithDiscoveredEmpty verifies no discovery section is
// emitted when nothing was probed — output identical to RenderAgentRoster.
func TestRenderAgentRosterWithDiscoveredEmpty(t *testing.T) {
	cfg := config.Default()
	cfg.Models.Default = "openai/gpt-4o-mini"
	if got := RenderAgentRosterWithDiscovered(cfg, nil); got != RenderAgentRoster(cfg) {
		t.Errorf("nil discovered should match plain roster:\n%s", got)
	}
}

func TestRenderAgentRosterFooterIsHonest(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o-mini"
	got := RenderAgentRoster(cfg)
	if strings.Contains(got, "must name one of these") {
		t.Errorf("footer still overstates authority:\n%s", got)
	}
	if want := "model must be a provider/model pair from a configured provider"; !strings.Contains(got, want) {
		t.Errorf("footer missing %q:\n%s", want, got)
	}
}
func TestAgentRosterRendersDeterministicLines(t *testing.T) {
	newCfg := func() config.Config {
		cfg := config.Default()
		cfg.Providers = map[string]config.ProviderConfig{
			"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
			"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
		}
		cfg.Models.Overrides = map[string]routing.ModelOverride{
			"ollama/qwen2.5-coder:14b": {},
			"ollama/qwen2.5-coder:7b":  {},
		}
		cfg.Models.Default = "openai/gpt-4o-mini"
		cfg.CustomAgents = map[string]routing.CustomAgent{
			"reviewer": {Name: "reviewer", Model: "openai/gpt-4o-mini", SystemPrompt: "Read-only reviewer"},
			"scout":    {Name: "scout", Model: "ollama/qwen2.5-coder:7b", SystemPrompt: "Repo scout"},
			"planner":  {Name: "planner", Model: "openai/gpt-4o-mini", SystemPrompt: "Plan only"},
		}
		return cfg
	}
	first := RenderAgentRoster(newCfg())
	for i := 0; i < 50; i++ {
		if got := RenderAgentRoster(newCfg()); got != first {
			t.Fatalf("roster is not deterministic (iteration %d):\n--- first ---\n%s\n--- other ---\n%s", i, first, got)
		}
	}
	// Model lines are annotated, so pin the sorted order by the leading pair.
	ollama14 := strings.Index(first, "- ollama/qwen2.5-coder:14b")
	ollama7 := strings.Index(first, "- ollama/qwen2.5-coder:7b")
	openai := strings.Index(first, "- openai/gpt-4o-mini")
	if !(ollama14 >= 0 && ollama7 > ollama14 && openai > ollama7) {
		t.Errorf("model lines not in sorted order:\n%s", first)
	}
	if !strings.Contains(first, "- planner (openai/gpt-4o-mini)") || !strings.Contains(first, "- reviewer (openai/gpt-4o-mini)") {
		t.Errorf("custom agents missing expected lines:\n%s", first)
	}
	if strings.Count(first, "Custom agents:") != 1 {
		t.Errorf("custom agents header printed more than once:\n%s", first)
	}
}
func TestRenderAgentRosterAnnotatesSlots(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "ollama/qwen2.5-coder:14b"
	cfg.Models.Fast = "ollama/qwen2.5-coder:7b"
	cfg.Models.Reviewer = "ollama/qwen2.5-coder:7b"
	got := RenderAgentRoster(cfg)
	if !strings.Contains(got, "- ollama/qwen2.5-coder:14b — slots: default") {
		t.Errorf("default slot model not annotated:\n%s", got)
	}
	// A model filling both fast and reviewer names them in slot order.
	if !strings.Contains(got, "- ollama/qwen2.5-coder:7b — slots: fast, reviewer") {
		t.Errorf("fast/reviewer slot model not annotated:\n%s", got)
	}
	if strings.Contains(got, "roles:") {
		t.Errorf("the roster still claims role bindings:\n%s", got)
	}
}
func TestRenderAgentRosterOverrideOnlyModelHasNoSlotNote(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"paid": {Type: "openai_compatible", BaseURL: "https://api.paid.example/v1"},
	}
	// Two models, neither in a slot: both are override-only, so neither
	// claims a slot note. One is pricing-tabled and cheap.
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"paid/gpt-4o-mini": {ContextWindow: 4096},
		"paid/local-only":  {ContextWindow: 4096, Pricing: &pricing.ModelPricing{}},
	}
	got := RenderAgentRoster(cfg)
	if strings.Contains(got, "slots:") {
		t.Errorf("no slot holds these models, so none may claim slots:\n%s", got)
	}
	if !strings.Contains(got, "- paid/gpt-4o-mini — 4k ctx · cheap\n") || !strings.Contains(got, "- paid/local-only — 4k ctx\n") {
		t.Errorf("override-only model lines changed shape:\n%s", got)
	}
}
func TestRenderAgentRosterObjectiveFactAnnotations(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"anthropic": {Type: "openai_compatible", BaseURL: "https://localhost/anthropic"},
	}
	// The sparse override carries the facts: context window, thinking effort,
	// and an explicit expensive Pricing that must suppress any "cheap" note.
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"anthropic/claude-sonnet-4": {ContextWindow: 200000, Thinking: "high", Pricing: &pricing.ModelPricing{InputPerMTokCents: 300, OutputPerMTokCents: 1500}},
		"anthropic/claude-haiku-x":  {ContextWindow: 200000},
	}
	got := RenderAgentRoster(cfg)
	// The provider is localhost, so both models also carry the "local" fact.
	if !strings.Contains(got, "- anthropic/claude-sonnet-4 — 200k ctx · local · thinking: high") {
		t.Errorf("sonnet model missing facts or priced as cheap:\n%s", got)
	}
	if !strings.Contains(got, "- anthropic/claude-haiku-x — 200k ctx · local") {
		t.Errorf("unpriced model missing its ctx fact, or gained a guessed price:\n%s", got)
	}
	if strings.Contains(got, "no cost data") {
		t.Errorf("unpriced model still carries the dropped no-cost-data label:\n%s", got)
	}
}
func TestRenderAgentRosterUnknownPricingRendersNothing(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai":    {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
		"anthropic": {Type: "openai_compatible", BaseURL: "https://api.anthropic.com/v1"},
	}
	// Neither model has an override: no ctx fact exists, and both are
	// pricing-tabled but expensive, so no "cheap" fact may appear either.
	cfg.Models.Default = "openai/gpt-4o"
	cfg.Models.Fast = "anthropic/claude-sonnet-4"
	got := RenderAgentRoster(cfg)
	if strings.Contains(got, "cheap") || strings.Contains(got, "ctx") {
		t.Errorf("expensive model priced as cheap, or context window guessed:\n%s", got)
	}
	if !strings.Contains(got, "- anthropic/claude-sonnet-4 — slots: fast\n") {
		t.Errorf("unannotated model line changed shape:\n%s", got)
	}
	if !strings.Contains(got, "- openai/gpt-4o — slots: default\n") {
		t.Errorf("unannotated model line changed shape:\n%s", got)
	}
}
func TestRenderAgentRosterDiscoveredAnnotations(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}
	yes := true
	discovered := map[string][]schema.ModelInfo{
		"openai": {
			{ID: "gpt-5.6-luna", ContextWindow: 1000000, ToolCalling: &yes},
			{ID: "bare-model"},
		},
	}
	got := RenderAgentRosterWithDiscovered(cfg, discovered)
	if !strings.Contains(got, "- openai/gpt-5.6-luna (discovered) · 1M ctx · tools: yes") {
		t.Errorf("discovered annotation missing:\n%s", got)
	}
	if strings.Contains(got, "bare-model ·") {
		t.Errorf("unprobed discovered model must carry no guessed facts:\n%s", got)
	}
	if !strings.Contains(got, "- openai/bare-model (discovered)\n") {
		t.Errorf("bare discovered line changed shape:\n%s", got)
	}
	if strings.Contains(got, "gpt-5.6-luna (discovered) — roles:") {
		t.Errorf("discovered models must never claim role bindings:\n%s", got)
	}
}

func TestRenderAgentRosterGuidanceFollowsTheSlotNote(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"ollama": {Type: "openai_compatible", BaseURL: "http://localhost:11434/v1"},
	}
	cfg.Models.Default = "ollama/qwen2.5-coder:14b"
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"ollama/qwen2.5-coder:14b": {ContextWindow: 131072},
	}
	got := RenderAgentRoster(cfg)
	for _, want := range []string{
		"Pick a subagent model by the slots above",
		"marked local",
		"model must be a provider/model pair from a configured provider.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("guidance/footer missing %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(got), "model must be a provider/model pair from a configured provider.") {
		t.Errorf("guidance must precede, not replace, the footer contract:\n%s", got)
	}
	if !strings.Contains(got, "slots: default") {
		t.Errorf("the default slot model is not annotated:\n%s", got)
	}
}
func TestRenderAgentRosterNoGuidanceWhenNothingAnnotated(t *testing.T) {
	cfg := config.Default()
	// Two slot models with no overrides: both are pricing-tabled but
	// expensive (no "cheap" fact) and remote (no "local" fact), and neither
	// has a configured window (no "ctx" fact). The slot note is still an
	// annotation, so the guidance appears — but only with facts that exist.
	cfg.Providers = map[string]config.ProviderConfig{
		"openai":    {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
		"anthropic": {Type: "openai_compatible", BaseURL: "https://api.anthropic.com/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o"
	cfg.Models.Fast = "anthropic/claude-sonnet-4"
	got := RenderAgentRoster(cfg)
	if strings.Contains(got, "cheap") || strings.Contains(got, "ctx") {
		t.Errorf("an unconfigured model gained a guessed fact:\n%s", got)
	}
	if want := "model must be a provider/model pair from a configured provider"; !strings.Contains(got, want) {
		t.Errorf("footer missing %q:\n%s", want, got)
	}
}

// TestDiscoveredModelsFromCache verifies the bridge from the on-disk
// modelcache to the roster's discovered map: only fresh, config-matching
// entries are included, keyed per provider.
func TestDiscoveredModelsFromCache(t *testing.T) {
	dir := t.TempDir()
	pc := config.ProviderConfig{Type: "openai_compatible", BaseURL: "https://a/v1"}
	fresh := time.Now().Add(-time.Hour)
	stale := time.Now().Add(-72 * time.Hour) // beyond DefaultTTL of 24h
	if err := modelcache.Save(dir, modelcache.Cache{Providers: map[string]modelcache.Entry{
		"openai": {ConfigHash: modelcache.HashProvider(pc), Models: []schema.ModelInfo{{ID: "gpt-5.6-luna"}}, FetchedAt: fresh},
		"ollama": {ConfigHash: modelcache.HashProvider(config.ProviderConfig{Type: "ollama"}), Models: []schema.ModelInfo{{ID: "qwen3:8b"}}, FetchedAt: stale},
	}}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": pc,
		// ollama is not in cfg.Providers at all — its entry must be ignored.
	}
	got := DiscoveredModelsFromCache(cfg, dir, time.Now())
	if len(got["openai"]) != 1 || got["openai"][0].ID != "gpt-5.6-luna" {
		t.Errorf("openai discovery = %+v, want [gpt-5.6-luna]", got["openai"])
	}
	if _, ok := got["ollama"]; ok {
		t.Error("unconfigured provider must not be reported as discovered")
	}
}

// TestDiscoveredModelsFromCacheMissingDir verifies a missing/empty cache
// yields an empty map, never an error or nil-map panic.
func TestDiscoveredModelsFromCacheMissingDir(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://a/v1"},
	}
	got := DiscoveredModelsFromCache(cfg, filepath.Join(t.TempDir(), "nope"), time.Now())
	if len(got) != 0 {
		t.Errorf("missing cache should yield empty map, got %+v", got)
	}
}

func TestBuildSystemPromptIncludesRosterWhenAgentRunAvailable(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"openai": {Type: "openai_compatible", BaseURL: "https://api.openai.com/v1"},
	}
	cfg.Models.Default = "openai/gpt-4o-mini"
	tools := []registry.Tool{{Name: "agent.run", Risk: registry.RiskWorkspaceWrite, Description: "Dispatch a subagent."}}
	msg := BuildSystemPromptWithAddendum(RoleGeneral, tools, nil, nil, nil, false, promptAccessAct, "", "", RenderAgentRoster(cfg))
	if !strings.Contains(msg.Content, "## Agents and models") {
		t.Fatalf("system prompt missing roster section:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "openai/gpt-4o-mini") {
		t.Fatalf("roster missing the configured model:\n%s", msg.Content)
	}
}
func TestBuildSystemPromptOmitsRosterWithoutAgentRun(t *testing.T) {
	cfg := config.Default()
	cfg.Models.Default = "openai/gpt-4o-mini"
	msg := BuildSystemPromptWithAddendum(RoleGeneral, dummyTools(), nil, nil, nil, false, promptAccessAct, "", "", RenderAgentRoster(cfg))
	if strings.Contains(msg.Content, "## Agents and models") {
		t.Fatalf("roster should not appear without agent.run:\n%s", msg.Content)
	}
}

func TestPromptsNoLongerForbidUnifiedDiff(t *testing.T) {
	if strings.Contains(baseOutputFormat, "Do not use unified diff") {
		t.Error("prompt still forbids unified diffs")
	}
}

func TestBuildSystemPromptSkipsDeferredToolsInList(t *testing.T) {
	deferredTool := registry.Tool{
		Name:        "config.read",
		Risk:        registry.RiskReadOnly,
		Description: "Read the current Marshal configuration.",
		Deferred:    true,
	}
	msg := BuildSystemPromptWithDeferred(RoleGeneral, []registry.Tool{deferredTool}, []registry.Tool{deferredTool}, nil, nil, false)
	content := msg.Content

	availableIdx := strings.Index(content, "Available tools:\n")
	announceIdx := strings.Index(content, "Additional tools are available")
	if availableIdx < 0 || announceIdx < 0 {
		t.Fatalf("prompt missing expected sections:\n%s", content)
	}
	listSection := content[availableIdx:announceIdx]
	if strings.Contains(listSection, "config.read") {
		t.Fatalf("deferred tool should not appear in the Available tools list:\n%s", listSection)
	}
	if !strings.Contains(content[announceIdx:], "config.read") {
		t.Fatalf("deferred tool missing from the deferred announcement:\n%s", content[announceIdx:])
	}
}

func TestBuildSystemPromptLoadedDeferredToolMovesToAvailableList(t *testing.T) {
	loadedTool := registry.Tool{
		Name:        "config.read",
		Risk:        registry.RiskReadOnly,
		Description: "Read the current Marshal configuration.",
		Deferred:    true,
	}
	unloadedTool := registry.Tool{
		Name:        "config.providers.set",
		Risk:        registry.RiskWorkspaceWrite,
		Description: "Set a provider.",
		Deferred:    true,
	}
	// config.read is opted into via tools.select; config.providers.set is not.
	msg := BuildSystemPromptWithAddendum(RoleGeneral, []registry.Tool{loadedTool, unloadedTool}, []registry.Tool{loadedTool, unloadedTool}, nil, nil, false, promptAccessAct, "", "", "", "config.read")
	content := msg.Content

	availableIdx := strings.Index(content, "Available tools:\n")
	announceIdx := strings.Index(content, "Additional tools are available")
	if availableIdx < 0 || announceIdx < 0 {
		t.Fatalf("prompt missing expected sections:\n%s", content)
	}
	listSection := content[availableIdx:announceIdx]
	announceSection := content[announceIdx:]
	// Scope the announcement to its own section so the read-only actions[]
	// list injected at the end of the prompt (which legitimately repeats the
	// read-only tool names) is not mistaken for an announcement entry.
	if sec := strings.Index(announceSection, "\n\n## "); sec >= 0 {
		announceSection = announceSection[:sec]
	}
	if !strings.Contains(listSection, "config.read") {
		t.Fatalf("loaded deferred tool should appear in the Available tools list:\n%s", listSection)
	}
	if strings.Contains(announceSection, "config.read") {
		t.Fatalf("loaded deferred tool should be excluded from the not-loaded announcement:\n%s", announceSection)
	}
	if !strings.Contains(announceSection, "config.providers.set") {
		t.Fatalf("unloaded deferred tool missing from the announcement:\n%s", announceSection)
	}
}

func TestSystemPromptOptionsMatchesWrappers(t *testing.T) {
	tools := []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly, Description: "Read a file."},
		{Name: "file.write_patch", Risk: registry.RiskWorkspaceWrite, Description: "Patch files."},
	}
	idx := skills.NewIndex()
	idx.Set("debug", skills.Skill{Name: "debug", Description: "Debugging"})

	// BuildSystemPromptWithAddendum is the superset wrapper — it exercises
	// every parameter. Compare it against a direct buildSystemPrompt call
	// with the equivalent SystemPromptOptions.
	want := BuildSystemPromptWithAddendum(
		RoleGeneral, tools, nil, idx, []string{"debug"},
		true, promptAccessAuto, "extra addendum", "/tmp", "roster text", "config.read",
	)
	got := buildSystemPrompt(SystemPromptOptions{
		Role:         RoleGeneral,
		Tools:        tools,
		Deferred:     nil,
		SkillIndex:   idx,
		ActiveSkills: []string{"debug"},
		NativeTools:  true,
		Access:       promptAccessAuto,
		Addendum:     "extra addendum",
		WorkingDir:   "/tmp",
		Roster:       "roster text",
		LoadedNames:  []string{"config.read"},
	})
	if want.Content != got.Content {
		t.Fatalf("struct-based prompt differs from wrapper:\n--- want ---\n%s\n--- got ---\n%s", want.Content, got.Content)
	}
}

// The roster heads the system prompt, which heads every provider's prompt
// cache. Its discovered-models part comes from an on-disk cache that a
// background refresh rewrites and a 24h TTL expires, so it must be read
// once per runner. Otherwise the system prompt changes between turns with
// no user action.
func TestAgentRosterSnapshotsDiscoveredModels(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"local": {Type: "openai_compatible", BaseURL: "http://localhost:1234/v1"},
	}
	save := func(id string) {
		t.Helper()
		err := modelcache.Save(dir, modelcache.Cache{Providers: map[string]modelcache.Entry{
			"local": {
				ConfigHash: modelcache.HashProvider(cfg.Providers["local"]),
				Models:     []schema.ModelInfo{{ID: id}},
				FetchedAt:  time.Now(),
			},
		}})
		if err != nil {
			t.Fatalf("modelcache.Save: %v", err)
		}
	}
	save("alpha-model")
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
	state.SetModelCacheDir(dir)
	r := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&cfg, nil), state, "test-model")

	first := r.agentRoster()
	if !strings.Contains(first, "alpha-model") {
		t.Fatalf("fixture: roster should list the discovered model, got %q", first)
	}
	save("beta-model") // a background refresh between turns
	if got := r.agentRoster(); got != first {
		t.Fatalf("roster changed mid-session:\nwas: %q\nnow: %q", first, got)
	}
}

// Review focus 3: a loaded name that is no longer registered must neither
// appear as an available tool nor break the build of the prompt.
func TestStaleLoadedConfigSetterIsIgnoredInPrompt(t *testing.T) {
	read := registry.Tool{Name: "config.read", Description: "Read config.", Risk: registry.RiskReadOnly, Deferred: true}
	msg := BuildSystemPromptWithSystem(SystemPromptOptions{
		Role: RoleGeneral, Tools: []registry.Tool{read}, Deferred: []registry.Tool{read},
		Access: promptAccessAct, LoadedNames: []string{"config.agent.set"},
	})
	if strings.Contains(msg.Content, "config.agent.set") {
		t.Fatalf("stale loaded name leaked into the prompt:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "config.read") {
		t.Fatalf("config.read must still be announced:\n%s", msg.Content)
	}
}

// The scratchpad was removed from the model's view in the context-diet
// Tier 2a cut, so no shipped prompt text may teach it.
func TestNativePromptHasNoScratchpadAddendum(t *testing.T) {
	msg := BuildSystemPromptWithSystem(SystemPromptOptions{Role: RoleGeneral, NativeTools: true, Access: promptAccessAct})
	if strings.Contains(msg.Content, "scratchpad") {
		t.Fatalf("native prompt still mentions the scratchpad:\n%s", msg.Content)
	}
}

func TestRosterDropsNoiseAndEmbeddingModel(t *testing.T) {
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{"p": {Type: "openai_compatible", BaseURL: "http://x"}}
	cfg.Models.Overrides = map[string]routing.ModelOverride{
		"p/chat":  {},
		"p/embed": {},
	}
	cfg.Models.Default = "p/chat"
	cfg.Indexing.EmbeddingModel = "p/embed"
	got := RenderAgentRoster(cfg)
	if strings.Contains(got, "no cost data") {
		t.Errorf("roster still carries the unpriced label:\n%s", got)
	}
	if strings.Contains(got, "p/embed") {
		t.Errorf("roster offers the embedding model as a subagent model:\n%s", got)
	}
	if !strings.Contains(got, "p/chat") {
		t.Errorf("roster lost the chat model:\n%s", got)
	}
}

// The decisiveness rules: a scoped file-write rule that does not cover
// commands whose job is writing files, a commit-to-approach rule, a git exit
// when no tool covers an operation, and an ask criterion in copilot mode.
func TestBaseRulesFavourDecisiveAction(t *testing.T) {
	for _, want := range []string{
		"Commands whose job is writing files",
		"Once you choose an approach, carry it out",
		"Do not re-derive facts already established",
		"When no tool covers a git operation you need, run git with shell.run",
	} {
		if !strings.Contains(baseRules, want) {
			t.Errorf("baseRules missing %q:\n%s", want, baseRules)
		}
	}
	if !strings.Contains(baseRulesSystem, "Once you choose an approach, carry it out") {
		t.Errorf("system-access rules must carry the same commit-to-approach rule:\n%s", baseRulesSystem)
	}
	if d := interactionDirective(promptAccessAct); !strings.Contains(d, "only material clarification questions") {
		t.Errorf("Act directive lacks the ask criterion: %q", d)
	}
}

func TestAskDirectiveMatchesAdmittedCapabilities(t *testing.T) {
	d := interactionDirective(promptAccessAsk)
	if strings.Contains(d, "read-only network access") {
		t.Fatalf("Ask directive falsely advertises read-only network access:\n%s", d)
	}
	for _, want := range []string{
		"Network requests",
		`agent.run with "workspace": "shared"`,
	} {
		if !strings.Contains(d, want) {
			t.Fatalf("Ask directive missing %q:\n%s", want, d)
		}
	}
}

func TestAskDirectiveWithVerify(t *testing.T) {
	d := interactionDirective(promptAccessVerifyAsk)
	for _, want := range []string{"tests", "builds", "scripts", "verify grant", "shell.run"} {
		if !strings.Contains(d, want) {
			t.Errorf("verify Ask directive missing %q:\n%s", want, d)
		}
	}
	for _, notWant := range []string{"require Act", "mode.request"} {
		if strings.Contains(d, notWant) {
			t.Errorf("verify Ask directive should not contain %q:\n%s", notWant, d)
		}
	}
}

func TestAskDirectiveWithoutVerifyUnchanged(t *testing.T) {
	want := `You are in Ask mode. You can investigate, explain, compare approaches, and discuss or outline designs and plans, but you cannot save those documents or implement them. New actions are limited to read-only tools, read-only shell operations, explicitly read-only MCP tools, read-only delegation (agent.run with "workspace": "shared"), and session bookkeeping or instruction loading. Network requests, tests, builds, dependency installs, scripts, interpreter runs, unknown shell effects, file writes, config writes, and other mutations require Act. Use mode.request to ask the user to grant Act. An allow rule or an ordinary approval cannot widen Ask. Ask does not force a numbered plan, a short Q&A response, or a special role.`
	if got := interactionDirective(promptAccessAsk); got != want {
		t.Fatalf("plain Ask directive changed:\n got: %s\nwant: %s", got, want)
	}
}

func TestInteractionStateSaysVerify(t *testing.T) {
	msg := BuildInteractionStateMessage(promptAccessVerifyAsk)
	if !strings.Contains(msg.Content, "verify=on") {
		t.Fatalf("interaction state missing verify=on:\n%s", msg.Content)
	}
	if !strings.Contains(msg.Content, "mode=Ask") {
		t.Fatalf("interaction state missing mode=Ask:\n%s", msg.Content)
	}
}

func TestInteractionStateWithoutVerifyUnchanged(t *testing.T) {
	want := "Current interaction state: mode=Ask, Auto=off, System=off, revision=1. This is the authoritative state for this request; it supersedes the turn-start description above."
	if got := BuildInteractionStateMessage(promptAccessAsk).Content; got != want {
		t.Fatalf("plain interaction state changed:\n got: %s\nwant: %s", got, want)
	}
}

func TestBuildSystemPromptAskModeFiltersActOnlyTools(t *testing.T) {
	tools := []registry.Tool{
		{Name: "file.read", Risk: registry.RiskReadOnly, Description: "Read a file."},
		{Name: "mode.request", Risk: registry.RiskReadOnly, Description: "Request Act."},
		{Name: "question.ask", Risk: registry.RiskReadOnly, Description: "Ask user."},
		{Name: "skill.load", Risk: registry.RiskReadOnly, Description: "Load skill."},
		{Name: "todo.write", Risk: registry.RiskWorkspaceWrite, Description: "Update todos."},
		{Name: "shell.run", Risk: registry.RiskCommand, Description: "Run shell."},
		{Name: "agent.run", Risk: registry.RiskWorkspaceWrite, Description: "Delegate."},
		{Name: "file.write", Risk: registry.RiskWorkspaceWrite, Description: "Write a file."},
		{Name: "file.edit", Risk: registry.RiskWorkspaceWrite, Description: "Edit a file."},
		{Name: "web.fetch", Risk: registry.RiskNetwork, Description: "Fetch URL."},
		{Name: "agent.integrate", Risk: registry.RiskWorkspaceWrite, Description: "Integrate."},
		{Name: "agent.discard", Risk: registry.RiskDestructive, Description: "Discard."},
	}
	deferred := []registry.Tool{
		{Name: "config.read", Risk: registry.RiskReadOnly, Description: "Read config.", Deferred: true},
		{Name: "shell.sudo", Risk: registry.RiskDestructive, Description: "Sudo.", Deferred: true},
		{Name: "mcp.github.create_issue", Risk: registry.RiskWorkspaceWrite, Description: "Create issue.", Deferred: true},
	}

	jsonMsg := BuildSystemPromptWithAddendum(RoleGeneral, tools, deferred, nil, nil, false, promptAccessAsk, "", "", "")
	for _, want := range []string{"file.read", "mode.request", "question.ask", "skill.load", "todo.write", "shell.run", "agent.run", "config.read"} {
		if !strings.Contains(jsonMsg.Content, want) {
			t.Errorf("JSON Ask prompt missing %q:\n%s", want, jsonMsg.Content)
		}
	}
	for _, notWant := range []string{"- file.write ", "- file.edit ", "- web.fetch ", "- agent.integrate ", "- agent.discard ", "- shell.sudo:", "- mcp.github.create_issue:"} {
		if strings.Contains(jsonMsg.Content, notWant) {
			t.Errorf("JSON Ask prompt exposed Act-only tool %q:\n%s", notWant, jsonMsg.Content)
		}
	}

	nativeMsg := BuildSystemPromptWithAddendum(RoleGeneral, tools, deferred, nil, nil, true, promptAccessAsk, "", "", "")
	if !strings.Contains(nativeMsg.Content, "config.read") {
		t.Errorf("native Ask prompt omitted read-only deferred tool config.read:\n%s", nativeMsg.Content)
	}
	for _, notWant := range []string{"shell.sudo", "mcp.github.create_issue"} {
		if strings.Contains(nativeMsg.Content, notWant) {
			t.Errorf("native Ask prompt announced Act-only deferred tool %q:\n%s", notWant, nativeMsg.Content)
		}
	}
}
