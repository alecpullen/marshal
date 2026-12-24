package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/extagent"
	"marshal/internal/tools/mcp"
	"marshal/internal/tools/registry"
	"marshal/internal/toolserver"
)

// externalFactoryTools are the thirteen factory tools an external agent's
// session is given, by the short name it calls them under.
var externalFactoryTools = map[string]bool{
	"factory_projects": true, "factory_defaults": true, "factory_list": true,
	"factory_get": true, "factory_status": true, "factory_health": true,
	"factory_queue": true, "factory_activity": true, "factory_transcript": true,
	"factory_timeline": true, "factory_create_draft": true,
	"factory_submit_plans": true, "factory_update_draft": true,
}

// externalFactoryReads are the ten reads among them; the other three change
// something and are admitted by the session's mode and rules first.
var externalFactoryReads = map[string]bool{
	"factory_projects": true, "factory_defaults": true, "factory_list": true,
	"factory_get": true, "factory_status": true, "factory_health": true,
	"factory_queue": true, "factory_activity": true, "factory_transcript": true,
	"factory_timeline": true,
}

// externalToolsInstructions is the text the tool server answers as its own,
// telling the agent what Marshal's tools are for (E7).
const externalToolsInstructions = `These tools are Marshal's, for the project you are working in. Before you start, read project_lessons, and search project_history when the work may have been tried or decided before.

The factory builds a written plan in its own worktree and opens a pull request. Offer it for work that is large or separate from what the person asked you for; do small work yourself. Check a plan with factory_create_draft and dryRun true first. A draft waits for the person: approving, starting and merging are theirs, in Marshal.`

// externalTools is what one runtime serves its external agent: Marshal's one
// MCP tool server, the three project tools, and the thirteen factory tools
// attached through the session's own Studio credential.
type externalTools struct {
	rt   *Runtime
	cred *marshalStudioCredential

	mu       sync.Mutex
	srv      *toolserver.Server
	dir      string
	command  string
	startErr string

	reg *registry.Registry

	mgr          *mcp.Manager
	attached     bool
	factoryReady bool
}

// newExternalTools builds the tool server and the registry one runtime serves
// its external agent. A server that cannot start is remembered, and server()
// still answers a path so the name stays taken.
func (rt *Runtime) newExternalTools(cred *marshalStudioCredential) *externalTools {
	t := &externalTools{rt: rt, cred: cred}
	t.reg = registry.New()
	t.mgr = mcp.NewManager(&config.Config{}, mcp.WithManagerLogger(rt.Logger))
	t.registerProjectTools()
	executable, exeErr := os.Executable()
	if exeErr != nil {
		t.dir = fallbackToolsDir()
		t.startErr = fmt.Sprintf("Marshal's tools could not start: %v", exeErr)
		return t
	}
	t.command = executable
	dir, err := os.MkdirTemp("", "marshal-tools-")
	if err != nil {
		t.dir = fallbackToolsDir()
		t.startErr = fmt.Sprintf("Marshal's tools could not start: %v", err)
		return t
	}
	t.dir = dir
	path := filepath.Join(dir, "tools.sock")
	srv, err := toolserver.Listen(path, func() *registry.Registry { return t.registry() }, rt.Logger)
	if err != nil {
		// Keep the private folder: server() names its socket so the "marshal"
		// server still takes the place of the person's own, and nothing listens
		// there. Close removes the folder with the runtime.
		t.startErr = fmt.Sprintf("Marshal's tools could not start: %v", err)
		return t
	}
	t.srv = srv
	srv.SetInstructions(externalToolsInstructions)
	return t
}

// fallbackToolsDir is a per-run path under the system's temporary folder for a
// server whose own folder could not be made. It is never a fixed name, so
// another local user cannot pre-create the socket the agent would connect to.
func fallbackToolsDir() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return filepath.Join(os.TempDir(), "marshal-tools-"+hex.EncodeToString(b[:]))
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("marshal-tools-%d-%d", os.Getpid(), time.Now().UnixNano()))
}

// socketPath is where the tool server listens, or where it would have. A
// server that did not start names a path where nothing listens, in its own
// unique folder, so the agent's relay cannot reach another user's server.
func (t *externalTools) socketPath() string {
	if t.srv != nil {
		return t.srv.Path()
	}
	if t.dir != "" {
		return filepath.Join(t.dir, "tools.sock")
	}
	return filepath.Join(fallbackToolsDir(), "tools.sock")
}

// server is what the engine is given. It is never nil: a tool server that
// could not start still takes the name.
func (t *externalTools) server() *extagent.Server {
	if t == nil {
		return nil
	}
	s := &extagent.Server{
		Command: t.command,
		Args:    []string{"mcp", "--thread-socket", t.socketPath()},
		Prepare: t.prepare,
	}
	if srv := t.srv; srv != nil {
		s.Connected = srv.Connected
	}
	return s
}

// expect arms the tool server's wait for the agent's tools/list, before the
// process opens its session. A server that did not start has nothing to arm.
func (t *externalTools) expect() {
	if t != nil && t.srv != nil {
		t.srv.Expect()
	}
}

