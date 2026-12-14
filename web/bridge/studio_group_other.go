//go:build !linux && !darwin

package bridge

import "os/exec"

// studioRunInOwnGroup is the non-Unix no-op: there is no process group to
// take, so the suite is killed as the context kills it.
func studioRunInOwnGroup(cmd *exec.Cmd) {}
