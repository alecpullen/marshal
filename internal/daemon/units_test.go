package daemon

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// awkwardSpec is a spec whose every string needs escaping: a space, a
// percent, a quote and an ampersand.
func awkwardSpec() UnitSpec {
	return UnitSpec{
		Webbridge: "/opt/my marshal/bin/webbridge",
		Marshal:   `/opt/ma%rshal's "marshal" & co/bin/marshal`,
		Paths: Paths{
			Dir:        "/data/a & b/daemon",
			Socket:     "/data/a & b/daemon/marshal.sock",
			StateDir:   "/data/a & b/daemon/state 50%",
			Registry:   "/data/a & b/daemon/fleet.json",
			Log:        "/data/a & b/daemon/webbridge 100%.log",
			SecretsKey: "/data/a & b/daemon/secrets 50%.key",
		},
		SecretsKey: "/data/a & b/daemon/secrets 50%.key",
		Env: map[string]string{
			"PATH":             "/usr/bin:/opt/a & b/bin",
			"MARSHAL_DATA_DIR": "/data/a & b",
		},
		IdleSessionTimeout: 45 * time.Minute,
	}
}

// wantArgv is decision 10's order, webbridge first.
func wantArgv(u UnitSpec) []string {
	return append([]string{u.Webbridge}, u.Args()...)
}

func TestThePlistNamesEverything(t *testing.T) {
	spec := awkwardSpec()
	plist := string(LaunchdPlist(spec))

	// It is XML: every token decodes, and the DTD is present.
	if err := decodeAll(plist); err != nil {
		t.Fatalf("the plist does not parse: %v", err)
	}
	if !strings.Contains(plist, `<!DOCTYPE plist`) {
		t.Errorf("the plist has no DTD:\n%s", plist)
	}

	// Every argument, in decision 10's order, in the ProgramArguments
	// array, escaped so the plist still parses.
	values := plistStrings(t, plist)
	want := append([]string{Label}, wantArgv(spec)...)
	if len(values) < len(want) {
		t.Fatalf("plist holds %d strings, want at least %d:\n%s", len(values), len(want), plist)
	}
	for i, expected := range want {
		if values[i] != expected {
			t.Errorf("string %d = %q, want %q", i, values[i], expected)
		}
	}

	// The idle session timeout is always written into the unit, so the
	// unit states the value it runs with.
	for _, pair := range []string{
		"<string>--idle-session-timeout</string>",
		"<string>" + spec.IdleSessionTimeout.String() + "</string>",
	} {
		if !strings.Contains(plist, pair) {
			t.Errorf("the plist does not carry %q:\n%s", pair, plist)
		}
	}

	// The egress proxy is always written into the unit, and one daemon now
	// serves every profile, so the retired --profile is written nowhere.
	if strings.Contains(plist, "--profile") {
		t.Errorf("the plist still carries --profile:\n%s", plist)
	}
	if want := "<string>--egress</string>\n\t\t<string>off</string>"; !strings.Contains(plist, want) {
		t.Errorf("the plist does not carry %q:\n%s", want, plist)
	}

	// The secrets pair is written with its key (decision 4): the local
	// backend, and the key file beside the state directory.
	for _, want := range []string{
		"<string>--secrets</string>\n\t\t<string>local</string>",
		"<string>--secrets-key-file</string>\n\t\t<string>" + xmlEscape(spec.SecretsKey) + "</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("the plist does not carry %q:\n%s", want, plist)
		}
	}

	// --oauth-refresh and --tunnels close the argument list: the installed
	// daemon always supervises the refresh and tunnel helpers (decision 5),
	// so both flags are written, and they are the last elements of the
	// array in that order.
	if !strings.Contains(plist, "<string>--oauth-refresh</string>\n\t\t<string>--tunnels</string>\n\t</array>") {
		t.Errorf("the plist does not end ProgramArguments with --oauth-refresh, --tunnels:\n%s", plist)
	}

	// The escaping is what made that decode possible: the raw text must
	// hold the entities and not the characters they stand for.
	for _, tc := range []struct{ raw, escaped string }{
		{"a & b", "a &amp; b"},
		{`"marshal"`, "&#34;marshal&#34;"},
		{"50%", "50%"},
	} {
		if !strings.Contains(plist, tc.escaped) {
			t.Errorf("the plist does not hold %q:\n%s", tc.escaped, plist)
		}
		if tc.raw != tc.escaped && strings.Contains(plist, tc.raw) {
			t.Errorf("the plist holds the unescaped %q:\n%s", tc.raw, plist)
		}
	}

	// Every key decision 10 names.
	for _, key := range []string{
		"<key>Label</key>",
		"<key>ProgramArguments</key>",
		"<key>EnvironmentVariables</key>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>",
		"<key>SuccessfulExit</key>\n\t\t<false/>",
		"<key>StandardOutPath</key>",
		"<key>StandardErrorPath</key>",
	} {
		if !strings.Contains(plist, key) {
			t.Errorf("the plist is missing %q:\n%s", key, plist)
		}
	}

	// Both streams log to the daemon's log file.
	if got := strings.Count(plist, "<string>"+xmlEscape(spec.Paths.Log)+"</string>"); got != 2 {
		t.Errorf("the log path appears %d times, want 2 (stdout and stderr)", got)
	}

	// The environment is sorted, so a render is stable.
	dataKey := strings.Index(plist, "<key>MARSHAL_DATA_DIR</key>")
	pathKey := strings.Index(plist, "<key>PATH</key>")
	if dataKey < 0 || pathKey < 0 || dataKey > pathKey {
		t.Errorf("the plist environment is not sorted:\n%s", plist)
	}

	again := string(LaunchdPlist(awkwardSpec()))
	if again != plist {
		t.Errorf("two renders of one spec differ")
	}
}

