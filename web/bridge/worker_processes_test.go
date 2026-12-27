package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func leftoverCandidate() workerProcess {
	return workerProcess{
		PID:     4242,
		Started: 123456,
		Name:    "flutter_tester",
		Dir:     "/state/work/a1/app",
		Age:     workerProcessMinAge,
		Ours:    true,
		Under:   false,
	}
}

func sweepFor(t *testing.T, ended func(string) bool) workerProcessSweep {
	t.Helper()
	return workerProcessSweep{
		work:  "/state/work",
		ended: ended,
		grace: time.Millisecond,
	}
}

func TestLeftoverNeedsEveryMark(t *testing.T) {
	s := sweepFor(t, func(id string) bool { return id == "a1" })
	if !s.leftover(leftoverCandidate()) {
		t.Fatal("a program with every mark was not a leftover")
	}
	cases := map[string]func(*workerProcess){
		"another user":      func(p *workerProcess) { p.Ours = false },
		"under the daemon":  func(p *workerProcess) { p.Under = true },
		"too young":         func(p *workerProcess) { p.Age = workerProcessMinAge - time.Second },
		"outside checkout":  func(p *workerProcess) { p.Dir = "/home/someone/app" },
		"worker still live": func(p *workerProcess) { p.Dir = "/state/work/live/app" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			p := leftoverCandidate()
			change(&p)
			if s.leftover(p) {
				t.Fatalf("a program with %s was treated as a leftover: %+v", name, p)
			}
		})
	}
}

func TestLeftoverOfADeletedCheckout(t *testing.T) {
	// The worker whose checkout has been deleted has no record any more, so
	// ended says it has ended. Its program's folder still carries the
	// checkout's path, with the mark of a deleted folder removed by the reader.
	s := sweepFor(t, func(id string) bool { return id != "live" })
	p := leftoverCandidate()
	p.Dir = "/state/work/gone/app"
	if !s.leftover(p) {
		t.Fatal("a program from a deleted checkout was not a leftover")
	}
}

