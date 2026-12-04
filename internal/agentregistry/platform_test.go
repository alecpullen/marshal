package agentregistry

import (
	"strings"
	"testing"
)

// here is the platform a test presents to Available: this machine's, as a
// fixture, so a row does not depend on where the test runs.
var here = []string{"linux-x86_64"}

// aTarget is one build of the fixture agent: an archive, the command inside it,
// and a checksum. A test empties the checksum to make a build Marshal cannot
// check.
func aTarget(sha string) Target {
	return Target{
		Archive: "https://example.com/goose-linux-x86_64.tar.gz",
		Cmd:     "goose",
		Args:    []string{"acp"},
		SHA256:  sha,
	}
}

func aChecksum() string { return strings.Repeat("a", 64) }

// entryWith is an entry whose only build is one target, for here.
func entryWith(t Target) Entry {
	return Entry{
		ID:      "goose",
		Name:    "Goose",
		Version: "1.2.0",
		Binary:  map[string]Target{"linux-x86_64": t},
	}
}

// TestEachAvailability is one row for each answer Available gives, and for the
// target it answers with.
func TestEachAvailability(t *testing.T) {
	tests := []struct {
		name      string
		entry     Entry
		platforms []string // defaults to here
		want      Availability
		archive   string // the target answered with, when there is one
	}{
		{
			name:    "a build with a checksum is installed",
			entry:   entryWith(aTarget(aChecksum())),
			want:    Installable,
			archive: "https://example.com/goose-linux-x86_64.tar.gz",
		},
		{
			name:  "a build with no checksum is listed, not installed",
			entry: entryWith(aTarget("")),
			want:  NoChecksum,
			// the target is still answered, so the sheet can say where it is
			archive: "https://example.com/goose-linux-x86_64.tar.gz",
		},
		{
			name: "a later platform's checked build is installed",
			entry: Entry{
				ID: "goose", Name: "Goose", Version: "1.2.0",
				Binary: map[string]Target{
					"linux-x86_64":      aTarget(""),
					"linux-x86_64-musl": aTarget(aChecksum()),
					"linux-aarch64":     aTarget(aChecksum()),
				},
			},
			platforms: []string{"linux-x86_64", "linux-x86_64-musl"},
			want:      Installable,
			archive:   "https://example.com/goose-linux-x86_64.tar.gz",
		},
		{
			name: "no build for this machine",
			entry: Entry{
				ID: "goose", Name: "Goose", Version: "1.2.0",
				Binary: map[string]Target{"darwin-aarch64": aTarget(aChecksum())},
			},
			want: NoBuild,
		},
		{
			name:  "an npx package is run by hand",
			entry: Entry{ID: "goose", Name: "Goose", Version: "1.2.0", Npx: &Package{Name: "@block/goose"}},
			want:  ByHand,
		},
		{
			name:  "a uvx package is run by hand",
			entry: Entry{ID: "goose", Name: "Goose", Version: "1.2.0", Uvx: &Package{Name: "goose-agent"}},
			want:  ByHand,
		},
		{
			name:    "claude signs in with its own program",
			entry:   entryWith(aTarget(aChecksum())),
			want:    Installable, // replaced below: the id is what rules this row out
			archive: "https://example.com/goose-linux-x86_64.tar.gz",
		},
	}
	tests[len(tests)-1].entry.ID = claudeACP
	tests[len(tests)-1].want = SignsInItself
	tests[len(tests)-1].archive = ""

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			platforms := tc.platforms
			if platforms == nil {
				platforms = here
			}
			got, avail := Available(tc.entry, platforms)
			if avail != tc.want {
				t.Fatalf("Available(%s) = %s, want %s", tc.entry.ID, avail, tc.want)
			}
			if got.Archive != tc.archive {
				t.Fatalf("Available(%s) target = %+v, want archive %q", tc.entry.ID, got, tc.archive)
			}
		})
	}

	// The by-hand answer is text, and it is what the package is called.
	if got := ByHandCommand(Entry{Npx: &Package{Name: "@block/goose"}}); got != "npm install -g @block/goose" {
		t.Fatalf("ByHandCommand(npx) = %q", got)
	}
	if got := ByHandCommand(Entry{Uvx: &Package{Name: "goose-agent"}}); got != "uv tool install goose-agent" {
		t.Fatalf("ByHandCommand(uvx) = %q", got)
	}
	if got := ByHandCommand(entryWith(aTarget(aChecksum()))); got != "" {
		t.Fatalf("ByHandCommand(binary only) = %q, want none", got)
	}
}

