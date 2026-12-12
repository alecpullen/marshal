// Package redact masks secret-bearing values in rendered text for safe export
// (docs/12 F15 R2). The config flag privacy.redact_secrets gates it. This is
// a content scanner; the sandbox's env-key scrubber (internal/sandbox) is a
// separate, narrower mechanism for exec env. Key-name checks now delegate to
// envutil.IsSecretKey so the export redactor agrees with the sandbox.
package redact

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"marshal/internal/sandbox/envutil"
)

// MaskToken is the placeholder substituted for any redacted value.
const MaskToken = "[REDACTED]"

// assignmentStart matches the start of a new `KEY=value` or `KEY: value`
// assignment. Used to bound a secret value so a subsequent assignment on the
// same line is not swallowed into the preceding value.
var assignmentStart = regexp.MustCompile(`\b[A-Za-z0-9_]+\s*[:=]`)

// maxSecretWords bounds how many whitespace-delimited words a secret value
// may span. Secret values can contain spaces (e.g. "API_KEY=my secret key
// here"), but capturing to end-of-line would swallow trailing prose and any
// subsequent KEY=value pairs on the same line. The bound is a deliberate
// tradeoff: a multi-word passphrase longer than this leaks its tail, but
// token-shaped secrets (ghp_, sk-, etc.) are still caught by the sigil
// patterns in highEntropyToken even when they fall beyond the bound.
const maxSecretWords = 4

// boundValue truncates a captured secret value to at most maxSecretWords
// words and stops at the next KEY= assignment, so surrounding content on the
// same line survives redaction. The returned value is always a byte prefix of
// val, so callers can recover the trailing content with val[len(bounded):].
func boundValue(val string) string {
	// Stop at the next assignment (KEY= or KEY:), if any, so an adjacent
	// pair like "API_KEY=foo GITHUB_TOKEN=bar" keeps the second pair.
	if idx := assignmentStart.FindStringIndex(val); idx != nil && idx[0] > 0 {
		val = val[:idx[0]]
	}
	// Bound to a small number of words, preserving the original whitespace so
	// the result remains a byte prefix of the input.
	return truncateToWords(val, maxSecretWords)
}

// truncateToWords returns the longest byte prefix of val containing at most
// maxWords whitespace-delimited words. Word boundaries follow unicode.IsSpace
// so the result agrees with strings.Fields (which splits on all Unicode
// whitespace, not just space and tab). The returned value is always a byte
// prefix of val, so callers can recover the trailing content with
// val[len(bounded):].
func truncateToWords(val string, maxWords int) string {
	if maxWords <= 0 {
		return ""
	}
	words := 0
	inWord := false
	for i, r := range val {
		if unicode.IsSpace(r) {
			inWord = false
			continue
		}
		if !inWord {
			words++
			inWord = true
			if words > maxWords {
				return val[:i]
			}
		}
	}
	return val
}

// highEntropyToken matches common token sigils so bare tokens in logs/prompts
// are masked even when no KEY= form is present. Assembled from named parts
// rather than one long literal so a missing vendor is easy to spot.
//
// Only credentials belong here. Stripe's pk_live_* publishable keys are
// deliberately absent: they are designed to ship in client code, and masking
// them would corrupt legitimate transcripts for no gain.
//
// The trailing [^\w\s]* consumes adjacent punctuation (",", ".", ";", "!")
// so that "token," or "token." is fully redacted rather than leaving the
// punctuation exposed after the mask. Whitespace is deliberately excluded
// from that class so a token followed by prose is not merged into the next
// word, and a token at end-of-line does not swallow the newline.
var highEntropyToken = regexp.MustCompile(`(?i)\b(` + strings.Join([]string{
	// OpenAI / Anthropic (covers sk-ant-, sk-proj-).
	`sk-[A-Za-z0-9_-]{16,}`,
	// GitHub personal, OAuth, user-to-server, server-to-server, fine-grained.
	`ghp_[A-Za-z0-9]{20,}`,
	`gho_[A-Za-z0-9]{20,}`,
	`ghu_[A-Za-z0-9]{20,}`,
	`ghs_[A-Za-z0-9]{20,}`,
	`github_pat_[A-Za-z0-9_]{20,}`,
	// AWS access key ID.
	`AKIA[0-9A-Z]{12,}`,
	// GitLab personal access token.
	`glpat-[A-Za-z0-9_-]{16,}`,
	// Slack bot/user/app/refresh/legacy tokens.
	`xox[baprs]-[A-Za-z0-9-]{10,}`,
	// Stripe secret and restricted keys, and webhook signing secrets. The
	// separator is an underscore, so the sk- branch above never matched
	// these.
	`[sr]k_(?:live|test)_[A-Za-z0-9]{16,}`,
	`whsec_[A-Za-z0-9]{16,}`,
	// Google API keys: the AIza sigil plus 35 payload characters. Bounded
	// below but not above — a strict {35} combined with the trailing \b
	// would match nothing at all on a longer payload, silently leaking the
	// very thing this pattern exists to catch.
	`AIza[A-Za-z0-9_-]{35,}`,
}, "|") + `)[^\w\s]*`)

