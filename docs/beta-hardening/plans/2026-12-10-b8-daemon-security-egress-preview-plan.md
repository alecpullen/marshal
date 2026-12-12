# B8 — Daemon security: preview relay, egress SSRF/injection, git/template validation & store locks

- **Goal:** Close all 8 P0 daemon security/sandbox/data-loss bugs (unauthenticated host-token preview relay bypass, egress proxy SSRF and cleartext/non-443 credential injection, git flag injection via `Repo.URL` and `SpawnRequest.Ref`, symlink traversal in `ResolveWorkspaceIn`, `[setup].run`/default-egress fail-open, webhook HMAC reading `vault:ca/...`, and `WorkingDraftStore`/`BacklogStore` stale-lock TOCTOU), plus harden `ValidateProjectRoot`, HTTP JSON decoders, Forge response body caps, `egressWire` nil-deref, and preview proxy transports.
- **Non-goals:**
  - Do **not** import anything outside the Go standard library into `web/bridge/` (`TestWebIsStdlibOnly` must stay green).
  - Do **not** alter `web/bridge/contract/` wire schemas or `app/` Flutter UI.
  - Do **not** touch `factory_*.go` or `coordinator*.go` (owned by B11) or `container.go`/`wsbuild.go`/`wspool.go` (owned by B10).
- **Assumptions:** Pure Go stdlib under `web/bridge/`; `CGO_ENABLED=1` for full-repo verification.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B8

## Contracts

### `web/bridge`

```go
// web/bridge/egress_proxy.go
// egressDialControl is a net.Dialer.Control callback that rejects loopback,
// link-local (including 169.254.169.254 / fe80::/10), unspecified, multicast,
// and private/RFC1918/ULA destination IP addresses.
func egressDialControl(network, address string, c syscall.RawConn) error

// web/bridge/egress_policy.go
// EgressInjection carries AllowHTTP (default false) as an explicit opt-in
// escape hatch for self-hosted plain-HTTP / non-443 hosts, propagated from
// [secrets.inject.<host>] allow_http = true (workspacecfg.Inject -> WSInject
// -> EgressInjectSpec -> EgressInjection).
type EgressInjection struct {
	Header    string `json:"header"`
	Value     string `json:"value"`
	AllowHTTP bool   `json:"allowHttp,omitempty"`
}

// web/bridge/repos_http.go (or mirror.go)
// validateRepoURL accepts remote git URLs AND local bare-repo filesystem paths,
// while rejecting empty strings, leading '-', whitespace, ASCII control chars,
// and the dangerous "ext::" git transport prefix.
func validateRepoURL(raw string) error

// web/bridge/worktree.go (or git.go)
// validateGitRef rejects empty refs, refs starting with '-', whitespace/control
// characters, and ".." range syntax so untrusted refs cannot inject git flags.
func validateGitRef(ref string) error

// web/bridge/working_draft_lock_unix.go / working_draft_lock_other.go
// acquireWorkingDraftLock acquires an exclusive non-blocking OS lock
// (syscall.Flock LOCK_EX|LOCK_NB on Linux/macOS) without unlinking a live
// lock file.
func acquireWorkingDraftLock(path string) (*os.File, error)
```

---

## Task 1: Fix unauthenticated preview relay bypass and harden preview reverse proxies

- **Goal:** Require a presented and verified preview credential before relaying any host-token preview (eliminating token synthesis in `relayPreview`), and give preview reverse proxies a bounded transport that ignores ambient `HTTP_PROXY`.
- **Files:**
  - `web/bridge/previewrelay.go`
  - `web/bridge/previewrelay_test.go`
  - `web/bridge/preview.go`
  - `web/bridge/preview_test.go`
  - `web/bridge/egress_preview.go`