// TestClaudeIsNeverInstallable is D8: the id alone rules the entry out, whatever
// it publishes, and it is never answered a target.
func TestClaudeIsNeverInstallable(t *testing.T) {
	claude := entryWith(aTarget(aChecksum()))
	claude.ID = claudeACP
	claude.Name = "Claude Agent"

	if got, avail := Available(claude, here); avail != SignsInItself {
		t.Fatalf("Available(claude-acp) = %s, want %s", avail, SignsInItself)
	} else if got.Archive != "" {
		t.Fatalf("Available(claude-acp) target = %+v, want none", got)
	}

	// It is no build either: the entry is listed for what it is, not offered.
	bare := Entry{ID: claudeACP, Name: "Claude Agent", Version: "1.2.0"}
	if _, avail := Available(bare, here); avail != SignsInItself {
		t.Fatalf("Available(claude-acp with nothing) = %s, want %s", avail, SignsInItself)
	}
	// Even a package to run by hand is not offered for it.
	pkg := Entry{ID: claudeACP, Name: "Claude Agent", Version: "1.2.0", Npx: &Package{Name: "claude-code-acp"}}
	if _, avail := Available(pkg, here); avail != SignsInItself {
		t.Fatalf("Available(claude-acp npx) = %s, want %s", avail, SignsInItself)
	}
}

// TestARenamedClaudeEntryIsNotInstallable is the second half of D8's rule: the
// check is on what the entry would run, not on the name it publishes under.
func TestARenamedClaudeEntryIsNotInstallable(t *testing.T) {
	tests := []struct {
		name string
		id   string
		cmd  string
	}{
		{"the adapter under another id", "claude-code", "claude-agent-acp"},
		{"the user's program, renamed", "claude-agent", "claude"},
		{"the user's program, in a directory", "claude", "bin/claude"},
		{"an absolute-looking command", "claude-cli", "./nested/vendor/claude"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := entryWith(aTarget(aChecksum()))
			e.ID, e.Name, e.Binary["linux-x86_64"] = tc.id, "An Agent", func() Target {
				t2 := aTarget(aChecksum())
				t2.Cmd = tc.cmd
				return t2
			}()
			if got, avail := Available(e, here); avail != SignsInItself {
				t.Fatalf("Available(%s, cmd %q) = %s, want %s", tc.id, tc.cmd, avail, SignsInItself)
			} else if got.Archive != "" {
				t.Fatalf("Available(%s, cmd %q) target = %+v, want none", tc.id, tc.cmd, got)
			}
		})
	}

	// A command that merely mentions claude is not it.
	e := entryWith(aTarget(aChecksum()))
	e.ID = "claude-notes"
	e.Binary["linux-x86_64"] = Target{
		Archive: "https://example.com/claude-notes.tar.gz",
		Cmd:     "claude-notes-acp",
		SHA256:  aChecksum(),
	}
	if _, avail := Available(e, here); avail != Installable {
		t.Fatalf("Available(an agent named for claude) = %s, want %s", avail, Installable)
	}
}

