package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"marshal/internal/imagepayload"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/trust"
)

type Config struct {
	Project      ProjectConfig                  `toml:"project"`
	Commands     CommandsConfig                 `toml:"commands"`
	Agent        AgentConfig                    `toml:"agent"`
	Privacy      PrivacyConfig                  `toml:"privacy"`
	Indexing     IndexingConfig                 `toml:"indexing"`
	Providers    map[string]ProviderConfig      `toml:"providers"`
	Models       ModelsConfig                   `toml:"models"`
	CustomAgents map[string]routing.CustomAgent `toml:"custom_agents"`
	// ExternalAgents is user-global only: a project config can never point
	// the agent at a program of its own choosing.
	ExternalAgents map[string]ExternalAgentConfig `toml:"external_agents"`
	// OCR is user-global only: which external review runner, endpoint and
	// project grants the user trusts is the user's choice, never a
	// repository's (factory OCR design D2).
	OCR         OCRConfig                             `toml:"ocr"`
	Agents      map[routing.AgentRole]AgentRoleConfig `toml:"agents"`
	Tools       ToolsConfig                           `toml:"tools"`
	Web         WebConfig                             `toml:"web"`
	Desktop     DesktopConfig                         `toml:"desktop"`
	Capture     CaptureConfig                         `toml:"capture"`
	Daemon      DaemonConfig                          `toml:"daemon"`
	Swarm       SwarmConfig                           `toml:"swarm"`
	SDD         SDDConfig                             `toml:"sdd"`
	Worktree    WorktreeConfig                        `toml:"worktree"`
	MCP         MCPConfig                             `toml:"mcp"`
	Snapshots   SnapshotsConfig                       `toml:"snapshots"`
	Titling     TitlingConfig                         `toml:"titling"`
	Watch       WatchConfig                           `toml:"watch"`
	Postmortem  PostmortemConfig                      `toml:"postmortem"`
	History     HistoryConfig                         `toml:"history"`
	TUI         TUIConfig                             `toml:"tui"`
	Permissions PermissionsConfig                     `toml:"permissions"`
	Diagnostics DiagnosticsConfig                     `toml:"diagnostics"`
	Hooks       HooksConfig                           `toml:"hooks"`
	Session     SessionConfig                         `toml:"session"`
	Skills      SkillsConfig                          `toml:"skills"`
	LSP         LSPConfig                             `toml:"lsp"`
	Scratchpad  ScratchpadConfig                      `toml:"scratchpad"`
	Budgets     BudgetsConfig                         `toml:"budgets"`
	Credentials CredentialsConfig                     `toml:"credentials"`
	Images      ImagesConfig                          `toml:"images"`
	// Verification is the user-global catalog of approved check profiles
	// (design D1). It is user-global only: a project config can never allow a
	// command to run on the user's machine, so LoadLayers strips the section
	// from a project file and reports it.
	Verification VerificationConfig `toml:"verification"`
	// Learning holds the local learning toggles. User-global only, like
	// Verification: a project config never chooses what the agent learns, so
	// LoadLayers strips the section from a project file and reports it.
	Learning LearningConfig `toml:"learning"`
	// SessionRouting is a per-session routing choice supplied by the host
	// (ACP session/new). It is never read from or written to a config file.
	SessionRouting SessionRouting `toml:"-"`
}

// SessionRouting selects the model and thinking effort for one session.
// Model overrides the default slot for that session; absent fields change
// nothing.
type SessionRouting struct {
	// Model is a canonical "<provider>/<model>" reference overriding
	// models.default for this session.
	Model string
	// Thinking is an optional initial thinking effort ("off", "low",
	// "medium", "high", …). Empty leaves the per-model override or the
	// provider default in charge.
	Thinking string
	// Role records the role this session was started as, for the routing log
	// line and the stored session record. The flat slots decide what a turn
	// actually runs on.
	Role routing.AgentRole
}

// Empty reports whether the routing changes nothing.
func (r SessionRouting) Empty() bool {
	return r.Model == "" && r.Thinking == "" && r.Role == ""
}

