package config

import (
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
)

// sandboxFile is the TOML-mirror nullable form of SandboxConfig, used both
// by configFile (load path) and by SaveProjectConfig (save path) so all
// mirror copies share a single definition — adding/renaming a SandboxConfig
// field requires editing just this struct plus SandboxConfig itself, plus
// the merge block.
type sandboxFile struct {
	Backend           *string `toml:"backend"`
	MemoryLimitMB     *int    `toml:"memory_limit_mb"`
	CPUSeconds        *int    `toml:"cpu_seconds"`
	MaxProcesses      *int    `toml:"max_processes"`
	FileSizeLimitMB   *int    `toml:"file_size_limit_mb"`
	ContainerRuntime  *string `toml:"container_runtime"`
	ContainerImage    *string `toml:"container_image"`
	AllowFallback     *bool   `toml:"allow_fallback"`
	UnsafePassthrough *bool   `toml:"unsafe_passthrough"`
	// Slices are held as *[]string so the three states the save path must
	// distinguish survive an encode: nil = key absent, &[]string{} = the key
	// is present and empty, and a pointer to items = a real list. A bare
	// []string cannot express "absent" — go-toml/v2 emits a nil slice as
	// "[]", so an ordinary save wrote env_allowlist = [] (and
	// floor_commands = [], parent_question_roles = []) for keys the file had
	// never carried, and on the next load that empty array overrode the
	// non-empty default. Every scalar in this file is already a pointer for
	// exactly this reason; the slices were the oversight.
	EnvAllowlist *[]string `toml:"env_allowlist"`
	EnvDenylist  *[]string `toml:"env_denylist"`
}

type fileProject struct {
	Name      *string  `toml:"name"`
	Languages []string `toml:"languages"`
}

type fileCommands struct {
	Test   *string `toml:"test"`
	Format *string `toml:"format"`
	Vet    *string `toml:"vet"`
}

type fileProfile struct {
	Default      *string `toml:"default"`
	ActivePreset *string `toml:"active_preset"`
}

type fileAgent struct {
	Provider                 *string           `toml:"provider"`
	Model                    *string           `toml:"model"`
	MaxToolIterations        *int              `toml:"max_tool_iterations"`
	MaxRetries               *int              `toml:"max_retries"`
	MaxTurnContextTokens     *int              `toml:"max_turn_context_tokens"`
	ReconnectMaxWaitSeconds  *int              `toml:"reconnect_max_wait_seconds"`
	IdleTimeoutSeconds       *int              `toml:"idle_timeout_seconds"`
	RequestCeilingSeconds    *int              `toml:"request_ceiling_seconds"`
	MaxToolResultChars       *int              `toml:"max_tool_result_chars"`
	MaxStructuredOutputChars *int              `toml:"max_structured_output_chars"`
	PlanFirst                *bool             `toml:"plan_first"`
	NarrationPrompt          *bool             `toml:"narration_prompt"`
	IntentNudge              *bool             `toml:"intent_nudge"`
	SubtaskIterations        *int              `toml:"subtask_iterations"`
	ApprovalMode             *string           `toml:"approval_mode"`
	Mode                     *interaction.Mode `toml:"mode"`
	Auto                     *bool             `toml:"auto"`
	HistoryBudgetTokens      *int              `toml:"history_budget_tokens"`
	ParseRepairFeedback      *bool             `toml:"parse_repair_feedback"`
	VerificationGate         *bool             `toml:"verification_gate"`
	MaxTouchedFileBytes      *int              `toml:"max_touched_file_bytes"`
	ThinkingBudgetMargin     *int              `toml:"thinking_budget_margin"`
	MaxConcurrentSubagents   *int              `toml:"max_concurrent_subagents"`
}