// registry is the tool list the server answers from, under the runtime's lock.
func (t *externalTools) registry() *registry.Registry {
	if t == nil {
		return registry.New()
	}
	return t.reg
}

// prepare makes the factory tools available before an agent process starts. It
// never fails the session: its answer is a sentence for the transcript, "" when
// every tool is there.
func (t *externalTools) prepare(ctx context.Context) string {
	if t == nil {
		return ""
	}
	if t.startErr != "" {
		return t.startErr
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.factoryReady {
		return ""
	}
	if !t.cred.connected() {
		t.cred.enroll()
	}
	if !t.cred.connected() {
		return "Marshal's factory tools are not available: " + enrollmentState(t.cred.status().State) + "."
	}
	if !t.attached {
		state := t.currentState()
		opts, ok := t.cred.mcpOptions(state)
		if !ok {
			return "Marshal's factory tools are not available: " + enrollmentState(t.cred.status().State) + "."
		}
		attachCtx, cancel := context.WithTimeout(ctx, marshalEnrollTimeout)
		err := t.mgr.AttachMarshalStudio(attachCtx, *opts)
		cancel()
		if err != nil {
			// A failed handshake leaves the manager with no client: make a
			// fresh one so a later process can try again.
			_ = t.mgr.Close()
			t.mgr = mcp.NewManager(&config.Config{}, mcp.WithManagerLogger(t.rt.Logger))
			return "Marshal's factory tools are not available: " + enrollmentState(t.cred.status().State) + "."
		}
		t.attached = true
	}
	tmp := registry.New()
	if err := t.mgr.RegisterBuiltinStudioTools(tmp); err != nil {
		return "Marshal's factory tools are not available: " + enrollmentState(t.cred.status().State) + "."
	}
	added := 0
	for _, tool := range tmp.List() {
		short := strings.TrimPrefix(tool.Name, "mcp."+mcp.MarshalStudioServerName+".")
		if short == tool.Name || !externalFactoryTools[short] {
			continue
		}
		risk := registry.RiskWorkspaceWrite
		handler := tool.Handler
		if externalFactoryReads[short] {
			risk = registry.RiskReadOnly
		} else {
			handler = t.admitHandler(short, handler)
		}
		if err := t.reg.Register(registry.Tool{
			Name:        short,
			Description: tool.Description,
			Schema:      tool.Schema,
			Risk:        risk,
			Handler:     handler,
		}); err != nil {
			continue
		}
		added++
	}
	if added > 0 {
		t.factoryReady = true
	}
	return ""
}

// admitHandler wraps one changing tool: AdmitTool judges it first, unless the
// arguments are a dry run.
func (t *externalTools) admitHandler(tool string, next registry.ToolHandler) registry.ToolHandler {
	return func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		var a struct {
			DryRun *bool             `json:"dryRun"`
			Title  string            `json:"title"`
			Plans  []json.RawMessage `json:"plans"`
		}
		_ = json.Unmarshal(call.Args, &a)
		if a.DryRun == nil || !*a.DryRun {
			engine := t.currentEngine()
			if engine == nil {
				return registry.ToolResult{Error: "No turn is running."}, nil
			}
			if err := engine.AdmitTool(ctx, tool, externalToolTitle(tool, a.Title, len(a.Plans)), call.Args); err != nil {
				return registry.ToolResult{Error: err.Error()}, nil
			}
		}
		return next(ctx, call)
	}
}

// externalToolTitle is what the approval card says for one changing tool.
func externalToolTitle(tool, title string, plans int) string {
	switch tool {
	case "factory_create_draft":
		return "Create a factory draft: " + title
	case "factory_submit_plans":
		return fmt.Sprintf("Submit %d plans to the factory", plans)
	case "factory_update_draft":
		return "Change the factory draft: " + title
	}
	return title
}

// Close ends the factory client, the tool server and its private folder.
func (t *externalTools) Close() error {
	if t == nil {
		return nil
	}
	var errs []error
	if t.mgr != nil {
		if err := t.mgr.Close(); err != nil {
			errs = append(errs, err)
		}
		t.mgr = nil
	}
	if t.srv != nil {
		if err := t.srv.Close(); err != nil {
			errs = append(errs, err)
		}
		t.srv = nil
	}
	if t.dir != "" {
		if err := os.RemoveAll(t.dir); err != nil {
			errs = append(errs, err)
		}
		t.dir = ""
	}
	return errors.Join(errs...)
}

// currentEngine and currentState read what the runtime holds now: a new
// session replaces the engine and the state, so the handlers never keep one.
func (t *externalTools) currentEngine() *extagent.Engine {
	if t.rt == nil {
		return nil
	}
	t.rt.mu.Lock()
	defer t.rt.mu.Unlock()
	return t.rt.External
}

func (t *externalTools) currentState() *session.State {
	if t.rt == nil {
		return nil
	}
	t.rt.mu.Lock()
	defer t.rt.mu.Unlock()
	return t.rt.State
}

func (t *externalTools) databaseAndProject() (*db.DB, int64) {
	if t.rt == nil {
		return nil, 0
	}
	t.rt.mu.Lock()
	defer t.rt.mu.Unlock()
	database, _ := t.rt.DB.(*db.DB)
	return database, t.rt.ProjectID
}

