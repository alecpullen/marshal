package contract

// The usage, audit and disk routes (web/bridge/usage.go, audit.go,
// disk_http.go): what the fleet spent, what it did, and the disk it took.

// UsageTotals is the report's totals over its window.
type UsageTotals struct {
	CostUSD          float64 `json:"costUsd"`
	PromptTokens     int     `json:"promptTokens"`
	CompletionTokens int     `json:"completionTokens"`
	AgentHours       float64 `json:"agentHours"`
	PRsShipped       int     `json:"prsShipped"`
}

// UsagePoint is one series entry: a day, a project, a work item, a role or a
// model.
type UsagePoint struct {
	Key string `json:"key"`
	// Label is the key as a person reads it: a project's folder name, a work
	// item's title. Absent when the key reads well already.
	Label   string  `json:"label,omitempty"`
	CostUSD float64 `json:"costUsd"`
	Tokens  int     `json:"tokens"`
}

// UsageReport is GET /api/usage?range=&by=&offset='s answer.
type UsageReport struct {
	Range  string       `json:"range"`
	Totals UsageTotals  `json:"totals"`
	Series []UsagePoint `json:"series"`
}

// AuditEvent is one row of GET /api/audit/events?limit=, newest first. The
// request log is GET /api/audit; this is the security-event feed beside it.
type AuditEvent struct {
	TS       string `json:"ts"`
	Event    string `json:"event"`
	OwnerID  string `json:"ownerId,omitempty"`
	AgentID  string `json:"agentId,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	RepoID   string `json:"repoId,omitempty"`
	Origin   string `json:"origin,omitempty"`
	// Reason is an operator- or policy-supplied explanation.
	Reason string `json:"reason,omitempty"`
	// Detail is a short non-sensitive specific: a branch name, a repo id.
	Detail string `json:"detail,omitempty"`
	// Bytes is set by prune records.
	Bytes int64 `json:"bytes,omitempty"`
}

// DiskStatus is GET /api/disk's answer: the bytes each part of the state
// directory takes, and the budget it is held to.
//
// It also answers what the factory holds and what the host keeps free for it
// (multi-host factory design H8): the working trees of items it still controls,
// the trees of items that have finished and await their retirement, the floor
// below which no new factory worker starts, and the free space on the state
// directory's filesystem. FreeKnown is false on a host that cannot measure it,
// and then the floor holds nothing back.
type DiskStatus struct {
	Repos      int64  `json:"repos"`
	Work       int64  `json:"work"`
	Total      int64  `json:"total"`
	MeasuredAt string `json:"measuredAt"`
	BudgetMB   int64  `json:"budgetMB"`
	// FactoryLive and FactoryAwaiting are the two halves of the factory's
	// working trees: the ones a live item still controls, and the ones whose
	// item has finished and left them for the grace to reclaim.
	FactoryLive     int64 `json:"factoryLive"`
	FactoryAwaiting int64 `json:"factoryAwaiting"`
	// Floor is the free space below which no factory worker starts, and Free is
	// what the filesystem has now. Both are bytes; Free is meaningful only when
	// FreeKnown is true.
	Floor     int64 `json:"floor"`
	Free      int64 `json:"free"`
	FreeKnown bool  `json:"freeKnown"`
	// Measuring is true while a fresher measurement is being taken: the
	// figures are the newest there are, from MeasuredAt, and a zero MeasuredAt
	// means none has finished yet.
	Measuring bool `json:"measuring,omitempty"`
}

// PruneResult is POST /api/prune's answer. A partial prune answers the bytes
// it did reclaim with a warning, rather than failing.
type PruneResult struct {
	Reclaimed int64  `json:"reclaimed"`
	Total     int64  `json:"total"`
	Warning   string `json:"warning,omitempty"`
}