// fileCustomAgent is the TOML-mirror form of routing.CustomAgent. Every
// field preserves presence so an absent value (inherit) stays distinct from
// an explicit false or Ask.
type fileCustomAgent struct {
	Name                   string                `toml:"name"`
	Preset                 string                `toml:"preset,omitempty"`
	Model                  string                `toml:"model,omitempty"`
	SystemPrompt           string                `toml:"system_prompt,omitempty"`
	ToolDenylist           []string              `toml:"tool_denylist,omitempty"`
	Mode                   *interaction.Mode     `toml:"mode,omitempty"`
	Auto                   *bool                 `toml:"auto,omitempty"`
	ApprovalMode           *string               `toml:"approval_mode,omitempty"`
	MaxIterations          int                   `toml:"max_iterations,omitempty"`
	MaxIterationsUnlimited bool                  `toml:"max_iterations_unlimited,omitempty"`
	Context                routing.ContextBudget `toml:"context,omitempty"`
	Temperature            *float64              `toml:"temperature,omitempty"`
	Thinking               string                `toml:"thinking,omitempty"`
}

type filePrivacy struct {
	RemoteProvidersAllowed *bool `toml:"remote_providers_allowed"`
	RedactSecrets          *bool `toml:"redact_secrets"`
	IncludeGitignoredFiles *bool `toml:"include_gitignored_files"`
	ModelsDevEnrichment    *bool `toml:"models_dev_enrichment"`
	// RemoteLimitDiscovery is only observed, never applied: the third-party
	// limits table it controlled was removed. Keeping the field lets the
	// loader warn about it instead of dropping a user's explicit opt-out in
	// silence. Save writes a fresh filePrivacy without it, so the dead key
	// disappears on the next save.
	RemoteLimitDiscovery *bool `toml:"remote_limit_discovery"`
}

type fileIndexing struct {
	UseTreesitter          *bool    `toml:"use_treesitter"`
	UseEmbeddings          *bool    `toml:"use_embeddings"`
	SummariseFiles         *bool    `toml:"summarise_files"`
	Ignore                 []string `toml:"ignore"`
	MaxIndexableFileBytes  *int64   `toml:"max_indexable_file_bytes"`
	MaxTotalContentBytes   *int64   `toml:"max_total_content_bytes"`
	MaxSearchableFileBytes *int64   `toml:"max_searchable_file_bytes"`
	Watch                  *bool    `toml:"watch"`
	WatchDebounceMs        *int     `toml:"watch_debounce_ms"`
	EmbeddingModel         *string  `toml:"embedding_model"`
	EmbeddingPreset        *string  `toml:"embedding_preset"`
}

type fileSkills struct {
	Autoload                []string `toml:"autoload"`
	MaxActive               *int     `toml:"max_active"`
	BodyFullTurns           *int     `toml:"body_full_turns"`
	LoadGateThresholdTokens *int     `toml:"load_gate_threshold_tokens"`
	// A bare slice is enough here: unset and an empty list both mean "no
	// preference", so the key carries no presence a pointer would have to
	// preserve (contrast sandbox.env_allowlist, where [] differs from absent).
	PreferShared []string `toml:"prefer_shared,omitempty"`
}

// fileImages mirrors ImagesConfig with nullable fields, so a project
// [images] table overrides only the keys it names.
type fileImages struct {
	MaxInputBytes   *int64 `toml:"max_input_bytes"`
	MaxStoredBytes  *int   `toml:"max_stored_bytes"`
	MaxEdge         *int   `toml:"max_edge"`
	JPEGQuality     *int   `toml:"jpeg_quality"`
	MaxPerMessage   *int   `toml:"max_per_message"`
	MaxRequestBytes *int64 `toml:"max_request_bytes"`
	MaxStoreBytes   *int64 `toml:"max_store_bytes"`
	RetainDays      *int   `toml:"retain_days"`
}

type fileShell struct {
	DefaultTimeoutSeconds *int          `toml:"default_timeout_seconds"`
	ForegroundWaitSeconds *int          `toml:"foreground_wait_seconds"`
	MaxOutputBytes        *int          `toml:"max_output_bytes"`
	MaxBackgroundJobs     *int          `toml:"max_background_jobs"`
	BackgroundRetention   *string       `toml:"background_retention"`
	AllowNetwork          *bool         `toml:"allow_network"`
	AutoApprove           *bool         `toml:"auto_approve"`
	GuardrailDynamicArgv0 *string       `toml:"guardrail_dynamic_argv0"`
	FloorCommands         *[]string     `toml:"floor_commands"`
	Allow                 *CommandRules `toml:"allow"`
	Confirm               *CommandRules `toml:"confirm"`
	Deny                  *PatternRules `toml:"deny"`
	Sandbox               *sandboxFile  `toml:"sandbox"`
}

