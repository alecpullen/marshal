package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/web/bridge/contract"
)

// Audit event names. Only security-relevant actions are recorded: a log
// that captures everything is one nobody reads.
const (
	AuditSpawn               = "spawn"
	AuditSpawnDenied         = "spawn_denied"
	AuditPendingApproved     = "pending_approved"
	AuditPendingDenied       = "pending_denied"
	AuditGateOverride        = "gate_override"
	AuditPush                = "push"
	AuditPatchExport         = "patch_export"
	AuditClientCreated       = "client_created"
	AuditClientRevoked       = "client_revoked"
	AuditRepoRegistered      = "repo_registered"
	AuditRepoRemoved         = "repo_removed"
	AuditPrune               = "prune"
	AuditReviewComment       = "review_comment"
	AuditSkillInstalled      = "skill_installed"
	AuditSkillRemoved        = "skill_removed"
	AuditPluginInstalled     = "plugin_installed"
	AuditPluginRemoved       = "plugin_removed"
	AuditMemoryDeleted       = "memory_deleted"
	AuditPreferenceCreated   = "preference_created"
	AuditPreferenceEdited    = "preference_edited"
	AuditPreferenceApproved  = "preference_approved"
	AuditPreferenceDismissed = "preference_dismissed"
	AuditPreferenceForgotten = "preference_forgotten"
	AuditPreferenceConverted = "preference_converted"
	// The project suggestion ledger: a person edits, approves, dismisses or
	// undoes one suggestion. The detail is the suggestion's id.
	AuditSuggestionApproved  = "suggestion_approved"
	AuditSuggestionDismissed = "suggestion_dismissed"
	AuditSuggestionUndone    = "suggestion_undone"
	AuditSuggestionEdited    = "suggestion_edited"
	AuditModelsChanged       = "models_changed"
	AuditBudgetsChanged      = "budgets_changed"
	AuditBudgetOverride      = "budget_override"
	AuditWatchStarted        = "watch_started"
	AuditWatchStopped        = "watch_stopped"
	AuditRerouteFailed       = "reroute_failed"
	AuditSecretSet           = "secret_set"
	AuditSecretDeleted       = "secret_deleted"
	AuditCARotated           = "ca_rotated"
	AuditNetworkDecision     = "network_decision"

	// The external agents a project's own starts may run on. An agent's
	// change carries no detail — a command line can hold anything — and a
	// secret's carries the agent and the variable's name, never the value.
	AuditExternalAgentsChanged       = "external_agents_changed"
	AuditExternalAgentsAllowed       = "external_agents_allowed"
	AuditExternalAgentsRevoked       = "external_agents_revoked"
	AuditExternalAgentSecretSet      = "external_agent_secret_set"
	AuditExternalAgentSecretDeleted  = "external_agent_secret_deleted"
	AuditExternalAgentAccountSet     = "external_agent_account_set"
	AuditExternalAgentAccountRemoved = "external_agent_account_removed"
	// An install from the ACP registry records the entry, its version and the
	// first twelve characters of the checksum that was confirmed — enough to
	// tell two releases apart, and no more.
	AuditExternalAgentInstalled  = "external_agent_installed"
	AuditExternalAgentRolledBack = "external_agent_rolled_back"

	AuditWorkspaceCreated   = "workspace_created"
	AuditWorkspacePublished = "workspace_published"
	AuditWorkspaceDeleted   = "workspace_deleted"
	AuditWorkspaceBuild     = "workspace_build"
	AuditWorkspaceSnapshot  = "workspace_snapshot"
	AuditAgentTimeout       = "agent_timeout"
	AuditProjectSettings    = "project_settings"
	AuditTerminalOpened     = "terminal_opened"
	AuditTerminalClosed     = "terminal_closed"
	AuditRecipeSaved        = "recipe_saved"
	AuditRecipeDeleted      = "recipe_deleted"
	AuditScheduleSaved      = "schedule_saved"
	AuditScheduleDeleted    = "schedule_deleted"
	AuditStatusLinkCreated  = "status_link_created"
	AuditStatusLinkRevoked  = "status_link_revoked"
	AuditNotificationsSaved = "notifications_saved"
	AuditMemoryPromoted     = "memory_promoted"

	AuditWebhookSecretSet   = "webhook_secret_set"
	AuditReviewPosted       = "review_posted"
	AuditReviewDiscarded    = "review_discarded"
	AuditReviewSentToAuthor = "review_sent_to_author"
	AuditCIFixerResult      = "ci_fixer_result"

	// The pull request fix path: every dispatch, stop, granted round and
	// outcome is recorded with who asked.
	AuditPullFixDispatched = "pull_fix_dispatched"
	AuditPullFixGranted    = "pull_fix_granted"
	AuditPullFixStopped    = "pull_fix_stopped"
	AuditPullFixOutcome    = "pull_fix_outcome"
)

