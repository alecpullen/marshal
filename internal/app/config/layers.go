package config

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"

	"marshal/internal/trust"

	"github.com/pelletier/go-toml/v2"
)

// legacySubtaskIterationsDefault is the old implicit default for
// agent.subtask_iterations. When a user config still has this value,
// the loader treats it as unset (0 = unlimited) so the current default
// applies instead of remaining pinned to the old value.
const legacySubtaskIterationsDefault = 12

// Layers is the config at each merge level: built-in defaults, defaults+user
// config, and the fully merged result (defaults+user+project).
type Layers struct {
	Default  Config
	User     Config
	Merged   Config
	Migrated bool // true when MigrateLegacyAgentModel ran during LoadLayers
	// SubtaskIterationsSet reports whether either file layer explicitly set
	// [agent] subtask_iterations — needed because the merged int cannot
	// distinguish unset from an explicit 0 ("unlimited").
	SubtaskIterationsSet bool
	// HoistedProviders/HoistedPresets/HoistedOverrides name the
	// [providers]/[models.presets]/[models.overrides] entries LoadLayers
	// moved out of the project config into the user config (or dropped as
	// duplicates of user entries); those sections are user-global only.
	// HoistConflicts names the project entries left in place because the
	// user config carries a materially different entry under the same name,
	// as dotted paths ("providers.x", "models.presets.x/y",
	// "models.overrides.p/m"). All are empty unless the project layer was
	// applied.
	HoistedProviders []string
	// ProjectBudgetsIgnored reports that the project file carried a
	// [budgets] section, which is user-global only and was not applied.
	ProjectBudgetsIgnored bool
	// ProjectCredentialsIgnored reports that the project file carried a
	// [credentials] section, which is user-global only and was not applied:
	// where the user's keys are kept is the user's choice, not a repository's.
	ProjectCredentialsIgnored bool
	// ProjectSnapshotGlobalIgnored reports that the project file carried
	// snapshots.global_max_bytes, which is user-global only. The key is
	// stripped before merge so the user-global value always wins, and the
	// project's value is never able to raise or lower the ceiling.
	ProjectSnapshotGlobalIgnored bool
	// ProjectPreferSharedIgnored reports that the project file carried
	// [skills].prefer_shared, which is user-global only. The list is stripped
	// before merge so a repository cannot choose which copy of a skill the
	// user runs.
	ProjectPreferSharedIgnored bool
	// ProjectExternalAgentsIgnored reports that the project file carried an
	// [external_agents] table, which is user-global only. The table is
	// stripped before merge so a repository cannot point the agent at a
	// program of its own choosing.
	ProjectExternalAgentsIgnored bool
	// ProjectVerificationIgnored reports that the project file carried a
	// [verification] table, which is user-global only. The table is stripped
	// before merge so a repository cannot approve a check profile to run on
	// the user's machine.
	ProjectVerificationIgnored bool
	// ProjectLearningIgnored reports that the project file carried a [learning]
	// table, which is user-global only. The table is stripped before merge so
	// a repository cannot choose what the user's agent learns locally.
	ProjectLearningIgnored bool
	// ProjectOCRIgnored reports that the project file carried an [ocr] table,
	// which is user-global only. The table is stripped before merge so a
	// repository cannot grant itself an OCR runner or widen its project list.
	ProjectOCRIgnored bool
	// ProjectModelsIgnored reports that the project file carried [models]
	// slot values (default/fast/reviewer/marshal/thread), which are user-global
	// only. The
	// slots are stripped before merge so a repository cannot choose the
	// model the user's agent runs on.
	ProjectModelsIgnored bool
	// BudgetFixes lists the dotted paths of [budgets] values that were
	// invalid and replaced by their defaults.
	BudgetFixes    []string
	HoistedPresets []string
	// HoistedOverrides names the [models.overrides] entries the hoist moved
	// into the user config.
	HoistedOverrides []string
	HoistConflicts   []string
	// HoistError is set when the hoist migration failed to persist. The
	// merged config is unaffected (it was built from both files before the
	// hoist ran) and the next load retries.
	//
	// It is an error, which JSON cannot decode, and nothing outside this
	// package reads it, so it never crosses the wire.
	HoistError error `json:"-"`
	// SidePanelIgnoredBy lists the file layers that set a [tui.side_panel]
	// key other than hidden. Those keys sized the removed side rail and now
	// do nothing; presence is read from the raw file mirrors because a
	// value equal to its default is indistinguishable in the merged config.
	SidePanelIgnoredBy []LayerID
	// TranscriptIgnoredBy lists the file layers that set a key of the retired
	// [tui.transcript] table, read from the raw file mirrors like
	// SidePanelIgnoredBy.
	TranscriptIgnoredBy []LayerID
	// LiveBoxIgnoredBy lists the file layers that set a key of the retired
	// [tui.live_box] table, read from the raw file mirrors like
	// SidePanelIgnoredBy.
	LiveBoxIgnoredBy []LayerID
	// InteractionNotices records source-specific interaction migration
	// notices (retired approval_mode spellings, ignored legacy fields).
	// Diagnose appends them to its result.
	InteractionNotices []Diagnostic
	// RemoteLimitDiscoverySetBy lists the file layers that still set the
	// removed privacy.remote_limit_discovery key. Presence is read from the
	// raw file mirrors because the merged config no longer has the field;
	// the key is dropped on the next save, so a silent disappearance would
	// leave an explicit opt-out unaccounted for.
	RemoteLimitDiscoverySetBy []LayerID
}

