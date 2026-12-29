package contract

// The hook management wire types (§8): the JSON the agent's session/hooks
// call exchanges and the bridge's hooks route carries. The bridge relays the
// agent's own encoding, so every key here matches internal/acpwire/hooks.go
// field for field and omission for omission.
//
// The HTTP route takes a HooksRequest as its body and answers a HooksReply.
// Failures are structured answers inside the reply, not HTTP errors.

// HooksRequest is one management action. Source and ID qualify a hook; Scope
// names the preference layer a write targets.
type HooksRequest struct {
	Action           string          `json:"action"`
	Source           string          `json:"source,omitempty"`
	ID               string          `json:"id,omitempty"`
	Scope            string          `json:"scope,omitempty"`
	Revision         string          `json:"revision,omitempty"`
	TurnID           string          `json:"turnId,omitempty"`
	EventJSON        string          `json:"eventJson,omitempty"`
	Definition       *HookDefinition `json:"definition,omitempty"`
	Enabled          *bool           `json:"enabled,omitempty"`
	Visibility       string          `json:"visibility,omitempty"`
	MaxContinuations *int            `json:"maxContinuations,omitempty"`
	HookSelections   []HookSelection `json:"hookSelections,omitempty"`
}

// HookSelection is one displayed review decision: approve or decline for a
// hook at a fingerprint.
type HookSelection struct {
	Source      string `json:"source"`
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Decision    string `json:"decision,omitempty"`
}

// HookDefinition is one hooks.entries row as authored.
type HookDefinition struct {
	ID          string   `json:"id,omitempty"`
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	Event       string   `json:"event,omitempty"`
	Matcher     string   `json:"matcher,omitempty"`
	Command     string   `json:"command,omitempty"`
	DataAccess  string   `json:"dataAccess,omitempty"`
	OnError     string   `json:"onError,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	Exclude     []string `json:"exclude,omitempty"`
	TimeoutMS   *int     `json:"timeoutMs,omitempty"`
	Enabled     *bool    `json:"enabled,omitempty"`
}

// HooksReply is session/hooks's result. ErrorCode is empty on success, else
// invalid, denied, unavailable, changed, execution or busy; failures are
// structured answers, not Go errors.
type HooksReply struct {
	Revision          string             `json:"revision,omitempty"`
	Visibility        string             `json:"visibility,omitempty"`
	ErrorCode         string             `json:"errorCode,omitempty"`
	Reason            string             `json:"reason,omitempty"`
	Enabled           bool               `json:"enabled"`
	MaxContinuations  int                `json:"maxContinuations"`
	Items             []HookInfo         `json:"items,omitempty"`
	Diagnostics       []string           `json:"diagnostics,omitempty"`
	Result            *HookResult        `json:"result,omitempty"`
	Activity          []HookActivity     `json:"activity,omitempty"`
	Totals            *HookTotals        `json:"totals,omitempty"`
	BlockedCompletion *BlockedCompletion `json:"blockedCompletion,omitempty"`
}

// HookInfo is one hook's configured and effective state.
type HookInfo struct {
	Source           string          `json:"source"`
	ID               string          `json:"id"`
	State            string          `json:"state"`
	Reason           string          `json:"reason,omitempty"`
	PreferenceSource string          `json:"preferenceSource,omitempty"`
	Approval         string          `json:"approval,omitempty"`
	Fingerprint      string          `json:"fingerprint,omitempty"`
	SourceFile       string          `json:"sourceFile,omitempty"`
	ScriptPath       string          `json:"scriptPath,omitempty"`
	ScriptDigest     string          `json:"scriptDigest,omitempty"`
	ScriptDiff       string          `json:"scriptDiff,omitempty"`
	ScriptText       string          `json:"scriptText,omitempty"`
	Category         string          `json:"category,omitempty"`
	Behaviour        string          `json:"behaviour,omitempty"`
	Trigger          string          `json:"trigger,omitempty"`
	Silence          string          `json:"silence,omitempty"`
	SideEffects      string          `json:"sideEffects,omitempty"`
	WorkingDirectory string          `json:"workingDirectory,omitempty"`
	Compatibility    string          `json:"compatibility,omitempty"`
	Configured       bool            `json:"configured"`
	Effective        bool            `json:"effective"`
	Default          bool            `json:"default"`
	CanRun           bool            `json:"canRun"`
	CanWrite         bool            `json:"canWrite"`
	Limit            int             `json:"limit,omitempty"`
	Settings         []string        `json:"settings,omitempty"`
	Definition       HookDefinition  `json:"definition"`
	Previous         *HookDefinition `json:"previous,omitempty"`
	LastResult       *HookResult     `json:"lastResult,omitempty"`
}

// HookResult is one hook evaluation's result as a client shows it.
type HookResult struct {
	Matched    bool     `json:"matched"`
	Filters    []string `json:"filters,omitempty"`
	DurationMS *int     `json:"durationMs,omitempty"`
	ExitCode   *int     `json:"exitCode,omitempty"`
	Parsing    string   `json:"parsing,omitempty"`
	Decision   string   `json:"decision,omitempty"`
	Feedback   string   `json:"feedback,omitempty"`
	Category   string   `json:"category,omitempty"`
	Reason     string   `json:"reason,omitempty"`
}

// HookActivity is one retained per-turn hook execution record. Time is UTC
// RFC3339Nano.
type HookActivity struct {
	TurnID       string `json:"turnId"`
	ID           string `json:"id"`
	Source       string `json:"source"`
	Event        string `json:"event"`
	Time         string `json:"time"`
	Category     string `json:"category,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Intervention bool   `json:"intervention"`
	Step         int    `json:"step"`
	DurationMS   int    `json:"durationMs"`
	Used         int    `json:"used"`
	Limit        int    `json:"limit"`
}