// defaultAuditMaxBytes is when a file rotates. Records are small, so a
// busy fleet still greps in milliseconds.
const defaultAuditMaxBytes = 16 << 20

// AuditEvent is one record.
//
// There is deliberately no field capable of holding a credential — no
// token, no hash, no header, no environment. Every field is an
// identifier, an enumerated reason, or a byte count. That is why the
// redaction test can assert the property rather than scrub for it: a
// secret has nowhere to go.
type AuditEvent struct {
	TS       time.Time `json:"ts"`
	Event    string    `json:"event"`
	OwnerID  string    `json:"ownerId,omitempty"`
	AgentID  string    `json:"agentId,omitempty"`
	ClientID string    `json:"clientId,omitempty"`
	RepoID   string    `json:"repoId,omitempty"`
	Origin   string    `json:"origin,omitempty"`
	// Reason is an operator- or policy-supplied explanation: a gate
	// override's justification, or why a spawn was refused.
	Reason string `json:"reason,omitempty"`
	// Detail is a short non-sensitive specific: a branch name, a repo id.
	Detail string `json:"detail,omitempty"`
	// Bytes is set by prune records.
	Bytes int64 `json:"bytes,omitempty"`
}

// AuditRecord is contract.AuditRecord: one state-changing request the daemon
// answered (docs/who-did-what/design.md D4). It shares the month file with the
// security events above, and a line is told apart by the surface it carries:
// every request record names one, and no event does.
type AuditRecord = contract.AuditRecord

// AuditChange is contract.AuditChange: one field a settings write changed,
// named, and given its new value only when the field is on the allowlist (D8).
type AuditChange = contract.AuditChange

// AuditPage is contract.AuditPage: GET /api/audit's answer.
type AuditPage = contract.AuditPage

// The surfaces a record may name.
const (
	AuditSurfaceSocket = contract.AuditSurfaceSocket
	AuditSurfaceWeb    = contract.AuditSurfaceWeb
	AuditSurfaceMCP    = contract.AuditSurfaceMCP
)

// AuditLog is an append-only JSONL store. One directory holds both the
// security events and the request records, one file a month, because they are
// one log: what changed and who changed it are the same question (D4).
type AuditLog struct {
	dir      string
	maxBytes int64
	// retention is how long a month file is kept ([daemon]
	// audit_retention_days). Zero keeps everything. It is set once before
	// serving (SetRetention) and read by Sweep.
	retention time.Duration
	mu        sync.Mutex
	// lastErr is the newest write or sweep failure, so the daemon's health can
	// report that records are being lost without the failing request itself
	// paying for it (task 1). It is nil until something fails.
	lastErr atomic.Pointer[auditFailure]
}

// auditFailure is the newest failure to write or to sweep: when, and what.
type auditFailure struct {
	At  time.Time
	Err string
}

func NewAuditLog(stateDir string) *AuditLog {
	return &AuditLog{dir: filepath.Join(stateDir, "audit"), maxBytes: defaultAuditMaxBytes}
}

// SetRetention sets how long a month file is kept. A zero or negative duration
// keeps every file: retention is the only removal this log ever performs, and
// an operator who asks for none gets none (D4).
func (a *AuditLog) SetRetention(d time.Duration) {
	a.mu.Lock()
	a.retention = d
	a.mu.Unlock()
}

// Retention is the retention window this log keeps.
func (a *AuditLog) Retention() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.retention
}

// Failure reports the newest write or sweep failure, and whether there is one.
// A daemon that cannot write its audit log keeps answering requests; it says
// so here (task 1).
func (a *AuditLog) Failure() (time.Time, string, bool) {
	if f := a.lastErr.Load(); f != nil {
		return f.At, f.Err, true
	}
	return time.Time{}, "", false
}

// noteFailure remembers err as the newest failure, and never fails a caller
// that was already going to answer its request.
func (a *AuditLog) noteFailure(err error) {
	if err == nil {
		return
	}
	a.lastErr.Store(&auditFailure{At: time.Now().UTC(), Err: err.Error()})
}

