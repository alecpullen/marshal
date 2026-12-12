package workspacecfg

import (
	"encoding/json"
	"strings"
	"testing"
)

const fullExample = `# a workspace
[workspace]
name = "api"
base = "debian:12"
toolchains = ["go@1.23", "node@20"]

[packages]
apt = ["git"]
go = ["golang.org/x/tools/cmd/goimports@latest"]

[[mounts]]
repo = "shared-lib"
target = "/libs/shared"
readonly = true

[[mounts]]
volume = "cache"
target = "/cache"

[files]
"conf/dev.env" = {target = "/etc/dev.env", readonly = true}

[secrets]
NPM_TOKEN = "vault:npm"

[secrets.inject]
"api.github.com" = {ref = "vault:gh", header = "Authorization", format = "Bearer {}"}

[network]
mode = "allowlist"
egress = ["github.com", "*.golang.org"]

[resources]
cpu = 2
memory = "4g"
disk = "10g"
timeout = "30m"

[policy]
mode = "act"
allow = ["go test *"]

[setup]
run = "go mod download"
`

// TestParseInjectAllowHTTP: [secrets.inject.<host>] allow_http is the workspace's
// own opt-in for putting a credential on a cleartext or non-443 hop, and it
// defaults to off.
func TestParseInjectAllowHTTP(t *testing.T) {
	src := `
[workspace]
name = "api"

[secrets.inject]
"internal.example.com" = {ref = "vault:tok", header = "Authorization", allow_http = true}
"api.github.com" = {ref = "vault:gh", header = "Authorization"}
`
	d, _, diags := Parse([]byte(src))
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %+v", diags)
	}
	if !d.Inject["internal.example.com"].AllowHTTP {
		t.Fatalf("allow_http was not parsed: %+v", d.Inject["internal.example.com"])
	}
	if d.Inject["api.github.com"].AllowHTTP {
		t.Fatalf("allow_http defaulted on: %+v", d.Inject["api.github.com"])
	}
}

func TestParseFullExample(t *testing.T) {
	d, secs, diags := Parse([]byte(fullExample))
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %+v", diags)
	}
	if d.Workspace.Name != "api" || d.Workspace.Base != "debian:12" || len(d.Workspace.Toolchains) != 2 {
		t.Fatalf("workspace = %+v", d.Workspace)
	}
	if len(d.Mounts) != 2 || d.Mounts[0].Repo != "shared-lib" || !d.Mounts[0].Readonly || d.Mounts[1].Volume != "cache" {
		t.Fatalf("mounts = %+v", d.Mounts)
	}
	if d.Files["conf/dev.env"].Target != "/etc/dev.env" {
		t.Fatalf("files = %+v", d.Files)
	}
	if d.SecretsEnv["NPM_TOKEN"] != "vault:npm" {
		t.Fatalf("secretsEnv = %+v", d.SecretsEnv)
	}
	if got := d.Inject["api.github.com"]; got.Ref != "vault:gh" || got.Header != "Authorization" || got.Format != "Bearer {}" {
		t.Fatalf("inject = %+v", got)
	}
	if d.Network.Mode != "allowlist" || len(d.Network.Egress) != 2 {
		t.Fatalf("network = %+v", d.Network)
	}
	if d.Resources.CPU != 2 || d.Resources.Memory != "4g" || d.Resources.Timeout != "30m" {
		t.Fatalf("resources = %+v", d.Resources)
	}
	if d.Policy.Mode != "act" || d.Policy.Allow[0] != "go test *" || d.Setup.Run != "go mod download" {
		t.Fatalf("policy/setup = %+v %+v", d.Policy, d.Setup)
	}
	layers := map[int]bool{}
	for _, s := range secs {
		layers[s.Layer] = true
	}
	for l := 0; l <= 9; l++ {
		if !layers[l] {
			t.Errorf("layer %d missing from sections %+v", l, secs)
		}
	}
}