// ValidThinkingToken reports whether level is usable as a thinking effort: a
// non-empty ASCII token with no whitespace. Unknown-but-well-formed levels are
// left to the provider (an unrecognized effort is a provider decision, not a
// config syntax error), but a stray space or an empty string is a typo.
func ValidThinkingToken(level string) bool {
	if level == "" {
		return false
	}
	for _, r := range level {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}

// ValidateSessionRouting checks r against the config: a model reference must
// parse and name a configured provider (no preset or override entry is
// required), thinking must be a well-formed token, the profile must exist,
// and every override role must be a known role bound to a known preset.
func (c Config) ValidateSessionRouting(r SessionRouting) error {
	if r.Model != "" {
		provider, _, ok := routing.ParseModelRef(r.Model)
		if !ok {
			return fmt.Errorf("invalid model reference %q", r.Model)
		}
		if _, known := c.Providers[provider]; !known {
			return fmt.Errorf("model %q: unknown provider %q", r.Model, provider)
		}
	}
	if r.Thinking != "" && !ValidThinkingToken(r.Thinking) {
		return fmt.Errorf("invalid thinking level %q", r.Thinking)
	}
	if r.Role != "" && !knownRole(r.Role) {
		return fmt.Errorf("unknown role %q", r.Role)
	}
	return nil
}

func knownRole(role routing.AgentRole) bool {
	for _, ar := range routing.AllRoles {
		if ar == role {
			return true
		}
	}
	return false
}

// VerificationConfig is the user-global catalog of approved Factory check
// profiles. It owns the argv vector, allowed canonical projects, workspace
// capability, limits and optional immutable image identity; plans and project
// defaults may only select a profile by name.
type VerificationConfig struct {
	Profiles []VerificationProfileConfig `toml:"profiles"`
}

// VerificationProfileConfig is one catalog entry as TOML declares it.
type VerificationProfileConfig struct {
	Name           string   `toml:"name"`
	Command        []string `toml:"command"`
	Projects       []string `toml:"projects"`
	TimeoutSeconds int      `toml:"timeout_seconds,omitempty"`
	Capability     string   `toml:"capability,omitempty"`
	Image          string   `toml:"image,omitempty"`
	Cases          []string `toml:"cases,omitempty"`
}

// BudgetsConfig holds spend caps. It is user-global only (project configs
// never set it); the engine stores it and the web bridge enforces it, because
// spend spans agents. Zero caps mean no cap.
type BudgetsConfig struct {
	DailyUSD    float64 `toml:"daily_usd"`
	PerAgentUSD float64 `toml:"per_agent_usd"`
	// OnDailyCap is "warn" or "block"; OnAgentCap is "warn" or "pause".
	OnDailyCap string `toml:"on_daily_cap"`
	OnAgentCap string `toml:"on_agent_cap"`
}

// Agent key stores. AgentKeys names one of these; "" reads as AgentKeysKeychain.
const (
	// AgentKeysKeychain keeps agents' keys in the OS keychain, which is where
	// every other Marshal secret lives.
	AgentKeysKeychain = "keychain"
	// AgentKeysFile keeps them in one file only the user can read. It exists
	// for a machine whose keychain prompts on every read, and it is never
	// chosen by Marshal itself.
	AgentKeysFile = "file"
)

// CredentialsConfig chooses where Marshal keeps the keys it holds for
// external agents and where a subscription's sign-in is kept. It is
// user-global only (project configs never set it); the key's own section is
// written by SaveUserConfigSection.
type CredentialsConfig struct {
	// AgentKeys is AgentKeysKeychain (the default) or AgentKeysFile.
	AgentKeys string `toml:"agent_keys" json:"agent_keys,omitempty"`
	// SignIns is where a subscription's sign-in is kept: SignInsAuto (the
	// default), SignInsKeychain or SignInsFile.
	SignIns string `toml:"sign_ins" json:"sign_ins,omitempty"`
}

// Where a subscription's sign-in is kept. SignIns names one of these; "" and
// SignInsAuto both mean the automatic choice.
const (
	// SignInsAuto keeps the sign-in in the OS keyring when it can really keep
	// it, and otherwise in a private file on Linux.
	SignInsAuto = "auto"
	// SignInsKeychain keeps it in the OS keyring only, never a file.
	SignInsKeychain = "keychain"
	// SignInsFile keeps it in a private file only the user can read.
	SignInsFile = "file"
)

// ScratchpadConfig limits the agent's working-memory scratchpad so it
// cannot crowd out the context pack.
type ScratchpadConfig struct {
	MaxEntries          int `toml:"max_entries"`
	MaxTotalTokens      int `toml:"max_total_tokens"`
	MaxEntryTokens      int `toml:"max_entry_tokens"`
	ProjectionMaxTokens int `toml:"projection_max_tokens"`
}

// ApplyDefaults fills in zero or negative scratchpad budget fields with
// sensible defaults.
func (c *ScratchpadConfig) ApplyDefaults() {
	if c.MaxEntries <= 0 {
		c.MaxEntries = 32
	}
	if c.MaxTotalTokens <= 0 {
		c.MaxTotalTokens = 8000
	}
	if c.MaxEntryTokens <= 0 {
		c.MaxEntryTokens = 4000
	}
	if c.ProjectionMaxTokens <= 0 {
		c.ProjectionMaxTokens = 1000
	}
}

type ModelsConfig struct {
	// Default, Fast, Reviewer, Marshal and Thread are the flat chat slots:
	// canonical "<provider>/<model>" references. Fast, Reviewer and Marshal
	// are optional and fall back to Default; Thread falls back to Marshal,
	// then Default. No entry needs pre-registering.
	Default  string `toml:"default,omitempty"`
	Fast     string `toml:"fast,omitempty"`
	Reviewer string `toml:"reviewer,omitempty"`
	Marshal  string `toml:"marshal,omitempty"`
	Thread   string `toml:"thread,omitempty"`
	// Overrides holds sparse per-model tuning keyed by canonical
	// "<provider>/<model>". An absent entry means "provider probe + model
	// catalogue + locality defaults"; a zero-value entry is pruned on save.
	Overrides map[string]routing.ModelOverride `toml:"overrides,omitempty"`
}

type AgentRoleConfig struct {
	Context routing.ContextBudget `toml:"context"`
}

type ToolsConfig struct {
	Shell ShellToolConfig `toml:"shell"`
}

// SwarmConfig holds run-level swarm settings.
type SwarmConfig struct {
	Budget SwarmBudgetConfig `toml:"budget"`
}

type SwarmBudgetConfig struct {
	MaxFixRounds   int            `toml:"max_fix_rounds"`
	MaxTotalTokens int            `toml:"max_total_tokens"`
	ToolIters      map[string]int `toml:"tool_iters"`
}

// SDDConfig holds run-level settings for the plan-execution pipeline.
type SDDConfig struct {
	AutoWorktree    bool            `toml:"auto_worktree"`
	MaxFixRounds    int             `toml:"max_fix_rounds"`
	DispatchRetries int             `toml:"dispatch_retries"`
	PlansDir        string          `toml:"plans_dir"`
	VerifyTimeoutMS int             `toml:"verify_timeout_ms"`
	CleanupAtStart  bool            `toml:"cleanup_at_start"`
	MaxTotalTokens  int             `toml:"max_total_tokens"`
	Verify          SDDVerifyConfig `toml:"verify"`
}

// SDDVerifyConfig is the build and test gate the controller runs itself
// after every task. Empty commands fall back to the Go defaults when the
// repository has a go.mod, and otherwise skip the gate with a visible note.
type SDDVerifyConfig struct {
	Build string `toml:"build"`
	Test  string `toml:"test"`
}

// WorktreeConfig holds agent-worktree setup settings: which git-ignored
// files are seeded into fresh worktrees and which setup hooks run inside
// them.
type WorktreeConfig struct {
	Seed       []WorktreeSeed      `toml:"seed"`
	SetupHooks []WorktreeSetupHook `toml:"setup_hook"`
}

// WorktreeSeed is one git-ignored path copied or symlinked from the
// project root into a fresh worktree.
type WorktreeSeed struct {
	Path string `toml:"path"`
	Mode string `toml:"mode"` // "symlink" | "copy"
}

// WorktreeSetupHook is a shell command run inside a fresh worktree after
// seeding, through the configured sandbox backend.
type WorktreeSetupHook struct {
	Command        string `toml:"command"`
	TimeoutSeconds int    `toml:"timeout_seconds"`
}

type MCPConfig struct {
	Servers                  map[string]MCPServerConfig `toml:"servers"`
	Policies                 map[string]string          `toml:"policies"`
	DisclosureThresholdTools int                        `toml:"disclosure_threshold_tools"`
}

type MCPServerConfig struct {
	Command string            `toml:"command"`
	Args    []string          `toml:"args"`
	Env     map[string]string `toml:"env"`
	Trust   string            `toml:"trust"` // "" | "unrestricted" — see F-SEC-06

	// Remote (Streamable HTTP) transport. Exactly one of Command or URL is
	// set; Type is "" (derive from which is present), "stdio", or "http".
	URL     string            `toml:"url"`
	Headers map[string]string `toml:"headers"`
	Type    string            `toml:"type"`
	// Auth is the authentication mode for a remote server: "" (default,
	// static-header behaviour) or "oauth". "oauth" requires an http
	// transport; it is rejected on a stdio server.
	Auth string `toml:"auth"`
}

type TitlingConfig struct {
	Enabled   bool `toml:"enabled"`
	TimeoutMs int  `toml:"timeout_ms"`
}

// WatchConfig holds watch subsystem settings. Unrelated to the
// [indexing] watch flag (the file-index watcher): different section,
// different meaning.
type WatchConfig struct {
	ResumeEnabled bool `toml:"resume_enabled"`
}

// PostmortemConfig controls the session exit post-mortem flow. OnExit is one
// of "prompt" (default), "always", or "never". Invalid values are NOT
// rejected at load time; they fall back to "prompt" at use time.
type PostmortemConfig struct {
	OnExit string `toml:"on_exit"`
}

// LearningConfig holds the local learning toggles.
type LearningConfig struct {
	// PreferenceInference lets the explicit /reflect ask the configured model
	// for one possible personal preference. False keeps project lessons and
	// every manual preference path; it schedules nothing else.
	PreferenceInference bool `toml:"preference_inference"`
}

type SnapshotsConfig struct {
	Enabled       bool `toml:"enabled"`
	RetentionDays int  `toml:"retention_days"`
	MaxFileBytes  int  `toml:"max_file_bytes"`
	// WorkspaceMaxBytes caps managed snapshot storage per workspace. It is
	// positive-only: zero does not mean "unlimited" (invalid values fail
	// closed for storage and are reported by ValidateSnapshotLimits). The
	// per-workspace ceiling may be project-scoped.
	WorkspaceMaxBytes int64 `toml:"workspace_max_bytes"`
	// GlobalMaxBytes caps managed snapshot storage across workspaces. It is
	// user-global only: the project config may not raise or lower it, and a
	// project file that sets it is ignored with a diagnostic. Positive-only,
	// like WorkspaceMaxBytes.
	GlobalMaxBytes int64 `toml:"global_max_bytes"`
}

type TUIConfig struct {
	Theme string `toml:"theme"`
	// Depth is how many background planes the TUI paints for itself:
	// "flat" (none — the terminal's background shows through everywhere,
	// including transparency and images) or "full" (marshal owns every
	// cell). Unknown values resolve to "flat", as does the retired
	// "raised", which paints nothing. Depth is clamped to "flat" on
	// terminals without 256-colour support and under NO_COLOR.
	Depth   string            `toml:"depth"`
	Palette map[string]string `toml:"palette"`
	Mode    string            `toml:"mode"`
	// MouseCapture puts the terminal in mouse-reporting mode so the wheel
	// scrolls the transcript. It is a trade: with capture on, native
	// click-drag text selection needs the terminal's override modifier
	// (Option/Alt in iTerm2, Ghostty, Kitty and Terminal.app). Turn it off
	// to get plain click-drag selection back and scroll by keyboard.
	MouseCapture bool            `toml:"mouse_capture"`
	SidePanel    SidePanelConfig `toml:"side_panel"`
	// Suggestions controls the next-prompt autosuggestion mode: "off"
	// disables it, "rules" uses only the deterministic extractor, and "llm"
	// additionally falls back to a background model call when the rules
	// produce no suggestion.
	Suggestions string `toml:"suggestions"`
}

// SidePanelConfig is what remains of the removed widescreen side rail. Only
// Hidden is honoured: it lists section IDs the Ctrl+B session sheet omits.
// Enabled, MinWidth, WidthPct, MinCols and MaxCols are ignored but still
// parsed, so existing config files load; Diagnose warns when one is set.
type SidePanelConfig struct {
	Enabled  bool     `toml:"enabled"`
	MinWidth int      `toml:"min_width"`
	WidthPct int      `toml:"width_pct"`
	MinCols  int      `toml:"min_cols"`
	MaxCols  int      `toml:"max_cols"`
	Hidden   []string `toml:"hidden"`
}

// HistoryConfig controls project-scoped prompt history (↑/↓ recall in the
// chat input). When Enabled is true (the default), submitted prompts are
// persisted to the project's prompt_history table and recalled on the
// first input line.
type HistoryConfig struct {
	Enabled bool `toml:"enabled"`
}

type PermissionsConfig struct {
	Rules []PermissionRule `toml:"rules"`
}

// PermissionRule maps a tool name to a decision. Permission may be a
// native tool name (e.g. "shell.run", "file.write_patch") or a full
// MCP tool name (e.g. "mcp.github.create_issue"). The rule fires when
// Permission equals the tool's effective permission and either Pattern
// is empty (exact match) or matches the resolved subject.
type PermissionRule struct {
	Permission string `toml:"permission"`
	Pattern    string `toml:"pattern"`
	Action     string `toml:"action"`
}

type DiagnosticsConfig struct {
	Commands map[string]string `toml:"commands"`
}

// HooksConfig holds the lifecycle-hook subsystem settings: the global
// fail-closed policy and the per-event hook entries. Hooks are local
// process execution only (no network, no remote) and are gated on project
// trust when the project-local config defines them.
type HooksConfig struct {
	FailClosed bool         `toml:"fail_closed"`
	Entries    []HookConfig `toml:"entries"`
	// Layers holds per-source snapshots (global then project) captured before
	// merge flattened the legacy projection. It is never serialized directly:
	// each config scope writes only its own layer.
	Layers []HookLayer `toml:"-" json:"-"`
}

// HookConfig is one lifecycle hook entry. Event names are validated by the
// hook runtime (see internal/hooks), not here, so the config layer only
// parses shape.
type HookConfig struct {
	Event     string `toml:"event"`
	Matcher   string `toml:"matcher"`
	Command   string `toml:"command"`
	TimeoutMS int    `toml:"timeout_ms"`
}

// SessionConfig holds session-level settings including context rollover.
type SessionConfig struct {
	Rollover RolloverConfig `toml:"rollover"`
}

// RolloverConfig controls automatic context rollover behaviour.
//
// RecallToolEnabled is retired (context-diet Tier 2a): recall_history merged
// into transcript_read's "query". The key is still parsed and written back so
// existing config files load unchanged, but nothing reads the value.
type RolloverConfig struct {
	Enabled                 bool              `toml:"enabled"`
	Policy                  string            `toml:"policy"`
	ContextPercentThreshold int               `toml:"context_percent_threshold"`
	TurnCountThreshold      int               `toml:"turn_count_threshold"`
	TokenCounter            string            `toml:"token_counter"`
	DigestModel             string            `toml:"digest_model"`
	DigestProvider          string            `toml:"digest_provider"`
	RecallToolEnabled       string            `toml:"recall_tool_enabled"`
	Retention               string            `toml:"retention"`
	BlobThresholdBytes      int               `toml:"blob_threshold_bytes"`
	Calibration             CalibrationConfig `toml:"calibration"`

	// EnabledSet records whether enabled was explicitly configured at any
	// merge layer (user or project file). It distinguishes "unset" from an
	// explicit false, which EffectiveEnabled needs for the small-window
	// default. Not user-facing; populated by the merger.
	EnabledSet bool `toml:"-"`
}

// SmallWindowRolloverMaxTokens is the largest model window for which
// rollover defaults on when session.rollover.enabled is unset. On small
// windows (local models) mid-turn compaction fires constantly and each
// summarize-and-continue pass costs a full model call — minutes on a slow
// local backend — so generation rollover with recall is the better default.
// Large-window (remote) models keep the off default: rollover there is an
// opt-in workflow, not a survival mechanism.
const SmallWindowRolloverMaxTokens = 32768

// EffectiveEnabled resolves rollover enablement. Enabled=true always wins
// (the zero default means any true is someone's explicit choice, in a file
// or in code). An explicit enabled=false (tracked via EnabledSet) forces
// off. When unset, rollover defaults on for local routes with small
// windows (≤ SmallWindowRolloverMaxTokens) and off otherwise.
//
// The default-on is gated on locality, not just window size: a remote
// route whose window resolves small (an explicit preset, or a
// provider-reported limit) would otherwise roll at a fraction of the
// context the user expects from a large model. localOnly comes from the
// preset, so only models the user declared (or the TUI detected) as local
// get the survival default.
func (c RolloverConfig) EffectiveEnabled(localOnly bool, modelContextWindow int) bool {
	if c.Enabled {
		return true
	}
	if c.EnabledSet {
		return false // explicitly disabled
	}
	return localOnly && modelContextWindow > 0 && modelContextWindow <= SmallWindowRolloverMaxTokens
}

// LSPConfig holds the LSP server configuration. Enabled defaults to true
// when nil (the zero value). Servers is a map of language identifier to
// per-language LSP server config.
type LSPConfig struct {
	Enabled *bool                      `toml:"enabled"` // nil => true
	Servers map[string]LSPServerConfig `toml:"servers"`
}

// LSPServerConfig configures one LSP server for a language.
type LSPServerConfig struct {
	Command  string   `toml:"command"`
	Args     []string `toml:"args"`
	Disabled bool     `toml:"disabled"`
}

// CalibrationConfig controls EstimatorCounter calibration recording.
// When enabled, each turn that reports provider usage also persists a
// paired estimator-vs-provider token observation to the token_calibration
// table, so the estimator's error can be measured later. Disabled by
// default — it is a measurement tool, not a runtime dependency.
type CalibrationConfig struct {
	Enabled bool `toml:"enabled"`
}

// WebConfig gates outbound network access from agent-side tools (web.fetch
// and web.search). Enabled by default; each call is subject to permission
// rules and the caller's approval mode (confirm in plan/default/edit,
// auto-approve in copilot/auto), and an explicit enabled = false opts out
// entirely. Unattended children — the SDD pipeline's role runners — never
// receive these tools. Search is further conditional on SearchURL being set;
// web.fetch is available whenever Enabled is true.
type WebConfig struct {
	Enabled        bool          `toml:"enabled"`
	FetchTimeout   time.Duration `toml:"fetch_timeout"`
	SearchProvider string        `toml:"search_provider"`
	SearchURL      string        `toml:"search_url"`
	SearchKey      string        `toml:"search_key"`
}

// The values [daemon] agent_transport takes (fast restart, R1 decision 9).
const (
	// AgentTransportSocket serves a host agent's and a project child's ACP on a
	// unix socket of its own, so a re-executed daemon reconnects to it.
	AgentTransportSocket = "socket"
	// AgentTransportPipe keeps the stdio pipes of before. It exists for one
	// release, for a platform that cannot run the socket transport.
	AgentTransportPipe = "pipe"
)

// DefaultAuditRetentionDays is how long an audit log month file is kept when
// the operator says nothing ([daemon] audit_retention_days, who-did-what D4).
const DefaultAuditRetentionDays = 90

// DaemonConfig is the local daemon's user settings (P4 D7a).
type DaemonConfig struct {
	// IdleSessionTimeout ends a daemon session with no viewer and no run
	// after this long; zero never ends one. Default 30m.
	IdleSessionTimeout time.Duration `toml:"idle_session_timeout"`
	// Egress runs the egress proxy sidecar for container agents; needs a
	// container runtime. Default false.
	Egress bool `toml:"egress"`
	// WebListen is the web listener: "unix" (web.sock beside the daemon's
	// socket), an absolute socket path, or a loopback host:port. Empty serves
	// none (one-daemon D10).
	WebListen string `toml:"web_listen"`
	// WebGroup shares a web socket with a group, at 0660. It needs WebListen
	// to be an absolute socket path.
	WebGroup string `toml:"web_group"`
	// WebURL is the proxy's public address for the web Studio. marshal studio
	// opens it, and the unit passes it as --public-url.
	WebURL string `toml:"web_url"`
	// WebIdentityHeader names the request header the operator's proxy sets to
	// the signed-in person, for example X-authentik-username
	// (docs/who-did-what/design.md D1). The web listener reads it, and only
	// where it can trust it (D2): a unix socket, or a loopback address whose
	// proxy also sends WebProxySecret. The socket and /mcp ignore it.
	WebIdentityHeader string `toml:"web_identity_header"`
	// WebIdentityNameHeader optionally names a second header carrying the
	// person's display name or email. It is read only where the identity
	// header is trusted.
	WebIdentityNameHeader string `toml:"web_identity_name_header"`
	// WebProxySecret is the value the proxy adds in the identity secret header
	// on a loopback web listener: it is what makes the identity header
	// trustworthy where anyone who can reach the port could set it (D2). It is
	// a credential, so it is masked wherever a config is rendered and is never
	// returned on a route.
	WebProxySecret string `toml:"web_proxy_secret"`
	// PreviewListen is the preview listener's loopback host:port. Empty is a
	// free loopback port, and "off" opens none (D11).
	PreviewListen string `toml:"preview_listen"`
	// PreviewURL is the proxy's public origin for previews, when it publishes
	// them on a hostname of their own.
	PreviewURL string `toml:"preview_url"`
	// ProjectsDir is the folder a project the Studio makes is put in by name:
	// a leading ~ is the daemon user's home. Empty is ~/projects
	// (docs/studio-flutter/new-project.md).
	ProjectsDir string `toml:"projects_dir"`
	// AgentTransport is how a host agent and a project child are run:
	// "socket" (the default) serves ACP on a unix socket of its own, so the
	// agent outlives a daemon re-exec; "pipe" keeps the stdio pipes of before,
	// for one release, for a platform that cannot run the socket transport.
	// Containerized agents are unchanged either way (fast restart, R1
	// decision 9).
	AgentTransport string `toml:"agent_transport"`
	// StudioDrainControl lets the Studio in a browser ask this destination to
	// start and withdraw a durable restart (POST /api/daemon/update/start and
	// /withdraw). It is the destination's own opt-in: it is read from the user
	// config when the daemon is installed, so a project file never decides it,
	// and a request forwarded from another host is decided by the daemon that
	// would do the work. Default false.
	StudioDrainControl bool `toml:"studio_drain_control"`
	// AuditRetentionDays is how long an audit log month file is kept
	// (docs/who-did-what/design.md D4). Records go to
	// <stateDir>/audit/YYYY-MM.jsonl, and a file older than this is removed at
	// start-up and once a day. Zero keeps everything, which is the only way to
	// ask for no removal; a negative value is refused at load. Default 90.
	AuditRetentionDays int `toml:"audit_retention_days"`
	// Retired lists the retired [daemon] keys a file still sets, sorted:
	// studio_addr, join_url, join_name, join_ca_file. No code reads their
	// values any more (one-daemon D10, D6); the list is what lets Diagnose
	// name them, and a save never writes them. It is derived by the merger
	// and never parsed from a file.
	Retired []string `toml:"-"`
}

type DesktopConfig struct {
	Enabled          bool          `toml:"enabled"`
	Mode             string        `toml:"mode"`
	Headless         bool          `toml:"headless"`
	CDPURL           string        `toml:"cdp_url"`
	URLAllowlist     []string      `toml:"url_allowlist"`
	URLDenylist      []string      `toml:"url_denylist"`
	DefaultTimeout   time.Duration `toml:"default_timeout"`
	ScreenshotFormat string        `toml:"screenshot_format"`
}

// CaptureConfig is the desktop-capture surface. Off by default: a process that
// can photograph the screen is opt-in, never assumed.
type CaptureConfig struct {
	Enabled bool          `toml:"enabled"`
	Backend string        `toml:"backend"` // "" = detect; "sway" | "hyprland" | "darwin"
	Timeout time.Duration `toml:"timeout"`
}

type ShellToolConfig struct {
	// Deprecated: DefaultTimeoutSeconds no longer bounds ordinary shell
	// execution. It is retained for load/save compatibility so existing
	// config files keep working, and it must never override
	// ForegroundWaitSeconds or become a hidden execution deadline. See
	// docs/background-execution/feature-spec.md.
	DefaultTimeoutSeconds int `toml:"default_timeout_seconds"`
	ForegroundWaitSeconds int `toml:"foreground_wait_seconds"`
	MaxOutputBytes        int `toml:"max_output_bytes"`
	// MaxBackgroundJobs is the managed-command capacity: it counts running
	// commands with either attachment (foreground and background), not
	// background jobs alone. Lowering it never evicts an admitted command.
	MaxBackgroundJobs   int           `toml:"max_background_jobs"`
	BackgroundRetention time.Duration `toml:"background_retention"`
	AllowNetwork        bool          `toml:"allow_network"`
	Allow               CommandRules  `toml:"allow"`
	Confirm             CommandRules  `toml:"confirm"`
	Deny                PatternRules  `toml:"deny"`
	FloorCommands       []string      `toml:"floor_commands"`
	Sandbox             SandboxConfig `toml:"sandbox"`
}

// SandboxConfig selects and tunes the Milestone Q execution backend for
// shell.run / test.run. The default ("restricted") enables in-process
// hardening (env allowlist scrubbing, resource limits via ulimit/rlimit,
// cwd confinement, process-group kill on timeout). "container" requires a
// Docker/Podman runtime and enforces network isolation, filesystem
// isolation, and hard memory/cpu limits; it falls back to "restricted"
// ONLY when AllowFallback=true AND no runtime is detected — otherwise
// startup fails with a clear error so isolation is not silently waived.
// "passthrough" disables all sandboxing (the pre-Milestone-Q behavior).
type SandboxConfig struct {
	Backend          string `toml:"backend"`
	MemoryLimitMB    int    `toml:"memory_limit_mb"`
	CPUSeconds       int    `toml:"cpu_seconds"`
	MaxProcesses     int    `toml:"max_processes"`
	FileSizeLimitMB  int    `toml:"file_size_limit_mb"`
	ContainerRuntime string `toml:"container_runtime"`
	ContainerImage   string `toml:"container_image"`
	// AllowFallback controls whether a configured container backend that
	// cannot be reached (no docker/podman on the host) may silently
	// downgrade to the restricted backend. Default = false: failing to
	// run the requested sandbox is a hard error, because a downgrade
	// silently drops network/filesystem containment the user expected.
	AllowFallback bool `toml:"allow_fallback"`
	// UnsafePassthrough controls whether backend=passthrough may be
	// selected as the execution backend. Default = false: passthrough
	// is a hard error unless explicitly opted-in, because it disables
	// all process isolation (environment scrubbing, cwd confinement,
	// resource limits) that the restricted and container backends
	// provide. Set to true only in controlled, trusted environments.
	UnsafePassthrough bool     `toml:"unsafe_passthrough"`
	EnvAllowlist      []string `toml:"env_allowlist"`
	EnvDenylist       []string `toml:"env_denylist"`
}

type CommandRules struct {
	Commands []string `toml:"commands"`
}

type PatternRules struct {
	Patterns []string `toml:"patterns"`
}

type ProjectConfig struct {
	Name      string   `toml:"name"`
	Languages []string `toml:"languages"`
}

type CommandsConfig struct {
	Test   string `toml:"test"`
	Format string `toml:"format"`
	Vet    string `toml:"vet"`
}

// AgentConfig holds the scalar tuning knobs for the agent loop.
type AgentConfig struct {
	MaxToolIterations    int `toml:"max_tool_iterations"`
	MaxRetries           int `toml:"max_retries"`
	MaxTurnContextTokens int `toml:"max_turn_context_tokens"`
	// ReconnectMaxWaitSeconds bounds how long a dropped provider connection
	// is retried before the turn fails. 0 = built-in default (2 minutes).
	// Raise this for sleep/wake-heavy environments.
	ReconnectMaxWaitSeconds int `toml:"reconnect_max_wait_seconds"`
	// IdleTimeoutSeconds bounds how long a request may go without any
	// streamed bytes before it is treated as a stalled connection. 0 =
	// built-in default (5 minutes). Any delta — content, reasoning, or
	// tool-call — resets it.
	IdleTimeoutSeconds int `toml:"idle_timeout_seconds"`
	// RequestCeilingSeconds bounds a single request's total wall-clock
	// time, regardless of activity. 0 = built-in default (15 minutes).
	RequestCeilingSeconds int `toml:"request_ceiling_seconds"`
	// MaxToolResultChars caps a single tool result's characters before it
	// reaches the model. 0 = derive from the turn's context threshold
	// (~5% of the token budget), which is what large-window models want.
	MaxToolResultChars       int  `toml:"max_tool_result_chars"`
	MaxStructuredOutputChars int  `toml:"max_structured_output_chars"`
	PlanFirst                bool `toml:"plan_first"`
	// NarrationPrompt asks the model for brief updates at meaningful milestones
	// instead of before every tool call. Native tool mode only. Default true.
	NarrationPrompt bool `toml:"narration_prompt"`
	// IntentNudge re-prompts once per turn when a short "I'll do X next"
	// reply arrives with no tool call, guarding against models that obey the
	// narration prompt and then stop. Default true.
	IntentNudge bool `toml:"intent_nudge"`
	// HistoryBudgetTokens is an explicit ceiling for cross-turn history
	// replay (the agent's "previous turn" budget). 0 = derive from
	// model window via historyBudget: window/8, clamped to
	// [4000, 128000].
	HistoryBudgetTokens int `toml:"history_budget_tokens"`
	// SubtaskIterations caps tool iterations for an ad-hoc agent.run child.
	// 0 means unlimited (default); unset and explicit 0 are equivalent, and
	// negative values are treated as unset. Custom agents may override via
	// max_iterations. A subtask that exhausts its budget is salvaged: the
	// parent receives whatever partial answer the child produced instead of
	// a hard error.
	SubtaskIterations int `toml:"subtask_iterations"`
	// MaxConcurrentSubagents caps parallel agent.run children per session.
	// 0 (or negative) = built-in default (3, aligned with the default swarm
	// scout count); values above 10 clamp to 10 at the session seam.
	MaxConcurrentSubagents int `toml:"max_concurrent_subagents"`
	// Mode is the canonical interaction mode: "ask" or "act".
	Mode interaction.Mode `toml:"mode"`
	// Auto preauthorizes operation confirmations and System access, and
	// suppresses questions. It is only meaningful in Act.
	Auto bool `toml:"auto"`
	// ParseRepairFeedback tells the model when its action envelope was
	// malformed but repaired, so it emits the right shape next turn instead
	// of relying on the repair. Default true. Set false to save the tokens
	// — repairs still happen either way, they just go unmentioned.
	ParseRepairFeedback *bool `toml:"parse_repair_feedback,omitempty"`
	// VerificationGate enables the agent-loop verification nudge: at turn
	// end, if the session mutated files without a later test/build check,
	// the runner injects one reminder before accepting the final answer.
	// Default false (opt-in) — enable it for models that benefit from the
	// reminder. A per-preset verification_gate in [models.presets.<name>]
	// overrides this global value for that model.
	VerificationGate *bool `toml:"verification_gate,omitempty"`
	// MaxTouchedFileBytes caps how much of each file readTouchedFiles
	// loads during the knowledge pass. Files larger than this are
	// truncated with a marker. 0 = 65536 (64 KiB default).
	MaxTouchedFileBytes int `toml:"max_touched_file_bytes"`
	// ThinkingBudgetMargin controls the Anthropic thinking budget headroom.
	// When maxTokens <= thinking budget, maxTokens is bumped to
	// budget + margin. 0 = auto (max(2048, maxTokens/4)). Any negative
	// value (including -1) means disabled (maxTokens is never adjusted).
	// Positive values are used directly.
	ThinkingBudgetMargin int `toml:"thinking_budget_margin"`
}

// ParseRepairFeedbackEnabled resolves the tri-state toggle: unset means on.
func (a AgentConfig) ParseRepairFeedbackEnabled() bool {
	return a.ParseRepairFeedback == nil || *a.ParseRepairFeedback
}

// VerificationGateEnabled resolves the tri-state toggle: unset means OFF.
// Unlike ParseRepairFeedback, the verification gate is opt-in.
func (a AgentConfig) VerificationGateEnabled() bool {
	return a.VerificationGate != nil && *a.VerificationGate
}

type PrivacyConfig struct {
	RemoteProvidersAllowed bool `toml:"remote_providers_allowed"`
	RedactSecrets          bool `toml:"redact_secrets"`
	IncludeGitignoredFiles bool `toml:"include_gitignored_files"`
	// ModelsDevEnrichment is tri-state: nil asks before the first fetch,
	// true allows it, false denies it.
	ModelsDevEnrichment *bool `toml:"models_dev_enrichment"`
}

// SkillsConfig controls skill activation.
type SkillsConfig struct {
	// Autoload names skills injected into every session's context before
	// the first turn, without the model choosing to load them.
	//
	// Skill suites are usually rooted in an entry-point skill that teaches
	// the model when to reach for the rest (superpowers' using-superpowers
	// is the canonical case). Leaving that entry point behind skill.load is
	// circular: the model has to already be skill-minded to load the skill
	// that makes it skill-minded. Autoload breaks the cycle.
	//
	// Unknown names are logged and skipped, never fatal — a config that
	// outlives an uninstalled skill should not stop the session starting.
	//
	// The default ships with the "using-skills" entry point (see
	// config.Default) so skill activation works out of the box, including
	// for users with no embedding model. Remove it via
	// skills.autoload = [] in config or the /skills panel toggle.
	Autoload []string `toml:"autoload"`
	// MaxActive caps how many skills the model may have explicitly loaded
	// via skill.load at once (autoloaded skills are user-configured
	// always-on and do not count). It exists because an eager model will
	// otherwise load every tangentially-related skill and burn the context
	// budget on method text that does not apply to the task. 0 = unlimited.
	MaxActive int `toml:"max_active"`
	// BodyFullTurns is how many turns a freshly-loaded skill's full body is
	// written to the wire before it degrades to a one-line stub. Bodies do
	// not replay from history (buildHistoryMessages handles only user and
	// assistant roles), so re-emission is what keeps a skill in context —
	// this bounds the cost of that without dropping the skill silently.
	// A repeat skill.load resets the counter and re-sends the full text.
	// 0 = always send the full body.
	BodyFullTurns int `toml:"body_full_turns"`
	// LoadGateThresholdTokens is the context-window size at or under which
	// every skill.load call — including re-fetches of an already-active
	// skill — prompts the user for approval before loading. The gate also
	// fires when the turn's window is unknown (0), so an unresolved route
	// is treated as small. 0 disables the gate entirely. The default ships
	// enabled at 128k because small-context models demonstrably waste
	// their window loading skills they do not need; raise it or set 0 to
	// opt out.
	LoadGateThresholdTokens int `toml:"load_gate_threshold_tokens"`
	// PreferShared names the declared skills whose shared copy
	// (~/.agents/skills, installed by other agents) wins over Marshal's
	// built-in one. The default order is project, Marshal global, built-in,
	// shared; a name here swaps only the last two. It is user-global only —
	// a project file never sets it — because a shared copy is the user's
	// install choice, not the repository's.
	PreferShared []string `toml:"prefer_shared"`
}

// ImagesConfig bounds what the image store accepts and keeps. It mirrors
// imagepayload.Config field for field.
type ImagesConfig struct {
	MaxInputBytes   int64 `toml:"max_input_bytes"`
	MaxStoredBytes  int   `toml:"max_stored_bytes"`
	MaxEdge         int   `toml:"max_edge"`
	JPEGQuality     int   `toml:"jpeg_quality"`
	MaxPerMessage   int   `toml:"max_per_message"`
	MaxRequestBytes int64 `toml:"max_request_bytes"`
	MaxStoreBytes   int64 `toml:"max_store_bytes"`
	RetainDays      int   `toml:"retain_days"`
}

// Normalize replaces zero or negative values with the defaults, so a config
// that sets nothing (or a nonsense value) degrades to the default rather than
// disabling a limit. Written back to the receiving Config by Default/merge.
func (c ImagesConfig) Normalize() ImagesConfig {
	def := Default().Images
	if c.MaxInputBytes <= 0 {
		c.MaxInputBytes = def.MaxInputBytes
	}
	if c.MaxStoredBytes <= 0 {
		c.MaxStoredBytes = def.MaxStoredBytes
	}
	if c.MaxEdge <= 0 {
		c.MaxEdge = def.MaxEdge
	}
	if c.JPEGQuality <= 0 {
		c.JPEGQuality = def.JPEGQuality
	}
	if c.MaxPerMessage <= 0 {
		c.MaxPerMessage = def.MaxPerMessage
	}
	if c.MaxRequestBytes <= 0 {
		c.MaxRequestBytes = def.MaxRequestBytes
	}
	if c.MaxStoreBytes <= 0 {
		c.MaxStoreBytes = def.MaxStoreBytes
	}
	if c.RetainDays <= 0 {
		c.RetainDays = def.RetainDays
	}
	return c
}

// PayloadConfig converts to the store's own config type. config importing
// imagepayload is safe: imagepayload imports only internal/llm/schema and the
// standard library.
func (c ImagesConfig) PayloadConfig() imagepayload.Config {
	return imagepayload.Config{
		MaxInputBytes:   c.MaxInputBytes,
		MaxStoredBytes:  c.MaxStoredBytes,
		MaxEdge:         c.MaxEdge,
		JPEGQuality:     c.JPEGQuality,
		MaxPerMessage:   c.MaxPerMessage,
		MaxRequestBytes: c.MaxRequestBytes,
		MaxStoreBytes:   c.MaxStoreBytes,
		RetainDays:      c.RetainDays,
	}
}

type IndexingConfig struct {
	UseTreesitter  bool `toml:"use_treesitter"`
	UseEmbeddings  bool `toml:"use_embeddings"`
	SummariseFiles bool `toml:"summarise_files"`
	// Ignore lists extra prune patterns for the index scan. It is additive,
	// not replacing: whatever a config file names is merged with the built-in
	// prune defaults and with the layers below it, in stable order and without
	// duplicates, so a user adds rules and cannot accidentally drop the
	// dependency-directory and model-weight defaults. Empty means the defaults
	// alone.
	Ignore                 []string `toml:"ignore"`
	MaxIndexableFileBytes  int64    `toml:"max_indexable_file_bytes"`
	MaxTotalContentBytes   int64    `toml:"max_total_content_bytes"`
	MaxSearchableFileBytes int64    `toml:"max_searchable_file_bytes"`
	Watch                  *bool    `toml:"watch"`             // nil = auto (on iff embedding configured)
	WatchDebounceMs        int      `toml:"watch_debounce_ms"` // default 1000
	// EmbeddingModel names the canonical "<provider>/<model>" used to embed
	// code for semantic search. Empty disables embeddings.
	EmbeddingModel string `toml:"embedding_model,omitempty"`
}

// ProviderConfig is one [providers.<name>] entry. Type selects the wire
// protocol: "openai_compatible" (default when empty), "ollama" (native
// Ollama /api/* endpoints — chat and embeddings), "anthropic" (native
// Messages API), or "openai_codex" (ChatGPT-subscription Responses API
// over OAuth).
type ProviderConfig struct {
	Type        string `toml:"type"` // "openai_compatible" (default when empty), "ollama", "anthropic", or "openai_codex"
	BaseURL     string `toml:"base_url"`
	APIKey      string `toml:"api_key"`            // literal key; wins over APIKeyEnv if both set
	APIKeyEnv   string `toml:"api_key_env"`        // env var name to resolve at provider-construction time (NOT resolved here)
	ToolCalling bool   `toml:"tool_calling"`       // provider advertises native tool-calling support
	Template    string `toml:"template,omitempty"` // optional template ID this provider was created from
	// Headers are optional static request headers sent on every request to
	// this provider (e.g. X-Wait-For-Slot). Names and values are validated;
	// authentication, framing and hop-by-hop headers are refused.
	Headers map[string]string `toml:"headers,omitempty"`
	// Auth is the authentication mode: "" (default, api_key/api_key_env) or
	// "oauth" (subscription login; tokens live in the OS keyring under
	// marshal:provider:<name>). "oauth" is only meaningful for the
	// openai_codex type and is mutually exclusive with api_key/api_key_env.
	Auth string `toml:"auth,omitempty"`
	// KeepAlive is honored only by native Ollama backends (chat /api/chat and
	// embeddings /api/embed): how long a model stays loaded after a request.
	// Duration string ("30m"), "-1" = never unload, "0" = unload immediately.
	// Empty means the provider default ("30m") applies.
	KeepAlive string `toml:"keep_alive"`
	// ThinkingBudget is honored only by the native Anthropic backend: token
	// budget for extended thinking. 0 (the default) disables thinking.
	ThinkingBudget int `toml:"thinking_budget"`
	// ReasoningSummary asks the backend for reasoning summaries where the
	// wire protocol supports it (OpenAI-style reasoning.summary). Off by
	// default; honored only by the openai_compatible backend today. Unknown
	// request fields are ignored by compatible servers, so enabling this
	// against a backend that does not support it fails open.
	ReasoningSummary bool `toml:"reasoning_summary"`
	// ReasoningField chooses how prior reasoning is replayed to this
	// provider: "" or "auto" (the adapter's default: reasoning_content for
	// openai_compatible, thinking for ollama, items for openai_codex),
	// "reasoning_content", "reasoning" (openai_compatible only), or "off".
	ReasoningField string `toml:"reasoning_field,omitempty"`
	// StructuredOutput opts this provider in to JSON-schema/JSON-mode
	// response constraints (response_format / format on the wire). Default
	// false: ollama.com cloud silently ignores format and response_format
	// (verified 2026-09-03), and /api/show cannot distinguish enforcing
	// endpoints, so Marshal refuses to claim structured output unless it
	// is configured explicitly. Enable only against endpoints proven to
	// enforce format (e.g. a local Ollama server). Honored only by the
	// ollama native backend today.
	StructuredOutput bool `toml:"structured_output"`
	// TemperatureLocked marks a provider whose endpoint only accepts its own
	// fixed sampling temperature (e.g. Kimi's coding endpoint accepts only
	// temperature = 1.0). When set, Marshal suppresses any requested
	// temperature at request-build time (role defaults, preset values, and
	// per-agent overrides alike) and logs a warning once per provider.
	// Note: [providers.<name>] entries merge by whole-entry overwrite with
	// credential-only inheritance, so a project-level entry that redefines a
	// global provider without this flag resets it to false.
	TemperatureLocked bool `toml:"temperature_locked"`
}

// ExternalAgentAccount is one [external_agents.<name>.accounts.<account>]
// table: another sign-in for the same agent.
type ExternalAgentAccount struct {
	// Label is the name shown beside the agent's; the account's own when empty.
	Label string `toml:"label,omitempty" json:"label,omitempty"`
	// Person is the login of the person it belongs to, as the identity header
	// names them. It is a suggestion and never access control.
	Person string `toml:"person,omitempty" json:"person,omitempty"`
	// OwnerOnly lets only Person send messages on this sign-in. The daemon
	// enforces it for the Studio and its MCP clients. It is not a lock.
	OwnerOnly bool `toml:"owner_only,omitempty" json:"ownerOnly,omitempty"`
	// Dir is the absolute folder that holds this account's sign-in.
	Dir string `toml:"dir" json:"dir"`
}

// ExternalAgentConfig is one [external_agents.<name>] table: a program that
// speaks ACP v1 on its standard input and output. User-global only.
type ExternalAgentConfig struct {
	Label   string            `toml:"label,omitempty" json:"label,omitempty"`
	Command string            `toml:"command" json:"command"`
	Args    []string          `toml:"args,omitempty" json:"args,omitempty"`
	Env     map[string]string `toml:"env,omitempty" json:"-"`
	EnvPass []string          `toml:"env_pass,omitempty" json:"envPass,omitempty"`
	// Program is a program of the user's own that the command needs, and
	// ProgramEnv the variable that hands the command its absolute path. Both
	// are set or neither is.
	Program    string `toml:"program,omitempty" json:"program,omitempty"`
	ProgramEnv string `toml:"program_env,omitempty" json:"programEnv,omitempty"`
	AskMode    string `toml:"ask_mode,omitempty" json:"askMode,omitempty"`
	ActMode    string `toml:"act_mode,omitempty" json:"actMode,omitempty"`
	// Secrets are the variables whose values are kept in the key store, never
	// in this file. Names only: a value reaches the agent's process and
	// nothing else.
	Secrets []string `toml:"secrets,omitempty" json:"secrets,omitempty"`
	// Person is whose sign-in the agent's own is, as in an account.
	Person string `toml:"person,omitempty" json:"person,omitempty"`
	// OwnerOnly lets only Person send messages on the agent's own sign-in. The
	// daemon enforces it for the Studio and its MCP clients. It is not a lock.
	OwnerOnly bool `toml:"owner_only,omitempty" json:"ownerOnly,omitempty"`
	// Accounts are its other sign-ins, by name.
	Accounts map[string]ExternalAgentAccount `toml:"accounts,omitempty" json:"accounts,omitempty"`
	// Dir is the absolute folder that holds the agent's own sign-in, for an
	// agent Marshal runs from a folder of its own. Empty for any other.
	Dir string `toml:"dir,omitempty" json:"-"`
}

// ExternalAgentOwnFolder says the agent runs from a folder of Marshal's, given
// as an argument: true for agy.
func ExternalAgentOwnFolder(a ExternalAgentConfig) bool {
	program := a.Program
	if program == "" {
		program = a.Command
	}
	return filepath.Base(program) == "agy"
}

// ExternalAgentMainAccount is the folder name of such an agent's own sign-in,
// so no added account may take it.
const ExternalAgentMainAccount = "main"

// ExternalAgentAccountDir is the variable that moves the sign-in of the program
// an agent runs, or "" when Marshal knows none: CLAUDE_CONFIG_DIR for claude.
func ExternalAgentAccountDir(a ExternalAgentConfig) string {
	program := a.Program
	if program == "" {
		program = a.Command
	}
	switch filepath.Base(program) {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	}
	return ""
}

// SplitExternalAgent splits "claude@sam" into "claude" and "sam". An agent's own
// sign-in has no account.
func SplitExternalAgent(name string) (agent, account string) {
	agent, account, _ = strings.Cut(name, "@")
	return agent, account
}

// ValidExternalAgentName reports whether name has the shape an agent's name,
// or one of its accounts, takes.
func ValidExternalAgentName(name string) bool {
	return externalAgentName.MatchString(name)
}

// CheckExternalAgentOwner refuses a sign-in limited to its owner that does not
// say whose it is.
func CheckExternalAgentOwner(person string, ownerOnly bool) error {
	if ownerOnly && strings.TrimSpace(person) == "" {
		return errors.New("say whose account this is before limiting it to them")
	}
	return nil
}

// ExternalAgentAccountPath is the folder Marshal makes for a new account's
// sign-in: <data dir>/agent-accounts/<agent>/<account>.
func ExternalAgentAccountPath(home, agent, account string) string {
	return filepath.Join(DataDir(home), "agent-accounts", agent, account)
}

// externalAgentName is the accepted shape of an [external_agents.<name>] key.
var externalAgentName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// OCRConfig is the user-global [ocr] table. OCR is disabled by default: an
// empty table holds no profiles and grants nothing.
type OCRConfig struct {
	Profiles map[string]OCRProfileConfig `toml:"profiles,omitempty" json:"profiles,omitempty"`
}

// OCRProfileConfig is one [ocr.profiles.<name>] table: one trusted Open Code
// Review runner (D2). User-global only — a project config can neither add a
// profile nor widen one's grants.
type OCRProfileConfig struct {
	// Binary is the one trusted absolute executable and BinarySHA256 its
	// pinned digest. Version is the exact OCR version the profile accepts.
	Binary       string `toml:"binary,omitempty" json:"binary,omitempty"`
	BinarySHA256 string `toml:"binary_sha256,omitempty" json:"binarySha256,omitempty"`
	Version      string `toml:"version,omitempty" json:"version,omitempty"`
	// Provider, Model and Endpoint name one OpenAI-compatible chat endpoint,
	// including a local one.
	Provider string `toml:"provider,omitempty" json:"provider,omitempty"`
	Model    string `toml:"model,omitempty" json:"model,omitempty"`
	Endpoint string `toml:"endpoint,omitempty" json:"endpoint,omitempty"`
	// SecretEnv names the host environment variable that supplies the API key
	// at invocation. Its value is never stored in this file or in the digest.
	SecretEnv string `toml:"secret_env,omitempty" json:"secretEnv,omitempty"`
	// Rule is an optional trusted rule file and RuleSHA256 its pinned digest.
	Rule       string `toml:"rule,omitempty" json:"rule,omitempty"`
	RuleSHA256 string `toml:"rule_sha256,omitempty" json:"ruleSha256,omitempty"`
	// Projects are the canonical absolute project roots this profile is
	// explicitly allowed on.
	Projects []string `toml:"projects,omitempty" json:"projects,omitempty"`
	// MaxTokens is the token budget of one run, Concurrency how many groups it
	// reads at once, and TimeoutMinutes how long it may take. Zero is today's
	// value (150000, 2 and ten minutes).
	MaxTokens      int `toml:"max_tokens,omitempty" json:"maxTokens,omitempty"`
	Concurrency    int `toml:"concurrency,omitempty" json:"concurrency,omitempty"`
	TimeoutMinutes int `toml:"timeout_minutes,omitempty" json:"timeoutMinutes,omitempty"`
}

// ocrProfileName is the accepted shape of an [ocr.profiles.<name>] alias.
var ocrProfileName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// OCRProfile is the named user-global profile, when it is configured: the
// error says what is wrong with its shape. Whether it is allowed for one
// project, and whether its binary and rule still hash to their digests, is
// settled at invocation (internal/ocr.ResolveProfile).
func (c Config) OCRProfile(name string) (OCRProfileConfig, error) {
	if !ocrProfileName.MatchString(name) {
		return OCRProfileConfig{}, fmt.Errorf("ocr profile name %q must be lower-case letters, digits and dashes", name)
	}
	p, ok := c.OCR.Profiles[name]
	if !ok {
		return OCRProfileConfig{}, fmt.Errorf("ocr profile %q is not configured", name)
	}
	if p.Binary == "" {
		return OCRProfileConfig{}, fmt.Errorf("ocr profile %q has no binary", name)
	}
	return p, nil
}

// ExternalAgent is the named agent, when it is configured and usable: the
// error says what is wrong with it. A name of the form "<agent>@<account>"
// resolves that account of the agent: the copy carries the account's folder
// in the variable that moves the agent's sign-in, and its title names it.
func (c Config) ExternalAgent(name string) (ExternalAgentConfig, error) {
	agentName, accountName := SplitExternalAgent(name)
	if !externalAgentName.MatchString(agentName) {
		return ExternalAgentConfig{}, fmt.Errorf("external agent name %q must be lower-case letters, digits and dashes", agentName)
	}
	if agentName == "marshal" {
		return ExternalAgentConfig{}, errors.New(`external agent name "marshal" is Marshal's own`)
	}
	a, ok := c.ExternalAgents[agentName]
	if !ok {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q is not configured", agentName)
	}
	if a.Command == "" {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q has no command", agentName)
	}
	if err := checkExternalAgentPath(agentName, "command", a.Command); err != nil {
		return ExternalAgentConfig{}, err
	}
	if a.Program == "" && a.ProgramEnv != "" {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q sets program_env without program", agentName)
	}
	if a.Program != "" && a.ProgramEnv == "" {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q sets program without program_env", agentName)
	}
	if a.Program != "" {
		if err := checkExternalAgentPath(agentName, "program", a.Program); err != nil {
			return ExternalAgentConfig{}, err
		}
		if _, twice := a.Env[a.ProgramEnv]; twice {
			return ExternalAgentConfig{}, fmt.Errorf("external agent %q sets %s twice", agentName, a.ProgramEnv)
		}
		for _, pass := range a.EnvPass {
			if pass == a.ProgramEnv {
				return ExternalAgentConfig{}, fmt.Errorf("external agent %q sets %s twice", agentName, a.ProgramEnv)
			}
		}
	}
	if err := checkExternalAgentSecrets(agentName, a); err != nil {
		return ExternalAgentConfig{}, err
	}
	if ExternalAgentOwnFolder(a) {
		if err := checkExternalAgentOwnFolder(agentName, a); err != nil {
			return ExternalAgentConfig{}, err
		}
	}
	if accountName == "" {
		if ExternalAgentOwnFolder(a) && (a.Dir == "" || !filepath.IsAbs(a.Dir)) {
			return ExternalAgentConfig{}, fmt.Errorf(
				"external agent %q needs a folder of its own. Set one up with: marshal agents login %s",
				agentName, agentName)
		}
		if err := CheckExternalAgentOwner(a.Person, a.OwnerOnly); err != nil {
			return ExternalAgentConfig{}, err
		}
		return a, nil
	}
	return resolveExternalAgentAccount(agentName, a, accountName)
}

// externalAgentOwnFolderArgs are the arguments an agent that runs from its own
// folder may not set itself: Marshal decides the folder, and the agent's mode.
var externalAgentOwnFolderArgs = []string{
	"--dangerously-skip-permissions", "--gemini-dir", "--gemini_dir",
	"--app-data-dir", "--app_data_dir",
}

// checkExternalAgentOwnFolder refuses an entry of an agent Marshal runs from a
// folder of its own that would override the folder or ask nothing.
func checkExternalAgentOwnFolder(name string, a ExternalAgentConfig) error {
	for _, arg := range a.Args {
		for _, flag := range externalAgentOwnFolderArgs {
			if arg == flag || strings.HasPrefix(arg, flag+"=") {
				return fmt.Errorf("external agent %q: Marshal runs it from a folder of its own, so its args may not set %s", name, flag)
			}
		}
	}
	if a.AskMode == "auto" || a.ActMode == "auto" {
		return fmt.Errorf("external agent %q: Marshal runs it from a folder of its own, so its modes may not be \"auto\"", name)
	}
	return nil
}

// resolveExternalAgentAccount is the copy of a that runs one account: the
// account's folder in the variable that moves the agent's sign-in, and its
// title naming the account. The agent's own environment is never changed.
func resolveExternalAgentAccount(agentName string, a ExternalAgentConfig, accountName string) (ExternalAgentConfig, error) {
	if !externalAgentName.MatchString(accountName) {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q has no account %q", agentName, accountName)
	}
	ownFolder := ExternalAgentOwnFolder(a)
	dirVar := ExternalAgentAccountDir(a)
	if dirVar == "" && !ownFolder {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q has no account sign-in folder", agentName)
	}
	account, ok := a.Accounts[accountName]
	if !ok {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q has no account %q", agentName, accountName)
	}
	if account.Dir == "" || !filepath.IsAbs(account.Dir) {
		return ExternalAgentConfig{}, fmt.Errorf("external agent %q account %q: dir must be an absolute path", agentName, accountName)
	}
	if err := CheckExternalAgentOwner(account.Person, account.OwnerOnly); err != nil {
		return ExternalAgentConfig{}, err
	}
	if ownFolder {
		// An agent with a folder of its own takes the account's folder as its
		// own: no variable moves its sign-in.
		a.Dir = account.Dir
		label := account.Label
		if label == "" {
			label = accountName
		}
		a.Label = fmt.Sprintf("%s (%s)", a.Title(agentName), label)
		a.Person = account.Person
		a.OwnerOnly = account.OwnerOnly
		a.Accounts = nil
		return a, nil
	}
	env := make(map[string]string, len(a.Env)+1)
	for name, value := range a.Env {
		if name == dirVar {
			continue
		}
		env[name] = value
	}
	env[dirVar] = account.Dir
	envPass := make([]string, 0, len(a.EnvPass))
	for _, name := range a.EnvPass {
		if name == dirVar {
			continue
		}
		envPass = append(envPass, name)
	}
	a.Env = env
	a.EnvPass = envPass
	label := account.Label
	if label == "" {
		label = accountName
	}
	a.Label = fmt.Sprintf("%s (%s)", a.Title(agentName), label)
	// The copy runs this account, so it answers whose account it is and
	// whether only that person may send on it.
	a.Person = account.Person
	a.OwnerOnly = account.OwnerOnly
	a.Accounts = nil
	return a, nil
}

// externalAgentSecretName is the accepted shape of a variable whose value is
// kept in the key store: a name an environment can carry.
var externalAgentSecretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedSecretName reports whether a variable decides how a program is
// loaded or where Marshal is. Such a name is the environment's to give, not a
// key the user sets for one agent.
func reservedSecretName(name string) bool {
	if name == "PATH" || name == "HOME" {
		return true
	}
	return strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_") ||
		strings.HasPrefix(name, "MARSHAL_")
}

// checkExternalAgentSecrets refuses a secret that is not a variable's name,
// one the agent's own environment also sets, and one that would change how a
// program is loaded or where Marshal is.
func checkExternalAgentSecrets(name string, a ExternalAgentConfig) error {
	for _, secret := range a.Secrets {
		if !externalAgentSecretName.MatchString(secret) {
			return fmt.Errorf("external agent %q: secret %q is not a variable name", name, secret)
		}
		if _, twice := a.Env[secret]; twice {
			return fmt.Errorf("external agent %q sets %s twice", name, secret)
		}
		twice := false
		for _, pass := range a.EnvPass {
			if pass == secret {
				twice = true
				break
			}
		}
		if !twice && a.ProgramEnv == secret {
			twice = true
		}
		if twice {
			return fmt.Errorf("external agent %q sets %s twice", name, secret)
		}
		if reservedSecretName(secret) {
			return fmt.Errorf("external agent %q may not keep %s as a secret", name, secret)
		}
	}
	return nil
}

// checkExternalAgentPath refuses a relative path that carries a directory
// separator: a command and a program are either a name to find on PATH or an
// absolute path, so a bare "./agent" cannot depend on the launch directory.
func checkExternalAgentPath(name, field, value string) error {
	if filepath.IsAbs(value) || !strings.ContainsRune(value, filepath.Separator) {
		return nil
	}
	return fmt.Errorf("external agent %q: %s must be a name or an absolute path", name, field)
}

// Title is the agent's label, or its name when it has none.
func (a ExternalAgentConfig) Title(name string) string {
	if a.Label != "" {
		return a.Label
	}
	return name
}

type LoadOptions struct {
	HomeDir       string
	WorkingDir    string
	TrustResolver trust.Resolver
	Trusted       *bool
	// SkipProjectConfig loads defaults + user config only. Used by the
	// interactive TUI's two-phase load: the trust question moves inline, so
	// the project config must not be merged before the answer.
	SkipProjectConfig bool
}