// LoadLayers loads config and exposes the cumulative snapshots used for
// provenance. Load is a thin wrapper over this.
func LoadLayers(opts LoadOptions) (Layers, error) {
	cfg := Default()
	def := deepCopyConfig(cfg)

	home := opts.HomeDir
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return Layers{}, fmt.Errorf("find home directory: %w", err)
		}
	}

	work := opts.WorkingDir
	if work == "" {
		var err error
		work, err = os.Getwd()
		if err != nil {
			return Layers{}, fmt.Errorf("find working directory: %w", err)
		}
	}

	userPath := UserConfigPath(home)
	userFile, err := loadFile(userPath)
	if err != nil {
		return Layers{}, err
	}
	// Normalize a fresh copy per layer before merge; the raw mirror is kept
	// for hoistProjectGlobals, which must see the authored file.
	userNorm, userNotices, err := normalizeInteractionFile(userFile, LayerUser.String())
	if err != nil {
		return Layers{}, fmt.Errorf("normalize config %s: %w", userPath, err)
	}
	interactionNotices := append([]Diagnostic(nil), userNotices...)
	userHookLayer, hasUserHookLayer := captureHookLayer(userNorm, "global", userPath)
	if err := merge(&cfg, userNorm); err != nil {
		return Layers{}, fmt.Errorf("merge config %s: %w", userPath, err)
	}
	if hasUserHookLayer {
		cfg.Hooks.Layers = append(cfg.Hooks.Layers, userHookLayer)
	}
	// The legacy sections ([profile], [agent_profiles], [models.presets],
	// [indexing] embedding_preset) are decoded into their own accumulator and
	// folded onto the flat slots after every layer has merged. Config itself
	// never carries them.
	var legacy legacyRouting
	mergeLegacy(&legacy, userNorm)
	if err := validateInteractionTuple(cfg.Agent); err != nil {
		return Layers{}, fmt.Errorf("config %s: %w", userPath, err)
	}
	user := deepCopyConfig(cfg)

	projectPath := ProjectConfigPath(work)
	hasProject := trust.HasProjectConfig(work)
	applyProject := !opts.SkipProjectConfig
	if hasProject && opts.SkipProjectConfig && opts.Trusted != nil {
		*opts.Trusted = false
	}
	if hasProject && applyProject && opts.TrustResolver != nil {
		decision, derr := opts.TrustResolver.Resolve(work, true)
		if derr != nil {
			return Layers{}, fmt.Errorf("resolve project trust: %w", derr)
		}
		if decision == trust.DecisionDontTrust {
			applyProject = false
		} else if decision == trust.DecisionTrustPermanent {
			_ = opts.TrustResolver.Record(work, decision)
		}
		if opts.Trusted != nil {
			*opts.Trusted = decision == trust.DecisionTrustPermanent || decision == trust.DecisionTrustSession
		}
	}
	var projectFile configFile
	projectBudgetsIgnored := false
	projectCredentialsIgnored := false
	projectSnapshotGlobalIgnored := false
	projectPreferSharedIgnored := false
	projectExternalAgentsIgnored := false
	projectVerificationIgnored := false
	projectLearningIgnored := false
	projectOCRIgnored := false
	projectModelsIgnored := false
	if applyProject {
		var err error
		projectFile, err = loadFile(projectPath)
		if err != nil {
			return Layers{}, err
		}
		// [budgets] is user-global only: a project file never sets it.
		if projectFile.Budgets != nil {
			projectBudgetsIgnored = true
			projectFile.Budgets = nil
		}
		// [credentials] is user-global only: where the user's keys are kept
		// is the user's choice, not the repository's.
		if projectFile.Credentials != nil {
			projectCredentialsIgnored = true
			projectFile.Credentials = nil
		}
		// snapshots.global_max_bytes is user-global only: strip it before
		// merge so the user value always wins and the project cannot move
		// the cross-workspace ceiling in either direction.
		if projectFile.Snapshots != nil && projectFile.Snapshots.GlobalMaxBytes != nil {
			projectSnapshotGlobalIgnored = true
			projectFile.Snapshots.GlobalMaxBytes = nil
		}
		// [skills].prefer_shared is user-global only: which copy of a skill
		// the user runs is the user's choice, not the repository's, so the
		// merge sees the list as unset rather than letting a project file pick
		// it. Only the copy the merge reads is stripped: the hoist below
		// rewrites the project file from this raw mirror, and a key that is
		// merely ignored must stay on disk where its author put it — otherwise
		// an unrelated [providers] hoist would erase it, and the diagnostic
		// would describe a value that no longer exists.
		mergeProject := projectFile
		if projectFile.Skills != nil && projectFile.Skills.PreferShared != nil {
			projectPreferSharedIgnored = true
			withoutPreference := *projectFile.Skills
			withoutPreference.PreferShared = nil
			mergeProject.Skills = &withoutPreference
		}
		// [external_agents] is user-global only: which programs the agent may
		// run is the user's choice, not the repository's. Only the copy the
		// merge reads is stripped, for the same reason as prefer_shared
		// above: the hoist rewrites the project file from the raw mirror, and
		// a table that is merely ignored must stay on disk where its author
		// put it.
		if mergeProject.ExternalAgents != nil {
			projectExternalAgentsIgnored = true
			mergeProject.ExternalAgents = nil
		}
		// [verification] is user-global only: which commands the agent may
		// run on the user's machine is the user's choice, not a repository's.
		if mergeProject.Verification != nil {
			projectVerificationIgnored = true
			mergeProject.Verification = nil
		}
		// [learning] is user-global only: a project file never chooses what
		// the user's agent learns locally, so the table is stripped before
		// merge and reported, as [verification] is.
		if mergeProject.Learning != nil {
			projectLearningIgnored = true
			mergeProject.Learning = nil
		}
		// [ocr] is user-global only: which OCR runner and endpoint may see the
		// user's source, and which projects it is allowed on, is the user's
		// choice, not the repository's. Like external_agents, only the copy
		// the merge reads is stripped so a table merely ignored stays on disk
		// for its diagnostic to point at.
		if mergeProject.OCR != nil {
			projectOCRIgnored = true
			mergeProject.OCR = nil
		}
		// [models] slots are user-global only: which model the user's agent
		// runs is the user's choice, not the repository's. Only the copy the
		// merge reads is stripped, for the same reason as prefer_shared
		// above: a value that is merely ignored must stay on disk where its
		// author put it. The sparse [models.overrides] table is hoisted into
		// the user config below, like [models.presets].
		if mergeProject.Models != nil &&
			(mergeProject.Models.Default != nil || mergeProject.Models.Fast != nil || mergeProject.Models.Reviewer != nil || mergeProject.Models.Marshal != nil || mergeProject.Models.Thread != nil) {
			projectModelsIgnored = true
			withoutSlots := *mergeProject.Models
			withoutSlots.Default = nil
			withoutSlots.Fast = nil
			withoutSlots.Reviewer = nil
			withoutSlots.Marshal = nil
			withoutSlots.Thread = nil
			mergeProject.Models = &withoutSlots
		}
		projectNorm, projectNotices, nerr := normalizeInteractionFile(mergeProject, LayerProject.String())
		if nerr != nil {
			return Layers{}, fmt.Errorf("normalize config %s: %w", projectPath, nerr)
		}
		interactionNotices = append(interactionNotices, projectNotices...)
		projectHookLayer, hasProjectHookLayer := captureHookLayer(projectNorm, "project", projectPath)
		if err := merge(&cfg, projectNorm); err != nil {
			return Layers{}, fmt.Errorf("merge config %s: %w", projectPath, err)
		}
		if hasProjectHookLayer {
			cfg.Hooks.Layers = append(cfg.Hooks.Layers, projectHookLayer)
		}
		mergeLegacy(&legacy, projectNorm)
		if err := validateInteractionTuple(cfg.Agent); err != nil {
			return Layers{}, fmt.Errorf("config %s: %w", projectPath, err)
		}
	}
	// Hoist [providers]/[models.presets] from the project file into the user
	// config: those sections are user-global only. Runs only when the project
	// layer was actually applied (present, trusted, not skipped). Best-effort:
	// the merged config above already reflects both files, so a hoist failure
	// changes nothing about this session — it is recorded on Layers and the
	// next load retries. The hoist is idempotent: after a successful run the
	// project file no longer carries the sections, so in-session reloads via
	// LoadSessionLayers do not rewrite anything.
	var hoistedProviders, hoistedPresets, hoistedOverrides, hoistConflicts []string
	var hoistError error
	if hasProject && applyProject {
		res, herr := hoistProjectGlobals(userPath, projectPath, &userFile, &projectFile)
		if herr != nil {
			hoistError = herr
		}
		hoistedProviders, hoistedPresets, hoistConflicts = res.providers, res.presets, res.conflicts
		hoistedOverrides = res.overrides
	}
	// The legacy [agent] provider/model pair is read from the raw file
	// mirror (the fields no longer exist on AgentConfig — they moved to
	// [providers] and [models.presets]). The project file wins over the
	// user file when both name a pair. This shim is retained because
	// existing user configs may still use the old format and would
	// silently lose their provider/model on upgrade without it.
	legacyProvider, legacyModel := "", ""
	if projectFile.Agent != nil && projectFile.Agent.Provider != nil && projectFile.Agent.Model != nil {
		legacyProvider, legacyModel = *projectFile.Agent.Provider, *projectFile.Agent.Model
	} else if userFile.Agent != nil && userFile.Agent.Provider != nil && userFile.Agent.Model != nil {
		legacyProvider, legacyModel = *userFile.Agent.Provider, *userFile.Agent.Model
	}
	subtaskSet := (userFile.Agent != nil && userFile.Agent.SubtaskIterations != nil) ||
		(projectFile.Agent != nil && projectFile.Agent.SubtaskIterations != nil)
	// legacySubtaskIterationsDefault (12) was the old implicit default.
	// Treat that legacy value as unset so existing configs receive the
	// current default instead of remaining pinned.
	if subtaskSet && cfg.Agent.SubtaskIterations == legacySubtaskIterationsDefault {
		cfg.Agent.SubtaskIterations = 0
		subtaskSet = false
	}
	migrated := MigrateLegacyAgentModel(&cfg, &legacy, legacyProvider, legacyModel)
	migrated = MigrateEmbeddingRoleBinding(&legacy) || migrated
	// MigrateLegacyRouting reads the two migrations above, so it runs after
	// them and after the raw file's legacy sections have been decoded.
	migrated = MigrateLegacyRouting(&cfg, &legacy) || migrated
	budgetFixes := normalizeBudgets(&cfg.Budgets)
	if err := normalizeCredentials(&cfg.Credentials); err != nil {
		return Layers{}, err
	}
	return Layers{
		ProjectBudgetsIgnored:        projectBudgetsIgnored,
		ProjectCredentialsIgnored:    projectCredentialsIgnored,
		ProjectSnapshotGlobalIgnored: projectSnapshotGlobalIgnored,
		ProjectPreferSharedIgnored:   projectPreferSharedIgnored,
		ProjectExternalAgentsIgnored: projectExternalAgentsIgnored,
		ProjectVerificationIgnored:   projectVerificationIgnored,
		ProjectLearningIgnored:       projectLearningIgnored,
		ProjectOCRIgnored:            projectOCRIgnored,
		ProjectModelsIgnored:         projectModelsIgnored,
		BudgetFixes:                  budgetFixes,
		Default:                      def, User: user, Merged: cfg, Migrated: migrated,
		SubtaskIterationsSet:      subtaskSet,
		SidePanelIgnoredBy:        sidePanelIgnoredBy(userFile, projectFile),
		TranscriptIgnoredBy:       transcriptIgnoredBy(userFile, projectFile),
		LiveBoxIgnoredBy:          liveBoxIgnoredBy(userFile, projectFile),
		RemoteLimitDiscoverySetBy: remoteLimitDiscoverySetBy(userFile, projectFile),
		HoistedProviders:          hoistedProviders,
		HoistedPresets:            hoistedPresets,
		HoistedOverrides:          hoistedOverrides,
		HoistConflicts:            hoistConflicts,
		HoistError:                hoistError,
		InteractionNotices:        interactionNotices,
	}, nil
}