func TestParseValidation(t *testing.T) {
	cases := map[string]string{
		"toolchain":   "[workspace]\ntoolchains = [\"ruby@3\"]\n",
		"network":     "[network]\nmode = \"wide\"\n",
		"secret":      "[secrets]\nTOKEN = \"plain\"\n",
		"inject":      "[secrets.inject]\n\"h\" = {ref = \"plain\"}\n",
		"both":        "[[mounts]]\nrepo = \"a\"\nvolume = \"b\"\ntarget = \"/x\"\n",
		"neither":     "[[mounts]]\ntarget = \"/x\"\n",
		"notarget":    "[[mounts]]\nrepo = \"a\"\n",
		"policy":      "[policy]\nmode = \"yolo\"\n",
		"memory":      "[resources]\nmemory = \"4gb\"\n",
		"disk":        "[resources]\ndisk = \"lots\"\n",
		"timeout":     "[resources]\ntimeout = \"soon\"\n",
		"secrettable": "[secrets]\n[secrets.other]\nx = 1\n",
		"secretint":   "[secrets]\nN = 5\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, diags := Parse([]byte(src))
			if len(errorsOf(diags)) == 0 {
				t.Fatalf("no error diagnostic for %q: %+v", src, diags)
			}
		})
	}
}

func TestParseValidationLine(t *testing.T) {
	src := "[workspace]\nname = \"x\"\n\n[network]\nmode = \"wide\"\n"
	_, _, diags := Parse([]byte(src))
	if len(diags) != 1 || diags[0].Line != 4 {
		t.Fatalf("diags = %+v, want one at line 4", diags)
	}
}

func TestParseUnknownKeyWarns(t *testing.T) {
	src := "[workspace]\nname = \"x\"\nbogus = 1\n\n[packages]\napt = [\"git\"]\n"
	d, _, diags := Parse([]byte(src))
	if len(diags) != 1 || diags[0].Severity != SeverityWarning || diags[0].Line != 3 {
		t.Fatalf("diags = %+v", diags)
	}
	if d.Workspace.Name != "x" || len(d.Packages.Apt) != 1 {
		t.Fatalf("rest did not decode: %+v", d)
	}
}

func TestParseSyntaxError(t *testing.T) {
	d, _, diags := Parse([]byte("[workspace\nname = 1\n"))
	if len(diags) != 1 || diags[0].Severity != SeverityError || diags[0].Line != 1 {
		t.Fatalf("diags = %+v", diags)
	}
	if d.Workspace.Name != "" {
		t.Fatalf("doc not empty: %+v", d)
	}
}

func TestParseSectionRanges(t *testing.T) {
	src := "[workspace]\nname = \"x\"\n\n[[mounts]]\nrepo = \"a\"\ntarget = \"/a\"\n\n[[mounts]]\nvolume = \"v\"\ntarget = \"/v\"\n\n\n[network]\nmode = \"off\"\n"
	_, secs, diags := Parse([]byte(src))
	if len(diags) != 0 {
		t.Fatalf("diags = %+v", diags)
	}
	find := func(layer int) (Section, bool) {
		for _, s := range secs {
			if s.Layer == layer {
				return s, true
			}
		}
		return Section{}, false
	}
	if s, _ := find(4); s.StartLine != 4 || s.EndLine != 10 {
		t.Errorf("mounts section = %+v, want 4..10", s)
	}
	if s, _ := find(7); s.StartLine != 13 || s.EndLine != 14 {
		t.Errorf("network section = %+v, want 13..14", s)
	}
	s1, _ := find(1)
	s2, _ := find(2)
	if s1 != (Section{1, "workspace", 1, 2}) || s2.StartLine != 1 || s2.EndLine != 2 || s2.Key != "workspace" {
		t.Errorf("workspace layers = %+v %+v", s1, s2)
	}
}

func TestParseEmpty(t *testing.T) {
	d, secs, diags := Parse([]byte(strings.Repeat("\n", 3)))
	if len(diags) != 0 || len(secs) != 0 || d.Mounts == nil || d.Files == nil {
		t.Fatalf("empty parse: %+v %+v %+v", d, secs, diags)
	}
}

