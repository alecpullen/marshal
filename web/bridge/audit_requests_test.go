package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testServerWithRecords is a server whose audit log is a real one, so a test can
// both drive a request and read what it left.
func testServerWithRecords(t *testing.T) (*Server, *AuditLog) {
	t.Helper()
	f := testFleet(t)
	f.audit = NewAuditLog(t.TempDir())
	return NewServer(f), f.audit
}

// records reads the log's newest page.
func records(t *testing.T, log *AuditLog) []AuditRecord {
	t.Helper()
	out, _, err := log.Records(AuditQuery{Limit: maxAuditPage})
	if err != nil {
		t.Fatalf("read audit log: %v", err)
	}
	return out
}

func TestAWebChangeLeavesOneRecord(t *testing.T) {
	s, log := testServerWithRecords(t)
	// A unix web listener trusts the identity header the operator named
	// (webidentity.go, D2), so the record can name the person.
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})

	rec := doReq(t, s, "POST", "/api/clients", map[string]any{"name": "laptop"},
		map[string]string{"X-Auth-User": "alice"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create client: status %d, body %s", rec.Code, rec.Body)
	}

	got := records(t, log)
	if len(got) != 1 {
		t.Fatalf("one change left %d records, want 1: %+v", len(got), got)
	}
	r := got[0]
	if r.Surface != AuditSurfaceWeb {
		t.Fatalf("surface = %q, want %q", r.Surface, AuditSurfaceWeb)
	}
	if r.Actor != (Actor{Kind: ActorPerson, Name: "alice"}) {
		t.Fatalf("actor = %+v, want the person the proxy named", r.Actor)
	}
	if r.Route != "POST /api/clients" || r.Method != http.MethodPost {
		t.Fatalf("route = %q method = %q, want POST /api/clients", r.Route, r.Method)
	}
	if r.Status != http.StatusCreated || r.Reason != "" {
		t.Fatalf("status = %d reason = %q, want a 201 with no reason", r.Status, r.Reason)
	}
}

func TestAReadLeavesNoRecord(t *testing.T) {
	s, log := testServerWithRecords(t)
	if rec := doReq(t, s, "GET", "/api/daemon", nil, nil); rec.Code == 0 {
		t.Fatal("the read never answered")
	}
	if got := records(t, log); len(got) != 0 {
		t.Fatalf("a read left %d records: %+v", len(got), got)
	}
}

func TestARefusedChangeIsRecordedWithItsReason(t *testing.T) {
	s, log := testServerWithRecords(t)
	// The web guard refuses an /api/ body that is not JSON before any route
	// sees it (webguard.go). A refused change is still part of the audit.
	req := testRequest("POST", "/api/clients", strings.NewReader("name=laptop"))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatalf("the guard answered %d for a form body", rec.Code)
	}

	got := records(t, log)
	if len(got) != 1 {
		t.Fatalf("a refused change left %d records, want 1", len(got))
	}
	if got[0].Status != rec.Code {
		t.Fatalf("recorded status %d, want the refusal's %d", got[0].Status, rec.Code)
	}
	if !strings.Contains(got[0].Reason, "application/json") {
		t.Fatalf("reason = %q, want the guard's reason", got[0].Reason)
	}
	if got[0].Route != "POST /api/clients" {
		t.Fatalf("route = %q, want POST /api/clients", got[0].Route)
	}
}

