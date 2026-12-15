package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// seedRecords appends n records to log, oldest first, each naming its own route
// so a test can tell them apart.
func seedRecords(t *testing.T, log *AuditLog, n int) []AuditRecord {
	t.Helper()
	out := make([]AuditRecord, 0, n)
	for i := 0; i < n; i++ {
		rec := AuditRecord{
			Actor:   Actor{Kind: ActorPerson, Name: "alice"},
			Surface: AuditSurfaceWeb,
			Method:  http.MethodPost,
			Route:   "POST /api/test/" + itoa(i),
			Status:  200,
		}
		if err := log.AppendRecord(rec); err != nil {
			t.Fatalf("append: %v", err)
		}
		out = append(out, rec)
	}
	return out
}

func itoa(i int) string {
	return string(rune('a' + i))
}

// auditPageOf asks the route and decodes its answer.
func auditPageOf(t *testing.T, s *Server, path string) AuditPage {
	t.Helper()
	rec := doReq(t, s, "GET", path, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status %d, body %s", path, rec.Code, rec.Body)
	}
	var page AuditPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode %s: %v (%s)", path, err, rec.Body)
	}
	return page
}

func TestAuditRoutePagesNewestFirst(t *testing.T) {
	s, log := testServerWithRecords(t)
	seedRecords(t, log, 5)

	var seen []string
	path := "/api/audit?limit=2"
	for page := 0; ; page++ {
		if page > 5 {
			t.Fatal("paging did not end")
		}
		got := auditPageOf(t, s, path)
		for _, rec := range got.Records {
			seen = append(seen, rec.Route)
		}
		if got.NextCursor == "" {
			break
		}
		path = "/api/audit?limit=2&cursor=" + got.NextCursor
	}

	want := []string{"POST /api/test/e", "POST /api/test/d", "POST /api/test/c",
		"POST /api/test/b", "POST /api/test/a"}
	if len(seen) != len(want) {
		t.Fatalf("paged over %d records, want %d: %v", len(seen), len(want), seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("record %d = %q, want %q (all: %v)", i, seen[i], want[i], seen)
		}
	}
}

// TestAuditCursorPastASweptFileReadsOlderFiles pins that a page whose cursor
// names a file the retention sweep removed resumes at the surviving older
// files. The walk used to skip every file looking for the cursor's own name, so
// a person paging back past the retention edge got a blank page that silently
// ended the walk.
func TestAuditCursorPastASweptFileReadsOlderFiles(t *testing.T) {
	_, log := testServerWithRecords(t)
	now := time.Now().UTC()

	older := AuditRecord{
		Actor:   Actor{Kind: ActorOwner},
		Surface: AuditSurfaceSocket,
		Method:  http.MethodPost,
		Route:   "POST /api/test/older",
		Status:  200,
	}
	if err := log.writeLine(now.AddDate(0, -2, 0), older); err != nil {
		t.Fatalf("write the older month: %v", err)
	}
	sweptAt := now.AddDate(0, -1, 0)
	sweptName := currentAuditName(sweptAt)
	if err := log.writeLine(sweptAt, AuditRecord{
		Actor:   Actor{Kind: ActorOwner},
		Surface: AuditSurfaceSocket,
		Method:  http.MethodPost,
		Route:   "POST /api/test/swept",
		Status:  200,
	}); err != nil {
		t.Fatalf("write the swept month: %v", err)
	}
	// Retention removes the file the cursor names, between one page and the
	// next: the records on the far side of it are still there to read.
	if err := os.Remove(filepath.Join(log.dir, sweptName)); err != nil {
		t.Fatalf("remove the swept month: %v", err)
	}

	got, next, err := log.Records(AuditQuery{Cursor: sweptName + ":0", Limit: 10})
	if err != nil {
		t.Fatalf("read past a swept cursor: %v", err)
	}
	if len(got) != 1 || got[0].Route != older.Route {
		t.Fatalf("cursor past a swept file answered %d record(s) %v, want the surviving %q",
			len(got), got, older.Route)
	}
	if next != "" {
		t.Fatalf("next cursor = %q, want none: the walk reached the oldest file", next)
	}
}

