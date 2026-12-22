package skills

import (
	"strings"
	"testing"

	"marshal/internal/tools/registry"
)

func TestParseFrontmatterValid(t *testing.T) {
	raw := `+++
name = "systematic-debugging"
description = "Systematic debugging process for bugs, test failures, and unexpected behavior"
risk = "read_only"
+++

# Systematic Debugging

When debugging, follow this process:
1. Reproduce the bug
2. Isolate
3. Identify root cause
`

	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Name != "systematic-debugging" {
		t.Fatalf("Name = %q, want systematic-debugging", skill.Name)
	}
	if skill.Description != "Systematic debugging process for bugs, test failures, and unexpected behavior" {
		t.Fatalf("Description = %q", skill.Description)
	}
	if skill.Risk != "read_only" {
		t.Fatalf("Risk = %q, want read_only", skill.Risk)
	}
	if skill.Body != "# Systematic Debugging\n\nWhen debugging, follow this process:\n1. Reproduce the bug\n2. Isolate\n3. Identify root cause\n" {
		t.Fatalf("Body = %q", skill.Body)
	}
}

func TestParseFrontmatterMissingName(t *testing.T) {
	raw := `+++
description = "A skill without a name"
+++

Body text.
`
	_, err := parseFrontmatter(raw)
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

func TestParseFrontmatterMissingDescription(t *testing.T) {
	raw := `+++
name = "my-skill"
+++

Body text.
`
	_, err := parseFrontmatter(raw)
	if err == nil {
		t.Fatal("expected error for missing description")
	}
}

func TestParseFrontmatterNoFrontmatter(t *testing.T) {
	raw := `# Just a heading

No frontmatter here.
`
	_, err := parseFrontmatter(raw)
	if err == nil {
		t.Fatal("expected error for missing frontmatter")
	}
}

func TestParseFrontmatterDefaultRisk(t *testing.T) {
	raw := `+++
name = "my-skill"
description = "A skill without explicit risk"
+++

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Risk != "read_only" {
		t.Fatalf("Risk = %q, want read_only (default)", skill.Risk)
	}
}

func TestIndexLoadAndList(t *testing.T) {
	idx := NewIndex()
	idx.Set("a", Skill{Name: "a", Description: "Skill A"})
	idx.Set("b", Skill{Name: "b", Description: "Skill B"})

	skill, ok := idx.Load("a")
	if !ok {
		t.Fatal("Load(a) returned false")
	}
	if skill.Name != "a" {
		t.Fatalf("Load(a).Name = %q", skill.Name)
	}

	_, ok = idx.Load("nonexistent")
	if ok {
		t.Fatal("Load(nonexistent) should return false")
	}

	list := idx.List()
	if len(list) != 2 {
		t.Fatalf("List length = %d, want 2", len(list))
	}
	if list[0].Name != "a" || list[1].Name != "b" {
		t.Fatalf("List order: %v, want [a, b]", []string{list[0].Name, list[1].Name})
	}
}

func TestParseFrontmatterDefaultRiskMatchesRegistryConstant(t *testing.T) {
	raw := `+++
name = "no-risk-skill"
description = "A skill without explicit risk"
+++

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Risk != string(registry.RiskReadOnly) {
		t.Fatalf("Risk = %q, want %q (registry.RiskReadOnly)", skill.Risk, string(registry.RiskReadOnly))
	}
}

func TestIndexListEmpty(t *testing.T) {
	idx := NewIndex()
	list := idx.List()
	if list == nil {
		t.Fatal("List() returned nil, want empty slice")
	}
	if len(list) != 0 {
		t.Fatalf("List length = %d, want 0", len(list))
	}
}

func TestParseYAMLFrontmatterValid(t *testing.T) {
	raw := `---
name: systematic-debugging
description: Use when encountering any bug, test failure, or unexpected behavior
risk: read_only
---

# Systematic Debugging

When debugging, follow this process:
1. Reproduce the bug
2. Isolate
3. Identify root cause
`

	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Name != "systematic-debugging" {
		t.Fatalf("Name = %q, want systematic-debugging", skill.Name)
	}
	if skill.Description != "Use when encountering any bug, test failure, or unexpected behavior" {
		t.Fatalf("Description = %q", skill.Description)
	}
	if skill.Risk != "read_only" {
		t.Fatalf("Risk = %q, want read_only", skill.Risk)
	}
	if skill.Body != "# Systematic Debugging\n\nWhen debugging, follow this process:\n1. Reproduce the bug\n2. Isolate\n3. Identify root cause\n" {
		t.Fatalf("Body = %q", skill.Body)
	}
}

func TestParseYAMLFrontmatterDefaultRisk(t *testing.T) {
	raw := `---
name: my-skill
description: A skill without explicit risk
---

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Risk != "read_only" {
		t.Fatalf("Risk = %q, want read_only (default)", skill.Risk)
	}
}

func TestParseYAMLFrontmatterQuotedDescription(t *testing.T) {
	raw := `---
name: brainstorming
description: "You MUST use this before any creative work"
---

# Brainstorming

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Name != "brainstorming" {
		t.Fatalf("Name = %q, want brainstorming", skill.Name)
	}
	if skill.Description != "You MUST use this before any creative work" {
		t.Fatalf("Description = %q", skill.Description)
	}
}

func TestParseYAMLFrontmatterMissingName(t *testing.T) {
	raw := `---
description: A skill without a name
---

Body text.
`
	_, err := parseFrontmatter(raw)
	if err == nil {
		t.Fatal("expected error for missing name")
	}
}

func TestParseYAMLFrontmatterMissingClosing(t *testing.T) {
	raw := `---
name: my-skill
description: Missing closing delimiter

Body.
`
	_, err := parseFrontmatter(raw)
	if err == nil {
		t.Fatal("expected error for missing closing delimiter")
	}
}

func TestParseFrontmatterNoDelimiter(t *testing.T) {
	raw := `# Just a heading

No frontmatter here.
`
	_, err := parseFrontmatter(raw)
	if err == nil {
		t.Fatal("expected error for missing frontmatter delimiter")
	}
}

func TestParseFrontmatterTOMLWithCRLF(t *testing.T) {
	// TOML frontmatter with CRLF line endings.
	raw := "+++\r\nname = \"my-skill\"\r\ndescription = \"A skill\"\r\n+++\r\n\r\nBody.\r\n"
	s, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter with CRLF TOML delimiter: %v", err)
	}
	if s.Name != "my-skill" {
		t.Errorf("name = %q, want %q", s.Name, "my-skill")
	}
	if s.Description != "A skill" {
		t.Errorf("description = %q, want %q", s.Description, "A skill")
	}
	if !strings.Contains(s.Body, "Body.") {
		t.Errorf("body = %q, want it to contain 'Body.'", s.Body)
	}
}

