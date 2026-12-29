package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/acpwire"
)

func writeHookEvent(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "event.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const validHookEvent = `{"version":1,"event":"pre_tool_use","tool_name":"shell.run","args":{"command":"go test ./..."}}`

func TestHooksArgs(t *testing.T) {
	validFile := writeHookEvent(t, validHookEvent)
	previewFile := writeHookEvent(t, `{"version":1,"event":"turn_end"}`)
	arrayFile := writeHookEvent(t, `[{"version":1,"event":"turn_end"}]`)
	missingVersion := writeHookEvent(t, `{"event":"turn_end"}`)
	wrongVersion := writeHookEvent(t, `{"version":2,"event":"turn_end"}`)
	unknownEvent := writeHookEvent(t, `{"version":1,"event":"session_start"}`)
	trailing := writeHookEvent(t, validHookEvent+` {"version":1,"event":"turn_end"}`)
	malformed := writeHookEvent(t, `{"version":1,"event":`)
	notUTF8 := writeHookEvent(t, "{\"version\":1,\"event\":\"turn_end\",\"x\":\"\xff\"}")
	missing := filepath.Join(t.TempDir(), "missing.json")

	cases := []struct {
		name    string
		args    []string
		wantErr bool
		want    acpwire.HooksRequest
	}{
		{name: "list", args: []string{"list"}, want: acpwire.HooksRequest{Action: "list"}},
		{name: "validate", args: []string{"validate"}, want: acpwire.HooksRequest{Action: "validate"}},
		{name: "inspect bare", args: []string{"inspect", "fmt"}, want: acpwire.HooksRequest{Action: "inspect", ID: "fmt"}},
		{name: "inspect project", args: []string{"inspect", "project:fmt"}, want: acpwire.HooksRequest{Action: "inspect", Source: "project", ID: "fmt"}},
		{name: "inspect global", args: []string{"inspect", "global:fmt"}, want: acpwire.HooksRequest{Action: "inspect", Source: "global", ID: "fmt"}},
		{name: "inspect builtin", args: []string{"inspect", "builtin:verification-reminder"}, want: acpwire.HooksRequest{Action: "inspect", Source: "builtin", ID: "verification-reminder"}},
		{name: "inspect bad qualifier", args: []string{"inspect", "plugin:fmt"}, wantErr: true},
		{name: "inspect empty id", args: []string{"inspect", ""}, wantErr: true},
		{name: "inspect empty after qualifier", args: []string{"inspect", "project:"}, wantErr: true},
		{name: "inspect missing id", args: []string{"inspect"}, wantErr: true},
		{name: "inspect extra arg", args: []string{"inspect", "fmt", "extra"}, wantErr: true},
		{name: "list extra arg", args: []string{"list", "x"}, wantErr: true},
		{name: "validate extra arg", args: []string{"validate", "x"}, wantErr: true},
		{name: "no args", args: nil, wantErr: true},
		{name: "unknown command", args: []string{"save"}, wantErr: true},
		{
			name: "test", args: []string{"test", "project:fmt", "--event-file", validFile},
			want: acpwire.HooksRequest{Action: "test", Source: "project", ID: "fmt", EventJSON: validHookEvent},
		},
		{
			name: "test equals form", args: []string{"test", "fmt", "--event-file=" + validFile},
			want: acpwire.HooksRequest{Action: "test", ID: "fmt", EventJSON: validHookEvent},
		},
		{
			name: "preview", args: []string{"test", "fmt", "--event-file", previewFile, "--preview"},
			want: acpwire.HooksRequest{Action: "preview", ID: "fmt", EventJSON: `{"version":1,"event":"turn_end"}`},
		},
		{name: "test missing id", args: []string{"test", "--event-file", validFile}, wantErr: true},
		{name: "test flag before id", args: []string{"test", "--preview", "fmt", "--event-file", validFile}, wantErr: true},
		{name: "test missing event file", args: []string{"test", "fmt"}, wantErr: true},
		{name: "preview without event file", args: []string{"test", "fmt", "--preview"}, wantErr: true},
		{name: "event file flag missing value", args: []string{"test", "fmt", "--event-file"}, wantErr: true},
		{name: "event file flag empty equals", args: []string{"test", "fmt", "--event-file="}, wantErr: true},
		{name: "event file flag next is flag", args: []string{"test", "fmt", "--event-file", "--preview"}, wantErr: true},
		{name: "repeated event file", args: []string{"test", "fmt", "--event-file", validFile, "--event-file", validFile}, wantErr: true},
		{name: "repeated preview", args: []string{"test", "fmt", "--event-file", validFile, "--preview", "--preview"}, wantErr: true},
		{name: "extra flag", args: []string{"test", "fmt", "--event-file", validFile, "--json"}, wantErr: true},
		{name: "extra argument", args: []string{"test", "fmt", "--event-file", validFile, "extra"}, wantErr: true},
		{name: "missing file", args: []string{"test", "fmt", "--event-file", missing}, wantErr: true},
		{name: "malformed json", args: []string{"test", "fmt", "--event-file", malformed}, wantErr: true},
		{name: "trailing json", args: []string{"test", "fmt", "--event-file", trailing}, wantErr: true},
		{name: "json array", args: []string{"test", "fmt", "--event-file", arrayFile}, wantErr: true},
		{name: "missing version", args: []string{"test", "fmt", "--event-file", missingVersion}, wantErr: true},
		{name: "wrong version", args: []string{"test", "fmt", "--event-file", wrongVersion}, wantErr: true},
		{name: "unknown event", args: []string{"test", "fmt", "--event-file", unknownEvent}, wantErr: true},
		{name: "not utf8", args: []string{"test", "fmt", "--event-file", notUTF8}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hookArgs(tc.args)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("hookArgs(%q) succeeded: %+v", tc.args, got)
				}
				if strings.Contains(err.Error(), "secret-sample-token") {
					t.Fatalf("error echoes sample data: %v", err)
				}
				// Nothing may be invoked for rejected input.
				called := false
				runErr := runHooks(context.Background(), tc.args, io.Discard, io.Discard, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
					called = true
					return acpwire.HooksReply{}, nil
				})
				if runErr == nil || called {
					t.Fatalf("runHooks on invalid input: err=%v called=%v", runErr, called)
				}
				return
			}
			if err != nil {
				t.Fatalf("hookArgs(%q): %v", tc.args, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("hookArgs(%q) = %+v, want %+v", tc.args, got, tc.want)
			}
		})
	}
}