// sidePanelIgnoredBy reports which file layers set a dead [tui.side_panel]
// key (everything but hidden).
func sidePanelIgnoredBy(user, project configFile) []LayerID {
	dead := func(f configFile) bool {
		if f.TUI == nil || f.TUI.SidePanel == nil {
			return false
		}
		sp := f.TUI.SidePanel
		return sp.Enabled != nil || sp.MinWidth != nil || sp.WidthPct != nil ||
			sp.MinCols != nil || sp.MaxCols != nil
	}
	var out []LayerID
	if dead(user) {
		out = append(out, LayerUser)
	}
	if dead(project) {
		out = append(out, LayerProject)
	}
	return out
}

// transcriptIgnoredBy reports which file layers set a key of the retired
// [tui.transcript] table.
func transcriptIgnoredBy(user, project configFile) []LayerID {
	set := func(f configFile) bool {
		if f.TUI == nil || f.TUI.Transcript == nil {
			return false
		}
		return f.TUI.Transcript.Density != nil || f.TUI.Transcript.FoldFinishedTasks != nil
	}
	var out []LayerID
	if set(user) {
		out = append(out, LayerUser)
	}
	if set(project) {
		out = append(out, LayerProject)
	}
	return out
}

// liveBoxIgnoredBy reports which file layers set a key of the retired
// [tui.live_box] table.
func liveBoxIgnoredBy(user, project configFile) []LayerID {
	set := func(f configFile) bool {
		if f.TUI == nil || f.TUI.LiveBox == nil {
			return false
		}
		return f.TUI.LiveBox.Layout != nil
	}
	var out []LayerID
	if set(user) {
		out = append(out, LayerUser)
	}
	if set(project) {
		out = append(out, LayerProject)
	}
	return out
}

