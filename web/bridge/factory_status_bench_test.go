package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The benchmarks in this file measure the two routes a Studio poll leans on —
// the full statuses read and the queue — over a journal shaped like a busy
// host's. They exist to say where the time goes before it is changed, and to
// prove the targets afterwards: a 250-item journal on which one item's status
// is answered under 100 ms, the full read under 2 s, and the queue under 1 s.
//
// The shape is the one the design names (fast factory statuses, D3/D4): most
// items have an implementer checkout with a real git repository on disk, a
// quarter are queued behind a need, eight hold lanes, and several of the
// checkouts belong to parked workers.

// benchGit runs one git command in a checkout and returns its trimmed output.
func benchGit(tb testing.TB, dir string, args ...string) string {
	tb.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=marshal", "GIT_AUTHOR_EMAIL=marshal@local",
		"GIT_COMMITTER_NAME=marshal", "GIT_COMMITTER_EMAIL=marshal@local")
	out, err := cmd.CombinedOutput()
	if err != nil {
		tb.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// benchCopyTree copies one directory tree, so every item's checkout is a real
// repository without 250 clones in the benchmark's setup.
func benchCopyTree(tb testing.TB, dst, src string) {
	tb.Helper()
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		info, err := d.Info()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		tb.Fatalf("copy %s: %v", src, err)
	}
}

// benchCheckoutTemplate builds one git repository and answers it and the sha of
// its first commit: the head an item's delivery pull request carries, so the
// unpushed count has two distinct heads to walk between.
func benchCheckoutTemplate(tb testing.TB, dir string) (string, string) {
	tb.Helper()
	repo := filepath.Join(dir, "checkout-template")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		tb.Fatal(err)
	}
	benchGit(tb, repo, "init", "-q", "-b", "main")
	benchGit(tb, repo, "commit", "-q", "--allow-empty", "-m", "one")
	first := benchGit(tb, repo, "rev-parse", "HEAD")
	benchGit(tb, repo, "commit", "-q", "--allow-empty", "-m", "two")
	benchGit(tb, repo, "commit", "-q", "--allow-empty", "-m", "three")
	return repo, first
}

// benchFactoryJournal builds a factory over n items and answers the API both
// routes are served by.
//
// It is a benchmark rather than a test fixture, so it reports its setup cost
// once and never inside the timed loop: every checkout is created here, and the
// reads it measures are the ones a poll makes with the journal already on disk.
func benchFactoryJournal(tb testing.TB, n int) (*factoryAPI, *FactoryController) {
	tb.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		tb.Skip("git not installed")
	}
	dir := tb.TempDir()
	ws := NewWorkspace(filepath.Join(dir, "fleet.json"))
	if _, err := ws.Load(); err != nil {
		tb.Fatal(err)
	}
	f := NewFleet(ws, "", nil, filepath.Join(dir, "state"), Limits{}, "")
	tb.Cleanup(f.Close)
	if f.git == nil {
		tb.Skip("git not installed")
	}
	store, err := OpenFactoryStore(filepath.Join(dir, "factory"))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = store.Close() })
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	ctl := NewFactoryController(store, &recoveryEffects{}, func() time.Time { return now })
	f.SetFactoryController(ctl)

	tmpl, firstCommit := benchCheckoutTemplate(tb, dir)

	// Every item whose worker kept a checkout gets one, and the checkout is
	// named by the agent record exactly as a spawn names it.
	type shape struct {
		state     string
		parked    bool
		checkout  bool
		holdsLane bool
		onNeed    bool
		// approved gives the item an approval, which is what carries the plan
		// and spec a real item holds: an approval duplicates both, so this is
		// the payload the status read's deep copies are measured on.
		approved bool
		pr       bool
	}
	// A quarter of the journal is queued behind a need, eight items hold a
	// lane, and the rest are implementing with a parked worker's checkout.
	shapes := make([]shape, n)
	for k := range shapes {
		switch {
		case k < 8:
			shapes[k] = shape{state: "implementing", holdsLane: true, checkout: true, approved: true}
		case k%4 == 0:
			shapes[k] = shape{state: "queued", onNeed: true, approved: true}
		case k%7 == 0:
			shapes[k] = shape{state: "ready", approved: true, pr: true}
		default:
			shapes[k] = shape{state: "implementing", parked: true, checkout: true, approved: true}
		}
	}

	// The plan and spec a real item carries: a page or so of each, which every
	// status read deep-copies once per admitted-action probe.
	benchPlan := strings.Repeat("## step\nimplement the thing carefully, and check it.\n", 90)
	benchSpec := strings.Repeat("The factory shall do the thing, and say what it did.\n", 60)

	ids := make([]string, n)
	for k := 0; k < n; k++ {
		req := factoryReq()
		req.RequestID = fmt.Sprintf("bench-%03d", k)
		req.Title = fmt.Sprintf("item %03d", k)
		req.Plan, req.Spec = benchPlan, benchSpec
		item, err := store.Create(req, now)
		if err != nil {
			tb.Fatalf("create item %d: %v", k, err)
		}
		ids[k] = item.ID
	}
	for k := 0; k < n; k++ {
		sh := shapes[k]
		agentID := "impl-" + ids[k]
		mutate := func(dst *FactoryItem) error {
			dst.State = sh.state
			if sh.onNeed {
				dst.Needs = []string{ids[0]}
			}
			if sh.approved {
				dst.Approvals = []FactoryApproval{{
					Revision: 1, Plan: benchPlan, Spec: benchSpec,
					PlanHash: FactoryPlanHash(benchPlan, benchSpec),
					Config:   dst.Draft.Config, ApprovedAt: now,
				}}
				dst.ApprovedAt = now
			}
			if sh.checkout || sh.parked || sh.pr {
				dst.PRs = []FactoryPR{{Number: k + 1, State: "open", HeadSHA: firstCommit, BaseSHA: "base"}}
			}
			if sh.checkout || sh.parked {
				dst.Workers = []FactoryWorker{{
					AgentID: agentID, SessionID: "session-" + agentID,
					Role: "implementer", SpawnEffectID: "spawn", Parked: sh.parked,
				}}
			}
			return nil
		}
		if _, err := store.Update(ids[k], fmt.Sprintf("bench-%03d-setup", k), 1,
			json.RawMessage(`{"bench":true}`), mutate, now); err != nil {
			tb.Fatalf("shape item %d: %v", k, err)
		}
		if sh.checkout || sh.parked {
			tree := filepath.Join(dir, "work", agentID)
			if err := os.MkdirAll(filepath.Dir(tree), 0o755); err != nil {
				tb.Fatal(err)
			}
			benchCopyTree(tb, tree, tmpl)
			if err := f.ws.PutAgent(Agent{ID: agentID, Project: tree}); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return NewFactoryAPI(store, ctl, f).(*factoryAPI), ctl
}

// BenchmarkFactoryStatuses measures the full statuses read over the busy
// journal.
func BenchmarkFactoryStatuses(b *testing.B) {
	api, _ := benchFactoryJournal(b, 250)
	ctx := context.Background()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if got := api.Statuses(ctx); len(got.Statuses) == 0 {
			b.Fatal("the read answered no statuses")
		}
	}
}

