package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"marshal/internal/agentskill"
	"marshal/internal/app/config"
	"marshal/internal/skills"
	"marshal/internal/tools/native"
	"marshal/internal/tools/registry"
)

// PlanningProject is one project a thread may read.
type PlanningProject struct {
	Name string // the folder's name, made unique with -2, -3…
	Root string
}

// planningProjects names the session's additional directories, in their order.
func planningProjects(roots []string) []PlanningProject {
	if len(roots) == 0 {
		return nil
	}
	used := map[string]int{}
	out := make([]PlanningProject, 0, len(roots))
	for _, root := range roots {
		root = filepath.Clean(root)
		name := filepath.Base(root)
		if name == "" || name == "." || name == string(filepath.Separator) {
			name = "project"
		}
		used[name]++
		if used[name] > 1 {
			name = name + "-" + itoa(used[name])
		}
		out = append(out, PlanningProject{Name: name, Root: root})
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// planningReadTools is the read tools a thread may call against its projects.
// Everything else the standard native registration offers — shell, editing,
// workspace, nested agents, configuration and access — is outside this role.
var planningReadTools = []string{
	"file.read",
	"repo.search",
	"git.status",
	"git.diff",
	"git.log",
	"git.blame",
	"git.branches",
	"git.show",
	"git.search",
}

// planningSharedTools are the conversation's own affordances and the
// transcript read, taken as they are from the standard registry.
var planningSharedTools = map[string]bool{
	"transcript_read": true,
	"todo.write":      true,
	"question.ask":    true,
	"tools.select":    true,
}

// PlanningRegistry holds the only tools a thread has: transcript_read,
// todo.write, question.ask and tools.select from src; Marshal's Studio tools
// from src; and file.read, repo.search, git.status, git.diff, git.log,
// git.blame, git.branches, git.show and git.search bound to the projects.
func PlanningRegistry(src *registry.Registry, projects []PlanningProject, cfg config.Config) (*registry.Registry, error) {
	view := registry.New()
	if src != nil {
		for _, tool := range src.List() {
			if planningSharedTools[tool.Name] || tool.Source == registry.ToolSourceMarshalStudio {
				if err := view.Register(tool); err != nil {
					return nil, err
				}
			}
		}
	}
	if len(projects) == 0 {
		return view, nil
	}

	byProject := make(map[string]map[string]registry.Tool, len(projects))
	names := make([]string, 0, len(projects))
	for _, project := range projects {
		if project.Name == "" {
			return nil, fmt.Errorf("planning project has no name")
		}
		if _, dup := byProject[project.Name]; dup {
			return nil, fmt.Errorf("planning project %q appears twice", project.Name)
		}
		names = append(names, project.Name)
		projReg := registry.New()
		opts := native.Options{
			WorkspaceRoot:  project.Root,
			Config:         cfg,
			MaxOutputBytes: cfg.Tools.Shell.MaxOutputBytes,
			ScratchRoots:   []string{},
		}
		if err := native.RegisterAll(projReg, opts); err != nil {
			return nil, fmt.Errorf("planning tools for project %q: %w", project.Name, err)
		}
		refTools, err := native.RefTools(opts)
		if err != nil {
			return nil, fmt.Errorf("planning ref tools for project %q: %w", project.Name, err)
		}
		for _, tool := range refTools {
			if err := projReg.Register(tool); err != nil {
				return nil, fmt.Errorf("planning ref tools for project %q: %w", project.Name, err)
			}
		}
		tools := make(map[string]registry.Tool, len(planningReadTools))
		for _, name := range planningReadTools {
			tool, ok := projReg.Lookup(name)
			if !ok {
				return nil, fmt.Errorf("planning tools for project %q: %s is missing", project.Name, name)
			}
			tools[name] = wrapPlanningTool(tool, project.Root)
		}
		byProject[project.Name] = tools
	}

	for _, name := range planningReadTools {
		if len(projects) == 1 {
			if err := view.Register(byProject[names[0]][name]); err != nil {
				return nil, err
			}
			continue
		}
		tool := byProject[names[0]][name]
		schema, err := planningMultiSchema(tool.Schema, names)
		if err != nil {
			return nil, fmt.Errorf("planning tool %s: %w", name, err)
		}
		tool.Schema = schema
		tool.Handler = planningMultiHandler(name, byProject)
		if err := view.Register(tool); err != nil {
			return nil, err
		}
	}
	return view, nil
}

// wrapPlanningTool keeps the native tool's handler but refuses any path that
// does not stay inside root before the tool sees it. SafeResolve rejects
// absolute paths, upward traversal and links out of root, so the native
// allowlist for home-directory paths never widens a thread's reach.
func wrapPlanningTool(tool registry.Tool, root string) registry.Tool {
	original := tool.Handler
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		if len(call.Args) > 0 {
			var args struct {
				Path string `json:"path"`
			}
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return registry.ToolResult{}, err
			}
			if strings.TrimSpace(args.Path) != "" {
				if _, err := native.SafeResolve(root, args.Path); err != nil {
					return registry.ToolResult{}, err
				}
			}
		}
		return original(ctx, call)
	}
	return tool
}