// remoteLimitDiscoverySetBy reports which file layers still set the removed
// privacy.remote_limit_discovery key.
func remoteLimitDiscoverySetBy(user, project configFile) []LayerID {
	set := func(f configFile) bool {
		return f.Privacy != nil && f.Privacy.RemoteLimitDiscovery != nil
	}
	var out []LayerID
	if set(user) {
		out = append(out, LayerUser)
	}
	if set(project) {
		out = append(out, LayerProject)
	}
	return out
}

// LayerID identifies which merge layer supplied a value.
type LayerID int

const (
	LayerDefault LayerID = iota
	LayerUser
	LayerProject
)

func (l LayerID) String() string {
	switch l {
	case LayerUser:
		return "user config"
	case LayerProject:
		return "project config"
	default:
		return "default"
	}
}

// Provenance records which layer supplied a value and which lower layer's
// value it overrides (LayerDefault when nothing meaningful is overridden).
type Provenance struct {
	SetBy     LayerID
	Overrides LayerID
}

// ProvenanceOf compares the snapshots at a dotted TOML path.
func (l Layers) ProvenanceOf(dottedPath string) Provenance {
	merged, ok := LookupPath(l.Merged, dottedPath)
	if !ok {
		return Provenance{SetBy: LayerDefault, Overrides: LayerDefault}
	}
	user, _ := LookupPath(l.User, dottedPath)
	def, _ := LookupPath(l.Default, dottedPath)
	if !valuesEqual(merged, user) {
		p := Provenance{SetBy: LayerProject, Overrides: LayerDefault}
		if !valuesEqual(user, def) {
			p.Overrides = LayerUser
		}
		return p
	}
	if !valuesEqual(user, def) {
		return Provenance{SetBy: LayerUser, Overrides: LayerDefault}
	}
	return Provenance{SetBy: LayerDefault, Overrides: LayerDefault}
}