type fileTools struct {
	Shell *fileShell `toml:"shell"`
}

type fileWeb struct {
	Enabled        *bool   `toml:"enabled"`
	FetchTimeout   *string `toml:"fetch_timeout"`
	SearchProvider *string `toml:"search_provider"`
	SearchURL      *string `toml:"search_url"`
	SearchKey      *string `toml:"search_key"`
}

type fileDaemon struct {
	IdleSessionTimeout *string `toml:"idle_session_timeout"`
	Egress             *bool   `toml:"egress"`
	// StudioAddr, JoinURL, JoinName and JoinCAFile are retired (one-daemon
	// D10, D6): read only to be named in DaemonConfig.Retired.
	StudioAddr *string `toml:"studio_addr"`
	WebListen  *string `toml:"web_listen"`
	WebGroup   *string `toml:"web_group"`
	WebURL     *string `toml:"web_url"`
	// The proxy's identity headers and its secret (who-did-what D1, D2).
	WebIdentityHeader     *string `toml:"web_identity_header"`
	WebIdentityNameHeader *string `toml:"web_identity_name_header"`
	WebProxySecret        *string `toml:"web_proxy_secret"`
	PreviewListen         *string `toml:"preview_listen"`
	PreviewURL            *string `toml:"preview_url"`
	ProjectsDir           *string `toml:"projects_dir"`
	// AgentTransport is "socket" (the default) or "pipe": how a host agent and
	// a project child are run (fast restart, R1 decision 9).
	AgentTransport *string `toml:"agent_transport"`
	// StudioDrainControl is the destination's opt-in to the Studio's durable
	// restart actions ([daemon] studio_drain_control): read when the daemon is
	// installed, never at request time.
	StudioDrainControl *bool `toml:"studio_drain_control"`
	// AuditRetentionDays is [daemon] audit_retention_days: how long an audit
	// log month file is kept. Zero keeps everything (who-did-what D4).
	AuditRetentionDays *int    `toml:"audit_retention_days"`
	JoinURL            *string `toml:"join_url"`
	JoinName           *string `toml:"join_name"`
	JoinCAFile         *string `toml:"join_ca_file"`
}

type fileDesktop struct {
	Enabled          *bool    `toml:"enabled"`
	Mode             *string  `toml:"mode"`
	Headless         *bool    `toml:"headless"`
	CDPURL           *string  `toml:"cdp_url"`
	URLAllowlist     []string `toml:"url_allowlist"`
	URLDenylist      []string `toml:"url_denylist"`
	DefaultTimeout   *string  `toml:"default_timeout"`
	ScreenshotFormat *string  `toml:"screenshot_format"`
}

type fileCapture struct {
	Enabled *bool   `toml:"enabled"`
	Backend *string `toml:"backend"`
	Timeout *string `toml:"timeout"`
}

type fileSwarmBudget struct {
	MaxFixRounds   *int           `toml:"max_fix_rounds"`
	MaxTotalTokens *int           `toml:"max_total_tokens"`
	ToolIters      map[string]int `toml:"tool_iters"`
}

type fileSwarm struct {
	Budget *fileSwarmBudget `toml:"budget"`
}

type fileSDD struct {
	AutoWorktree    *bool          `toml:"auto_worktree"`
	MaxFixRounds    *int           `toml:"max_fix_rounds"`
	DispatchRetries *int           `toml:"dispatch_retries"`
	PlansDir        *string        `toml:"plans_dir"`
	VerifyTimeoutMS *int           `toml:"verify_timeout_ms"`
	CleanupAtStart  *bool          `toml:"cleanup_at_start"`
	MaxTotalTokens  *int           `toml:"max_total_tokens"`
	Verify          *fileSDDVerify `toml:"verify"`
}

