package contract

// SkillEntry is one installed skill: GET /api/library/skills' answer, one
// entry per scope (web/bridge/library.go).
type SkillEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Risk        string `json:"risk"`
	Scope       string `json:"scope"`
	Source      string `json:"source,omitempty"`
	Type        string `json:"type,omitempty"`
	TypeLabel   string `json:"typeLabel,omitempty"`
}

// SkillPreview is what staging a skill answers: what it would install, and
// the token that confirms or discards it.
type SkillPreview struct {
	StagingToken string `json:"stagingToken"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Risk         string `json:"risk"`
	Source       string `json:"source"`
}

// SkillList is GET /api/library/skills' body.
type SkillList struct {
	Skills []SkillEntry `json:"skills"`
}

// SkillDraftCitation names one piece of evidence: a session turn by its
// reference, or a captured file excerpt by path and 1-based line range.
type SkillDraftCitation struct {
	Ref       string `json:"ref,omitempty"`
	Path      string `json:"path,omitempty"`
	StartLine int    `json:"startLine,omitempty"`
	EndLine   int    `json:"endLine,omitempty"`
	Text      string `json:"text,omitempty"`
	Available bool   `json:"available,omitempty"`
	Stale     bool   `json:"stale,omitempty"`
}

// SkillDraft is one /learn draft as the Studio shows and acts on it.
type SkillDraft struct {
	ID                int64                `json:"id"`
	Revision          int64                `json:"revision"`
	Status            string               `json:"status"`
	Kind              string               `json:"kind"`
	Type              string               `json:"type,omitempty"`
	TypeLabel         string               `json:"typeLabel,omitempty"`
	Purpose           string               `json:"purpose,omitempty"`
	Rationale         string               `json:"rationale,omitempty"`
	Turns             []SkillDraftCitation `json:"turns,omitempty"`
	Files             []SkillDraftCitation `json:"files,omitempty"`
	Original          string               `json:"original,omitempty"`
	Content           string               `json:"content,omitempty"`
	TargetScope       string               `json:"targetScope,omitempty"`
	TargetSource      string               `json:"targetSource,omitempty"`
	TargetPath        string               `json:"targetPath,omitempty"`
	Shadowing         string               `json:"shadowing,omitempty"`
	Stale             bool                 `json:"stale,omitempty"`
	StaleReason       string               `json:"staleReason,omitempty"`
	SourceUnavailable bool                 `json:"sourceUnavailable,omitempty"`
	Error             string               `json:"error,omitempty"`
	CanRevert         bool                 `json:"canRevert,omitempty"`
}

// SkillDraftList is GET /api/library/skills/drafts' body.
type SkillDraftList struct {
	Drafts []SkillDraft `json:"drafts"`
}

// SkillDraftManualBody, SkillDraftEditBody, SkillDraftApplyBody and
// SkillDraftResolveBody are the bodies the draft routes take.
type SkillDraftManualBody struct {
	Template string `json:"template,omitempty"`
	Target   string `json:"target,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Project  string `json:"project,omitempty"`
}

type SkillDraftEditBody struct {
	ID       int64  `json:"id"`
	Revision int64  `json:"revision"`
	Content  string `json:"content,omitempty"`
	Type     string `json:"type,omitempty"`
	Scope    string `json:"scope,omitempty"`
	Project  string `json:"project,omitempty"`
}

