package contract

import "encoding/json"

// A project's settings, its health and its discovery report (F6 decision 12):
// `GET`/`PUT /api/projects/settings` (a conditional write), `GET
// /api/projects/health` and `POST /api/repos/{id}/discover`.
//
// The declarations are the bridge's own (web/bridge/workspace.go,
// projects.go and discovery.go), moved here so both clients are generated from
// one source; the bridge aliases each name to the type below.
//
// Every pointer is a stated absence, never an unset default: an explicit false
// and a missing value are different, and the resolution chain the bridge
// applies depends on telling them apart.

// ProjectIntake is the project's default intake configuration.
type ProjectIntake struct {
	RepoID  string   `json:"repoId,omitempty"`
	Labels  []string `json:"labels,omitempty"`
	Clients []string `json:"clients,omitempty"`
}

// FactoryDefaults is a project's default factory configuration: every field a
// handoff inherits unless it states its own.
type FactoryDefaults struct {
	TargetBranch            string                    `json:"targetBranch,omitempty"`
	Workspace               string                    `json:"workspace,omitempty"`
	HostID                  string                    `json:"hostId,omitempty"`
	ImplementerRouting      json.RawMessage           `json:"implementerRouting,omitempty"`
	ReviewerRouting         json.RawMessage           `json:"reviewerRouting,omitempty"`
	ReviewerInstructions    string                    `json:"reviewerInstructions,omitempty"`
	ExpectedChecks          []FactoryCheckKey         `json:"expectedChecks,omitempty"`
	MaxRounds               int                       `json:"maxRounds,omitempty"`
	MaxMerges               int                       `json:"maxMerges,omitempty"`
	CIPollSeconds           int                       `json:"ciPollSeconds,omitempty"`
	CIWaitSeconds           int                       `json:"ciWaitSeconds,omitempty"`
	ImplementerSubagents    *FactorySubagentOverrides `json:"implementerSubagents,omitempty"`
	ReviewerSubagents       *FactorySubagentOverrides `json:"reviewerSubagents,omitempty"`
	FollowUpReviewerRouting json.RawMessage           `json:"followUpReviewerRouting,omitempty"`
	// AutoAnswerRecommendation lets the factory answer a worker's question
	// with the worker's own in-scope recommendation instead of waiting for a
	// person. A question the worker marked person-only is never answered this
	// way. Nil means the default, which is on, so a project that says nothing
	// gets the behaviour and can still turn it off.
	AutoAnswerRecommendation *bool `json:"autoAnswerRecommendation,omitempty"`
	// PrePublishProfile names one profile from the user-global verification
	// catalog as this project's default pre-publish check. It is optional and
	// omitted when unset, so an existing settings record keeps its bytes; a
	// draft may still override it, and selecting a profile beside a legacy
	// pre-push command is refused.
	PrePublishProfile string `json:"prePublishProfile,omitempty"`
	// OCR is the project's default OCR setting, inherited by a handoff that
	// states none (factory OCR D1-D4). A profile's resolved descriptor is
	// never stored here: resolution reads host/ocr_profiles for the project.
	OCR *FactoryOCRConfig `json:"ocr,omitempty"`
	// ScheduleConcurrency is how many items one scheduler pass handles at a
	// time (factory concurrent schedule D1). One is the sequential pass the
	// scheduler always ran; zero is the documented default of six. A value
	// outside 1..32 is refused by validation rather than clamped.
	ScheduleConcurrency int `json:"scheduleConcurrency,omitempty"`
	// AutoSettle turns off the automatic "Check again" before a recovery waits
	// on a person when it is false. nil means on.
	AutoSettle *bool `json:"autoSettle,omitempty"`
	// Escalation is the budget the factory spends before a convergence or
	// allowance stop reaches a person. It is optional and omitted when unset,
	// so an existing settings record keeps its bytes.
	Escalation *FactoryEscalation `json:"escalation,omitempty"`
	// ImplementerPool names the host provider pool an implementer draws from when
	// the handoff states neither a pool nor a route (priority routing R12).
	ImplementerPool string `json:"implementerPool,omitempty"`
	// ReviewerPool names the host provider pool reviews draw from when the handoff
	// states neither a reviewer pool nor a reviewer route.
	ReviewerPool string `json:"reviewerPool,omitempty"`
	// ChecksNotWaited are checks the factory does not wait for in this project
	// while they are pending. It is read when the checks are, and is not a field
	// a work item inherits. A check a plan expects is waited for all the same.
	ChecksNotWaited []FactoryCheckKey `json:"checksNotWaited,omitempty"`
}

// FactoryOCRProfile is one safe OCR profile choice a project's settings read
// offers: alias, frozen digest, destination origin, model, version and
// whether its local prerequisites hold on this host right now. It carries no
// binary path, rule path or credential, and inspecting it never contacts a
// provider.
type FactoryOCRProfile struct {
	Alias     string `json:"alias"`
	Digest    string `json:"digest"`
	Origin    string `json:"origin,omitempty"`
	Model     string `json:"model,omitempty"`
	Version   string `json:"version,omitempty"`
	Available bool   `json:"available"`
}

