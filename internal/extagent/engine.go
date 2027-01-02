package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/interaction"
	"marshal/web/threadnotice"
)

// Store keeps the session's binding and the person's chosen agent options.
// *db.DB, bound to one session, satisfies it.
type Store interface {
	Load() (db.ExternalAgentSession, bool, error)
	Save(db.ExternalAgentSession) error
	LoadOptions() (map[string]string, error)
	SaveOptions(map[string]string) error
}

// Deps is what an engine is built from.
type Deps struct {
	Name    string
	State   *session.State
	Resolve func() (config.ExternalAgentConfig, error) // read at each process start
	Store   Store
	Dial    Dial
	Now     func() time.Time
	Logger  *slog.Logger
	// Allowed reports whether external agents may run in this project (D5). An
	// error refuses the turn.
	Allowed func() (bool, error)
	// Secrets answers the values of the variables cfg keeps in the key store,
	// as NAME=value, read each time a process is started. nil has none.
	Secrets func(names []string) ([]string, error)
	// Snapshot captures the workspace at a turn's start; nil captures nothing.
	Snapshot func(ctx context.Context)
	// Seen remembers what each configured agent last offered, so a choice can
	// be made before the agent has run (O6). nil keeps nothing.
	Seen *SeenOptions
	// Limits holds the session to Marshal's own tools over one MCP server. nil
	// is an ordinary session.
	Limits *Limits
	// Server is the one MCP server an ordinary session's agent is given:
	// Marshal's tools, limited to the session's project and access. Limits
	// wins when both are set.
	Server *Server
	// Report receives what each turn used, once, before Run returns. nil keeps
	// nothing.
	Report func(TurnReport)
}

// Option changes what New builds beyond its Deps.
type Option func(*Engine)

// WithCancelBound changes how long a cancelled turn waits for the agent's own
// answer before its program is closed. It exists for tests, whose bound has to
// be short; an ordinary session uses the default.
func WithCancelBound(d time.Duration) Option {
	return func(e *Engine) {
		if d > 0 {
			e.cancelBound = d
		}
	}
}

// Errors, wrapped by what Run returns.
var (
	ErrNotAllowed   = errors.New("external agent: not allowed in this project")
	ErrUnconfigured = errors.New("external agent: not configured")
	ErrMode         = errors.New("external agent: mode not available")
	ErrUncertain    = errors.New("external agent: the turn's outcome is unknown")
)

// ErrProgram (process.go) and ErrSignIn (conn.go) are the other two errors Run
// answers with.

// errClosed refuses a Run on an engine that has been closed.
var errClosed = errors.New("external agent: this engine is closed")

// defaultCancelBound is how long a cancelled turn waits for the agent's own
// answer before the program is closed. An agent that answers session/cancel by
// ending its turn is not killed for taking a while; one that ignores it is.
const defaultCancelBound = 10 * time.Second

// refusal is a sentence the user reads, which errors.Is matches to cause.
type refusal struct {
	message string
	cause   error
}

// Error is the sentence.
func (r *refusal) Error() string { return r.message }

// Unwrap makes errors.Is answer cause.
func (r *refusal) Unwrap() error { return r.cause }

// Engine runs a session's turns on an external agent. It satisfies
// service.Runner. One turn runs at a time, which the session's run slot already
// guarantees.
type Engine struct {
	deps Deps
	now  func() time.Time
	log  *slog.Logger

	// cancelBound is how long a cancelled turn waits for the agent's own
	// answer before its program is closed.
	cancelBound time.Duration

	// permits answers the agent's own requests. It is built once: it carries
	// the session's policy, not one turn's.
	permits *permits

	// mu guards the connection state Close and the connection's handlers share
	// with the run goroutine: the connection itself, the transcript receiving a
	// turn's updates, and the mode bookkeeping.
	mu     sync.Mutex
	closed bool
	// closedCtx is cancelled by Close. A dial or an initialize in flight
	// watches it, so a close never leaves a just-started program unowned.
	closedCtx    context.Context
	closedCancel context.CancelFunc
	closeOnce    sync.Once
	conn         *conn
	stderr       func() string
	sessionID    string
	root         string
	key          processKey
	modes        modeSet
	modesKnown   bool
	options      []acpwire.AgentOption
	choices      map[string]string
	choicesRead  bool
	// choicesMu serialises the read-modify-write of the saved choices (the
	// in-memory map and its store write) between SetOption and applyOptions,
	// apart from mu so the store write is never done holding mu.
	choicesMu sync.Mutex
	tr        *transcript
	agentMode string

	// kind is the limits form the configured agent's catalog entry takes
	// ("claude" for claude-agent-acp, "antigravity" for agy). Guarded by mu:
	// ensure writes it and the connection's permission handler reads it.
	kind string

	// serverName is what this engine calls Marshal's MCP server for an agent
	// that renames a client's server: "marshal-" and eight hexadecimal digits
	// derived from the session id, so a process that loads the same session
	// names it the same. Other agents are given ThreadServer.
	serverName string

	// stopCh carries the name of a tool a limited turn tried to use that is not
	// Marshal's. stopped guards one stop per turn, and both are guarded by mu.
	stopCh  chan string
	stopped bool

	// restartPending is set when a limited session had to start a new
	// conversation because the agent forgot its own: the next prompt carries
	// the restart text. The run goroutine alone touches it.
	restartPending bool

	// turnCtx is the context of the turn now running, nil between turns. A
	// tool call that changes something is only admitted inside a turn, and
	// ends with it. Guarded by mu.
	turnCtx context.Context

	// serverNotices are the sentences an ordinary session's server has already
	// said about itself, so a later process does not repeat one. Guarded by mu.
	serverNotices map[string]bool

	// The binding is what the Store holds, as this engine last read or wrote
	// it. The run goroutine alone touches it, as it does the config the running
	// process was started from and the title the agent is named by.
	binding db.ExternalAgentSession
	cfg     config.ExternalAgentConfig
	title   string
}

// New builds an engine.
func New(d Deps, opts ...Option) *Engine {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if d.Limits != nil {
		// A limited session has its own server declaration; a Server given
		// beside it is ignored so the two cannot disagree.
		d.Server = nil
	}
	sessionID := ""
	if d.State != nil {
		sessionID = d.State.SessionID()
	}
	e := &Engine{
		deps:        d,
		now:         now,
		log:         logger,
		cancelBound: defaultCancelBound,
		serverName:  serverNameOf(sessionID),
	}
	e.closedCtx, e.closedCancel = context.WithCancel(context.Background())
	for _, opt := range opts {
		opt(e)
	}
	if d.State != nil {
		d.State.SetExternalRoute("", "")
	}
	e.permits = newPermits(d.State, now, func(toolCallID string) (toolCall, bool) {
		tr := e.transcript()
		if tr == nil {
			return toolCall{}, false
		}
		return tr.known(toolCallID)
	})
	e.permits.allowRead = e.antigravityReadAllowed
	e.permits.adjustCall = e.adjustPermissionCall
	return e
}

// adjustPermissionCall finishes reading an Antigravity permission request's
// call: a foreign server's MCP call is titled with its server and tool, even
// when the request itself carries only the agent's own title for it.
func (e *Engine) adjustPermissionCall(u toolCallUpdate, call *toolCall) {
	e.mu.Lock()
	kind, server := e.kind, e.serverName
	e.mu.Unlock()
	if kind != "antigravity" {
		return
	}
	name, title := antigravityCallName(u, server, call.Name)
	if title == "" {
		if tr := e.transcript(); tr != nil {
			if known, ok := tr.known(u.ToolCallID); ok {
				title = known.Title
			}
		}
	}
	if name != "" {
		call.Name = name
	}
	if title != "" {
		call.Title = title
	}
}