// HookTotals aggregates retained activity counts.
type HookTotals struct {
	Count                int `json:"count"`
	Failures             int `json:"failures"`
	Timeouts             int `json:"timeouts"`
	SubsequentlyVerified int `json:"subsequentlyVerified"`
}

// HookEvidence is the turn's projected verification evidence.
type HookEvidence struct {
	Summary      string      `json:"summary"`
	Freshness    string      `json:"freshness"`
	Checks       []HookCheck `json:"checks,omitempty"`
	ChangesSince []string    `json:"changesSince,omitempty"`
	ChangesKnown bool        `json:"changesKnown"`
}

// HookCheck is one verification-shaped attempt. Identity is an opaque public
// identity; sensitive inputs stay private.
type HookCheck struct {
	Tool           string   `json:"tool,omitempty"`
	Identity       string   `json:"identity,omitempty"`
	DisplayCommand string   `json:"displayCommand,omitempty"`
	Directory      string   `json:"directory,omitempty"`
	Outcome        string   `json:"outcome,omitempty"`
	Step           int      `json:"step"`
	DurationMS     *int     `json:"durationMs,omitempty"`
	ExitCode       *int     `json:"exitCode,omitempty"`
	Superseded     bool     `json:"superseded"`
	Paths          []string `json:"paths,omitempty"`
	PathsKnown     bool     `json:"pathsKnown"`
}

// BlockedCompletion is the retained blocked-completion checkpoint. The draft
// travels only here, never as a message.
type BlockedCompletion struct {
	TurnID           string          `json:"turnId"`
	Cause            string          `json:"cause,omitempty"`
	Draft            string          `json:"draft,omitempty"`
	Freshness        string          `json:"freshness,omitempty"`
	Failed           []HookSelection `json:"failed,omitempty"`
	PreservedChanges []string        `json:"preservedChanges,omitempty"`
	ChangesKnown     bool            `json:"changesKnown"`
	CanRetry         bool            `json:"canRetry"`
}

// HookTrustDecision is POST /api/projects/trust's body: the owner's decision
// for a project, bound to the daemon, the registered project and the revision
// reviewed, together with any per-hook selections shown on the same screen.
type HookTrustDecision struct {
	Project        string          `json:"project"`
	Daemon         string          `json:"daemon"`
	Fingerprint    string          `json:"fingerprint"`
	Decision       string          `json:"decision"`
	HookSelections []HookSelection `json:"hookSelections,omitempty"`
}
