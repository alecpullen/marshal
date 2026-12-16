package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge"
	"marshal/web/bridge/drainstate"
)

func TestFactoryStartupOrdering(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	owned, err := bridge.OpenFactoryStore(filepath.Join(state, "factory", "v1"))
	if err != nil {
		t.Fatal(err)
	}
	defer owned.Close()
	err = run(context.Background(), []string{"--workspace", filepath.Join(root, "workspace.json"), "--state-dir", state, "--cwd-root", root, "--egress", "off", "--preview-addr", "off"}, io.Discard, io.Discard)
	if !errors.Is(err, bridge.ErrFactoryLocked) {
		t.Fatalf("startup must refuse owned journal before starting work: %v", err)
	}
	if !strings.Contains(err.Error(), "open factory") {
		t.Fatalf("missing startup phase: %v", err)
	}
}

type startupEffects struct {
	observed   chan struct{}
	executed   chan struct{}
	entered    chan struct{}
	release    <-chan struct{}
	observeErr error
}

func (e *startupEffects) Observe(ctx context.Context, _ bridge.FactoryItem) (bridge.FactoryObservation, error) {
	select {
	case e.observed <- struct{}{}:
	default:
	}
	if e.entered != nil {
		select {
		case e.entered <- struct{}{}:
		default:
		}
	}
	if e.release != nil {
		select {
		case <-e.release:
		case <-ctx.Done():
			return bridge.FactoryObservation{}, ctx.Err()
		}
	}
	if e.observeErr != nil {
		return bridge.FactoryObservation{}, e.observeErr
	}
	return bridge.FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, nil
}

func (e *startupEffects) Execute(_ context.Context, _ bridge.FactoryItem, fx bridge.FactoryEffect) (bridge.FactoryOutcome, error) {
	select {
	case e.executed <- struct{}{}:
	default:
	}
	return bridge.FactoryOutcome{EffectID: fx.ID, Confirmed: true}, nil
}