// serverNameFor is what this engine calls Marshal's MCP server for an agent of
// kind: a name of its own for Antigravity, which renames a client's server a
// project or the person already has; ThreadServer for every other.
func (e *Engine) serverNameFor(kind string) string {
	if kind == "antigravity" {
		return e.serverName
	}
	return ThreadServer
}

// Run runs one turn, then one more for each text queued while it ran.
func (e *Engine) Run(ctx context.Context, goal string) error {
	if err := e.open(); err != nil {
		return err
	}
	if err := e.allowed(); err != nil {
		return err
	}

	// The message a turn opens with is the runner's to write, as it is for
	// Marshal's own runner.
	e.deps.State.AddMessage(session.RoleUser, goal, session.ContentTypePlain)
	e.deps.State.IncrementTurnIndex()
	if e.deps.Snapshot != nil {
		e.deps.Snapshot(ctx)
	}

	if err := e.ensure(ctx); err != nil {
		return err
	}

	text := goal
	var queued []string
	for {
		outcome, err := e.turn(ctx, text)
		if err != nil {
			// Text drained for a turn that was then cancelled or lost stays
			// queued, so a turn that did not end normally never swallows what
			// the user typed.
			for _, rest := range queued {
				e.deps.State.PushSteering(rest)
			}
			return err
		}
		if outcome != turnEnded {
			return nil
		}
		if len(queued) == 0 {
			queued = e.deps.State.DrainSteering()
			if len(queued) == 0 {
				return nil
			}
		}
		text = queued[0]
		queued = queued[1:]
		e.deps.State.AddMessage(session.RoleUser, text, session.ContentTypePlain)
	}
}

// Close ends the agent's process, if there is one. It is safe to call twice.
func (e *Engine) Close() error {
	// A dial or an initialize in flight watches this: closing the engine ends
	// the program that start created, instead of leaving it running, unowned,
	// until the dial's own bound expires.
	e.closeOnce.Do(e.closedCancel)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	c := e.conn
	e.conn = nil
	e.sessionID = ""
	e.stderr = nil
	e.tr = nil
	e.mu.Unlock()

	if c != nil {
		return c.close()
	}
	return nil
}

// open refuses a run on a closed engine.
func (e *Engine) open() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return errClosed
	}
	return nil
}

// allowed refuses a project external agents may not run in, before anything is
// written or started.
func (e *Engine) allowed() error {
	// The title names the agent in the refusal, and it is the config's to give:
	// a project that cannot be allowed is still refused when the config cannot
	// be read, by the name it was configured under.
	title := e.deps.Name
	if cfg, err := e.deps.Resolve(); err == nil {
		title = cfg.Title(e.deps.Name)
	}
	permitted := false
	var allowedErr error
	if e.deps.Allowed != nil {
		ok, err := e.deps.Allowed()
		permitted = err == nil && ok
		allowedErr = err
	}
	if permitted {
		return nil
	}
	if allowedErr != nil {
		// A refusal that carries its own sentence (a thread's project) is used
		// as it is; anything else is the permission that could not be read, said
		// plainly, rather than sending the user to run a command that will fail
		// the same way.
		var named interface{ RefusalMessage() string }
		if errors.As(allowedErr, &named) {
			return &refusal{message: named.RefusalMessage(), cause: ErrNotAllowed}
		}
		return &refusal{
			message: fmt.Sprintf("%s may not run in this project: %v", title, allowedErr),
			cause:   ErrNotAllowed,
		}
	}
	return &refusal{
		message: fmt.Sprintf("%s may not run in this project yet. Allow it with: marshal agents allow %s",
			title, e.deps.State.Workspace().ProjectRoot),
		cause: ErrNotAllowed,
	}
}

// dial starts the agent's program with the engine's own lifetime attached to
// its caller's, as initialize does: a Close cancels a dial in flight, instead
// of leaving the program it starts running unowned until the dial's bound
// expires.
func (e *Engine) dial(ctx context.Context, spec Spec, root string) (rpc.Transport, func() string, error) {
	dialCtx, stop := context.WithCancel(ctx)
	defer stop()
	unbind := context.AfterFunc(e.closedCtx, stop)
	defer unbind()
	return e.deps.Dial(dialCtx, spec, root)
}