// assignmentHead matches the start of one `KEY=value` / `KEY: value`
// assignment: the key, optionally wrapped in quotes (a JSON object key like
// `"api_key":"secret"`, or a quoted .env key), the operator, and the spaces
// around them. An opening quote on the value is consumed too, so a quoted
// value can be bounded at its closing quote.
//
// It matches a head only — never the value — so a line's assignments are
// found independently and one pass can visit them all. The previous pattern
// captured `(.+)` to end of line, which both hid the assignments behind the
// first one and forced the caller to re-scan the remainder recursively.
var assignmentHead = regexp.MustCompile(`(?i)\b"?([A-Za-z0-9_]+)"?\s*([:=])\s*"?`)

// minOpaqueBearerLen is the shortest value masked after `Bearer`. Short words
// are prose ("Bearer token"), not credentials.
const minOpaqueBearerLen = 8

// minOpaqueBearerProseLen is the length at which a run of letters after
// `Bearer` is masked even though it carries no digit or separator: a bare
// word that long is a credential, not prose.
const minOpaqueBearerProseLen = 20

// bearerToken matches `Bearer <token>` whatever the token's shape: a JWT's
// three dot-separated segments, and an opaque access token with none. The
// three-segment-only pattern it replaces left an opaque token — the common
// shape for a service credential — in the clear. The token is a capture group
// so maskBearerTokens can tell a credential from an ordinary word.
var bearerToken = regexp.MustCompile(`(?i)\bBearer\s+([A-Za-z0-9._~+/=-]{8,})`)

// privateKeyBlock matches PEM-encoded private-key blocks (including RSA, EC,
// DSA, and OpenSSH variants). The (?s) flag lets `.` match newlines so the
// entire block is replaced.
var privateKeyBlock = regexp.MustCompile(`(?is)-----BEGIN(?:\s+(?:RSA|EC|DSA|OPENSSH))? PRIVATE KEY-----.*?-----END(?:\s+(?:RSA|EC|DSA|OPENSSH))? PRIVATE KEY-----`)

// minLiteralSecretLen is the shortest value RegisterSecret will mask. Short
// values would match ordinary prose and corrupt transcripts for no security
// gain.
const minLiteralSecretLen = 8

// maxLiteralSecrets bounds the registry so a long-running process cannot grow
// it without limit.
const maxLiteralSecrets = 256

// literalSecrets holds exact secret values registered at runtime — currently
// env-resolved MCP header values. They carry no recognisable sigil, so the
// pattern passes below cannot find them; they are masked verbatim instead.
var (
	literalMu         sync.RWMutex
	literalSecrets    = map[string]struct{}{}
	literalGeneration atomic.Uint64
)

// Generation changes whenever the runtime literal registry changes. Derived
// text caches must validate this as well as their raw input, and must not tag
// text with a generation observed only after cleaning it.
func Generation() uint64 { return literalGeneration.Load() }

// RegisterSecret records a literal secret value so Secrets masks every
// occurrence of it. Values shorter than minLiteralSecretLen are ignored, and
// the registry stops growing at maxLiteralSecrets.
func RegisterSecret(value string) {
	if len(value) < minLiteralSecretLen {
		return
	}
	literalMu.Lock()
	defer literalMu.Unlock()
	if len(literalSecrets) >= maxLiteralSecrets {
		return
	}
	if _, exists := literalSecrets[value]; exists {
		return
	}
	literalSecrets[value] = struct{}{}
	literalGeneration.Add(1)
}

// resetRegisteredSecrets clears the registry. Tests use it to isolate cases.
func resetRegisteredSecrets() {
	literalMu.Lock()
	defer literalMu.Unlock()
	literalSecrets = map[string]struct{}{}
	literalGeneration.Add(1)
}

// maskRegisteredSecrets replaces every registered literal secret with
// MaskToken. Longest values are replaced first so a secret that contains
// another registered secret is masked whole rather than partially.
func maskRegisteredSecrets(text string) string {
	literalMu.RLock()
	values := make([]string, 0, len(literalSecrets))
	for v := range literalSecrets {
		values = append(values, v)
	}
	literalMu.RUnlock()

	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, v := range values {
		text = strings.ReplaceAll(text, v, MaskToken)
	}
	return text
}

