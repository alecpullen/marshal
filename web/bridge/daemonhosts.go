package bridge

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// daemonHostsPath is the tunnel helper's report: PUT, socket only.
const daemonHostsPath = "/api/daemon/hosts"

// DaemonHost is contract.DaemonHost; see that declaration.
type DaemonHost = contract.DaemonHost

// HostList is contract.HostList; see that declaration.
type HostList = contract.HostList

// reportHosts takes the tunnel helper's report and replaces the last one
// (one-daemon D7). A report that names no host, or a state the contract does
// not define, changes nothing: the helper and the daemon are one program, so a
// refused report is a bug worth seeing rather than a fact to store.
//
// The report is transport only — an alias, an SSH destination, a socket and a
// state. A peer identity in it is ignored: identities are what this daemon
// confirms for itself (hostidentity.go), never what a report asserts.
func (s *Server) reportHosts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", http.MethodPut)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "the hosts report is a PUT"})
		return
	}
	var report contract.DaemonHostsReport
	if !decodeJSON(w, r, &report) {
		return
	}
	for i, h := range report.Hosts {
		if h.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host %d has no name", i)})
			return
		}
		switch h.State {
		case contract.HostConnecting, contract.HostLive, contract.HostDown:
		default:
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("host %q has an unknown state %q", h.Name, h.State)})
			return
		}
	}
	// Enrollment is this daemon's own record, not the report's: the helper
	// reports what the fleet file names it, and when its own attempt last
	// changed state. A host keeps the enrollment time already recorded for it,
	// so a report that repeats a profile does not read as a new one, and a
	// profile the report has not named before is enrolled now.
	enrolled := s.enrolledAt()
	now := s.hostsNow().UnixMilli()
	hosts := make([]DaemonHost, len(report.Hosts))
	for i, h := range report.Hosts {
		// The report is transport only: a peer identity, a problem and an
		// enrollment time in it are ignored. The first two are what this
		// daemon confirms for itself (hostidentity.go, hostProblem), and the
		// third is the record of when its own fleet file first named the host.
		h.InstanceID, h.Identity = "", ""
		h.Problem = nil
		h.EnrolledAt = enrolled[h.Name]
		if h.EnrolledAt == 0 {
			h.EnrolledAt = now
		}
		hosts[i] = h
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].Name < hosts[j].Name })
	s.hostsMu.Lock()
	s.hosts = hosts
	s.hostsMu.Unlock()
	// A host that has just been reported is asked who it is at once: the
	// report is this daemon's discovery of it, so its identity is pinned at
	// the first confirmed answer rather than whenever a caller first resolves a
	// reference. It is best effort — a host that does not answer keeps the pin
	// it had — and the report is stored either way.
	s.confirmHosts(r.Context(), hosts)
	w.WriteHeader(http.StatusNoContent)
}

// hostsNow is the clock the hosts report is read against: the fleet's, so a
// test's clock reaches it, and the wall clock on a server without a fleet.
func (s *Server) hostsNow() time.Time {
	if s.fleet != nil {
		return s.fleet.now()
	}
	return time.Now().UTC()
}

// snapshotHosts is the last report as the tunnel helper made it, sorted by
// name and never nil. Identity, a problem and an enrollment time are this
// daemon's own knowledge, so they are not in it: see reportedHosts and
// enrolledAt.
func (s *Server) snapshotHosts() []DaemonHost {
	s.hostsMu.Lock()
	defer s.hostsMu.Unlock()
	if len(s.hosts) == 0 {
		return []DaemonHost{}
	}
	out := make([]DaemonHost, len(s.hosts))
	copy(out, s.hosts)
	for i := range out {
		out[i].InstanceID, out[i].Identity = "", ""
		out[i].Problem, out[i].EnrolledAt = nil, 0
	}
	return out
}

// enrolledAt is when this daemon's fleet file first named each host, by name.
// It is the daemon's own record, kept across reports by reportHosts.
func (s *Server) enrolledAt() map[string]int64 {
	s.hostsMu.Lock()
	defer s.hostsMu.Unlock()
	if len(s.hosts) == 0 {
		return nil
	}
	out := make(map[string]int64, len(s.hosts))
	for _, h := range s.hosts {
		if h.EnrolledAt > 0 {
			out[h.Name] = h.EnrolledAt
		}
	}
	return out
}

// reportedHosts is the last report with what this daemon has confirmed about
// each host's peer: its identity, and the instances those aliases reach.
func (s *Server) reportedHosts() []DaemonHost {
	return s.hostsWithIdentities()
}

// HostTunnelDown answers whether this daemon's tunnel to one host is down,
// and since when, from the tunnel helper's last report. The factory reads it
// to know a host unreachable (multi-host factory design H7, decision 1). A
// host the report does not name, or one still connecting, is not down.
func (s *Server) HostTunnelDown(name string) (time.Time, bool) {
	s.hostsMu.Lock()
	var found DaemonHost
	ok := false
	for _, h := range s.hosts {
		if h.Name == name {
			found, ok = h, true
			break
		}
	}
	s.hostsMu.Unlock()
	if !ok || found.State != contract.HostDown {
		return time.Time{}, false
	}
	return time.UnixMilli(found.Since).UTC(), true
}

