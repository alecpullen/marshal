package bridge

// worker_env.go owns the environment a host adds to its factory workers'
// host processes (factory-shared-build-cache). A host that sets
// GOFLAGS=-trimpath lets every worker build in the shared Go build cache
// instead of a copy keyed by its own checkout, while a project that does not
// want it turned on keeps it off until the host says so (D1, D2).

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// workerEnvName is what an environment variable name may be: a letter or an
// underscore, then letters, digits or underscores. A name outside it cannot be
// handed to a child process at all.
var workerEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// workerEnvOwnedExact and workerEnvOwnedPrefixes are the names the factory
// owns: its temp roots, the process basics, and its own namespaces. A host
// that set one of them would collide with what the factory puts in a child's
// environment or steer a command the host runs (D3).
var workerEnvOwnedExact = []string{"TMPDIR", "GOTMPDIR", "HOME", "PATH"}

var workerEnvOwnedPrefixes = []string{"MARSHAL_", "WEBBRIDGE_"}

// factoryValidateWorkerEnv refuses a name that is not a plain variable name,
// a name the factory owns, and a value with a line break or a NUL. Names are
// checked in sorted order, so the same document always gives the same error.
func factoryValidateWorkerEnv(env map[string]string) error {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !workerEnvName.MatchString(name) {
			return fmt.Errorf("host settings worker env name %q is not a variable name", name)
		}
		if workerEnvOwned(name) {
			return fmt.Errorf("host settings worker env %q is set by the factory", name)
		}
		if strings.ContainsAny(env[name], "\r\n\x00") {
			return fmt.Errorf("host settings worker env %q has a line break in its value", name)
		}
	}
	return nil
}

// workerEnvOwned reports whether the factory owns name.
func workerEnvOwned(name string) bool {
	for _, owned := range workerEnvOwnedExact {
		if name == owned {
			return true
		}
	}
	for _, prefix := range workerEnvOwnedPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
