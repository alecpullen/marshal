package agentregistry

import (
	"os"
	"path"
	"regexp"
	"runtime"
	"strings"

	"marshal/internal/extagent"
)

// claudeACP is the registry's id for Anthropic's adapter. D8 rules it out: its
// release carries a copy of the Claude CLI beside the adapter, and Marshal runs
// the copy the user installed and signed in to.
const claudeACP = "claude-acp"

// Platforms is this machine's platform names, best first: on Linux the musl or
// the glibc name, and never both.
func Platforms() []string {
	return platforms(runtime.GOOS, runtime.GOARCH, fileExists)
}

// platforms is Platforms with the machine named and the file checks given, so a
// test can describe a musl Linux on a glibc one without one existing.
//
// The names are the registry's: "linux-<arch>" on Linux, with "-musl" appended
// on a musl system, and "darwin-<arch>" on macOS. A Linux is musl when its musl
// loader is there and no glibc loader is; a machine that carries both boots the
// glibc one, and is offered the glibc build alone, because offering a binary
// this machine cannot start is worse than offering none.
func platforms(goos, goarch string, exists func(string) bool) []string {
	arch := registryArch(goarch)
	switch goos {
	case "linux":
		name := "linux-" + arch
		if exists(muslLoader(arch)) && !hasGLIBCLoader(exists) {
			return []string{name + "-musl"}
		}
		return []string{name}
	case "darwin":
		return []string{"darwin-" + arch}
	}
	// Neither is a platform the daemon runs on (Windows is a non-goal); the
	// name is still one a registry could publish, so an entry built for it is
	// read rather than silently refused.
	return []string{goos + "-" + goarch}
}

// fileExists is the file check Platforms is given: it cares only whether
// something is there.
func fileExists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// muslLoader is where a musl system keeps its loader.
func muslLoader(arch string) string {
	return "/lib/ld-musl-" + arch + ".so.1"
}

// glibcLoaders are the names a glibc loader has. Only "ld-linux-*" counts: the
// "/lib*/ld-linux-*.so.*" the rule names. The list is the arches the registry
// publishes plus the other Linux architectures Go builds for, so a musl machine
// beside a glibc loader is never mistaken for a musl one.
var glibcLoaders = []string{
	"ld-linux.so.2",               // 386
	"ld-linux-x86-64.so.2",        // amd64
	"ld-linux-aarch64.so.1",       // arm64
	"ld-linux-armhf.so.3",         // arm
	"ld-linux-riscv64-lp64d.so.1", // riscv64
	"ld-linux-riscv64-lp64.so.1",  // riscv64, soft-float float ABI
}

// loaderDirs are what the "/lib*" of the rule names: the directories a root
// loader is found in.
var loaderDirs = []string{"/lib", "/lib64"}

// hasGLIBCLoader reports whether any "/lib*" directory holds a glibc loader.
func hasGLIBCLoader(exists func(string) bool) bool {
	for _, dir := range loaderDirs {
		for _, name := range glibcLoaders {
			if exists(path.Join(dir, name)) {
				return true
			}
		}
	}
	return false
}

// registryArch is a Go architecture as the registry spells it.
func registryArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	}
	return goarch
}

// Availability is whether an entry can be installed here, and why not.
type Availability string

const (
	Installable   Availability = "installable"
	NoBuild       Availability = "no_build"        // none for this machine
	NoChecksum    Availability = "no_checksum"     //
	ByHand        Availability = "by_hand"         // npx or uvx only
	SignsInItself Availability = "signs_in_itself" // D8
)

// Available answers the target to install, when there is one.
//
// An entry that signs in with a program of its own is never installed, whatever
// it publishes (D8). Otherwise the first platform of platforms with a target
// that carries a checksum answers; a checksum-less target is remembered and
// looked past, so a later platform's build is still installable. With no target
// at all, an npx or uvx package is listed as something to run by hand, and
// everything else has no build for this machine.
func Available(e Entry, platforms []string) (Target, Availability) {
	if signsInItself(e) {
		return Target{}, SignsInItself
	}
	var unchecked Target
	haveUnchecked := false
	for _, p := range platforms {
		t, ok := e.Binary[p]
		if !ok {
			continue
		}
		if t.SHA256 != "" {
			return t, Installable
		}
		if !haveUnchecked {
			unchecked, haveUnchecked = t, true
		}
	}
	if haveUnchecked {
		return unchecked, NoChecksum
	}
	if e.Npx != nil || e.Uvx != nil {
		return Target{}, ByHand
	}
	return Target{}, NoBuild
}

// signsInItself reports whether an entry is Claude's, or carries a program an
// OwnSignIn catalog entry signs in with by itself. The second rule is checked
// on what the entry would run, not on its name: a renamed release that carries
// claude is still one (D8).
func signsInItself(e Entry) bool {
	if e.ID == claudeACP {
		return true
	}
	own := ownSignInNames()
	for _, t := range e.Binary {
		if own[commandBase(t.Cmd)] {
			return true
		}
	}
	return false
}

// ownSignInNames is the base name of every command and program an agent that
// signs in with the user's own program runs.
func ownSignInNames() map[string]bool {
	names := make(map[string]bool)
	for _, k := range extagent.Catalog() {
		if !k.OwnSignIn {
			continue
		}
		if k.Command != "" {
			names[path.Base(k.Command)] = true
		}
		if k.Program != "" {
			names[path.Base(k.Program)] = true
		}
	}
	return names
}

// commandBase is a target command's file name. The parser refuses a backslash,
// and replacing it anyway keeps a command from hiding behind one.
func commandBase(cmd string) string {
	return path.Base(strings.ReplaceAll(cmd, "\\", "/"))
}

// packageName is a name a package manager is given: plain, with nothing a shell
// would read as anything but itself.
var packageName = regexp.MustCompile(`^[@A-Za-z0-9._/=:+-]+$`)

// ByHandCommand is what a person runs to install an entry Marshal will not, or
// "" when Marshal cannot say it safely. It is text to show and copy: Marshal
// never runs it, and never has.
func ByHandCommand(e Entry) string {
	switch {
	case e.Npx != nil:
		if !packageName.MatchString(e.Npx.Name) {
			return ""
		}
		return "npm install -g " + e.Npx.Name
	case e.Uvx != nil:
		if !packageName.MatchString(e.Uvx.Name) {
			return ""
		}
		return "uv tool install " + e.Uvx.Name
	}
	return ""
}