// LoadSessionLayers loads the config layers the way an in-session reload
// sees them: the session's own trust decision decides whether the project
// layer applies, and no prompt is ever possible. Used by callers that
// refresh layers outside startup (the TUI layer reloader, the agent-driven
// config tools) so they cannot reach the interactive trust prompt.
//
// A trusted session keeps the project layer even when no store record can
// confirm it (session-only trust never writes one); an untrusted session
// skips the project layer entirely.
func LoadSessionLayers(home, work string, trusted bool) (Layers, error) {
	opts := LoadOptions{HomeDir: home, WorkingDir: work}
	if trusted {
		opts.TrustResolver = trust.FixedResolver{Decision: trust.DecisionTrustSession}
	} else {
		// Without a resolver the loader consults the trust store, which
		// cannot see a session-only decision; mirror the session's explicit
		// "don't trust" by skipping the project layer.
		opts.SkipProjectConfig = true
	}
	return LoadLayers(opts)
}

// ProjectApplied reports whether the project layer contributed to Merged:
// true when a project config exists, trust allowed it, and at least one
// value differs from the user layer. Tests use it to assert that a reload
// kept (or dropped) the project layer.
func (l Layers) ProjectApplied() bool {
	return !reflect.DeepEqual(l.Merged, l.User)
}