// hostList is the GET /api/hosts answer: the hosts and what this daemon knows
// about each — when its profile was enrolled, and why it is not carrying
// traffic when it is not — the instances behind them so two aliases to one
// daemon count once, the preview reach the caller has, and the additive host
// operations this daemon serves.
func (s *Server) hostList(r *http.Request) contract.HostList {
	hosts := s.reportedHosts()
	enrolled := s.enrolledAt()
	for i := range hosts {
		hosts[i].EnrolledAt = enrolled[hosts[i].Name]
		hosts[i].Problem = hostProblem(hosts[i])
	}
	preview := s.previewCapability(r)
	return contract.HostList{
		Hosts:     hosts,
		Instances: hostInstances(hosts),
		Preview:   &preview,
		Capabilities: []string{
			contract.CapabilityHostProblem,
			contract.CapabilityHostEnrollment,
			contract.CapabilityPreviewCapability,
		},
	}
}

// hostProblem is why a host is not carrying traffic, in the operator's terms,
// or nil when it is live or still making its first attempt (neither has a
// failure to name).
//
// The kinds are read from the tunnel helper's own words, because that is what
// crosses the wire: the helper is one program with this daemon, and its
// failures are the fixed set internal/tunnels writes. A message none of them
// matches is reported whole, as HostProblemOther, rather than guessed at.
func hostProblem(h DaemonHost) *contract.HostProblem {
	if h.State == contract.HostLive || h.State == contract.HostConnecting || h.LastError == "" {
		return nil
	}
	kind := hostProblemKind(h.LastError)
	return &contract.HostProblem{
		Kind:   kind,
		Detail: h.LastError,
		Remedy: hostRemedy(kind, h),
	}
}

// hostProblemKind reads a tunnel failure's kind from its message.
func hostProblemKind(detail string) contract.HostProblemKind {
	switch {
	// The helper appends this when ssh's exit status was 127: the profile's
	// binary (or marshal itself) is not there, or is not executable.
	case strings.Contains(detail, "set marshal ="):
		return contract.HostProblemMarshalPath
	// ssh's own refusals, before the daemon was reached at all.
	case strings.Contains(detail, "Host key verification failed"),
		strings.Contains(detail, "REMOTE HOST IDENTIFICATION HAS CHANGED"),
		strings.Contains(detail, "Permission denied ("),
		strings.Contains(detail, "Too many authentication failures"):
		return contract.HostProblemAuthentication
	// The daemon behind the host: it answers, or ssh does, and the daemon is
	// not running there.
	case strings.Contains(detail, "is not answering"),
		strings.Contains(detail, "stopped answering"),
		strings.Contains(detail, "names no socket"):
		return contract.HostProblemDaemonDown
	// The tunnel's readiness probe: the status document the daemon reads
	// before it opens any forward.
	case strings.Contains(detail, "status document"),
		strings.Contains(detail, "status schema"):
		return contract.HostProblemStatusProbe
	// The tunnel came up (or its master did) and the forwarded socket or
	// listener behind it did not answer.
	case strings.Contains(detail, "did not answer"),
		strings.Contains(detail, "moved its preview listener"):
		return contract.HostProblemForwarding
	}
	return contract.HostProblemOther
}

// hostRemedy is the one thing an operator does next for kind, naming the
// service account the home daemon runs as wherever that is what decides it:
// the tunnel is opened by that account, with that account's own ssh
// configuration, known_hosts and key.
func hostRemedy(kind contract.HostProblemKind, h DaemonHost) string {
	ssh := h.SSH
	if ssh == "" {
		ssh = h.Name
	}
	switch kind {
	case contract.HostProblemMarshalPath:
		return fmt.Sprintf("Install marshal on %s where the home daemon's service account can run it, "+
			"or name a path that account can execute: set marshal = \"/path/to/marshal\" in "+
			"[hosts.%s] on this machine and let the tunnel reconnect.", ssh, h.Name)
	case contract.HostProblemAuthentication:
		return fmt.Sprintf("Accept %s's host key, and its login, for the home daemon's service account: "+
			"`ssh -o BatchMode=yes %s true` must succeed as that account, with its own key and "+
			"known_hosts. The tunnel never prompts, so a key an operator approved elsewhere does "+
			"not help it.", ssh, ssh)
	case contract.HostProblemDaemonDown:
		return fmt.Sprintf("Start marshal's daemon on %s as the account that runs it there, "+
			"or run `marshal daemon start` on that machine: a host with no daemon has no socket "+
			"to forward.", ssh)
	case contract.HostProblemStatusProbe:
		return fmt.Sprintf("Run `marshal daemon status --json` on %s as the home daemon's service "+
			"account and fix what it reports. It must answer, and be the schema this marshal reads, "+
			"before the tunnel opens any forward.", ssh)
	case contract.HostProblemForwarding:
		return fmt.Sprintf("The tunnel to %s is up but nothing answered through it. Check that the "+
			"host's daemon socket exists on %s, then restart this machine's tunnels "+
			"(`marshal daemon restart --now`).", h.Name, ssh)
	}
	return fmt.Sprintf("Check that %s answers ssh as the home daemon's service account, and that "+
		"marshal runs there for it. The tunnel's own words are above.", ssh)
}
