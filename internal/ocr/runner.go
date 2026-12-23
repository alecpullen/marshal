package ocr

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// MaxWallTime is the hard wall deadline for one OCR run (D3: ten minutes).
const MaxWallTime = 10 * time.Minute

// processKillWait bounds how long cleanup waits for the process group to
// report gone after SIGKILL.
const processKillWait = 2 * time.Second

// Runner executes one isolated OCR range review. Zero fields select the D3
// defaults.
type Runner struct {
	Deadline    time.Duration
	StdoutLimit int
	StderrLimit int
}

// activeOCRRun enforces the pilot's one active OCR run per host, reporting
// busy without queuing. It is process-wide.
var activeOCRRun atomic.Bool

// effectiveDeadline is the hard wall deadline for one run: the runner's own
// Deadline when set, otherwise the request profile's resolved Timeout.
func (r *Runner) effectiveDeadline(req Request) time.Duration {
	if r.Deadline > 0 {
		return r.Deadline
	}
	return req.Profile.Limits.resolved().Timeout
}

// Run prepares and runs one OCR range review, bounding its lifetime and both
// output streams, verifying the checkout before and after, and decoding the
// bounded evidence. Errors carry typed failure codes only.
func (r *Runner) Run(ctx context.Context, req Request) (Result, error) {
	if !platformSupported() {
		return errorResult(CodeUnsupportedPlatform)
	}
	if !activeOCRRun.CompareAndSwap(false, true) {
		return errorResult(CodeBusy)
	}
	defer activeOCRRun.Store(false)
	if ctx.Err() != nil {
		return errorResult(CodeCancelled)
	}

	inv, err := prepare(req)
	if err != nil {
		code := CodeOf(err)
		if code == CodeNone {
			code = CodeSetupFailed
		}
		return Result{State: StateUnavailable, ReasonCode: code}, errorWith(code)
	}
	defer func() { _ = inv.cleanup() }()

	mergeBase, err := verifyCheckout(ctx, inv, req)
	if err != nil {
		code := errCode(err)
		return Result{State: StateUnavailable, ReasonCode: code}, errorWith(code)
	}
	expected := req
	expected.MergeBase = mergeBase
	expected.Root = inv.root

	deadline := r.effectiveDeadline(req)
	stdoutLimit := r.StdoutLimit
	if stdoutLimit <= 0 {
		stdoutLimit = MaxStdoutBytes
	}
	stderrLimit := r.StderrLimit
	if stderrLimit <= 0 {
		stderrLimit = MaxStderrBytes
	}

	out := runInvocation(ctx, inv, deadline, stdoutLimit, stderrLimit)
	if out.code != CodeNone {
		return Result{
			State:      StateUnavailable,
			ReasonCode: out.code,
			Truncated:  out.code == CodeOutputLimit,
		}, errorWith(out.code)
	}

	// Verify clean checkout and exact commits again after the process exits,
	// including when it exited non-zero.
	if _, err := verifyCheckout(ctx, inv, req); err != nil {
		code := errCode(err)
		return Result{State: StateUnavailable, ReasonCode: code}, errorWith(code)
	}

	res, derr := DecodeRange(out.stdout, expected, out.exitCode)
	if derr == nil {
		r.retainAndCompare(ctx, req, inv, &res)
		return res, nil
	}
	code := errCode(derr)
	if out.exitCode != 0 && (code == CodeInvalidOutput || code == CodeMissingManifest || code == CodeUnsupportedVersion) {
		// A non-zero exit without a usable JSON document is an operational
		// process failure, not a malformed successful run.
		return Result{State: StateUnavailable, ReasonCode: CodeExitFailure}, errorWith(CodeExitFailure)
	}
	return res, errorWith(code)
}

type invocationOutcome struct {
	stdout   []byte
	stderr   []byte // bounded and sanitized; never persisted or returned to callers
	exitCode int
	code     Code
}

// comparisonTimeout bounds the local `ocr session compare --json` invocation.
// It contacts no provider: it reads the two sessions the comparison names.
const comparisonTimeout = time.Minute

// limitedBuffer keeps at most limit bytes of a child's stream and records that
// anything past the bound was dropped.
type limitedBuffer struct {
	buf      []byte
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if !b.overflow {
		if len(b.buf)+len(p) > b.limit {
			if room := b.limit - len(b.buf); room > 0 {
				b.buf = append(b.buf, p[:room]...)
			}
			b.overflow = true
		} else {
			b.buf = append(b.buf, p...)
		}
	}
	return len(p), nil
}

