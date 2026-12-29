package acp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/trust"
)

func TestHooksSessionRPC(t *testing.T) {
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "s1"})
	var (
		cancelMode atomic.Bool
		started    = make(chan struct{}, 1)
		gotReq     atomic.Value
	)
	manage := func(ctx context.Context, req acpwire.HooksRequest) (acpwire.HooksReply, error) {
		gotReq.Store(req)
		if cancelMode.Load() {
			started <- struct{}{}
			<-ctx.Done()
			return acpwire.HooksReply{}, ctx.Err()
		}
		return acpwire.HooksReply{Revision: "r1", Enabled: true, MaxContinuations: 1}, nil
	}
	_, sess := service.New(service.Deps{State: state, ManageHooks: manage})
	lookup := func(id string) (*service.Session, bool) {
		if id == "s1" {
			return sess, true
		}
		return nil, false
	}
	client := startTestAgent(t, func(srv *Server) {
		registerHooks(srv, lookup)
	})
	conn := rpc.NewConn(client, rpc.Handlers{})
	t.Cleanup(func() {
		_ = conn.Close()
		_ = client.Close()
		sess.Release()
	})

	// Unknown session is refused.
	var reply acpwire.HooksReply
	err := conn.Call(context.Background(), acpwire.MethodHooks, acpwire.HooksParams{
		SessionID: "nope", Request: acpwire.HooksRequest{Action: "list"},
	}, &reply)
	if err == nil {
		t.Fatal("session/hooks served an unknown session")
	}

	// A valid request reaches the bound session's dispatch.
	if err := conn.Call(context.Background(), acpwire.MethodHooks, acpwire.HooksParams{
		SessionID: "s1", Request: acpwire.HooksRequest{Action: "inspect", ID: "project:fmt"},
	}, &reply); err != nil {
		t.Fatalf("session/hooks: %v", err)
	}
	if reply.Revision != "r1" || !reply.Enabled || reply.MaxContinuations != 1 {
		t.Fatalf("reply = %+v", reply)
	}
	req, _ := gotReq.Load().(acpwire.HooksRequest)
	if req.Action != "inspect" || req.ID != "project:fmt" {
		t.Fatalf("forwarded request = %+v", req)
	}

	// Cancellation reaches the handler's context and ends the call.
	cancelMode.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		var r acpwire.HooksReply
		done <- conn.Call(ctx, acpwire.MethodHooks, acpwire.HooksParams{
			SessionID: "s1", Request: acpwire.HooksRequest{Action: "list"},
		}, &r)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled call returned success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled call did not return")
	}
}

func TestHooksProjectTrustRPC(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	dataDir := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("MARSHAL_CONFIG_DIR", filepath.Join(home, ".config", "marshal"))
	t.Setenv("MARSHAL_DATA_DIR", dataDir)
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(
		"[[hooks.entries]]\nid = \"fmt\"\nevent = \"post_tool_use\"\ncommand = \"echo fmt\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := &agentHost{
		projectRoot: root,
		dataDir:     dataDir,
		log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	anyStatus, err := h.projectTrust(context.Background(), nil)
	if err != nil {
		t.Fatalf("project/trust: %v", err)
	}
	status := anyStatus.(acpwire.TrustStatus)
	if len(status.Hooks) != 1 || status.Hooks[0].ID != "fmt" || status.Hooks[0].Fingerprint == "" {
		t.Fatalf("project trust hooks = %+v", status.Hooks)
	}

	// A stale selection records nothing and answers Changed with the
	// refreshed status so the client re-renders the review.
	params, _ := json.Marshal(acpwire.ProjectTrustAcceptParams{
		Fingerprint: status.Fingerprint, Decision: acpwire.TrustPermanent,
		HookSelections: []acpwire.HookSelection{{
			Source: "project", ID: "fmt", Fingerprint: "stale-fp", Decision: "approve",
		}},
	})
	anyResult, err := h.projectTrustAccept(context.Background(), params)
	if err != nil {
		t.Fatalf("stale selection: %v", err)
	}
	result := anyResult.(acpwire.TrustAcceptResult)
	if !result.Changed || result.Status.Root == "" || len(result.Status.Hooks) != 1 {
		t.Fatalf("stale selection result = %+v", result)
	}
	trusted, err := trust.StatusFor(trust.NewStore(dataDir), root)
	if err != nil {
		t.Fatal(err)
	}
	if trusted.Trusted {
		t.Fatal("stale selection recorded folder trust")
	}
	records, err := trust.NewStore(dataDir).Hooks(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("stale selection recorded hooks: %+v", records)
	}
}