type fileSDDVerify struct {
	Build *string `toml:"build"`
	Test  *string `toml:"test"`
}

type fileWorktreeSeed struct {
	Path *string `toml:"path"`
	Mode *string `toml:"mode"`
}

type fileWorktreeSetupHook struct {
	Command        *string `toml:"command"`
	TimeoutSeconds *int    `toml:"timeout_seconds"`
}

type fileWorktree struct {
	Seed       []fileWorktreeSeed      `toml:"seed"`
	SetupHooks []fileWorktreeSetupHook `toml:"setup_hook"`
}

type fileMCPServer struct {
	Command *string           `toml:"command"`
	Args    []string          `toml:"args"`
	Env     map[string]string `toml:"env"`
	Trust   *string           `toml:"trust"`
	URL     *string           `toml:"url"`
	Headers map[string]string `toml:"headers"`
	Type    *string           `toml:"type"`
	Auth    *string           `toml:"auth"`
}

type fileMCP struct {
	Servers                  map[string]fileMCPServer `toml:"servers"`
	Policies                 map[string]string        `toml:"policies"`
	DisclosureThresholdTools *int                     `toml:"disclosure_threshold_tools"`
}

type fileTitling struct {
	Enabled   *bool `toml:"enabled"`
	TimeoutMs *int  `toml:"timeout_ms"`
}

type fileWatch struct {
	ResumeEnabled *bool `toml:"resume_enabled"`
}

type filePostmortem struct {
	OnExit *string `toml:"on_exit"`
}

type fileLearning struct {
	PreferenceInference *bool `toml:"preference_inference"`
}

type fileSnapshots struct {
	Enabled           *bool  `toml:"enabled"`
	RetentionDays     *int   `toml:"retention_days"`
	MaxFileBytes      *int   `toml:"max_file_bytes"`
	WorkspaceMaxBytes *int64 `toml:"workspace_max_bytes"`
	GlobalMaxBytes    *int64 `toml:"global_max_bytes"`
}

type fileHistory struct {
	Enabled *bool `toml:"enabled"`
}

type fileTUI struct {
	Theme        *string           `toml:"theme"`
	Depth        *string           `toml:"depth"`
	Palette      map[string]string `toml:"palette"`
	Mode         *string           `toml:"mode"`
	MouseCapture *bool             `toml:"mouse_capture"`
	SidePanel    *fileSidePanel    `toml:"side_panel"`
	Suggestions  *string           `toml:"suggestions"`
	Transcript   *fileTranscript   `toml:"transcript"`
	LiveBox      *fileLiveBox      `toml:"live_box"`
}

// fileLiveBox mirrors the retired [tui.live_box] table, as fileTranscript
// mirrors [tui.transcript]. Its key still parses so existing files load; it
// does nothing, and Diagnose says so.
type fileLiveBox struct {
	Layout *string `toml:"layout"`
}

// fileTranscript mirrors the retired [tui.transcript] table. Its keys still
// parse so existing files load; they do nothing, and Diagnose says so.
type fileTranscript struct {
	Density           *string `toml:"density"`
	FoldFinishedTasks *bool   `toml:"fold_finished_tasks"`
}

type fileSidePanel struct {
	Enabled  *bool    `toml:"enabled"`
	MinWidth *int     `toml:"min_width"`
	WidthPct *int     `toml:"width_pct"`
	MinCols  *int     `toml:"min_cols"`
	MaxCols  *int     `toml:"max_cols"`
	Hidden   []string `toml:"hidden"`
}

type filePermissions struct {
	Rules []PermissionRule `toml:"rules"`
}

type fileDiagnostics struct {
	Commands map[string]string `toml:"commands"`
}

