package tui

import (
	"marshal/internal/acpwire"
	"marshal/internal/app/tui/learn"
)

// openLearn opens the /learn drafts panel over the run's result.
func (m *Model) openLearn(res acpwire.LearnResult) {
	m.dock.Open(learn.NewPanel(m.sess, res))
}
