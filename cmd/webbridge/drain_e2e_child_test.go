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

	"marshal/internal/acp/acpchildtest"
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
//
// The dispatch is acpchildtest's, the same one test/daemon and
// test/factorysubagents use, so all three stand-ins for `marshal acp` accept one
// argument shape.
func runE2EACPChild(args []string) {
	child, err := acpchildtest.Parse(append([]string{"acp"}, args...))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(2)
	}
	if err := child.Serve(context.Background(), os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "marshal acp: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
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
