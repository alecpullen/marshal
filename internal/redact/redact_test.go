package redact

import (
	"strings"
	"testing"
	"time"
)

func TestSecretsMasksAWSKey(t *testing.T) {
	in := "AWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY and more"
	out := Secrets(in)
	if out == in {
		t.Fatal("AWS secret not redacted")
	}
	if contains(out, "wJalrXUtnFEMI") {
		t.Fatalf("secret value survived redaction: %q", out)
	}
}

func TestSecretsMasksGenericKeyAssignments(t *testing.T) {
	in := "OPENAI_API_KEY=sk-proj-1234567890abcdefGHIJ and GITHUB_TOKEN=ghp_abcdef1234"
	out := Secrets(in)
	if contains(out, "sk-proj-1234567890abcdef") || contains(out, "ghp_abcdef1234") {
		t.Fatalf("token values survived: %q", out)
	}
}

func TestSecretsLeavesNormalText(t *testing.T) {
	in := "The function parseAction lives in internal/agent/protocol.go."
	out := Secrets(in)
	if out != in {
		t.Fatalf("normal text altered: %q", out)
	}
}

func TestSecretsMasksGenericSecretKeyNames(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"DB_PASSWORD", "DB_PASSWORD=hunter2", "hunter2"},
		{"API_KEY suffix", "MY_API_KEY=sk-proj-1234567890abcdef", "sk-proj-1234567890abcdef"},
		{"TOKEN suffix", "SLACK_TOKEN=xoxb-1234567890-abc", "xoxb-1234567890-abc"},
		{"SECRET substring", "CLIENT_SECRET=abcdef123", "abcdef123"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Secrets(tc.input)
			if contains(out, tc.secret) {
				t.Fatalf("secret value survived: %q", out)
			}
			if !contains(out, MaskToken) {
				t.Fatalf("redaction marker absent: %q", out)
			}
		})
	}
}

func TestSecretsMasksAdditionalTokenSigils(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"github oauth", "token is gho_abcdefghijklmnopqrst", "gho_abcdefghijklmnopqrst"},
		{"github user", "token is ghu_abcdefghijklmnopqrst", "ghu_abcdefghijklmnopqrst"},
		{"github server", "token is ghs_abcdefghijklmnopqrst", "ghs_abcdefghijklmnopqrst"},
		{"github pat", "token is github_pat_abc123def456ghi7890123456", "github_pat_abc123def456ghi7890123456"},
		{"slack bot", "token is xoxb-1234567890-ABCDEF", "xoxb-1234567890-ABCDEF"},
		{"bearer jwt", "Authorization: Bearer eyJhbGciOiJIUz.eyJzdWIiOiIxMjM.SflKxwRJSMeKKF2QT4f", "eyJhbGciOiJIUz.eyJzdWIiOiIxMjM.SflKxwRJSMeKKF2QT4f"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Secrets(tc.input)
			if contains(out, tc.secret) {
				t.Fatalf("token survived: %q", out)
			}
			if !contains(out, MaskToken) {
				t.Fatalf("redaction marker absent: %q", out)
			}
		})
	}
}

