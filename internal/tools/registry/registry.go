package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

var (
	ErrInvalidTool   = errors.New("invalid tool")
	ErrDuplicateTool = errors.New("duplicate tool")
	ErrToolNotFound  = errors.New("tool not found")
)

// Registry holds a toolset. It is safe for concurrent use: a tool may be
// registered after the runtime is built (a late MCP attach), while a running
// turn looks tools up.
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

func New() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

func (r *Registry) Register(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.register(tool)
}

// register adds one tool. The caller holds r.mu for writing.
func (r *Registry) register(tool Tool) error {
	if strings.TrimSpace(tool.Name) == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidTool)
	}
	if tool.Handler == nil {
		return fmt.Errorf("%w: handler is required for %q", ErrInvalidTool, tool.Name)
	}
	if !tool.Risk.Valid() {
		return fmt.Errorf("%w: unknown risk level %q for %q", ErrInvalidTool, tool.Risk, tool.Name)
	}
	// Compile the schema rather than merely checking it is JSON. A schema
	// that cannot compile would otherwise sit in the registry advertising
	// constraints that are never enforced — fail closed instead.
	validator, err := CompileSchema(tool.Name, tool.Schema)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTool, err)
	}
	if _, exists := r.tools[tool.Name]; exists {
		return fmt.Errorf("%w: %q", ErrDuplicateTool, tool.Name)
	}

	stored := cloneTool(tool)
	stored.validator = validator
	r.tools[tool.Name] = stored
	return nil
}

// Replace upserts a tool: any existing registration of the same name is
// removed, then the tool is registered fresh (all Register validation
// applies). Used to rebind a scoped view's tool to a different session —
// e.g. a subagent's todo.write bound to the child's own state.
func (r *Registry) Replace(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, tool.Name)
	return r.register(tool)
}

// Inherit registers every tool of src that r does not already hold, keeping
// each tool exactly as src has it: the same handler, the same risk level, the
// same schema and — because a handler closes over the connection it was built
// on — the same actor authority.
//
// This is how a child registry takes the session's tools, and the rule it
// encodes is that inheritance is a copy and never a re-derivation: a built-in
// MCP client's tool acts with the session's own binding wherever it appears, so
// a child cannot widen the authority, choose a stronger identity, or address a
// different project by presenting its own. A tool r already holds is left
// alone, so a child's own registration always wins over an inherited one.
func (r *Registry) Inherit(src *Registry) error {
	if r == nil || src == nil {
		return nil
	}
	for _, tool := range src.List() {
		if r.has(tool.Name) {
			continue
		}
		if err := r.Register(tool); err != nil {
			return err
		}
	}
	return nil
}

// has reports whether r holds a tool by that name, without cloning it. It is
// the locked existence check Inherit's skip rule needs; the caller must not
// rely on the answer staying true, so a concurrent registration of the same
// name simply makes the following Register report ErrDuplicateTool.
func (r *Registry) has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.tools[name]
	return ok
}

func (r *Registry) Lookup(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	if !ok {
		return Tool{}, false
	}
	return cloneTool(tool), true
}

// Dispatch looks up a tool, validates the call's arguments against its
// schema, and invokes the handler. This is the authoritative enforcement
// point: a handler reached through Dispatch has never seen arguments that
// violate its declared schema.
func (r *Registry) Dispatch(ctx context.Context, call ToolCall) (ToolResult, error) {
	tool, ok := r.Lookup(call.Name)
	if !ok {
		return ToolResult{}, fmt.Errorf("%w: %q", ErrToolNotFound, call.Name)
	}
	if err := ValidateArgs(tool, call.Args); err != nil {
		return ToolResult{}, err
	}
	// The lock is released before the handler runs: a handler may register a
	// tool (the built-in Studio's late attach does), and holding the write
	// lock here would deadlock the runtime against itself.
	return tool.Handler(ctx, call)
}

func (r *Registry) List() []Tool {
	return r.listWhere(nil)
}

// ReadOnlyNames returns the sorted names of every tool in tools whose
// risk level is RiskReadOnly. Used to teach the actions[] read-only rule
// from the live registry so the list cannot drift from reality.
//
// Internal tools are skipped: the list is model-facing text, and an internal
// tool is never offered to the model even though the runtime can dispatch it.
func ReadOnlyNames(tools []Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		if tool.Risk == RiskReadOnly && !tool.Internal {
			names = append(names, tool.Name)
		}
	}
	sort.Strings(names)
	return names
}

// ReadOnlyNames returns the sorted names of the registry's read-only tools.
func (r *Registry) ReadOnlyNames() []string {
	return ReadOnlyNames(r.List())
}

// ListDeferred returns all registered tools flagged with Deferred=true,
// sorted by name. Used by the prompt builder and disclosure tools to
// enumerate deferred tools (native config.*/data tools and MCP tools)
// hidden from the default tool list.
func (r *Registry) ListDeferred() []Tool {
	return r.listWhere(func(t Tool) bool { return t.Deferred })
}

// ListLoaded returns the subset of all tools whose name appears in the
// provided loaded-names set, sorted by name. Names that are not registered
// are silently skipped; the prompt builder uses this to expand the visible
// tool list once the agent opts in to specific deferred tools (config.*,
// data tools, or MCP tools) via tools.select.
func (r *Registry) ListLoaded(names []string) []Tool {
	if len(names) == 0 {
		return nil
	}
	loaded := make(map[string]bool, len(names))
	for _, name := range names {
		loaded[name] = true
	}
	return r.listWhere(func(t Tool) bool { return loaded[t.Name] })
}

// listWhere returns clones of all registered tools passing keep (nil keeps
// all), sorted by name.
func (r *Registry) listWhere(keep func(Tool) bool) []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tools := make([]Tool, 0, len(r.tools))
	for _, tool := range r.tools {
		if keep != nil && !keep(tool) {
			continue
		}
		tools = append(tools, cloneTool(tool))
	}
	sort.Slice(tools, func(i, j int) bool {
		return tools[i].Name < tools[j].Name
	})
	return tools
}

func cloneTool(tool Tool) Tool {
	cloned := tool
	if len(tool.Schema) > 0 {
		cloned.Schema = append(json.RawMessage(nil), tool.Schema...)
	}
	// cloned.validator intentionally shares the compiled schema: it is
	// immutable after compilation and safe for concurrent use.
	// cloned.ResolvePath and cloned.PrepareCommand are copied with the rest of
	// the struct: a view that narrows a handler must still resolve paths and
	// prepare commands exactly as the tool does.
	return cloned
}