func TestParseTOMLType(t *testing.T) {
	raw := `+++
name = "fix-build"
description = "Fix a broken build"
type = "troubleshooting"
+++

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Type != "troubleshooting" {
		t.Fatalf("Type = %q, want troubleshooting", skill.Type)
	}
}

func TestParseYAMLType(t *testing.T) {
	raw := `---
name: release-flow
description: Release a version
type: workflow
---

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Type != "workflow" {
		t.Fatalf("Type = %q, want workflow", skill.Type)
	}
}

func TestParseTypeAbsent(t *testing.T) {
	raw := `+++
name = "plain"
description = "No type"
+++

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Type != "" {
		t.Fatalf("Type = %q, want empty", skill.Type)
	}
}

func TestParseTypeUnknown(t *testing.T) {
	raw := `+++
name = "mystery-skill"
description = "An unknown type"
type = "mystery"
+++

Body.
`
	skill, err := parseFrontmatter(raw)
	if err != nil {
		t.Fatalf("parseFrontmatter: %v", err)
	}
	if skill.Type != "" {
		t.Fatalf("Type = %q, want empty for an unknown value", skill.Type)
	}
}

func TestTypeLabel(t *testing.T) {
	cases := []struct {
		typ  string
		want string
	}{
		{TypeWorkflow, "Workflow"},
		{TypeChecklist, "Checklist"},
		{TypeTemplate, "Template"},
		{TypeTroubleshooting, "Troubleshooting"},
		{TypeTechnicalReference, "Technical reference"},
		{TypeCommandToolRecipe, "Command or tool recipe"},
		{"", "Uncategorized"},
	}
	for _, c := range cases {
		if got := TypeLabel(c.typ); got != c.want {
			t.Errorf("TypeLabel(%q) = %q, want %q", c.typ, got, c.want)
		}
	}
}