// TestSecretsMasksVendorTokensWithoutAssignment covers sigils that used to
// pass through as bare tokens. Stripe separates its prefix with an
// underscore, so the sk- branch never matched it, and Google's AIza keys had
// no branch at all. Both were only caught in KEY=value form.
func TestSecretsMasksVendorTokensWithoutAssignment(t *testing.T) {
	var (
		stripeSecret     = synthSecret("sk"+"_live_", 24)
		stripeTest       = synthSecret("sk"+"_test_", 24)
		stripeRestricted = synthSecret("rk"+"_live_", 24)
		stripeWebhook    = synthSecret("whsec"+"_", 24)
		// 35 payload characters: the real Google API key length.
		googleKey = synthSecret("AI"+"za", 35)
		// One character longer, to prove a longer payload still masks.
		googleKeyOverlong = synthSecret("AI"+"za", 36)
		slackUser         = synthSecret("xox"+"p-", 20)
		slackApp          = synthSecret("xox"+"a-", 20)
	)
	cases := []struct {
		name   string
		input  string
		secret string
	}{
		{"stripe secret", "charge failed for " + stripeSecret, stripeSecret},
		{"stripe test", "using " + stripeTest + " here", stripeTest},
		{"stripe restricted", "using " + stripeRestricted + " here", stripeRestricted},
		{"stripe webhook", "signing with " + stripeWebhook, stripeWebhook},
		{"google api key", "maps call used " + googleKey, googleKey},
		{"google api key overlong", "key " + googleKeyOverlong + " here", googleKeyOverlong},
		{"slack user", "token is " + slackUser, slackUser},
		{"slack app", "token is " + slackApp, slackApp},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Secrets(tc.input)
			if contains(out, tc.secret) {
				t.Fatalf("token survived: %q", out)
			}
			if !contains(out, MaskToken) {
				t.Fatalf("redaction marker absent: %q", out)
			}
		})
	}
}

// TestSecretsLeavesPublishableAndProseAlone guards the other direction: the
// new branches must not mask values that are meant to be readable.
func TestSecretsLeavesPublishableAndProseAlone(t *testing.T) {
	cases := []string{
		// Stripe publishable keys are designed to ship in client code.
		"the publishable key " + synthSecret("pk"+"_live_", 24) + " is fine to commit",
		// Too short to be a Google key (35 payload chars required).
		"identifier " + synthSecret("AI"+"za", 8) + " is not a credential",
		"see internal/redact/redact.go for the sk- prefix handling",
	}
	for _, in := range cases {
		if out := Secrets(in); out != in {
			t.Errorf("text altered:\n in  = %q\n out = %q", in, out)
		}
	}
}

func TestSecretsMasksPEMPrivateKey(t *testing.T) {
	in := "before\n-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----\nafter"
	out := Secrets(in)
	if contains(out, "abc123") {
		t.Fatalf("PEM key body survived: %q", out)
	}
	if !contains(out, MaskToken) {
		t.Fatalf("redaction marker absent: %q", out)
	}
	if !contains(out, "before") || !contains(out, "after") {
		t.Fatalf("surrounding text altered: %q", out)
	}
}

func TestSecretsHandlesSpacesInSecrets(t *testing.T) {
	// A secret value containing spaces should be fully redacted, not
	// partially redacted by splitting on whitespace (which would leave the
	// remainder of the value — e.g. "secret key here" — visible).
	in := "API_KEY=my secret key here"
	out := Secrets(in)
	if out != "API_KEY="+MaskToken {
		t.Fatalf("secret with spaces not fully redacted: %q", out)
	}
	if contains(out, "secret") || contains(out, "key") {
		t.Fatalf("secret remainder survived redaction: %q", out)
	}
}

// TestSecretsDoesNotSwallowTrailingProse guards against over-redaction: the
// value capture must be bounded so that prose or subsequent KEY=value pairs
// on the same line survive. A naive "rest of line" capture would swallow
// everything after the first secret.
func TestSecretsDoesNotSwallowTrailingProse(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		kept   string
		secret string
	}{
		// A multi-word secret is fully redacted, but prose beyond the
		// bounded value survives.
		{"trailing prose", "API_KEY=my secret key here and the deploy finished", "and the deploy finished", "my secret key here"},
		// An adjacent secret pair is redacted, not swallowed into the first
		// value; the second key survives.
		{"adjacent pair", "API_KEY=foo GITHUB_TOKEN=bar", "GITHUB_TOKEN=", "foo"},
		// A single-word token followed by more than the bounded number of
		// prose words keeps the overflow prose.
		{"overflow prose", "GITHUB_TOKEN=ghp_abcdef1234567890 then the build passed successfully", "successfully", "ghp_abcdef1234567890"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Secrets(tc.input)
			if contains(out, tc.secret) {
				t.Fatalf("secret %q survived redaction: %q", tc.secret, out)
			}
			if !contains(out, tc.kept) {
				t.Fatalf("trailing content %q was swallowed: %q", tc.kept, out)
			}
		})
	}
}

