package bridge

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// factoryHostBypasses are direct fleet worker calls the two home files must
// never make again: every worker and checkout operation goes through
// factoryHost (design H2, decision 1).
var factoryHostBypasses = []string{
	"SpawnFactoryWorker(",
	"ParkFactoryWorker(",
	"ResumeFactoryWorker(",
	"ResumeFactoryWorkerFresh(",
	"RetireFactoryWorker(",
	"StopFactoryWorkerRuntimes(",
	"FactoryLiveWorkerRuntimes(",
	"commitSession(",
	"runtimeForAgent(",
	"reattachFactoryWorker(",
	".ws.Agent(",  // a worker agent lookup; .ws.Repo on the home is allowed
	".ws.Agents(", // the worker agent scan; .ws.Repo on the home is allowed
}

// factoryHostBypassExceptions names the one allowed occurrence of a bypass
// call in these files, each with its reason. A line matches an exception only
// when it contains both file basename and the exact text.
var factoryHostBypassExceptions = map[string]string{
	"factory_controller.go:// roles — SpawnFactoryWorker refuses any other — and an item keeps one worker": "a comment naming the rule the fleet's SpawnFactoryWorker enforces, not a call",
	"factory_controller.go:a, ok := f.ws.Agent(w.AgentID)":                                                 "the fleet's own workspace read of the worker's checkout directory, which no factoryHost method names: a resume prepares a retired checkout whose path no host call reports",
}

// TestFactoryHostIsNotBypassed greps the effect executor and the controller for
// direct fleet worker calls. Worker operations belong to factoryHost now; the
// only allowed occurrences are the named exceptions above.
func TestFactoryHostIsNotBypassed(t *testing.T) {
	for _, name := range []string{"factory_effects.go", "factory_controller.go"} {
		file, err := os.Open(name)
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		scanner := bufio.NewScanner(file)
		line := 0
		for scanner.Scan() {
			line++
			text := scanner.Text()
			for _, bypass := range factoryHostBypasses {
				if !strings.Contains(text, bypass) {
					continue
				}
				key := name + ":" + strings.TrimSpace(text)
				if _, ok := factoryHostBypassExceptions[key]; ok {
					continue
				}
				t.Errorf("%s:%d calls %s directly; route it through factoryHost (or add a named exception with its reason): %s",
					name, line, bypass, strings.TrimSpace(text))
			}
		}
		if err := scanner.Err(); err != nil {
			_ = file.Close()
			t.Fatalf("scan %s: %v", name, err)
		}
		_ = file.Close()
	}
}
