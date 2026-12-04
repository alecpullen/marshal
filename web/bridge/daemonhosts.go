package bridge

import (
	"fmt"
	"net/http"
	"sort"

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
	hosts := make([]DaemonHost, len(report.Hosts))
	for i, h := range report.Hosts {
		h.InstanceID, h.Identity = "", ""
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

// snapshotHosts is the last report exactly as the tunnel helper made it: no
// identity attached, sorted by name, never nil.
func (s *Server) snapshotHosts() []DaemonHost {
	s.hostsMu.Lock()
	defer s.hostsMu.Unlock()
	if len(s.hosts) == 0 {
		return []DaemonHost{}
	}
	out := make([]DaemonHost, len(s.hosts))
	copy(out, s.hosts)
	return out
}

// reportedHosts is the last report with what this daemon has confirmed about
// each host's peer, and the distinct instances those aliases reach.
func (s *Server) reportedHosts() []DaemonHost {
	return s.hostsWithIdentities()
}

// hostList is the GET /api/hosts answer: the hosts, and the instances behind
// them so two aliases to one daemon count once.
func (s *Server) hostList() contract.HostList {
	hosts := s.reportedHosts()
	return contract.HostList{Hosts: hosts, Instances: hostInstances(hosts)}
}