- **Steps:**
  1. In `web/bridge/previewrelay.go` (`previewRelayFor` `L195-220` and `relayPreview` `L365-409`):
     - Track whether the relay was resolved via a verified credential (`fromHostToken bool`, or remove the unauthenticated `s.relayByAgent(agentID, port, now)` fallback at `L219` entirely so a request with no host token, no `?t=`, and no preview cookie is never relayed).
     - As defense-in-depth in `relayPreview` (`L381-383`): only rewrite `out.Host = "p" + rel.Token + ".localhost"` when the caller actually presented and matched `rel.Token` in the host header (never synthesize `rel.Token` from an unauthenticated request).
  2. In `web/bridge/preview.go` (`forwardPreview` `L832-856`) and `web/bridge/egress_preview.go` (`PreviewHandler` `L43-54`):
     - Replace `Transport: nil` (`http.DefaultTransport`) with a dedicated shared `*http.Transport` setting `Proxy: nil` and a bounded `ResponseHeaderTimeout` (e.g. `30 * time.Second`, matching `previewRelayTransport`), and in `preview.go:702-711` set cookie `Secure: r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")`.
  3. In `web/bridge/previewrelay_test.go` and `web/bridge/preview_test.go`, add:
     - `TestPreviewRelayRefusesUnauthenticatedHostTokenPreview`: registers a host-token relay (`InHost: true`), sends `GET /preview/<agent>/<port>/` with a non-matching `Host` and no `?t=` or cookie, and asserts 404 and zero upstream hits.
     - `TestForwardPreviewIgnoresAmbientProxy`: sets `HTTP_PROXY` to an unreachable address and verifies `forwardPreview` still reaches local `127.0.0.1` cleanly.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestPreview|TestForwardPreview'` — all pass.
- **Commit:** `bh-8: task 1 — close unauthenticated preview relay bypass and bound preview proxy transport`

---

## Task 2: Fix egress proxy SSRF, cleartext/non-443 credential injection, `[setup].run` / `--egress=off` fail-open, and `egressWire` nil-deref

- **Goal:** Block private/link-local/loopback SSRF in `EgressProxy`, restrict credential injection to HTTPS port `443`, fail closed for restricted workspaces when `f.egress == nil`, wire `[setup].run` containers through `egressPrepare`, and guard `egressWire` against concurrent `remove`.
- **Files:**
  - `internal/workspacecfg/doc.go`
  - `internal/workspacecfg/parse_test.go`
  - `web/bridge/wsresolve.go`
  - `web/bridge/wsegress.go`
  - `web/bridge/egresshost.go`
  - `web/bridge/egress_proxy.go`
  - `web/bridge/egress_inject.go`
  - `web/bridge/egress_policy.go`
  - `web/bridge/egress_proxy_test.go`
  - `web/bridge/egress_fleet.go`
  - `web/bridge/fleet.go`
  - `web/bridge/wsegress_followup_test.go`
