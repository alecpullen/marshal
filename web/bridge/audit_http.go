package bridge

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// GET /api/audit: the log, newest first, filtered and paged (docs/who-did-what
// design D5). There is no route that changes or deletes a record — retention in
// the store is the only removal — and this route is served by both listeners
// because it is on the mux.

// auditPage answers GET /api/audit.
func (s *Server) auditPage(w http.ResponseWriter, r *http.Request) {
	log := s.auditLog()
	if log == nil {
		writeJSON(w, http.StatusOK, AuditPage{Records: []AuditRecord{}})
		return
	}
	q, err := auditQueryFrom(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	records, next, err := log.Records(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	if records == nil {
		records = []AuditRecord{}
	}
	writeJSON(w, http.StatusOK, AuditPage{Records: records, NextCursor: next})
}

// auditQueryFrom reads GET /api/audit's filters. A time or a count that does not
// parse is refused rather than quietly ignored: a caller that asked for a
// window and was handed the whole log would read the answer as the window.
func auditQueryFrom(r *http.Request) (AuditQuery, error) {
	q := r.URL.Query()
	var out AuditQuery
	parseTime := func(key string) (time.Time, error) {
		v := strings.TrimSpace(q.Get(key))
		if v == "" {
			return time.Time{}, nil
		}
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return time.Time{}, &auditInputError{Key: key, Value: v}
		}
		return t, nil
	}
	var err error
	if out.Since, err = parseTime("since"); err != nil {
		return out, err
	}
	if out.Until, err = parseTime("until"); err != nil {
		return out, err
	}
	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return out, &auditInputError{Key: "limit", Value: v}
		}
		out.Limit = n
	}
	out.Actor = strings.TrimSpace(q.Get("actor"))
	out.Surface = strings.TrimSpace(q.Get("surface"))
	out.Project = strings.TrimSpace(q.Get("project"))
	out.Item = strings.TrimSpace(q.Get("item"))
	out.Cursor = strings.TrimSpace(q.Get("cursor"))
	return out, nil
}

// auditInputError is one filter this route could not read.
type auditInputError struct {
	Key   string
	Value string
}

func (e *auditInputError) Error() string {
	if e.Key == "limit" {
		return "limit must be a positive count, not " + strconv.Quote(e.Value)
	}
	return e.Key + " must be an RFC 3339 time, not " + strconv.Quote(e.Value)
}
