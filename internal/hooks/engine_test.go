package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/internal/app/config"
)

type fakeExecutor struct {
	calls []string
	run   func(ctx context.Context, e Entry, payload []byte) (Execution, error)
}

func (f *fakeExecutor) Run(ctx context.Context, e Entry, payload []byte) (Execution, error) {
	f.calls = append(f.calls, e.ID)
	if f.run != nil {
		return f.run(ctx, e, payload)
	}
	return Execution{Stdout: []byte(`{}`)}, nil
}

func nativeHook(id, event string, out Output, err error) Native {
	return Native{
		Metadata: Metadata{
			ID:                id,
			Name:              id,
			Event:             event,
			Default:           true,
			OnError:           "warn",
			InterventionLimit: 1,
		},
		Handle: func(ctx context.Context, in Input) (Output, error) {
			return out, err
		},
	}
}

func postEntry(id, event string) Entry {
	return Entry{
		Key:  Key{Source: "project", ID: id},
		Meta: Metadata{Event: event},
		Definition: config.HookDefinition{
			ID:         id,
			Event:      event,
			Command:    "echo post",
			DataAccess: "summary",
			OnError:    "warn",
		},
		Active: true,
	}
}

func turnEntry(id string, native bool) Entry {
	meta := Metadata{Event: EventTurnEnd, ID: id, InterventionLimit: 1}
	if !native {
		meta = Metadata{Event: EventTurnEnd}
	}
	return Entry{
		Key:        Key{Source: map[bool]string{true: "builtin", false: "project"}[native], ID: id},
		Meta:       meta,
		Active:     true,
		Definition: config.HookDefinition{ID: id, Event: EventTurnEnd, Command: "echo turn", DataAccess: "summary", OnError: "warn"},
	}
}

func TestEngineOrder(t *testing.T) {
	layers := []config.HookLayer{
		{
			Source: "global",
			Entries: []config.HookDefinition{
				{ID: "global", Event: EventPreToolUse, Matcher: "shell.run", Command: "global-cmd", DataAccess: "full", OnError: "warn"},
			},
		},
		{
			Source: "project",
			Entries: []config.HookDefinition{
				{ID: "project", Event: EventPreToolUse, Matcher: "shell.run", Paths: []string{"b.go"}, Command: "project-cmd", DataAccess: "summary", OnError: "warn"},
			},
		},
	}
	native := nativeHook("native", EventPreToolUse, Output{Decision: DecisionAllow}, nil)
	cat := Resolve(layers, []Native{native}, nil, true, "/root", "")
	var order []string
	exec := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
		order = append(order, e.ID)
		if e.ID == "global" {
			return Execution{Stdout: []byte(`{"rewrite":{"path":"b.go"}}`)}, nil
		}
		return Execution{Stdout: []byte(`{"decision":"block","reason":"denied target"}`)}, nil
	}}
	eng := &Engine{
		Catalog:  cat,
		Native:   []Native{native},
		Executor: exec,
		Targets: func(tool string, args json.RawMessage) ([]string, error) {
			var m map[string]any
			if err := json.Unmarshal(args, &m); err != nil {
				return nil, err
			}
			order = append(order, "targets")
			if p, ok := m["path"].(string); ok {
				return []string{p}, nil
			}
			return nil, nil
		},
	}
	rep := eng.Evaluate(context.Background(), Input{
		Event:    EventPreToolUse,
		ToolName: "shell.run",
		Args:     json.RawMessage(`{"path":"a.go"}`),
		Paths:    []string{"a.go"},
		Step:     2,
	}, State{})

	if !reflect.DeepEqual(order, []string{"global", "targets", "project"}) {
		// The native handler runs first; its ID is recorded in Activity, not in
		// exec's order slice (native has no executor call).
		t.Fatalf("order = %v, want global,targets,project", order)
	}
	if rep.Decision != DecisionBlock || !rep.Blocked {
		t.Fatalf("rep = decision:%q blocked:%v, want block+blocked", rep.Decision, rep.Blocked)
	}
	if !strings.Contains(rep.Feedback, "denied target") {
		t.Fatalf("Feedback = %q, want denial reason", rep.Feedback)
	}
	// Activity order is native, global, project.
	var ids []string
	for _, a := range rep.Activity {
		ids = append(ids, a.ID)
	}
	if !reflect.DeepEqual(ids, []string{"native", "global", "project"}) {
		t.Fatalf("activity order = %v", ids)
	}
	// The rewrite recorded before the denial is still visible.
	if string(rep.Rewrite) != `{"path":"b.go"}` {
		t.Fatalf("Rewrite = %s", rep.Rewrite)
	}
}