func persistQueuedFactoryItem(t *testing.T, stateDir string) {
	t.Helper()
	store, err := bridge.OpenFactoryStore(filepath.Join(stateDir, "factory", "v1"))
	if err != nil {
		t.Fatal(err)
	}
	req := bridge.FactoryCreate{RequestID: "create", Title: "task", Plan: "plan", Config: bridge.FactoryConfig{RepoID: "repo", Native: true, NoRequiredCIAcknowledged: true}}
	item, err := store.Create(req, time.Now())
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	_, err = store.Update(item.ID, "approve", item.Version, []byte(`{"kind":"approve"}`), func(i *bridge.FactoryItem) error {
		i.State = "queued"
		i.BaseSHA = "base"
		i.ApprovedAt = time.Now()
		i.Approvals = []bridge.FactoryApproval{{Revision: 1, Plan: req.Plan, PlanHash: bridge.FactoryPlanHash(req.Plan, ""), Config: req.Config, ApprovedAt: i.ApprovedAt}}
		i.Grants = []bridge.FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		return nil
	}, time.Now())
	if err != nil {
		store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func factoryStartupArgs(socket, state, workspace string) []string {
	return []string{
		"--socket", socket,
		"--web-listen", "unix",
		"--public-url", "http://web",
		"--state-dir", state,
		"--workspace", workspace,
		"--egress", "off",
		"--preview-addr", "off",
	}
}

func factoryLocalArgs(socket, state, workspace string) []string {
	return []string{
		"--socket", socket,
		"--state-dir", state,
		"--workspace", workspace,
		"--egress", "off",
		"--preview-addr", "off",
	}
}

func waitForStartupSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func factoryGet(t *testing.T, client *http.Client, url string) (int, http.Header, string) {
	t.Helper()
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	return resp.StatusCode, resp.Header, string(body)
}

func assertStartupRecovery(t *testing.T, status int, header http.Header, body string) {
	t.Helper()
	if status != http.StatusServiceUnavailable {
		t.Fatalf("gated status = %d, want 503: %s", status, body)
	}
	if got := header.Get("Retry-After"); got != "1" {
		t.Fatalf("Retry-After = %q, want 1", got)
	}
	if body != startupRecoveryBody {
		t.Fatalf("gated body = %q, want %q", body, startupRecoveryBody)
	}
}

func waitForFactoryStatus(t *testing.T, client *http.Client, url string, want int, contains string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		status, _, body := factoryGet(t, client, url)
		if status == want && strings.Contains(body, contains) {
			return
		}
		last = body
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not reach status %d: %s", url, want, last)
}

func reopenFactoryStore(t *testing.T, stateDir string) {
	t.Helper()
	store, err := bridge.OpenFactoryStore(filepath.Join(stateDir, "factory", "v1"))
	if err != nil {
		t.Fatalf("factory journal still locked: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestFactoryStartupRecoveryBeforeDispatchAndParkedSkip(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	ws := bridge.NewWorkspace(filepath.Join(root, "workspace.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	if err := ws.PutAgent(bridge.Agent{ID: "parked", Project: root, FactoryItemID: "old-item", FactoryRole: "implementer", FactoryParked: true}); err != nil {
		t.Fatal(err)
	}
	fleet := bridge.NewFleet(ws, "nonexistent-fixture-binary", nil, state, bridge.Limits{}, "")
	defer fleet.Close()
	persistQueuedFactoryItem(t, state)
	effects := &startupEffects{observed: make(chan struct{}, 2), executed: make(chan struct{}, 2)}
	store, controller, err := openFactory(state, ws, fleet, effects)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := controller.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-effects.observed:
	default:
		t.Fatal("recovery did not observe persisted item")
	}
	select {
	case <-effects.executed:
		t.Fatal("work dispatched during recovery")
	default:
	}
	if errs := fleet.ReattachAll(context.Background()); len(errs) != 0 {
		t.Fatalf("parked factory worker reattached: %v", errs)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- controller.Run(ctx) }()
	select {
	case <-effects.executed:
	case <-time.After(time.Second):
		t.Fatal("scheduler did not dispatch after recovery")
	}
	if err := controller.Quiesce(); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
}

func TestStartupServesWhileFactoryRecoveryIsBlocked(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	root := t.TempDir()
	socket := localSocketPath(t)
	web := filepath.Join(filepath.Dir(socket), "web.sock")
	state := filepath.Join(root, "state")
	workspace := filepath.Join(root, "workspace.json")
	ws := bridge.NewWorkspace(workspace)
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	persistQueuedFactoryItem(t, state)

	release := make(chan struct{})
	effects := &startupEffects{
		observed: make(chan struct{}, 4),
		executed: make(chan struct{}, 4),
		entered:  make(chan struct{}, 4),
		release:  release,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runWithFactoryRecovery(ctx, factoryStartupArgs(socket, state, workspace), io.Discard, io.Discard,
			func(*bridge.Fleet) bridge.FactoryEffects { return effects },
			(*bridge.FactoryController).Recover)
	}()

	waitForStartupSignal(t, effects.entered, "blocked factory observation")
	waitForDaemonAt(t, socketClient(socket), "daemon")
	waitForDaemonAt(t, socketClient(web), "web")

	status, _, body := factoryGet(t, socketClient(socket), "http://daemon/api/factory/health")
	if status != http.StatusOK {
		t.Fatalf("factory health status = %d: %s", status, body)
	}
	var health bridge.FactoryHealth
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatalf("decode factory health: %v", err)
	}
	if health.Scheduler != "waiting" {
		t.Fatalf("factory scheduler = %q, want waiting", health.Scheduler)
	}

	for _, clientURL := range []struct {
		client *http.Client
		url    string
	}{
		{socketClient(socket), "http://daemon/api/secrets/status"},
		{socketClient(web), "http://web/api/secrets/status"},
	} {
		status, header, body := factoryGet(t, clientURL.client, clientURL.url)
		assertStartupRecovery(t, status, header, body)
	}
	select {
	case <-effects.executed:
		t.Fatal("work dispatched while recovery was blocked")
	default:
	}

	close(release)
	waitForFactoryStatus(t, socketClient(socket), "http://daemon/api/secrets/status", http.StatusOK, "backend")
	waitForFactoryStatus(t, socketClient(web), "http://web/api/secrets/status", http.StatusOK, "backend")

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after cancellation; want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after cancellation")
	}
}

func TestStartupFactoryRecoveryCancellation(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	root := t.TempDir()
	socket := localSocketPath(t)
	state := filepath.Join(root, "state")
	workspace := filepath.Join(root, "workspace.json")
	ws := bridge.NewWorkspace(workspace)
	if _, err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	persistQueuedFactoryItem(t, state)
	effects := &startupEffects{
		observed: make(chan struct{}, 4),
		executed: make(chan struct{}, 4),
		entered:  make(chan struct{}, 4),
		release:  make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runWithFactoryRecovery(ctx, factoryLocalArgs(socket, state, workspace), io.Discard, io.Discard,
			func(*bridge.Fleet) bridge.FactoryEffects { return effects },
			(*bridge.FactoryController).Recover)
	}()

	waitForStartupSignal(t, effects.entered, "blocked factory observation")
	waitForDaemonAt(t, socketClient(socket), "daemon")
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after cancellation; want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancelled recovery did not join")
	}
	if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket still present after cancelled recovery: %v", err)
	}
	reopenFactoryStore(t, state)
}

