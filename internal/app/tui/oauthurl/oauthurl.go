// Package oauthurl renders a long OAuth authorization URL inside a TUI panel:
// the URL is wrapped to the panel's cell width and paged over a viewport,
// because a truncated link cannot be opened, and a session with no working
// clipboard (SSH with no OSC 52, a terminal without a helper) leaves the
// visible link as the only way to reach it.
package oauthurl

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"

	"marshal/internal/app/tui/theme"
)

// Body is one panel's paged viewport over a wrapped authorization URL.
type Body struct {
	// offset is the first wrapped URL row the viewport shows; pageRows and
	// maxOffset record the last rendered viewport so PgUp/PgDn and End move
	// by what the user can actually see. Render re-clamps both after a resize.
	offset    int
	pageRows  int
	maxOffset int
}

// Offset reports the first wrapped URL row the viewport shows.
func (b *Body) Offset() int { return b.offset }

// MaxOffset reports the last page's offset from the last Render.
func (b *Body) MaxOffset() int { return b.maxOffset }

// Move applies a paging key to the viewport and reports whether key was one.
func (b *Body) Move(key string) bool {
	switch key {
	case "pgdown":
		// Render clamps to the last page, so paging past the end is inert.
		b.offset += max(b.pageRows, 1)
	case "pgup":
		b.offset = max(b.offset-max(b.pageRows, 1), 0)
	case "home":
		b.offset = 0
	case "end":
		b.offset = b.maxOffset
	default:
		return false
	}
	return true
}

// Render returns the URL rows a viewport of `viewport` rows can show, wrapped
// to inner cells, and whether the URL needs more rows than the viewport has.
// When the URL scrolls and the viewport has room for it, the rows end with the
// position indicator. An empty URL or no viewport shows nothing.
func (b *Body) Render(url string, inner, viewport int) (rows []string, scrollable bool) {
	b.pageRows, b.maxOffset = 0, 0
	if url == "" || viewport <= 0 {
		return nil, false
	}
	urlLines := strings.Split(ansi.Wrap(displayURL(url), inner, "/-:?&=#"), "\n")
	if len(urlLines) == 0 || urlLines[0] == "" {
		return nil, false
	}
	textRows := viewport
	scrollable = len(urlLines) > viewport
	if scrollable && viewport > 1 {
		// One viewport row pays for the position indicator.
		textRows = viewport - 1
	}
	b.pageRows = textRows
	b.maxOffset = max(len(urlLines)-textRows, 0)
	b.offset = min(max(b.offset, 0), b.maxOffset)
	end := min(b.offset+textRows, len(urlLines))
	rows = append(rows, urlLines[b.offset:end]...)
	if scrollable && viewport > 1 {
		rows = append(rows, b.indicator(len(urlLines), end))
	}
	return rows, scrollable
}

// indicator reports where the URL viewport sits in the whole URL and which keys
// move it, so paging is discoverable without a browser or a clipboard.
func (b *Body) indicator(total, end int) string {
	where := "↓ PgDn"
	switch {
	case b.offset > 0 && end < total:
		where = "↑ PgUp · ↓ PgDn"
	case b.offset > 0:
		where = "↑ PgUp"
	}
	label := fmt.Sprintf("%s · URL lines %d–%d of %d", where, b.offset+1, end, total)
	return theme.MutedStyle().Render(label)
}

// displayURL makes a URL safe to render: control characters (a stray newline, a
// smuggled ESC sequence) become single-cell control pictures so they never
// reach the terminal as control. Only the rendering is escaped — a copy request
// still carries the exact URL the authorization server returned.
func displayURL(url string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == 0x7f:
			return 0x2421 // ␡
		case r < 0x20:
			return 0x2400 + r // ␀ … ␟
		case unicode.IsControl(r):
			return 0x2421 // C1 controls: visible, and inert
		}
		return r
	}, url)
}
