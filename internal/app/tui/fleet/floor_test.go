package fleet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// floorCasesDir is where the Floor list's shared cases live. The Studio's Dart
// rules read the same files (app/test/model/floor_groups_cases_test.dart), so a
// grouping rule changed on one side and not the other fails CI (Floor design
// D3).
const floorCasesDir = "../../../../testdata/floor-groups"

// floorCase is one shared case file: the orders, the bridge's statuses and the
// clock, and the groups the rules must answer.
type floorCase struct {
	Name     string                       `json:"name"`
	Host     string                       `json:"host"`
	Now      time.Time                    `json:"now"`
	Grouping string                       `json:"grouping"`
	Base     map[string]any               `json:"base"`
	Orders   []floorCaseOrder             `json:"orders"`
	Statuses map[string]json.RawMessage   `json:"statuses"`
	Groups   []floorCaseGroup             `json:"groups"`
}

// floorCaseOrder is one order of a case: the item, shallow-merged over the
// case's base, and the Studio's derived values for it.
type floorCaseOrder struct {
	Stage     string                     `json:"stage"`
	Status    string                     `json:"status"`
	Summary   string                     `json:"summary"`
	Item      map[string]any             `json:"item"`
	WorkerAsk *contract.FactoryWorkerAsk `json:"workerAsk"`
}

// floorCaseGroup is one expected group: its key and title, its rows in order,
// and a programme's two lines.
type floorCaseGroup struct {
	Key         string          `json:"key"`
	Title       string          `json:"title"`
	BlockerLine *string         `json:"blockerLine"`
	MergedLine  *string         `json:"mergedLine"`
	Rows        []floorCaseRow  `json:"rows"`
}

// floorCaseRow is one expected row: the item, and the lines the case checks.
type floorCaseRow struct {
	Item      string  `json:"item"`
	For       *string `json:"for"`
	Now       *string `json:"now"`
	Action    *string `json:"action"`
	Programme *string `json:"programme"`
}

// TestTheFloorListMatchesTheSharedCases runs every case in testdata/floor-groups
// through the port, exactly as the Studio's own test runs them through
// floorListGroups.
func TestTheFloorListMatchesTheSharedCases(t *testing.T) {
	entries, err := os.ReadDir(floorCasesDir)
	if err != nil {
		t.Fatalf("read %s: %v", floorCasesDir, err)
	}
	found := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		found++
		path := filepath.Join(floorCasesDir, entry.Name())
		t.Run(entry.Name(), func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			var c floorCase
			if err := json.Unmarshal(raw, &c); err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			if c.Host == "" {
				c.Host = "strix"
			}
			orders := floorCaseOrders(t, &c)
			groups := floorListGroups(orders, floorCaseStatuses(t, &c), floorGroupingOf(c.Grouping), c.Now)

			if len(groups) != len(c.Groups) {
				t.Fatalf("%d groups, want %d:\n%s", len(groups), len(c.Groups), floorGroupKeys(groups))
			}
			for i, want := range c.Groups {
				got := groups[i]
				if got.Key != want.Key || got.Title != want.Title {
					t.Errorf("group %d = %s/%q, want %s/%q", i, got.Key, got.Title, want.Key, want.Title)
				}
				if want.BlockerLine != nil && got.BlockerLine != *want.BlockerLine {
					t.Errorf("%s blocker line = %q, want %q", want.Key, got.BlockerLine, *want.BlockerLine)
				}
				if want.MergedLine != nil && got.MergedLine != *want.MergedLine {
					t.Errorf("%s merged line = %q, want %q", want.Key, got.MergedLine, *want.MergedLine)
				}
				gotIDs := make([]string, 0, len(got.Rows))
				for _, row := range got.Rows {
					gotIDs = append(gotIDs, row.Order.Item.ID)
				}
				wantIDs := make([]string, 0, len(want.Rows))
				for _, row := range want.Rows {
					wantIDs = append(wantIDs, row.Item)
				}
				if strings.Join(gotIDs, ",") != strings.Join(wantIDs, ",") {
					t.Errorf("%s rows = %v, want %v", want.Key, gotIDs, wantIDs)
					continue
				}
				for r, wantRow := range want.Rows {
					row := got.Rows[r]
					where := want.Key + "/" + wantRow.Item
					if wantRow.For != nil && row.ForLabel != *wantRow.For {
						t.Errorf("%s for = %q, want %q", where, row.ForLabel, *wantRow.For)
					}
					if wantRow.Now != nil && row.NowLine != *wantRow.Now {
						t.Errorf("%s now = %q, want %q", where, row.NowLine, *wantRow.Now)
					}
					if wantRow.Action != nil && row.Action != *wantRow.Action {
						t.Errorf("%s action = %q, want %q", where, row.Action, *wantRow.Action)
					}
					if wantRow.Programme != nil && row.ProgrammeLine != *wantRow.Programme {
						t.Errorf("%s programme = %q, want %q", where, row.ProgrammeLine, *wantRow.Programme)
					}
				}
			}
		})
	}
	if found == 0 {
		t.Fatalf("no cases in %s", floorCasesDir)
	}
}

