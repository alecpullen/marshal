package extagent

import "time"

// SetProbeBoundsForTest shortens what a probe may take, and answers the
// function that puts back the bounds a real probe uses. It exists for the one
// test that must not wait 45 seconds for an agent that never answers; no test
// in this package runs in parallel, so the package-level var is not raced.
func SetProbeBoundsForTest(total, cleanup time.Duration) (restore func()) {
	wasTotal, wasCleanup := probeBounds.Total, probeBounds.Cleanup
	probeBounds.Total, probeBounds.Cleanup = total, cleanup
	return func() {
		probeBounds.Total, probeBounds.Cleanup = wasTotal, wasCleanup
	}
}