// ProvenanceOfModelOverride compares the snapshots for one
// [models.overrides] entry.
//
// It cannot reuse ProvenanceOf: that walks a dotted TOML path, and an
// override key is a model reference that routinely contains dots
// ("deepseek-v4.1-flash"). The path splitter would read the tail as further
// map keys, the lookup would miss, and every override diagnostic would be
// attributed to the default layer. The entry is looked up directly in each
// layer instead, with an absent entry standing in for the path walk's
// not-found result.
func (l Layers) ProvenanceOfModelOverride(ref string) Provenance {
	lookup := func(c Config) any {
		if ov, ok := c.Models.Overrides[ref]; ok {
			return ov
		}
		return nil
	}
	merged := lookup(l.Merged)
	if merged == nil {
		return Provenance{SetBy: LayerDefault, Overrides: LayerDefault}
	}
	user, def := lookup(l.User), lookup(l.Default)
	if !valuesEqual(merged, user) {
		p := Provenance{SetBy: LayerProject, Overrides: LayerDefault}
		if !valuesEqual(user, def) {
			p.Overrides = LayerUser
		}
		return p
	}
	if !valuesEqual(user, def) {
		return Provenance{SetBy: LayerUser, Overrides: LayerDefault}
	}
	return Provenance{SetBy: LayerDefault, Overrides: LayerDefault}
}

// valuesEqual compares two any values. For the common scalar types
// (string, int, bool, float64) it uses direct == comparison, which is exact
// and avoids reflect.DeepEqual's reflection overhead. Other values —
// including int64, slices, and maps — fall back to reflect.DeepEqual, which
// handles deep structural comparison.
func valuesEqual(a, b any) bool {
	switch a.(type) {
	case string, int, bool, float64:
		return a == b
	default:
		return reflect.DeepEqual(a, b)
	}
}

// LookupPath walks cfg by dotted TOML tags ("tools.shell.allow_network"),
// descending structs and string-keyed maps.
func LookupPath(cfg Config, dottedPath string) (any, bool) {
	var cur any = cfg
	for _, seg := range strings.Split(dottedPath, ".") {
		v := reflect.ValueOf(cur)
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return nil, false
			}
			v = v.Elem()
		}
		switch v.Kind() {
		case reflect.Struct:
			field, ok := fieldByTOMLTag(v, seg)
			if !ok {
				return nil, false
			}
			cur = field.Interface()
		case reflect.Map:
			if v.Type().Key().Kind() != reflect.String {
				return nil, false
			}
			mv := v.MapIndex(reflect.ValueOf(seg))
			if !mv.IsValid() {
				return nil, false
			}
			cur = mv.Interface()
		default:
			return nil, false
		}
	}
	return cur, true
}

// SetPathValue writes value at a dotted TOML path inside cfg, mirroring
// LookupPath: it descends structs by TOML tag and string-keyed maps by key.
// A surface that saved one field to the user config uses it to fold that
// field's stored value into its own baseline, so the fields it has *not*
// saved keep their own baseline instead of being adopted along with it.
//
// It deliberately handles the shapes a single-value setting can hold (a
// string, bool, integer, float or a slice/map of them); anything else is an
// error rather than a silent partial write.
func SetPathValue(cfg *Config, dottedPath string, value any) error {
	if cfg == nil {
		return fmt.Errorf("set %s: nil config", dottedPath)
	}
	segs := strings.Split(dottedPath, ".")
	if len(segs) == 0 {
		return fmt.Errorf("set %s: empty path", dottedPath)
	}
	// A map's value is not addressable, so descending through an existing
	// entry edits a copy: each copy is written back into its map once the leaf
	// has been assigned. Without this, every `providers.<name>.<field>` path —
	// what each provider row writes — could not be folded at all, because the
	// provider is already in the table being descended into.
	type pendingEntry struct {
		table reflect.Value
		key   reflect.Value
		entry reflect.Value
	}
	var pending []pendingEntry
	commit := func() {
		// Deepest first: an inner copy lives inside the outer copy's map.
		for i := len(pending) - 1; i >= 0; i-- {
			pending[i].table.SetMapIndex(pending[i].key, pending[i].entry)
		}
	}
	cur := reflect.ValueOf(cfg).Elem()
	for i, seg := range segs {
		for cur.Kind() == reflect.Pointer {
			if cur.IsNil() {
				cur.Set(reflect.New(cur.Type().Elem()))
			}
			cur = cur.Elem()
		}
		last := i == len(segs)-1
		switch cur.Kind() {
		case reflect.Struct:
			f, ok := fieldByTOMLTag(cur, seg)
			if !ok {
				return fmt.Errorf("set %s: unknown config path", dottedPath)
			}
			if last {
				if err := assignPathValue(f, value); err != nil {
					return err
				}
				commit()
				return nil
			}
			cur = f
		case reflect.Map:
			if cur.Type().Key().Kind() != reflect.String {
				return fmt.Errorf("set %s: %q is not a string-keyed table", dottedPath, seg)
			}
			if cur.IsNil() {
				cur.Set(reflect.MakeMap(cur.Type()))
			}
			key := reflect.ValueOf(seg).Convert(cur.Type().Key())
			if last {
				dst := reflect.New(cur.Type().Elem()).Elem()
				if err := assignPathValue(dst, value); err != nil {
					return err
				}
				cur.SetMapIndex(key, dst)
				commit()
				return nil
			}
			entry := reflect.New(cur.Type().Elem()).Elem()
			if next := cur.MapIndex(key); next.IsValid() {
				// An entry the running config already has: descend into a
				// copy of it and store the copy back once the leaf lands.
				entry.Set(next)
			}
			pending = append(pending, pendingEntry{table: cur, key: key, entry: entry})
			cur = entry
		default:
			if last {
				if err := assignPathValue(cur, value); err != nil {
					return err
				}
				commit()
				return nil
			}
			return fmt.Errorf("set %s: %q is not a table", dottedPath, seg)
		}
	}
	return fmt.Errorf("set %s: empty path", dottedPath)
}