// forgetFailure clears a remembered failure once a write has succeeded, so the
// health report describes the log as it is rather than as it once was.
func (a *AuditLog) forgetFailure() {
	a.lastErr.Store(nil)
}

// currentAuditName is the active file for a moment in time.
func currentAuditName(t time.Time) string {
	return t.UTC().Format("2006-01") + ".jsonl"
}

// Append writes one record. It stamps TS so callers cannot backdate.
func (a *AuditLog) Append(e AuditEvent) error {
	e.TS = time.Now().UTC()
	return a.writeLine(e.TS, e)
}

// AppendRecord writes one state-changing request's record (D4). Every record
// names its surface, which is what tells it from a security event in the same
// file.
func (a *AuditLog) AppendRecord(rec AuditRecord) error {
	now := time.Now().UTC()
	rec.TS = now.Format(time.RFC3339Nano)
	return a.writeLine(now, rec)
}

// writeLine appends v to the month file for at, as one line in one write call.
//
// One lock covers the whole append, so two requests finishing at the same
// instant cannot interleave: a reader never sees half a record. The file is
// opened 0600 and the directory 0700 — the log names who did what, which is not
// for another account on the machine.
//
// The line is on the kernel's hands before the caller is told the outcome, and
// it is not fsynced: one fsync per request is a disk round trip on every
// mutation, and the record this protects is a fact about a change the request
// has not yet reported. A daemon that loses the last few records to a power cut
// loses them from the same instant as the response that was in flight.
func (a *AuditLog) writeLine(at time.Time, v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		a.noteFailure(fmt.Errorf("bridge: encode audit record: %w", err))
		return err
	}
	line = append(line, '\n')

	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		err = fmt.Errorf("bridge: create audit dir: %w", err)
		a.noteFailure(err)
		return err
	}
	path := filepath.Join(a.dir, currentAuditName(at))
	if err := a.rotateIfNeeded(path); err != nil {
		a.noteFailure(err)
		return err
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		err = fmt.Errorf("bridge: open audit log: %w", err)
		a.noteFailure(err)
		return err
	}
	if _, err := f.Write(line); err != nil {
		err = fmt.Errorf("bridge: write audit log: %w", err)
		a.noteFailure(err)
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		err = fmt.Errorf("bridge: close audit log: %w", err)
		a.noteFailure(err)
		return err
	}
	// One good line after a failure means the disk, the directory or the
	// mount is back: the health report describes the log as it is.
	a.forgetFailure()
	return nil
}

// rotateIfNeeded renames a full file aside so the active one stays
// small. Records are never rewritten, only rolled over.
func (a *AuditLog) rotateIfNeeded(path string) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() < a.maxBytes {
		return nil
	}
	for n := 1; ; n++ {
		rolled := fmt.Sprintf("%s.%d", path, n)
		if _, err := os.Stat(rolled); os.IsNotExist(err) {
			return os.Rename(path, rolled)
		}
	}
}

// Tail returns up to n of the most recent records, oldest first. It
// reads only the active file: the UI feed shows recent activity, while
// investigation greps the directory directly.
func (a *AuditLog) Tail(n int) ([]AuditEvent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	path := filepath.Join(a.dir, currentAuditName(time.Now()))
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []AuditEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var e AuditEvent
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue // a torn final line must not break the feed
		}
		if e.Event == "" {
			// A request record shares the file and has no event name; this
			// feed is the security events, and a record is read by Records.
			continue
		}
		out = append(out, e)
		if len(out) > n {
			out = out[1:]
		}
	}
	return out, sc.Err()
}

// auditFileName is one month file, with or without its roll suffix.
var auditFileName = regexp.MustCompile(`^(\d{4}-\d{2})\.jsonl(?:\.(\d+))?$`)

// auditFile is one file in the audit directory, in newest-first order.
type auditFile struct {
	name string
	// month is the "YYYY-MM" the file belongs to, and roll is 0 for the
	// active file, 1 for the first file rolled aside, and so on. Within one
	// month a higher roll is older: the active file is being written now.
	month string
	roll  int
}

// auditFileKey reads a file name as the month and roll auditFiles sorts by, so
// a cursor naming a file is placed on the same scale as the files it walks. A
// name this log did not write has no key.
func auditFileKey(name string) (auditFile, bool) {
	m := auditFileName.FindStringSubmatch(name)
	if m == nil {
		return auditFile{}, false
	}
	roll := 0
	if m[2] != "" {
		n, err := strconv.Atoi(m[2])
		if err != nil {
			return auditFile{}, false
		}
		roll = n
	}
	return auditFile{name: name, month: m[1], roll: roll}, true
}

