//go:build !linux

package sandbox

import (
	"context"

	"marshal/internal/tools/native"
)

// CanContain is false off Linux: the throwaway sandbox needs bubblewrap.
func (r *Restricted) CanContain(string) bool { return false }

// runContained refuses off Linux. A command meant for the sandbox never runs
// outside it (B7).
func (r *Restricted) runContained(ctx context.Context, req native.CommandRequest) (native.CommandResult, error) {
	return native.CommandResult{}, native.ErrCannotContain
}