func TestEnginePost(t *testing.T) {
	for _, event := range []string{EventPostToolUse, EventPostToolUseFailure} {
		t.Run(event, func(t *testing.T) {
			entry := postEntry("post", event)
			cat := Catalog{Enabled: true, Limit: 1, Entries: []Entry{entry}}
			for _, body := range []string{
				`{"decision":"block","reason":"no"}`,
				`{"decision":"halt","reason":"no"}`,
				`{"rewrite":{"path":"x"}}`,
				`{"continue":true,"message":"no"}`,
			} {
				exec := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
					return Execution{Stdout: []byte(body)}, nil
				}}
				eng := &Engine{Catalog: cat, Executor: exec}
				rep := eng.Evaluate(context.Background(), Input{Event: event, ToolName: "file.edit"}, State{})
				if rep.Decision != DecisionAllow || rep.Blocked || rep.Continue {
					t.Fatalf("body %s: rep = decision:%q blocked:%v continue:%v, want allow", body, rep.Decision, rep.Blocked, rep.Continue)
				}
				if len(rep.Failed) != 1 || rep.Failed[0].ID != "post" {
					t.Fatalf("body %s: failed = %+v, want post execution failure", body, rep.Failed)
				}
				if len(rep.Findings) != 1 || rep.Findings[0].Failure == "" {
					t.Fatalf("body %s: findings = %+v, want failure finding", body, rep.Findings)
				}
			}
			// Feedback message is accepted on post events.
			exec := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
				return Execution{Stdout: []byte(`{"message":"post advice"}`)}, nil
			}}
			eng := &Engine{Catalog: cat, Executor: exec}
			rep := eng.Evaluate(context.Background(), Input{Event: event, ToolName: "file.edit"}, State{})
			if rep.Decision != DecisionAllow || rep.Blocked || !strings.Contains(rep.Feedback, "post advice") {
				t.Fatalf("feedback rep = %+v", rep)
			}
		})
	}
	// A native hook returning a denial on a post event is rejected too.
	entry := postEntry("native-post", EventPostToolUse)
	native := Native{
		Metadata: Metadata{ID: "native-post", Event: EventPostToolUse, Default: true, InterventionLimit: 1},
		Handle: func(ctx context.Context, in Input) (Output, error) {
			return Output{Decision: DecisionBlock, Reason: "nope"}, nil
		},
	}
	cat := Catalog{Enabled: true, Limit: 1, Entries: []Entry{
		{Key: Key{Source: "builtin", ID: "native-post"}, Meta: native.Metadata, Definition: entry.Definition, Active: true},
	}}
	eng := &Engine{Catalog: cat, Native: []Native{native}}
	rep := eng.Evaluate(context.Background(), Input{Event: EventPostToolUse, ToolName: "file.edit"}, State{})
	if rep.Decision != DecisionAllow || rep.Blocked {
		t.Fatalf("native post denial was enforced: %+v", rep)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Failure == "" {
		t.Fatalf("native post findings = %+v", rep.Findings)
	}
}