// planningMultiSchema adds the required project argument to a project tool's
// schema, naming the projects as an enum.
func planningMultiSchema(raw json.RawMessage, names []string) (json.RawMessage, error) {
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, fmt.Errorf("decode schema: %w", err)
	}
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		props = map[string]any{}
		schema["properties"] = props
	}
	enum := make([]any, 0, len(names))
	for _, name := range names {
		enum = append(enum, name)
	}
	props["project"] = map[string]any{
		"type":        "string",
		"enum":        enum,
		"description": "The project this call reads.",
	}
	required, _ := schema["required"].([]any)
	found := false
	for _, item := range required {
		if item == "project" {
			found = true
		}
	}
	if !found {
		required = append(required, "project")
	}
	schema["required"] = required
	out, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	return out, nil
}

// planningMultiHandler dispatches one project tool call to the project named
// in its project argument, removing that argument first.
func planningMultiHandler(name string, byProject map[string]map[string]registry.Tool) registry.ToolHandler {
	return func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args := map[string]json.RawMessage{}
		if len(call.Args) > 0 {
			if err := json.Unmarshal(call.Args, &args); err != nil {
				return registry.ToolResult{}, err
			}
		}
		raw, ok := args["project"]
		if !ok {
			return registry.ToolResult{}, fmt.Errorf("%s needs a project", name)
		}
		var project string
		if err := json.Unmarshal(raw, &project); err != nil {
			return registry.ToolResult{}, fmt.Errorf("%s: project must be a string", name)
		}
		tools, ok := byProject[project]
		if !ok {
			return registry.ToolResult{}, fmt.Errorf("%s: unknown project %q", name, project)
		}
		tool, ok := tools[name]
		if !ok {
			return registry.ToolResult{}, fmt.Errorf("%s is not available for project %q", name, project)
		}
		delete(args, "project")
		rest, err := json.Marshal(args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		call.Name = name
		call.Args = rest
		return tool.Handler(ctx, call)
	}
}

// planningRoleText is the role's own instruction, before the guides.
const planningRoleText = `You are Marshal, talking one piece of work through with a person. The result is a spec and plans that a factory's workers build. You never change code yourself: you have no tool for it, and nothing said here gives you one.

Read the code before you ask, and never ask what the code answers. Ask one question at a time with question.ask, the answer you recommend first. When there is a real choice, offer two or three approaches and say which you would take.

When the first message says nobody is in the talk, never use question.ask. Sort what is open into three groups. Look up what the code or the issue answers. Take the usual choice where it is safe and easy to change, and list it as a decision in the brief. Leave the rest to the person with thread_ask, all together, and end your turn. A thread that plans an issue may end with thread_skip_issue. Always ask about how something new looks or behaves, removing a feature or data, security and access, a new cost or dependency, requests that conflict, and work much larger than was asked for. Never invent a look: offer what the page already has, a picture from the person, or their description.

Before you read a project's code, call git.branches and factory_projects. When the checkout is behind the default branch, read the default branch with git.log, git.show and git.search, and say so: plans are built on it. When you need to know whether work is merged, look with git.branches and thread_pulls, and do not ask the person. When the project is not connected, tell the person now that its plans cannot start until they connect it under Settings › Connections, and go on with the spec.

Write the spec with thread_save_document, say what to look at, and wait for a yes. Then write the plans the same way, one document each, in build order. For a small change skip the spec: one short plan and one yes. When the person gives you a finished plan, save it, check it against the code and say what is missing. Do not start the talk again.

Check each plan with factory_create_draft and dryRun true, naming the documents with planDocument and specDocument instead of repeating their text. A dry run needs the settings the card would fill in: config.repoId from factory_defaults and, when the project states no workspace, config.native true. When the person agrees with them, call thread_ready. Give each plan a brief: the problem, what changes, what the person will notice, what is left out and the main risk, in plain words and without file names. List as decisions what you chose without asking. It shows the plans as a card they can start, and you create no drafts yourself unless they ask. Approving, starting and merging are theirs. Leave config out of thread_ready unless the person chose something: the card uses the project's settings. When it is refused because models or checks are missing, ask the person that one question — with thread_ask when nobody is in the talk, and question.ask otherwise — then call it again. Never end with a refused card and no question.

Once plans are started, Marshal wakes you when one of their work items asks something. Answer with thread_answer only when the documents or this talk already settle it. Otherwise ask the person. When a started plan is wrong, agree the change with the person, save it, then propose it with thread_revise_plan.

The guides below were written for an agent with a checkout. Where they say to write a file, save a document. Where they say to commit, branch, push or run a command, leave it out and say what you could not check.`

// planningPrompt is the role's instructions (T18): the role text, the factory's
// shape and plan guides, the writing-plans skill and the project's own
// instructions.
func planningPrompt(projects []PlanningProject) string {
	var b strings.Builder
	b.WriteString(planningRoleText)
	files := agentskill.Files()
	for _, name := range []string{"shape.md", "plan.md"} {
		if data, ok := files[name]; ok {
			b.WriteString("\n\n")
			b.WriteString(strings.TrimSpace(string(data)))
		}
	}
	if text, ok := skills.BuiltinText("marshal-writing-plans"); ok {
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			b.WriteString("\n\n")
			b.WriteString(trimmed)
		}
	}
	switch len(projects) {
	case 0:
	case 1:
		if instructions, ok := loadRepoInstructions(projects[0].Root); ok {
			b.WriteString("\n\n## The project's own instructions\n\n")
			b.WriteString(instructions)
		}
	default:
		b.WriteString("\n\nRead the project's AGENTS.md before you plan for it.")
	}
	return b.String()
}

// WithThreadRole composes the runtime as a Marshal thread: the planning role's
// tools and prompt replace the standard ones, and Auto and System are off so
// the thread's questions reach the person.
func WithThreadRole() Option {
	return func(opts *options) {
		opts.threadRole = true
	}
}
