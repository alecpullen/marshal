//go:build !linux && !darwin

package drainstate

// versionBusy cannot recognise a busy executable on this system, so a probe that
// fails is refused rather than retried. The retry exists only for the kernel's
// "text file busy" refusal, which has no portable form; refusing a probe here
// costs a staging attempt, never a wrong target.
func versionBusy(error) bool {
	return false
}