func TestTheSocketAttributesToTheOwner(t *testing.T) {
	s, log := testServerWithRecords(t)
	req := testRequest("POST", "/api/clients", strings.NewReader(`{"name":"laptop"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.SocketHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create client over the socket: status %d, body %s", rec.Code, rec.Body)
	}

	got := records(t, log)
	if len(got) != 1 {
		t.Fatalf("one socket change left %d records, want 1", len(got))
	}
	if got[0].Surface != AuditSurfaceSocket {
		t.Fatalf("surface = %q, want %q", got[0].Surface, AuditSurfaceSocket)
	}
	if got[0].Actor != (Actor{Kind: ActorOwner}) {
		t.Fatalf("actor = %+v, want the owner", got[0].Actor)
	}
}

// mcpCall sends one JSON-RPC message to /mcp with a valid client token.
func mcpCall(t *testing.T, s *Server, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := testRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAToolCallIsRecordedAndAReadIsNot(t *testing.T) {
	s, token := testServerWithClient(t, MCPClient{ID: "aud-client", Name: "aud"})
	s.fleet.audit = NewAuditLog(t.TempDir())

	// A read-only tool changes nothing and leaves nothing.
	if rec := mcpCall(t, s, token, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list","arguments":{}}}`); rec.Code != http.StatusOK {
		t.Fatalf("list: status %d, body %s", rec.Code, rec.Body)
	}
	if got := records(t, s.fleet.audit); len(got) != 0 {
		t.Fatalf("a read-only tool left %d records: %+v", len(got), got)
	}

	// A tool that changes state is recorded under its name and the client's id,
	// with the reason the call was refused: the repo does not exist.
	rec := mcpCall(t, s, token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"spawn","arguments":{"repoId":"no-such-repo","title":"Audit me","prompt":"AUDIT-PROMPT-MARKER"}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("spawn: status %d, body %s", rec.Code, rec.Body)
	}
	got := records(t, s.fleet.audit)
	if len(got) != 1 {
		t.Fatalf("a tool call left %d records, want 1: %+v", len(got), got)
	}
	if got[0].Surface != AuditSurfaceMCP || got[0].Tool != "spawn" || got[0].Client != "aud-client" {
		t.Fatalf("record = %+v, want the spawn tool of aud-client on /mcp", got[0])
	}
	if got[0].Actor != (Actor{Kind: ActorClient, Name: "aud-client"}) {
		t.Fatalf("actor = %+v, want the client its token names, not the socket's owner", got[0].Actor)
	}
	if got[0].Reason == "" {
		t.Fatal("a refused tool call recorded no reason")
	}
	if strings.Contains(got[0].Reason, "AUDIT-PROMPT-MARKER") {
		t.Fatal("the record's reason carries the prompt")
	}
}

func TestADryRunToolChangesNothingAndRecordsNothing(t *testing.T) {
	s, token := testServerWithClient(t, MCPClient{ID: "aud-client"})
	s.fleet.audit = NewAuditLog(t.TempDir())

	mcpCall(t, s, token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"factory_submit_plans","arguments":{"dryRun":true,"projectId":"p1","requestId":"r1"}}}`)
	if got := records(t, s.fleet.audit); len(got) != 0 {
		t.Fatalf("a dry run left %d records: %+v", len(got), got)
	}
}

// TestNoBodyEverReachesTheLog sends recognisable strings through every route
// that carries one and searches the log for them. A record is made of ids,
// statuses and reasons; a body has nowhere to go, and this is the test that
// says so.
func TestNoBodyEverReachesTheLog(t *testing.T) {
	s, log := testServerWithRecords(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	person := map[string]string{"X-Auth-User": "alice"}

	const (
		clientName   = "MARKER-CLIENT-NAME"
		secretValue  = "MARKER-SECRET-VALUE"
		promptText   = "MARKER-PROMPT-TEXT"
		answerText   = "MARKER-ANSWER-TEXT"
		planText     = "MARKER-PLAN-TEXT"
		commandKind  = "approve"
		commandReqID = "MARKER-REQUEST-ID"
	)
	// The client create answers with a token: the one credential this surface
	// hands out must not be in the log either.
	create := doReq(t, s, "POST", "/api/clients", map[string]any{"name": clientName}, person)
	var created struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode client: %v (%s)", err, create.Body)
	}
	if created.Token == "" {
		t.Fatal("the client create answered no token; the test would prove nothing")
	}

	doReq(t, s, "PUT", "/api/secrets/MARKER_REF", map[string]any{"value": secretValue}, person)
	doReq(t, s, "POST", "/api/sessions/MARKER-SESSION/prompt", map[string]any{"text": promptText}, person)
	doReq(t, s, "POST", "/api/factory/items/MARKER-ITEM/commands", map[string]any{
		"kind": commandKind, "requestId": commandReqID,
		"answer": answerText, "plan": planText, "reason": "MARKER-REASON",
	}, person)

	raw, err := os.ReadFile(filepath.Join(log.dir, currentAuditName(time.Now())))
	if err != nil {
		t.Fatalf("read the audit file: %v", err)
	}
	file := string(raw)

	// A credential must not be written by any path, event or record.
	for _, secret := range []string{created.Token, secretValue} {
		if strings.Contains(file, secret) {
			t.Fatalf("the log carries the secret %q:\n%s", secret, file)
		}
	}

	// A body must not be written into a record. The name a client was created
	// under is a body field: the security event beside these records already
	// names the client in its detail, and that predates this log, but no
	// request record may carry it.
	written := records(t, log)
	if len(written) == 0 {
		t.Fatal("no records were written, so the test proves nothing")
	}
	for _, rec := range written {
		encoded, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("encode record: %v", err)
		}
		for _, marker := range []string{clientName, secretValue, promptText, answerText,
			planText, "MARKER-REASON", commandReqID} {
			if strings.Contains(string(encoded), marker) {
				t.Fatalf("a record carries the body string %q:\n%s", marker, encoded)
			}
		}
	}
	if !strings.Contains(file, "MARKER-ITEM") {
		t.Fatalf("no record of the factory command was written:\n%s", file)
	}
}
