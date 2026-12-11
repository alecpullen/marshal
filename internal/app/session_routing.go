package app

import (
	"log/slog"

	"marshal/internal/app/config"
	"marshal/internal/db"
	"marshal/internal/llm/routing"
)

// storedSessionRouting is the record a session's routing is kept as.
func storedSessionRouting(r config.SessionRouting) db.SessionRouting {
	out := db.SessionRouting{
		Model:    r.Model,
		Thinking: r.Thinking,
		Profile:  r.Profile,
		Role:     string(r.Role),
	}
	if len(r.Overrides) > 0 {
		out.Overrides = make(map[string]string, len(r.Overrides))
		for role, preset := range r.Overrides {
			out.Overrides[string(role)] = preset
		}
	}
	return out
}

// sessionRoutingFromStored is storedSessionRouting's inverse.
func sessionRoutingFromStored(s db.SessionRouting) config.SessionRouting {
	out := config.SessionRouting{
		Model:    s.Model,
		Thinking: s.Thinking,
		Profile:  s.Profile,
		Role:     routing.AgentRole(s.Role),
	}
	if len(s.Overrides) > 0 {
		out.Overrides = make(map[routing.AgentRole]string, len(s.Overrides))
		for role, preset := range s.Overrides {
			out.Overrides[routing.AgentRole(role)] = preset
		}
	}
	return out
}

// logSessionRouting records, for a session that has routing of its own, the
// preset each kind of turn it runs resolves to. The turn metrics and usage
// rows name the model but not why, and a session that came back from a restore
// is the one whose routing is in doubt: this line is where an operator reads
// what the runtime actually applied. A session with no routing of its own
// logs nothing; it runs on the host's configuration.
func logSessionRouting(logger *slog.Logger, cfg config.Config, sessionID string, restored bool) {
	if logger == nil || cfg.SessionRouting.Empty() {
		return
	}
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	attrs := []any{
		"session", sessionID,
		"restored", restored,
		"profile", cfg.SessionRouting.Profile,
		"role", string(cfg.SessionRouting.Role),
	}
	for _, role := range routing.TurnRoles() {
		preset := "unresolved"
		if route, err := router.ResolveRole(role); err == nil {
			preset = route.Preset.Name
		}
		attrs = append(attrs, "turn_"+string(role), preset)
	}
	logger.Info("session routing applied", attrs...)
}
