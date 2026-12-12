package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

// The registry is read by a running turn while a late attach writes to it (the
// built-in Studio's retried registration). These tests pin the lock that makes
// that safe, and pin the one place a lock must NOT be held: Dispatch, whose
// handler may register a tool.

func concurrencyTool(name string) Tool {
	return Tool{
		Name:        name,
		Description: "concurrency test tool",
		Schema:      json.RawMessage(`{"type":"object"}`),
		Risk:        RiskReadOnly,
		Handler: func(context.Context, ToolCall) (ToolResult, error) {
			return ToolResult{Summary: "ok"}, nil
		},
	}
}

func TestRegistryConcurrentRegisterAndRead(t *testing.T) {
	const (
		writers    = 8
		readers    = 8
		perWriter  = 25
		perReader  = 100
		totalTools = writers * perWriter
	)

	reg := New()
	start := make(chan struct{})

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			<-start
			for i := 0; i < perWriter; i++ {
				name := fmt.Sprintf("writer.%d.%d", w, i)
				if err := reg.Register(concurrencyTool(name)); err != nil {
					t.Errorf("Register(%q) = %v, want nil", name, err)
					return
				}
			}
		}(w)
	}
	for rdr := 0; rdr < readers; rdr++ {
		wg.Add(1)
		go func(rdr int) {
			defer wg.Done()
			<-start
			for i := 0; i < perReader; i++ {
				reg.List()
				reg.ListDeferred()
				reg.ReadOnlyNames()
				// The name may or may not exist yet; the lookup must simply be
				// safe, and a hit must be a usable tool.
				if tool, ok := reg.Lookup(fmt.Sprintf("writer.%d.%d", rdr%writers, i%perWriter)); ok {
					if tool.Handler == nil {
						t.Errorf("Lookup(%q) returned a tool with no handler", tool.Name)
						return
					}
				}
			}
		}(rdr)
	}
	close(start)
	wg.Wait()

	if got := len(reg.List()); got != totalTools {
		t.Fatalf("len(List()) = %d, want %d", got, totalTools)
	}
	if got := len(reg.ReadOnlyNames()); got != totalTools {
		t.Fatalf("len(ReadOnlyNames()) = %d, want %d", got, totalTools)
	}
}

func TestRegistryDuplicateRegistrationIsExact(t *testing.T) {
	// Repeat: a duplicate check outside the write lock would only sometimes
	// lose the race, so one round is not a reliable assertion.
	for round := 0; round < 25; round++ {
		reg := New()

		const goroutines = 2
		start := make(chan struct{})
		errs := make(chan error, goroutines)

		var wg sync.WaitGroup
		for g := 0; g < goroutines; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- reg.Register(concurrencyTool("late.attach"))
			}()
		}
		close(start)
		wg.Wait()
		close(errs)

		var succeeded, duplicates int
		for err := range errs {
			switch {
			case err == nil:
				succeeded++
			case errors.Is(err, ErrDuplicateTool):
				duplicates++
			default:
				t.Fatalf("round %d: Register error = %v, want nil or ErrDuplicateTool", round, err)
			}
		}
		if succeeded != 1 || duplicates != 1 {
			t.Fatalf("round %d: %d succeeded and %d duplicates, want exactly 1 of each", round, succeeded, duplicates)
		}
		if tools := reg.List(); len(tools) != 1 || tools[0].Name != "late.attach" {
			t.Fatalf("round %d: registry holds %v, want exactly one late.attach", round, tools)
		}
	}
}

func TestReplaceIsAtomicUnderConcurrency(t *testing.T) {
	reg := New()
	if err := reg.Register(concurrencyTool("replace.target")); err != nil {
		t.Fatalf("seed Register = %v, want nil", err)
	}

	done := make(chan struct{})
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(done)
		for i := 0; i < 200; i++ {
			tool := concurrencyTool("replace.target")
			tool.Description = fmt.Sprintf("replacement %d", i)
			if err := reg.Replace(tool); err != nil {
				t.Errorf("Replace = %v, want nil", err)
				return
			}
		}
	}()

	for rdr := 0; rdr < 4; rdr++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				// A reader must never see the gap between Replace's delete and
				// its insert: the tool is always present, always compiled and
				// always callable.
				tools := reg.List()
				if len(tools) != 1 {
					t.Errorf("List() returned %d tools during Replace, want 1", len(tools))
					return
				}
				tool, ok := reg.Lookup("replace.target")
				if !ok {
					t.Error("Lookup missed replace.target during Replace")
					return
				}
				if len(tool.Schema) == 0 {
					t.Error("observed tool has no schema")
					return
				}
				if tool.validator == nil {
					t.Error("observed tool has no compiled validator")
					return
				}
				if tool.Handler == nil {
					t.Error("observed tool has no handler")
					return
				}
			}
		}()
	}

	wg.Wait()
}

func TestDispatchHandlerMayRegister(t *testing.T) {
	reg := New()

	registering := concurrencyTool("dispatch.register")
	registering.Handler = func(context.Context, ToolCall) (ToolResult, error) {
		// The late MCP attach does exactly this from a running turn.
		if err := reg.Register(concurrencyTool("late.attached")); err != nil {
			return ToolResult{}, err
		}
		return ToolResult{Summary: "registered"}, nil
	}
	if err := reg.Register(registering); err != nil {
		t.Fatalf("Register = %v, want nil", err)
	}

	type outcome struct {
		result ToolResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := reg.Dispatch(context.Background(), ToolCall{Name: "dispatch.register"})
		done <- outcome{result: result, err: err}
	}()

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("Dispatch = %v, want nil", got.err)
		}
		if got.result.Summary != "registered" {
			t.Fatalf("Dispatch summary = %q, want registered", got.result.Summary)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Dispatch deadlocked: it held the registry lock while the handler ran")
	}

	// The tool the handler registered is a real registration, not a lost write.
	late, ok := reg.Lookup("late.attached")
	if !ok {
		t.Fatal("Lookup(late.attached) missed the tool registered by the handler")
	}
	if _, err := reg.Dispatch(context.Background(), ToolCall{Name: late.Name}); err != nil {
		t.Fatalf("Dispatch(late.attached) = %v, want nil", err)
	}
}

func TestInheritWhileRegistering(t *testing.T) {
	const count = 50

	src := New()
	for i := 0; i < count; i++ {
		if err := src.Register(concurrencyTool(fmt.Sprintf("inherited.%d", i))); err != nil {
			t.Fatalf("src Register = %v, want nil", err)
		}
	}

	dst := New()
	start := make(chan struct{})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		// Names disjoint from src's, so the only possible outcome of the copy
		// is success — a duplicate error here would mean the skip rule lost a
		// write it should have seen.
		for i := 0; i < count; i++ {
			if err := dst.Register(concurrencyTool(fmt.Sprintf("concurrent.%d", i))); err != nil {
				t.Errorf("concurrent Register = %v, want nil", err)
				return
			}
		}
	}()

	close(start)
	if err := dst.Inherit(src); err != nil {
		t.Fatalf("Inherit = %v, want nil", err)
	}
	wg.Wait()

	tools := dst.List()
	if len(tools) != 2*count {
		t.Fatalf("len(List()) = %d, want %d", len(tools), 2*count)
	}
	if _, ok := dst.Lookup("inherited.0"); !ok {
		t.Error("Lookup(inherited.0) missed an inherited tool")
	}
}
