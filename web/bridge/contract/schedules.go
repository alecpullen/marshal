package contract

// Schedule is one cron entry that runs a recipe: GET /api/schedules' answer,
// and the body POST /api/schedules and PUT /api/schedules/{id} take
// (web/bridge/schedules.go). `lastRun` is omitted until the schedule has
// run, so a client reading it must allow for its absence.
type Schedule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Recipe  string `json:"recipe"`
	Project string `json:"project,omitempty"`
	// RepoID and Ref run the recipe on a fresh checkout of a registered repo
	// instead of a local project.
	RepoID string            `json:"repoId,omitempty"`
	Ref    string            `json:"ref,omitempty"`
	Inputs map[string]string `json:"inputs,omitempty"`
	Cron   string            `json:"cron"`
	// Timezone is the optional IANA timezone the cron is evaluated in
	// (for example "Australia/Sydney"). Empty or "UTC" means UTC, which
	// is what a schedule stored before the field existed runs in.
	Timezone string `json:"timezone,omitempty"`
	Enabled  bool   `json:"enabled"`
	// NextRun is the next UTC instant the schedule will fire, computed on
	// read for an enabled schedule that is valid. A client reading it must
	// allow for its absence.
	NextRun string `json:"nextRun,omitempty"`
	// Diagnostic says what is wrong with a schedule that cannot run — a
	// recipe, repo, cron or timezone it names is gone or invalid — so a
	// broken one is visible before it fails. Computed on read.
	Diagnostic   string `json:"diagnostic,omitempty"`
	LastRun      string `json:"lastRun,omitempty"`
	LastRunAgent string `json:"lastRunAgent,omitempty"`
	LastResult   string `json:"lastResult,omitempty"`
	// OwnerID is the owner the bridge stored the schedule under.
	OwnerID string `json:"ownerId"`
}
