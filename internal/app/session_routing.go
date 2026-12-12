package app

import (
	"log/slog"

	"marshal/internal/app/config"
	"marshal/internal/db"
	"marshal/internal/llm/routing"
)

// storedSessionRouting is the record a session's routing is kept as.
func storedSessionRouting(r config.SessionRouting) db.SessionRouting {
	return db.SessionRouting{
		Model:    r.Model,
		Thinking: r.Thinking,
		Role:     string(r.Role),
	}
}

// sessionRoutingFromStored is storedSessionRouting's inverse.
func sessionRoutingFromStored(s db.SessionRouting) config.SessionRouting {
	return config.SessionRouting{
		Model:    s.Model,
		Thinking: s.Thinking,
		Role:     routing.AgentRole(s.Role),
	}
}

// logSessionRouting records, for a session that has routing of its own, the
// model each kind of turn it runs resolves to. The turn metrics and usage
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
		"model", cfg.SessionRouting.Model,
		"role", string(cfg.SessionRouting.Role),
	}
	for _, role := range routing.TurnRoles() {
		model := "unresolved"
		if route, err := router.ResolveRole(role); err == nil {
			model = route.Preset.Ref()
		}
		attrs = append(attrs, "turn_"+string(role), model)
	}
	logger.Info("session routing applied", attrs...)
}
