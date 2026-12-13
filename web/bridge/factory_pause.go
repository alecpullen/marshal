package bridge

// The host's pause as the controller holds it: a read-through memory mirror of
// the durable setting, refreshed once per pass and on every pause or resume.
//
// The admission gate must not read the settings file while it holds the
// controller's mutex, and Health reads memory only, so the mirror is the only
// thing the dispatch path and a health read consult. The store stays the
// durable source of truth.

import (
	"errors"

	"marshal/web/bridge/contract"
)

// errFactoryPaused says the factory is paused, not that anything failed. It is
// returned by the admission seam, which the dispatcher treats as "not now".
var errFactoryPaused = errors.New("factory: paused")

// factoryPause returns the pause this controller holds in memory, or nil.
func (c *FactoryController) factoryPause() *contract.FactoryPause {
	if c == nil {
		return nil
	}
	return c.pause.Load()
}

// refreshPause re-reads the pause from the durable settings.
//
// An unreadable record is not a pause: a corrupt settings file must not become
// a factory nothing can release except a person who does not know why.
func (c *FactoryController) refreshPause() {
	if c == nil || c.store == nil {
		return
	}
	settings, _, err := c.store.HostSettings()
	if err != nil || !settings.Paused {
		c.pause.Store(nil)
		return
	}
	c.pause.Store(&contract.FactoryPause{Paused: true, At: settings.PausedAt, By: settings.PausedBy, Reason: settings.PausedReason})
}

// SetFactoryPause sets or clears the pause durably, then refreshes the mirror.
// It answers the settings state a GET would.
func (c *FactoryController) SetFactoryPause(paused bool, by, reason string) (contract.FactoryHostSettingsState, error) {
	if c == nil || c.store == nil {
		return contract.FactoryHostSettingsState{}, ErrFactoryUnavailable
	}
	settings, etag, err := c.store.SetFactoryPause(paused, by, reason)
	if err != nil {
		return contract.FactoryHostSettingsState{}, err
	}
	c.refreshPause()
	return c.factoryHostSettingsState(settings, etag), nil
}

// setFactoryPause is the one host-scoped pause transition every surface uses.
//
// The controller owns the durable switch; this wrapper owns the audit line
// that belongs to a person's decision. Reading the previous state here keeps
// HTTP and MCP idempotent on the same mirror: a repeat records nothing, and a
// real change records exactly one line whichever door was used.
func (a *factoryAPI) setFactoryPause(paused bool, by, reason string) (contract.FactoryHostSettingsState, error) {
	if a == nil || a.controller == nil {
		return contract.FactoryHostSettingsState{}, ErrFactoryUnavailable
	}
	wasPaused := a.controller.factoryPause() != nil
	state, err := a.controller.SetFactoryPause(paused, by, reason)
	if err != nil {
		return contract.FactoryHostSettingsState{}, err
	}
	if wasPaused == paused {
		return state, nil
	}
	if paused {
		a.auditHostAction("factory_pause", reason, by)
	} else {
		a.auditHostAction("factory_resume", reason, "")
	}
	return state, nil
}

// factoryHoldStep derives which step a held item waits on, from its journal:
// the last effect's kind when it is prepared, "continuation" for a prepared
// delegated step whose status is dispatched or uncertain, and no step
// otherwise. The drain hold and the pause hold share this one derivation.
func factoryHoldStep(item FactoryItem) (string, bool) {
	if len(item.Effects) == 0 {
		return "", false
	}
	last := item.Effects[len(item.Effects)-1]
	switch {
	case last.Status == "prepared":
		return last.Kind, true
	case last.Delegated != nil && last.Delegated.State == factoryDelegatedPrepared &&
		(last.Status == "dispatched" || last.Status == "uncertain"):
		return "continuation", true
	}
	return "", false
}