// olderThan reports whether f comes after cur in auditFiles' newest-first
// order: an earlier month, or a rolled-aside file within the same month.
func (f auditFile) olderThan(cur auditFile) bool {
	if f.month != cur.month {
		return f.month < cur.month
	}
	return f.roll > cur.roll
}

// auditFiles lists the log's month files, newest first. A directory that is
// missing, or that is not a directory at all because nothing could ever be
// written to it, has no files to list: reading a broken log answers nothing
// rather than failing the read.
func (a *AuditLog) auditFiles() ([]auditFile, error) {
	if info, err := os.Stat(a.dir); err != nil || !info.IsDir() {
		return nil, nil
	}
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return nil, err
	}
	out := make([]auditFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		f, ok := auditFileKey(e.Name())
		if !ok {
			continue // not a month file this log wrote
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].month != out[j].month {
			return out[i].month > out[j].month
		}
		return out[i].roll < out[j].roll
	})
	return out, nil
}

// auditCursor is where a page stopped: the file, and the line to resume at,
// walking downward. It is inclusive, so the line it names is the next record
// considered.
func auditCursor(name string, line int) string {
	return name + ":" + strconv.Itoa(line)
}

// parseAuditCursor splits a cursor this log wrote. A cursor it cannot read is
// no cursor: a caller who mangles one starts from the newest record rather than
// being refused, because a read must never fail over a paging token.
func parseAuditCursor(cursor string) (string, int, bool) {
	name, line, ok := strings.Cut(strings.TrimSpace(cursor), ":")
	if !ok || name == "" {
		return "", 0, false
	}
	n, err := strconv.Atoi(line)
	if err != nil || n < 0 {
		return "", 0, false
	}
	return name, n, true
}

// AuditQuery narrows a read of the log (D5). Every field is optional: a query
// with none is the newest page.
type AuditQuery struct {
	// Since and Until bound the records by when they were answered, inclusive.
	// A zero time does not bound.
	Since, Until time.Time
	// Actor matches a record's actor by kind ("owner", "person", "client", …)
	// or by name (the person the proxy named, a client's id).
	Actor string
	// Surface, Project and Item match those fields exactly.
	Surface string
	Project string
	Item    string
	// Limit is the page size; zero asks for the default, and a value past the
	// maximum is cut to it.
	Limit int
	// Cursor is the token a previous page answered with. Empty starts at the
	// newest record.
	Cursor string
}

// defaultAuditPage and maxAuditPage bound one read. The log is read by a
// person, in a screen that loads the next page as they scroll.
const (
	defaultAuditPage = 50
	maxAuditPage     = 200
)

// Records answers one page of the log, newest first, with the cursor for the
// next page ("" when this was the last).
//
// The walk is newest month first and, within a file, last line first: appends
// only ever land at the end, so a page read while a request is being recorded
// sees the records before it and none after.
func (a *AuditLog) Records(q AuditQuery) ([]AuditRecord, string, error) {
	files, err := a.auditFiles()
	if err != nil {
		return nil, "", err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultAuditPage
	}
	if limit > maxAuditPage {
		limit = maxAuditPage
	}
	startName, startLine, haveStart := parseAuditCursor(q.Cursor)
	startKey, haveKey := auditFileKey(startName)

	out := make([]AuditRecord, 0, limit)
	started := !haveStart
	for _, f := range files {
		if !started {
			switch {
			case f.name == startName:
				started = true
			case haveKey && f.olderThan(startKey):
				// The cursor's own file is gone: the retention sweep took it
				// between pages, or a roll replaced it. Continue with the
				// surviving files older than it rather than answering a blank
				// page that silently ends the walk.
				started = true
			default:
				continue
			}
		}

		lines, err := readAuditLines(filepath.Join(a.dir, f.name))
		if err != nil {
			return out, "", err
		}
		from := len(lines) - 1
		if haveStart && f.name == startName && startLine < len(lines) {
			from = startLine
		}
		for i := from; i >= 0; i-- {
			rec, ok := decodeAuditRecord(lines[i])
			if !ok || !recordMatches(rec, q) {
				continue
			}
			if len(out) == limit {
				return out, auditCursor(f.name, i), nil
			}
			out = append(out, rec)
		}
	}
	return out, "", nil
}