func TestStartupFactoryRecoveryFailure(t *testing.T) {
	t.Run("failing observation is absorbed", func(t *testing.T) {
		root := t.TempDir()
		state := filepath.Join(root, "state")
		ws := bridge.NewWorkspace(filepath.Join(root, "workspace.json"))
		if _, err := ws.Load(); err != nil {
			t.Fatal(err)
		}
		fleet := bridge.NewFleet(ws, "nonexistent-fixture-binary", nil, state, bridge.Limits{}, "")
		defer fleet.Close()
		persistQueuedFactoryItem(t, state)
		observationErr := errors.New("observation refused")
		effects := &startupEffects{observed: make(chan struct{}, 2), executed: make(chan struct{}, 2), observeErr: observationErr}
		store, controller, err := openFactory(state, ws, fleet, effects)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		if err := controller.Recover(context.Background()); err != nil {
			t.Fatalf("observation failure must be absorbed by reconciliation: %v", err)
		}
	})

	t.Run("controller boundary error fails startup", func(t *testing.T) {
		isolateWebbridgeEnv(t)
		t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
		root := t.TempDir()
		socket := localSocketPath(t)
		state := filepath.Join(root, "state")
		workspace := filepath.Join(root, "workspace.json")
		ws := bridge.NewWorkspace(workspace)
		if _, err := ws.Load(); err != nil {
			t.Fatal(err)
		}
		persistQueuedFactoryItem(t, state)
		injected := errors.New("injected recovery failure")
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- runWithFactoryRecovery(ctx, factoryLocalArgs(socket, state, workspace), io.Discard, io.Discard,
				func(fleet *bridge.Fleet) bridge.FactoryEffects { return bridge.NewFactoryEffects(fleet) },
				func(*bridge.FactoryController, context.Context) error { return injected })
		}()
		select {
		case err := <-done:
			if !errors.Is(err, injected) {
				t.Fatalf("run error = %v, want injected error", err)
			}
			if !strings.Contains(err.Error(), "recover factory") {
				t.Fatalf("run error = %v, want recovery phase", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("failed recovery did not return")
		}
		if _, err := os.Stat(socket); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("socket still present after failed recovery: %v", err)
		}
		reopenFactoryStore(t, state)
	})
}

func TestStartupFailureClosesSocketsBeforeServing(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	root := t.TempDir()
	socket := localSocketPath(t)
	web := filepath.Join(filepath.Dir(socket), "web.sock")
	args := factoryStartupArgs(socket, filepath.Join(root, "state"), filepath.Join(root, "workspace.json"))
	args = append(args, "--web-proxy-secret-file", filepath.Join(root, "missing-secret"))

	err := run(context.Background(), args, io.Discard, io.Discard)
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "--web-proxy-secret-file") {
		t.Fatalf("run error = %v, want missing proxy secret", err)
	}
	for _, path := range []string{socket, web} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("socket %s still present after failed startup: %v", path, err)
		}
	}
}

func TestStartupActivationWaitsForFactoryRecovery(t *testing.T) {
	isolateWebbridgeEnv(t)
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())
	inst := newActivationInstance(t, testBinary(t))
	inst.saveRecord(drainstate.PhaseActivating, true)
	persistQueuedFactoryItem(t, inst.stateDir)

	release := make(chan struct{})
	effects := &startupEffects{
		observed: make(chan struct{}, 4),
		executed: make(chan struct{}, 4),
		entered:  make(chan struct{}, 4),
		release:  release,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runWithFactoryRecovery(ctx, inst.serviceArgs(inst.pair.Marshal.Path), io.Discard, io.Discard,
			func(*bridge.Fleet) bridge.FactoryEffects { return effects },
			(*bridge.FactoryController).Recover)
	}()

	waitForStartupSignal(t, effects.entered, "blocked factory observation")
	inst.awaitServing()
	if rec := inst.record(); rec.Phase != drainstate.PhaseActivating {
		t.Fatalf("activation committed before recovery succeeded: phase = %q", rec.Phase)
	}

	close(release)
	inst.awaitPhase(drainstate.PhaseActive)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run returned %v after cancellation; want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after cancellation")
	}
}
