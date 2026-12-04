package bridge

// hostidentity.go pins the instance identity behind each host alias, and
// resolves a wire work reference to the transport that serves it.
//
// An SSH alias, a public URL and a socket path are transport: any of them can
// change without the daemon behind it changing. The instance identity is the
// daemon itself, so a link or a coordinated task names that and not the alias.
// The first identity a host answers is pinned here, in the daemon's private
// state, and every later answer is judged against it: the same instance keeps
// the pin across a relabeled alias or a moved socket, a second alias reaching
// the same instance is a duplicate that counts once, and an alias answering a
// different instance is a replacement that carries nothing until an operator
// rebinds it explicitly.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// hostIdentitySubpath is where the pins live, under the daemon's private
	// state directory: a sibling of the coordinator store and the factory
	// journal, and private for the same reason.
	hostIdentitySubpath = "hosts"
	// hostIdentityName is the pins document.
	hostIdentityName = "identities.json"
	// hostIdentityVersion is the document's format. A document written by a
	// newer build is refused rather than guessed at; a missing one is the
	// empty set of pins.
	hostIdentityVersion = 1
	// hostProbeTimeout bounds one confirmation probe of a host's daemon.
	hostProbeTimeout = 2 * time.Second
	// workResolvePath is where a work reference is resolved to the transport
	// that serves it.
	workResolvePath = "/api/work/resolve"
	// hostRebindSuffix is the operation that accepts a replacement daemon at
	// an alias. It is explicit: nothing else moves a pin.
	hostRebindSuffix = "/rebind"
)

// hostIdentityDocument is the pins file: the instance ID pinned for each host
// alias, and nothing else. No path, URL or socket is stored, because none of
// them is an identity.
type hostIdentityDocument struct {
	Version int               `json:"version"`
	Pins    map[string]string `json:"pins"`
}

// hostIdentities is what this daemon has confirmed about its hosts: the
// identity pinned for each alias, and what each alias answered the last time
// this daemon asked it. The pins are durable (a restart must not forget what
// it trusted); the answers are not, because an answer is only evidence about
// now.
type hostIdentities struct {
	mu   sync.Mutex
	dir  string            // the private state directory; "" keeps pins in memory only
	pins map[string]string // alias -> pinned instance ID
	seen map[string]string // alias -> last answered instance ID ("" = it named none)
	// answered records which aliases have been probed at all, so "answered no
	// identity" is distinguishable from "not asked yet".
	answered map[string]bool
	loaded   bool
	loadErr  error
}

// newHostIdentities is the store kept in dir, or in memory only when dir is
// empty.
func newHostIdentities(dir string) *hostIdentities {
	return &hostIdentities{dir: dir, pins: map[string]string{}, seen: map[string]string{}, answered: map[string]bool{}}
}

// hostView is what this daemon knows about one alias's peer.
type hostView struct {
	// InstanceID is the identity the alias answers, or the pinned one when it
	// has not been asked since this daemon started.
	InstanceID string
	// Pinned is the identity pinned for the alias at its first confirmed
	// answer. It differs from InstanceID only for a replacement.
	Pinned   string
	Identity contract.HostIdentity
}

// view is what this daemon knows about every alias it has pinned or asked.
// Canonicality is not decided here: which of two aliases reaching one instance
// counts is a fact about the hosts being reported now, so hostsWithIdentities
// marks the duplicates.
func (h *hostIdentities) view() map[string]hostView {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()

	out := make(map[string]hostView, len(h.pins))
	for alias, pin := range h.pins {
		if pin == "" {
			continue
		}
		id := contract.HostIdentityPinned
		instance := pin
		switch seen := h.seen[alias]; {
		case !h.answered[alias]:
			// Not asked since this daemon started: the pin is what this
			// alias is expected to be, and nothing has contradicted it.
		case seen == "":
			// It answered no identity where one was pinned for it: an older
			// or a different daemon.
			id, instance = contract.HostIdentityChanged, ""
		case seen == pin:
			instance = seen
		default:
			id, instance = contract.HostIdentityChanged, seen
		}
		out[alias] = hostView{InstanceID: instance, Pinned: pin, Identity: id}
	}
	return out
}

