package viewmodel

import (
	"encoding/json"
	"testing"

	"marshal/internal/app/session"
	"marshal/internal/tools/registry"
)

func labelEvent(tool, target string, exit *int) registry.AuditEvent {
	ev := registry.AuditEvent{ToolName: tool, CommandExitCode: exit}
	if target != "" {
		key := "path"
		if tool == "shell.run" || tool == "shell.sudo" || tool == "ext.execute" {
			key = "command"
		}
		args, _ := json.Marshal(map[string]string{key: target})
		ev.Args = args
	}
	return ev
}

func labelCalls(events ...registry.AuditEvent) []*Node {
	return []*Node{{Kind: KindTool, Tools: events}}
}

func intPtr(v int) *int { return &v }

func TestWorkLabelWords(t *testing.T) {
	cases := []struct {
		name string
		evs  []registry.AuditEvent
		want string
	}{
		{"read one", []registry.AuditEvent{labelEvent("file.read", "a.go", nil)}, "Read 1 file"},
		{"read several", []registry.AuditEvent{labelEvent("file.read", "a.go", nil), labelEvent("file.read", "b.go", nil)}, "Read 2 files"},
		{"search one", []registry.AuditEvent{labelEvent("repo.search", "foo", nil)}, "Searched"},
		{"search several", []registry.AuditEvent{labelEvent("repo.search", "foo", nil), labelEvent("codebase.search", "bar", nil)}, "Searched 2 times"},
		{"image one", []registry.AuditEvent{labelEvent("image.view", "a.png", nil)}, "Looked at 1 image"},
		{"image several", []registry.AuditEvent{labelEvent("image.view", "a.png", nil), labelEvent("browser.screenshot", "b.png", nil)}, "Looked at 2 images"},
		{"edit one", []registry.AuditEvent{labelEvent("file.edit", "a.go", nil)}, "Edited 1 file"},
		{"edit several", []registry.AuditEvent{labelEvent("file.edit", "a.go", nil), labelEvent("file.write", "b.go", nil)}, "Edited 2 files"},
		{"changes one", []registry.AuditEvent{labelEvent("git.diff", "", nil)}, "Read the changes"},
		{"changes several", []registry.AuditEvent{labelEvent("git.log", "", nil), labelEvent("git.status", "", nil)}, "Read the changes"},
		{"tests passed", []registry.AuditEvent{labelEvent("test.run", "", intPtr(0))}, "Tests passed"},
		{"tests failed", []registry.AuditEvent{labelEvent("test.run", "", intPtr(1))}, "Tests failed"},
		{"tests unknown", []registry.AuditEvent{labelEvent("test.run", "", nil)}, "Ran tests"},
		{"tests several passed", []registry.AuditEvent{labelEvent("test.run", "", intPtr(0)), labelEvent("test.run", "", intPtr(0))}, "Tests passed"},
		{"tests any failed", []registry.AuditEvent{labelEvent("test.run", "", intPtr(0)), labelEvent("test.run", "", intPtr(1))}, "Tests failed"},
		{"tests one unknown", []registry.AuditEvent{labelEvent("test.run", "", intPtr(0)), labelEvent("test.run", "", nil)}, "Ran tests"},
		{"command one", []registry.AuditEvent{labelEvent("shell.run", "ls", intPtr(0))}, "Ran 1 command"},
		{"command several", []registry.AuditEvent{labelEvent("shell.run", "ls", intPtr(0)), labelEvent("shell.run", "pwd", intPtr(0))}, "Ran 2 commands"},
		{"agent one", []registry.AuditEvent{labelEvent("agent.run", "", nil)}, "Started 1 agent"},
		{"agent several", []registry.AuditEvent{labelEvent("agent.run", "", nil), labelEvent("agent.run", "", nil)}, "Started 2 agents"},
		{"web one", []registry.AuditEvent{labelEvent("web.fetch", "", nil)}, "Read 1 page"},
		{"web several", []registry.AuditEvent{labelEvent("web.fetch", "", nil), labelEvent("web.search", "", nil)}, "Read 2 pages"},
		{"wait", []registry.AuditEvent{labelEvent("agent.await", "", nil)}, "Waited"},
		{"other one", []registry.AuditEvent{labelEvent("json.query", "", nil)}, "Used 1 tool"},
		{"other several", []registry.AuditEvent{labelEvent("json.query", "", nil), labelEvent("todo.write", "", nil)}, "Used 2 tools"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := WorkLabel(labelCalls(tc.evs...)); got != tc.want {
				t.Fatalf("WorkLabel = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkLabelMixed(t *testing.T) {
	// Tests lead whatever the counts, then the largest kind, and a third kind
	// is left out.
	mixed := labelCalls(
		labelEvent("test.run", "", intPtr(0)),
		labelEvent("file.read", "a.go", nil),
		labelEvent("file.read", "b.go", nil),
		labelEvent("file.read", "c.go", nil),
		labelEvent("file.read", "d.go", nil),
		labelEvent("file.read", "e.go", nil),
		labelEvent("repo.search", "x", nil),
		labelEvent("repo.search", "y", nil),
		labelEvent("repo.search", "z", nil),
	)
	if got := WorkLabel(mixed); got != "Tests passed, read 5 files" {
		t.Fatalf("mixed label = %q, want %q", got, "Tests passed, read 5 files")
	}

	editsAndReads := labelCalls(
		labelEvent("file.read", "a.go", nil),
		labelEvent("file.read", "b.go", nil),
		labelEvent("file.edit", "c.go", nil),
		labelEvent("file.edit", "d.go", nil),
		labelEvent("file.edit", "e.go", nil),
	)
	if got := WorkLabel(editsAndReads); got != "Edited 3 files, read 2 files" {
		t.Fatalf("mixed label = %q, want %q", got, "Edited 3 files, read 2 files")
	}

	tie := labelCalls(
		labelEvent("file.read", "a.go", nil),
		labelEvent("file.read", "b.go", nil),
		labelEvent("repo.search", "x", nil),
		labelEvent("repo.search", "y", nil),
	)
	if got := WorkLabel(tie); got != "Read 2 files, searched 2 times" {
		t.Fatalf("tied label = %q, want first-appearance order", got)
	}
}

func TestWorkLabelCountsFilesOnce(t *testing.T) {
	readThree := labelCalls(
		labelEvent("file.read", "a.go", nil),
		labelEvent("file.read", "a.go", nil),
		labelEvent("file.read", "a.go", nil),
	)
	if got := WorkLabel(readThree); got != "Read 1 file" {
		t.Fatalf("repeated read = %q, want %q", got, "Read 1 file")
	}
	readTwo := labelCalls(
		labelEvent("file.read", "a.go", nil),
		labelEvent("file.read", "b.go", nil),
		labelEvent("file.read", "a.go", nil),
	)
	if got := WorkLabel(readTwo); got != "Read 2 files" {
		t.Fatalf("two distinct reads = %q, want %q", got, "Read 2 files")
	}
}

func TestWorkLabelEmpty(t *testing.T) {
	if got := WorkLabel(nil); got != "" {
		t.Fatalf("no children = %q, want empty", got)
	}
	running := []*Node{{Kind: KindTool, Active: &session.ActiveToolCall{Name: "file.read"}}}
	if got := WorkLabel(running); got != "" {
		t.Fatalf("running call only = %q, want empty", got)
	}
}

func TestShellCommandStripsPrefix(t *testing.T) {
	if got, want := shellCommand("cd app && FOO=1 flutter analyze"), "flutter analyze"; got != want {
		t.Fatalf("shellCommand = %q, want %q", got, want)
	}
}

func TestTestResultNeedsItsOwnStatus(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		exit *int
		want string
	}{
		{"plain pass", "go test ./...", intPtr(0), "passed"},
		{"plain fail", "go test ./...", intPtr(1), "failed"},
		{"cd prefix", "cd app && go test ./...", intPtr(0), "passed"},
		{"redirect", "go test ./... 2>&1", intPtr(0), "passed"},
		{"pipeline", "go test ./... | tail -5", intPtr(0), ""},
		{"semicolon", "go test ./...; echo done", intPtr(0), ""},
		{"and", "go test ./... && echo ok", intPtr(0), ""},
		{"no status", "go test ./...", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := labelEvent("shell.run", tc.cmd, tc.exit)
			if got := testResult(ev); got != tc.want {
				t.Fatalf("testResult(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}