// readAuditLines returns a file's lines, trimmed of their newline. A file that
// vanished between the listing and the read is empty rather than an error: a
// sweep may remove it while a page is being walked.
func readAuditLines(path string) ([][]byte, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lines := make([][]byte, 0, 64)
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, []byte(line))
	}
	return lines, nil
}

// decodeAuditRecord reads one line as a request record, and reports whether it
// is one. A line carrying no surface is a security event, which this reader
// does not answer.
func decodeAuditRecord(line []byte) (AuditRecord, bool) {
	var rec AuditRecord
	if json.Unmarshal(line, &rec) != nil {
		return rec, false // a torn final line must not break the page
	}
	if strings.TrimSpace(rec.Surface) == "" {
		return rec, false
	}
	return rec, true
}

// recordMatches reports whether rec passes q's filters. The cursor is the
// walk's business, not a filter.
func recordMatches(r AuditRecord, q AuditQuery) bool {
	if q.Surface != "" && r.Surface != q.Surface {
		return false
	}
	if q.Project != "" && r.Project != q.Project {
		return false
	}
	if q.Item != "" && r.Item != q.Item {
		return false
	}
	if q.Actor != "" && r.Actor.Kind != q.Actor && r.Actor.Name != q.Actor {
		return false
	}
	if !q.Since.IsZero() || !q.Until.IsZero() {
		ts, err := time.Parse(time.RFC3339Nano, r.TS)
		if err != nil {
			return false
		}
		if !q.Since.IsZero() && ts.Before(q.Since) {
			return false
		}
		if !q.Until.IsZero() && ts.After(q.Until) {
			return false
		}
	}
	return true
}

// Sweep removes the month files older than the retention window, and nothing
// else: a file it does not recognise, a directory beside them, and the active
// month all stay. It runs at start-up and once a day (D4).
//
// Age is the file's own modification time, which a record's append refreshes,
// so a month that is still being written is never swept away by its name.
func (a *AuditLog) Sweep(now time.Time) (int, error) {
	a.mu.Lock()
	retention := a.retention
	a.mu.Unlock()
	if retention <= 0 {
		return 0, nil
	}
	entries, err := os.ReadDir(a.dir)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		a.noteFailure(err)
		return 0, err
	}
	cutoff := now.Add(-retention)
	removed := 0
	for _, e := range entries {
		if e.IsDir() || !auditFileName.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // removed under us, or unreadable: nothing to sweep
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(a.dir, e.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			a.noteFailure(err)
			return removed, err
		}
		removed++
	}
	return removed, nil
}

// The server's side of retention: the log it records into, the window it keeps,
// and the two sweeps D4 asks for — one at start-up and one a day.

// auditLog is the log this server records into. It is the fleet's, so a bridge
// that keeps no fleet state keeps no audit log, and recording is a no-op rather
// than a failure.
func (s *Server) auditLog() *AuditLog {
	if s.fleet == nil {
		return nil
	}
	return s.fleet.audit
}

// SetAuditRetention sets how long the audit log is kept and sweeps once, at
// start-up (D4). Zero keeps every record.
func (s *Server) SetAuditRetention(d time.Duration) {
	log := s.auditLog()
	if log == nil {
		return
	}
	log.SetRetention(d)
	s.SweepAudit()
}

// SweepAudit applies the retention window once, and reports how many files it
// removed. A sweep that fails is logged and never fails anything else: a log
// larger than the operator asked for is not a reason to stop serving.
func (s *Server) SweepAudit() int {
	log := s.auditLog()
	if log == nil {
		return 0
	}
	removed, err := log.Sweep(time.Now())
	if err != nil {
		slog.Default().Warn("bridge: audit retention sweep failed", "err", err)
	}
	return removed
}

// auditSweepEvery is how often the retention sweep runs after start-up. D4 says
// once a day; the ticker starts a full interval later, so a daemon that
// restarts often still sweeps once per day of uptime rather than on every
// start.
const auditSweepEvery = 24 * time.Hour

// SweepAuditDaily applies the retention window once a day until ctx is
// canceled. It is the second half of D4's rule: SetAuditRetention sweeps at
// start-up, and this keeps a long-running daemon from writing past the window.
func (s *Server) SweepAuditDaily(ctx context.Context) {
	t := time.NewTicker(auditSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.SweepAudit()
		}
	}
}