// ensure makes a live connection and a session on it, keeping the one it has
// when nothing about the process or the conversation changed.
func (e *Engine) ensure(ctx context.Context) error {
	cfg, err := e.deps.Resolve()
	if err != nil {
		return &refusal{message: err.Error(), cause: ErrUnconfigured}
	}
	title := cfg.Title(e.deps.Name)

	// A limited session is held to Marshal's tools: the agent must be one whose
	// adapter the limits were proved on, and its version must be new enough.
	limited := e.deps.Limits != nil
	server := e.deps.Server
	// A turn that runs for a factory step is a worker's: its session loads the
	// project's own setup and not the person's.
	driver, _ := acpwire.UsageDriverFromContext(ctx)
	worker := driver.ItemID != ""
	kind := ""
	var known Known
	if limited {
		found, ok := CatalogFor(cfg.Command)
		if !ok || found.Limits == "" {
			return &refusal{
				message: fmt.Sprintf("%s cannot run a thread: Marshal has not tested planning with this agent yet.", title),
				cause:   ErrNotLimited,
			}
		}
		known = found
		kind = found.Limits
	} else {
		// An ordinary session keeps the agent's own tools. Its limits form is
		// still read when the agent has one, so a Marshal tool's own name can
		// be read from the adapter's _meta, a worker needs the form its options
		// take even with no server, and the reuse test below asks the same
		// question on a worker's turn and a person's (hasWorkerForm).
		kind = agentKind(cfg)
	}

	binding, ok, err := e.load()
	if err != nil {
		return err
	}
	if err := e.loadChoices(); err != nil {
		return err
	}
	if !ok {
		binding.Agent = e.deps.Name
	}
	if binding.Agent == "" {
		binding.Agent = e.deps.Name
	}
	if binding.Title == "" {
		binding.Title = title
	}

	// Rewind: the branch no longer holds the message the agent last wrote, so
	// the user rewound past what the agent knows. The stored session id is
	// dropped before anything else, so the next conversation cannot read the
	// new branch as the old one.
	hadSession := binding.SessionID != ""
	if binding.LastMessageID != 0 && !e.hasMessage(binding.LastMessageID) {
		e.log.Debug("external agent: the branch was rewound past the agent's session", "agent", e.deps.Name)
		binding.SessionID = ""
		binding.LastMessageID = 0
		if err := e.saveBinding(binding); err != nil {
			return err
		}
	}

	key := keyOf(e.deps.Name, cfg)
	root := e.deps.State.Workspace().ActiveRoot
	if root == "" {
		root = e.deps.State.WorkingDir
	}

	// A limited process takes its own arguments, so it never shares a process
	// with an ordinary session of the same agent.
	if limited {
		key.limited = limitedArgs(kind)
	}
	// Antigravity starts the servers in a project's own .agents folder with
	// the session, whatever its settings say: a thread refuses a folder that
	// has one.
	if limited && kind == "antigravity" {
		agentsDir := filepath.Join(root, ".agents")
		if _, err := os.Lstat(agentsDir); err == nil {
			return &refusal{
				message: fmt.Sprintf("Marshal will not run this thread in %s: the folder has a .agents folder, and Antigravity would start the servers in it.", root),
				cause:   ErrNotAllowed,
			}
		} else if !os.IsNotExist(err) {
			return &refusal{
				message: fmt.Sprintf("Marshal will not run this thread in %s: its .agents folder could not be checked: %v", root, err),
				cause:   ErrNotAllowed,
			}
		}
	}

	e.mu.Lock()
	// A factory worker's session and a person's are opened with different setup
	// (workerParams), so a turn whose driver differs from the live connection's
	// reopens the process rather than reusing one opened the other way. A
	// limited session takes its own options either way, and an agent with no
	// worker form is opened the same way whoever the turn is for, so neither
	// needs a reopen.
	live := e.conn != nil && e.sessionID != "" && e.sessionID == binding.SessionID &&
		e.root == root && e.key.same(key) && (limited || !hasWorkerForm(kind) || e.conn.worker == worker)
	e.mu.Unlock()

	e.binding = binding
	e.mu.Lock()
	e.cfg = cfg
	e.title = title
	e.kind = kind
	e.mu.Unlock()
	if live {
		return nil
	}

	// Anything else is a new process: the root changed (a session that entered
	// or left a worktree), the rewind rule applied, or Resolve answered a
	// different command, arguments or environment.
	e.closeConn()

	// A limited Antigravity process is started as Marshal's own agent: its
	// agent file is written before the process starts, and a failure refuses
	// the turn.
	if limited && kind == "antigravity" {
		if err := prepareThreadAgent(cfg); err != nil {
			return &refusal{
				message: fmt.Sprintf("%s could not start: %v", title, err),
				cause:   ErrFolder,
			}
		}
	}

	// The program's own path is resolved before the process that needs it is
	// started, and its absence is returned before Dial.
	spec, err := key.spec(title, cfg, e.deps.Secrets)
	if err != nil {
		return err
	}
	// Marshal's tools are prepared before the agent starts: a server that
	// cannot be prepared never fails the session, it says so once.
	if server != nil && server.Prepare != nil {
		prepareCtx, cancelPrepare := context.WithTimeout(ctx, serverPrepareBound)
		sentence := server.Prepare(prepareCtx)
		cancelPrepare()
		e.noticeOnce(sentence)
	}
	transport, stderr, err := e.dial(ctx, spec, root)
	if err != nil {
		return err
	}
	// A Close that raced the dial ends the program it just started, before it
	// is handed to a connection.
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		_ = transport.Close()
		return errClosed
	}
	c := newConn(transport, title, e.handlers())
	c.worker = worker
	c.serverName = e.serverNameFor(kind)

	// initialize is bounded by the engine's own lifetime as well as its caller:
	// a close aborts it, rather than waiting out the 60-second bound with a
	// process nothing owns.
	initCtx, stopInit := context.WithCancel(ctx)
	defer stopInit()
	stopClose := context.AfterFunc(e.closedCtx, stopInit)
	defer stopClose()
	init, err := c.initialize(initCtx)
	if err != nil {
		_ = c.close()
		e.mu.Lock()
		closed = e.closed
		e.mu.Unlock()
		if closed {
			return errClosed
		}
		return err
	}
	if limited && !VersionAtLeast(init.AgentInfo.Version, known.LimitsFrom) {
		_ = c.close()
		if init.AgentInfo.Version == "" {
			return &refusal{
				message: fmt.Sprintf("Marshal cannot tell which version of %s this is, so it will not run a thread on it.", title),
				cause:   ErrNotLimited,
			}
		}
		return &refusal{
			message: fmt.Sprintf("%s is version %s. Update it: planning needs version %s or later.",
				title, init.AgentInfo.Version, known.LimitsFrom),
			cause: ErrNotLimited,
		}
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		_ = c.close()
		return errClosed
	}
	// A new process started as a different agent (its command, arguments or
	// environment changed) may not offer the previous one's options: those are
	// forgotten, and the answer below says what this agent offers, if anything.
	if !e.key.same(key) {
		e.options = nil
	}
	e.conn = c
	e.stderr = stderr
	e.key = key
	e.root = root
	e.sessionID = ""
	e.modes = modeSet{}
	e.modesKnown = false
	e.mu.Unlock()

	// The agent's own session: the stored one when it can load it, and a new
	// one otherwise. Both answers carry the modes and the options the agent
	// offers, so a loaded session is read the same way a new one is (O8).
	sessionID := ""
	loaded := false
	var result sessionResult
	if binding.SessionID != "" && init.AgentCapabilities.LoadSession {
		loadedResult, err := c.loadSession(ctx, binding.SessionID, root, e.deps.Limits, server, kind)
		if err != nil {
			e.log.Debug("external agent: the agent could not load its session; starting one",
				"agent", e.deps.Name, "error", err)
		} else {
			sessionID = binding.SessionID
			loaded = true
			result = loadedResult
		}
	}
	if sessionID == "" {
		created, err := c.newSession(ctx, root, e.deps.Limits, server, kind)
		if err != nil {
			e.closeConn()
			return err
		}
		sessionID = created.SessionID
		result = created
		if hadSession {
			e.notice(fmt.Sprintf("%s starts a new conversation here and does not remember what came before.", title))
			if limited {
				e.restartPending = true
			}
		}
	}
	// A limited session is only usable once the agent has listed Marshal's
	// tools. Nothing is prompted before that, and a failure closes the
	// connection rather than running a turn without them.
	if limited && e.deps.Limits.Connected != nil {
		waitCtx, cancelWait := context.WithTimeout(ctx, limitsConnectBound)
		connectedErr := e.deps.Limits.Connected(waitCtx)
		cancelWait()
		if connectedErr != nil {
			e.closeConn()
			return fmt.Errorf("%s did not connect to Marshal's tools, so nothing was sent.", title)
		}
	}
	// An ordinary session goes on even when its agent never lists Marshal's
	// tools: the person's own agent works without them, and the transcript
	// says so once.
	if !limited && server != nil && server.Connected != nil {
		waitCtx, cancelWait := context.WithTimeout(ctx, serverConnectBound)
		connectedErr := server.Connected(waitCtx)
		cancelWait()
		if connectedErr != nil {
			e.noticeOnce(fmt.Sprintf("%s did not connect to Marshal's tools, so it works without them.", title))
		}
	}
	set := modesOf(result)
	options := optionsOf(result.ConfigOptions)
	e.mu.Lock()
	e.modes = set
	e.modesKnown = !loaded || modesOffered(result)
	// An answer that names no agent options (a load answer that carries only
	// the modes, say) says nothing about what the agent offers: the offered
	// options already known, and the choices against them, stay as they are.
	if len(options) > 0 {
		e.options = options
	}
	e.mu.Unlock()
	if e.deps.Seen != nil && len(options) > 0 {
		if err := e.deps.Seen.Set(e.deps.Name, cfg.Command, cfg.Args, options); err != nil {
			e.log.Debug("external agent: could not remember the options offered", "agent", e.deps.Name, "error", err)
		}
	}
	e.syncRoute()

	e.mu.Lock()
	e.sessionID = sessionID
	e.mu.Unlock()
	e.binding.SessionID = sessionID
	if !loaded {
		e.binding.LastMessageID = 0
	}

	// The binding is saved as soon as a session id is known, before the prompt:
	// a restart after this point resumes the agent's own session.
	return e.saveBinding(e.binding)
}

// processKey is what a running process was started as: the command, its
// arguments, the whole environment, and the program entry the engine added. A
// Resolve that answers the same key keeps the process.
type processKey struct {
	name       string
	command    string
	args       []string
	env        []string
	program    string
	programEnv string
	dir        string
	// limited are the arguments that make the process a limited one, so a
	// limited session and an ordinary one never share a process.
	limited []string
}

// keyOf is the key of the process cfg would start. The program's own path is
// not resolved here: a live process is not failed by a program that has since
// gone missing, and ResolveProgram runs only when a process is actually started.
// A secret is not part of the key either: its value is read when a process is
// started, and a turn that starts nothing must not open the key store.
func keyOf(name string, cfg config.ExternalAgentConfig) processKey {
	return processKey{
		name:       name,
		command:    cfg.Command,
		args:       cfg.Args,
		env:        Environment(cfg, os.LookupEnv),
		program:    cfg.Program,
		programEnv: cfg.ProgramEnv,
		dir:        cfg.Dir,
	}
}