func TestAuditRouteFilters(t *testing.T) {
	s, log := testServerWithRecords(t)
	seedRecords(t, log, 2)

	// A record of another surface, another actor, naming a project and an item.
	other := AuditRecord{
		Actor:   Actor{Kind: ActorClient, Name: "c1"},
		Surface: AuditSurfaceMCP,
		Tool:    "spawn",
		Client:  "c1",
		Project: "p-1",
		Item:    "w-1",
		Status:  200,
	}
	if err := log.AppendRecord(other); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		query string
		want  int
	}{
		{"surface", "surface=mcp", 1},
		{"actor by name", "actor=c1", 1},
		{"actor by kind", "actor=person", 2},
		{"project", "project=p-1", 1},
		{"item", "item=w-1", 1},
		{"nothing matches", "project=p-2", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := auditPageOf(t, s, "/api/audit?"+c.query)
			if len(got.Records) != c.want {
				t.Fatalf("%s answered %d records, want %d: %+v", c.query, len(got.Records), c.want, got.Records)
			}
		})
	}

	// A time window is inclusive at both ends and is read off the records the
	// log itself stamped.
	all := auditPageOf(t, s, "/api/audit?limit=200")
	if len(all.Records) != 3 {
		t.Fatalf("read %d records, want 3", len(all.Records))
	}
	oldest := all.Records[len(all.Records)-1].TS
	newest := all.Records[0].TS
	if got := auditPageOf(t, s, "/api/audit?since="+oldest); len(got.Records) != 3 {
		t.Fatalf("since the oldest record answered %d, want 3", len(got.Records))
	}
	if got := auditPageOf(t, s, "/api/audit?until="+newest); len(got.Records) != 3 {
		t.Fatalf("until the newest record answered %d, want 3", len(got.Records))
	}
	// A window that ends before the oldest record has nothing in it.
	before := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	if got := auditPageOf(t, s, "/api/audit?until="+before); len(got.Records) != 0 {
		t.Fatalf("a window before the log answered %d records, want 0", len(got.Records))
	}
}

func TestAuditRouteRefusesAFilterItCannotRead(t *testing.T) {
	s, log := testServerWithRecords(t)
	seedRecords(t, log, 1)

	for _, bad := range []string{"since=yesterday", "limit=0", "limit=many"} {
		rec := doReq(t, s, "GET", "/api/audit?"+bad, nil, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status %d, want 400", bad, rec.Code)
		}
	}
}

func TestAuditRouteIsServedOnTheSocketToo(t *testing.T) {
	s, log := testServerWithRecords(t)
	seedRecords(t, log, 1)

	req := testRequest("GET", "/api/audit", nil)
	rec := httptest.NewRecorder()
	s.SocketHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/audit over the socket: status %d, body %s", rec.Code, rec.Body)
	}
	var page AuditPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body)
	}
	if len(page.Records) != 1 {
		t.Fatalf("the socket answered %d records, want 1", len(page.Records))
	}
}

// TestNoRouteChangesOrDeletesARecord is what D5's "never edited" means as a
// test: the only method /api/audit answers is GET, and no route removes a
// record. Retention in the store is the only removal there is. The attempted
// writes are themselves refusals, so they leave a record each — and the two
// records they tried to touch are still there, unchanged.
func TestNoRouteChangesOrDeletesARecord(t *testing.T) {
	s, log := testServerWithRecords(t)
	seedRecords(t, log, 2)
	before := records(t, log)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec := doReq(t, s, method, "/api/audit", map[string]any{"records": []string{}}, nil)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s /api/audit answered %d, want 405", method, rec.Code)
		}
	}

	after := records(t, log)
	kept := 0
	for _, was := range before {
		found := false
		for _, is := range after {
			if is.TS == was.TS && is.Route == was.Route && is.Status == was.Status {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("record %q at %s was changed or removed", was.Route, was.TS)
		}
		kept++
	}
	if kept != 2 {
		t.Fatalf("%d records survived the attempted writes, want 2", kept)
	}
}