func TestTheSystemdUnitNamesEverything(t *testing.T) {
	spec := awkwardSpec()
	unit := string(SystemdUnit(spec))

	// ExecStart holds webbridge and every argument, in decision 10's
	// order, each double-quoted and escaped for systemd.
	wantExec := `ExecStart="/opt/my marshal/bin/webbridge"` +
		` "--socket" "/data/a & b/daemon/marshal.sock"` +
		` "--state-dir" "/data/a & b/daemon/state 50%%"` +
		` "--workspace" "/data/a & b/daemon/fleet.json"` +
		` "--marshal-bin" "/opt/ma%%rshal's \"marshal\" & co/bin/marshal"` +
		` "--idle-session-timeout" "45m0s"` +
		` "--egress" "off"` +
		` "--secrets" "local"` +
		` "--secrets-key-file" "/data/a & b/daemon/secrets 50%%.key"` +
		` "--oauth-refresh"` +
		` "--tunnels"`
	if !strings.Contains(unit, wantExec) {
		t.Errorf("ExecStart line missing or mis-escaped:\nwant: %s\ngot:\n%s", wantExec, unit)
	}

	// One daemon serves every profile, so the retired --profile is not
	// written at all.
	if strings.Contains(unit, "--profile") {
		t.Errorf("the unit still carries --profile:\n%s", unit)
	}

	// --tunnels is the last word of ExecStart: the installed daemon always
	// supervises the tunnel helper, and the refresh helper just before it
	// (decision 5).
	for _, line := range strings.Split(unit, "\n") {
		if strings.HasPrefix(line, "ExecStart=") && !strings.HasSuffix(line, ` "--oauth-refresh" "--tunnels"`) {
			t.Errorf("ExecStart does not end with --oauth-refresh --tunnels: %s", line)
		}
	}

	// One Environment= line per variable, quoted the same way, sorted.
	wantEnv := []string{
		`Environment="MARSHAL_DATA_DIR=/data/a & b"`,
		`Environment="PATH=/usr/bin:/opt/a & b/bin"`,
	}
	envAt := -1
	for _, line := range wantEnv {
		at := strings.Index(unit, line)
		if at < 0 {
			t.Errorf("the unit is missing %q:\n%s", line, unit)
			continue
		}
		if at < envAt {
			t.Errorf("the unit's environment is not sorted:\n%s", unit)
		}
		envAt = at
	}

	for _, line := range []string{
		"[Unit]\nDescription=Marshal daemon\n",
		"[Service]\n",
		"Restart=on-failure\n",
		`StandardOutput=append:/data/a & b/daemon/webbridge 100%%.log` + "\n",
		`StandardError=append:/data/a & b/daemon/webbridge 100%%.log` + "\n",
		"[Install]\nWantedBy=default.target\n",
	} {
		if !strings.Contains(unit, line) {
			t.Errorf("the unit is missing %q:\n%s", line, unit)
		}
	}

	again := string(SystemdUnit(awkwardSpec()))
	if again != unit {
		t.Errorf("two renders of one spec differ")
	}
}