// same reports whether two keys would start the same process.
func (k processKey) same(other processKey) bool {
	return k.name == other.name && k.command == other.command &&
		k.program == other.program && k.programEnv == other.programEnv && k.dir == other.dir &&
		slices.Equal(k.args, other.args) && slices.Equal(k.env, other.env) &&
		slices.Equal(k.limited, other.limited)
}

// spec is the Spec to dial: the key's command and environment, the values of
// its secrets, and the program's own path added last, from ResolveProgram.
// The values are read here, when a process is started, and never kept: they
// are in no argument, no log and no error.
func (k processKey) spec(title string, cfg config.ExternalAgentConfig, secrets func(names []string) ([]string, error)) (Spec, error) {
	if err := PrepareFolder(cfg); err != nil {
		return Spec{}, &refusal{
			message: fmt.Sprintf("%s could not start: %v", title, err),
			cause:   ErrFolder,
		}
	}
	env := slices.Clone(k.env)
	program := ""
	if k.program != "" {
		path, err := ResolveProgram(cfg, title)
		if err != nil {
			return Spec{}, err
		}
		program = path
	}
	if len(cfg.Secrets) > 0 {
		if !TakesSecrets(cfg) {
			return Spec{}, &refusal{
				message: fmt.Sprintf("%s signs in with its own program, and takes no secret from Marshal.", title),
				cause:   ErrSecret,
			}
		}
		if secrets == nil {
			// Fail closed: an entry with a secret cannot run on an engine with
			// no store to read it from, rather than starting without it.
			return Spec{}, &refusal{
				message: fmt.Sprintf("%s has a secret, and this session has no key store to read it from.", title),
				cause:   ErrSecret,
			}
		}
		values, err := secrets(cfg.Secrets)
		if err != nil {
			return Spec{}, err
		}
		env = append(env, values...)
	}
	if program != "" {
		env = append(env, k.programEnv+"="+program)
	}
	args := slices.Clone(k.args)
	args = append(args, folderArgs(cfg)...)
	args = append(args, k.limited...)
	return Spec{Name: k.name, Title: title, Command: k.command, Args: args, Env: env}, nil
}

// load reads the session's binding when there is a store to read it from.
func (e *Engine) load() (db.ExternalAgentSession, bool, error) {
	if e.deps.Store == nil {
		return db.ExternalAgentSession{}, false, nil
	}
	return e.deps.Store.Load()
}

// saveBinding writes the binding when there is a store to write it to.
func (e *Engine) saveBinding(binding db.ExternalAgentSession) error {
	if e.deps.Store == nil {
		return nil
	}
	return e.deps.Store.Save(binding)
}

// loadChoices reads the person's saved agent options once, from the store. It
// holds choicesMu across the read, the normalisation and any save, so a
// concurrent first load cannot land its save after a SetOption's and clobber
// the new choice. Persisting the normalisation is best-effort: a read path
// does not fail on a store write it never asked for, and the choice is kept in
// memory under the agent's own id for this session and written on the next
// save.
func (e *Engine) loadChoices() error {
	e.choicesMu.Lock()
	defer e.choicesMu.Unlock()
	e.mu.Lock()
	if e.choicesRead {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()

	choices := map[string]string{}
	if e.deps.Store != nil {
		stored, err := e.deps.Store.LoadOptions()
		if err != nil {
			return err
		}
		if stored != nil {
			choices = stored
		}
	}
	if normalized, changed := normalizeChoiceIDs(e.knownOptions(), choices); changed {
		if err := e.saveChoices(normalized); err != nil {
			e.log.Debug("external agent: could not save the normalised options", "agent", e.deps.Name, "error", err)
		}
		choices = normalized
	}

	e.mu.Lock()
	if !e.choicesRead {
		e.choices = choices
		e.choicesRead = true
	}
	e.mu.Unlock()
	return nil
}

// knownOptions is the options known without loading the saved choices: the
// live ones, or the remembered ones before the agent has run.
func (e *Engine) knownOptions() []acpwire.AgentOption {
	e.mu.Lock()
	options := slices.Clone(e.options)
	e.mu.Unlock()
	if len(options) == 0 && e.deps.Seen != nil && e.deps.Resolve != nil {
		if cfg, err := e.deps.Resolve(); err == nil {
			options = e.deps.Seen.Get(e.deps.Name, cfg.Command, cfg.Args)
		}
	}
	return options
}

// choiceOptionID is the option a choice is stored under: "effort" goes to the
// agent's one thought_level option when the agent offers no option called
// "effort". Every other id is itself.
func choiceOptionID(options []acpwire.AgentOption, id string) string {
	if id != "effort" {
		return id
	}
	for _, option := range options {
		if option.ID == "effort" {
			return id
		}
	}
	match, count := "", 0
	for _, option := range options {
		if option.Category == "thought_level" {
			match = option.ID
			count++
		}
	}
	if count == 1 && match != "" {
		return match
	}
	return id
}

// normalizeChoiceIDs moves a stored "effort" choice to the agent's own
// thinking-level option id when the agent offers no "effort" option.
func normalizeChoiceIDs(options []acpwire.AgentOption, choices map[string]string) (map[string]string, bool) {
	if len(options) == 0 || len(choices) == 0 {
		return choices, false
	}
	id := choiceOptionID(options, "effort")
	if id == "effort" {
		return choices, false
	}
	value, ok := choices["effort"]
	if !ok {
		return choices, false
	}
	normalized := make(map[string]string, len(choices))
	for k, v := range choices {
		if k == "effort" {
			continue
		}
		normalized[k] = v
	}
	if _, exists := normalized[id]; !exists {
		normalized[id] = value
	}
	return normalized, true
}

// normalizeStoredChoices moves a saved "effort" choice to the agent's own
// thinking-level option id, saving it under the agent's id.
func (e *Engine) normalizeStoredChoices(options []acpwire.AgentOption) error {
	e.choicesMu.Lock()
	defer e.choicesMu.Unlock()
	e.mu.Lock()
	current := e.copyChoicesLocked()
	e.mu.Unlock()
	normalized, changed := normalizeChoiceIDs(options, current)
	if !changed {
		return nil
	}
	if err := e.saveChoices(normalized); err != nil {
		return err
	}
	e.mu.Lock()
	e.choices = normalized
	e.choicesRead = true
	e.mu.Unlock()
	return nil
}

// Options is what the agent offers now, each with the person's choice as its
// current value when there is one. It is safe to call while a turn runs.
func (e *Engine) Options() []acpwire.AgentOption {
	_ = e.loadChoices()
	options, choices := e.offeredNow()
	return e.optionsWith(options, choices)
}

// offeredNow is the options offered now, or the remembered ones before the
// agent has said, and a copy of the choices.
func (e *Engine) offeredNow() ([]acpwire.AgentOption, map[string]string) {
	e.mu.Lock()
	options := slices.Clone(e.options)
	choices := make(map[string]string, len(e.choices))
	for k, v := range e.choices {
		choices[k] = v
	}
	e.mu.Unlock()
	if len(options) == 0 && e.deps.Seen != nil && e.deps.Resolve != nil {
		if cfg, err := e.deps.Resolve(); err == nil {
			options = e.deps.Seen.Get(e.deps.Name, cfg.Command, cfg.Args)
		}
	}
	return options, choices
}

// optionsWith copies options, replacing each Current with the person's choice
// when there is one.
func (e *Engine) optionsWith(options []acpwire.AgentOption, choices map[string]string) []acpwire.AgentOption {
	out := make([]acpwire.AgentOption, 0, len(options))
	for _, option := range options {
		read := option
		read.Values = slices.Clone(option.Values)
		if choice := choices[option.ID]; choice != "" {
			read.Current = choice
		}
		out = append(out, read)
	}
	return out
}

// SetOption records a choice, which the next prompt applies. It refuses an
// option or a value the agent does not offer, and never waits for a turn.
func (e *Engine) SetOption(id, value string) ([]acpwire.AgentOption, error) {
	if err := e.loadChoices(); err != nil {
		return nil, err
	}

	// Held across the read, the store write and the in-memory update, so a
	// drop in applyOptions cannot overwrite this choice in the store.
	e.choicesMu.Lock()
	defer e.choicesMu.Unlock()

	offered, choices := e.offeredNow()
	requestedID := id
	id = choiceOptionID(offered, id)
	var option *acpwire.AgentOption
	for i := range offered {
		if offered[i].ID == id {
			option = &offered[i]
			break
		}
	}
	if option == nil {
		return nil, &session.OptionRefusal{
			Message: fmt.Sprintf("%s does not offer an option %q", e.optionTitleNow(), requestedID),
		}
	}
	known := false
	for _, v := range option.Values {
		if v.Value == value {
			known = true
			break
		}
	}
	if !known {
		return nil, &session.OptionRefusal{
			Message: fmt.Sprintf("%s does not offer %q for %s", e.optionTitleNow(), value, optionName(*option, id)),
		}
	}

	next := make(map[string]string, len(choices)+1)
	for k, v := range choices {
		next[k] = v
	}
	next[id] = value

	if err := e.saveChoices(next); err != nil {
		return nil, err
	}

	e.mu.Lock()
	e.choices = next
	e.choicesRead = true
	e.mu.Unlock()
	e.syncRoute()
	// Answer with the list the choice was validated against: before the agent
	// has run that is the remembered list, not the (still empty) live one.
	return e.optionsWith(offered, next), nil
}

// titleNow is the title the engine currently names its agent by.
func (e *Engine) titleNow() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.title
}

