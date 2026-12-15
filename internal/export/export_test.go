package export

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/redact"
	"marshal/internal/tools/registry"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

func TestRenderProducesSelfContainedHTML(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "Fix the **parser** bug", session.ContentTypePlain)
	state.AddMessageFinal(session.RoleAssistant, "Patched `protocol.go`.", session.ContentTypeMarkdown)
	state.LogToolCall(registry.AuditEvent{ToolName: "file.read", ResultSummary: "read protocol.go"})

	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	if !strings.Contains(s, "<!DOCTYPE html>") {
		t.Fatal("missing DOCTYPE")
	}
	if !strings.Contains(s, "Patched") {
		t.Fatal("assistant content missing")
	}
	if !strings.Contains(s, "<details") {
		t.Fatal("collapsible tool-call section missing")
	}
	if strings.Contains(s, "http://") || strings.Contains(s, "https://") {
		t.Fatal("export references external URLs (must be self-contained)")
	}
}

func TestWriteCreatesFile(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "hi", session.ContentTypePlain)
	dir := t.TempDir()
	path := filepath.Join(dir, "out.html")
	if err := Write(state, path, false); err != nil {
		t.Fatalf("Write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("file not created: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("export file is empty")
	}
}

func TestRenderEscapesExternalURL(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "Visit https://example.com for details", session.ContentTypeMarkdown)
	state.AddMessage(session.RoleUser, "**bold** <script>alert(1)</script>", session.ContentTypeMarkdown)
	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)

	lower := strings.ToLower(s)
	for _, banned := range []string{"<script", "<iframe", "<object", "<embed", "onerror=", "onload="} {
		if strings.Contains(lower, banned) {
			t.Fatalf("export contains script-execution vector %q: %s", banned, s)
		}
	}
}

func TestSafeParserOmitsRawHTML(t *testing.T) {
	md := goldmark.New(goldmark.WithParser(safeParser()))
	for _, name := range []string{
		"<script>alert(1)</script>",
		"<iframe src=\"https://evil.example.com\"></iframe>",
		"<img src=x onerror=alert(1)>",
		"<svg onload=alert(1)>",
		"hello\n\n<script>alert(1)</script>\n\nworld",
	} {
		var sb strings.Builder
		if err := md.Convert([]byte(name), &sb); err != nil {
			t.Fatalf("convert %q: %v", name, err)
		}
		out := strings.ToLower(sb.String())
		// After disabling raw HTML parsing, goldmark must not emit
		// unescaped active tags. It may emit the input as escaped
		// text (e.g. &lt;script&gt;) — that is acceptable.
		for _, banned := range []string{"<script", "<iframe", "<img", "<svg", "<object", "<embed", "<link", "<style"} {
			if strings.Contains(out, banned) {
				t.Fatalf("safeParser emitted active raw HTML %q for input %q (output: %s)", banned, name, sb.String())
			}
		}
	}
}

func TestSafeParserProducesNoRawHTMLNodes(t *testing.T) {
	inputs := []string{
		"<script>alert(1)</script>",
		"hello\n\n<div>x</div>\n\nworld",
		"inline <em>nested</em> <b>raw</b> tail",
		"raw inline <span onclick='evil()'>x</span> tail",
		"<script type=\"text/javascript\">alert(1)</script>",
	}
	for _, src := range inputs {
		doc := safeParser().Parse(text.NewReader([]byte(src)))
		if hasRawHTML(doc) {
			t.Fatalf("safeParser produced RawHTML/HTMLBlock AST nodes for input %q", src)
		}
	}
}

// TestDefaultParserProducesRawHTMLNodes is a documentation/regression
// test: it shows that the goldmark default parser (which is what was used
// before the XSS fix) DOES produce ast.RawHTML and ast.HTMLBlock nodes
// for raw-HTML inputs. Those nodes are neutralised by goldmark's default
// HTML renderer (which substitutes "<!-- raw HTML omitted -->"), but the
// parser still constructs the dangerous AST. Removing the raw-HTML
// parsers at the parser layer (as safeParser does) means no such AST
// nodes ever exist, so any future renderer change or extension that
// enabled unsafe emission could not re-introduce the XSS.
func TestDefaultParserProducesRawHTMLNodes(t *testing.T) {
	defaultParser := goldmark.New().Parser()
	inputs := []string{
		"<script>alert(1)</script>",
		"hello\n\n<div>x</div>\n\nworld",
		"raw inline <span onclick='evil()'>x</span> tail",
	}
	sawRaw := false
	for _, src := range inputs {
		doc := defaultParser.Parse(text.NewReader([]byte(src)))
		if hasRawHTML(doc) {
			sawRaw = true
		}
	}
	if !sawRaw {
		t.Fatal("expected goldmark default parser to produce at least one RawHTML/HTMLBlock node; threat model assumption invalid")
	}
}