type SkillDraftApplyBody struct {
	ID         int64  `json:"id"`
	Revision   int64  `json:"revision"`
	Content    string `json:"content"`
	TargetPath string `json:"targetPath,omitempty"`
	AckStale   bool   `json:"ackStale,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Project    string `json:"project,omitempty"`
}

type SkillDraftResolveBody struct {
	ID      int64  `json:"id"`
	Scope   string `json:"scope,omitempty"`
	Project string `json:"project,omitempty"`
}

// SkillTypeBody and SkillTypeView are the bodies the skill type routes take
// and answer.
type SkillTypeBody struct {
	Scope   string `json:"scope"`
	Source  string `json:"source"`
	Type    string `json:"type"`
	Project string `json:"project,omitempty"`
}

type SkillTypeView struct {
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
	TypeLabel string `json:"typeLabel"`
	CanUndo   bool   `json:"canUndo,omitempty"`
}

// SkillStage and SkillConfirm are the bodies the skills routes take. The
// confirm must name the same scope and project the preview was staged on.
type SkillStage struct {
	Source  string `json:"source"`
	Scope   string `json:"scope,omitempty"`
	Project string `json:"project,omitempty"`
}

type SkillConfirm struct {
	StagingToken string `json:"stagingToken"`
	Scope        string `json:"scope,omitempty"`
	Project      string `json:"project,omitempty"`
}

type SkillDiscard struct {
	StagingToken string `json:"stagingToken"`
}

// PluginEntry is one installed plugin: GET /api/library/plugins' answer.
type PluginEntry struct {
	Name        string `json:"name"`
	Source      string `json:"source"`
	Ref         string `json:"ref,omitempty"`
	Commit      string `json:"commit"`
	ContentHash string `json:"contentHash"`
	InstalledAt string `json:"installedAt"`
	Scope       string `json:"scope"`
}

// PluginContents is what a scanned plugin ships.
type PluginContents struct {
	HasManifest    bool `json:"hasManifest"`
	SkillCount     int  `json:"skillCount"`
	CommandCount   int  `json:"commandCount"`
	HookCount      int  `json:"hookCount"`
	MCPServerCount int  `json:"mcpServerCount"`
	MCPPolicyCount int  `json:"mcpPolicyCount"`
}

// PluginScan is what scanning a plugin answers: what it ships, and the token
// that confirms or discards it.
type PluginScan struct {
	ScanToken string         `json:"scanToken"`
	Name      string         `json:"name"`
	Source    string         `json:"source"`
	Ref       string         `json:"ref,omitempty"`
	Commit    string         `json:"commit"`
	Contents  PluginContents `json:"contents"`
}

// PluginList is GET /api/library/plugins' body.
type PluginList struct {
	Plugins []PluginEntry `json:"plugins"`
}

// PluginStage, PluginConfirm and PluginDiscard are the bodies the plugin
// routes take.
type PluginStage struct {
	Source  string `json:"source"`
	Ref     string `json:"ref,omitempty"`
	Scope   string `json:"scope,omitempty"`
	Project string `json:"project,omitempty"`
}

type PluginConfirm struct {
	ScanToken string `json:"scanToken"`
	Scope     string `json:"scope,omitempty"`
	Project   string `json:"project,omitempty"`
}

type PluginDiscard struct {
	ScanToken string `json:"scanToken"`
}

// MemoryEntry is one memory: GET /api/library/memory's answer, one entry per
// project's memory store.
type MemoryEntry struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Content    string `json:"content"`
	Confidence string `json:"confidence"`
	// SourceSessionID is the session that learned it, when the store kept it.
	SourceSessionID string `json:"sourceSessionId,omitempty"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	Scope           string `json:"scope,omitempty"`
	ScopeKey        string `json:"scopeKey,omitempty"`
	// LearnedProjectRoot, LearnedAgent and LearnedStep are its provenance.
	LearnedProjectRoot string   `json:"learnedProjectRoot,omitempty"`
	LearnedAgent       string   `json:"learnedAgent,omitempty"`
	LearnedStep        int      `json:"learnedStep,omitempty"`
	ConfirmedBy        []string `json:"confirmedBy,omitempty"`
}

// MemoryList is GET /api/library/memory's body.
type MemoryList struct {
	Entries []MemoryEntry `json:"entries"`
}

// PreferenceCitation is one cited source turn, with whether it was accessible
// at the read.
type PreferenceCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// PreferenceSource is one record's provenance. Times are RFC 3339 strings.
type PreferenceSource struct {
	Origin       string               `json:"origin"`
	SessionID    string               `json:"sessionId,omitempty"`
	Generation   string               `json:"generation,omitempty"`
	ReflectionID string               `json:"reflectionId,omitempty"`
	SuggestionID int64                `json:"suggestionId,omitempty"`
	Rationale    string               `json:"rationale,omitempty"`
	Citations    []PreferenceCitation `json:"citations,omitempty"`
}

// PreferenceEntry is one ledger record: GET /api/library/preferences's entry.
type PreferenceEntry struct {
	ID           string             `json:"id"`
	State        string             `json:"state"`
	Origin       string             `json:"origin"`
	Text         string             `json:"text"`
	OriginalText string             `json:"originalText,omitempty"`
	Rationale    string             `json:"rationale,omitempty"`
	Revision     int64              `json:"revision"`
	Sources      []PreferenceSource `json:"sources,omitempty"`
	CreatedAt    string             `json:"createdAt"`
	UpdatedAt    string             `json:"updatedAt"`
	ResolvedAt   string             `json:"resolvedAt,omitempty"`
}

// PreferencesResult is GET /api/library/preferences's answer.
type PreferencesResult struct {
	Entries     []PreferenceEntry `json:"entries"`
	Unavailable string            `json:"unavailable,omitempty"`
}

// PreferenceMutationResult is every preference write's answer.
type PreferenceMutationResult struct {
	Entry   PreferenceEntry `json:"entry"`
	Created bool            `json:"created"`
	Covered bool            `json:"covered"`
}

// MemorySuggestion is a project memory another project holds too, with the
// scope it could be promoted to. Promoting it is the person's decision.
type MemorySuggestion struct {
	MemoryID         int64  `json:"memoryId"`
	MatchProjectRoot string `json:"matchProjectRoot"`
	SuggestedScope   string `json:"suggestedScope"`
}

// MemorySuggestions is GET /api/library/memory/suggestions' body.
type MemorySuggestions struct {
	Suggestions []MemorySuggestion `json:"suggestions"`
}

// MemoryPromote and MemoryConfidence are the bodies the memory routes take.
type MemoryPromote struct {
	Scope    string `json:"scope"`
	ScopeKey string `json:"scopeKey,omitempty"`
}

type MemoryConfidence struct {
	Confidence string `json:"confidence"`
}