// TestTheUnitTurnsEgressOn pins [daemon] egress: the flag is written either
// way, so the unit states whether its container agents get an egress proxy.
func TestTheUnitTurnsEgressOn(t *testing.T) {
	spec := awkwardSpec()
	spec.Egress = true

	unit := string(SystemdUnit(spec))
	if want := ` "--egress" "on"`; !strings.Contains(unit, want) {
		t.Errorf("the unit does not carry %q:\n%s", want, unit)
	}
	if strings.Contains(unit, ` "--egress" "off"`) {
		t.Errorf("the unit with egress on still writes --egress off:\n%s", unit)
	}

	plist := string(LaunchdPlist(spec))
	if want := "<string>--egress</string>\n\t\t<string>on</string>"; !strings.Contains(plist, want) {
		t.Errorf("the plist does not carry %q:\n%s", want, plist)
	}
}

// TestTheUnitOfAManagedSpecStartsTheStableLauncher pins the service layout a
// staged deployment relies on: the unit a managed instance installs starts the
// stable launcher outside the pair being replaced, never the webbridge at the
// watched path. A staged pair is copied into the instance's private state and
// activated under that launcher, so a unit that named the watched webbridge
// would start an old build, or a half-written one.
//
// The unmanaged render is the control: it still starts the webbridge the unit
// was installed with, byte for byte, because an install that predates managed
// generations must keep working.
func TestTheUnitOfAManagedSpecStartsTheStableLauncher(t *testing.T) {
	direct := awkwardSpec()
	managed := direct.WithLauncher()

	wantLauncher := LauncherPath(direct.Paths.Dir)
	if managed.Command()[0] != wantLauncher {
		t.Fatalf("managed argv starts %q, want the launcher %q", managed.Command()[0], wantLauncher)
	}
	if direct.Command()[0] != direct.Webbridge {
		t.Fatalf("unmanaged argv starts %q, want the webbridge %q", direct.Command()[0], direct.Webbridge)
	}

	// systemd: the program word of ExecStart is the launcher, quoted the same
	// way every other word is, and the watched webbridge is only an argument
	// after the separator.
	unit := string(SystemdUnit(managed))
	var execStart string
	for _, line := range strings.Split(unit, "\n") {
		if strings.HasPrefix(line, "ExecStart=") {
			execStart = strings.TrimPrefix(line, "ExecStart=")
			break
		}
	}
	if execStart == "" {
		t.Fatalf("the managed unit has no ExecStart:\n%s", unit)
	}
	if want := `"` + wantLauncher + `"`; !strings.HasPrefix(execStart, want+" ") {
		t.Errorf("ExecStart starts %q, want the launcher %q:\n%s", execStart, wantLauncher, unit)
	}
	if !strings.Contains(execStart, "-- "+`"`+systemdQuote(direct.Webbridge)+`"`) {
		// systemdQuote is the renderer's own escaping; compare through it so a
		// path with a quote does not make this assertion about escaping.
		if !strings.Contains(execStart, `"--"`) || !strings.Contains(execStart, direct.Webbridge) {
			t.Errorf("ExecStart does not carry the original service arguments after --:\n%s", execStart)
		}
	}

	// launchd: ProgramArguments[0] is the launcher. plistStrings is
	// document-order, and the Label is the first string.
	values := plistStrings(t, string(LaunchdPlist(managed)))
	if len(values) < 3 {
		t.Fatalf("the managed plist holds %d strings:\n%s", len(values), string(LaunchdPlist(managed)))
	}
	if values[1] != wantLauncher {
		t.Errorf("ProgramArguments starts %q, want the launcher %q", values[1], wantLauncher)
	}
	if values[1] == direct.Webbridge {
		t.Errorf("ProgramArguments starts the watched webbridge %q", direct.Webbridge)
	}

	// Two renders of one spec are identical: the launcher is carried, not
	// derived again from whatever is on disk.
	if again := string(SystemdUnit(managed)); again != unit {
		t.Errorf("two renders of the managed spec differ")
	}
}

// decodeAll reads the whole document as tokens, which is what "parses as
// XML" means here.
func decodeAll(doc string) error {
	dec := xml.NewDecoder(bytes.NewReader([]byte(doc)))
	for {
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// plistStrings is every <string> element's text, in document order.
func plistStrings(t *testing.T, doc string) []string {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(doc))
	var out []string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("the plist does not parse: %v", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "string" {
			continue
		}
		var text string
		if err := dec.DecodeElement(&text, &start); err != nil {
			t.Fatalf("decode <string>: %v", err)
		}
		out = append(out, text)
	}
}
