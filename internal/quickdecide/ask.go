// Package quickdecide asks the machine's quick decisions model small yes/no
// questions about text the factory has already read: a first look at a
// picture's state and whether one review finding must be fixed before its
// change merges.
package quickdecide

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"marshal/internal/app/config"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
)

// Ask sends one request to each model in order and answers with the first that
// replies, and which it was. It is the loop, route check and privacy refusal
// of picturelook.First, which now calls it.
func Ask(ctx context.Context, cfg config.Config, models []string, r provider.DecideRequest) (model string, answers map[string]float64, err error) {
	var lastErr error
	for _, ref := range models {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		ref = strings.TrimSpace(ref)
		name, modelName, ok := routing.ParseModelRef(ref)
		if !ok {
			lastErr = fmt.Errorf("quickdecide: model %q must be a provider/model reference", ref)
			continue
		}
		pc, found := cfg.Providers[name]
		if !found {
			lastErr = fmt.Errorf("quickdecide: provider %q is not configured", name)
			continue
		}
		router := routing.NewStaticRouter(cfg.RoutingConfig())
		if _, err := router.ResolveExplicitModel(name+"/"+modelName, routing.RoleImplementer); err != nil && errors.Is(err, routing.ErrRemoteProviderBlocked) {
			return "", nil, err
		}
		request := r
		request.Model = modelName
		scores, err := provider.Decide(ctx, name, pc, request)
		if err != nil {
			if ctx.Err() != nil {
				return "", nil, ctx.Err()
			}
			lastErr = err
			continue
		}
		return ref, scores, nil
	}
	if lastErr == nil {
		lastErr = errors.New("quickdecide: no model to ask")
	}
	return "", nil, lastErr
}