// ProjectSettings is one project's settings document. The ETag that names a
// particular value is a header, never part of the body.
type ProjectSettings struct {
	Workspace string          `json:"workspace,omitempty"`
	Routing   json.RawMessage `json:"routing,omitempty"`
	Mode      string          `json:"mode,omitempty"`
	// Auto accompanies Mode as a starting default. It is a pointer so an
	// absent value stays distinguishable from an explicit false.
	Auto *bool `json:"auto,omitempty"`
	// Isolated is the default isolation; nil leaves the caller's default.
	Isolated *bool `json:"isolated,omitempty"`
	// Agent is the external agent a person's own start uses in this project;
	// "" is Marshal's own. A default may name an entry that has since been
	// removed, which the composer reports rather than refuses.
	Agent string `json:"agent,omitempty"`
	// AgentAccount is whose external agent account approved work uses: "" is
	// the one the work item names, and AgentAccountApprover the approver's own.
	AgentAccount string        `json:"agentAccount,omitempty"`
	ShipTarget   string        `json:"shipTarget,omitempty"`
	Intake       ProjectIntake `json:"intake"`
	Automations  *Automations  `json:"automations,omitempty"`
	// FactoryDefaults are the project's default factory configuration. A
	// handoff inherits every field it leaves unset.
	FactoryDefaults *FactoryDefaults `json:"factoryDefaults,omitempty"`
	// PlannerDelegationEnabled lets one designated MCP client answer the
	// planner's questions for this project.
	PlannerDelegationEnabled bool `json:"plannerDelegationEnabled,omitempty"`
	// DesignatedMCPClientID names the one client that may answer while
	// delegation is enabled. Empty means no client is designated.
	DesignatedMCPClientID string `json:"designatedMCPClientId,omitempty"`
	// AutoAssessPlanChanges turns automatic assessment of a proposed factory
	// plan revision on or off. Nil means the default, which is on.
	AutoAssessPlanChanges *bool `json:"autoAssessPlanChanges,omitempty"`
	// OCRProfiles lists the safe OCR profile choices the host offers, filled
	// on a settings read and never stored (factory OCR D2). It is omitted when
	// the host reports none or cannot be reached.
	OCRProfiles []FactoryOCRProfile `json:"ocrProfiles,omitempty"`
	// PictureReview has the factory look at the screens a visual test build
	// changed. Nil means off.
	PictureReview *PictureReview `json:"pictureReview,omitempty"`
	// QuickChecks is where this project uses quick decisions beside its
	// reviews. Nil is off.
	QuickChecks *QuickChecks `json:"quickChecks,omitempty"`
	// IssuePlans is how Marshal plans this project's issues. Nil is the defaults.
	IssuePlans *IssuePlans `json:"issuePlans,omitempty"`
}

// IssuePlans is how a project's issues are planned.
//
// dartgen:keep-unknown
type IssuePlans struct {
	// Model is a provider/model reference, "" to let Marshal choose: a spare
	// lane of an unlimited provider, or the thread model.
	Model string `json:"model,omitempty"`
	// Thinking is the effort, "" for the model's default.
	Thinking string `json:"thinking,omitempty"`
	// NoComments leaves the issue's comments out.
	NoComments bool `json:"noComments,omitempty"`
	// MaxDrafts is how many drafts from issues may wait before Marshal plans no
	// more. 0 is 5.
	MaxDrafts int `json:"maxDrafts,omitempty"`
}

// QuickChecks holds a mode for each use: "" is off, "record" keeps the
// answers, "on" uses them.
//
// dartgen:keep-unknown
type QuickChecks struct {
	Nits string `json:"nits,omitempty"`
	// Screens is the mode for the pictures a worker made (own screens V4).
	Screens string `json:"screens,omitempty"`
	// ScreensModel is the provider/model that takes the second look.
	ScreensModel string `json:"screensModel,omitempty"`
}

// PictureReview is a project's picture review settings (spec P1).
//
// dartgen:keep-unknown
type PictureReview struct {
	Enabled bool `json:"enabled"`
	// ProjectURL is the Argos project's page, such as
	// "https://argos.example.com/team/site".
	ProjectURL string `json:"projectUrl"`
	// TokenRef names the stored read-only project token, as "vault:<path>".
	TokenRef string `json:"tokenRef"`
	// Model is the provider/model that looks at the pictures.
	Model string `json:"model"`
	// FirstLook is how quick decisions take part: "" is off, "record" keeps
	// their answers, "decide" lets them take the first look (spec Q2).
	FirstLook string `json:"firstLook,omitempty"`
}

// AgentAccountApprover makes a work item run on its approver's account.
const AgentAccountApprover = "approver"