// retainAndCompare compares a successful session with the previous compatible
// session retained in private agent state (factory OCR D6). Neither an
// unavailable history nor a failed comparison changes the review: the
// comparison is evidence only, and no paid work is repeated.
func (r *Runner) retainAndCompare(ctx context.Context, req Request, inv *invocation, res *Result) {
	if req.History == nil || res.SessionID == "" || !validHistorySessionID(res.SessionID) {
		return
	}
	if req.Scope.Item == "" || req.Scope.Approval == 0 || req.Scope.Digest == "" {
		return
	}
	if res.State != StateComplete && res.State != StatePartial {
		return
	}
	restored, err := req.History.Restore(req.Scope, inv.ocrHomeDir, inv.root, res.SessionID)
	if err != nil {
		reason := "incompatible"
		switch CodeOf(err) {
		case CodeUnsafePath:
			reason = "unsafe_path"
		case CodeOutputLimit:
			reason = "output_limit"
		case CodeSetupFailed:
			reason = "setup_failed"
		case CodeIdentityMismatch:
			reason = "identity_mismatch"
		case CodeInvalidRequest:
			reason = "invalid_request"
		}
		res.Comparison = &Comparison{
			State: "unavailable", ReasonCode: reason,
			AfterSessionID: res.SessionID,
		}
		// Retain this session even when the previous one cannot be compared:
		// one bad retained artifact must not stop new sessions being kept
		// (factory OCR D6). A failed retention never changes the review,
		// but it is logged so a broken scope is not silently invisible.
		if err := req.History.Retain(req.Scope, inv.ocrHomeDir, inv.root, res.SessionID); err != nil {
			slog.Default().Warn("ocr: retain history session failed", "code", CodeOf(err), "err", err)
		}
		return
	}
	if restored.SessionID == "" {
		res.Comparison = &Comparison{
			State: "unavailable", ReasonCode: "no_session",
			AfterSessionID: res.SessionID,
		}
	} else if raw, err := runComparison(ctx, inv, restored.SessionID, res.SessionID); err != nil {
		reason := "unavailable"
		switch CodeOf(err) {
		case CodeOutputLimit:
			reason = "output_limit"
		case CodeTimeout:
			reason = "deadline"
		case CodeCancelled:
			reason = "cancelled"
		case CodeExitFailure:
			reason = "failed"
		}
		res.Comparison = &Comparison{
			State: "unavailable", ReasonCode: reason,
			BeforeSessionID: restored.SessionID, AfterSessionID: res.SessionID,
		}
	} else {
		res.Comparison = DecodeComparison(raw, restored.SessionID, res.SessionID, *res, req.Profile.SecretRef)
	}
	// Retain this session for the next repair round. A failed retention
	// never changes the review, but it is logged so a broken scope is not
	// silently invisible.
	if err := req.History.Retain(req.Scope, inv.ocrHomeDir, inv.root, res.SessionID); err != nil {
		slog.Default().Warn("ocr: retain history session failed", "code", CodeOf(err), "err", err)
	}
}

// runComparison invokes `ocr session compare --json` in the same isolated
// environment the review ran in, bounded in time and output.
func runComparison(parent context.Context, inv *invocation, before, after string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(parent, comparisonTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, filepath.Clean(inv.argv[0]),
		"session", "compare", "--json", "--repo", inv.root, before, after)
	cmd.Dir = inv.root
	cmd.Env = inv.env
	configureProcessGroup(cmd)
	stdout := &limitedBuffer{limit: MaxStdoutBytes}
	stderr := &limitedBuffer{limit: MaxStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if stdout.overflow {
		killProcessGroup(cmd)
		return nil, errorWith(CodeOutputLimit)
	}
	if parent.Err() != nil {
		killProcessGroup(cmd)
		return nil, errorWith(CodeCancelled)
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		killProcessGroup(cmd)
		return nil, errorWith(CodeTimeout)
	}
	if err != nil {
		return nil, errorWith(CodeExitFailure)
	}
	return stdout.buf, nil
}

func runInvocation(parent context.Context, inv *invocation, deadline time.Duration, stdoutLimit, stderrLimit int) invocationOutcome {
	runCtx, cancel := context.WithTimeout(parent, deadline)
	defer cancel()

	cmd := exec.Command(inv.argv[0], inv.argv[1:]...)
	cmd.Dir = inv.root
	cmd.Env = inv.env
	configureProcessGroup(cmd)

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return invocationOutcome{code: CodeSetupFailed}
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return invocationOutcome{code: CodeSetupFailed}
	}
	if err := cmd.Start(); err != nil {
		return invocationOutcome{code: CodeSetupFailed}
	}

	var overflow atomic.Bool
	var overflowOnce sync.Once
	overflowCh := make(chan struct{}, 1)
	triggerOverflow := func() {
		overflow.Store(true)
		overflowOnce.Do(func() { overflowCh <- struct{}{} })
	}

	var stdoutBuf, stderrBuf []byte
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		stdoutBuf = drainStream(stdoutPipe, stdoutLimit, triggerOverflow)
	}()
	go func() {
		defer wg.Done()
		stderrBuf = drainStream(stderrPipe, stderrLimit, triggerOverflow)
	}()

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	var killed Code
	var waitErr error
