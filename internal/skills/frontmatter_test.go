package skills

import "testing"

func TestSetTypeTOMLPreservesEverythingElse(t *testing.T) {
	raw := "+++\n" +
		"# a comment\n" +
		"name = \"fix-build\"\n" +
		"description = \"Fix a broken build\"\n" +
		"risk = \"read_only\"\n" +
		"+++\n" +
		"\n# Fix build\n\nBody.\n"
	got, err := SetType(raw, TypeTroubleshooting)
	if err != nil {
		t.Fatalf("SetType: %v", err)
	}
	want := "+++\n" +
		"# a comment\n" +
		"name = \"fix-build\"\n" +
		"description = \"Fix a broken build\"\n" +
		"risk = \"read_only\"\n" +
		"type = \"troubleshooting\"\n" +
		"+++\n" +
		"\n# Fix build\n\nBody.\n"
	if got != want {
		t.Fatalf("SetType TOML:\n got %q\nwant %q", got, want)
	}
}

func TestSetTypeYAMLPreservesEverythingElse(t *testing.T) {
	raw := "---\n" +
		"# a comment\n" +
		"name: release-flow\n" +
		"description: Release a version\n" +
		"risk: read_only\n" +
		"---\n" +
		"\n# Release\n"
	got, err := SetType(raw, TypeWorkflow)
	if err != nil {
		t.Fatalf("SetType: %v", err)
	}
	want := "---\n" +
		"# a comment\n" +
		"name: release-flow\n" +
		"description: Release a version\n" +
		"risk: read_only\n" +
		"type: workflow\n" +
		"---\n" +
		"\n# Release\n"
	if got != want {
		t.Fatalf("SetType YAML:\n got %q\nwant %q", got, want)
	}
}

func TestSetTypeChangesOnlyTheTypeLine(t *testing.T) {
	raw := "+++\nname = \"s\"\ndescription = \"d\"\ntype = \"workflow\"\n+++\n\nBody.\n"
	got, err := SetType(raw, TypeChecklist)
	if err != nil {
		t.Fatalf("SetType: %v", err)
	}
	want := "+++\nname = \"s\"\ndescription = \"d\"\ntype = \"checklist\"\n+++\n\nBody.\n"
	if got != want {
		t.Fatalf("SetType change:\n got %q\nwant %q", got, want)
	}
}

func TestSetTypeRemovesOnlyTheTypeLine(t *testing.T) {
	raw := "+++\nname = \"s\"\ndescription = \"d\"\ntype = \"workflow\"\n+++\n\nBody.\n"
	got, err := SetType(raw, "")
	if err != nil {
		t.Fatalf("SetType: %v", err)
	}
	want := "+++\nname = \"s\"\ndescription = \"d\"\n+++\n\nBody.\n"
	if got != want {
		t.Fatalf("SetType remove:\n got %q\nwant %q", got, want)
	}
}

func TestSetTypeRoundTripTOMLAndYAML(t *testing.T) {
	toml := "+++\nname = \"s\"\ndescription = \"d\"\n+++\n\nBody.\n"
	yaml := "---\nname: s\ndescription: d\n---\n\nBody.\n"
	types := []string{
		TypeWorkflow, TypeChecklist, TypeTemplate,
		TypeTroubleshooting, TypeTechnicalReference, TypeCommandToolRecipe,
	}
	for _, typ := range types {
		for name, raw := range map[string]string{"TOML": toml, "YAML": yaml} {
			out, err := SetType(raw, typ)
			if err != nil {
				t.Fatalf("SetType(%s, %q): %v", name, typ, err)
			}
			skill, err := Parse(out)
			if err != nil {
				t.Fatalf("Parse after SetType(%s, %q): %v", name, typ, err)
			}
			if skill.Type != typ {
				t.Errorf("%s: Parse(SetType(%q)).Type = %q, want %q", name, typ, skill.Type, typ)
			}
		}
	}
}

func TestSetTypeErrorsReturnRawUnchanged(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		typ  string
	}{
		{"no frontmatter", "# Just a heading\n", TypeWorkflow},
		{"no closing delimiter", "+++\nname = \"s\"\ndescription = \"d\"\n", TypeWorkflow},
		{"unrecognized type", "+++\nname = \"s\"\ndescription = \"d\"\n+++\n\nBody.\n", "mystery"},
	}
	for _, c := range cases {
		got, err := SetType(c.raw, c.typ)
		if err == nil {
			t.Errorf("%s: SetType returned nil error", c.name)
		}
		if got != c.raw {
			t.Errorf("%s: SetType changed raw: got %q, want %q", c.name, got, c.raw)
		}
	}
}

func TestSetTypeKeepsCRLF(t *testing.T) {
	raw := "+++\r\nname = \"s\"\r\ndescription = \"d\"\r\n+++\r\n\r\nBody.\r\n"
	got, err := SetType(raw, TypeWorkflow)
	if err != nil {
		t.Fatalf("SetType: %v", err)
	}
	want := "+++\r\nname = \"s\"\r\ndescription = \"d\"\r\ntype = \"workflow\"\r\n+++\r\n\r\nBody.\r\n"
	if got != want {
		t.Fatalf("SetType CRLF:\n got %q\nwant %q", got, want)
	}
}
