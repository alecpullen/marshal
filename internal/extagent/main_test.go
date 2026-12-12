package extagent

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"marshal/internal/testenv"
)

// programEnv selects the script a re-executed test binary runs, and is how the
// tests use the test binary itself as the program they start.
const programEnv = "EXTAGENT_TEST_PROGRAM"

// testSecret is stderr the ring must not answer back: redact.Secrets masks
// token-shaped values.
const testSecret = "sk-ant-api03-extagenttests0123456789"

// TestMain runs the package's tests, or, when the test binary is itself the
// program under test, one script.
func TestMain(m *testing.M) {
	if script := os.Getenv(programEnv); script != "" {
		os.Exit(runScript(script))
	}
	os.Exit(testenv.Run(m))
}

// runScript is the program's half: re-executed with programEnv set, the test
// binary does what the named script says and exits.
func runScript(script string) int {
	switch script {
	case "env":
		// One frame per variable, so a test can read what the program saw.
		for _, entry := range os.Environ() {
			fmt.Println(entry)
		}
	case "cwd":
		dir, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(dir)
	case "stderr":
		// More than the ring keeps, so the oldest bytes have to go, and a
		// secret it must not answer.
		fmt.Fprintln(os.Stderr, "first line")
		for i := 0; i < 2000; i++ {
			fmt.Fprintf(os.Stderr, "filler %d\n", i)
		}
		fmt.Fprintln(os.Stderr, "API_KEY="+testSecret)
		fmt.Fprintln(os.Stderr, "last line")
	case "child":
		// A child of its own, whose pid the test reads, and no end of its own
		// when its input closes: only the process group's end takes it.
		child := exec.Command(os.Args[0])
		child.Env = []string{programEnv + "=sleep"}
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(child.Process.Pid)
		sleepForever()
	case "orphanstderr":
		// A descendant that inherits the stderr pipe and holds it, while the
		// program itself ends at once: nothing here keeps the write end open
		// except the descendant, so only closing the read end ends the copy.
		child := exec.Command(os.Args[0])
		child.Env = []string{programEnv + "=holdstderr"}
		if err := child.Start(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(child.Process.Pid)
	case "holdstderr":
		fmt.Fprintln(os.Stderr, "the descendant holds the stderr pipe")
		sleepForever()
	case "sleep", "ignorestdin":
		sleepForever()
	}
	return 0
}

// sleepForever blocks without ever reading standard input. Sleeping rather than
// selecting on nothing keeps the runtime's deadlock detector quiet.
func sleepForever() {
	for {
		time.Sleep(time.Hour)
	}
}