- **Steps:**
  1. **SSRF dial filter (`web/bridge/egress_proxy.go` `L24-54`):**
     - Add `allowPrivateForTest bool` and `allowNon443InjectForTest bool` unexported fields on `EgressProxy` (both default `false`).
     - Implement `egressDialControl(network, address string, _ syscall.RawConn) error` using `net/netip.ParseAddrPort`: reject any address where `addr.IsLoopback()`, `addr.IsPrivate()`, `addr.IsLinkLocalUnicast()`, `addr.IsLinkLocalMulticast()`, `addr.IsMulticast()`, `addr.IsUnspecified()`, or IPv4-mapped versions thereof (`addr.Unmap()`).
     - Wire `Control: egressDialControl` into `NewEgressProxy`'s default `&net.Dialer{Timeout: egressDialTimeout}` (and into `plainTransport()`'s `DialContext` so plain HTTP requests use `p.dial` instead of `http.DefaultTransport`!).
  2. **HTTPS / port-443-only secret injection with explicit `allow_http` opt-in (`workspacecfg/doc.go`, `wsresolve.go`, `wsegress.go`, `egresshost.go`, `egress_policy.go`, `egress_proxy.go:274-308`, `egress_inject.go:59-141`):**
     - Add `AllowHTTP bool` (`toml:"allow_http,omitempty" json:"allowHttp,omitempty"`) on `internal/workspacecfg/doc.go` (`Inject`), `web/bridge/wsresolve.go` (`WSInject`), `web/bridge/egresshost.go` (`EgressInjectSpec`), and `web/bridge/egress_policy.go` (`EgressInjection`), propagating it through `egressSpecFor` (`wsegress.go:30`) and `buildPolicy` (`egresshost.go:455`). Default is `false`.
     - In `EgressProxy.forward` (`egress_proxy.go:283-294`): if `inj, ok := pol.injectionFor(host); ok && !inj.AllowHTTP`, refuse the cleartext request with `http.StatusForbidden` (never inject secrets over plain `http://` unless `allow_http = true` is explicitly configured on that host entry).
     - In `EgressProxy.connect` / `connectInjected` (`egress_proxy.go:160-173`, `egress_inject.go:59-123`): when `inj, ok := pol.injectionFor(host); ok` and `port != 443 && !inj.AllowHTTP && !p.allowNon443InjectForTest`, refuse with `http.StatusForbidden`.
     - In `web/bridge/egress_proxy_test.go`: update `newEgressRig` to set `rig.proxy.allowPrivateForTest = true` (via custom `rig.proxy.dial` without `Control`) and `rig.proxy.allowNon443InjectForTest = true` so existing loopback `httptest` tests stay green, and add dedicated default-config security tests `TestEgressProxyBlocksPrivateAndMetadataIPs`, `TestEgressProxyRefusesCleartextAndNon443InjectionByDefault`, and `TestEgressProxyAllowsCleartextInjectionWithAllowHTTPOptIn`.
  3. **Fail-closed restricted workspaces & `[setup].run` egress wiring (`egress_fleet.go:293-355`, `fleet.go:1901-1906`):**
     - In `(*Fleet).egressPrepare` (`egress_fleet.go:295-310`): when `h == nil` and `f.workspaceEgress != nil`, ALWAYS check `spec` regardless of `f.egressWanted`: if `spec.Mode == EgressModeAllowlist || spec.Mode == EgressModeOff || len(spec.Inject) > 0`, return an error explaining that the workspace requires `--egress` (matching `wspool.go:129`). Open workspaces with no `[inject]` still succeed when `f.egress == nil`.
     - In `(*Fleet).egressWire` (`egress_fleet.go:347-350`): check `ag, ok := h.agents[id]; !ok` under `h.mu` before accessing `ag.policy.Inject` and return an error if removed concurrently. Also check `f.egress != nil` under `f.egressMu` in `StartEgress` (`egress_fleet.go:56`).
     - In `(*Fleet).spawn` (`fleet.go:1901-1906`): prepare egress wiring via `f.egressPrepare` for `[setup].run` containers too (cleaning up via `f.egressCleanup` on setup completion/failure) instead of passing empty `egressWiring{}`.
  4. Add tests in `web/bridge/wsegress_followup_test.go`:
     - `TestEgressPrepareFailsClosedForRestrictedWorkspaceWhenEgressOff`
     - `TestEgressWireConcurrentRemoveDoesNotPanic`
- **Verify:** `go test -race -count=1 ./internal/workspacecfg/... ./web/bridge -run 'TestEgress|TestWorkspaceEgress|TestParse'` — all pass.
- **Commit:** `bh-8: task 2 — block egress SSRF and cleartext injection, fail closed on restricted workspaces, and guard egressWire`

---

## Task 3: Fix git flag injection (`Repo.URL`, `SpawnRequest.Ref`), symlink traversal in `ResolveWorkspaceIn`, and webhook CA secret access

- **Goal:** Prevent arbitrary git CLI option injection in `registerRepo`/`EnsureMirror`/`cloneTree`/`FormatPatch`, replace raw `os.ReadFile` in `ResolveWorkspaceIn` with symlink-safe `readRepoTemplate`, and block reserved `vault:ca/...` secret refs in webhook HMAC signing.
- **Files:**
  - `web/bridge/repos_http.go`
  - `web/bridge/repos_http_test.go`
  - `web/bridge/mirror.go`
  - `web/bridge/mirror_test.go`
  - `web/bridge/worktree.go`
  - `web/bridge/worktree_test.go`
  - `web/bridge/patch.go`
  - `web/bridge/patch_test.go`
  - `web/bridge/intake.go`
  - `web/bridge/intake_test.go`
  - `web/bridge/wsresolve.go`
  - `web/bridge/wsresolve_test.go`
  - `web/bridge/profile.go`
  - `web/bridge/notify.go`
  - `web/bridge/notify_test.go`