type fileHookEntry struct {
	ID          *string   `toml:"id"`
	Name        *string   `toml:"name"`
	Description *string   `toml:"description"`
	Event       *string   `toml:"event"`
	Matcher     *string   `toml:"matcher"`
	Paths       *[]string `toml:"paths"`
	Exclude     *[]string `toml:"exclude"`
	Command     *string   `toml:"command"`
	DataAccess  *string   `toml:"data_access"`
	TimeoutMS   *int      `toml:"timeout_ms"`
	Enabled     *bool     `toml:"enabled"`
	OnError     *string   `toml:"on_error"`
}

type fileHookBuiltin struct {
	Enabled *bool `toml:"enabled"`
}

type fileHooks struct {
	Enabled          *bool                      `toml:"enabled"`
	FailClosed       *bool                      `toml:"fail_closed"`
	MaxContinuations *int                       `toml:"max_continuations"`
	Visibility       *string                    `toml:"visibility"`
	Builtin          map[string]fileHookBuiltin `toml:"builtin"`
	Entries          []fileHookEntry            `toml:"entries"`
	// entryUnknown holds each entry's unrecognised settings, aligned with
	// Entries. It is unexported so the TOML mirror ignores it; marshalConfigFile
	// re-injects the keys into the encoded row so a rejected row stays rejected
	// instead of reloading as a valid legacy hook.
	entryUnknown []map[string]any
}

type fileModels struct {
	Default   *string                          `toml:"default"`
	Fast      *string                          `toml:"fast"`
	Reviewer  *string                          `toml:"reviewer"`
	Marshal   *string                          `toml:"marshal"`
	Thread    *string                          `toml:"thread"`
	Overrides map[string]routing.ModelOverride `toml:"overrides"`
	// Presets is the legacy model table. It is still read (and hoisted) so an
	// unmigrated file loads, and it is only written while it is non-empty.
	Presets map[string]routing.ModelSpec `toml:"presets"`
}

type fileAgentEntry struct {
	Context routing.ContextBudget `toml:"context"`
}

type fileRollover struct {
	Enabled                 *bool            `toml:"enabled"`
	Policy                  *string          `toml:"policy"`
	ContextPercentThreshold *int             `toml:"context_percent_threshold"`
	TurnCountThreshold      *int             `toml:"turn_count_threshold"`
	TokenCounter            *string          `toml:"token_counter"`
	DigestModel             *string          `toml:"digest_model"`
	DigestProvider          *string          `toml:"digest_provider"`
	RecallToolEnabled       *string          `toml:"recall_tool_enabled"`
	Retention               *string          `toml:"retention"`
	BlobThresholdBytes      *int             `toml:"blob_threshold_bytes"`
	Calibration             *fileCalibration `toml:"calibration"`
}

type fileCalibration struct {
	Enabled *bool `toml:"enabled"`
}

type fileSession struct {
	Rollover *fileRollover `toml:"rollover"`
}

type fileLSPServer struct {
	Command  *string  `toml:"command"`
	Args     []string `toml:"args"`
	Disabled *bool    `toml:"disabled"`
}

type fileLSP struct {
	Enabled *bool                    `toml:"enabled"`
	Servers map[string]fileLSPServer `toml:"servers"`
}

type fileScratchpad struct {
	MaxEntries          *int `toml:"max_entries"`
	MaxTotalTokens      *int `toml:"max_total_tokens"`
	MaxEntryTokens      *int `toml:"max_entry_tokens"`
	ProjectionMaxTokens *int `toml:"projection_max_tokens"`
}