func TestEngineBudget(t *testing.T) {
	// Two built-in requests combine into one continuation and name both
	// participants; State is not mutated.
	cat := Catalog{Enabled: true, Limit: 2, Entries: []Entry{
		turnEntry("first", true),
		turnEntry("second", true),
	}}
	natives := []Native{
		nativeHook("first", EventTurnEnd, Output{Continue: true, Message: "check one"}, nil),
		nativeHook("second", EventTurnEnd, Output{Continue: true, Message: "check two"}, nil),
	}
	state := State{Used: 0}
	eng := &Engine{Catalog: cat, Native: natives}
	rep := eng.Evaluate(context.Background(), Input{Event: EventTurnEnd}, state)
	if !rep.Continue || rep.Blocked {
		t.Fatalf("rep = continue:%v blocked:%v", rep.Continue, rep.Blocked)
	}
	if !reflect.DeepEqual(rep.Participants, []string{"first", "second"}) {
		t.Fatalf("Participants = %v", rep.Participants)
	}
	if !strings.Contains(rep.Feedback, "check one") || !strings.Contains(rep.Feedback, "check two") {
		t.Fatalf("Feedback = %q, want both requests", rep.Feedback)
	}
	if state.Used != 0 || len(state.Spent) != 0 {
		t.Fatalf("Evaluate mutated state: %+v", state)
	}

	// A spent built-in keeps its finding but cannot participate again.
	rep = eng.Evaluate(context.Background(), Input{Event: EventTurnEnd}, State{Used: 0, Spent: map[string]bool{"first": true}})
	if !rep.Continue || !reflect.DeepEqual(rep.Participants, []string{"second"}) {
		t.Fatalf("spent rep = continue:%v participants:%v", rep.Continue, rep.Participants)
	}
	if len(rep.Findings) != 2 {
		t.Fatalf("spent findings = %+v, want both retained", rep.Findings)
	}
	if strings.Contains(rep.Feedback, "check one") || !strings.Contains(rep.Feedback, "check two") {
		t.Fatalf("spent Feedback = %q", rep.Feedback)
	}

	// Budget exhausted: accepted, findings retained, no continuation.
	rep = eng.Evaluate(context.Background(), Input{Event: EventTurnEnd}, State{Used: 2})
	if rep.Continue || len(rep.Participants) != 0 {
		t.Fatalf("exhausted rep = continue:%v participants:%v", rep.Continue, rep.Participants)
	}
	if len(rep.Findings) != 2 {
		t.Fatalf("exhausted findings = %+v", rep.Findings)
	}

	// Retry reuses successful findings and retries only the failed required
	// check; a required failure blocks and suppresses continuation.
	reqEntry := Entry{
		Key:        Key{Source: "project", ID: "req"},
		Meta:       Metadata{Event: EventTurnEnd},
		Definition: config.HookDefinition{ID: "req", Event: EventTurnEnd, Command: "req", DataAccess: "summary", OnError: "block"},
		Active:     true,
	}
	okEntry := turnEntry("ok", false)
	cat2 := Catalog{Enabled: true, Limit: 2, Entries: []Entry{reqEntry, okEntry}}
	exec := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
		if e.ID == "req" {
			return Execution{}, errors.New("boom")
		}
		return Execution{Stdout: []byte(`{"continue":true,"message":"cached request"}`)}, nil
	}}
	reuse := map[Key]Finding{
		{Source: "project", ID: "ok"}: {Key: Key{Source: "project", ID: "ok"}, Output: Output{Decision: DecisionAllow, Continue: true, Message: "cached request"}},
	}
	eng2 := &Engine{Catalog: cat2, Executor: exec, Reuse: reuse}
	rep = eng2.Evaluate(context.Background(), Input{Event: EventTurnEnd}, State{Used: 0})
	if !reflect.DeepEqual(exec.calls, []string{"req"}) {
		t.Fatalf("executor calls = %v, want only the failed required check", exec.calls)
	}
	if !rep.Blocked || rep.Continue || len(rep.Participants) != 0 {
		t.Fatalf("required failure rep = blocked:%v continue:%v participants:%v", rep.Blocked, rep.Continue, rep.Participants)
	}
	if len(rep.Failed) != 1 || rep.Failed[0].ID != "req" {
		t.Fatalf("Failed = %+v", rep.Failed)
	}
	if !strings.Contains(rep.Feedback, "boom") || !strings.Contains(rep.Feedback, "cached request") {
		t.Fatalf("Feedback = %q", rep.Feedback)
	}

	// Cancellation wins and suppresses continuation/reminder.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rep = eng.Evaluate(ctx, Input{Event: EventTurnEnd}, State{})
	if !rep.Cancelled || rep.Continue || rep.Blocked || rep.Feedback != "" || len(rep.Participants) != 0 {
		t.Fatalf("cancelled rep = %+v", rep)
	}

	// Cancellation during execution wins after the call too.
	ctx2, cancel2 := context.WithCancel(context.Background())
	execCancel := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
		cancel2()
		return Execution{Stdout: []byte(`{"decision":"block","reason":"x"}`)}, nil
	}}
	eng3 := &Engine{Catalog: Catalog{Enabled: true, Limit: 1, Entries: []Entry{
		{Key: Key{Source: "project", ID: "deny"}, Meta: Metadata{Event: EventPreToolUse}, Definition: config.HookDefinition{ID: "deny", Event: EventPreToolUse, Command: "deny", DataAccess: "summary", OnError: "block"}, Active: true},
	}}, Executor: execCancel}
	rep = eng3.Evaluate(ctx2, Input{Event: EventPreToolUse, ToolName: "shell.run"}, State{})
	if !rep.Cancelled || rep.Blocked || rep.Decision != DecisionAllow {
		t.Fatalf("mid-call cancel rep = %+v", rep)
	}

	// Block suppresses continuation even with an eligible built-in request.
	denyEntry := Entry{
		Key:        Key{Source: "project", ID: "deny"},
		Meta:       Metadata{Event: EventTurnEnd},
		Definition: config.HookDefinition{ID: "deny", Event: EventTurnEnd, Command: "deny", DataAccess: "summary", OnError: "block"},
		Active:     true,
	}
	cat3 := Catalog{Enabled: true, Limit: 2, Entries: []Entry{denyEntry, turnEntry("first", true)}}
	execDeny := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
		if e.ID == "deny" {
			return Execution{}, errors.New("required failed")
		}
		return Execution{Stdout: []byte(`{"continue":true,"message":"x"}`)}, nil
	}}
	eng4 := &Engine{Catalog: cat3, Native: natives, Executor: execDeny}
	rep = eng4.Evaluate(context.Background(), Input{Event: EventTurnEnd}, State{Used: 0})
	if !rep.Blocked || rep.Continue || len(rep.Participants) != 0 {
		t.Fatalf("blocked+continue rep = blocked:%v continue:%v participants:%v", rep.Blocked, rep.Continue, rep.Participants)
	}
}