// floorCaseOrders reads a case's orders: each item shallow-merged over the
// case's base, so a case states only the fields its rules read.
func floorCaseOrders(t *testing.T, c *floorCase) []floorOrder {
	t.Helper()
	orders := make([]floorOrder, 0, len(c.Orders))
	for _, entry := range c.Orders {
		merged := make(map[string]any, len(c.Base)+len(entry.Item))
		for key, value := range c.Base {
			merged[key] = value
		}
		for key, value := range entry.Item {
			merged[key] = value
		}
		encoded, err := json.Marshal(merged)
		if err != nil {
			t.Fatalf("encode item: %v", err)
		}
		var item contract.FactoryItemSummary
		if err := json.Unmarshal(encoded, &item); err != nil {
			t.Fatalf("decode item %v: %v", entry.Item["id"], err)
		}
		orders = append(orders, floorOrder{
			Host:      c.Host,
			Item:      item,
			Stage:     floorCaseStage(entry.Stage),
			Status:    floorCaseThreadStatus(entry.Status),
			Summary:   entry.Summary,
			WorkerAsk: entry.WorkerAsk,
		})
	}
	return orders
}

// floorCaseStatuses reads what the bridge derived for each item: an item the
// case does not name is an item the bridge said nothing about.
func floorCaseStatuses(t *testing.T, c *floorCase) map[string]contract.FactoryItemStatus {
	t.Helper()
	statuses := make(map[string]contract.FactoryItemStatus, len(c.Statuses))
	for id, raw := range c.Statuses {
		var named map[string]any
		if err := json.Unmarshal(raw, &named); err != nil {
			t.Fatalf("decode status %s: %v", id, err)
		}
		named["itemId"] = id
		if _, ok := named["observedAt"]; !ok {
			named["observedAt"] = c.Now.Format(time.RFC3339)
		}
		encoded, err := json.Marshal(named)
		if err != nil {
			t.Fatalf("encode status %s: %v", id, err)
		}
		var status contract.FactoryItemStatus
		if err := json.Unmarshal(encoded, &status); err != nil {
			t.Fatalf("decode status %s: %v", id, err)
		}
		statuses[id] = status
	}
	return statuses
}

// floorGroupingOf is the grouping a case names, defaulting to Waiting on so a
// case that names none is read as the screen's own default.
func floorGroupingOf(name string) floorGrouping {
	switch name {
	case "programme":
		return groupProgramme
	case "stage":
		return groupStage
	default:
		return groupWaitingOn
	}
}

// floorCaseStage is the stage a case names.
func floorCaseStage(name string) floorStage {
	switch name {
	case "implement":
		return floorStageImplement
	case "checks":
		return floorStageChecks
	case "review":
		return floorStageReview
	case "ready":
		return floorStageReady
	default:
		return floorStagePlan
	}
}

// floorCaseThreadStatus is the thread status a case names.
func floorCaseThreadStatus(name string) floorThreadStatus {
	switch name {
	case "needsYou":
		return floorNeedsYou
	case "running":
		return floorRunning
	case "ready":
		return floorReady
	case "failed":
		return floorFailed
	default:
		return floorIdle
	}
}

// floorGroupKeys is a failure message's list of what the port answered.
func floorGroupKeys(groups []floorListGroup) string {
	keys := make([]string, 0, len(groups))
	for _, group := range groups {
		keys = append(keys, group.Key+" ("+group.Title+")")
	}
	return strings.Join(keys, ", ")
}
