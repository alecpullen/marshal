package skills

import (
	"strings"
	"testing"
)

func TestLoadSkillsIncludesBuiltInSDDAuthoringSkill(t *testing.T) {
	idx, err := LoadSkills(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("marshal-sdd-plan-authoring")
	if !ok {
		t.Fatal("built-in SDD authoring skill is missing")
	}
	if skill.Description == "" || !strings.Contains(skill.Body, "marshal.patch") {
		t.Fatalf("built-in skill is incomplete: %+v", skill)
	}
}

func TestProjectSkillOverridesBuiltInSDDAuthoringSkill(t *testing.T) {
	project := t.TempDir()
	writeSkillFile(t, project, "marshal-sdd-plan-authoring.md", skillContent(
		"marshal-sdd-plan-authoring", "project override"))

	idx, err := LoadSkills(t.TempDir(), project)
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("marshal-sdd-plan-authoring")
	if !ok || skill.Description != "project override" {
		t.Fatalf("skill = %+v, want project override", skill)
	}
}

func TestLoadSkillsIncludesBuiltInExecutingPlansSkill(t *testing.T) {
	idx, err := LoadSkills(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("marshal-executing-plans")
	if !ok {
		t.Fatal("built-in executing-plans skill is missing")
	}
	if skill.Description == "" || !strings.Contains(skill.Body, "Commit after each verified task") {
		t.Fatalf("built-in skill is incomplete: %+v", skill)
	}
}

func TestLoadSkillsIncludesBuiltInPostmortemSkill(t *testing.T) {
	idx, err := LoadSkills(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("postmortem")
	if !ok {
		t.Fatal("built-in postmortem skill is missing")
	}
	if skill.Description == "" {
		t.Fatalf("built-in postmortem skill has no description: %+v", skill)
	}
	for _, want := range []string{"agent_observations", "do not summarize", "agent_pass"} {
		if !strings.Contains(skill.Body, want) {
			t.Errorf("postmortem body missing %q", want)
		}
	}
}

func TestLoadSkillsIncludesBuiltInProgressReportingSkill(t *testing.T) {
	idx, err := LoadSkills(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("progress-reporting")
	if !ok {
		t.Fatal("built-in progress-reporting skill is missing")
	}
	const wantDescription = "Show a live progress bar for a long download, transfer, test run or phased job, using shell.run's progress option."
	if skill.Description != wantDescription {
		t.Errorf("description = %q, want %q", skill.Description, wantDescription)
	}
	if skill.Risk != "workspace_write" {
		t.Errorf("risk = %q, want workspace_write", skill.Risk)
	}
	if len(skill.Body) > 12288 {
		t.Errorf("body is %d bytes, over the 12288 ceiling", len(skill.Body))
	}
	lower := strings.ToLower(skill.Body)
	for _, want := range []string{
		"@@marshal-progress/v1 ",
		"events-v1",
		"go-test-json",
		"go test -json",
		".marshal/progress/",
		"file.write",
		"marshal_progress",
		"agent.await",
		"never invent a total",
		"30 seconds",
	} {
		if !strings.Contains(lower, want) {
			t.Errorf("progress-reporting body missing %q", want)
		}
	}
}

func TestLoadSkillsIncludesBuiltInWritingPlansSkill(t *testing.T) {
	idx, err := LoadSkills(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("marshal-writing-plans")
	if !ok {
		t.Fatal("built-in writing-plans skill is missing")
	}
	if skill.Description == "" || !strings.Contains(skill.Body, "marshal-executing-plans") {
		t.Fatalf("built-in skill is incomplete: %+v", skill)
	}
}

func TestProjectSkillOverridesBuiltInWritingPlansSkill(t *testing.T) {
	project := t.TempDir()
	writeSkillFile(t, project, "marshal-writing-plans.md", skillContent(
		"marshal-writing-plans", "project override"))

	idx, err := LoadSkills(t.TempDir(), project)
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("marshal-writing-plans")
	if !ok || skill.Description != "project override" {
		t.Fatalf("skill = %+v, want project override", skill)
	}
}

func TestProjectSkillOverridesBuiltInExecutingPlansSkill(t *testing.T) {
	project := t.TempDir()
	writeSkillFile(t, project, "marshal-executing-plans.md", skillContent(
		"marshal-executing-plans", "project override"))

	idx, err := LoadSkills(t.TempDir(), project)
	if err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	skill, ok := idx.Load("marshal-executing-plans")
	if !ok || skill.Description != "project override" {
		t.Fatalf("skill = %+v, want project override", skill)
	}
}

func TestBuiltInSkillsAllLoad(t *testing.T) {
	idx := NewIndex()
	if err := loadBuiltIns(idx); err != nil {
		t.Fatalf("loadBuiltIns: %v", err)
	}
	want := []string{
		"brainstorming",
		"dispatching-parallel-agents",
		"factory-authoring",
		"marshal-executing-plans",
		"marshal-sdd-plan-authoring",
		"marshal-writing-plans",
		"postmortem",
		"progress-reporting",
		"systematic-debugging",
		"test-driven-development",
		"using-skills",
		"using-worktrees",
		"verification-before-completion",
		"work-decomposition",
	}
	for _, name := range want {
		sk, ok := idx.Load(name)
		if !ok {
			t.Errorf("built-in %q not registered", name)
			continue
		}
		if sk.Description == "" {
			t.Errorf("built-in %q has no description", name)
		}
		if strings.TrimSpace(sk.Body) == "" {
			t.Errorf("built-in %q has an empty body", name)
		}
	}
	if got := len(idx.List()); got != len(want) {
		t.Errorf("built-in count = %d, want %d", got, len(want))
	}
}

// A user-installed skill of the same name must win: built-ins load first and
// the index is keyed by name, so a later Set overwrites.
func TestUserSkillOverridesBuiltIn(t *testing.T) {
	idx := NewIndex()
	if err := loadBuiltIns(idx); err != nil {
		t.Fatalf("loadBuiltIns: %v", err)
	}
	idx.Set("brainstorming", Skill{Name: "brainstorming", Description: "mine", Body: "custom"})
	sk, _ := idx.Load("brainstorming")
	if sk.Body != "custom" {
		t.Error("user-installed skill must override the built-in")
	}
}

// TestBuiltInSkillsAreRepoNeutral guards against builtin skills hard-coding
// this repository's own commands. Builtins ship in the binary to every
// project, so "go build ./cmd/marshal" in verification-before-completion
// told Python users to build Marshal.
func TestBuiltInSkillsAreRepoNeutral(t *testing.T) {
	idx := NewIndex()
	if err := loadBuiltIns(idx); err != nil {
		t.Fatalf("loadBuiltIns: %v", err)
	}
	for _, sk := range idx.List() {
		lower := strings.ToLower(sk.Body)
		for _, banned := range []string{"cmd/marshal", "cgo_enabled=1 go", "this codebase uses", "internal/app", "internal/agent", "web/bridge", "docs/live-work"} {
			if strings.Contains(lower, banned) {
				t.Errorf("built-in %q hard-codes repo-specific text %q", sk.Name, banned)
			}
		}
	}
}

// TestBuiltInSkillWorkflowContracts pins the workflow contracts of the
// rewritten builtin skills so future edits can't silently drop the artifact
// paths, the interrogation/approval gates, or the verbatim-encoding rule.
// Substrings are matched case-insensitively against the embedded skill bodies.
func TestBuiltInSkillWorkflowContracts(t *testing.T) {
	idx := NewIndex()
	if err := loadBuiltIns(idx); err != nil {
		t.Fatalf("loadBuiltIns: %v", err)
	}

	body := func(name string) string {
		sk, ok := idx.Load(name)
		if !ok {
			t.Fatalf("built-in %q not registered", name)
		}
		return strings.ToLower(sk.Body)
	}

	// brainstorming: interrogation, spec artifact, review gates.
	brainstorming := body("brainstorming")
	for _, want := range []string{
		"docs/specs/",
		"question.ask",
		"one question per call",
		"user review",
		"self-review",
	} {
		if !strings.Contains(brainstorming, want) {
			t.Errorf("brainstorming body missing %q", want)
		}
	}

	// marshal-writing-plans: plan artifact, hybrid encoding, approval gate.
	writingPlans := body("marshal-writing-plans")
	for _, want := range []string{
		"docs/plans/",
		"verbatim",
		"anchor",
		"approval",
		"contracts section",
		"cold-executor test",
	} {
		if !strings.Contains(writingPlans, want) {
			t.Errorf("marshal-writing-plans body missing %q", want)
		}
	}

	// marshal-executing-plans: verbatim application, one up-front question
	// round, a single baseline, and subagents that stop rather than decide.
	executingPlans := body("marshal-executing-plans")
	for _, want := range []string{
		"verbatim",
		"question.ask",
		"baseline",
		"inline",
		"delegate",
		"blocked",
		"do not tell the subagent to read the plan",
	} {
		if !strings.Contains(executingPlans, want) {
			t.Errorf("marshal-executing-plans body missing %q", want)
		}
	}

	// using-skills: chain description references the artifacts and encoding.
	usingSkills := body("using-skills")
	for _, want := range []string{
		"docs/specs/",
		"docs/plans/",
		"verbatim",
	} {
		if !strings.Contains(usingSkills, want) {
			t.Errorf("using-skills body missing %q", want)
		}
	}
}

// TestFactoryAuthoringSkillNamesTheFlow pins the authoring flow's load-bearing
// parts: the submission is dry-run first, plans and the spec travel as sources,
// the count is stated, a missed plan joins its submission, and nothing is
// approved as part of the authoring (factory-manager design D7).
func TestFactoryAuthoringSkillNamesTheFlow(t *testing.T) {
	idx := NewIndex()
	if err := loadBuiltIns(idx); err != nil {
		t.Fatalf("loadBuiltIns: %v", err)
	}
	skill, ok := idx.Load("factory-authoring")
	if !ok {
		t.Fatal("built-in factory-authoring skill is missing")
	}
	if !strings.Contains(skill.Description, "submitting plans to the factory") {
		t.Errorf("description does not say when to load it: %q", skill.Description)
	}
	body := strings.ToLower(skill.Body)
	for _, want := range []string{
		"factory_submit_plans",
		"dryrun",
		"expectedplans",
		"plansource",
		"specsource",
		"submissionid",
		"factory_defaults",
		"factory_approve_and_queue",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("factory-authoring body missing %q", want)
		}
	}
	// The dry run comes before the submission, and the person's yes sits
	// between them: a skill that names both in the wrong order teaches the
	// failure the flow exists to prevent.
	dry := strings.Index(body, "dryrun")
	wait := strings.Index(body, "wait for the person")
	submit := strings.Index(body, "submit the same call")
	if !(dry < wait && wait < submit) {
		t.Errorf("the flow is out of order: dry run at %d, waiting at %d, submitting at %d", dry, wait, submit)
	}
}
