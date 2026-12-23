package agentskill

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFilesAreComplete(t *testing.T) {
	want := []string{"SKILL.md", "connect.md", "shape.md", "plan.md", "submit.md"}
	files := Files()
	if len(files) != len(want) {
		t.Fatalf("got %d files, want %d: %v", len(files), len(want), files)
	}
	for _, name := range want {
		data, ok := files[name]
		if !ok {
			t.Errorf("missing file %q", name)
			continue
		}
		if len(data) == 0 {
			t.Errorf("file %q is empty", name)
		}
	}

	files["SKILL.md"][0] ^= 0xff
	delete(files, "connect.md")
	again := Files()
	if len(again) != len(want) {
		t.Errorf("second call returned %d files, want %d", len(again), len(want))
	}
	if _, ok := again["connect.md"]; !ok {
		t.Error("changing a returned map changed the next answer")
	}
	if again["SKILL.md"][0] == files["SKILL.md"][0] {
		t.Error("changing a returned slice changed the next answer")
	}
}

func TestSkillHeader(t *testing.T) {
	data := string(Files()["SKILL.md"])
	if !strings.HasPrefix(data, "---\n") {
		t.Fatal("SKILL.md does not start with frontmatter")
	}
	rest := data[len("---\n"):]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		t.Fatal("SKILL.md frontmatter is not closed")
	}
	fields := map[string]string{}
	for _, line := range strings.Split(rest[:end], "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	if fields["name"] != Name {
		t.Errorf("frontmatter name = %q, want %q", fields["name"], Name)
	}
	desc := fields["description"]
	if desc == "" {
		t.Error("frontmatter description is empty")
	}
	if n := utf8.RuneCountInString(desc); n > 1024 {
		t.Errorf("frontmatter description is %d characters, want at most 1024", n)
	}
}

func TestSkillLinksResolve(t *testing.T) {
	files := Files()
	skill := string(files["SKILL.md"])
	// SKILL.md also tells the agent to follow the repository's own
	// instructions; those files are not part of the skill bundle.
	repoInstructions := map[string]bool{"AGENTS.md": true, "CLAUDE.md": true}
	re := regexp.MustCompile(`[A-Za-z0-9_-]+\.md`)
	for _, name := range re.FindAllString(skill, -1) {
		if repoInstructions[name] {
			continue
		}
		if _, ok := files[name]; !ok {
			t.Errorf("SKILL.md names %q, which is not in Files", name)
		}
	}
}

func TestSkillNamesOnlyMarshalMCPTools(t *testing.T) {
	forbidden := []string{
		"question.ask",
		"repo.search",
		"agent.run",
		"file.write",
		"marshal-executing-plans",
		"<<SHARED",
	}
	for name, data := range Files() {
		text := string(data)
		for _, word := range forbidden {
			if strings.Contains(text, word) {
				t.Errorf("%s contains %q", name, word)
			}
		}
	}
}
