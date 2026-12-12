package main

// The durable-restart rehearsal needs real processes: `marshal acp --viewers`
// project children, and the stable launcher a committed activation is handed
// to. This repository builds neither of those as a stand-in in this package,
// so the fixture copies this test binary and dispatches on argv, exactly as
// main_test.go already does for the webbridge role (TestMain). An init runs
// before TestMain, so a copy invoked for one of these roles never reaches the
// test framework.
//
// Every role is gated on an environment variable the fixture sets on the
// processes it starts, so no ordinary `go test` run of this package is
// affected.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"marshal/internal/acp"
	"marshal/internal/daemon"
)

// e2eChildEnv marks a process the durable-restart fixture started. It selects
// the argv dispatch below; the fixture sets it on the daemon it starts, and
// everything that daemon spawns inherits it.
const e2eChildEnv = "MARSHAL_DRAIN_E2E_CHILD"

func init() {
	if os.Getenv(e2eChildEnv) != "1" || len(os.Args) < 2 {
		return
	}
	switch os.Args[1] {
	case "acp":
		runE2EACPChild(os.Args[2:])
	case "daemon":
		if len(os.Args) > 2 && os.Args[2] == daemon.LaunchGenerationCommand {
			runE2ELaunchGeneration(os.Args[2:])
		}
	case "--version":
		// The build check (`checkNewBuild`) runs the marshal binary with
		// --version before it restarts a child on it.
		fmt.Println("marshal drain-e2e")
		os.Exit(0)
	}
}

// runE2EACPChild serves the marshal child roles: `acp --viewers unix://PATH`
// for a project, a bare `acp` for the bridge's control agent, and — since fast
// restart R1 — `acp --listen unix://PATH` with or without a viewer socket, which
// is how a host agent and a project child are run by default.
func runE2EACPChild(args []string) {
	ctx := context.Background()
	listenSpec, viewerSpec, orphanAfter := e2eACPFlags(args)
	// The identity token arrives in the environment and is read once, exactly
	// as cmd/marshal does, so nothing the agent spawns inherits it.
	token := os.Getenv(acp.AgentTokenEnv)
	if token != "" {
		_ = os.Unsetenv(acp.AgentTokenEnv)
	}
	options := acp.ListenOptions{Token: token, OrphanAfter: orphanAfter}

	var err error
	switch {
	case listenSpec != "":
		network, addr, aerr := acp.ParseListenAddr(listenSpec)
		if aerr != nil {
			fmt.Fprintf(os.Stderr, "marshal acp: %v\n", aerr)
			os.Exit(2)
		}
		if viewerSpec == "" {
			err = acp.ListenAndServeWithOptions(ctx, network, addr, options, os.Stderr)
			break
		}
		viewerNetwork, viewerPath, aerr := acp.ParseListenAddr(viewerSpec)
		if aerr != nil || viewerNetwork != "unix" {
			fmt.Fprintf(os.Stderr, "marshal acp: --viewers takes a unix socket, got %s://\n", viewerNetwork)
			os.Exit(2)
		}
		err = acp.ListenAndServeWithViewersOptions(ctx, network, addr, viewerPath, options, os.Stderr)
	case len(args) == 0:
		err = acp.Run(ctx, os.Stdin, os.Stdout, os.Stderr)
	case viewerSpec != "":
		network, path, aerr := acp.ParseListenAddr(viewerSpec)
		if aerr != nil {
			fmt.Fprintf(os.Stderr, "marshal acp: %v\n", aerr)
			os.Exit(2)
		}
		if network != "unix" {
			fmt.Fprintf(os.Stderr, "marshal acp: --viewers takes a unix socket, got %s://\n", network)
			os.Exit(2)
		}
		err = acp.RunWithViewers(ctx, os.Stdin, os.Stdout, os.Stderr, path)
	default:
		fmt.Fprintf(os.Stderr, "marshal acp: unexpected arguments %q\n", args)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "marshal acp: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// e2eACPFlags reads the three flags a spawned child can carry: --listen and
// --viewers in either spelling, and --orphan-after.
func e2eACPFlags(args []string) (listenSpec, viewerSpec string, orphanAfter time.Duration) {
	for i := 0; i < len(args); i++ {
		name, value, hasValue := strings.Cut(args[i], "=")
		if !hasValue {
			name = args[i]
			if i+1 >= len(args) {
				continue
			}
			value = args[i+1]
			i++
		}
		switch name {
		case "--listen":
			listenSpec = value
		case "--viewers":
			viewerSpec = value
		case "--orphan-after":
			if d, err := time.ParseDuration(value); err == nil {
				orphanAfter = d
			}
		default:
			// Not one of ours: step back so the next iteration reads it as a
			// flag of its own rather than as this one's value.
			i--
		}
	}
	return listenSpec, viewerSpec, orphanAfter
}

// runE2ELaunchGeneration is the instance's stable launch entry point: it
// decides which verified pair runs, consumes the one launch attempt, and
// execs the candidate. It is daemon.RunGenerationLaunch, the same body
// `marshal daemon launch-generation` runs.
func runE2ELaunchGeneration(args []string) {
	entry, err := daemon.ParseLaunchGeneration(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "launch-generation: %v\n", err)
		os.Exit(1)
	}
	if err := daemon.RunGenerationLaunch(entry, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "launch-generation: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}
