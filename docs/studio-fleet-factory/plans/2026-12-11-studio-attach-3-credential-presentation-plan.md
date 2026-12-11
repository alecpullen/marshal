# Studio attach 3 — record credential presentation and report it

Factory: `key: studio-attach-3`, `needs: []`, `notAlongside: []`.

Design: [`../studio-attach-resilience-design.md`](../studio-attach-resilience-design.md) §3 and D7.

## Goal

A surface can tell "this session enrolled" from "this session's runtime actually
presented its credential". The daemon already knows the second fact — it verifies
the credential on every `/mcp` request — it just forgets it. Record it, and put it
on the view beside the state it currently reports alone.

This item is independent of Studio attach 1 and Studio attach 2: it is
daemon-side bookkeeping and the view it feeds.

## Files

- `web/bridge/marshal_enrollment.go`
- `web/bridge/mcp.go`
- `web/bridge/http.go`
- `web/bridge/marshal_enrollment_test.go`
- `web/bridge/http_test.go` (or the access test file already covering
  `MarshalAccessView`)

**Boundary:** everything under `web/` is standard library only
(`TestWebIsStdlibOnly`, `web/bridge/boundary_test.go`). Use `time`, `sync` and
what `http.go` already imports; add nothing else.

## Task 1 — the record grows two timestamps

`marshalEnrollmentRecord` (`web/bridge/marshal_enrollment.go`, the struct whose
last field is `expiresAt`) gains:

```go
	// issuedAt is when the credential was minted. presentedAt is when it first
	// authenticated a request, or nil while it never has — the distinction
	// between a session that enrolled and one that attached.
	issuedAt    time.Time
	presentedAt *time.Time
```

`put` (`marshal_enrollment.go:121`) sets `issuedAt: now`. It needs the time:
either take it as a parameter (`put(clientID, binding, expiresAt, now)`) or
derive it — pass it explicitly, because a caller's clock is the test's seam.
Update the one production call site (`issueMarshalCredential`, which already has
`now := time.Now().UTC()`).

## Task 2 — markPresented and times

Add two methods next to `live`/`revoke` (`:132`, `:147`):

```go
// markPresented records the first time this credential authenticated a request
// on this generation. Later presentations do not rewrite it, and an unknown or
// revoked client records nothing: a revoked enrollment is never resurrected.
func (e *marshalEnrollments) markPresented(clientID string, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	record, ok := e.byClient[clientID]
	if !ok || record.presentedAt != nil {
		return false
	}
	at := now
	record.presentedAt = &at
	e.byClient[clientID] = record
	return true
}

// times reports one enrollment's issue and first-presentation timestamps. A
// missing record reports false; a record that was never presented reports a
// nil presentedAt rather than a zero time.
func (e *marshalEnrollments) times(clientID string) (time.Time, *time.Time, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	record, ok := e.byClient[clientID]
	if !ok {
		return time.Time{}, nil, false
	}
	return record.issuedAt, record.presentedAt, true
}
```

First-write-wins is the contract: do not let a later presentation overwrite the
first, or the field stops answering "when did this session attach".

## Task 3 — call it where the principal becomes built-in

`web/bridge/mcp.go:97` is where one authenticated `/mcp` request becomes a
built-in principal:

```go
	return mcpPrincipal{Client: client, Binding: binding, Builtin: true}, true
```

Immediately before that return (after the binding resolved and was verified, not
before), record the presentation:

```go
	if s.marshalEnroll != nil && s.marshalEnroll.markPresented(client.ID, time.Now().UTC()) {
		s.log().Info("marshal studio credential presented", "client", client.ID)
	}
```

The log line fires once per enrollment (the `bool` is the first-presentation
signal) and carries the client id only — no token, ever.

Do the same at the second built-in principal site,
`web/bridge/marshal_studio_tools.go:361`, if it is reachable without
`mcp.go:97` having run first. Read both; if one is a fallback path for the same
request, record at the primary and note it in a comment rather than marking
twice. Two calls are harmless (first-write-wins) but the log line would fire
twice if both paths ran, so prefer the one site that every built-in request
passes through.

## Task 4 — the view carries them

`MarshalAccessView` (`web/bridge/http.go:2346`) gains two additive fields:

```go
	// CredentialIssuedAt and CredentialPresentedAt are the enrollment's
	// timestamps, RFC 3339. Present is the distinction the state cannot draw:
	// a connected session with no CredentialPresentedAt has enrolled, and its
	// runtime has not presented the credential — no built-in tools.
	CredentialIssuedAt    string `json:"credentialIssuedAt,omitempty"`
	CredentialPresentedAt string `json:"credentialPresentedAt,omitempty"`
```

Fill them in `marshalAccessView` (`http.go:2591`), after `view.ProjectID` is
known. The client id is derived from the binding, not stored on the view
(`marshalEnrollmentClientID`, `marshal_enrollment.go:166`, over
`instanceID`, `projectID`, `sessionID`, `workerID`):

```go
	if s.marshalEnroll != nil {
		binding := MarshalSessionBinding{
			InstanceID: instanceID,
			ProjectID:  view.ProjectID,
			SessionID:  sessionID,
			WorkerID:   workerID,
			Generation: generation,
		}
		if issued, presented, ok := s.marshalEnroll.times(marshalEnrollmentClientID(binding)); ok {
			view.CredentialIssuedAt = issued.UTC().Format(time.RFC3339)
			if presented != nil {
				view.CredentialPresentedAt = presented.UTC().Format(time.RFC3339)
			}
		}
	}
```

Note `generation` is not part of the client id hash, so a record from before a
restart cannot be mistaken for one on this generation: `live` already drops
those, and `times` reporting a missing record is the same outcome.

`State` is **not** changed by any of this (design D7). A test must pin that.

## Task 5 — tests

In `web/bridge/marshal_enrollment_test.go`:

- `TestMarshalEnrollmentRecordsIssueTime` — `put` stores `issuedAt`; `times`
  reports it with a nil `presentedAt`.
- `TestMarkPresentedIsFirstWriteWins` — two calls with different times; `times`
  reports the first, and the second returns false.
- `TestMarkPresentedUnknownClientRecordsNothing` — a client id with no record:
  false, and no record appears.
- `TestMarkPresentedAfterRevokeDoesNotResurrect` — revoke, then mark; `times`
  reports missing and `len` stays 0.

In the access test file:

- `TestMarshalAccessViewReportsPresentation` — enroll, present once through the
  `/mcp` path (the fixture in `marshal_studio_integration_test.go` already builds
  the client), then `GET /api/marshal/access`: both timestamps present.
- `TestMarshalAccessViewConnectedWithoutPresentation` — enroll and never
  present: `state` is `connected`, `CredentialIssuedAt` present,
  `CredentialPresentedAt` empty. This is the assertion that would have answered
  the original investigation in one request.
- `TestMarshalAccessViewStateUnchangedByPresentation` — the same fixture with and
  without presentation reports the same `state`.
- `TestMarshalAccessViewOmitsTimestampsWithoutEnrollment` — no enrollment: both
  empty, and the JSON has neither key (`omitempty`).

## Verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge -run 'Marshal|Access|Studio' -count=1
go test ./web/bridge -count=1
```

The boundary and contract guards:

```bash
go test ./web/bridge -run 'TestWebIsStdlibOnly|TestDartContractIsCurrent' -count=1
```

`MarshalAccessView` is defined in `web/bridge/http.go`, not in
`web/bridge/contract`, so no Dart module regeneration is expected. If
`TestDartContractIsCurrent` fails, the field was added in the wrong place —
move it, do not regenerate to match.

## Done when

- A connected session that never presented is distinguishable from one that did.
- First presentation wins, and is recorded once per enrollment.
- A revoked or expired enrollment reports no times.
- `State` is unchanged by presentation (pinned by a test).
- The credential appears in no log line and no view field.

## Risks

- **Write the record only after the binding verified.** Marking before `live`
  succeeded would report presentation for a credential that authorized nothing.
- `markPresented` takes the same mutex as `live`, which runs on every `/mcp`
  request: keep the critical section to a map read and a map write, and do the
  log line outside the lock (the `bool` return carries the signal).
- `marshalEnrollments` is in memory and dies with the daemon, by design. Do not
  persist these timestamps; a record that outlived its generation would describe
  authority nobody revalidated.
- Do not derive `presentedAt` from the client's `CreatedAt` — that is minting
  time, which is exactly the fact `issuedAt` already carries.

## Non-goals

- Any retry or attach behaviour (Studio attach 1 and Studio attach 2).
- A Studio (Flutter) surface for the new fields; there is no Dart consumer of
  `MarshalAccessView` today.
- Changing the credential's TTL, scopes or revocation.
- Per-tool health in the view.
