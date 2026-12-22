package skills

import (
	"fmt"
	"strings"
)

// fmLine is one line of a skill file: its text without the line ending, and
// the original line ending that followed it ("\n", "\r\n" or "" at end of
// file). Keeping line endings lets SetType touch only the type line and write
// every other byte back exactly.
type fmLine struct {
	text string
	eol  string
}

// splitFMLines splits raw into lines that keep their original endings.
func splitFMLines(raw string) []fmLine {
	var lines []fmLine
	for len(raw) > 0 {
		i := strings.IndexByte(raw, '\n')
		if i < 0 {
			lines = append(lines, fmLine{text: raw})
			break
		}
		text := raw[:i]
		eol := "\n"
		if strings.HasSuffix(text, "\r") {
			text = text[:len(text)-1]
			eol = "\r\n"
		}
		lines = append(lines, fmLine{text: text, eol: eol})
		raw = raw[i+1:]
	}
	return lines
}

// SetType sets (or, for typ "", removes) the frontmatter type of the skill
// file raw and returns the new bytes. Every other byte is preserved: the
// delimiter, field order, comments, blank lines, line endings and the body. A
// file with no frontmatter, a file with no closing delimiter and an
// unrecognized typ are errors, and return raw unchanged.
func SetType(raw, typ string) (string, error) {
	if typ != "" && NormalizeType(typ) == "" {
		return raw, fmt.Errorf("unrecognized skill type %q", typ)
	}
	lines := splitFMLines(raw)
	if len(lines) == 0 {
		return raw, fmt.Errorf("skill file must start with +++ (TOML) or --- (YAML) delimiter")
	}
	opener := lines[0].text
	var toml bool
	switch opener {
	case "+++":
		toml = true
	case "---":
		toml = false
	default:
		return raw, fmt.Errorf("skill file must start with +++ (TOML) or --- (YAML) delimiter")
	}
	if lines[0].eol == "" {
		return raw, fmt.Errorf("skill file missing closing %s delimiter", opener)
	}
	closeIdx := -1
	for k := 1; k < len(lines); k++ {
		if lines[k].text == opener {
			closeIdx = k
			break
		}
	}
	if closeIdx == -1 {
		return raw, fmt.Errorf("skill file missing closing %s delimiter", opener)
	}

	// Copy the frontmatter lines so removing one never aliases the original
	// slice the closing delimiter and body are read from.
	fm := append([]fmLine(nil), lines[1:closeIdx]...)
	idx := typeLineIndex(fm)

	newLine := ""
	if typ != "" {
		if toml {
			newLine = fmt.Sprintf("type = %q", typ)
		} else {
			newLine = "type: " + typ
		}
	}

	switch {
	case typ == "" && idx < 0:
		// Nothing to remove.
	case typ == "" && idx >= 0:
		fm = append(fm[:idx], fm[idx+1:]...)
	case idx >= 0:
		fm[idx].text = leadingWhitespace(fm[idx].text) + newLine
	default:
		// Insert a new type line before the closing delimiter, using the
		// opening line's line ending so a CRLF file stays CRLF.
		fm = append(fm, fmLine{text: newLine, eol: lines[0].eol})
	}

	var b strings.Builder
	writeLine := func(l fmLine) {
		b.WriteString(l.text)
		b.WriteString(l.eol)
	}
	writeLine(lines[0])
	for _, l := range fm {
		writeLine(l)
	}
	for k := closeIdx; k < len(lines); k++ {
		writeLine(lines[k])
	}
	return b.String(), nil
}

// typeLineIndex returns the index of the frontmatter line that sets the type
// key, or -1. It matches both the TOML `type = ...` and YAML `type: ...`
// forms.
func typeLineIndex(fm []fmLine) int {
	for k, l := range fm {
		t := strings.TrimSpace(l.text)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if idx := strings.IndexAny(t, "=:"); idx >= 0 && strings.TrimSpace(t[:idx]) == "type" {
			return k
		}
	}
	return -1
}

func leadingWhitespace(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}