// TestSecretsHandlesUnicodeWhitespaceInSecrets guards the word-boundary
// logic: a secret value separated by non-ASCII whitespace (e.g. NBSP) must
// still be bounded to maxSecretWords so trailing prose survives, and the
// bounded value must be fully redacted.
func TestSecretsHandlesUnicodeWhitespaceInSecrets(t *testing.T) {
	// NBSP-separated words. The value is bounded to 4 words; the trailing
	// prose must survive.
	in := "API_KEY=my\u00a0secret\u00a0key\u00a0here and the deploy finished"
	out := Secrets(in)
	if contains(out, "secret") || contains(out, "key") {
		t.Fatalf("secret remainder survived redaction: %q", out)
	}
	if !contains(out, "and the deploy finished") {
		t.Fatalf("trailing prose swallowed with NBSP-separated secret: %q", out)
	}
	if !contains(out, MaskToken) {
		t.Fatalf("redaction marker absent: %q", out)
	}
}

func TestSecretsTrailingPunctuationRedacted(t *testing.T) {
	// A high-entropy token followed by punctuation should have the
	// punctuation consumed, not left exposed after the mask.
	input := "the key is sk-abc123def456ghi789jkl012mno345pqr678, and that's it"
	got := Secrets(input)
	if strings.Contains(got, ",") {
		t.Errorf("trailing punctuation survived redaction: %s", got)
	}
	if strings.Contains(got, "sk-abc123") {
		t.Errorf("secret token survived redaction: %s", got)
	}
}

// TestRegisterSecretMasksLiteralValues covers the runtime registry used for
// env-resolved MCP header values, which carry no recognisable sigil and so
// are invisible to the pattern passes.
func TestRegisterSecretMasksLiteralValues(t *testing.T) {
	resetRegisteredSecrets()
	t.Cleanup(resetRegisteredSecrets)

	const token = "opaque-header-token-value"
	RegisterSecret(token)

	in := "sending Authorization: Bearer " + token + " to the server"
	out := Secrets(in)
	if contains(out, token) {
		t.Fatalf("registered secret survived redaction: %q", out)
	}
	if !contains(out, MaskToken) {
		t.Fatalf("redaction marker absent: %q", out)
	}
	if !contains(out, "to the server") {
		t.Fatalf("surrounding text altered: %q", out)
	}
}

func TestRegisterSecretIgnoresShortValues(t *testing.T) {
	resetRegisteredSecrets()
	t.Cleanup(resetRegisteredSecrets)

	RegisterSecret("short")
	in := "a short value in ordinary prose"
	if out := Secrets(in); out != in {
		t.Fatalf("short value should not be registered, got %q", out)
	}
}

func TestRegisterSecretMasksLongestFirst(t *testing.T) {
	resetRegisteredSecrets()
	t.Cleanup(resetRegisteredSecrets)

	RegisterSecret("abcdefgh")
	RegisterSecret("abcdefghijkl")
	out := Secrets("value abcdefghijkl here")
	if contains(out, "abcdefgh") {
		t.Fatalf("overlapping secrets left a fragment: %q", out)
	}
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}

