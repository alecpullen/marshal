package config

import "marshal/internal/verification"

// Catalog converts the user-global verification profiles into the catalog the
// bridge and the agent-side runner resolve names against. The catalog owns the
// command and the allowed projects; nothing else can supply either.
func (v VerificationConfig) Catalog() verification.Catalog {
	if len(v.Profiles) == 0 {
		return nil
	}
	out := make(verification.Catalog, 0, len(v.Profiles))
	for _, p := range v.Profiles {
		out = append(out, verification.Profile{
			Name:           p.Name,
			Argv:           append([]string(nil), p.Command...),
			Projects:       append([]string(nil), p.Projects...),
			TimeoutSeconds: p.TimeoutSeconds,
			Capability:     p.Capability,
			Image:          p.Image,
			Cases:          append([]string(nil), p.Cases...),
		})
	}
	return out
}

// VerificationCatalog is Config.Verification.Catalog.
func (c Config) VerificationCatalog() verification.Catalog {
	return c.Verification.Catalog()
}