// BenchmarkFactoryQueue measures the queue over the same journal.
func BenchmarkFactoryQueue(b *testing.B) {
	_, ctl := benchFactoryJournal(b, 250)
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if got := ctl.Queue(); len(got.Items) == 0 {
			b.Fatal("the queue answered no entries")
		}
	}
}

// benchSchedulerPasses starts the controller's own loop over the journal, so a
// route can be measured while the scheduler is working the same items — which
// is the question Task 1 asks of the profile: does a read wait on the pass?
func benchSchedulerPasses(b *testing.B, ctl *FactoryController) {
	b.Helper()
	// Every pass looks again at once, so the routes are measured against a
	// scheduler that is working rather than one asleep between polls.
	ctl.after = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
	ctl.admitAfterRecovery()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- ctl.Run(ctx) }()
	b.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			b.Error("the scheduler did not stop")
		}
	})
}

// BenchmarkFactoryStatusesDuringAPass measures the full statuses read while the
// scheduler runs passes over the same journal. The plan's Task 1 asks whether
// the route waits on the pass's locks rather than doing its own work, and this
// is that measurement: the numbers beside BenchmarkFactoryStatuses say whether a
// running scheduler costs the read anything.
func BenchmarkFactoryStatusesDuringAPass(b *testing.B) {
	api, ctl := benchFactoryJournal(b, 250)
	benchSchedulerPasses(b, ctl)
	ctx := context.Background()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if got := api.Statuses(ctx); len(got.Statuses) == 0 {
			b.Fatal("the read answered no statuses")
		}
	}
}

// BenchmarkFactoryQueueDuringAPass measures the queue while the scheduler runs
// passes over the same journal, for the same reason.
func BenchmarkFactoryQueueDuringAPass(b *testing.B) {
	_, ctl := benchFactoryJournal(b, 250)
	benchSchedulerPasses(b, ctl)
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if got := ctl.Queue(); len(got.Items) == 0 {
			b.Fatal("the queue answered no entries")
		}
	}
}

// BenchmarkFactoryItemStatus measures one item's status: the read the Studio
// makes when a single item changes, rather than polling every status.
func BenchmarkFactoryItemStatus(b *testing.B) {
	api, _ := benchFactoryJournal(b, 250)
	ctx := context.Background()
	all := api.store.List()
	id := all[len(all)/2].ID
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		st, err := api.Status(ctx, id)
		if err != nil {
			b.Fatal(err)
		}
		if st.ItemID != id {
			b.Fatalf("answered %s, want %s", st.ItemID, id)
		}
	}
}