func hasRawHTML(n ast.Node) bool {
	found := false
	_ = ast.Walk(n, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if _, ok := n.(*ast.RawHTML); ok {
			found = true
			return ast.WalkStop, nil
		}
		if _, ok := n.(*ast.HTMLBlock); ok {
			found = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

func TestRenderRedactsSecretsWhenEnabled(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", session.ContentTypePlain)
	html, err := Render(state, true)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(string(html), "wJalrXUtnFEMI") {
		t.Fatal("secret survived redaction in export")
	}
	if !strings.Contains(string(html), redact.MaskToken) {
		t.Fatal("redaction marker absent")
	}
}

// TestRenderRendersReasoningAsMarkdown guards the Reasoning/ContentHTML
// asymmetry: thinking text is rendered through the same markdown pipeline as
// content, so markdown in reasoning (e.g. bold) is rendered rather than
// escaped as plain text.
func TestRenderRendersReasoningAsMarkdown(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.BeginStreaming()
	state.AppendThinking("I should use **bold** reasoning")
	state.AddMessageFinal(session.RoleAssistant, "done", session.ContentTypePlain)

	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	// The bold markdown in reasoning must be rendered as <strong>, not
	// escaped as literal "**bold**".
	if !strings.Contains(s, "<strong>bold</strong>") {
		t.Fatalf("reasoning markdown not rendered:\n%s", s)
	}
	if strings.Contains(s, "**bold**") {
		t.Fatalf("reasoning markdown escaped as plain text:\n%s", s)
	}
}

func TestRenderRedactsReasoningAndToolSummaryAndError(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})

	state.BeginStreaming()
	state.AppendThinking("I should use DB_PASSWORD=hunter2")
	state.AddMessageFinal(session.RoleAssistant, "done", session.ContentTypePlain)

	state.LogToolCall(registry.AuditEvent{
		ToolName:      "shell.run",
		Args:          []byte(`{"command":"echo done"}`),
		ResultSummary: "output: GITHUB_TOKEN=ghp_1234567890abcdef and xoxb-1234567890-ABC",
		Error:         "failed: DB_PASSWORD=hunter2",
	})

	html, err := Render(state, true)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	out := string(html)
	for _, secret := range []string{"hunter2", "ghp_1234567890abcdef", "xoxb-1234567890-ABC"} {
		if strings.Contains(out, secret) {
			t.Fatalf("secret %q survived redaction in export", secret)
		}
	}
	if !strings.Contains(out, redact.MaskToken) {
		t.Fatal("redaction marker absent")
	}
}

func TestExportRendersToolContentAsCode(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	// A tool result containing "# Comment" should not become an <h1>.
	state.AddMessage(session.RoleAssistant, "# Not a heading\n\ncode: here", session.ContentTypeCode)
	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	// The content must be wrapped in a <pre><code> block, not turned into
	// a markdown heading. (The page template legitimately emits an <h1> for
	// the session title, so assert specifically that the code content did
	// not become its own heading element.)
	if strings.Contains(s, "<h1>Not a heading</h1>") {
		t.Fatalf("code content rendered as heading (markdown mangling):\n%s", s)
	}
	if !strings.Contains(s, "<pre><code># Not a heading") {
		t.Fatalf("code content not wrapped in a <pre><code> block:\n%s", s)
	}
	if !strings.Contains(s, "Not a heading") {
		t.Fatalf("code content missing from export:\n%s", s)
	}
}

// TestExportCodeContentWithBackticks guards against fenced-code wrapping
// breaking when the content itself contains literal backticks. Code-like
// content is rendered as an escaped <pre><code> block, so backticks in the
// content must survive verbatim rather than being interpreted as fence
// markers.
func TestExportCodeContentWithBackticks(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleAssistant, "```\ncode with `backticks`\n```", session.ContentTypeCode)
	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	// The literal backticks must survive inside the code block.
	if !strings.Contains(s, "`backticks`") {
		t.Fatalf("literal backticks lost from code content:\n%s", s)
	}
	// The content must be a single <pre><code> block, not split by fence
	// interpretation.
	if !strings.Contains(s, "<pre><code>```") {
		t.Fatalf("code content not wrapped in a <pre><code> block:\n%s", s)
	}
}

