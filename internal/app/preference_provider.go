package app

import (
	"context"

	"marshal/internal/agent"
	"marshal/internal/contextpack"
	"marshal/internal/preferences"
)

// ledgerPreferenceProvider adapts the host preference ledger to
// agent.PreferenceProvider, as dbMemoryProvider does for memories
// (internal/app/app.go:423).
type ledgerPreferenceProvider struct {
	ledger preferences.Ledger
}

var _ agent.PreferenceProvider = (*ledgerPreferenceProvider)(nil)

func newLedgerPreferenceProvider(ledger preferences.Ledger) *ledgerPreferenceProvider {
	return &ledgerPreferenceProvider{ledger: ledger}
}

// preferenceProviderFor returns the provider a runner carries: nil when the
// ledger could not be opened, so no stale section is ever injected.
func preferenceProviderFor(ledger preferences.Ledger) agent.PreferenceProvider {
	if ledger == nil {
		return nil
	}
	return newLedgerPreferenceProvider(ledger)
}

// Preferences returns the ledger's active preferences as prompt snapshot notes.
// Every error is returned unswallowed: the runner records it and injects no
// stale snapshot.
func (p *ledgerPreferenceProvider) Preferences(ctx context.Context) ([]contextpack.PreferenceNote, error) {
	if p == nil || p.ledger == nil {
		return []contextpack.PreferenceNote{}, nil
	}
	records, err := p.ledger.Active(ctx)
	if err != nil {
		return nil, err
	}
	notes := make([]contextpack.PreferenceNote, 0, len(records))
	for _, rec := range records {
		notes = append(notes, contextpack.PreferenceNote{Text: rec.Text})
	}
	return notes, nil
}
