// Package acpchildtest runs the `marshal acp` child role from a test binary, so
// a harness can stand in for the program a bridge starts without building one.
// Only tests import it.
//
// A bridge starts a host agent or a project child three ways: `acp` over stdio,
// `acp --viewers unix://<socket>` over stdio with a viewer socket beside it, and
// — since fast restart R1 — `acp --listen unix://<socket>` with or without
// `--viewers`. It also names the identity token and, for a container, the viewer
// socket in the environment. Parse and Serve mirror cmd/marshal's dispatch for
// all of them, in one place, so a harness never has to relearn the argument
// shape when the transport changes: the CI run that failed on `--listen` was
// three copies of that dispatch, none of which had heard of the new flag.
package acpchildtest

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"marshal/internal/acp"
)

// Child is the role one set of arguments names.
type Child struct {
	// Listen is the `--listen` address, empty for a stdio child.
	Listen string
	// Viewers is the `--viewers` address, empty when the child serves no
	// viewer socket.
	Viewers string
	// OrphanAfter is `--orphan-after`: how long a listening child with no
	// connection and no work lives on. Zero never ends it.
	OrphanAfter time.Duration
	// Token is the identity token the bridge named in the environment. It is
	// empty for a stdio child, which nothing reattaches to.
	Token string
}

// Listening reports whether the child serves its ACP on a socket rather than
// over stdio.
func (c Child) Listening() bool { return c.Listen != "" }

// Parse reads the arguments a bridge hands its child — the whole invocation,
// `acp` included — and the two variables that go with them.
//
// Both variables are read and removed here, exactly as cmd/marshal does, before
// any runner starts: nothing the agent spawns may inherit the secret a reattach
// is checked against, or another agent's viewer socket.
func Parse(args []string) (Child, error) {
	var c Child
	if len(args) == 0 || args[0] != "acp" {
		return Child{}, fmt.Errorf("acpchildtest: the child expects an `acp` invocation, got %q", args)
	}
	args = args[1:]

	// Decision 3: the bridge names a container's viewer socket in the
	// environment rather than a flag, so a marshal that predates this still
	// starts.
	envViewers := os.Getenv(acp.ViewersEnv)
	if envViewers != "" {
		_ = os.Unsetenv(acp.ViewersEnv)
	}
	// The identity token is the same shape (fast restart, R1).
	c.Token = os.Getenv(acp.AgentTokenEnv)
	if c.Token != "" {
		_ = os.Unsetenv(acp.AgentTokenEnv)
	}

	seenViewers := false
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		if !inline {
			if i+1 >= len(args) {
				continue
			}
			value = args[i+1]
			i++
		}
		switch name {
		case "--listen":
			if c.Listen != "" {
				return Child{}, fmt.Errorf("marshal acp: --listen given more than once")
			}
			c.Listen = value
		case "--viewers":
			if seenViewers {
				return Child{}, fmt.Errorf("marshal acp: --viewers given more than once")
			}
			if value == "" {
				return Child{}, fmt.Errorf("marshal acp: --viewers requires a unix:// address")
			}
			seenViewers = true
			c.Viewers = value
		case "--orphan-after":
			d, err := time.ParseDuration(value)
			if err != nil {
				return Child{}, fmt.Errorf("marshal acp: --orphan-after: %w", err)
			}
			if d < 0 {
				return Child{}, fmt.Errorf("marshal acp: --orphan-after takes a non-negative duration")
			}
			c.OrphanAfter = d
		default:
			// Not one of ours: step back, so the next argument is read as a
			// flag of its own rather than as this one's value.
			i--
			continue
		}
	}
	// An explicit --viewers wins over the variable; the variable is only
	// consulted when --listen is given and --viewers is not.
	if c.Listen != "" && c.Viewers == "" {
		c.Viewers = envViewers
	}
	return c, nil
}

// Serve serves the role c names: the socket-served agent when Listen is set,
// and otherwise the stdio child. options carries the token and the orphan
// window to a listening agent.
func (c Child) Serve(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error {
	options := acp.ListenOptions{Token: c.Token, OrphanAfter: c.OrphanAfter}
	if !c.Listening() {
		// --viewers alone ignores the variable: stdio, with or without a
		// viewer socket of its own.
		if c.Viewers == "" {
			return acp.Run(ctx, stdin, stdout, stderr)
		}
		path, err := unixViewerPath(c.Viewers, "--viewers")
		if err != nil {
			return err
		}
		return acp.RunWithViewers(ctx, stdin, stdout, stderr, path)
	}
	network, addr, err := acp.ParseListenAddr(c.Listen)
	if err != nil {
		return err
	}
	if c.Viewers == "" {
		return acp.ListenAndServeWithOptions(ctx, network, addr, options, stderr)
	}
	path, err := unixViewerPath(c.Viewers, "--viewers")
	if err != nil {
		return err
	}
	return acp.ListenAndServeWithViewersOptions(ctx, network, addr, path, options, stderr)
}

// unixViewerPath is a viewer specification's path, refusing anything but a unix
// socket: a viewer socket is a local file, never a port.
func unixViewerPath(spec, source string) (string, error) {
	network, path, err := acp.ParseListenAddr(spec)
	if err != nil {
		return "", err
	}
	if network != "unix" {
		return "", fmt.Errorf("marshal acp: %s takes a unix socket, got %s://", source, network)
	}
	return path, nil
}