// observe records what an alias answered, pinning that answer at its first
// confirmed discovery. A pin is never replaced here: an answer that disagrees
// with it is a replacement daemon, and moving the pin is rebind's job alone.
func (h *hostIdentities) observe(alias, instanceID string) {
	if h == nil || alias == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	h.seen[alias] = instanceID
	h.answered[alias] = true
	if instanceID == "" {
		return
	}
	if existing, ok := h.pins[alias]; ok && existing != "" {
		return
	}
	h.pins[alias] = instanceID
	_ = h.saveLocked()
}

// answeredNone reports whether alias has been asked since this daemon started
// and answered no instance identity. It is the one fact that separates a host
// older than the field — which keeps the scoped local operations it always
// had — from a host that simply did not answer.
func (h *hostIdentities) answeredNone(alias string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	return h.answered[alias] && h.seen[alias] == ""
}

// rebind pins alias to instanceID, replacing whatever was pinned for it. It is
// the one operation that accepts a replacement daemon, and the caller has
// already checked that instanceID is what the alias answers now.
func (h *hostIdentities) rebind(alias, instanceID string) error {
	if h == nil {
		return errors.New("bridge: this daemon keeps no host identities")
	}
	if alias == "" || instanceID == "" {
		return errors.New("bridge: a rebind names an alias and an instance")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.loadLocked()
	if h.loadErr != nil {
		return h.loadErr
	}
	h.pins[alias] = instanceID
	h.seen[alias] = instanceID
	h.answered[alias] = true
	return h.saveLocked()
}

// loadLocked reads the pins document once. A document this build cannot read
// is an error the caller reports rather than an empty set: an empty set would
// accept every peer as new.
func (h *hostIdentities) loadLocked() {
	if h.loaded {
		return
	}
	h.loaded = true
	if h.dir == "" {
		return
	}
	data, err := os.ReadFile(filepath.Join(h.dir, hostIdentityName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		h.loadErr = fmt.Errorf("bridge: host identities: %w", err)
		return
	}
	var doc hostIdentityDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		h.loadErr = fmt.Errorf("bridge: host identities: %w", err)
		return
	}
	if doc.Version > hostIdentityVersion {
		h.loadErr = fmt.Errorf("bridge: host identities: document version %d is newer than this build", doc.Version)
		return
	}
	for alias, pin := range doc.Pins {
		if alias != "" && pin != "" {
			h.pins[alias] = pin
		}
	}
}

// saveLocked writes the pins atomically: a fsynced temporary file renamed over
// the document, so a daemon that dies mid-write leaves the previous pins
// intact rather than a truncated file.
func (h *hostIdentities) saveLocked() error {
	if h.dir == "" {
		return nil
	}
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	data, err := json.MarshalIndent(hostIdentityDocument{Version: hostIdentityVersion, Pins: h.pins}, "", "  ")
	if err != nil {
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	tmp, err := os.CreateTemp(h.dir, ".identities-")
	if err != nil {
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(h.dir, hostIdentityName)); err != nil {
		return fmt.Errorf("bridge: host identities: %w", err)
	}
	return nil
}

// hostIdentityRoutes registers the two operations that read and move host
// identities: resolving a work reference, and rebinding an alias whose daemon
// was replaced.
func (s *Server) hostIdentityRoutes() {
	s.mux.HandleFunc("POST "+workResolvePath, s.resolveWork)
	s.mux.HandleFunc("POST /api/hosts/{name}"+hostRebindSuffix, s.rebindHost)
}

// hostDaemonInfo asks the daemon at a tunnel socket to describe itself.
func (s *Server) hostDaemonInfo(ctx context.Context, socket string) (contract.DaemonInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, hostProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://daemon/api/daemon", nil)
	if err != nil {
		return contract.DaemonInfo{}, err
	}
	client := &http.Client{Transport: s.hostTransport(socket)}
	resp, err := client.Do(req)
	if err != nil {
		return contract.DaemonInfo{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return contract.DaemonInfo{}, fmt.Errorf("the host's daemon answered %d", resp.StatusCode)
	}
	var info contract.DaemonInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info); err != nil {
		return contract.DaemonInfo{}, err
	}
	return info, nil
}

// confirmHosts asks every live reported host what its daemon is, and records
// the answer. A host that does not answer keeps the pin it had: being
// unreachable is not evidence that it was replaced, and a probe failure must
// never let a stranger in.
func (s *Server) confirmHosts(ctx context.Context, hosts []DaemonHost) {
	if s.identities == nil {
		return
	}
	var wg sync.WaitGroup
	for _, host := range hosts {
		if host.State != contract.HostLive || host.Socket == "" {
			continue
		}
		wg.Add(1)
		go func(host DaemonHost) {
			defer wg.Done()
			info, err := s.hostDaemonInfo(ctx, host.Socket)
			if err != nil {
				return
			}
			// An empty answer is a fact too: it is how a daemon older than the
			// field says it has no identity, and such a host keeps exactly the
			// scoped local operations it always had.
			s.identities.observe(host.Name, info.InstanceID)
		}(host)
	}
	wg.Wait()
}

// hostsWithIdentities is the last report with what this daemon knows about
// each host's peer attached. Duplicates are decided here rather than in view:
// which of two aliases reaching one instance counts is a fact about the hosts
// being reported now, so an alias that is no longer reported stops standing
// for anything. The first reported alias by name counts and the rest are
// duplicates of it.
func (s *Server) hostsWithIdentities() []DaemonHost {
	hosts := s.snapshotHosts()
	views := s.identities.view()
	counted := map[string]bool{}
	for i := range hosts {
		v, ok := views[hosts[i].Name]
		if !ok {
			continue
		}
		if v.Identity == contract.HostIdentityPinned {
			if counted[v.InstanceID] {
				v.Identity = contract.HostIdentityDuplicate
			} else {
				counted[v.InstanceID] = true
			}
		}
		hosts[i].InstanceID = v.InstanceID
		hosts[i].Identity = v.Identity
	}
	return hosts
}

// hostInstances is the distinct confirmed instances behind hosts, each with
// every alias that reaches it, sorted by instance ID. A total over instances
// counts a daemon reached by two aliases once.
func hostInstances(hosts []DaemonHost) []contract.HostInstance {
	byID := map[string]*contract.HostInstance{}
	for _, host := range hosts {
		if host.InstanceID == "" {
			continue
		}
		if host.Identity != contract.HostIdentityPinned && host.Identity != contract.HostIdentityDuplicate {
			continue
		}
		instance, ok := byID[host.InstanceID]
		if !ok {
			instance = &contract.HostInstance{InstanceID: host.InstanceID, State: host.State}
			byID[host.InstanceID] = instance
		}
		instance.Aliases = append(instance.Aliases, host.Name)
		if host.State == contract.HostLive {
			instance.State = contract.HostLive
		}
	}
	if len(byID) == 0 {
		return nil
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]contract.HostInstance, 0, len(ids))
	for _, id := range ids {
		instance := byID[id]
		sort.Strings(instance.Aliases)
		out = append(out, *instance)
	}
	return out
}

// resolveWork answers POST /api/work/resolve: where the work a reference names
// is served right now.
func (s *Server) resolveWork(w http.ResponseWriter, r *http.Request) {
	var ref contract.WorkRef
	if !decodeStrictJSON(w, r, &ref) {
		return
	}
	writeJSON(w, http.StatusOK, s.resolveWorkRef(r.Context(), ref))
}

// resolveWorkRef translates a work reference into the transport that serves it
// at request time, so a caller stores the owner's identity and never an alias,
// a URL or a socket. A reference to this daemon is local; one an enrolled host
// verifies is that host's forward; one no host can verify is reported as such
// rather than guessed at.
func (s *Server) resolveWorkRef(ctx context.Context, ref contract.WorkRef) contract.WorkTarget {
	out := contract.WorkTarget{
		InstanceID: ref.InstanceID,
		ProjectID:  ref.ProjectID,
		Kind:       ref.Kind,
		ID:         ref.ID,
	}
	path, ok := workKindPath(ref.Kind)
	if !ok {
		out.State = contract.WorkTargetUnknown
		out.Reason = fmt.Sprintf("a %q resource is not one this daemon resolves", ref.Kind)
		return out
	}
	if ref.ID == "" {
		out.State = contract.WorkTargetUnknown
		out.Reason = "the reference names no resource"
		return out
	}
	// A reference that names no instance, or names this one, is this daemon's:
	// that is the legacy reading of a scope, and it keeps every caller that
	// predates identities working unchanged.
	if local := s.instanceIdentity(); ref.InstanceID == "" || (local != "" && ref.InstanceID == local) {
		out.State = contract.WorkTargetLocal
		out.Path = path
		return out
	}

	hosts := s.reportedHosts()
	s.confirmHosts(ctx, hosts)
	hosts = s.hostsWithIdentities()

	// A confirmed, answering host that verifies the instance is the transport.
	for _, host := range hosts {
		if host.InstanceID != ref.InstanceID {
			continue
		}
		if host.Identity != contract.HostIdentityPinned && host.Identity != contract.HostIdentityDuplicate {
			continue
		}
		out.Host = host.Name
		out.Path = path
		if host.State == contract.HostLive {
			out.State = contract.WorkTargetEnrolled
			return out
		}
		out.State = contract.WorkTargetUnavailable
		out.Reason = host.Name + " is " + string(host.State) + ": its last confirmed evidence is all there is"
		if host.LastError != "" {
			out.Reason += " (" + host.LastError + ")"
		}
		return out
	}

	// No host verifies the instance. A pin on a different identity, or an
	// alias that now answers something else, is a replacement: it needs an
	// explicit rebind before it carries anything for either instance.
	views := s.identities.view()
	for _, host := range hosts {
		v, ok := views[host.Name]
		if !ok || v.Identity != contract.HostIdentityChanged {
			continue
		}
		if v.Pinned != ref.InstanceID && v.InstanceID != ref.InstanceID {
			continue
		}
		out.State = contract.WorkTargetChanged
		out.Host = host.Name
		out.Reason = fmt.Sprintf("%s now answers a different daemon than the one pinned for it; rebind it to accept the replacement", host.Name)
		return out
	}

	// A live host that answered no identity at all is a daemon older than the
	// field: it serves the reference, and the caller keeps the scoped local
	// operations it always had through that host's forward. A host that simply
	// did not answer proves nothing, and is not offered as one.
	var unverified []DaemonHost
	for _, host := range hosts {
		if host.State == contract.HostLive && s.identities.answeredNone(host.Name) {
			unverified = append(unverified, host)
		}
	}
	if len(unverified) == 1 {
		out.State = contract.WorkTargetUnverified
		out.Host = unverified[0].Name
		out.Path = path
		out.Reason = unverified[0].Name + " answers no instance identity, so the reference cannot be verified there"
		return out
	}

	out.State = contract.WorkTargetUnknown
	out.Reason = "no host this daemon reaches answers that instance"
	return out
}

// workKindPath is the collection route a kind of resource is served under, on
// whichever daemon owns it. A kind this build does not know has none.
func workKindPath(kind contract.WorkKind) (string, bool) {
	switch kind {
	case contract.WorkKindProject:
		return "/api/projects", true
	case contract.WorkKindAgent:
		return "/api/agents", true
	case contract.WorkKindSession:
		return "/api/sessions", true
	case contract.WorkKindTask:
		return "/api/coordinator/tasks", true
	}
	return "", false
}

// rebindHost answers POST /api/hosts/{name}/rebind: the operator accepts, by
// name, the daemon an alias now reaches. The instance ID is required, so the
// acceptance is of a specific identity rather than of whatever happens to
// answer; a mismatched or unanswerable host is refused and nothing moves.
func (s *Server) rebindHost(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if reason := hostFieldRefusal("name", name); reason != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": reason})
		return
	}
	var body contract.HostRebind
	if !decodeStrictJSON(w, r, &body) {
		return
	}
	if body.InstanceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "instanceId is required: a rebind accepts one identity, not whatever answers"})
		return
	}
	if s.identities == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "this daemon keeps no host identities"})
		return
	}
	host, ok := reportedHost(s.snapshotHosts(), name)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no host " + name})
		return
	}
	if host.State != contract.HostLive || host.Socket == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": name + " is " + string(host.State) + ": the daemon it reaches cannot be confirmed now",
		})
		return
	}
	info, err := s.hostDaemonInfo(r.Context(), host.Socket)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": name + " could not be asked: " + err.Error()})
		return
	}
	if info.InstanceID == "" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": name + " answers no instance identity, so there is nothing to bind it to",
		})
		return
	}
	if info.InstanceID != body.InstanceID {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": fmt.Sprintf("%s answers %s, not the %s this rebind names", name, info.InstanceID, body.InstanceID),
		})
		return
	}
	if err := s.identities.rebind(name, info.InstanceID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	hosts := s.hostsWithIdentities()
	writeJSON(w, http.StatusOK, contract.HostList{Hosts: hosts, Instances: hostInstances(hosts)})
}
