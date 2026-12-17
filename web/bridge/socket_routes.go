package bridge

import (
	"net/http"
	"strings"
)

// socketRoute is one route the local socket serves before the shared mux
// (P4 D3, P6 B5, D9, plan 5, plan 7): the socket's own operations, which
// the network listener refuses with 404 and a host forward never carries.
//
// The table is what SocketHandler dispatches from and what routeFor resolves a
// record's template from, so the words a record is given are the route's own
// and the walk in audit_fragments_test.go checks the routes the server serves.
//
// The handler checks the method itself: a wrong method is answered with the
// refusal the route has always given, not the mux's own 405.
type socketRoute struct {
	// method is the method the route is served for, and the one the record
	// names.
	method string
	// path is the route's template, e.g. "/api/agents/{id}/attach".
	path string
	// handle serves one request. ids are the parameters the template matched.
	handle func(*Server, http.ResponseWriter, *http.Request, map[string]string)
}

// socketRoutes is every route the local socket serves before the shared mux.
// The coordinator peer interface is on a mux of its own and is not here
// (coordinator_peer.go).
var socketRoutes = []socketRoute{
	{
		method: http.MethodPost,
		path:   attachPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			s.attachProject(w, r)
		},
	},
	{
		method: http.MethodPost,
		path:   agentAttachPrefix + "{id}" + agentAttachSuffix,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, ids map[string]string) {
			s.attachAgent(w, r, ids["id"])
		},
	},
	{
		method: http.MethodPost,
		path:   pinPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			s.pinProject(w, r)
		},
	},
	{
		method: http.MethodPost,
		path:   daemonRestartPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			// Restarting the daemon ends every viewer and re-executes the
			// bridge, so it is the socket's own operation: the network
			// listener answers it 404 (P6 B5).
			s.restartDaemon(w, r)
		},
	},
	{
		method: http.MethodPost,
		path:   daemonDrainStartPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			// The durable restart's own mutations are the socket's too: the
			// network listener and a host forward answer both 404 (plan 5 task
			// 1, docs/daemon/durable-restart-drain.md).
			s.startDrain(w, r)
		},
	},
	{
		method: http.MethodPost,
		path:   daemonDrainWithdrawPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			s.withdrawDrain(w, r)
		},
	},
	{
		method: http.MethodPost,
		path:   daemonDrainSupersedePath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			// Retargeting a waiting drain is the third mutation of the same
			// decision, and the socket serves it for the same reason (R7).
			s.supersedeDrain(w, r)
		},
	},
	{
		method: http.MethodPost,
		path:   daemonDrainYieldPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			// Asking the waiting drain to yield is the fourth mutation of the
			// same decision, and the socket serves it for the same reason (R5).
			s.yieldDrain(w, r)
		},
	},
	{
		method: http.MethodPut,
		path:   daemonHostsPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			// The tunnel helper's report is the socket's own: the network
			// listener answers it 404 (one-daemon D7).
			s.reportHosts(w, r)
			// A host that turned live is the moment a coordinated task left
			// stopping — or an assignment left dispatching — can be settled, so
			// the home's worker is woken for one pass rather than waiting for
			// its next tick (coordinator_supervise.go, federation plan 4 task 4).
			s.coordinatorWake()
		},
	},
	{
		method: http.MethodPost,
		path:   marshalEnrollPath,
		handle: func(s *Server, w http.ResponseWriter, r *http.Request, _ map[string]string) {
			// Enrollment is the socket's own operation: it is reached only
			// where the owner is the caller, never on the network listener,
			// which answers it 404 (marshal_enrollment.go).
			s.enrollMarshal(w, r)
		},
	},
}

// routeMatches reports whether path matches template exactly. A parameter
// segment, written {name}, matches one non-empty segment; every other segment
// must be equal, so a trailing slash or an extra segment does not match.
func routeMatches(template, path string) bool {
	if !strings.HasPrefix(template, "/") || !strings.HasPrefix(path, "/") {
		return false
	}
	tsegs := strings.Split(template[1:], "/")
	psegs := strings.Split(path[1:], "/")
	if len(tsegs) != len(psegs) {
		return false
	}
	for i, seg := range tsegs {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			if psegs[i] == "" || strings.Contains(seg, "...") {
				return false
			}
			continue
		}
		if seg != psegs[i] {
			return false
		}
	}
	return true
}

// matchSocketRoute finds the socket route whose path matches, with the ids its
// template named on the request's path.
func matchSocketRoute(path string) (socketRoute, map[string]string, bool) {
	for _, route := range socketRoutes {
		if !routeMatches(route.path, path) {
			continue
		}
		return route, routeIDs(route.path, path), true
	}
	return socketRoute{}, nil, false
}

// dispatchSocketRoute serves the socket-only route whose path matches, and
// reports whether it did. The handler checks the method itself, so a wrong
// method is answered with the route's own refusal.
func (s *Server) dispatchSocketRoute(w http.ResponseWriter, r *http.Request) bool {
	route, ids, ok := matchSocketRoute(r.URL.Path)
	if !ok {
		return false
	}
	route.handle(s, w, r, ids)
	return true
}