loop:
	for {
		select {
		case waitErr = <-waitCh:
			break loop
		case <-runCtx.Done():
			if parent.Err() != nil {
				killed = CodeCancelled
			} else {
				killed = CodeTimeout
			}
			killProcessGroup(cmd)
			waitErr = <-waitCh
			break loop
		case <-overflowCh:
			killed = CodeOutputLimit
			killProcessGroup(cmd)
			waitErr = <-waitCh
			break loop
		}
	}
	wg.Wait()

	if killed == CodeNone && overflow.Load() {
		killed = CodeOutputLimit
	}
	if killed != CodeNone {
		// Ensure no descendant survives a late overflow or cancellation.
		killProcessGroup(cmd)
		return invocationOutcome{
			stdout: stdoutBuf,
			stderr: []byte(sanitizeBound(string(stderrBuf), stderrLimit)),
			code:   killed,
		}
	}

	exitCode := 0
	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			return invocationOutcome{code: CodeExitFailure}
		}
	}
	return invocationOutcome{
		stdout:   stdoutBuf,
		stderr:   []byte(sanitizeBound(string(stderrBuf), stderrLimit)),
		exitCode: exitCode,
	}
}

// drainStream reads r to EOF, keeping at most limit bytes and invoking
// overflow (once) when the stream exceeds the cap. It keeps draining after the
// cap so the child never blocks on a full pipe while it is being terminated.
func drainStream(r io.Reader, limit int, overflow func()) []byte {
	var out []byte
	buf := make([]byte, 32*1024)
	over := false
	for {
		n, err := r.Read(buf)
		if n > 0 && !over {
			if len(out)+n > limit {
				if rem := limit - len(out); rem > 0 {
					out = append(out, buf[:rem]...)
				}
				over = true
				overflow()
			} else {
				out = append(out, buf[:n]...)
			}
		}
		if err != nil {
			return out
		}
	}
}

// verifyCheckout confirms the checkout is clean, HEAD is exactly req.Head, the
// base commit exists and the computed merge base matches req.MergeBase when
// supplied. It returns the resolved merge base.
func verifyCheckout(ctx context.Context, inv *invocation, req Request) (string, error) {
	status, err := runGitIsolated(ctx, inv, req.Root, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return "", errorWith(CodeSetupFailed)
	}
	if strings.TrimSpace(status) != "" {
		return "", errorWith(CodeDirtyCheckout)
	}
	head, err := runGitIsolated(ctx, inv, req.Root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", errorWith(CodeWrongHead)
	}
	if strings.TrimSpace(head) != req.Head {
		return "", errorWith(CodeWrongHead)
	}
	if _, err := runGitIsolated(ctx, inv, req.Root, "cat-file", "-e", req.Base+"^{commit}"); err != nil {
		return "", errorWith(CodeWrongHead)
	}
	mb, err := runGitIsolated(ctx, inv, req.Root, "merge-base", req.Base, req.Head)
	if err != nil {
		return "", errorWith(CodeIdentityMismatch)
	}
	mb = strings.TrimSpace(mb)
	if !isCommitSHA(mb) {
		return "", errorWith(CodeIdentityMismatch)
	}
	if req.MergeBase != "" && mb != req.MergeBase {
		return "", errorWith(CodeIdentityMismatch)
	}
	return mb, nil
}

func runGitIsolated(ctx context.Context, inv *invocation, dir string, args ...string) (string, error) {
	full := append([]string{"-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = dir
	cmd.Env = inv.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", err
	}
	return string(out), nil
}