- **Steps:**
  1. **`Repo.URL` validation & `--` (`repos_http.go:192-200`, `mirror.go:50, 91`):**
     - Implement `validateRepoURL(raw string) error`: allow remote URLs (`https://`, `http://`, `ssh://`, `git@host:path`) **and** local bare-repo filesystem paths, strictly rejecting empty strings, leading `"-"`, any ASCII control char (`< 0x20` or `0x7f`), any whitespace (`unicode.IsSpace`), and `ext::` (case-insensitive). Call `validateRepoURL` in `registerRepo` (`repos_http.go:196`) and `EnsureMirror`/`EnsureMirrorCapped`.
     - Pass `"--"` before `url` in both `g.run(..., "clone", "--mirror", "--", url, dir)` (`mirror.go:50`) and `g.runCtx(..., "clone", "--mirror", "--", url, dir)` (`mirror.go:91`).
  2. **`SpawnRequest.Ref` & `FormatPatch` validation (`worktree.go:85-89`, `patch.go:15-24`, `intake.go:172-246`):**
     - Implement `validateGitRef(ref string) error`: reject leading `"-"`, ASCII control chars, whitespace, `".."`, `"@{"`, or trailing `"/"`.
     - Validate `req.Ref` (when non-empty) in `Fleet.Submit` (`intake.go`), `cloneTree` (`worktree.go:85`), and `base` in `FormatPatch` (`patch.go:16`).
     - In `worktree.go:86`, use `g.run(dir, Credential{Kind: "none"}, "checkout", ref, "--")` (or `checkout --detach ref` / verified ref with no leading `-`). In `patch.go:20`, pass `"--stdout"` *before* `base+"..HEAD"` (after `validateGitRef(base)`).
  3. **Symlink-safe template reading (`wsresolve.go:367`, `profile.go:111-116`):**
     - In `ResolveWorkspaceIn` (`wsresolve.go:367`), replace `os.ReadFile(filepath.Join(templateRoot, ".marshal", "workspaces", ref.Name+".toml"))` with `readRepoTemplate(templateRoot, ref.Name)` (mapping `os.ErrNotExist` to `ErrTemplateNotFound` as before).
     - In `devcontainerImage` (`profile.go:111-116`), reject symlinks and bound the read size (e.g. `maxRepoTemplateBytes`) before parsing `.devcontainer/devcontainer.json`.
  4. **Webhook reserved CA secret rejection (`notify.go:110-114, 759-773`):**
     - In `NotifyConfig.Validate` (`L111`) and `notifier.sign` (`L760`), reject any secret ref where `isReservedSecretPath(path)` is true.
  5. Add targeted security tests:
     - `repos_http_test.go` / `mirror_test.go`: `TestRegisterRepoRejectsLeadingDashURL` (`--upload-pack=...`).
     - `worktree_test.go` / `patch_test.go` / `intake_test.go`: `TestSubmitAndPatchRejectFlagLikeRef` (`--output=...`, `-f`).
     - `wsresolve_test.go`: `TestResolveWorkspaceInRejectsSymlinkTemplate`.
     - `notify_test.go`: `TestNotifyRejectsReservedCASecretRef` (`vault:ca/default`).
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestRegisterRepo|TestMirror|TestWorktree|TestFormatPatch|TestSubmit|TestResolveWorkspace|TestNotify'` — all pass.
- **Commit:** `bh-8: task 3 — prevent git flag injection, workspace symlink traversal, and webhook CA secret access`

---

## Task 4: Replace TOCTOU owner locks with `flock` and harden `ValidateProjectRoot`, HTTP decoders, and Forge `doJSON`

- **Goal:** Eliminate stale-lock TOCTOU journal corruption in `WorkingDraftStore` and `BacklogStore` using `syscall.Flock`, stop `ValidateProjectRoot` from trusting `/` cwd, enforce body size and trailing-JSON limits across HTTP decoders, and cap `doJSON` Forge response reads.
- **Files:**
  - `web/bridge/working_draft_lock_unix.go`
  - `web/bridge/working_draft_lock_other.go`
  - `web/bridge/working_draft_lock_unix_test.go`
  - `web/bridge/working_draft_store.go`
  - `web/bridge/backlog_store.go`
  - `web/bridge/http.go`
  - `web/bridge/projectroot_test.go`
  - `web/bridge/pulls_http.go`
  - `web/bridge/terminal.go`
  - `web/bridge/operator_state_http.go`
  - `web/bridge/webguard.go`
  - `web/bridge/webguard_test.go`
  - `web/bridge/forge_github.go`
  - `web/bridge/forge_github_test.go`