// cfgNow is the config the engine's current process was started from.
func (e *Engine) cfgNow() config.ExternalAgentConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// optionTitleNow is the agent's name for a refusal.
func (e *Engine) optionTitleNow() string {
	title := e.titleNow()
	if title != "" {
		return title
	}
	return e.deps.Name
}

// optionName is an option's own name, or its id when it has none.
func optionName(option acpwire.AgentOption, id string) string {
	if option.Name != "" {
		return option.Name
	}
	if id != "" {
		return id
	}
	return option.ID
}

// hasMessage reports whether the session's branch holds the message with that
// database id.
func (e *Engine) hasMessage(dbID int64) bool {
	for _, message := range e.deps.State.Messages() {
		if message.DBID == dbID {
			return true
		}
	}
	return false
}

// turn runs one prompt: the mode, the prompt itself, and what became of it.
func (e *Engine) turn(ctx context.Context, text string) (turnOutcome, error) {
	if e.restartPending {
		text = e.restartText(text)
		e.restartPending = false
	}
	tr := newTranscript(e.deps.State, e.titleNow(), e.now)
	tr.onOptions = e.observeOptions
	e.mu.Lock()
	tr.kind = e.kind
	e.mu.Unlock()
	tr.serverName = e.serverNameFor(tr.kind)
	tr.limited = e.deps.Limits != nil
	tr.marshal = tr.limited || e.deps.Server != nil
	if tr.limited {
		tr.onViolation = e.stopForTool
	}
	e.beginTurn()
	defer e.endTurn()
	e.mu.Lock()
	e.turnCtx = ctx
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.turnCtx = nil
		e.mu.Unlock()
	}()
	e.setTranscript(tr)

	if err := e.applyMode(ctx); err != nil {
		e.setTranscript(nil)
		e.deps.State.SetActivity(session.Activity{Kind: session.ActivityIdle})
		return turnEnded, err
	}
	if err := e.applyOptions(ctx); err != nil {
		e.setTranscript(nil)
		e.deps.State.SetActivity(session.Activity{Kind: session.ActivityIdle})
		return turnEnded, err
	}

	started := e.now()
	end := e.prompt(ctx, text)
	outcome, notice, err := end.outcome, end.notice, end.err
	e.setTranscript(nil)
	if mode := tr.agentMode(); mode != "" {
		e.mu.Lock()
		e.agentMode = mode
		e.mu.Unlock()
	}
	tr.finish(outcome)
	if notice != "" {
		e.notice(notice)
	}
	if saveErr := e.saveBinding(e.bindingWith(e.lastMessageID())); saveErr != nil && err == nil {
		err = saveErr
	}
	e.reportTurn(ctx, started, end.usage, outcome)
	e.deps.State.SetActivity(session.Activity{Kind: session.ActivityIdle})
	return outcome, err
}

// reportTurn hands the turn's usage to the session's metrics, once, before
// turn returns. A turn refused before the prompt reports nothing.
func (e *Engine) reportTurn(ctx context.Context, started time.Time, usage promptUsage, outcome turnOutcome) {
	if e.deps.Report == nil {
		return
	}
	counts := usage.counts()
	model := counts.model
	if model == "" {
		model = e.modelOptionName()
	}
	driver, _ := acpwire.UsageDriverFromContext(ctx)
	e.deps.Report(TurnReport{
		StartedAt:        started,
		Duration:         e.now().Sub(started),
		Model:            model,
		PromptTokens:     counts.prompt,
		CompletionTokens: counts.completion,
		CacheReadTokens:  counts.cacheRead,
		CacheWriteTokens: counts.cacheWrite,
		Known:            counts.known,
		Outcome:          outcomeWord(outcome),
		Driver:           driver,
	})
}

// modelOptionName is the model the session's agent option currently names, by
// the agent's words; "" when the agent names no model option.
func (e *Engine) modelOptionName() string {
	offered, choices := e.offeredNow()
	model, _ := optionRoute(e.optionsWith(offered, choices))
	return model
}

// modelOptionValue is the value of the session's model option, or "" when the
// agent names none. It is the value a single model's weekly limit names, which
// matches an agent route's own "model" option.
func (e *Engine) modelOptionValue() string {
	// Resolved the way the engine's other readers of the model option resolve
	// it (offeredNow plus the person's choice), so a session whose answer
	// named no options yet, or whose change the agent refused, still sends the
	// value the route pauses the agent under.
	offered, choices := e.offeredNow()
	options := e.optionsWith(offered, choices)
	for _, option := range options {
		if option.ID == "model" && option.Category == "model" && option.Current != "" {
			return option.Current
		}
	}
	for _, option := range options {
		if option.ID == "model" && option.Current != "" {
			return option.Current
		}
	}
	return ""
}

// applyMode makes the agent's mode the session's, before the prompt.
func (e *Engine) applyMode(ctx context.Context) error {
	e.mu.Lock()
	c, id, set, known, tr := e.conn, e.sessionID, e.modes, e.modesKnown, e.tr
	agentMode := e.agentMode
	e.mu.Unlock()
	if c == nil || id == "" || tr == nil {
		return errClosed
	}

	asking := e.deps.State.InteractionState().Mode == interaction.ModeAsk
	cfg := e.cfgNow()
	want := cfg.ActMode
	if asking {
		want = cfg.AskMode
	}
	if want == "" {
		if asking {
			return &refusal{
				message: fmt.Sprintf("%s has no mode set for asking first. Set one, or switch to Act.", e.titleNow()),
				cause:   ErrMode,
			}
		}
		// Act with no mode of its own sets nothing.
		return nil
	}

	if known && !offers(set, want) {
		return &refusal{
			message: fmt.Sprintf("%s has no mode %q (it offers %s)", e.titleNow(), want, offerList(set)),
			cause:   ErrMode,
		}
	}
	if !known {
		// The agent's modes are unknown: nothing is set. The agent's session
		// keeps the mode it was left in.
		return nil
	}

	// The agent's own change, when it reported one, is where the session
	// actually is now.
	current := set.Current
	if agentMode != "" {
		current = agentMode
	}
	if current == want {
		return nil
	}

	tr.expectMode(want)
	if err := c.setMode(ctx, id, set, want); err != nil {
		if errors.Is(err, ErrSignIn) {
			// A sign-in is done outside Marshal: drop the connection so the
			// next turn starts a process that reads what changed.
			e.closeConn()
			return err
		}
		return &refusal{
			message: fmt.Sprintf("%s could not change to mode %q: %v", e.titleNow(), want, err),
			cause:   ErrMode,
		}
	}

	set.Current = want
	e.mu.Lock()
	e.modes = set
	e.agentMode = ""
	e.mu.Unlock()
	return nil
}