// Secrets returns text with secret-bearing values replaced by MaskToken. It is
// conservative: it only masks values adjacent to known bearer keys/sigils, so
// ordinary prose and code are untouched.
//
// The assignment pass visits every KEY=value / KEY: value head on a line
// independently, so a non-secret assignment earlier on the line cannot hide a
// secret one later on it, and each byte of the text is examined a fixed number
// of times. The token sigil, bearer and PEM passes then run once over the
// whole text.
func Secrets(text string) string {
	text = maskAssignments(text)
	text = highEntropyToken.ReplaceAllString(text, MaskToken)
	text = maskBearerTokens(text)
	text = privateKeyBlock.ReplaceAllString(text, MaskToken)
	return maskRegisteredSecrets(text)
}

// maskBearerTokens masks the token after every `Bearer` that looks like a
// credential. An ordinary word is left alone: "Bearer authentication is
// required" is prose, not a token.
func maskBearerTokens(text string) string {
	return bearerToken.ReplaceAllStringFunc(text, func(match string) string {
		sub := bearerToken.FindStringSubmatch(match)
		if len(sub) < 2 || !looksLikeOpaqueToken(sub[1]) {
			return match
		}
		return strings.Replace(match, sub[1], MaskToken, 1)
	})
}

// looksLikeOpaqueToken reports whether tok is credential-shaped rather than an
// ordinary word: it carries a digit or a separator, or is long enough that a
// bare word is implausible prose.
func looksLikeOpaqueToken(tok string) bool {
	if len(tok) >= minOpaqueBearerProseLen {
		return true
	}
	for _, r := range tok {
		letter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter {
			// A digit or one of the separator characters after "Bearer".
			return true
		}
	}
	return false
}

// maskAssignments runs the assignment pass over each line of text. The pass is
// per line because a value never spans one: a value is bounded by the next
// assignment or by maxSecretWords, and crossing a newline would let a
// multi-word value swallow the start of the next line.
func maskAssignments(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for {
		line := text
		sep := ""
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			line, sep, text = text[:i], "\n", text[i+1:]
		} else {
			text = ""
		}
		b.WriteString(maskLineAssignments(line))
		b.WriteString(sep)
		if text == "" {
			return b.String()
		}
	}
}

// maskLineAssignments masks the value of every secret-bearing assignment on
// one line and leaves everything else byte-for-byte intact.
func maskLineAssignments(line string) string {
	heads := assignmentHead.FindAllStringSubmatchIndex(line, -1)
	if len(heads) == 0 {
		return line
	}
	var b strings.Builder
	b.Grow(len(line))
	pos := 0
	for _, h := range heads {
		keyStart, keyEnd := h[2], h[3]
		// The head match ends after the operator and any spaces, plus the
		// opening quote of a quoted value.
		valueStart := h[1]
		if valueStart < pos {
			// A previous value already covered this head.
			continue
		}
		if !envutil.IsSecretKey(line[keyStart:keyEnd]) {
			// The key is not secret, but a later assignment on the line may be,
			// and the value is left exactly as written.
			continue
		}
		quoted := valueStart > 0 && line[valueStart-1] == '"'
		valueEnd := valueSpanEnd(line, valueStart, quoted)
		if valueEnd <= valueStart {
			// An assignment with no value at all ("DB_PASSWORD=") gains no
			// mask: the base scanner required a value too.
			continue
		}
		// Everything from the last masked value to this one is copied
		// verbatim — key, quotes, operator, spacing — so a JSON object or a
		// .env line stays well formed around the mask.
		b.WriteString(line[pos:valueStart])
		b.WriteString(MaskToken)
		pos = valueEnd
	}
	b.WriteString(line[pos:])
	return b.String()
}

// valueSpanEnd returns the end of the value that begins at valueStart.
//
// A quoted value ends at its closing quote, so a JSON object stays well formed
// around the mask; a backslash-escaped quote inside it is part of the value.
// An unquoted one is bounded by boundValue, so trailing prose survives and a
// URL or DSN value — whose own "postgres:" or "arn:" prefix looks like an
// assignment — is still masked whole: boundValue ignores an assignment that
// starts the value, so the value's own prefix never bounds it.
func valueSpanEnd(line string, valueStart int, quoted bool) int {
	if !quoted {
		return valueStart + len(boundValue(line[valueStart:]))
	}
	for i := valueStart; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++ // the escaped byte is part of the value
		case '"':
			return i
		}
	}
	return len(line)
}