// registerProjectTools adds the three tools an agent cannot do for itself:
// this project's earlier transcripts and its saved lessons.
func (t *externalTools) registerProjectTools() {
	_ = t.reg.Register(registry.Tool{
		Name:        "project_history",
		Description: "Search this project's earlier transcripts for a phrase.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"The phrase to search for"},"cursor":{"type":"string","description":"The cursor a previous answer returned"}},"required":["query"]}`),
		Risk:        registry.RiskReadOnly,
		Handler:     t.projectHistory,
	})
	_ = t.reg.Register(registry.Tool{
		Name:        "project_history_read",
		Description: "Read the conversation around one hit of project_history.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"ref":{"type":"object","description":"The hit's ref, as project_history answered it"},"loadMore":{"type":"string","enum":["before","after"],"description":"Read further on one side of the shown range"}},"required":["ref"]}`),
		Risk:        registry.RiskReadOnly,
		Handler:     t.projectHistoryRead,
	})
	_ = t.reg.Register(registry.Tool{
		Name:        "project_lessons",
		Description: "Read the saved lessons: what people have asked for and what is known about this project.",
		Schema:      json.RawMessage(`{"type":"object","properties":{}}`),
		Risk:        registry.RiskReadOnly,
		Handler:     t.projectLessons,
	})
}

func jsonToolResult(value any) (registry.ToolResult, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return registry.ToolResult{Error: err.Error()}, nil
	}
	text := string(encoded)
	return registry.ToolResult{Content: text, Summary: text}, nil
}

func (t *externalTools) projectHistory(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
	var a struct {
		Query  string `json:"query"`
		Cursor string `json:"cursor"`
	}
	if err := json.Unmarshal(call.Args, &a); err != nil {
		return registry.ToolResult{Error: "query must be a string"}, nil
	}
	a.Query = strings.TrimSpace(a.Query)
	if a.Query == "" {
		return registry.ToolResult{Error: "query is required"}, nil
	}
	database, projectID := t.databaseAndProject()
	if database == nil {
		return registry.ToolResult{Error: "this session has no project history"}, nil
	}
	result, err := service.SearchProjectRecall(ctx, database, projectID, a.Query, a.Cursor)
	if err != nil {
		return registry.ToolResult{Error: err.Error()}, nil
	}
	return jsonToolResult(result)
}

func (t *externalTools) projectHistoryRead(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
	var a struct {
		Ref      acpwire.RecallRef `json:"ref"`
		LoadMore string            `json:"loadMore"`
	}
	if err := json.Unmarshal(call.Args, &a); err != nil {
		return registry.ToolResult{Error: "ref must be a hit's ref"}, nil
	}
	if strings.TrimSpace(a.Ref.SessionID) == "" {
		return registry.ToolResult{Error: "ref is required"}, nil
	}
	loadMore := strings.TrimSpace(a.LoadMore)
	if loadMore != "" && loadMore != "before" && loadMore != "after" {
		return registry.ToolResult{Error: "loadMore must be before or after"}, nil
	}
	database, projectID := t.databaseAndProject()
	if database == nil {
		return registry.ToolResult{Error: "this session has no project history"}, nil
	}
	result, err := service.ReadProjectRecallContext(ctx, database, projectID, a.Ref, loadMore)
	if err != nil {
		return registry.ToolResult{Error: err.Error()}, nil
	}
	return jsonToolResult(result)
}

func (t *externalTools) projectLessons(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
	database, projectID := t.databaseAndProject()
	unreadable := false

	var preferences []string
	if t.rt == nil {
		unreadable = true
	} else {
		t.rt.mu.Lock()
		ledger := t.rt.preferencesLedger
		t.rt.mu.Unlock()
		if ledger == nil {
			unreadable = true
		} else if records, err := ledger.Active(ctx); err != nil {
			unreadable = true
		} else {
			for _, record := range records {
				if text := strings.TrimSpace(record.Text); text != "" {
					preferences = append(preferences, text)
				}
			}
		}
	}

	var memories []string
	if database == nil {
		unreadable = true
	} else if notes, err := newDBMemoryProvider(database).Memories(projectID); err != nil {
		unreadable = true
	} else {
		for _, note := range notes {
			if content := strings.TrimSpace(note.Content); content != "" {
				memories = append(memories, content)
			}
		}
	}

	var sections []string
	if len(preferences) > 0 {
		sections = append(sections, "What people have asked for:\n"+lessonBullets(preferences))
	}
	if len(memories) > 0 {
		sections = append(sections, "About this project:\n"+lessonBullets(memories))
	}
	text := strings.Join(sections, "\n\n")
	switch {
	case text == "" && unreadable:
		text = "Some lessons could not be read."
	case text == "":
		text = "Nothing is saved yet."
	case unreadable:
		text += "\n\nSome lessons could not be read."
	}
	return registry.ToolResult{Content: text, Summary: text}, nil
}

func lessonBullets(items []string) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		lines = append(lines, "- "+item)
	}
	return strings.Join(lines, "\n")
}
