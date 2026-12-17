package bridge

import (
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryRestartRecoveryIsTheFactorysNotThePersons: while the factory
// recovers a casualty, the item is with its worker, not with a person. No
// decision is held, the item is not in a waiting state, and the timeline carries
// no span of the person's time for it (design D1). This is what the Floor reads:
// its waiting-on says worker while the factory is putting the item back on its
// feet.
func TestFactoryRestartRecoveryIsTheFactorysNotThePersons(t *testing.T) {
	for _, kind := range []string{"review", "implement", "publish"} {
		t.Run(kind, func(t *testing.T) {
			got := restartCasualtyPass(t, "floor-"+kind, kind, "boot-2")
			if got.Decision != nil {
				t.Fatalf("the floor still waits on a person: %+v", got.Decision)
			}
			if got.State == "needs_input" || got.State == "recovering" {
				t.Fatalf("state = %q, want the item with its worker", got.State)
			}
			if cause := factoryStopCause(got); cause != "" {
				t.Fatalf("the item reads as stopped for a person: %q", cause)
			}
			timeline := factoryTimeline(got, got.CreatedAt.Add(-time.Hour), time.Now().Add(time.Hour))
			for _, span := range timeline.Spans {
				if span.Kind == contract.FactorySpanPerson {
					t.Fatalf("the recovery was counted as the person's time: %+v", span)
				}
			}
		})
	}
}

// TestFactoryRestartRecoveryIsJournalledAsTheFactorys: the entry the timeline
// renders says who decided and in which boot, so a person reading the item's
// history sees the factory recovered it, and when.
func TestFactoryRestartRecoveryIsJournalledAsTheFactorys(t *testing.T) {
	for _, kind := range []string{"review", "implement", "publish"} {
		t.Run(kind, func(t *testing.T) {
			got := restartCasualtyPass(t, "journal-"+kind, kind, "boot-2")
			want := factoryRestartRecoveryKind
			if kind == "implement" {
				want = factoryAttestationKind
			}
			var found bool
			for _, h := range got.History {
				if h.EffectID != kind+"-1" || h.Kind != want {
					continue
				}
				found = true
				if !strings.Contains(h.Message, "boot-2") {
					t.Fatalf("the entry does not name the boot it happened in: %q", h.Message)
				}
			}
			if !found {
				t.Fatalf("no %s entry for the %s: %+v", want, kind, got.History)
			}
		})
	}
}
