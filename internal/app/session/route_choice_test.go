package session

import (
	"testing"
	"time"

	"marshal/internal/app/config"
)

func TestRouteChoiceDefaultsToNoneAndStoresACopy(t *testing.T) {
	s := New(config.Default(), t.TempDir(), time.Unix(100, 0), Persistence{})
	if got := s.RouteChoice(); got != (RouteChoice{}) {
		t.Fatalf("RouteChoice() = %+v, want the zero value", got)
	}
	s.SetRouteChoice(RouteChoice{Model: "p/m", Thinking: "high"})
	if got := s.RouteChoice(); got.Model != "p/m" || got.Thinking != "high" {
		t.Fatalf("RouteChoice() = %+v, want p/m at high", got)
	}
	s.SetRouteChoice(RouteChoice{})
	if got := s.RouteChoice(); got != (RouteChoice{}) {
		t.Fatalf("cleared RouteChoice() = %+v, want the zero value", got)
	}
}