func TestHooksArgsDoesNotEchoSample(t *testing.T) {
	for _, content := range []string{
		`{"version":1,"event":"turn_end","secret":"secret-sample-token","bad":}`,
		`{"version":1,"event":"secret-sample-token"}`,
		`not-json secret-sample-token`,
	} {
		file := writeHookEvent(t, content)
		_, err := hookArgs([]string{"test", "fmt", "--event-file", file})
		if err == nil {
			t.Fatalf("hookArgs accepted %q", content)
		}
		if strings.Contains(err.Error(), "secret-sample-token") {
			t.Fatalf("error for %q echoes sample data: %v", content, err)
		}
	}
}

func TestHooksCLIStatus(t *testing.T) {
	validFile := writeHookEvent(t, validHookEvent)
	previewFile := writeHookEvent(t, `{"version":1,"event":"turn_end"}`)

	t.Run("records context and invokes once", func(t *testing.T) {
		type key struct{}
		ctx := context.WithValue(context.Background(), key{}, "ctx-value")
		var calls int
		var gotReq acpwire.HooksRequest
		var gotCtx context.Context
		var out, errOut bytes.Buffer
		err := runHooks(ctx, []string{"inspect", "project:fmt"}, &out, &errOut, func(c context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
			calls++
			gotCtx = c
			gotReq = req
			return acpwire.HooksReply{Revision: "r1", Enabled: true, MaxContinuations: 1}, nil
		})
		if err != nil {
			t.Fatalf("runHooks: %v", err)
		}
		if calls != 1 {
			t.Fatalf("call count = %d, want 1", calls)
		}
		if gotCtx.Value(key{}) != "ctx-value" {
			t.Fatal("service did not receive the caller context")
		}
		if gotReq.Action != "inspect" || gotReq.Source != "project" || gotReq.ID != "fmt" {
			t.Fatalf("request = %+v", gotReq)
		}
		var reply acpwire.HooksReply
		dec := json.NewDecoder(&out)
		if err := dec.Decode(&reply); err != nil {
			t.Fatalf("stdout is not a reply: %v (%q)", err, out.String())
		}
		var extra json.RawMessage
		if err := dec.Decode(&extra); err != io.EOF {
			t.Fatalf("stdout has more than one JSON object: %q", out.String())
		}
		if reply.Revision != "r1" {
			t.Fatalf("reply = %+v", reply)
		}
	})

	t.Run("execution error with nil go error is nonzero", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := runHooks(context.Background(), []string{"inspect", "fmt"}, &out, &errOut, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			return acpwire.HooksReply{ErrorCode: "execution", Reason: "hook exited 1"}, nil
		})
		if err == nil {
			t.Fatal("expected non-nil error for structured execution failure")
		}
		if !strings.Contains(errOut.String(), "hook exited 1") {
			t.Fatalf("stderr = %q", errOut.String())
		}
		var reply acpwire.HooksReply
		if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
			t.Fatalf("stdout is not a reply: %v", err)
		}
		if reply.ErrorCode != "execution" {
			t.Fatalf("reply = %+v", reply)
		}
	})

	t.Run("block finding is success and warns before dispatch", func(t *testing.T) {
		var out, errOut bytes.Buffer
		sawWarning := false
		err := runHooks(context.Background(), []string{"test", "fmt", "--event-file", validFile}, &out, &errOut, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			sawWarning = strings.Contains(errOut.String(), "real side effects")
			return acpwire.HooksReply{Result: &acpwire.HookResult{Decision: "block", Feedback: "fix it"}}, nil
		})
		if err != nil {
			t.Fatalf("valid block finding returned error: %v", err)
		}
		if !sawWarning {
			t.Fatal("missing real-side-effects warning before dispatch")
		}
		var reply acpwire.HooksReply
		if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
			t.Fatalf("stdout is not a reply: %v", err)
		}
		if reply.Result == nil || reply.Result.Decision != "block" {
			t.Fatalf("reply = %+v", reply)
		}
	})

	t.Run("preview prints no side effects warning", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := runHooks(context.Background(), []string{"test", "fmt", "--event-file", previewFile, "--preview"}, &out, &errOut, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			return acpwire.HooksReply{Result: &acpwire.HookResult{Category: "preview"}}, nil
		})
		if err != nil {
			t.Fatalf("runHooks: %v", err)
		}
		if strings.Contains(errOut.String(), "real side effects") {
			t.Fatalf("preview warned about side effects: %q", errOut.String())
		}
	})

	t.Run("ambiguous id fails", func(t *testing.T) {
		var out, errOut bytes.Buffer
		err := runHooks(context.Background(), []string{"inspect", "fmt"}, &out, &errOut, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			return acpwire.HooksReply{ErrorCode: "invalid", Reason: `hook id "fmt" is ambiguous; qualify it as source:id`}, nil
		})
		if err == nil {
			t.Fatal("expected non-nil error for ambiguous id")
		}
		if exitCode(err) != 1 {
			t.Fatalf("exit code = %d, want 1", exitCode(err))
		}
	})

	t.Run("invalid input is a usage exit", func(t *testing.T) {
		err := runHooks(context.Background(), []string{"inspect", "bad:fmt"}, io.Discard, io.Discard, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			t.Fatal("service invoked for invalid input")
			return acpwire.HooksReply{}, nil
		})
		if err == nil {
			t.Fatal("expected error")
		}
		if exitCode(err) != 2 {
			t.Fatalf("exit code = %d, want 2", exitCode(err))
		}
	})

	t.Run("cancelled context does not invoke", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		called := false
		err := runHooks(ctx, []string{"list"}, io.Discard, io.Discard, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			called = true
			return acpwire.HooksReply{}, nil
		})
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if called {
			t.Fatal("service invoked after cancellation")
		}
	})

	t.Run("cancellation during call fails even with nil service error", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		err := runHooks(ctx, []string{"list"}, io.Discard, io.Discard, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			cancel()
			return acpwire.HooksReply{}, nil
		})
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	})

	t.Run("output failure is nonzero", func(t *testing.T) {
		err := runHooks(context.Background(), []string{"list"}, failingWriter{}, io.Discard, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
			return acpwire.HooksReply{Revision: "r1"}, nil
		})
		if err == nil {
			t.Fatal("expected error when stdout write fails")
		}
	})

	t.Run("denied and unavailable are nonzero", func(t *testing.T) {
		for _, code := range []string{"denied", "unavailable", "changed", "busy"} {
			var out, errOut bytes.Buffer
			err := runHooks(context.Background(), []string{"list"}, &out, &errOut, func(context.Context, acpwire.HooksRequest) (acpwire.HooksReply, error) {
				return acpwire.HooksReply{ErrorCode: code, Reason: "no"}, nil
			})
			if err == nil {
				t.Fatalf("error code %s returned nil error", code)
			}
		}
	})
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

