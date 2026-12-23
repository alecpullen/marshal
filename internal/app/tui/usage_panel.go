package tui

import (
	tea "charm.land/bubbletea/v2"

	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/dock"
	"marshal/internal/app/tui/layout"
	"marshal/internal/app/tui/theme"
)

// usagePanel renders /usage's loading message or completed report in the dock.
type usagePanel struct {
	content string
}

// usagePanelClosedMsg asks the model to close the Usage panel.
type usagePanelClosedMsg struct{}

// newUsagePanel creates a docked usage panel with the supplied initial content.
func newUsagePanel(content string) *usagePanel {
	return &usagePanel{content: content}
}

// Update emits usagePanelClosedMsg on Escape and otherwise leaves the read-only panel unchanged.
func (p *usagePanel) Update(msg tea.Msg) tea.Cmd {
	if key, ok := msg.(tea.KeyPressMsg); ok && key.String() == "esc" {
		return func() tea.Msg { return usagePanelClosedMsg{} }
	}
	return nil
}

// View renders the titled Usage frame and clips content to the dock's height budget.
func (p *usagePanel) View(width, maxHeight int) string {
	return chrome.PanelWithHints("Usage", "esc close", p.content, layout.PanelWidth(width), maxHeight, true, theme.Current())
}

// Sizing reports that the usage panel uses the dock's normal docked budget.
func (p *usagePanel) Sizing() dock.Sizing { return dock.Docked }
