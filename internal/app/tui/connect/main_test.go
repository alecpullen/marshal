package connect

import (
	"os"
	"testing"

	"marshal/internal/testenv"
)

func TestMain(m *testing.M) {
	// The sign-in tests choose the attempt explicitly; the host's display
	// detection is tested by TestNoDisplayStartsWithACode.
	hasOAuthDisplay = func() bool { return true }
	os.Exit(testenv.Run(m))
}