// assignPathValue stores value in dst, following a pointer field by
// allocating it. Types must match exactly (or be convertible), so a caller
// passing the wrong shape gets an error instead of a coerced write.
func assignPathValue(dst reflect.Value, value any) error {
	for dst.Kind() == reflect.Pointer {
		if dst.IsNil() {
			if !dst.CanSet() {
				return fmt.Errorf("cannot allocate %s", dst.Type())
			}
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		dst = dst.Elem()
	}
	if !dst.CanSet() {
		return fmt.Errorf("cannot set %s", dst.Type())
	}
	v := reflect.ValueOf(value)
	if !v.IsValid() {
		return fmt.Errorf("cannot assign nil to %s", dst.Type())
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return fmt.Errorf("cannot assign nil to %s", dst.Type())
		}
		v = v.Elem()
	}
	switch {
	case v.Type() == dst.Type():
		dst.Set(v)
	case v.Type().ConvertibleTo(dst.Type()) && dst.Kind() != reflect.Struct &&
		v.Kind() != reflect.Struct && dst.Kind() != reflect.Map && v.Kind() != reflect.Map:
		dst.Set(v.Convert(dst.Type()))
	default:
		return fmt.Errorf("cannot assign %s to %s", v.Type(), dst.Type())
	}
	return nil
}

func fieldByTOMLTag(v reflect.Value, name string) (reflect.Value, bool) {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("toml")
		if tag == "" {
			tag = strings.ToLower(t.Field(i).Name)
		}
		if tag == name || strings.Split(tag, ",")[0] == name {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

// saveUserConfigValueMu serializes SaveUserConfigValue's read-modify-write of
// the user config. The write rebuilds the whole file from what it read, so two
// concurrent single-key saves would each read before the other wrote and one
// key would be lost — skills.autoload racing skills.prefer_shared, or either
// racing another settings write. Package-level because every writer of that
// file goes through this one helper.
var saveUserConfigValueMu sync.Mutex

// SaveUserConfigValue writes one value at a dotted TOML path into the user
// config file, preserving everything else in it. Used for global-target
// settings edits (person preferences, credentials).
func SaveUserConfigValue(path, dottedPath string, value any) error {
	saveUserConfigValueMu.Lock()
	defer saveUserConfigValueMu.Unlock()

	unlock, err := lockUserConfigFile(path)
	if err != nil {
		return err
	}
	defer unlock()

	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load user config: %w", err)
	}
	if err := setPath(&file, dottedPath, value); err != nil {
		return fmt.Errorf("set %s: %w", dottedPath, err)
	}
	canonical, err := canonicalFileForSave(file, "user config")
	if err != nil {
		return err
	}
	data, err := toml.Marshal(&canonical)
	if err != nil {
		return fmt.Errorf("marshal user config: %w", err)
	}
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		header := "# Marshal global configuration\n"
		data = append([]byte(header), data...)
	}
	return writeUserConfigFile(path, data)
}