// synthSecret builds a credential-shaped test fixture at runtime: a sigil
// followed by a generated alphanumeric payload of the given length.
//
// The sigils are deliberately written as split literals ("sk" + "_live_") and
// the payload is generated rather than typed. Realistic-looking fixtures are
// indistinguishable from live credentials to a secret scanner — Betterleaks
// flagged the previous inline literals as high-severity Stripe, GCP and Slack
// leaks — and a test file full of scanner alerts trains reviewers to wave
// those alerts through. Please don't "simplify" these back into contiguous
// literals.
//
// The payload alphabet is alphanumeric only, so it satisfies the token
// patterns in redact.go and keeps the \b boundaries at each end intact.
func synthSecret(sigil string, payloadLen int) string {
	const alphabet = "ABCdefGHIjkLMNopqRSTuvwxYZ0123456789"
	payload := make([]byte, payloadLen)
	for i := range payload {
		payload[i] = alphabet[i%len(alphabet)]
	}
	return sigil + string(payload)
}

// TestSecretsRedactsTrailingSecretAfterNonSecretAssignment covers the P0
// same-line bypass: the assignment pass used to capture to end of line, so when
// an earlier non-secret key matched, the whole original line — including a
// secret assignment later on it — was returned unmasked.
func TestSecretsRedactsTrailingSecretAfterNonSecretAssignment(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
		kept   string
	}{
		{"env pair", "host=db DB_PASSWORD=hunter2", "hunter2", "host=db"},
		{"prose key", "log: failed API_KEY=my-secret", "my-secret", "log: failed"},
		{"three assignments", "host=db port=5432 GITHUB_TOKEN=ghp_abcdef1234567890xyz", "ghp_abcdef1234567890xyz", "port=5432"},
		{"quoted json pair", `{"host":"db","api_key":"s3cr3t-value"}`, "s3cr3t-value", `"host":"db"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Secrets(tc.input)
			if contains(out, tc.secret) {
				t.Fatalf("secret %q survived redaction: %q", tc.secret, out)
			}
			if !contains(out, tc.kept) {
				t.Fatalf("non-secret content %q was lost: %q", tc.kept, out)
			}
			if !contains(out, MaskToken) {
				t.Fatalf("redaction marker absent: %q", out)
			}
		})
	}
}

// TestSecretsRedactsJSONKeyAndOpaqueBearer: tool arguments arrive as JSON, so
// a quoted key must be recognised, and an opaque (non-JWT) bearer token must be
// masked even though it has no dot-separated segments.
func TestSecretsRedactsJSONKeyAndOpaqueBearer(t *testing.T) {
	jsonArgs := `{"api_key":"sk-abcdef1234567890ABCDEF","model":"gpt"}`
	out := Secrets(jsonArgs)
	if contains(out, "sk-abcdef1234567890ABCDEF") {
		t.Fatalf("JSON-quoted key value survived: %q", out)
	}
	if !contains(out, `"model":"gpt"`) {
		t.Fatalf("unrelated JSON field was altered: %q", out)
	}

	opaque := "Authorization: Bearer abc123def456ghi789"
	out = Secrets(opaque)
	if contains(out, "abc123def456ghi789") {
		t.Fatalf("opaque bearer token survived: %q", out)
	}

	jwt := "Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	if out := Secrets(jwt); contains(out, "eyJhbGciOiJIUzI1NiJ9") {
		t.Fatalf("JWT survived: %q", out)
	}
}

// TestSecretsRedactsURLShapedValues guards the blocking regression in the
// assignment pass: a value whose own prefix looks like an assignment
// ("postgres://", "arn:aws:...", a key=value DSN) must be masked whole. The
// pass used to bound a value at the next head it found, and when the value's
// first token was itself such a head, the span was empty and the entire value
// was copied through after the mask.
func TestSecretsRedactsURLShapedValues(t *testing.T) {
	cases := []struct {
		name   string
		input  string
		secret string
		kept   string
	}{
		{"database url", "DATABASE_URL=postgres://app:s3cret@db:5432/app", "s3cret", "DATABASE_URL="},
		{"redis url", "REDIS_URL=redis://default:hunter2@cache:6379/0", "hunter2", "REDIS_URL="},
		{"json database url", `{"database_url":"postgres://app:s3cret@db:5432/app"}`, "s3cret", `"database_url"`},
		{"arn", "SECRET_ARN=arn:aws:secretsmanager:us-east-1:123:secret:x", "123:secret", "SECRET_ARN="},
		{"dsn", "DB_PASSWORD=host=db password=hunter2 sslmode=require", "hunter2", "DB_PASSWORD="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := Secrets(tc.input)
			if contains(out, tc.secret) {
				t.Fatalf("secret %q survived redaction: %q", tc.secret, out)
			}
			if !contains(out, MaskToken) {
				t.Fatalf("redaction marker absent: %q", out)
			}
			if tc.kept != "" && !contains(out, tc.kept) {
				t.Fatalf("key %q was lost: %q", tc.kept, out)
			}
		})
	}
}

// TestSecretsRedactsEscapedQuoteValue: a quoted value containing a
// backslash-escaped quote is masked whole, not up to the escaped quote.
func TestSecretsRedactsEscapedQuoteValue(t *testing.T) {
	in := `{"password": "ab\"cd"}`
	out := Secrets(in)
	if contains(out, "cd") {
		t.Fatalf("escaped-quote value leaked after the escape: %q", out)
	}
	if contains(out, `"password": ""`) {
		t.Fatalf("value not masked: %q", out)
	}
}

// TestSecretsKeepsJSONWellFormed: the mask replaces the value between its
// quotes, so the object still parses.
func TestSecretsKeepsJSONWellFormed(t *testing.T) {
	out := Secrets(`{"api_key":"s3cr3t"}`)
	if out != `{"api_key":"`+MaskToken+`"}` {
		t.Fatalf("JSON not well formed around the mask: %q", out)
	}
}

// TestSecretsLeavesBearerProseAlone guards the over-redaction nit: an ordinary
// word after "Bearer" is prose, not a token.
func TestSecretsLeavesBearerProseAlone(t *testing.T) {
	for _, in := range []string{
		"Bearer authentication is required",
		"the Bearer scheme is described below",
	} {
		if out := Secrets(in); out != in {
			t.Errorf("prose altered:\n in  = %q\n out = %q", in, out)
		}
	}
}

// TestSecretsLeavesEmptyAssignmentAlone: a key with no value gains no mask.
func TestSecretsLeavesEmptyAssignmentAlone(t *testing.T) {
	for _, in := range []string{"DB_PASSWORD=", "DB_PASSWORD= "} {
		if out := Secrets(in); out != in {
			t.Errorf("empty assignment altered:\n in  = %q\n out = %q", in, out)
		}
	}
}

// TestSecretsLinearTimeOnManyAssignments guards the cost of the assignment pass.
// It used to re-scan the remainder of the line for every assignment, which made
// one line with many assignments quadratic in the number of assignments — a
// cheap way to burn CPU and stack on a crafted log line.
func TestSecretsLinearTimeOnManyAssignments(t *testing.T) {
	const n = 4000
	var b strings.Builder
	for i := 0; i < n; i++ {
		// Alternate non-secret and secret assignments, so every secret one is
		// preceded by a non-secret head (the recursion trigger).
		b.WriteString("host=db DB_PASSWORD=hunter2")
		if i != n-1 {
			b.WriteString(" ")
		}
	}
	in := b.String()

	start := time.Now()
	out := Secrets(in)
	elapsed := time.Since(start)

	if contains(out, "hunter2") {
		t.Fatal("secret survived redaction in a long assignment line")
	}
	if strings.Count(out, MaskToken) != n {
		t.Fatalf("masked %d of %d assignments", strings.Count(out, MaskToken), n)
	}
	// Linear processing of ~100KB takes single-digit milliseconds; the old
	// quadratic pass took seconds. The bound is deliberately generous so a
	// loaded machine cannot make this flaky.
	if elapsed > 5*time.Second {
		t.Fatalf("redacting %d assignments took %v, want linear-ish time", n, elapsed)
	}
}