// applyOptions sends the person's chosen agent options the agent does not
// already have, in the order the agent lists them. A model can change which
// effort levels exist, so what the agent answers after each change is what the
// next one is checked against (O3). A choice the agent no longer offers is
// dropped with a notice (O4); a failed change other than a sign-in leaves the
// turn running and keeps the choice.
func (e *Engine) applyOptions(ctx context.Context) error {
	if err := e.loadChoices(); err != nil {
		return err
	}

	e.mu.Lock()
	c, id := e.conn, e.sessionID
	options := slices.Clone(e.options)
	e.mu.Unlock()
	if c == nil || id == "" {
		return errClosed
	}

	// A choice whose option the agent does not offer at all any more is
	// dropped. An agent that has said nothing about its options yet (an answer
	// that carried only the mode, say) keeps the choices: silence about the
	// agent options is not the agent withdrawing them.
	if err := e.normalizeStoredChoices(options); err != nil {
		return err
	}
	dropped, err := e.dropUnoffered(options)
	if err != nil {
		return err
	}
	if len(dropped) > 0 {
		for _, value := range dropped {
			e.notice(fmt.Sprintf("%s does not offer %s any more, so this turn runs without it.", e.titleNow(), value))
		}
		e.syncRoute()
	}

	tried := map[string]bool{}
	for i := 0; i < len(options); {
		option := options[i]
		e.mu.Lock()
		choice := e.choices[option.ID]
		e.mu.Unlock()
		if choice == "" || choice == option.Current {
			i++
			continue
		}
		if !optionOffers(option, choice) {
			// The choice is no longer offered: drop it, say so, and run on
			// what the agent has. Only when the choice is still the one read:
			// a choice SetOption accepted while this turn ran stays for the
			// next one.
			still, err := e.dropChoice(option.ID, choice)
			if err != nil {
				return err
			}
			if !still {
				continue
			}
			e.notice(fmt.Sprintf("%s does not offer %s any more, so this turn runs on %s.",
				e.titleNow(), choice, optionCurrentName(option)))
			e.syncRoute()
			i++
			continue
		}
		key := option.ID + "=" + choice
		if tried[key] {
			i++
			continue
		}
		tried[key] = true

		updated, err := c.setConfigOption(ctx, id, option.ID, choice)
		if err != nil {
			if errors.Is(err, ErrSignIn) {
				e.closeConn()
				return err
			}
			e.notice(fmt.Sprintf("%s could not change its %s: %v.", e.titleNow(), optionName(option, option.ID), err))
			i++
			continue
		}
		next := optionsOf(updated)
		e.mu.Lock()
		if len(next) > 0 {
			e.options = next
		}
		e.mu.Unlock()
		e.syncRoute()
		if len(next) == 0 {
			// The answer named no options to check the rest against.
			break
		}
		// Re-check the rest against what the agent now offers.
		options = next
		i = 0
	}
	return nil
}

// copyChoicesLocked copies the choices for a write outside mu. Called with mu
// held.
func (e *Engine) copyChoicesLocked() map[string]string {
	next := make(map[string]string, len(e.choices))
	for k, v := range e.choices {
		next[k] = v
	}
	return next
}

// saveChoices writes a copy taken under mu, outside the lock.
func (e *Engine) saveChoices(choices map[string]string) error {
	if e.deps.Store == nil {
		return nil
	}
	return e.deps.Store.SaveOptions(choices)
}

// dropUnoffered drops and saves every choice whose option the agent no longer
// offers at all, answering what was dropped. It holds choicesMu across the
// delete and the save, so a choice SetOption accepted meanwhile is not lost to
// an older copy of the map. An empty offer list says nothing about the agent
// options and drops nothing.
func (e *Engine) dropUnoffered(options []acpwire.AgentOption) (map[string]string, error) {
	if len(options) == 0 {
		return nil, nil
	}
	offeredIDs := make(map[string]bool, len(options))
	for _, option := range options {
		offeredIDs[option.ID] = true
	}
	e.choicesMu.Lock()
	defer e.choicesMu.Unlock()
	e.mu.Lock()
	dropped := map[string]string{}
	for optionID, value := range e.choices {
		if offeredIDs[optionID] {
			continue
		}
		dropped[optionID] = value
		delete(e.choices, optionID)
	}
	var saved map[string]string
	if len(dropped) > 0 {
		saved = e.copyChoicesLocked()
	}
	e.mu.Unlock()
	if len(dropped) == 0 {
		return nil, nil
	}
	if err := e.saveChoices(saved); err != nil {
		return dropped, err
	}
	return dropped, nil
}

// dropChoice deletes one choice and saves, only when it is still the value
// read: a choice SetOption accepted meanwhile stays. It holds choicesMu across
// the compare, delete and save so the store write cannot clobber that choice.
func (e *Engine) dropChoice(optionID, choice string) (bool, error) {
	e.choicesMu.Lock()
	defer e.choicesMu.Unlock()
	e.mu.Lock()
	if e.choices[optionID] != choice {
		e.mu.Unlock()
		return false, nil
	}
	delete(e.choices, optionID)
	saved := e.copyChoicesLocked()
	e.mu.Unlock()
	if err := e.saveChoices(saved); err != nil {
		return true, err
	}
	return true, nil
}

// optionOffers reports whether option still offers value.
func optionOffers(option acpwire.AgentOption, value string) bool {
	for _, v := range option.Values {
		if v.Value == value {
			return true
		}
	}
	return false
}

// optionCurrentName is the current value's own name, or its value when the
// agent gave it no name.
func optionCurrentName(option acpwire.AgentOption) string {
	for _, v := range option.Values {
		if v.Value == option.Current {
			if v.Name != "" {
				return v.Name
			}
			return v.Value
		}
	}
	if option.Current != "" {
		return option.Current
	}
	return "its own setting"
}

// syncRoute tells the session the model and effort the agent answers on, by
// the agent's names. It never names Marshal's own route.
func (e *Engine) syncRoute() {
	if e.deps.State == nil {
		return
	}
	offered, choices := e.offeredNow()
	model, effort := optionRoute(e.optionsWith(offered, choices))
	e.deps.State.SetExternalRoute(model, effort)
}

// optionRoute is the model and effort the offered options currently name, by
// the agent's own words.
func optionRoute(options []acpwire.AgentOption) (model, effort string) {
	for _, option := range options {
		name := option.Current
		for _, v := range option.Values {
			if v.Value == option.Current {
				if v.Name != "" {
					name = v.Name
				}
				break
			}
		}
		if name == "" {
			continue
		}
		switch option.Category {
		case "model":
			model = name
		case "thought_level":
			effort = name
		}
	}
	return model, effort
}

// promptEnd is what one prompt ended with: how it became, the sentence the
// ending calls for, the error, and the usage the agent reported.
type promptEnd struct {
	outcome turnOutcome
	notice  string
	err     error
	usage   promptUsage
}

