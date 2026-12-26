package config

import (
	"time"

	"marshal/internal/interaction"
	"marshal/internal/limits"
	"marshal/internal/llm/routing"
)

func Default() Config {
	cfg := Config{
		Project: ProjectConfig{
			Name:      "marshal",
			Languages: []string{"go", "markdown"},
		},
		Commands: CommandsConfig{
			Test:   "go test ./...",
			Format: "gofmt -w .",
			Vet:    "go vet ./...",
		},
		Agent: AgentConfig{
			NarrationPrompt:        true,
			IntentNudge:            true,
			Mode:                   interaction.ModeAct,
			Auto:                   false,
			MaxTouchedFileBytes:    65536, // 64 KiB
			MaxConcurrentSubagents: 3,
			// Preserve the long-standing fixed +4096 Anthropic thinking
			// headroom as the default margin. 0 would switch to the auto
			// formula, changing behavior for existing setups.
			ThinkingBudgetMargin: 4096,
		},
		Privacy: PrivacyConfig{
			RemoteProvidersAllowed: false,
			RedactSecrets:          true,
			IncludeGitignoredFiles: false,
		},
		Skills: SkillsConfig{
			Autoload:                []string{"using-skills"},
			MaxActive:               8,
			BodyFullTurns:           3,
			LoadGateThresholdTokens: 131072,
		},
		Images: ImagesConfig{
			MaxInputBytes:   20971520,
			MaxStoredBytes:  4194304,
			MaxEdge:         1568,
			JPEGQuality:     85,
			MaxPerMessage:   10,
			MaxRequestBytes: 12582912,
			MaxStoreBytes:   536870912,
			RetainDays:      14,
		},
		Indexing: IndexingConfig{
			UseTreesitter:  false,
			UseEmbeddings:  false,
			SummariseFiles: false,
			// The bare names below are matched against the basename as well as
			// the relative path, so each prunes at any depth. They cover
			// dependency caches, toolchain installs and model/Steam payloads
			// that a home-directory workspace holds in bulk and that no index
			// should read.
			//
			// These defaults are additive at merge time (see merge.unionStrings):
			// an indexing.ignore list a user or project file supplies extends
			// this one, it does not replace it.
			Ignore: []string{
				"node_modules/**", "vendor/**", "dist/**", ".git/**",
				".cache", ".lmstudio", ".cargo", ".rustup", ".gradle", ".m2",
				".npm", ".venv", "venv", "__pycache__", "target", ".next",
				".turbo", "Steam",
				"*.safetensors", "*.gguf", "*.onnx", "*.pak", "*.iso", "*.dmg",
			},
			MaxIndexableFileBytes:  2 * 1024 * 1024, // 2 MiB
			MaxTotalContentBytes:   limits.MaxTotalContentBytes,
			MaxSearchableFileBytes: 1 * 1024 * 1024, // 1 MiB
		},
		Models: ModelsConfig{
			Overrides: map[string]routing.ModelOverride{},
		},
		CustomAgents: map[string]routing.CustomAgent{},
		Agents:       map[routing.AgentRole]AgentRoleConfig{},
		Tools: ToolsConfig{
			Shell: ShellToolConfig{
				DefaultTimeoutSeconds: 120,
				ForegroundWaitSeconds: 10,
				MaxOutputBytes:        200000,
				MaxBackgroundJobs:     25,
				BackgroundRetention:   8 * time.Hour,
				AllowNetwork:          false,
				Allow:                 CommandRules{Commands: []string{"go test", "git status", "git diff"}},
				Sandbox: SandboxConfig{
					Backend: "restricted",
					// Memory, CPU, and file-size caps stay opt-in: a build or
					// test suite can legitimately be large or slow, and a cap
					// that kills real work trains users to disable the sandbox
					// outright.
					MemoryLimitMB:   0,
					CPUSeconds:      0,
					FileSizeLimitMB: 0,
					// The process cap is opt-in too. `ulimit -u` is per-UID on
					// unix, not per-process-tree, so a fixed cap is shared with
					// every other process the user is already running, and
					// RLIMIT_NPROC counts threads as processes on Linux — a
					// static default throttles ordinary builds and parallel test
					// runs below ambient levels long before any fork bomb is in
					// sight. With the cap unset (0), restrictedWrapCommand emits
					// no `ulimit -u` at all; runaway process trees are still
					// reaped by the process-group kill on timeout, and users who
					// want a hard fork-bomb guard can set max_processes
					// explicitly.
					MaxProcesses:     0,
					ContainerRuntime: "auto",
					// ContainerImage intentionally empty here: the single
					// source of truth for the default image lives in
					// internal/sandbox/container.go (defaultContainerImage).
					// If this field is empty at runtime, the container
					// backend substitutes defaultContainerImage.
					ContainerImage:    "",
					AllowFallback:     false,
					UnsafePassthrough: false,
					EnvAllowlist: []string{
						"PATH", "HOME", "USER", "SHELL", "LANG", "LC_ALL",
						"TERM", "TMPDIR", "GOPATH", "GOCACHE", "GOMODCACHE",
					},
					EnvDenylist: nil,
				},
			},
		},
		Swarm: SwarmConfig{
			Budget: SwarmBudgetConfig{
				MaxFixRounds:   3,
				MaxTotalTokens: 500000,
				ToolIters:      map[string]int{},
			},
		},
		SDD: SDDConfig{
			AutoWorktree:    true,
			MaxFixRounds:    3,
			DispatchRetries: 2,
			PlansDir:        ".marshal/plans",
			VerifyTimeoutMS: 300000,
			CleanupAtStart:  true,
			MaxTotalTokens:  0,
		},
		Worktree:    WorktreeConfig{},
		Budgets:     BudgetsConfig{OnDailyCap: "warn", OnAgentCap: "warn"},
		Credentials: CredentialsConfig{AgentKeys: AgentKeysKeychain, SignIns: SignInsAuto},
		Web: WebConfig{
			Enabled:      true,
			FetchTimeout: 30 * time.Second,
		},
		Daemon: DaemonConfig{
			IdleSessionTimeout: 30 * time.Minute,
			// Socket-served by default: a host agent and a project child
			// outlive a daemon re-exec (fast restart, R1).
			AgentTransport: AgentTransportSocket,
			// Three months of the audit log by default: long enough to answer
			// "who approved this" for work still in flight, short enough that a
			// busy daemon's state directory does not grow without bound
			// (who-did-what D4).
			AuditRetentionDays: DefaultAuditRetentionDays,
		},
		Desktop: DesktopConfig{
			Enabled:          false,
			Mode:             "standalone",
			Headless:         false,
			DefaultTimeout:   30 * time.Second,
			ScreenshotFormat: "png",
		},
		Capture: CaptureConfig{
			Enabled: false,
			Backend: "",
			Timeout: 10 * time.Second,
		},
		MCP: MCPConfig{
			Servers:                  map[string]MCPServerConfig{},
			Policies:                 map[string]string{},
			DisclosureThresholdTools: 40,
		},
		Diagnostics: DiagnosticsConfig{
			Commands: map[string]string{"go": "go vet {package}"},
		},
		Titling: TitlingConfig{
			Enabled:   true,
			TimeoutMs: 10000,
		},
		Watch: WatchConfig{
			ResumeEnabled: true,
		},
		Postmortem: PostmortemConfig{
			OnExit: "prompt",
		},
		Learning: LearningConfig{
			PreferenceInference: true,
		},
		Snapshots: SnapshotsConfig{
			Enabled:           true,
			RetentionDays:     7,
			MaxFileBytes:      2_000_000,
			WorkspaceMaxBytes: DefaultWorkspaceMaxBytes,
			GlobalMaxBytes:    DefaultGlobalMaxBytes,
		},
		Permissions: PermissionsConfig{
			// capture is a read-only tool, so risk alone cannot prompt it; the
			// rule is what makes "switched on" different from "unattended".
			Rules: []PermissionRule{
				{Permission: "image.capture", Pattern: "*", Action: "ask"},
			},
		},
		Session: SessionConfig{
			Rollover: RolloverConfig{
				Enabled:                 false,
				Policy:                  "context_percent",
				ContextPercentThreshold: 70,
				TurnCountThreshold:      40,
				TokenCounter:            "auto",
				DigestProvider:          "llm_summary",
				RecallToolEnabled:       "auto",
				Retention:               "forever",
				BlobThresholdBytes:      2048,
				Calibration:             CalibrationConfig{Enabled: false},
			},
		},
		History: HistoryConfig{
			Enabled: true,
		},
		TUI: TUIConfig{
			Depth:        "flat",
			MouseCapture: true,
			SidePanel: SidePanelConfig{
				Enabled:  true,
				MinWidth: 120,
				WidthPct: 25,
				MinCols:  30,
				MaxCols:  60,
			},
			Suggestions: "rules",
		},
		Hooks: HooksConfig{
			FailClosed: false,
			Entries:    nil,
		},
		// Providers is intentionally left nil: Marshal is local-friendly with no
		// built-in provider assumptions, and provider URLs/keys are
		// user-specific (see docs/09-configuration-examples.md).
	}
	cfg.Scratchpad.ApplyDefaults()
	return cfg
}