// setPath sets value at a dotted TOML path inside the file mirror,
// allocating nil pointers and maps on the way down. Supports string, bool,
// and integer values (the person-preference/credential shapes).
func setPath(file *configFile, dottedPath string, value any) error {
	segs := strings.Split(dottedPath, ".")
	cur := reflect.ValueOf(file).Elem()
	for i, seg := range segs {
		last := i == len(segs)-1
		for cur.Kind() == reflect.Pointer {
			if cur.IsNil() {
				cur.Set(reflect.New(cur.Type().Elem()))
			}
			cur = cur.Elem()
		}
		switch cur.Kind() {
		case reflect.Struct:
			f, ok := fieldByTOMLTag(cur, seg)
			if !ok {
				return fmt.Errorf("unknown config path %q", dottedPath)
			}
			if last {
				return assignReflect(f, value)
			}
			cur = f
		case reflect.Map:
			if cur.Type().Key().Kind() != reflect.String {
				return fmt.Errorf("unsupported map at %q", seg)
			}
			if cur.IsNil() {
				cur.Set(reflect.MakeMap(cur.Type()))
			}
			elemType := cur.Type().Elem()
			mv := cur.MapIndex(reflect.ValueOf(seg))
			if !mv.IsValid() {
				nv := reflect.New(elemType).Elem()
				if last {
					if err := assignReflect(nv, value); err != nil {
						return err
					}
				}
				cur.SetMapIndex(reflect.ValueOf(seg), nv)
				mv = cur.MapIndex(reflect.ValueOf(seg))
			} else if last {
				nv := reflect.New(elemType).Elem()
				if err := assignReflect(nv, value); err != nil {
					return err
				}
				cur.SetMapIndex(reflect.ValueOf(seg), nv)
				return nil
			}
			// descend: maps are not addressable, so copy out, write back after struct descent
			tmp := reflect.New(elemType).Elem()
			tmp.Set(mv)
			cur.SetMapIndex(reflect.ValueOf(seg), tmp)
			parentMap := cur
			mapKey := reflect.ValueOf(seg)
			cur = tmp
			defer func(p reflect.Value, k reflect.Value, v reflect.Value) {
				p.SetMapIndex(k, v)
			}(parentMap, mapKey, tmp)
		default:
			return fmt.Errorf("cannot descend into %q", seg)
		}
	}
	return nil
}

func assignReflect(dst reflect.Value, value any) error {
	for dst.Kind() == reflect.Pointer {
		if dst.IsNil() {
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		dst = dst.Elem()
	}
	src := reflect.ValueOf(value)
	if !src.IsValid() {
		return fmt.Errorf("nil value")
	}
	if src.Type().AssignableTo(dst.Type()) {
		dst.Set(src)
		return nil
	}
	if src.Type().ConvertibleTo(dst.Type()) && dst.Kind() >= reflect.Int && dst.Kind() <= reflect.Int64 {
		dst.Set(src.Convert(dst.Type()))
		return nil
	}
	return fmt.Errorf("cannot assign %T to %s", value, dst.Type())
}

// normalizeCredentials applies the [credentials] defaults and refuses a value
// Marshal does not know. An empty value is the keychain for agent_keys and auto
// for sign_ins, as it is unwritten; anything else fails the config rather than
// silently choosing a store the user did not ask for.
func normalizeCredentials(c *CredentialsConfig) error {
	switch c.AgentKeys {
	case "":
		c.AgentKeys = AgentKeysKeychain
	case AgentKeysKeychain, AgentKeysFile:
	default:
		return fmt.Errorf(`[credentials] agent_keys = %q: use "keychain" or "file"`, c.AgentKeys)
	}
	switch c.SignIns {
	case "":
		c.SignIns = SignInsAuto
	case SignInsAuto, SignInsKeychain, SignInsFile:
	default:
		return fmt.Errorf(`[credentials] sign_ins = %q: use "auto", "keychain" or "file"`, c.SignIns)
	}
	return nil
}

// normalizeBudgets replaces invalid [budgets] values with their defaults and
// returns the dotted paths it fixed: unknown actions, and negative caps.
func normalizeBudgets(b *BudgetsConfig) []string {
	var fixed []string
	if b.DailyUSD < 0 {
		b.DailyUSD = 0
		fixed = append(fixed, "budgets.daily_usd")
	}
	if b.PerAgentUSD < 0 {
		b.PerAgentUSD = 0
		fixed = append(fixed, "budgets.per_agent_usd")
	}
	if b.OnDailyCap != "warn" && b.OnDailyCap != "block" {
		b.OnDailyCap = "warn"
		fixed = append(fixed, "budgets.on_daily_cap")
	}
	if b.OnAgentCap != "warn" && b.OnAgentCap != "pause" {
		b.OnAgentCap = "warn"
		fixed = append(fixed, "budgets.on_agent_cap")
	}
	return fixed
}
