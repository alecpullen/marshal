package verification

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The runner's bounds (design D1, D2): evidence carries a short sanitized
// diagnostic, never unrestricted subprocess output, and a check runs against a
// disposable checkout of the exact committed candidate.
const (
	// EvidenceDiagnosticLimit is the most diagnostic text one evidence record
	// carries, cut from the tail the way a check log is.
	EvidenceDiagnosticLimit = 8 << 10
	// RunKillWaitDelay bounds how long a killed process group's I/O can hold
	// the result open after cancellation or timeout.
	RunKillWaitDelay = 2 * time.Second
	// RunTempPrefix names the private directory one run creates.
	RunTempPrefix = "marshal-verify-"
	// ExitReasonCaseMismatch is the exit reason for a request that names no
	// case, or a case the resolved profile does not declare (design D4). The
	// case is validated against the descriptor the digest resolved to, never
	// through the request, so a case cannot run under another approval's profile.
	ExitReasonCaseMismatch = "case_mismatch"
	// MaxArtifacts bounds the artifact references one run reports, and
	// MaxArtifactBytes bounds one file a check may publish as an artifact.
	MaxArtifacts     = 8
	MaxArtifactBytes = 1 << 20
)

// fullCommitPattern matches a full SHA-1 or SHA-256 commit id. Only a full name
// is handed to git as a revision, so nothing a caller sends can be read as an
// option or a revision expression.
var fullCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}(?:[0-9a-f]{24})?$`)

// Capability reports what an executor can actually enforce. Available is false
// when its workspace type cannot meet the isolation requirements; the caller
// reports unavailable rather than running without the boundary.
type Capability struct {
	Name      string
	Available bool
	Backend   string
	Reason    string
}

// Evidence is the bounded typed evidence one run returns. It matches
// acpwire.VerificationEvidence's wire shape; the ACP layer converts it.
type Evidence struct {
	ItemID           string   `json:"itemId,omitempty"`
	EffectID         string   `json:"effectId,omitempty"`
	ApprovalRevision uint64   `json:"approvalRevision,omitempty"`
	Phase            string   `json:"phase,omitempty"`
	Profile          string   `json:"profile,omitempty"`
	ProfileDigest    string   `json:"profileDigest,omitempty"`
	BaseSHA          string   `json:"baseSha,omitempty"`
	HeadSHA          string   `json:"headSha,omitempty"`
	TreeSHA          string   `json:"treeSha,omitempty"`
	CaseID           string   `json:"caseId,omitempty"`
	Environment      string   `json:"environment,omitempty"`
	Verdict          string   `json:"verdict,omitempty"`
	ExitReason       string   `json:"exitReason,omitempty"`
	DurationMillis   int64    `json:"durationMillis,omitempty"`
	Diagnostic       string   `json:"diagnostic,omitempty"`
	Artifacts        []string `json:"artifacts,omitempty"`
	StartedAt        string   `json:"startedAt,omitempty"`
	FinishedAt       string   `json:"finishedAt,omitempty"`
}

// RunRequest is one run the executor performs: the exact committed candidate in
// projectRoot and the frozen descriptor the host resolved.
type RunRequest struct {
	ProjectRoot      string
	ItemID           string
	EffectID         string
	ApprovalRevision uint64
	Phase            string
	CaseID           string
	BaseSHA          string
	HeadSHA          string
	TreeSHA          string
	Profile          Descriptor
}

// Executor performs one bounded check in an isolated workspace and reports what
// it can enforce. It is injected so the ACP handler and tests never depend on a
// live sandbox.
type Executor interface {
	Capability() Capability
	Run(ctx context.Context, req RunRequest) Evidence
}

// RunInput is what one verification run asks for: the session's catalog, a
// project root derived from the owned session, the frozen profile digest, the
// exact candidate identity and the executor.
type RunInput struct {
	Catalog          Catalog
	Lookup           Lookup
	Executor         Executor
	ProjectRoot      string
	ItemID           string
	EffectID         string
	ApprovalRevision uint64
	Phase            string
	CaseID           string
	ProfileDigest    string
	BaseSHA          string
	HeadSHA          string
	TreeSHA          string
}

// Run resolves the profile by digest for the canonical project, checks the
// executor's real capability, runs the check against the exact candidate and
// returns evidence bound to the request's identity. A missing capability, an
// unknown or changed profile and an invalid input all return an unavailable or
// setup-failed evidence record rather than running something the request did
// not name.
func Run(ctx context.Context, in RunInput) Evidence {
	start := time.Now().UTC()
	ev := Evidence{
		ItemID:           in.ItemID,
		EffectID:         in.EffectID,
		ApprovalRevision: in.ApprovalRevision,
		Phase:            in.Phase,
		ProfileDigest:    in.ProfileDigest,
		BaseSHA:          in.BaseSHA,
		HeadSHA:          in.HeadSHA,
		TreeSHA:          in.TreeSHA,
		CaseID:           in.CaseID,
		StartedAt:        start.Format(time.RFC3339Nano),
	}
	projectRoot := strings.TrimSpace(in.ProjectRoot)
	finish := func(verdict, exitReason, diagnostic string) Evidence {
		ev.Verdict = verdict
		ev.ExitReason = exitReason
		ev.Diagnostic = sanitizeDiagnostic(diagnostic, "", projectRoot, EvidenceDiagnosticLimit)
		end := time.Now().UTC()
		ev.FinishedAt = end.Format(time.RFC3339Nano)
		ev.DurationMillis = end.Sub(start).Milliseconds()
		return ev
	}
	if in.Executor == nil {
		return finish(VerdictUnavailable, ExitReasonUnavailable, "no isolated verification executor is configured")
	}
	capability := in.Executor.Capability()
	if !capability.Available || (capability.Name != "" && capability.Name != CapabilityIsolatedCheckout) {
		reason := strings.TrimSpace(capability.Reason)
		if reason == "" {
			reason = "the host cannot provide workspace isolation"
		}
		return finish(VerdictUnavailable, ExitReasonUnavailable, reason)
	}
	root, err := CanonicalRoot(in.ProjectRoot)
	if err != nil {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "project root is not usable: "+err.Error())
	}
	projectRoot = root
	lookup := in.Lookup
	if lookup == nil {
		lookup = HostLookup
	}
	descriptor, err := LookupByDigest(in.Catalog, in.ProfileDigest, root, lookup)
	if err != nil {
		reason := ExitReasonProfileChanged
		if errors.Is(err, ErrUnknownProfile) || errors.Is(err, ErrProjectNotAllowed) {
			reason = ExitReasonUnknownProfile
		}
		return finish(VerdictUnavailable, reason, err.Error())
	}
	ev.Profile = descriptor.Name
	ev.ProfileDigest = descriptor.Digest
	if !descriptor.Available {
		return finish(VerdictUnavailable, ExitReasonProfileChanged, descriptor.Reason)
	}
	if descriptor.Capability != capability.Name && capability.Name != "" {
		return finish(VerdictUnavailable, ExitReasonUnavailable,
			fmt.Sprintf("profile requires capability %q, the host provides %q", descriptor.Capability, capability.Name))
	}
	// An acceptance run names one case the resolved profile declares, and the
	// case is checked against the descriptor the digest resolved to: a request
	// that names another profile's case, or no case at all, is refused before
	// anything runs (design D4).
	if in.Phase == "acceptance" || strings.TrimSpace(in.CaseID) != "" {
		if reason := factoryCaseMismatch(descriptor, in.CaseID); reason != "" {
			return finish(VerdictUnavailable, ExitReasonCaseMismatch, reason)
		}
	}
	res := in.Executor.Run(ctx, RunRequest{
		ProjectRoot:      root,
		ItemID:           in.ItemID,
		EffectID:         in.EffectID,
		ApprovalRevision: in.ApprovalRevision,
		Phase:            in.Phase,
		CaseID:           in.CaseID,
		BaseSHA:          in.BaseSHA,
		HeadSHA:          in.HeadSHA,
		TreeSHA:          in.TreeSHA,
		Profile:          descriptor,
	})
	// Bind the returned evidence to the exact input identity: a result that
	// named another item, effect, candidate, profile or approval is not the
	// result of this call.
	res.ItemID = in.ItemID
	res.EffectID = in.EffectID
	res.ApprovalRevision = in.ApprovalRevision
	res.Phase = in.Phase
	res.Profile = descriptor.Name
	res.ProfileDigest = descriptor.Digest
	res.BaseSHA = in.BaseSHA
	res.HeadSHA = in.HeadSHA
	res.TreeSHA = in.TreeSHA
	res.CaseID = in.CaseID
	if res.StartedAt == "" {
		res.StartedAt = ev.StartedAt
	}
	if res.FinishedAt == "" {
		res.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if res.DurationMillis == 0 {
		res.DurationMillis = time.Since(start).Milliseconds()
	}
	res.Diagnostic = sanitizeDiagnostic(res.Diagnostic, "", root, EvidenceDiagnosticLimit)
	return res
}

// ProcessRequest is one command the executor starts inside its isolated
// checkout.
type ProcessRequest struct {
	Dir         string
	Argv        []string
	Env         []string
	Timeout     time.Duration
	OutputLimit int
}

// ProcessResult is what one process run produced.
type ProcessResult struct {
	ExitCode    int
	Output      string
	TimedOut    bool
	Interrupted bool
	Started     bool
	SetupError  string
	Duration    time.Duration
}

// ProcessRunner starts one bounded process. It is injectable so a test can
// prove cancellation and output bounds without relying on a host toolchain.
type ProcessRunner interface {
	Run(ctx context.Context, req ProcessRequest) ProcessResult
}

// IsolatedExecutor runs a profile in a disposable clone of the project's
// committed candidate: the original worktree is never touched, the checkout
// is created at the exact head and verified against the expected tree, the base
// commit must exist, the executable's digest is rechecked immediately before
// execution and it may not live inside the project tree, the environment is
// built from an allowlist with a private HOME and no provider credentials, and
// the process runs in its own group so cancellation and timeout kill what it
// started.
type IsolatedExecutor struct {
	// Backend names the host isolation: "restricted" (default) or "container".
	// "passthrough" is unavailable for verification.
	Backend string
	// Lookup checks the executable identity. Nil uses HostLookup.
	Lookup Lookup
	// Process runs the check. Nil uses the default exec process runner.
	Process ProcessRunner
	// TempRoot is where disposable checkout directories are made. Empty uses
	// the OS temp directory.
	TempRoot string
	// OutputLimit bounds captured output. Zero uses EvidenceDiagnosticLimit.
	OutputLimit int
	// Now is the clock evidence timestamps use. Nil uses time.Now.
	Now func() time.Time
	// GitBinary is the git program to invoke. Empty uses "git".
	GitBinary string
}

// NewIsolatedExecutor builds the production isolated executor for a sandbox
// backend. An empty backend means "restricted", the shipped default.
func NewIsolatedExecutor(backend string) *IsolatedExecutor {
	return &IsolatedExecutor{Backend: strings.TrimSpace(backend)}
}

// Capability reports what this executor can enforce.
func (e *IsolatedExecutor) Capability() Capability {
	backend := strings.TrimSpace(e.Backend)
	if backend == "" {
		backend = "restricted"
	}
	switch backend {
	case "restricted", "container":
		return Capability{Name: CapabilityIsolatedCheckout, Available: true, Backend: backend}
	case "passthrough":
		return Capability{
			Name: CapabilityIsolatedCheckout, Available: false, Backend: backend,
			Reason: "the passthrough sandbox backend provides no isolation, so an approved check cannot run",
		}
	default:
		return Capability{
			Name: CapabilityIsolatedCheckout, Available: false, Backend: backend,
			Reason: fmt.Sprintf("unknown sandbox backend %q", backend),
		}
	}
}

func (e *IsolatedExecutor) clock() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func (e *IsolatedExecutor) outputLimit() int {
	if e.OutputLimit > 0 {
		return e.OutputLimit
	}
	return EvidenceDiagnosticLimit
}

func (e *IsolatedExecutor) processRunner() ProcessRunner {
	if e.Process != nil {
		return e.Process
	}
	return execProcessRunner{}
}

// Run performs one isolated check. It always removes the temporary checkout
// before returning, including after cancellation or timeout.
func (e *IsolatedExecutor) Run(ctx context.Context, req RunRequest) (ev Evidence) {
	start := e.clock()
	ev = Evidence{
		ItemID:           req.ItemID,
		EffectID:         req.EffectID,
		ApprovalRevision: req.ApprovalRevision,
		Phase:            req.Phase,
		Profile:          req.Profile.Name,
		ProfileDigest:    req.Profile.Digest,
		BaseSHA:          req.BaseSHA,
		HeadSHA:          req.HeadSHA,
		TreeSHA:          req.TreeSHA,
		CaseID:           req.CaseID,
		StartedAt:        start.Format(time.RFC3339Nano),
	}
	cleanup := ""
	// projectRoot is filled in once the canonical root is known, so a clone or
	// setup diagnostic that names the project's absolute path is redacted from
	// journalled evidence.
	projectRoot := strings.TrimSpace(req.ProjectRoot)
	finish := func(verdict, exitReason, diagnostic string) Evidence {
		diagnostic = sanitizeDiagnostic(diagnostic, cleanup, projectRoot, e.outputLimit())
		end := e.clock()
		ev.Verdict = verdict
		ev.ExitReason = exitReason
		ev.Diagnostic = diagnostic
		ev.FinishedAt = end.Format(time.RFC3339Nano)
		ev.DurationMillis = end.Sub(start).Milliseconds()
		return ev
	}
	capability := e.Capability()
	if !capability.Available {
		return finish(VerdictUnavailable, ExitReasonUnavailable, capability.Reason)
	}
	if req.Profile.Capability != capability.Name {
		return finish(VerdictUnavailable, ExitReasonUnavailable,
			fmt.Sprintf("profile requires capability %q, host provides %q", req.Profile.Capability, capability.Name))
	}
	root, err := CanonicalRoot(req.ProjectRoot)
	if err != nil {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "project root is not usable: "+err.Error())
	}
	projectRoot = root
	if !fullCommitPattern.MatchString(req.BaseSHA) || !fullCommitPattern.MatchString(req.HeadSHA) || !fullCommitPattern.MatchString(req.TreeSHA) {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "base, head and tree must be full commit ids")
	}
	// The executable identity is checked again here, right before execution:
	// an untrusted checkout cannot replace the program, and a program inside
	// the project tree is refused outright.
	if err := verifyProfileExecutable(req.Profile, root); err != nil {
		return finish(VerdictUnavailable, ExitReasonProfileChanged, err.Error())
	}
	tempRoot := e.TempRoot
	if tempRoot == "" {
		tempRoot = os.TempDir()
	}
	tmp, err := os.MkdirTemp(tempRoot, RunTempPrefix)
	if err != nil {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "create isolated checkout: "+err.Error())
	}
	cleanup = tmp
	defer func() {
		_ = os.RemoveAll(tmp)
	}()
	checkout := filepath.Join(tmp, "checkout")
	home := filepath.Join(tmp, "home")
	workTmp := filepath.Join(tmp, "tmp")
	for _, dir := range []string{home, workTmp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return finish(VerdictUnavailable, ExitReasonSetupFailed, "prepare isolated workspace: "+err.Error())
		}
	}
	// The original worktree must not be modified, even when it is dirty.
	beforeHead, beforeStatus := gitWorktreeState(ctx, e.gitBinary(), root, home)
	if err := e.git(ctx, root, home, "clone", "--no-checkout", "--quiet", "--no-local", root, checkout); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return finish(VerdictInterrupted, ExitReasonInterrupted, "verification interrupted during checkout setup")
		}
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "clone committed candidate: "+err.Error())
	}
	if err := e.git(ctx, checkout, home, "checkout", "--detach", "--quiet", req.HeadSHA); err != nil {
		if ctx.Err() != nil {
			return finish(VerdictInterrupted, ExitReasonInterrupted, "verification interrupted during checkout")
		}
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "checkout candidate head: "+err.Error())
	}
	head, err := e.gitOutput(ctx, checkout, home, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(head) != req.HeadSHA {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, fmt.Sprintf("checked out head %q does not match %s", strings.TrimSpace(head), req.HeadSHA))
	}
	tree, err := e.gitOutput(ctx, checkout, home, "rev-parse", "HEAD^{tree}")
	if err != nil || strings.TrimSpace(tree) != req.TreeSHA {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, fmt.Sprintf("candidate tree %q does not match %s", strings.TrimSpace(tree), req.TreeSHA))
	}
	if err := e.git(ctx, checkout, home, "cat-file", "-e", req.BaseSHA+"^{commit}"); err != nil {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, fmt.Sprintf("base commit %s is not in the candidate repository", req.BaseSHA))
	}
	afterHead, afterStatus := gitWorktreeState(ctx, e.gitBinary(), root, home)
	if beforeHead != afterHead || beforeStatus != afterStatus {
		return finish(VerdictUnavailable, ExitReasonSetupFailed, "original worktree changed while preparing the isolated checkout")
	}
	timeout := time.Duration(req.Profile.Timeout) * time.Second
	if timeout <= 0 || timeout > time.Duration(MaxTimeoutSeconds)*time.Second {
		timeout = time.Duration(DefaultTimeoutSeconds) * time.Second
	}
	env := verificationEnv(home, workTmp, req.BaseSHA, os.Environ())
	if req.CaseID != "" {
		// The approved case is passed to the check as data, so the profile
		// runs exactly the case the criterion named. It is already validated
		// by factoryCaseMismatch, so it cannot carry a path or a flag.
		env = append(env, "MARSHAL_VERIFY_CASE="+req.CaseID)
	}
	outputLimit := e.outputLimit()
	res := e.processRunner().Run(ctx, ProcessRequest{
		Dir:         checkout,
		Argv:        append([]string(nil), req.Profile.Argv...),
		Env:         env,
		Timeout:     timeout,
		OutputLimit: outputLimit,
	})
	// Artifacts are bounded references to regular files the check published
	// under the isolated workspace's artifacts directory, never host paths. The
	// directory is removed with the checkout, so only the safe names survive.
	ev.Artifacts = collectVerificationArtifacts(filepath.Join(tmp, "artifacts"))
	ev.Environment = fmt.Sprintf("%s/%s/exec=%s", CapabilityIsolatedCheckout, capability.Backend, shortDigest(req.Profile.ExecutableDigest))
	diagnostic := res.Output
	switch {
	case res.Interrupted:
		return finish(VerdictInterrupted, ExitReasonInterrupted, joinDiagnostic("the verification run was interrupted", diagnostic))
	case res.TimedOut:
		return finish(VerdictTimedOut, ExitReasonTimedOut, joinDiagnostic("the check did not finish within its timeout", diagnostic))
	case res.SetupError != "":
		return finish(VerdictUnavailable, ExitReasonSetupFailed, joinDiagnostic(res.SetupError, diagnostic))
	case res.ExitCode == 0:
		return finish(VerdictPassed, ExitReasonPassed, "")
	case res.ExitCode == 2:
		return finish(VerdictUnavailable, ExitReasonSetupFailed, joinDiagnostic("the check could not run (setup failure)", diagnostic))
	case res.ExitCode == 3:
		return finish(VerdictUnavailable, ExitReasonUnavailable, joinDiagnostic("the check could not run completely (unavailable)", diagnostic))
	case res.ExitCode == 1:
		return finish(VerdictFailed, ExitReasonTestFailed, diagnostic)
	default:
		return finish(VerdictFailed, ExitReasonTestFailed, joinDiagnostic(fmt.Sprintf("the check exited with status %d", res.ExitCode), diagnostic))
	}
}

// factoryCaseMismatch validates the requested case against the resolved
// descriptor: an acceptance run needs a case the profile declares, and any run
// that names one needs it declared. It returns "" when the case is accepted.
func factoryCaseMismatch(d Descriptor, caseID string) string {
	caseID = strings.TrimSpace(caseID)
	if caseID == "" {
		return "the request names no acceptance case"
	}
	if !ValidCaseID(caseID) {
		return "the acceptance case is not a stable case identifier"
	}
	for _, declared := range d.Cases {
		if declared == caseID {
			return ""
		}
	}
	return fmt.Sprintf("case %q is not declared by verification profile %q", caseID, d.Name)
}

// collectVerificationArtifacts reads the bounded artifact references a check
// published under the isolated workspace's artifacts directory: regular files
// only, a safe name with no path separator, bounded in count and size.
func collectVerificationArtifacts(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if len(out) >= MaxArtifacts {
			break
		}
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := entry.Name()
		if !validArtifactName(name) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > MaxArtifactBytes {
			continue
		}
		out = append(out, "artifact:"+name)
	}
	return out
}

// validArtifactName reports whether a published artifact's name is one safe
// reference: a bounded name with no path separator, no whitespace and no
// control bytes, so a path can never escape into the evidence.
func validArtifactName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 128 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

func shortDigest(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

func joinDiagnostic(head, tail string) string {
	head = strings.TrimSpace(head)
	tail = strings.TrimSpace(tail)
	switch {
	case head == "":
		return tail
	case tail == "":
		return head
	default:
		return head + "\n" + tail
	}
}

// verifyProfileExecutable rechecks the frozen executable identity immediately
// before execution: an existing, executable file whose SHA-256 still matches
// the descriptor, and not inside the project tree the candidate controls.
func verifyProfileExecutable(d Descriptor, projectRoot string) error {
	if len(d.Argv) == 0 || strings.TrimSpace(d.Executable) == "" {
		return errors.New("the profile has no resolved executable identity")
	}
	if !filepath.IsAbs(d.Executable) {
		return fmt.Errorf("the profile executable %q is not an absolute host path", d.Executable)
	}
	exe := filepath.Clean(d.Executable)
	root := filepath.Clean(projectRoot)
	if exe == root || strings.HasPrefix(exe, root+string(filepath.Separator)) {
		return fmt.Errorf("the profile executable %q is inside the project tree and could be replaced by the checkout", d.Executable)
	}
	info, err := os.Stat(exe)
	if err != nil {
		return fmt.Errorf("the profile executable %q cannot be read: %v", d.Executable, err)
	}
	if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("the profile executable %q is not an executable file", d.Executable)
	}
	raw, err := os.ReadFile(exe)
	if err != nil {
		return fmt.Errorf("the profile executable %q cannot be read: %v", d.Executable, err)
	}
	sum := sha256.Sum256(raw)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	if digest != d.ExecutableDigest {
		return fmt.Errorf("the profile executable %q changed since approval", d.Executable)
	}
	return nil
}

// verificationEnv builds the child's environment from an allowlist: no provider
// credentials, no ambient service sockets or daemon state, a private HOME and
// TMPDIR under the disposable directory, and the exact base the check stands
// on. A variable the host does not have is simply absent.
func verificationEnv(home, tmpDir, base string, host []string) []string {
	want := map[string]bool{
		"PATH": true, "LANG": true, "LC_ALL": true, "LC_CTYPE": true, "TZ": true,
		"GOPATH": true, "GOCACHE": true, "GOMODCACHE": true, "GOFLAGS": true,
		"GOTOOLCHAIN": true, "CGO_ENABLED": true, "CC": true, "CXX": true,
		"PKG_CONFIG_PATH": true, "FLUTTER_ROOT": true, "PUB_CACHE": true,
	}
	values := map[string]string{}
	for _, entry := range host {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || !want[name] {
			continue
		}
		values[name] = value
	}
	if values["PATH"] == "" {
		values["PATH"] = "/usr/bin:/bin"
	}
	env := []string{
		"HOME=" + home,
		"TMPDIR=" + tmpDir,
		"TMP=" + tmpDir,
		"TEMP=" + tmpDir,
		"MARSHAL_CHECK_BASE=" + base,
		// Tells a check script it is running under the isolated verification
		// runner, so it may emit typed exit statuses (setup failure, required
		// portion unavailable) that the runner maps onto typed evidence. A
		// legacy configured-command check runs without it and keeps its
		// original behavior.
		"MARSHAL_VERIFY_TYPED=1",
		"GOPROXY=off",
		"GIT_TERMINAL_PROMPT=0",
	}
	for name, value := range values {
		env = append(env, name+"="+value)
	}
	return env
}

func (e *IsolatedExecutor) gitBinary() string {
	if strings.TrimSpace(e.GitBinary) != "" {
		return e.GitBinary
	}
	return "git"
}

// git runs one git command with a clean environment and bounded output.
func (e *IsolatedExecutor) git(ctx context.Context, dir, home string, args ...string) error {
	_, err := e.gitOutput(ctx, dir, home, args...)
	return err
}

func (e *IsolatedExecutor) gitOutput(ctx context.Context, dir, home string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, e.gitBinary(), args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + gitPath(),
		"HOME=" + home,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"LC_ALL=C",
	}
	cmd.Stdin = nil
	out := newBoundedOutput(64 << 10)
	cmd.Stdout = out
	cmd.Stderr = out
	configureVerificationCommand(cmd)
	if err := cmd.Run(); err != nil {
		return out.text(), fmt.Errorf("%v: %s", err, strings.TrimSpace(out.text()))
	}
	return out.text(), nil
}

func gitPath() string {
	if path := os.Getenv("PATH"); path != "" {
		return path
	}
	return "/usr/bin:/bin"
}

// gitWorktreeState reads the original checkout's HEAD and dirty status so the
// runner can prove the isolated checkout never modified it.
func gitWorktreeState(ctx context.Context, git, dir, home string) (head, status string) {
	run := func(args ...string) string {
		cmd := exec.CommandContext(ctx, git, args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=" + gitPath(),
			"HOME=" + home,
			"GIT_TERMINAL_PROMPT=0",
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"LC_ALL=C",
		}
		cmd.Stdin = nil
		out := newBoundedOutput(64 << 10)
		cmd.Stdout = out
		cmd.Stderr = io.Discard
		configureVerificationCommand(cmd)
		if err := cmd.Run(); err != nil {
			return ""
		}
		return out.text()
	}
	return strings.TrimSpace(run("rev-parse", "HEAD")), run("status", "--porcelain=v1")
}

// boundedOutput keeps the last limit bytes written to it, so a check that
// floods its output cannot grow the agent's memory: the pipe stays drained and
// only a bounded tail is ever held.
type boundedOutput struct {
	buf   []byte
	limit int
}

func newBoundedOutput(limit int) *boundedOutput {
	if limit < 0 {
		limit = 0
	}
	return &boundedOutput{limit: limit}
}

func (o *boundedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if o.limit == 0 {
		return n, nil
	}
	if n >= o.limit {
		o.buf = append(o.buf[:0], p[n-o.limit:]...)
		return n, nil
	}
	if drop := len(o.buf) + n - o.limit; drop > 0 {
		o.buf = append(o.buf[:0], o.buf[drop:]...)
	}
	o.buf = append(o.buf, p...)
	return n, nil
}

func (o *boundedOutput) text() string { return string(o.buf) }

// execProcessRunner is the default ProcessRunner: its own process group killed
// on cancellation or timeout, no stdin, bounded tail output.
type execProcessRunner struct{}

func (execProcessRunner) Run(ctx context.Context, req ProcessRequest) ProcessResult {
	res := ProcessResult{ExitCode: -1}
	if len(req.Argv) == 0 || strings.TrimSpace(req.Argv[0]) == "" {
		res.SetupError = "the profile names no program"
		return res
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if req.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	limit := req.OutputLimit
	if limit <= 0 {
		limit = EvidenceDiagnosticLimit
	}
	out := newBoundedOutput(limit)
	cmd := exec.CommandContext(runCtx, req.Argv[0], req.Argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdin = nil
	cmd.Stdout = out
	cmd.Stderr = out
	configureVerificationCommand(cmd)
	start := time.Now()
	err := cmd.Run()
	res.Duration = time.Since(start)
	res.Output = out.text()
	if ctx.Err() != nil {
		res.Interrupted = true
		return res
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		res.TimedOut = true
		return res
	}
	if err == nil {
		res.Started = true
		res.ExitCode = 0
		return res
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.Started = true
		res.ExitCode = exitErr.ExitCode()
		return res
	}
	if cmd.ProcessState == nil {
		// The program could not be started at all: a setup failure, never a
		// test failure.
		res.SetupError = err.Error()
		return res
	}
	res.Started = true
	res.ExitCode = 1
	res.SetupError = err.Error()
	return res
}

// sanitizeDiagnostic bounds and cleans a diagnostic: valid UTF-8, no NULs or
// terminal control bytes other than newline and tab, checkout/project paths
// replaced with placeholders so a path escape is never serialized, and the
// tail cut to limit bytes on a character boundary.
func sanitizeDiagnostic(s, tmpDir, projectRoot string, limit int) string {
	if limit <= 0 || s == "" {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	if tmpDir != "" {
		s = strings.ReplaceAll(s, tmpDir, "<isolated>")
		s = strings.ReplaceAll(s, filepath.Join(tmpDir, "checkout"), "<checkout>")
	}
	if projectRoot != "" {
		s = strings.ReplaceAll(s, projectRoot, "<project>")
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			// Drop other control bytes.
		default:
			b.WriteRune(r)
		}
	}
	s = b.String()
	// Cut from the head on a rune boundary until it fits in bytes.
	if len(s) > limit {
		cut := len(s) - limit
		for cut < len(s) && !utf8.RuneStart(s[cut]) {
			cut++
		}
		s = s[cut:]
	}
	return strings.TrimSpace(s)
}