// TestMuslIsNotOfferedOnGlibc is the platform rule: one name, the glibc one,
// when a glibc loader is there, whatever a musl loader beside it says.
func TestMuslIsNotOfferedOnGlibc(t *testing.T) {
	files := func(names ...string) func(string) bool {
		have := make(map[string]bool, len(names))
		for _, name := range names {
			have[name] = true
		}
		return func(name string) bool { return have[name] }
	}
	tests := []struct {
		name   string
		goos   string
		goarch string
		exist  func(string) bool
		want   []string
	}{
		{
			name: "glibc alone", goos: "linux", goarch: "amd64",
			exist: files("/lib64/ld-linux-x86-64.so.2"),
			want:  []string{"linux-x86_64"},
		},
		{
			name: "musl beside glibc is a glibc machine", goos: "linux", goarch: "amd64",
			exist: files("/lib/ld-musl-x86_64.so.1", "/lib64/ld-linux-x86-64.so.2"),
			want:  []string{"linux-x86_64"},
		},
		{
			name: "a glibc loader in /lib", goos: "linux", goarch: "amd64",
			exist: files("/lib/ld-linux-x86-64.so.2"),
			want:  []string{"linux-x86_64"},
		},
		{
			name: "musl alone", goos: "linux", goarch: "amd64",
			exist: files("/lib/ld-musl-x86_64.so.1"),
			want:  []string{"linux-x86_64-musl"},
		},
		{
			name: "musl on arm64", goos: "linux", goarch: "arm64",
			exist: files("/lib/ld-musl-aarch64.so.1"),
			want:  []string{"linux-aarch64-musl"},
		},
		{
			name: "neither loader is the glibc name", goos: "linux", goarch: "amd64",
			exist: files(),
			want:  []string{"linux-x86_64"},
		},
		{
			name: "macOS arm64 is the registry's aarch64", goos: "darwin", goarch: "arm64",
			exist: files("/lib/ld-musl-x86_64.so.1"),
			want:  []string{"darwin-aarch64"},
		},
		{
			name: "macOS amd64", goos: "darwin", goarch: "amd64",
			exist: files(),
			want:  []string{"darwin-x86_64"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := platforms(tc.goos, tc.goarch, tc.exist)
			if len(got) != len(tc.want) {
				t.Fatalf("platforms(%s, %s) = %v, want %v", tc.goos, tc.goarch, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("platforms(%s, %s) = %v, want %v", tc.goos, tc.goarch, got, tc.want)
				}
			}
		})
	}

	// This machine has one name, and it is one of the two Linux forms or macOS's.
	mine := Platforms()
	if len(mine) != 1 {
		t.Fatalf("Platforms() = %v, want one name", mine)
	}
}

// TestAPackageNameCannotCarryACommand is the by-hand text's limit: a name that
// is not a plain one yields no command at all, rather than a line a person would
// paste into a shell.
func TestAPackageNameCannotCarryACommand(t *testing.T) {
	tests := []struct {
		name string
		pkg  *Package
		npm  string // the npx answer, "" for no command
		uvx  string // the uvx answer for the same name
	}{
		{"an npm name", &Package{Name: "goose"}, "npm install -g goose", "uv tool install goose"},
		{"a scoped name", &Package{Name: "@block/goose"}, "npm install -g @block/goose", "uv tool install @block/goose"},
		{"a versioned name", &Package{Name: "@scope/pkg@1.2.3"}, "npm install -g @scope/pkg@1.2.3", "uv tool install @scope/pkg@1.2.3"},
		{"a command joined on", &Package{Name: "goose; rm -rf /"}, "", ""},
		{"a subshell", &Package{Name: "$(whoami)"}, "", ""},
		{"a pipe", &Package{Name: "goose | tee /tmp/x"}, "", ""},
		{"a newline", &Package{Name: "goose\nnpm install evil"}, "", ""},
		{"a backtick", &Package{Name: "goose`id`"}, "", ""},
		{"a quote", &Package{Name: "goose'x"}, "", ""},
		{"nothing", &Package{Name: ""}, "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ByHandCommand(Entry{ID: "goose", Npx: tc.pkg}); got != tc.npm {
				t.Fatalf("ByHandCommand(npx %q) = %q, want %q", tc.pkg.Name, got, tc.npm)
			}
			if got := ByHandCommand(Entry{ID: "goose", Uvx: tc.pkg}); got != tc.uvx {
				t.Fatalf("ByHandCommand(uvx %q) = %q, want %q", tc.pkg.Name, got, tc.uvx)
			}
		})
	}

	// An entry with neither package has no command to give.
	if got := ByHandCommand(entryWith(aTarget(aChecksum()))); got != "" {
		t.Fatalf("ByHandCommand(binary only) = %q, want none", got)
	}
}
