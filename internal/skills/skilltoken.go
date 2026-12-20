package skills

import "strings"

// SkillToken is one word-start :<word> candidate in a prompt text: the name
// after the colon and the byte range the token covers (the ':' included).
type SkillToken struct {
	Name  string
	Start int
	End   int
}

// ScanSkillTokens returns every word-start :<word> candidate in text, in
// order. A candidate starts at ':' at the start of text or immediately after
// ASCII whitespace, and its name is the non-empty run of [A-Za-z0-9_-] after
// the colon. A '\' immediately before such a ':' escapes it: the colon is not
// a candidate, and the escape is consumed in the scan.
func ScanSkillTokens(text string) []SkillToken {
	var tokens []SkillToken
	for i := 0; i < len(text); {
		if text[i] == '\\' && i+1 < len(text) && text[i+1] == ':' {
			i += 2
			continue
		}
		if text[i] == ':' && tokenBoundary(text, i) {
			j := i + 1
			for j < len(text) && isSkillNameByte(text[j]) {
				j++
			}
			if j > i+1 {
				tokens = append(tokens, SkillToken{Name: text[i+1 : j], Start: i, End: j})
				i = j
				continue
			}
		}
		i++
	}
	return tokens
}

// LooksLikeSkillName reports whether name looks like a skill reference for
// refusal purposes: a lowercase ASCII letter followed by one or more
// [a-z0-9_-]. ':D', ':100:' and ':a' never look like one.
func LooksLikeSkillName(name string) bool {
	if len(name) < 2 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isRefusalByte(name[i]) {
			return false
		}
	}
	return true
}

// CutSkillTokens returns text with each token range in drop removed, with the
// run of spaces/tabs that follows the token when there is one (else the run
// that precedes it), every '\:' unescaped to ':', and leading and trailing
// spaces/tabs trimmed. Newlines are left alone.
func CutSkillTokens(text string, drop []SkillToken) string {
	if len(drop) == 0 {
		return strings.Trim(unescapeColons(text), " \t")
	}
	var b strings.Builder
	at := 0
	for _, tok := range drop {
		if tok.Start < at || tok.End > len(text) {
			continue
		}
		b.WriteString(text[at:tok.Start])
		at = tok.End
		end := at
		for end < len(text) && (text[end] == ' ' || text[end] == '\t') {
			end++
		}
		if end > at {
			at = end
		} else {
			trimmed := strings.TrimRight(b.String(), " \t")
			b.Reset()
			b.WriteString(trimmed)
		}
	}
	b.WriteString(text[at:])
	return strings.Trim(unescapeColons(b.String()), " \t")
}

// tokenBoundary reports whether i is a word start for a token: the start of
// the text or the byte after ASCII whitespace.
func tokenBoundary(text string, i int) bool {
	if i == 0 {
		return true
	}
	switch text[i-1] {
	case ' ', '\t', '\n', '\r':
		return true
	}
	return false
}

// isSkillNameByte is the candidate charset [A-Za-z0-9_-]. It is wider than
// isRefusalByte so an installed skill whose name has uppercase letters or
// digits still activates by token.
func isSkillNameByte(b byte) bool {
	return isRefusalByte(b) || b >= 'A' && b <= 'Z'
}

// isRefusalByte is the refusal charset [a-z0-9_-].
func isRefusalByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

// unescapeColons turns every '\:' into ':', so '\\:tdd' becomes '\:tdd'.
func unescapeColons(text string) string {
	return strings.ReplaceAll(text, `\:`, ":")
}