- **Steps:**
  1. **Atomic `flock` ownership (`working_draft_lock_unix.go`, `working_draft_store.go:444-489`, `backlog_store.go:316-338`):**
     - On Linux/macOS (`working_draft_lock_unix.go`), implement `acquireWorkingDraftLock(path string) (*os.File, error)` by opening `os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)` and acquiring `syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)`. On `syscall.EWOULDBLOCK` / `syscall.EAGAIN`, close `f` and return `errWorkingDraftOwned`. On success, truncate (`f.Truncate(0)` + `f.Seek(0, 0)`) and return `f` without ever unlinking `path`.
     - Update `Close()` in `WorkingDraftStore` and `BacklogStore` to release the lock (`unlockWorkingDraftLock(f)` calling `syscall.Flock(..., LOCK_UN)` + `f.Close()`) without unlinking `owner.lock` on Unix (eliminating the unlink race), and update `working_draft_lock_unix_test.go` to test concurrent exclusive locking + kernel-level release on close/exit.
  2. **`ValidateProjectRoot` cwd guard (`web/bridge/http.go:879-912`):**
     - Do not append `os.Getwd()` to `bases` when `wd == "/"` (or `filepath.Dir(wd) == wd`, i.e., filesystem root) so a service manager starting `webbridge` in `/` never disables the project-root allowlist.
  3. **HTTP decoder & `webGuard` hardening:**
     - `pulls_http.go:91-97` (`fixPull`): decode via `decodeJSON` (with `MaxBytesReader`, `defer r.Body.Close()`, trailing-JSON rejection, allowing empty body if optional).
     - `terminal.go:775-784` (`terminalInputFor`): add `defer r.Body.Close()`, trailing-JSON rejection, and return `http.StatusRequestEntityTooLarge` (413) on `*http.MaxBytesError`.
     - `operator_state_http.go:67-86` (`operatorDecode`): add `var extra any; if err := dec.Decode(&extra); !errors.Is(err, io.EOF) { ... }` to enforce the documented trailing-JSON refusal.
     - `webguard.go:160-173` (`requestHasBody`): treat `r.ContentLength == -1` as having a body when `r.ProtoMajor >= 2` (or `r.Body != nil && r.Body != http.NoBody`) on mutating methods so HTTP/2 streamed bodies cannot skip `isJSONContentType`.
  4. **Forge `doJSON` body cap (`web/bridge/forge_github.go:105`):**
     - Bound `io.ReadAll(io.LimitReader(resp.Body, maxForgeBodyBytes+1))` (e.g., `maxForgeBodyBytes = 16 << 20`) and return an error if `len(body) > maxForgeBodyBytes`.
  5. Add tests:
     - `working_draft_lock_unix_test.go`: `TestFlockConcurrentAcquireRejectsSecondOwner`.
     - `projectroot_test.go`: `TestValidateProjectRootIgnoresRootCwd`.
     - `webguard_test.go`: `TestWebGuardRequiresJSONOnHTTP2StreamedBody`.
     - `forge_github_test.go`: `TestDoJSONRejectsOversizedResponse`.
- **Verify:** `go test -race -count=1 ./web/bridge -run 'TestWorkingDraft|TestBacklog|TestValidateProjectRoot|TestWebGuard|TestDoJSON|TestOperatorState|TestPullsFix'` — all pass.
- **Commit:** `bh-8: task 4 — use flock for draft/backlog locks and harden project-root, HTTP decoders, and Forge body cap`

---

## Final verification

```bash
go test -race -count=1 ./internal/workspacecfg/...
go test -race -count=1 ./web/bridge -run 'TestWebIsStdlibOnly|TestPreview|TestEgress|TestRegisterRepo|TestMirror|TestWorktree|TestFormatPatch|TestResolveWorkspace|TestNotify|TestWorkingDraft|TestBacklog|TestValidateProjectRoot|TestWebGuard|TestDoJSON'
go build ./cmd/webbridge
go vet ./internal/workspacecfg/... ./web/bridge/... ./cmd/webbridge/...
gofmt -l internal/workspacecfg web/bridge cmd/webbridge
```

Expected: `TestWebIsStdlibOnly` and all tests pass with `-race`, `cmd/webbridge` builds cleanly, `go vet` and `gofmt -l` produce no output.