// MirrorHealth is whether a repository's mirror exists and how fresh it is.
type MirrorHealth struct {
	RepoID string `json:"repoId"`
	// Present is false when the repo has no mirror yet.
	Present bool `json:"present"`
	// AgeSeconds is the time since the mirror last fetched.
	AgeSeconds int64  `json:"ageSeconds,omitempty"`
	Head       string `json:"head,omitempty"`
}

// WorkspaceHealth is whether a project's default workspace is usable.
type WorkspaceHealth struct {
	Ref      string `json:"ref"`
	Resolves bool   `json:"resolves"`
	Built    bool   `json:"built"`
	Error    string `json:"error,omitempty"`
}

// VerifyCommands is a project's configured gate commands. Empty strings mean
// unset, in which case the gate is skipped unless the engine detects a
// default.
type VerifyCommands struct {
	Build string `json:"build"`
	Test  string `json:"test"`
}

// ProjectHealth is GET /api/projects/health.
type ProjectHealth struct {
	// GateRunnable is "yes", "no" (the last verify was skipped: nothing to
	// run) or "unknown" (no agent of the project has verified).
	GateRunnable      string           `json:"gateRunnable"`
	MirrorFresh       []MirrorHealth   `json:"mirrorFresh"`
	OrphanWorktrees   []string         `json:"orphanWorktrees"`
	Trust             string           `json:"trust"`
	WorkspaceResolves *WorkspaceHealth `json:"workspaceResolves,omitempty"`
	// Verify is the project's verify-gate commands from [sdd.verify] in
	// .marshal/config.toml. Only reported for a trusted project, since the
	// engine ignores an untrusted project's config.
	Verify VerifyCommands `json:"verify"`
}

// DiscoveryCapabilityState is the outcome of one read-only capability probe.
type DiscoveryCapabilityState string

// The capability states a probe reports.
const (
	DiscoveryCapabilitySupported              DiscoveryCapabilityState = "supported"
	DiscoveryCapabilityUnconfigured           DiscoveryCapabilityState = "unconfigured"
	DiscoveryCapabilityInsufficientPermission DiscoveryCapabilityState = "insufficient_permission"
	DiscoveryCapabilityTemporarilyUnavailable DiscoveryCapabilityState = "temporarily_unavailable"
	DiscoveryCapabilityUnsupported            DiscoveryCapabilityState = "unsupported"
)

// DiscoveryCapability is one capability the discovery probe tested.
type DiscoveryCapability struct {
	Key    string                   `json:"key"`
	State  DiscoveryCapabilityState `json:"state"`
	Detail string                   `json:"detail,omitempty"`
}

// DiscoveryFact is something detected in the checkout. Origin distinguishes a
// detected fact from a recommendation.
type DiscoveryFact struct {
	Origin   string `json:"origin"`
	Section  string `json:"section"`
	Kind     string `json:"kind"`
	Value    string `json:"value"`
	Source   string `json:"source"`
	Revision string `json:"revision,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// DiscoveryRecommendation is an advisory setup option. It is never applied by
// discovery.
type DiscoveryRecommendation struct {
	Origin  string `json:"origin"`
	Section string `json:"section"`
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Reason  string `json:"reason"`
}

// DiscoveryGap explains a capability that is not supported, so the UI can turn
// it into an actionable next step.
type DiscoveryGap struct {
	Key     string                   `json:"key"`
	Section string                   `json:"section"`
	State   DiscoveryCapabilityState `json:"state"`
	Detail  string                   `json:"detail"`
}

// DiscoveryWorktree is the locally observable Git state of a linked checkout.
// Dirty is a pointer: nil means not determined, which differs from a known
// clean checkout.
type DiscoveryWorktree struct {
	Path       string   `json:"path"`
	Branch     string   `json:"branch,omitempty"`
	Head       string   `json:"head,omitempty"`
	Dirty      *bool    `json:"dirty"`
	DirtyFiles []string `json:"dirtyFiles,omitempty"`
	Detail     string   `json:"detail,omitempty"`
}

// DiscoveryReport is the single document `POST /api/repos/{id}/discover`
// returns. Status is "ok", "degraded" or "unavailable"; the report slices are
// always non-nil so the wire shape stays stable.
type DiscoveryReport struct {
	RepoID       string                    `json:"repoId"`
	Forge        string                    `json:"forge"`
	Status       string                    `json:"status"`
	Error        string                    `json:"error,omitempty"`
	Revision     string                    `json:"revision,omitempty"`
	Branch       string                    `json:"branch,omitempty"`
	Worktree     *DiscoveryWorktree        `json:"worktree,omitempty"`
	Capabilities []DiscoveryCapability     `json:"capabilities"`
	Facts        []DiscoveryFact           `json:"facts"`
	Recommended  []DiscoveryRecommendation `json:"recommended"`
	Gaps         []DiscoveryGap            `json:"gaps"`
}
