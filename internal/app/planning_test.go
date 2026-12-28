package app

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/tools/native"
	"marshal/internal/tools/registry"
)

func dispatchPlanning(t *testing.T, reg *registry.Registry, name string, args any) (registry.ToolResult, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal %s args: %v", name, err)
	}
	return reg.Dispatch(context.Background(), registry.ToolCall{Name: name, Args: raw})
}

func planningNames(reg *registry.Registry) []string {
	names := make([]string, 0)
	for _, tool := range reg.List() {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func TestPlanningRegistryIsExact(t *testing.T) {
	cfg := config.Default()
	dir := t.TempDir()
	state := session.New(cfg, dir, time.Unix(100, 0), session.Persistence{})
	src := registry.New()
	if err := native.RegisterAll(src, native.Options{
		WorkspaceRoot: dir,
		Config:        cfg,
		SessionState:  state,
		ScratchRoots:  []string{},
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	if err := src.Register(nopRegistryTool("mcp.marshal-studio.factory_list", registry.ToolSourceMarshalStudio)); err != nil {
		t.Fatalf("register studio tool: %v", err)
	}
	if err := src.Register(nopRegistryTool("mcp.other.tool", "")); err != nil {
		t.Fatalf("register other server tool: %v", err)
	}
	view, err := PlanningRegistry(src, []PlanningProject{{Name: "p", Root: dir}}, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	want := []string{
		"file.read",
		"git.blame",
		"git.branches",
		"git.diff",
		"git.log",
		"git.search",
		"git.show",
		"git.status",
		"mcp.marshal-studio.factory_list",
		"question.ask",
		"repo.search",
		"todo.write",
		"tools.select",
		"transcript_read",
	}
	got := planningNames(view)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("planning registry names = %v, want %v", got, want)
	}
}

func initGitRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(root, "hello.txt"), []byte("line one\nline two\n"), 0644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "first commit")
	return root
}

func TestPlanningToolsReadTheProject(t *testing.T) {
	root := initGitRepo(t)
	cfg := config.Default()
	reg, err := PlanningRegistry(nil, []PlanningProject{{Name: "repo", Root: root}}, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	res, err := dispatchPlanning(t, reg, "file.read", map[string]any{"path": "hello.txt"})
	if err != nil {
		t.Fatalf("file.read: %v", err)
	}
	if !strings.Contains(res.Content, "line one") {
		t.Fatalf("file.read content = %q, want the project file", res.Content)
	}
	res, err = dispatchPlanning(t, reg, "repo.search", map[string]any{"query": "line two"})
	if err != nil {
		t.Fatalf("repo.search: %v", err)
	}
	if !strings.Contains(res.Content, "hello.txt") {
		t.Fatalf("repo.search content = %q, want hello.txt", res.Content)
	}
	res, err = dispatchPlanning(t, reg, "git.log", map[string]any{})
	if err != nil {
		t.Fatalf("git.log: %v", err)
	}
	if !strings.Contains(res.Content, "first commit") {
		t.Fatalf("git.log content = %q, want first commit", res.Content)
	}
	res, err = dispatchPlanning(t, reg, "git.blame", map[string]any{"path": "hello.txt"})
	if err != nil {
		t.Fatalf("git.blame: %v", err)
	}
	if !strings.Contains(res.Content, "line one") {
		t.Fatalf("git.blame content = %q, want the project file's blame", res.Content)
	}
}

func TestPlanningToolsStayInTheProject(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "inside.txt"), []byte("inside"), 0644); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	skill := filepath.Join(home, ".config", "marshal", "skills", "skill.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skill, []byte("secret skill"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	reg, err := PlanningRegistry(nil, []PlanningProject{{Name: "repo", Root: root}}, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	paths := map[string]string{
		"absolute":   outside,
		"upward":     "../x",
		"link":       "link.txt",
		"home skill": filepath.Join(home, ".config", "marshal", "skills", "skill.md"),
		"tilde":      "~/.config/marshal/skills/skill.md",
	}
	for _, toolName := range []string{"file.read", "repo.search"} {
		for label, path := range paths {
			args := map[string]any{"path": path}
			if toolName == "repo.search" {
				args["query"] = "x"
			}
			if _, err := dispatchPlanning(t, reg, toolName, args); err == nil {
				t.Errorf("%s accepted %s path %q", toolName, label, path)
			}
		}
	}
}

func TestPlanningToolsNameTheProject(t *testing.T) {
	parentA := t.TempDir()
	parentB := t.TempDir()
	rootA := filepath.Join(parentA, "foo")
	rootB := filepath.Join(parentB, "foo")
	for root, content := range map[string]string{rootA: "from A", rootB: "from B"} {
		if err := os.MkdirAll(root, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "doc.txt"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	projects := planningProjects([]string{rootA, rootB})
	if len(projects) != 2 || projects[0].Name != "foo" || projects[1].Name != "foo-2" {
		t.Fatalf("planningProjects = %+v, want names foo and foo-2", projects)
	}

	cfg := config.Default()
	reg, err := PlanningRegistry(nil, projects, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	if _, err := dispatchPlanning(t, reg, "file.read", map[string]any{"path": "doc.txt"}); err == nil {
		t.Fatal("a two-project call without project was accepted")
	}
	for name, want := range map[string]string{"foo": "from A", "foo-2": "from B"} {
		res, err := dispatchPlanning(t, reg, "file.read", map[string]any{"project": name, "path": "doc.txt"})
		if err != nil {
			t.Fatalf("file.read %s: %v", name, err)
		}
		if !strings.Contains(res.Content, want) {
			t.Fatalf("file.read %s content = %q, want %q", name, res.Content, want)
		}
	}
	// A single-project registry keeps the tool's schema without a project
	// argument.
	single, err := PlanningRegistry(nil, projects[:1], cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry single: %v", err)
	}
	tool, ok := single.Lookup("file.read")
	if !ok {
		t.Fatal("single-project registry lacks file.read")
	}
	if strings.Contains(string(tool.Schema), `"project"`) {
		t.Fatalf("single-project file.read schema mentions project: %s", tool.Schema)
	}
}

func TestThreadKeepsItsToolsAfterAReload(t *testing.T) {
	project := t.TempDir()
	rt := startRoleRuntime(t, WithThreadRole(), WithAdditionalDirectories([]string{project}))
	if rt.Runner == nil {
		t.Fatal("runner is nil")
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("startup: thread registry offers shell.run")
	}
	if _, ok := rt.ToolRegistry.Lookup("file.read"); !ok {
		t.Fatal("startup: thread registry lacks file.read")
	}
	if rt.Runner.Role != agent.RoleThread {
		t.Fatalf("startup: runner role = %q, want %q", rt.Runner.Role, agent.RoleThread)
	}
	promptBefore := rt.Runner.SystemPromptAddendum

	if err := rt.ConfigReloader(changedConfig(t, rt)); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if _, ok := rt.ToolRegistry.Lookup("shell.run"); ok {
		t.Fatal("after reload: runtime registry offers shell.run")
	}
	if _, ok := rt.Runner.Registry.Lookup("shell.run"); ok {
		t.Fatal("after reload: runner registry offers shell.run")
	}
	if _, ok := rt.Runner.Registry.Lookup("file.read"); !ok {
		t.Fatal("after reload: runner registry lacks file.read")
	}
	if rt.Runner.Role != agent.RoleThread {
		t.Fatalf("after reload: runner role = %q, want %q", rt.Runner.Role, agent.RoleThread)
	}
	if rt.Runner.SystemPromptAddendum != promptBefore {
		t.Fatal("after reload: runner prompt changed")
	}
}

func TestThreadAsksInAutoConfig(t *testing.T) {
	project := t.TempDir()
	rt := startRoleRuntimeExtra(t, "[agent]\nmode = \"act\"\nauto = true\n",
		WithThreadRole(), WithAdditionalDirectories([]string{project}))
	if st := rt.State.InteractionState(); st.Auto {
		t.Fatal("startup: thread session has Auto on")
	}
	if err := rt.ConfigReloader(changedConfig(t, rt)); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if st := rt.State.InteractionState(); st.Auto {
		t.Fatal("after reload: thread session has Auto on")
	}
	if st := rt.State.InteractionState(); st.System {
		t.Fatal("after reload: thread session has System on")
	}
}

func TestThreadHasRefTools(t *testing.T) {
	root := initGitRepo(t)
	cfg := config.Default()
	reg, err := PlanningRegistry(nil, []PlanningProject{{Name: "repo", Root: root}}, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	for _, name := range []string{"git.branches", "git.show", "git.search"} {
		if _, ok := reg.Lookup(name); !ok {
			t.Fatalf("thread registry lacks %s", name)
		}
	}
	res, err := dispatchPlanning(t, reg, "git.branches", map[string]any{})
	if err != nil {
		t.Fatalf("git.branches: %v", err)
	}
	if !strings.Contains(res.Content, "checked out:") {
		t.Fatalf("git.branches content = %q", res.Content)
	}
	res, err = dispatchPlanning(t, reg, "git.show", map[string]any{"ref": "HEAD", "path": "hello.txt"})
	if err != nil {
		t.Fatalf("git.show: %v", err)
	}
	if !strings.Contains(res.Content, "line one") {
		t.Fatalf("git.show content = %q, want hello.txt", res.Content)
	}
	res, err = dispatchPlanning(t, reg, "git.search", map[string]any{"ref": "HEAD", "query": "line two"})
	if err != nil {
		t.Fatalf("git.search: %v", err)
	}
	if !strings.Contains(res.Content, "hello.txt") {
		t.Fatalf("git.search content = %q, want hello.txt", res.Content)
	}
}

func TestThreadRefToolsNeedAProject(t *testing.T) {
	parentA := t.TempDir()
	parentB := t.TempDir()
	rootA := filepath.Join(parentA, "foo")
	rootB := filepath.Join(parentB, "foo")
	for root, content := range map[string]string{rootA: "from A", rootB: "from B"} {
		if err := os.MkdirAll(root, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "doc.txt"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	projects := planningProjects([]string{rootA, rootB})
	cfg := config.Default()
	reg, err := PlanningRegistry(nil, projects, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	if _, err := dispatchPlanning(t, reg, "git.show", map[string]any{"ref": "HEAD", "path": "doc.txt"}); err == nil {
		t.Fatal("a two-project git.show call without project was accepted")
	}
	if _, err := dispatchPlanning(t, reg, "git.search", map[string]any{"project": "nope", "ref": "HEAD", "query": "x"}); err == nil {
		t.Fatal("a two-project git.search call with an unknown project was accepted")
	}
	if _, err := dispatchPlanning(t, reg, "git.branches", map[string]any{"project": "foo"}); err == nil {
		// The project is a plain directory, not a repository, so git fails; the
		// project argument itself must be accepted before that.
		t.Fatal("git.branches on a non-repository project succeeded")
	} else if !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("git.branches on a non-repository project failed for the wrong reason: %v", err)
	}
}

func TestThreadRoleLooksAtBranchesFirst(t *testing.T) {
	root := initGitRepo(t)
	cfg := config.Default()
	src := registry.New()
	for _, name := range []string{"mcp.marshal-studio.factory_projects", "mcp.marshal-studio.thread_pulls"} {
		if err := src.Register(nopRegistryTool(name, registry.ToolSourceMarshalStudio)); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	reg, err := PlanningRegistry(src, []PlanningProject{{Name: "repo", Root: root}}, cfg)
	if err != nil {
		t.Fatalf("PlanningRegistry: %v", err)
	}
	start := strings.Index(planningRoleText, "Before you read a project's code")
	if start < 0 {
		t.Fatal("planning role text lacks the branch-first paragraph")
	}
	para := planningRoleText[start:]
	if end := strings.Index(para, "\n\n"); end >= 0 {
		para = para[:end]
	}
	toolName := regexp.MustCompile(`\b(?:git\.[a-z]+|thread_[a-z_]+|factory_[a-z_]+)\b`)
	names := toolName.FindAllString(para, -1)
	if len(names) == 0 {
		t.Fatal("the branch-first paragraph names no tools")
	}
	for _, name := range names {
		if _, ok := reg.Lookup(name); ok {
			continue
		}
		if _, ok := reg.Lookup("mcp.marshal-studio." + name); !ok {
			t.Errorf("planning role text names %s, which the thread does not have", name)
		}
	}
	for _, want := range []string{"git.branches", "factory_projects", "git.log", "git.show", "git.search", "thread_pulls", "Settings › Connections"} {
		if !strings.Contains(para, want) {
			t.Errorf("branch-first paragraph lacks %q", want)
		}
	}
}

func TestPlanningPrompt(t *testing.T) {
	root := t.TempDir()
	instructions := "Use tabs for indentation."
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(instructions), 0644); err != nil {
		t.Fatal(err)
	}
	prompt := planningPrompt([]PlanningProject{{Name: "p", Root: root}})
	for _, want := range []string{
		"You are Marshal, talking one piece of work through with a person",
		"thread_save_document",
		"thread_answer",
		"thread_revise_plan",
		"thread_ask",
		"factory_create_draft",
		"A dry run needs the settings the card would fill in: config.repoId from factory_defaults and, when the project states no workspace, config.native true.",
		"Leave config out of thread_ready unless the person chose something: the card uses the project's settings.",
		"When it is refused because models or checks are missing, ask the person that one question — with thread_ask when nobody is in the talk, and question.ask otherwise — then call it again.",
		"Never end with a refused card and no question.",
		"Give each plan a brief: the problem, what changes, what the person will notice, what is left out and the main risk, in plain words and without file names. List as decisions what you chose without asking.",
		"Shaping a request",
		"Writing plans for the factory",
		"Marshal Plan Writing (non-SDD)",
		"## The project's own instructions",
		instructions,
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("planning prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "factory_submit_plans") {
		t.Fatal("planning prompt mentions factory_submit_plans")
	}

	multi := planningPrompt([]PlanningProject{
		{Name: "a", Root: t.TempDir()},
		{Name: "b", Root: t.TempDir()},
	})
	if !strings.Contains(multi, "Read the project's AGENTS.md before you plan for it.") {
		t.Fatal("multi-project prompt lacks the AGENTS.md reminder")
	}
	if strings.Contains(multi, "## The project's own instructions") {
		t.Fatal("multi-project prompt included one project's instructions")
	}
}