func TestExportRedactsUsage(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "hi", session.ContentTypePlain)
	// Include a secret-bearing value in the usage string.
	state.AddMessageFinalWithUsage(session.RoleAssistant, "done", session.ContentTypeMarkdown, 2, "model: gpt-4o, API_KEY=sk-proj-1234567890abcdef")
	html, err := Render(state, true)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	if strings.Contains(s, "sk-proj-1234567890abcdef") {
		t.Fatalf("secret in usage field survived redaction:\n%s", s)
	}
}

func sessionMinimalConfig() config.Config {
	return config.Default()
}

func zeroTime() time.Time { return time.Time{} }

// TestRenderIncludesUsageLine: per-turn token usage stored on the final
// assistant message must appear in the export's .usage block (session
// postmortem 2026-08-06, finding 3).
func TestRenderIncludesUsageLine(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "hi", session.ContentTypePlain)
	state.AddMessageFinalWithUsage(session.RoleAssistant, "done", session.ContentTypeMarkdown, 2, "12k prompt + 3k completion tokens")

	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	if !strings.Contains(s, `class="usage"`) {
		t.Fatal("usage block missing from export")
	}
	// html/template escapes "+" as &#43;, so assert on the escaped-safe parts.
	if !strings.Contains(s, "12k prompt") || !strings.Contains(s, "3k completion tokens") {
		t.Fatal("usage text missing from export")
	}
}

// TestRenderOmitsUsageLineWhenEmpty: messages without recorded usage must
// not render an empty .usage block.
func TestRenderOmitsUsageLineWhenEmpty(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessageFinal(session.RoleAssistant, "done", session.ContentTypeMarkdown)

	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(string(html), `<div class="usage">`) {
		t.Fatal("empty usage block rendered")
	}
}

// TestRenderRedactsTitleAndIncludesCSP: the title is authored text like any
// other and lands in the exported document, so it is redacted with everything
// else. The document also carries a CSP that permits no script and no network
// resource, so the artifact cannot execute code or phone home when opened.
func TestRenderRedactsTitleAndIncludesCSP(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.SetTitleManual("debug AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY")
	state.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)

	html, err := Render(state, true)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	if strings.Contains(s, "wJalrXUtnFEMI") {
		t.Fatal("secret survived redaction in the title")
	}
	if !strings.Contains(s, redact.MaskToken) {
		t.Fatal("redaction marker absent from the redacted title")
	}

	const csp = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:">`
	if !strings.Contains(s, csp) {
		t.Fatalf("CSP meta tag missing:\n%s", s)
	}
	for _, banned := range []string{"script-src", "connect-src", "unsafe-eval"} {
		if strings.Contains(s, banned) {
			t.Fatalf("CSP allows %q", banned)
		}
	}
}

// TestWriteUnredactedUses0600: an unredacted export can hold credentials
// verbatim, so it is not world-readable — including when the target file
// already existed with a looser mode.
func TestWriteUnredactedUses0600(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	state.AddMessage(session.RoleUser, "hi", session.ContentTypePlain)
	dir := t.TempDir()

	path := filepath.Join(dir, "fresh.html")
	if err := Write(state, path, false); err != nil {
		t.Fatalf("Write: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("unredacted export mode = %o, want 600", perm)
	}

	// An existing file with a looser mode is tightened, not left as it was.
	existing := filepath.Join(dir, "existing.html")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(existing, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Write(state, existing, false); err != nil {
		t.Fatalf("Write over existing: %v", err)
	}
	info, err = os.Stat(existing)
	if err != nil {
		t.Fatalf("stat existing: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("existing export mode = %o, want 600", perm)
	}
}

// TestRenderDropsSVGDataImage: `data:image/svg+xml` is markup, not a bitmap;
// an export renders model-authored markdown, so such an image is dropped while
// a raster data image is kept.
func TestRenderDropsSVGDataImage(t *testing.T) {
	state := session.New(sessionMinimalConfig(), "/repo", zeroTime(), session.Persistence{})
	svg := "![x](data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=)"
	png := "![y](data:image/png;base64,iVBORw0KGgo=)"
	state.AddMessage(session.RoleUser, "**a** "+svg, session.ContentTypeMarkdown)
	state.AddMessage(session.RoleUser, "**b** "+png, session.ContentTypeMarkdown)

	html, err := Render(state, false)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	s := string(html)
	if strings.Contains(s, "image/svg+xml") {
		t.Fatalf("SVG data image survived:\n%s", s)
	}
	if !strings.Contains(s, "image/png") {
		t.Fatalf("raster data image was dropped:\n%s", s)
	}
}