func TestEngineFeedback(t *testing.T) {
	long := strings.Repeat("é", 3000) // 6000 bytes of multibyte text
	entries := []Entry{
		{
			Key:        Key{Source: "project", ID: "long"},
			Meta:       Metadata{Event: EventPreToolUse},
			Definition: config.HookDefinition{ID: "long", Event: EventPreToolUse, Command: "long", DataAccess: "full", OnError: "warn"},
			Active:     true,
		},
		{
			Key:        Key{Source: "project", ID: "deny"},
			Meta:       Metadata{Event: EventPreToolUse},
			Definition: config.HookDefinition{ID: "deny", Event: EventPreToolUse, Command: "deny", DataAccess: "full", OnError: "warn"},
			Active:     true,
		},
	}
	exec := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
		if e.ID == "long" {
			return Execution{Stdout: []byte(`{"message":"` + long + `"}`)}, nil
		}
		return Execution{Stdout: []byte(`{"decision":"block","reason":"DENY_REASON"}`)}, nil
	}}
	eng := &Engine{Catalog: Catalog{Enabled: true, Limit: 1, Entries: entries}, Executor: exec}
	rep := eng.Evaluate(context.Background(), Input{Event: EventPreToolUse, ToolName: "shell.run"}, State{})
	if len(rep.Feedback) > 4096 {
		t.Fatalf("Feedback is %d bytes, want <= 4096", len(rep.Feedback))
	}
	if !utf8.ValidString(rep.Feedback) {
		t.Fatal("Feedback is not valid UTF-8")
	}
	if !strings.Contains(rep.Feedback, "DENY_REASON") {
		t.Fatalf("Feedback lost the denial: %q", rep.Feedback)
	}
	if !strings.Contains(rep.Feedback, "truncated") {
		t.Fatalf("Feedback missing omission marker: %q", rep.Feedback[:80])
	}
	if strings.Index(rep.Feedback, "DENY_REASON") > strings.Index(rep.Feedback, "é") {
		t.Fatalf("blocking reason must come before advisory feedback: %q", rep.Feedback[:80])
	}
}

func TestEngineInactive(t *testing.T) {
	entry := Entry{
		Key:        Key{Source: "project", ID: "gone"},
		Meta:       Metadata{Event: EventPreToolUse},
		Definition: config.HookDefinition{ID: "gone", Event: EventPreToolUse, Command: "gone", DataAccess: "summary", OnError: "block"},
		Active:     true,
	}
	exec := &fakeExecutor{run: func(ctx context.Context, e Entry, payload []byte) (Execution, error) {
		return Execution{}, ErrInactive
	}}
	eng := &Engine{Catalog: Catalog{Enabled: true, Limit: 1, Entries: []Entry{entry}}, Executor: exec}
	rep := eng.Evaluate(context.Background(), Input{Event: EventPreToolUse, ToolName: "shell.run"}, State{})
	if rep.Decision != DecisionAllow || rep.Blocked || rep.Continue || len(rep.Failed) != 0 || len(rep.Findings) != 0 {
		t.Fatalf("ErrInactive was enforced: %+v", rep)
	}
	if len(rep.Activity) != 1 || rep.Activity[0].Category != "inactive" {
		t.Fatalf("Activity = %+v, want inactive", rep.Activity)
	}
}
