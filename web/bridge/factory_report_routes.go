package bridge

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// factoryReportRoutes are the routes a finished turn's report may be asked
// of, in order: the implementer's approved pool or route, the reviewer's, then
// the follow-up reviewer's. External agents are left out, and a model named
// twice is kept once, at its first place. It is empty when the approval names
// no Marshal model; the host's own default then answers, as before.
func factoryReportRoutes(a FactoryApproval) []json.RawMessage {
	var routes []json.RawMessage
	seen := map[string]bool{}
	add := func(route json.RawMessage, model string) {
		if len(route) == 0 || model == "" || seen[model] {
			return
		}
		seen[model] = true
		routes = append(routes, route)
	}
	addPool := func(pool []FactoryProviderPoolRoute, role string) {
		for _, r := range pool {
			if _, isAgent := factoryPoolAgentRoute(r); isAgent {
				// A report is structured on a Marshal model (provider lists
				// L9): a pool's agent route is passed over.
				continue
			}
			model := strings.TrimSpace(r.Model)
			if model == "" {
				continue
			}
			add(factoryWorkerRouteObject(model, strings.TrimSpace(r.Thinking), role), model)
		}
	}
	addPlain := func(route json.RawMessage, role string) {
		route = factoryUnsetRoute(route)
		if len(route) == 0 {
			return
		}
		if _, isAgent := factoryAgentRouteOf(route); isAgent {
			return
		}
		model := factoryServiceRouteModel(route, role)
		if model == "" {
			return
		}
		add(factoryWorkerRoute(route, role), model)
	}
	addPool(a.ImplementerPoolRoutes, "implementer")
	addPlain(a.Config.ImplementerRouting, "implementer")
	addPool(a.ReviewerPoolRoutes, "reviewer")
	addPlain(a.Config.ReviewerRouting, "reviewer")
	addPlain(a.Config.FollowUpReviewerRouting, "reviewer")
	return routes
}

// factoryReportApprovalOf is the approval whose routes a report uses: the
// effect's own revision, or the newest one reached from it by revisions that
// only moved routes.
func factoryReportApprovalOf(item FactoryItem, effect FactoryEffect) (FactoryApproval, bool) {
	approval, ok := factorySynthApprovalOf(item, effect)
	if !ok {
		return FactoryApproval{}, false
	}
	idx := -1
	for n := range item.Approvals {
		if item.Approvals[n].Revision == approval.Revision {
			idx = n
			break
		}
	}
	if idx < 0 || idx >= len(item.Approvals)-1 {
		return approval, true
	}
	for n := idx + 1; n < len(item.Approvals); n++ {
		if !factoryRouteOnlyStepAt(item, n) {
			break
		}
		idx = n
	}
	return item.Approvals[idx], true
}

// factoryReportRouteName names a report route for a person: the model it
// names, else its route label.
func factoryReportRouteName(route json.RawMessage) string {
	var read factoryRouteRead
	if json.Unmarshal(route, &read) == nil {
		if model := strings.TrimSpace(read.Model); model != "" {
			return model
		}
	}
	return factoryRouteLabel(route)
}

// factoryReportModelEvent is the history event a report written by a later
// approved model adds, or "" when the first choice wrote it. It names the model
// that wrote the report and why the first choice gave none.
func factoryReportModelEvent(wrote string, tried []factoryReportTry) string {
	if len(tried) == 0 || strings.TrimSpace(wrote) == "" || wrote == "-" {
		return ""
	}
	first := tried[0]
	if first.Model == "" {
		return ""
	}
	why := "did not answer"
	if first.Limited {
		why = "has no usage left"
	}
	return fmt.Sprintf("%s wrote this report: %s %s", wrote, first.Model, why)
}

// The provider error renderings a failed report carries. The agent reports its
// provider's refusal as "provider \"NAME\" returned HTTP <status>: <body>" or a
// stream error, wrapped in "report synthesis:" and the JSON-RPC error; unlike a
// worker turn's failure it has no "turn failed:" prefix.
var (
	factoryReportProviderHTTP   = regexp.MustCompile(`(?s)provider "([^"\s]+)" returned HTTP (\d{3}): ?(.*)`)
	factoryReportProviderStream = regexp.MustCompile(`(?s)provider "([^"\s]+)" returned stream error(?: \(([^)]*)\))?: ?(.*)`)
)

// factoryReportLimited reports whether a failed report was refused because the
// model's provider had no usage left, was asked too often or was full, and
// which provider said so.
func factoryReportLimited(err error) (provider string, limited bool) {
	if err == nil {
		return "", false
	}
	text := err.Error()
	if m := factoryReportProviderStream.FindStringSubmatch(text); m != nil {
		if factoryProviderStreamLimit(m[2], m[3]) {
			return m[1], true
		}
		return "", false
	}
	if m := factoryReportProviderHTTP.FindStringSubmatch(text); m != nil {
		status, perr := strconv.Atoi(m[2])
		if perr != nil {
			return "", false
		}
		if factoryProviderHTTPLimit(status, m[3]) {
			return m[1], true
		}
		return "", false
	}
	return "", false
}

// factoryReportUnreadError is a finished turn whose report no approved model
// could write. It is an ErrFactoryUncertain: the turn stands and is not run
// again. Error is a sentence for a person and holds no provider body.
type factoryReportUnreadError struct {
	Role  string
	Tried []factoryReportTry
	Err   error // the last failure, for the log
}

// factoryReportTry is one model asked for a report and why it gave none.
type factoryReportTry struct {
	Model   string
	Limited bool
}

func (e *factoryReportUnreadError) Error() string {
	step := "review"
	if e.Role == "implementer" {
		step = "build"
	}
	msg := fmt.Sprintf("The %s finished, but no model could write its report.", step)
	var parts []string
	for _, t := range e.Tried {
		if t.Model == "" {
			continue
		}
		if t.Limited {
			parts = append(parts, t.Model+" has no usage left")
		} else {
			parts = append(parts, t.Model+" did not answer")
		}
	}
	if len(parts) > 0 {
		msg += " " + strings.Join(parts, "; ") + "."
	}
	return msg
}

// Unwrap exposes both the uncertain classification and the last underlying
// failure, so errors.Is finds ErrFactoryUncertain and the original cause.
func (e *factoryReportUnreadError) Unwrap() []error {
	if e.Err == nil {
		return []error{ErrFactoryUncertain}
	}
	return []error{ErrFactoryUncertain, e.Err}
}

func (e *factoryReportUnreadError) Is(target error) bool {
	return target == ErrFactoryUncertain
}