func TestPolicyLegacyModesNormalizeWithoutRewriting(t *testing.T) {
	cases := []struct {
		legacy   string
		wantMode string
		wantAuto bool
		wantNote string
	}{
		{"plan", "ask", false, "planning remains a skill workflow"},
		{"default", "ask", false, "planning remains a skill workflow"},
		{"edit", "ask", false, "approval for every file change was retired"},
		{"copilot", "act", false, "replaced with Act"},
		{"auto", "act", true, "Auto now preauthorizes destructive workspace commands"},
	}
	for _, tc := range cases {
		t.Run(tc.legacy, func(t *testing.T) {
			src := []byte("[policy]\nmode = \"" + tc.legacy + "\"\nallow = [\"go test *\"]\n")
			orig := string(src)
			d, secs, diags := Parse(src)
			// Parse canonicalizes the Doc and never rewrites its input.
			if string(src) != orig {
				t.Fatalf("Parse rewrote its input: %q", src)
			}
			if d.Policy.Mode != tc.wantMode {
				t.Fatalf("mode = %q, want %q", d.Policy.Mode, tc.wantMode)
			}
			if d.Policy.Auto == nil || *d.Policy.Auto != tc.wantAuto {
				t.Fatalf("auto = %v, want %v", d.Policy.Auto, tc.wantAuto)
			}
			if len(d.Policy.Allow) != 1 || d.Policy.Allow[0] != "go test *" {
				t.Fatalf("allow = %v", d.Policy.Allow)
			}
			// The migration notice names the source spelling and its note.
			if len(diags) != 1 || diags[0].Severity != SeverityWarning || diags[0].Line != 1 {
				t.Fatalf("diags = %+v, want one warning on the [policy] header", diags)
			}
			if !strings.Contains(diags[0].Message, tc.legacy) || !strings.Contains(diags[0].Message, tc.wantNote) {
				t.Fatalf("notice = %q, want it to name %q and %q", diags[0].Message, tc.legacy, tc.wantNote)
			}
			// Sections still describe the original text.
			if len(secs) != 1 || secs[0].Key != "policy" || secs[0].StartLine != 1 || secs[0].EndLine != 3 {
				t.Fatalf("sections = %+v", secs)
			}
		})
	}
	// A canonical spelling is not a migration.
	if _, _, diags := Parse([]byte("[policy]\nmode = \"act\"\n")); len(diags) != 0 {
		t.Fatalf("canonical mode reported a notice: %+v", diags)
	}
}

func TestPolicyAutoPresenceAndAskValidation(t *testing.T) {
	// Mode alone does not invent Auto: absence stays distinguishable.
	d, _, diags := Parse([]byte("[policy]\nmode = \"act\"\n"))
	if len(diags) != 0 || d.Policy.Auto != nil {
		t.Fatalf("doc = %+v diags = %+v, want absent Auto", d.Policy, diags)
	}
	// Explicit false is a real value, not absence.
	d, _, diags = Parse([]byte("[policy]\nmode = \"act\"\nauto = false\n"))
	if len(diags) != 0 || d.Policy.Auto == nil || *d.Policy.Auto {
		t.Fatalf("doc = %+v diags = %+v, want explicit false", d.Policy, diags)
	}
	// Explicit true with Act is valid.
	d, _, diags = Parse([]byte("[policy]\nmode = \"act\"\nauto = true\n"))
	if len(diags) != 0 || d.Policy.Auto == nil || !*d.Policy.Auto {
		t.Fatalf("doc = %+v diags = %+v, want explicit true", d.Policy, diags)
	}
	// Ask cannot enable Auto.
	_, _, diags = Parse([]byte("[policy]\nmode = \"ask\"\nauto = true\n"))
	if errs := errorsOf(diags); len(errs) != 1 || !strings.Contains(errs[0].Message, "ask cannot enable auto") {
		t.Fatalf("diags = %+v, want one Ask+Auto error", diags)
	}
	// Ask with explicit false is fine.
	d, _, diags = Parse([]byte("[policy]\nmode = \"ask\"\nauto = false\n"))
	if len(diags) != 0 || d.Policy.Auto == nil || *d.Policy.Auto {
		t.Fatalf("doc = %+v diags = %+v", d.Policy, diags)
	}
	// Mode absence stays distinguishable, and Auto survives it.
	d, _, diags = Parse([]byte("[policy]\nauto = true\n"))
	if len(diags) != 0 || d.Policy.Mode != "" || d.Policy.Auto == nil || !*d.Policy.Auto {
		t.Fatalf("doc = %+v diags = %+v, want absent mode with Auto", d.Policy, diags)
	}
	// A higher-layer patch value is validated as a tuple too.
	if _, err := Patch([]byte("[policy]\nmode = \"act\"\n"), 0, json.RawMessage(`{"mode":"ask","auto":true}`)); err == nil {
		t.Fatal("patch to Ask+Auto should fail")
	}
	// A legacy patch value is canonicalized rather than rejected.
	out, err := Patch([]byte("[policy]\nmode = \"act\"\n"), 0, json.RawMessage(`{"mode":"edit"}`))
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !strings.Contains(string(out), "mode = 'ask'") || strings.Contains(string(out), "edit") {
		t.Fatalf("patch output not canonical:\n%s", out)
	}
}
