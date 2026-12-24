// Package glyph is the TUI's single glyph vocabulary.
//
// It is a leaf package so that both the tui package and its sub-packages
// (chrome, listpanel, sessionsheet, picker, …) reference the same constants;
// sub-packages cannot import tui itself.
package glyph

// Each glyph has exactly one meaning, and every call site references a
// constant here rather than a literal.
//
// The vocabulary previously drifted badly: ▍ carried five unrelated roles
// (final-answer gutter, thinking body, input bar, panel rail, chrome gutter),
// · carried eight, ▶ and ▸ both meant "current" in different panels, three
// separate idioms drew a left rail (▍, │, bare space), and "web" was ◇ in the
// tool-category table but 🌐 in the live strip and status line. Meaning is
// what a glyph earns; the same shape meaning several things costs the reader
// the ability to skim.
//
// Rule: state glyphs (Running, Error) always win over category
// glyphs. Single-cell glyphs only — a double-width rune breaks the gutter's
// column math, which is why 🌐 was retired in favour of Web.
//
// Width math is necessary but not sufficient: glyphs must also come from
// blocks with broad terminal-font coverage. U+2313 (⌕, Miscellaneous
// Technical) is absent from common terminal fonts, so macOS font fallback
// draws it from a CJK font full-width, bleeding into the trailing gutter
// cell. Search now uses ◈ from Geometric Shapes (U+25A0–U+25FF), which has
// far wider coverage.
const (
	// Rail is the structural rail. It marks a contained region — panel
	// gutters, the input state bar, stacked-panel rails, nested bodies — and
	// is never a transcript item marker.
	Rail = "▍"

	// User marks a user turn.
	User = "❯"

	// Running marks anything in flight or currently selected: an active
	// tool call, the cursor in a completion popup, the armed approval action,
	// the in-progress todo.
	Running = "▸"

	// Ambient marks secondary, non-actionable content: system notices,
	// queued messages, tool results, pending todos, uncategorized tools.
	Ambient = "·"

	// Terminal states.
	OK       = "✓"
	Error    = "✗"
	Warning  = "⚠"
	Question = "?"
	Thinking = "⚙"

	// Tool categories.
	Edit   = "✎"
	File   = "≡"
	Shell  = "›"
	Search = "◈"
	Agent  = "⧉"
	// Web marks web and browser activity. It replaced 🌐, which is
	// double-width and blew the status line's width budget.
	Web = "◇"

	// WelcomeMark is three cells wide and only used in the startup banner.
	WelcomeMark = "▂▄▆"

	// Brand marks a bound preset or the
	// currently-selected item in a picker badge.
	Brand = "●"
	// Beat marks a settled beat in the transcript: one narrated response and
	// the calls under it. It shares Brand's shape, which never appears in the
	// transcript.
	Beat = Brand

	// Live marks a running agent, or a connected stream, on the fleet screen.
	// It shares Brand's shape, which the fleet screen never shows.
	Live = Brand

	// Waiting marks a stream that is connecting or reconnecting.
	Waiting = "◌"

	// SpineMid, SpineEnd and Spine draw a beat's spine: each call row hangs
	// off it with SpineMid, the last with SpineEnd, and Spine carries it past
	// an expanded row's detail. They mean "this belongs to the beat above".
	SpineMid = "├"
	SpineEnd = "└"
	Spine    = "│"
	// CustomAgent marks a cast entry bound to a user-defined agent.
	CustomAgent = "◆"

	// DisclosureCollapsed marks a transcript block with hidden detail a
	// click can reveal (a thinking summary's full reasoning, a tool call's
	// full result or diff). DisclosureExpanded marks the same block once
	// clicked open.
	DisclosureCollapsed = "▹"
	DisclosureExpanded  = "▿"

	// Job marks out-of-band background work: a shell job that outlives the
	// turn that spawned it. Distinct from Rail (▍), which marks a contained
	// region, so the actor class reads from the left two columns.
	// U+2506, Box Drawing — single-cell, broad terminal-font coverage.
	Job = "┆"

	// Watch marks a registered watch: a background monitor that samples a
	// source and fires when a condition trips. Distinct from Job (┆) — a
	// watch is a monitor, not a running process. U+25CB (○, White Circle,
	// Geometric Shapes) — single-cell, broad terminal-font coverage.
	Watch = "○"

	// FollowDown marks the now bar's live-mirror row: the transcript is
	// scrolled away from the running step and End returns to it. U+2193
	// (Arrows) — single-cell, universally covered.
	FollowDown = "↓"

	// ProgressFull and ProgressEmpty draw the now bar's progress blocks
	// (▰▰▱▱ 2/4). U+25B0/U+25B1 are Geometric Shapes — single-cell, broad
	// terminal-font coverage. They carry no meaning outside a block run.
	ProgressFull  = "▰"
	ProgressEmpty = "▱"
)