func TestWorkerOfReadsTheCheckout(t *testing.T) {
	s := sweepFor(t, func(string) bool { return true })
	cases := []struct {
		dir  string
		want string
	}{
		{"/state/work/a1/app", "a1"},
		{"/state/work/a1", "a1"},
		{"/state/work", ""},
		{"/state/work-other/x", ""},
		{"/state/work/../elsewhere/x", ""},
		{"/state/work/a1/../../x", ""},
		{"/home/someone/project", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := s.workerOf(c.dir); got != c.want {
			t.Errorf("workerOf(%q) = %q, want %q", c.dir, got, c.want)
		}
	}
}

func TestASweepAsksThenMakes(t *testing.T) {
	endsOnAsk := leftoverCandidate()
	endsOnAsk.PID = 100
	endsOnAsk.Dir = "/state/work/a1/app"
	stays := leftoverCandidate()
	stays.PID = 200
	stays.Started = 999
	stays.Dir = "/state/work/a2/app"

	endedAfterAsk := map[int]bool{}
	signals := map[int][]bool{}
	s := workerProcessSweep{
		work:  "/state/work",
		ended: func(string) bool { return true },
		list:  func() []workerProcess { return []workerProcess{endsOnAsk, stays} },
		read: func(pid int) (workerProcess, bool) {
			if pid == endsOnAsk.PID {
				if endedAfterAsk[pid] {
					return workerProcess{}, false
				}
				return endsOnAsk, true
			}
			return stays, true
		},
		signal: func(pid int, force bool) error {
			signals[pid] = append(signals[pid], force)
			if pid == endsOnAsk.PID && !force {
				endedAfterAsk[pid] = true
			}
			return nil
		},
		grace: time.Millisecond,
	}
	stopped := s.run()
	if len(stopped) != 2 {
		t.Fatalf("the sweep answered %d program(s), want both", len(stopped))
	}
	if got := signals[endsOnAsk.PID]; len(got) != 1 || got[0] {
		t.Errorf("the program that ends when asked got signals %v, want one ask", got)
	}
	if got := signals[stays.PID]; len(got) != 2 || got[0] || !got[1] {
		t.Errorf("the program that stays got signals %v, want ask then force", got)
	}
}

func TestASweepNeverSignalsAReusedNumber(t *testing.T) {
	t.Run("reused before the ask", func(t *testing.T) {
		p := leftoverCandidate()
		signalled := false
		s := workerProcessSweep{
			work:  "/state/work",
			ended: func(string) bool { return true },
			list:  func() []workerProcess { return []workerProcess{p} },
			read: func(int) (workerProcess, bool) {
				again := p
				again.Started = p.Started + 1
				return again, true
			},
			signal: func(int, bool) error { signalled = true; return nil },
			grace:  time.Millisecond,
		}
		if stopped := s.run(); len(stopped) != 0 || signalled {
			t.Fatalf("the sweep signalled a reused process number: stopped=%v signal=%v", stopped, signalled)
		}
	})
	t.Run("reused before the force", func(t *testing.T) {
		p := leftoverCandidate()
		reads := 0
		force := false
		s := workerProcessSweep{
			work:  "/state/work",
			ended: func(string) bool { return true },
			list:  func() []workerProcess { return []workerProcess{p} },
			read: func(int) (workerProcess, bool) {
				reads++
				again := p
				if reads >= 2 {
					again.Started = p.Started + 1
				}
				return again, true
			},
			signal: func(_ int, f bool) error { force = f; return nil },
			grace:  time.Millisecond,
		}
		s.run()
		if force {
			t.Fatal("the sweep forced a reused process number")
		}
	})
}

func TestASweepStopsWhenTheWorkerComesBack(t *testing.T) {
	p := leftoverCandidate()
	ended := true
	signals := 0
	s := workerProcessSweep{
		work:  "/state/work",
		ended: func(string) bool { return ended },
		list:  func() []workerProcess { return []workerProcess{p} },
		read:  func(int) (workerProcess, bool) { return p, true },
		signal: func(int, bool) error {
			signals++
			// The worker comes back between the two signals.
			ended = false
			return nil
		},
		grace: time.Millisecond,
	}
	s.run()
	if signals != 1 {
		t.Fatalf("the sweep sent %d signal(s) after the worker came back, want one", signals)
	}
}

func TestWorkerEndedIsParkedOrGone(t *testing.T) {
	t.Run("record gone", func(t *testing.T) {
		f, _, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		if !f.workerEnded("no-such-agent") {
			t.Fatal("a worker with no record was not ended")
		}
	})
	t.Run("parked factory worker", func(t *testing.T) {
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
			t.Fatalf("park: %v", err)
		}
		if !f.workerEnded(w.AgentID) {
			t.Fatal("a parked factory worker with no runtime was not ended")
		}
	})
	t.Run("parked with a runtime", func(t *testing.T) {
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		a, ok := f.ws.Agent(w.AgentID)
		if !ok {
			t.Fatal("fixture lost the worker record")
		}
		a.FactoryParked = true
		if err := f.ws.PutAgent(a); err != nil {
			t.Fatal(err)
		}
		if f.workerEnded(w.AgentID) {
			t.Fatal("a parked factory worker with a runtime was ended")
		}
	})
	t.Run("factory worker not parked", func(t *testing.T) {
		f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		if f.workerEnded(w.AgentID) {
			t.Fatal("a running factory worker was ended")
		}
		f.mu.Lock()
		delete(f.runtimes, w.AgentID)
		f.mu.Unlock()
		if f.workerEnded(w.AgentID) {
			t.Fatal("a factory worker that is not parked was ended")
		}
	})
	t.Run("ordinary agent with no runtime", func(t *testing.T) {
		f, _, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
		if err := f.ws.PutAgent(Agent{ID: "plain", Project: "/tmp/plain"}); err != nil {
			t.Fatal(err)
		}
		if f.workerEnded("plain") {
			t.Fatal("an ordinary agent with no runtime was ended")
		}
	})
}

func TestStopWorkerLeftoversNamesNoCommandLine(t *testing.T) {
	stopped := []workerProcess{
		{Name: "flutter_tester", Dir: "/state/work/a1/app"},
		{Name: "dart", Dir: "/state/work/a2/sub/dir"},
	}
	s := sweepFor(t, func(string) bool { return true })
	words := workerLeftoverWords(stopped, s.workerOf)
	if len(words) != 2 || words[0] != "flutter_tester (a1)" || words[1] != "dart (a2)" {
		t.Fatalf("words = %v, want name and worker for each", words)
	}
	for _, word := range words {
		if strings.Contains(word, "/state/work") || strings.Contains(word, "app") {
			t.Errorf("word %q names a folder", word)
		}
	}
	many := make([]workerProcess, 12)
	for i := range many {
		many[i] = workerProcess{Name: "p", Dir: "/state/work/w/app"}
	}
	if got := workerLeftoverWords(many, s.workerOf); len(got) != 10 {
		t.Fatalf("workerLeftoverWords kept %d words, want ten at most", len(got))
	}
}