type configFile struct {
	Project     *fileProject     `toml:"project"`
	Commands    *fileCommands    `toml:"commands"`
	Profile     *fileProfile     `toml:"profile"`
	Agent       *fileAgent       `toml:"agent"`
	Privacy     *filePrivacy     `toml:"privacy"`
	Indexing    *fileIndexing    `toml:"indexing"`
	Tools       *fileTools       `toml:"tools"`
	Web         *fileWeb         `toml:"web"`
	Desktop     *fileDesktop     `toml:"desktop"`
	Capture     *fileCapture     `toml:"capture"`
	Daemon      *fileDaemon      `toml:"daemon"`
	Swarm       *fileSwarm       `toml:"swarm"`
	SDD         *fileSDD         `toml:"sdd"`
	Worktree    *fileWorktree    `toml:"worktree"`
	MCP         *fileMCP         `toml:"mcp"`
	Snapshots   *fileSnapshots   `toml:"snapshots"`
	Titling     *fileTitling     `toml:"titling"`
	Watch       *fileWatch       `toml:"watch"`
	Postmortem  *filePostmortem  `toml:"postmortem"`
	Learning    *fileLearning    `toml:"learning"`
	History     *fileHistory     `toml:"history"`
	TUI         *fileTUI         `toml:"tui"`
	Permissions *filePermissions `toml:"permissions"`
	Diagnostics *fileDiagnostics `toml:"diagnostics"`
	Hooks       *fileHooks       `toml:"hooks"`
	Session     *fileSession     `toml:"session"`
	Skills      *fileSkills      `toml:"skills"`
	Images      *fileImages      `toml:"images"`
	// Providers stays a plain map: nil already distinguishes absent/present.
	Providers map[string]ProviderConfig `toml:"providers"`
	Models    *fileModels               `toml:"models"`
	// AgentProfilesRaw is decoded as raw tables so bare-string values
	// (e.g. planner = "reasoning") are preserved as strings rather than
	// failing to decode into RoleBinding. The conversion to typed
	// RoleBinding values happens in merge().
	AgentProfilesRaw map[string]map[string]any `toml:"agent_profiles"`
	// CustomAgents mirrors config.CustomAgents for the file layer.
	CustomAgents map[string]fileCustomAgent `toml:"custom_agents"`
	// ExternalAgents mirrors config.ExternalAgents. It stays a plain map for
	// the same reason Providers does: nil already distinguishes absent from
	// present. User-global only, so LoadLayers strips it from a project file
	// before the merge.
	ExternalAgents map[string]ExternalAgentConfig `toml:"external_agents"`
	// OCR mirrors config.OCR. User-global only, so LoadLayers strips it from
	// a project file before the merge.
	OCR        *fileOCR                             `toml:"ocr"`
	Agents     map[routing.AgentRole]fileAgentEntry `toml:"agents"`
	LSP        *fileLSP                             `toml:"lsp"`
	Scratchpad *fileScratchpad                      `toml:"scratchpad"`
	Budgets    *fileBudgets                         `toml:"budgets"`
	// Credentials mirrors config.CredentialsConfig. User-global only, like
	// [budgets]: LoadLayers strips it from a project file before the merge.
	Credentials *fileCredentials `toml:"credentials"`
	// Verification mirrors config.VerificationConfig. User-global only, like
	// [external_agents]: LoadLayers strips it from a project file before the
	// merge so a repository cannot approve a command on the user's machine.
	Verification *fileVerification `toml:"verification"`

	// hooksRaw is the decoded [hooks] table, kept unexported so it is never
	// serialized. It lets captureHookLayer see unknown keys that the typed
	// mirror drops, and keep them for diagnostics.
	hooksRaw map[string]any
}

type fileCredentials struct {
	AgentKeys *string `toml:"agent_keys"`
	SignIns   *string `toml:"sign_ins"`
}

// fileOCR is the TOML-mirror form of OCRConfig.
type fileOCR struct {
	Profiles map[string]OCRProfileConfig `toml:"profiles"`
}

type fileVerification struct {
	Profiles []fileVerificationProfile `toml:"profiles"`
}

type fileVerificationProfile struct {
	Name           string   `toml:"name"`
	Command        []string `toml:"command"`
	Projects       []string `toml:"projects"`
	TimeoutSeconds int      `toml:"timeout_seconds,omitempty"`
	Capability     string   `toml:"capability,omitempty"`
	Image          string   `toml:"image,omitempty"`
	Cases          []string `toml:"cases,omitempty"`
}

type fileBudgets struct {
	DailyUSD    *float64 `toml:"daily_usd"`
	PerAgentUSD *float64 `toml:"per_agent_usd"`
	OnDailyCap  *string  `toml:"on_daily_cap"`
	OnAgentCap  *string  `toml:"on_agent_cap"`
}