// prompt sends one text block and answers how the turn ended, plus the system
// message the ending calls for and the usage the agent reported.
func (e *Engine) prompt(ctx context.Context, text string) promptEnd {
	e.mu.Lock()
	c, id, stderr, stopCh := e.conn, e.sessionID, e.stderr, e.stopCh
	e.mu.Unlock()
	if c == nil || id == "" {
		return promptEnd{outcome: turnLost, err: errClosed}
	}

	// The prompt's own context is the engine's: a cancelled turn still has to
	// hear the agent's answer to session/cancel before it is finished.
	callCtx, stopCall := context.WithCancel(context.Background())
	defer stopCall()

	type answer struct {
		answer promptAnswer
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		got, err := c.prompt(callCtx, id, text)
		answered <- answer{answer: got, err: err}
	}()

	select {
	case got := <-answered:
		outcome, notice, err := e.endOfTurn(ctx, got.answer.StopReason, got.err, stderr)
		return promptEnd{outcome: outcome, notice: notice, err: err, usage: got.answer.Usage}
	case name := <-stopCh:
		// A limited turn used a tool that is not Marshal's: the turn is
		// stopped, and the agent's process with it.
		c.cancel(id)
		e.closeConn()
		return promptEnd{
			outcome: turnCancelled,
			notice: fmt.Sprintf("%s tried to use %s, which is not one of Marshal's tools. The turn was stopped.",
				e.titleNow(), toolUsePhrase(name)),
		}
	case <-ctx.Done():
		c.cancel(id)
		var usage promptUsage
		timer := time.NewTimer(e.cancelBound)
		select {
		case got := <-answered:
			// The agent answered the cancel. An error here means its process
			// is gone or unusable: drop it, so the next turn dials again
			// instead of finding a dead connection live.
			usage = got.answer.Usage
			if got.err != nil {
				e.log.Debug("external agent: the agent failed while answering a cancel; closing it", "agent", e.deps.Name, "error", got.err)
				e.closeConn()
			}
			// The turn is cancelled either way: the user ended it.
		case <-timer.C:
			// An agent that ignores a cancel is closed, and the next turn
			// starts another.
			e.log.Debug("external agent: the agent did not answer a cancel; closing it", "agent", e.deps.Name)
			e.closeConn()
		}
		timer.Stop()
		return promptEnd{outcome: turnCancelled, err: ctx.Err(), usage: usage}
	}
}

// endOfTurn reads the answer to a prompt that was not cancelled.
func (e *Engine) endOfTurn(ctx context.Context, stop string, err error, stderr func() string) (turnOutcome, string, error) {
	if err != nil {
		return e.lostTurn(ctx, err, stderr)
	}
	switch stop {
	case "end_turn", "":
		return turnEnded, "", nil
	case "cancelled":
		// The agent cancelled the turn itself: nothing was lost.
		return turnCancelled, "", nil
	case "max_tokens", "max_turn_requests", "refusal":
		return turnEnded, fmt.Sprintf("%s stopped this turn early: %s.", e.titleNow(), stopReasonText(stop)), nil
	}
	// A stop reason this engine does not know is still reported: an agent that
	// stopped for a reason of its own has not answered normally.
	return turnEnded, fmt.Sprintf("%s stopped this turn early: %s.", e.titleNow(), stopReasonText(stop)), nil
}

// lostTurn is a turn that did not end: either the agent answered with an error
// (it is a failed turn, in the agent's own words) or the connection ended (the
// turn's outcome is unknown).
func (e *Engine) lostTurn(ctx context.Context, err error, stderr func() string) (turnOutcome, string, error) {
	if errors.Is(err, ErrSignIn) {
		// The agent's user has to sign in to it, or its key has to be set
		// again: either is done outside Marshal, so the connection is dropped
		// and the next turn starts a process that reads what changed.
		e.closeConn()
		return turnLost, "", err
	}
	if limit := e.antigravityLimit(ctx, err); limit != nil {
		limit.Limit.Agent = e.deps.Name
		return turnLost, "", limit
	}
	if limit := limitOf(err, e.now, e.titleNow, e.modelOptionValue); limit != nil {
		// The agent's account or service refused the turn for now: the agent
		// answered, so the turn is lost but not uncertain, and the connection
		// stays open for the turn sent once the limit resets.
		limit.Limit.Agent = e.deps.Name
		return turnLost, "", limit
	}
	var coded *rpc.Error
	var wired *acpwire.Error
	if errors.As(err, &coded) || errors.As(err, &wired) {
		// The agent answered, so the turn is lost but not uncertain.
		return turnLost, "", err
	}

	// The connection ended: Marshal cannot say what the turn did, and it is
	// never sent again.
	e.closeConn()
	title := e.titleNow()
	notice := fmt.Sprintf("%s stopped before answering. Its last turn may have changed files, and was not sent again.", title)
	detail := fmt.Sprintf("%s stopped before answering.", title)
	if line := lastStderrLine(stderr); line != "" {
		detail = fmt.Sprintf("%s stopped before answering: %s", title, line)
	}
	return turnLost, notice, &refusal{message: detail, cause: ErrUncertain}
}

// stopReasonText is what a stop reason that is not an error says in words.
func stopReasonText(reason string) string {
	switch reason {
	case "max_tokens":
		return "it reached its token limit"
	case "max_turn_requests":
		return "it reached its limit on requests for this turn"
	case "refusal":
		return "it refused the request"
	}
	return reason
}

// lastStderrLine is the last line a program wrote to its standard error.
func lastStderrLine(stderr func() string) string {
	if stderr == nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(stderr()), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// offers reports whether a mode set holds that mode.
func offers(set modeSet, mode string) bool {
	for _, offered := range set.Modes {
		if offered.ID == mode {
			return true
		}
	}
	return false
}

// offerList is the modes a set holds, for a refusal that names them.
func offerList(set modeSet) string {
	if len(set.Modes) == 0 {
		return "none"
	}
	ids := make([]string, 0, len(set.Modes))
	for _, offered := range set.Modes {
		ids = append(ids, offered.ID)
	}
	return strings.Join(ids, ", ")
}

// handlers are what a connection hands what the agent starts.
func (e *Engine) handlers() connHandlers {
	return connHandlers{
		Update: func(update map[string]any) {
			tr := e.transcript()
			if tr == nil {
				// An update outside a turn is not this engine's to show.
				return
			}
			raw, err := json.Marshal(update)
			if err != nil {
				return
			}
			tr.update(raw)
		},
		Request: e.request,
	}
}

// request answers the agent's own requests from the session's policy and its
// user.
func (e *Engine) request(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if e.deps.Limits != nil && method == methodRequestPermission {
		return e.limitedPermission(params)
	}
	if e.deps.Server != nil && method == methodRequestPermission {
		if answer, ok := e.marshalPermission(params); ok {
			return answer, nil
		}
	}
	switch method {
	case methodRequestPermission:
		return e.permits.permission(ctx, params)
	case methodElicitationCreate:
		return e.permits.elicitation(ctx, params)
	}
	return nil, rpc.Errorf(-32601, "method not found: %s", method)
}

// limitedPermission answers a limited session's permission request: a Marshal
// tool is allowed once, and anything else is rejected and stops the turn. It
// never reaches the session's policy or the person.
func (e *Engine) limitedPermission(raw json.RawMessage) (any, error) {
	var req permissionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("session/request_permission: %v", err)
	}
	e.mu.Lock()
	kind, serverName := e.kind, e.serverName
	e.mu.Unlock()
	name := e.permissionToolName(kind, req.ToolCall)
	if marshalTool(name) {
		if option, ok := optionOfKind(req.Options, "allow_once"); ok {
			return selectPermission(option), nil
		}
		return cancelledPermission(), nil
	}
	if harmlessOwnTool(kind, name) {
		// The agent's own tools that touch nothing neither stop the turn nor
		// ask a person. Reading resources of Marshal's own server is allowed;
		// any other server's is refused.
		if (name == "list_resources" || name == "read_resource") &&
			e.permissionCallServer(req.ToolCall) == serverName {
			if option, ok := optionOfKind(req.Options, "allow_once"); ok {
				return selectPermission(option), nil
			}
			return cancelledPermission(), nil
		}
		return refusePermission(req.Options), nil
	}
	e.stopForTool(name)
	return refusePermission(req.Options), nil
}

