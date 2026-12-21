package session

import (
	"encoding/json"
	"strings"

	"marshal/internal/tools/registry"
)

// verificationLabel returns a safe label identifying a verification-shaped
// command call, or "" when the call is not one. The label never carries shell
// arguments: a reflection outcome may send it, and the audit's summary (which
// can carry the command line) must not be sent.
func verificationLabel(event registry.AuditEvent) string {
	switch event.ToolName {
	case "test.run":
		return "test.run"
	case "shell.run":
		var args struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal(event.Args, &args); err != nil {
			return ""
		}
		return testRunnerLabel(args.Command)
	}
	return ""
}

// testRunnerLabel recognises a command that runs a test suite and returns its
// runner name without arguments.
func testRunnerLabel(command string) string {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return ""
	}
	// Drop leading environment assignments or an env wrapper.
	for len(fields) > 1 && (strings.Contains(fields[0], "=") || fields[0] == "env") {
		fields = fields[1:]
	}
	if len(fields) >= 2 {
		switch {
		case fields[0] == "go" && fields[1] == "test":
			return "go test"
		case (fields[0] == "cargo" || fields[0] == "npm" || fields[0] == "yarn" || fields[0] == "pnpm" || fields[0] == "make" || fields[0] == "dotnet" || fields[0] == "mvn" || fields[0] == "gradle") && fields[1] == "test":
			return fields[0] + " test"
		case (fields[0] == "npm" || fields[0] == "yarn" || fields[0] == "pnpm") && fields[1] == "run" && len(fields) >= 3 && fields[2] == "test":
			return fields[0] + " test"
		case (fields[0] == "gradlew" || strings.HasSuffix(fields[0], "/gradlew") || fields[0] == "gradlew.bat") && fields[1] == "test":
			return "gradle test"
		}
	}
	switch fields[0] {
	case "pytest", "py.test", "bats", "ctest", "rspec", "jest", "vitest", "tox":
		return fields[0]
	}
	// A test script (scripts/test.sh, ./test.sh) is a test runner too.
	base := fields[0]
	if idx := strings.LastIndexByte(base, '/'); idx >= 0 {
		base = base[idx+1:]
	}
	if strings.HasPrefix(base, "test") && strings.HasSuffix(base, ".sh") {
		return "test script"
	}
	return ""
}
