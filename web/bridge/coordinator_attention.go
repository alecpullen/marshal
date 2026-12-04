package bridge

// coordinator_attention.go is the host-scoped attention read: what needs a
// person across one coordinated task's explicit targets, and what of it this
// home could actually read.
//
// The read is scoped to the task's own targets — its qualified scope, the
// projects it was bound to, or (when it named none) this host's projects, and
// never an enrolled host nobody named. A target on another daemon is a
// *decision someone else owns*: that daemon's policy, its intake queue and its
// operator settle it, so this read does not invent an entry for it. It reports
// what it holds for that host — the last evidence, and its age — as a source in
// state "remote".
//
// That is what keeps the two claims apart. "Nothing needs you" is only ever said
// when every source was read fresh here and none of them contributed an entry. A
// remote target is never fresh, so a task that delegates to a disconnected host
// can never produce an all-clear: the answer says which host it could not read,
// when it last heard from it, and why.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// coordinatorAttentionScoped is one task's attention read, qualified by host.
//
// It is the shape the browser and the coordinator's own conversation both read,
// so the two cannot disagree about what needs a person or about which host is
// accountable for a decision.
func (s *Server) coordinatorAttentionScoped(task contract.CoordinatorTask) contract.CoordinatorAttention {
	now := s.coordinatorNow()
	out := contract.CoordinatorAttention{
		TaskID:     task.ID,
		Host:       task.Host,
		Entries:    []contract.CoordinatorAttentionEntry{},
		Sources:    []contract.CoordinatorSource{},
		ObservedAt: now,
	}
	if s.fleet == nil || s.fleet.ws == nil {
		// There is no fleet to read, so no source was read: that is incomplete
		// coverage, never an all-clear.
		out.Partial = true
		return out
	}

	byRoot, observed := s.coordinatorEvidence(now)
	instance := s.instanceIdentity()
	seen := make(map[string]bool, 4)
	for _, entry := range s.coordinatorScopeEntries(task) {
		projectID := strings.TrimSpace(entry.ProjectID)
		if projectID == "" {
			continue
		}
		host := strings.TrimSpace(entry.Host)
		key := coordinatorTargetKey(host, projectID)
		if seen[key] {
			continue
		}
		seen[key] = true
		if host != "" && host != instance {
			// Another daemon owns this project. Its decisions stay there; this
			// home reports the evidence it holds and never a verdict.
			out.Sources = append(out.Sources, s.coordinatorRemoteSource(projectID, host, now))
			out.Partial = true
			continue
		}
		source := contract.CoordinatorSource{ProjectID: projectID, State: contract.CoordinatorSourceFresh}
		root, ok := s.fleet.ws.ProjectRootByID(projectID)
		if !ok {
			source.State, source.Reason = contract.CoordinatorSourceUnavailable, "this host does not hold the project"
			out.Sources = append(out.Sources, source)
			out.Partial = true
			continue
		}
		if !s.coordinatorReadAllowed(task, projectID) {
			source.State, source.Reason = contract.CoordinatorSourceUnauthorized, "the task's read access to the project is not granted"
			out.Sources = append(out.Sources, source)
			out.Partial = true
			continue
		}
		if at, ok := observed[root]; ok {
			source.ObservedAt = at.UnixMilli()
			if now.Sub(at) > coordinatorFreshWindow {
				source.State, source.Reason = contract.CoordinatorSourceStale, "the newest evidence is older than the freshness window"
				out.Partial = true
			}
		}
		// An entry only reaches a caller whose read the policy still allows,
		// and its destination is built here rather than by the caller: a link
		// to a source this task cannot read would leak what it points at.
		out.Entries = append(out.Entries, byRoot[root]...)
		out.Sources = append(out.Sources, source)
	}
	// Oldest first, so the ask that has waited longest is what a reader sees
	// first. The order is stable, so equal ages keep their source order.
	sort.SliceStable(out.Entries, func(i, j int) bool {
		return out.Entries[i].AgeSeconds > out.Entries[j].AgeSeconds
	})
	if len(out.Sources) == 0 {
		// No target could be named: nothing was read, so nothing is clear.
		out.Partial = true
	}
	out.AllClear = len(out.Entries) == 0 && !out.Partial
	return out
}

// coordinatorRemoteSource is one destination's contribution to a read: the last
// evidence this home holds for it, and why it has no current one.
//
// It is never fresh. A source that claimed to be fresh would be saying this home
// read a daemon it does not read, and a read that says that can produce an
// all-clear for work nobody looked at.
func (s *Server) coordinatorRemoteSource(projectID, host string, now time.Time) contract.CoordinatorSource {
	source := contract.CoordinatorSource{
		ProjectID: projectID,
		Host:      host,
		State:     contract.CoordinatorSourceRemote,
	}
	rec, held := s.coordinatorDestinationEvidence(host)
	if !held || rec.ObservedAt.IsZero() {
		source.Reason = "decisions for this project stay on that host; this home has no evidence from it yet"
		return source
	}
	source.ObservedAt = rec.ObservedAt.UnixMilli()
	source.Reason = fmt.Sprintf("decisions for this project stay on that host; the last evidence this home has from it is from %s",
		s.coordinatorAgeWords(rec.ObservedAt, now))
	if rec.LastError != "" {
		source.Reason += ": " + rec.LastError
	} else if now.Sub(rec.ObservedAt) > coordinatorFreshWindow {
		source.Reason += ", and it has not answered since"
	}
	return source
}

// coordinatorAgeWords says how long ago an observation was, in the few words a
// person reads in a source line.
func (s *Server) coordinatorAgeWords(at, now time.Time) string {
	age := now.Sub(at)
	if age < 0 {
		age = 0
	}
	switch {
	case age < time.Minute:
		return "under a minute ago"
	case age < time.Hour:
		minutes := int(age.Round(time.Minute) / time.Minute)
		return fmt.Sprintf("%d %s ago", minutes, plural(minutes, "minute", "minutes"))
	case age < 24*time.Hour:
		hours := int(age.Round(time.Hour) / time.Hour)
		return fmt.Sprintf("%d %s ago", hours, plural(hours, "hour", "hours"))
	}
	days := int(age.Round(24*time.Hour) / (24 * time.Hour))
	return fmt.Sprintf("%d %s ago", days, plural(days, "day", "days"))
}