// permissionCallServer is the server an Antigravity request's call names,
// from the request itself or from what the transcript knows of the call.
func (e *Engine) permissionCallServer(tc toolCallUpdate) string {
	if server := antigravityServer(tc.RawInput); server != "" {
		return server
	}
	if tr := e.transcript(); tr != nil {
		if call, ok := tr.known(tc.ToolCallID); ok {
			return call.Server
		}
	}
	return ""
}

// permissionToolName is the name the permission request's tool call carries
// for an agent of kind: from the adapter's _meta for Claude, from the update's
// own name and rawInput for Antigravity, and from what the transcript knows
// otherwise.
func (e *Engine) permissionToolName(kind string, tc toolCallUpdate) string {
	if name := toolName(kind, tc.Meta); name != "" {
		return name
	}
	current := ""
	if tr := e.transcript(); tr != nil {
		if call, ok := tr.known(tc.ToolCallID); ok {
			current = call.Name
		}
	}
	if kind == "antigravity" {
		name, _ := antigravityCallName(tc, e.serverName, current)
		return name
	}
	return current
}

// marshalPermission answers a permission request for one of Marshal's own
// tools in an ordinary session: it is allowed once, without the session's
// policy or the person, because the tool server judges the call itself and the
// person is asked once there. ok is false for any other request, which is
// judged as it always was.
func (e *Engine) marshalPermission(raw json.RawMessage) (any, bool) {
	var req permissionRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, false
	}
	e.mu.Lock()
	kind := e.kind
	e.mu.Unlock()
	name := e.permissionToolName(kind, req.ToolCall)
	if !marshalTool(name) {
		return nil, false
	}
	if option, ok := optionOfKind(req.Options, "allow_once"); ok {
		return selectPermission(option), true
	}
	return cancelledPermission(), true
}

// antigravityReadAllowed reports whether call is a read of the file that
// describes one of Marshal's tools to Antigravity: exactly one location,
// inside the folder Marshal gave the agent for its server's tool descriptions,
// and not through a symbolic link.
func (e *Engine) antigravityReadAllowed(call toolCall) bool {
	if call.Kind != "read" || len(call.Paths) != 1 {
		return false
	}
	e.mu.Lock()
	kind, cfg, name := e.kind, e.cfg, e.serverName
	e.mu.Unlock()
	if kind != "antigravity" || cfg.Dir == "" {
		return false
	}
	base := filepath.Join(cfg.Dir, ".gemini", "antigravity-cli", "mcp", name)
	return pathInsideWithoutLinks(base, call.Paths[0])
}

// pathInsideWithoutLinks reports whether path is inside base and every part
// from base down to path is a real folder or file, not a symbolic link.
func pathInsideWithoutLinks(base, path string) bool {
	if path == "" || !filepath.IsAbs(base) || !filepath.IsAbs(path) {
		return false
	}
	clean := filepath.Clean(path)
	rel, err := filepath.Rel(base, clean)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	parts := []string{base}
	cur := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		cur = filepath.Join(cur, part)
		parts = append(parts, cur)
	}
	for _, p := range parts {
		info, err := os.Lstat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// noticeOnce writes a system message into the session unless the same sentence
// was already written by this engine.
func (e *Engine) noticeOnce(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	e.mu.Lock()
	if e.serverNotices == nil {
		e.serverNotices = map[string]bool{}
	}
	seen := e.serverNotices[text]
	e.serverNotices[text] = true
	e.mu.Unlock()
	if seen {
		return
	}
	e.notice(text)
}

// beginTurn arms the one stop a limited turn may carry.
func (e *Engine) beginTurn() {
	e.mu.Lock()
	e.stopCh = make(chan string, 1)
	e.stopped = false
	e.mu.Unlock()
}

// endTurn disarms it.
func (e *Engine) endTurn() {
	e.mu.Lock()
	e.stopCh = nil
	e.mu.Unlock()
}

// stopForTool records the one tool a limited turn tried to use that is not
// Marshal's. It is safe from any goroutine and never calls into the
// connection.
func (e *Engine) stopForTool(name string) {
	e.mu.Lock()
	ch := e.stopCh
	if ch == nil || e.stopped {
		e.mu.Unlock()
		return
	}
	e.stopped = true
	e.mu.Unlock()
	select {
	case ch <- name:
	default:
	}
}

// toolUsePhrase names a tool in the stop notice: its name, or a phrase when
// the adapter did not say.
func toolUsePhrase(name string) string {
	if name == "" {
		return "a tool it did not name"
	}
	return name
}

// observeOptions records the options a config_option_update carried, so a
// change the agent makes itself is seen. It is the transcript's callback and
// runs on the connection's read goroutine.
func (e *Engine) observeOptions(options []acpwire.AgentOption) {
	if len(options) == 0 {
		// An update that carries no agent option (one reporting only the mode,
		// say) says nothing about what the agent offers: the offered options,
		// the choices and the shown route stay as they are.
		return
	}
	e.mu.Lock()
	e.options = options
	e.mu.Unlock()
	e.syncRoute()
}

// setTranscript makes tr the writer the connection's updates reach, and nil
// between turns.
func (e *Engine) setTranscript(tr *transcript) {
	e.mu.Lock()
	e.tr = tr
	e.mu.Unlock()
}

// transcript is the writer a turn's updates reach, nil between turns.
func (e *Engine) transcript() *transcript {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.tr
}

// closeConn closes the connection and forgets its session, keeping the binding
// the store holds so the next turn can come back to it.
func (e *Engine) closeConn() {
	e.mu.Lock()
	c := e.conn
	e.conn = nil
	e.sessionID = ""
	e.stderr = nil
	e.tr = nil
	e.mu.Unlock()
	if c != nil {
		_ = c.close()
	}
}

// notice writes a system message into the session.
func (e *Engine) notice(text string) {
	e.deps.State.AddMessage(session.RoleSystem, text, session.ContentTypePlain)
}

// restartText is the first message after a limited session started a new
// conversation: the shared restart notice with the person's recent messages in
// front of text.
func (e *Engine) restartText(text string) string {
	var recent []string
	for _, message := range e.deps.State.Messages() {
		if message.Role == session.RoleUser && strings.TrimSpace(message.Content) != "" {
			recent = append(recent, message.Content)
		}
	}
	// The last user message is this turn's own text.
	if len(recent) > 0 {
		recent = recent[:len(recent)-1]
	}
	if len(recent) > 20 {
		recent = recent[len(recent)-20:]
	}
	return threadnotice.Compose(recent, text, false)
}

// bindingWith is the binding as it is saved, with the newest message the
// engine wrote.
func (e *Engine) bindingWith(lastMessageID int64) db.ExternalAgentSession {
	binding := e.binding
	binding.Agent = e.deps.Name
	binding.Title = e.titleNow()
	binding.LastMessageID = lastMessageID
	return binding
}

// lastMessageID is the database id of the newest message in the session.
func (e *Engine) lastMessageID() int64 {
	messages := e.deps.State.Messages()
	if len(messages) == 0 {
		return 0
	}
	return messages[len(messages)-1].DBID
}
