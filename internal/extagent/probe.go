package extagent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
)

// probeBounds is what a test of an agent may take: the whole call, and the
// cleanup that follows it. They are variables only so that a test can shorten
// them — a probe a person asks for uses these; nothing else changes them.
var probeBounds = struct {
	Total   time.Duration
	Cleanup time.Duration
}{
	Total:   45 * time.Second,
	Cleanup: 5 * time.Second,
}

// ProbeResult is what a test of an agent found. Error is the agent's own
// failure, in its words; a probe that could not be made returns a Go error.
type ProbeResult struct {
	Name        string
	Version     string
	ProgramPath string
	LoadSession bool
	Modes       []Mode
	NeedsSignIn bool
	// MissingEnv are the env_pass names not set where the test ran.
	MissingEnv []string
	// Options are the agent options it offered (O6), without current values.
	Options []acpwire.AgentOption
	Error   string
}

// Mode is one mode an agent offers, as it names it.
type Mode struct{ ID, Name string }

// Probe starts cfg's agent in a temporary directory, opens a session, and
// throws it away. It sends no prompt.
//
// A failure of the agent is the result's Error, in the agent's words, and a
// nil Go error: an install that cannot start, a session that cannot be opened,
// an agent that wants its user to sign in first. A Go error is the probe
// itself: a temporary directory that cannot be made, or a caller that ended
// the call.
func Probe(ctx context.Context, name string, cfg config.ExternalAgentConfig, secrets []string, dial Dial) (ProbeResult, error) {
	title := cfg.Title(name)
	result := ProbeResult{MissingEnv: missingEnv(cfg)}

	program, err := ResolveProgram(cfg, title)
	if err != nil {
		result.Error = err.Error()
		return result, nil
	}
	result.ProgramPath = program

	dir, err := os.MkdirTemp("", "marshal-probe-")
	if err != nil {
		return ProbeResult{}, fmt.Errorf("external agent probe: %w", err)
	}
	// The directory goes whatever happens: a probe leaves nothing behind.
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			slog.Default().Warn("extagent: a probe left its directory behind",
				"agent", title, "dir", dir, "error", err)
		}
	}()

	// A caller's own end is the caller's to know about, and the probe's bound
	// is the probe's to report.
	parent := ctx
	ctx, cancel := context.WithTimeout(parent, probeBounds.Total)
	defer cancel()

	spec, specErr := probeSpec(name, title, cfg, program, secrets)
	if specErr != nil {
		result.Error = specErr.Error()
		return result, nil
	}
	transport, stderrOf, err := dial(ctx, spec, dir)
	if err != nil {
		if parentErr := parent.Err(); parentErr != nil {
			return result, parentErr
		}
		result.Error = probeFailure(ctx, title, err, nil)
		return result, nil
	}

	c := newConn(transport, title, connHandlers{})

	// Afterwards, always: the session is deleted when the agent offers that,
	// closed when that is all it has, the connection ends and the directory
	// goes. It runs on a context of its own — the probe's bound is spent by
	// the time it runs — and a failure to clean up is logged, never returned.
	var (
		init      initializeResult
		sessionID string
	)
	defer func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.WithoutCancel(ctx), probeBounds.Cleanup)
		defer cancelCleanup()
		if sessionID != "" {
			if err := endSession(cleanupCtx, c, init, sessionID); err != nil {
				slog.Default().Warn("extagent: a probe could not clean up after itself",
					"agent", title, "session", sessionID, "error", err)
			}
		}
		_ = c.close()
	}()

	init, err = c.initialize(ctx)
	if err != nil {
		if parentErr := parent.Err(); parentErr != nil {
			return result, parentErr
		}
		result.Error = probeFailure(ctx, title, err, stderrOf)
		if errors.Is(err, ErrSignIn) {
			result.NeedsSignIn = true
			result.Error = signInWords(err)
		}
		return result, nil
	}
	result.Name = init.AgentInfo.Name
	result.Version = init.AgentInfo.Version
	result.LoadSession = init.AgentCapabilities.LoadSession

	session, err := c.newSession(ctx, dir, nil, nil, "")
	if err != nil {
		if parentErr := parent.Err(); parentErr != nil {
			return result, parentErr
		}
		result.Error = probeFailure(ctx, title, err, stderrOf)
		if errors.Is(err, ErrSignIn) {
			result.NeedsSignIn = true
			result.Error = signInWords(err)
		}
		return result, nil
	}
	sessionID = session.SessionID

	set := modesOf(session)
	result.Modes = make([]Mode, 0, len(set.Modes))
	for _, mode := range set.Modes {
		result.Modes = append(result.Modes, Mode{ID: mode.ID, Name: mode.Name})
	}
	result.Options = withoutCurrents(optionsOf(session.ConfigOptions))

	return result, nil
}

// probeSpec is the program a probe starts: the environment the config gives
// the agent, then the secrets the probe was handed, then — last, as the engine
// puts it — the variable that hands the agent's own program its path.
func probeSpec(name, title string, cfg config.ExternalAgentConfig, program string, secrets []string) (Spec, error) {
	if err := PrepareFolder(cfg); err != nil {
		return Spec{}, fmt.Errorf("%s could not start: %v", title, err)
	}
	env := Environment(cfg, os.LookupEnv)
	env = append(env, secrets...)
	if cfg.Program != "" {
		env = append(env, cfg.ProgramEnv+"="+program)
	}
	args := append([]string(nil), cfg.Args...)
	args = append(args, folderArgs(cfg)...)
	return Spec{Name: name, Title: title, Command: cfg.Command, Args: args, Env: env}, nil
}

// missingEnv lists the env_pass variables this process does not set. A probe
// runs in the daemon's control agent, whose environment is not a project's, so
// this is what the user has to supply before the agent will work.
func missingEnv(cfg config.ExternalAgentConfig) []string {
	var missing []string
	for _, name := range cfg.EnvPass {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := os.LookupEnv(name); !ok {
			missing = append(missing, name)
		}
	}
	return missing
}

// endSession is how a probe throws a session away: the agent's own
// session/delete when it advertises one, session/close when that is all it
// has, and nothing when it offers neither.
func endSession(ctx context.Context, c *conn, init initializeResult, id string) error {
	caps := init.AgentCapabilities.SessionCapabilities
	switch {
	case caps.Delete != nil:
		return c.deleteSession(ctx, id)
	case caps.Close != nil:
		return c.closeSession(ctx, id)
	}
	return nil
}

// probeFailure is how a failed call is reported: the probe's own bound in the
// probe's words, and otherwise the agent's, ending with the last line the
// program wrote to its stderr when it wrote one.
func probeFailure(ctx context.Context, title string, err error, stderr func() string) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("%s did not answer within %s", title, secondsText(probeBounds.Total))
	}

	message := err.Error()
	if line := lastStderrLine(stderr); line != "" {
		message += ": " + line
	}
	return message
}

// secondsText is a duration as the sentence a user reads gives it: "45
// seconds", and "0.1 seconds" for a test's short bound.
func secondsText(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64) + " seconds"
}

// signInWords is the agent's own sentence from a sign-in failure: what it
// said, without the advice the connection wraps around it.
func signInWords(err error) string {
	var signIn *signInError
	if errors.As(err, &signIn) {
		return signIn.message
	}
	return err.Error()
}
