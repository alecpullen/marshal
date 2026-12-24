package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/export"
	"marshal/internal/history"
	"marshal/internal/interaction"
	"marshal/internal/postmortem"
	"marshal/internal/strutil"
	"marshal/internal/tools/registry"
	"marshal/internal/trust"
	"marshal/internal/worktree"
)

// listFleet and listFleetBase are package-level seams so tests can fake
// the git-backed fleet listing without a real repository.
var listFleet = worktree.ListFleet
var listFleetBase = func(root string) (string, error) {
	// The fleet's comparison base is the project root's HEAD SHA. A
	// literal "HEAD" would resolve inside each worktree to its own tip,
	// making ahead/behind always 0/0.
	base, err := worktree.CLIGitOps{}.RevParse(root, "HEAD")
	if err != nil {
		return "", fmt.Errorf("resolve HEAD: %w", err)
	}
	return base, nil
}

// snapshotContext returns the snapshot service and database, or a
// user-facing error message when either is unavailable.
func snapshotContext(state *session.State) (session.Snapshotter, *db.DB, string) {
	sp := state.Snapshotter()
	if sp == nil {
		return nil, nil, "Snapshot service is not available."
	}
	database := state.DB()
	if database == nil {
		return nil, nil, "No database available to look up snapshots."
	}
	return sp, database, ""
}

func RegisterAll(cmdReg *Registry, toolReg *registry.Registry) error {
	const (
		groupChat     = "Chat"
		groupModels   = "Models & providers"
		groupWorkflow = "Workflows"
		groupChanges  = "Changes"
		groupSettings = "Settings & info"
	)
	commands := []Command{
		{
			Name:        "exit",
			Description: "End this session and quit Marshal",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "quit",
			Description: "End this session and quit Marshal (alias for /exit)",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "detach",
			Description: "Leave this daemon session running and quit Marshal",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "fleet",
			Description: "Leave this daemon session running and open the fleet screen",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "new",
			Description: "Start a new conversation",
			Args:        "[name]",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "clear",
			Description: "Start a new conversation (alias for /new)",
			Args:        "[name]",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "send-now",
			Description: "Interrupt the current operation and steer the same conversation turn",
			Args:        "[message]",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "save",
			Description: "Confirm the current session is saved (auto-saved throughout)",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "sessions",
			Description: "List previous sessions and resume one",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "resume",
			Description: "Resume a previous session by ID",
			Args:        "<session-id>",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "effort",
			Description: "Set this session's reasoning effort (applies from the next step)",
			Args:        "[level|default]",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "work",
			Description: "Open running work, results and attention",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "recall",
			Description: "Search recent and archived conversation",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "image",
			Description: "Attach an image file to the next prompt",
			Args:        "<path>",
			Group:       groupChat,
			TUIOnly:     true,
		},
		{
			Name:        "help",
			Description: "Show available commands",
			Args:        "[command]",
			Group:       groupSettings,
			Handler: func(state *session.State, args []string) Result {
				if len(args) > 0 {
					c, ok := cmdReg.Lookup(args[0])
					if !ok {
						return Text(fmt.Sprintf("Unknown command: /%s", args[0]))
					}
					out := "/" + c.Name
					if c.Args != "" {
						out += " " + c.Args
					}
					return Text(out + "\n  " + c.Description)
				}
				groupOrder := []string{groupChat, groupModels, groupWorkflow, groupChanges, groupSettings, "Other"}
				byGroup := map[string][]Command{}
				for _, c := range cmdReg.List() { // List already sorts and hides Hidden
					g := c.Group
					if g == "" {
						g = "Other"
					}
					byGroup[g] = append(byGroup[g], c)
				}
				var rows []Row
				for _, g := range groupOrder {
					cmds := byGroup[g]
					if len(cmds) == 0 {
						continue
					}
					rows = append(rows, Row{Header: g})
					for _, c := range cmds {
						line := "/" + c.Name
						if c.Args != "" {
							line += " " + c.Args
						}
						rows = append(rows, Row{Text: line, Detail: c.Description})
					}
				}
				res := Panel("Help", false, rows)
				res.Doc.Footer = "⏎ send · esc close/dismiss · tab/shift+tab mode · alt+m /models · alt+e  cycle reasoning effort\n" +
					"ctrl+c ctrl+c stop the turn · ctrl+x clear queue\n" +
					"idle ctrl+c ctrl+c: quit, or detach a daemon session and leave it running · /detach leaves it running · /exit ends the session\n" +
					"ctrl+o settings · ctrl+p models · ctrl+k memory · ctrl+g cycle detail (outline/steps/full) · ctrl+t tasks · ctrl+r rollback\n" +
					"ctrl+b session sheet · pgup/pgdn scroll · ctrl+u/ctrl+d half-page · end bottom\n" +
					"browse mode (esc): j/k move · J/K task · ↵ detail · i inspect · y copy · o open · f agent · z fold · ? keys\n" +
					"while drilled into a running agent: esc pop out · ctrl+x stop agent\n" +
					"select text: hold alt/option while dragging (the mouse wheel is captured for scrolling)."
				return res
			},
		},
		{
			Name:        "tools",
			Description: "List available tools",
			Group:       groupSettings,
			Handler: func(state *session.State, args []string) Result {
				if toolReg == nil {
					return Text("Tools unavailable (agent failed to initialise). Fix the provider config and restart, or use /settings.")
				}
				var rows []Row
				for _, tool := range toolReg.List() {
					detail := fmt.Sprintf("(%s) — %s", tool.Risk, tool.Description)
					if tool.Internal {
						// Internal tools are dispatchable by the runtime but
						// never offered to the model. Say so, or this list
						// reads as a promise the request does not keep.
						detail = fmt.Sprintf("(%s, internal — not offered to the model) — %s", tool.Risk, tool.Description)
					}
					rows = append(rows, Row{
						Text:   tool.Name,
						Detail: detail,
					})
				}
				return Panel("Tools", false, rows)
			},
		},
		{
			Name:        "route",
			Description: "Show current model route",
			Group:       groupModels,
			Handler: func(state *session.State, args []string) Result {
				route := state.ActiveRoute()
				if !route.Active {
					return Text("No active route.")
				}
				local := ""
				if route.LocalOnly {
					local = " (local only)"
				}
				thinking := ""
				if route.Thinking != "" {
					thinking = "\n  Thinking: " + route.Thinking
				}
				return Text(fmt.Sprintf(
					"Current route:\n  Role: %s\n  Provider: %s\n  Model: %s%s%s",
					route.Role, route.Provider, route.Model, thinking, local,
				))
			},
		},
		{
			Name:        "context",
			Description: "Show context window usage, or the last request sent",
			Args:        "[request]",
			Group:       groupSettings,
			Handler: func(state *session.State, args []string) Result {
				if len(args) > 0 && args[0] == "request" {
					return lastRequestPanel(state)
				}
				msgs := state.Messages()
				var totalChars int
				for _, m := range msgs {
					totalChars += len(m.Content)
				}
				rows := []Row{
					{Text: "Messages", Detail: fmt.Sprintf("%d (%d chars)", len(msgs), totalChars)},
				}
				window, threshold, source := state.TurnBudget()
				windowDetail := strutil.CompactTokens(window)
				if window <= 0 {
					windowDetail = "unknown — set context_window in /options for this model"
				}
				rows = append(rows,
					Row{Text: "Window", Detail: windowDetail},
					Row{Text: "Turn budget", Detail: fmt.Sprintf("%s tokens (%s)",
						strutil.CompactTokens(threshold), source)},
				)
				if row, ok := lastRequestRow(state); ok {
					rows = append(rows, row)
				}
				pack := state.ContextPack()
				if pack.IsEmpty() {
					rows = append(rows, Row{Text: "Pack", Detail: "not built yet"})
					return Panel("Context", true, rows)
				}
				rows = append(rows, Row{
					Text: "Pack",
					Detail: fmt.Sprintf("%s/%s tokens, %d sections",
						strutil.CompactTokens(pack.TokenUsage.EstimatedTokens),
						strutil.CompactTokens(pack.TokenUsage.MaxTokens),
						len(pack.Sections)),
				})
				rows = append(rows, Row{Header: "Sections"})
				for i, section := range pack.Sections {
					title := section.Title
					if title == "" {
						title = section.Source
					}
					rows = append(rows, Row{
						Text:   fmt.Sprintf("%d  %s", i+1, title),
						Detail: strutil.CompactTokens(section.EstimatedTokens),
					})
				}
				return Panel("Context", true, rows)
			},
		},
		{
			Name:        "log",
			Description: "Show recent tool calls (audit log)",
			Group:       groupSettings,
			Handler: func(state *session.State, args []string) Result {
				events := state.AuditLog()
				if len(events) == 0 {
					return Text("No tool calls yet.")
				}
				start := 0
				if len(events) > 15 {
					start = len(events) - 15
				}
				var rows []Row
				for _, e := range events[start:] {
					rows = append(rows, Row{
						Text:   fmt.Sprintf("%s  %s", e.Timestamp.Format("15:04:05"), e.ToolName),
						Detail: e.ResultSummary,
					})
				}
				return Panel("Recent tool calls", false, rows)
			},
		},
		{
			Name:        "stop",
			Description: "Cancel the current agent turn",
			Hidden:      true,
			TUIOnly:     true,
		},
		{
			Name:        "ask",
			Description: "Ask mode: every new action needs approval (Auto off)",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "act",
			Description: "Act mode: routine workspace work proceeds without asking (Auto off)",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "auto",
			Description: "Toggle Full Auto: preapprove operations and System access, with no questions; /auto on enters Act",
			Args:        "[on|off]",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "mode",
			Description: "Pick the interaction mode (Ask / Act)",
			Args:        "[ask|act]",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name: "system",
			Description: "System access: file tools may read/write absolute paths anywhere on the filesystem; " +
				"shell file editing is permitted; guardrails shrink to a catastrophic floor. " +
				"Sticky until toggled off. Does not change approval friction. " +
				"`/system unlock` toggles privileged unlock: privileged commands reuse sudo's own timestamp grace " +
				"instead of authenticating fresh each time.",
			Args:    "[on|off|unlock]",
			Group:   groupWorkflow,
			TUIOnly: true,
		},
		{
			Name:        "swarm",
			Description: "Run a goal through the swarm (planner → scouts → implementer → reviewer)",
			Args:        "<goal>",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "sdd",
			Description: "Author or run a plan: /sdd new <goal>, or execute a plan task-by-task with deterministic operations, scoped fallback, review, and commits",
			Args:        "[new <goal>|--strategy agent|adaptive|strict|plan-file]",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "review",
			Description: "Dispatch a reviewer subagent over the current changes, a --base ref, or an explicit range (main...HEAD)",
			Args:        "[--model provider/model] [--base ref | <range>] [focus]",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "run",
			Description: "Show the last plan run: branch diff, ledger, and artifacts",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "agents",
			Description: "Configure the agent roster: roles, models, custom agents, swarm & SDD budgets",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "connect",
			Description: "Add or reconnect a provider",
			Group:       groupModels,
			TUIOnly:     true,
		},
		{
			Name:        "models",
			Description: "Pick a model from connected providers, or switch directly to a model",
			Args:        "[provider/model]",
			Group:       groupModels,
			TUIOnly:     true,
		},
		{
			Name:        "options",
			Description: "Edit options for the active model",
			Group:       groupModels,
			TUIOnly:     true,
		},
		{
			Name:        "config",
			Description: "Show current configuration summary",
			Group:       groupSettings,
			Handler: func(state *session.State, args []string) Result {
				cfg := state.Config
				route := state.ActiveRoute()
				// Configured defaults, not the effective runtime state: the
				// live mode/Auto/System tuple is presented by the runtime's
				// own status surface.
				model := route.Provider + "/" + route.Model
				if model == "/" {
					model = "(none)"
				}
				return Text(fmt.Sprintf(
					"Configuration:\n  Project: %s\n  Working dir: %s\n  Model: %s\n  Remote allowed: %v\n  Mode: %s\n  Auto: %v",
					cfg.Project.Name, state.WorkingDir, model, cfg.Privacy.RemoteProvidersAllowed, cfg.Agent.Mode, cfg.Agent.Auto,
				))
			},
		},
		{
			Name:        "settings",
			Description: "Open settings panel",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "set",
			Description: "Change a setting inline (\"/set\" alone browses)",
			Args:        "<key> [value]",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "doctor",
			Description: "Report configuration problems",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "usage",
			Description: "Show plan usage for the active provider, and the other providers that report it",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "memory",
			Description: "Open memory browser",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "skills",
			Description: "Manage installed skills",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "plugins",
			Description: "Manage installed plugins",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "mcp",
			Description: "Authorize a remote MCP server configured with auth = \"oauth\"",
			Args:        "auth <name>",
			Group:       groupSettings,
			TUIOnly:     true,
		},
		{
			Name:        "rollback",
			Description: "Rollback last patch",
			Group:       groupChanges,
			Handler: func(state *session.State, args []string) Result {
				if !state.HasBackup() {
					return Text("No backup available to rollback.")
				}
				if err := state.RollbackBackup(); err != nil {
					return Text(fmt.Sprintf("Rollback failed: %v", err))
				}
				return Text("Rolled back last patch. All modified files reverted.")
			},
		},
		{
			Name:        "undo",
			Description: "Restore the working tree to the snapshot before the current turn",
			Group:       groupChanges,
			Handler: func(state *session.State, args []string) Result {
				sp, database, errMsg := snapshotContext(state)
				if errMsg != "" {
					return Text(errMsg)
				}
				hash, err := database.SnapshotBefore(state.SessionID(), state.TurnIndex())
				if err != nil {
					return Text(fmt.Sprintf("Failed to find snapshot to undo: %v", err))
				}
				if hash == "" {
					return Text("No snapshot to undo to.")
				}
				if err := sp.Restore(context.Background(), hash); err != nil {
					return Text(fmt.Sprintf("Failed to restore snapshot: %v", err))
				}
				return Text(fmt.Sprintf("Restored working tree to snapshot %s.", hash))
			},
		},
		{
			Name:        "redo",
			Description: "Redo the last undo by restoring the latest snapshot (experimental)",
			Group:       groupChanges,
			Handler: func(state *session.State, args []string) Result {
				sp, database, errMsg := snapshotContext(state)
				if errMsg != "" {
					return Text(errMsg)
				}
				_, hash, _, err := database.LatestSnapshot(state.SessionID())
				if err != nil {
					return Text(fmt.Sprintf("Failed to find snapshot to redo: %v", err))
				}
				if hash == "" {
					return Text("No snapshot to redo.")
				}
				if err := sp.Restore(context.Background(), hash); err != nil {
					return Text(fmt.Sprintf("Failed to restore snapshot: %v", err))
				}
				return Text(fmt.Sprintf("Redone to latest snapshot %s (experimental).", hash))
			},
		},
		{
			Name:        "diff",
			Description: "Show the current turn's cumulative changes from the last snapshot",
			Group:       groupChanges,
			Handler: func(state *session.State, args []string) Result {
				sp, database, errMsg := snapshotContext(state)
				if errMsg != "" {
					return Text(errMsg)
				}
				hash, err := database.SnapshotBefore(state.SessionID(), state.TurnIndex())
				if err != nil || hash == "" {
					return Text("No snapshot to diff against yet — make some changes first.")
				}
				diff, err := sp.Diff(context.Background(), hash)
				if err != nil {
					return Text(fmt.Sprintf("Diff failed: %v", err))
				}
				if diff == "" {
					return Text("No changes since the last snapshot.")
				}
				return Text(diff)
			},
		},
		{
			Name:        "trust",
			Description: "Explain project trust and, when a decision is pending, open the trust prompt",
			Group:       groupSettings,
			TUIOnly:     true,
			Handler: func(state *session.State, args []string) Result {
				trusted := state.Trusted()
				hasConfig := trust.HasProjectConfig(state.WorkingDir)
				hash, hashErr := trust.ConfigHashFor(state.WorkingDir)

				trustDetail := "not trusted"
				trustDesc := "Untrusted sessions run on user and default config only; the project-local .marshal/config.toml is not applied."
				if trusted {
					trustDetail = "trusted"
					trustDesc = "Trusted sessions have the project-local .marshal/config.toml applied."
				}

				configDetail := strconv.FormatBool(hasConfig)
				configDesc := "A prompt appears only when .marshal/config.toml exists under the working directory."
				hashDetail := "— (no project config)"
				hashDesc := ""
				if hashErr != nil {
					hashDetail = "error reading config"
					hashDesc = hashErr.Error()
				} else if hash != "" {
					hashDetail = hash[:12]
					hashDesc = "Changed config since the last trust grant triggers a re-prompt at next launch."
				}

				rows := []Row{
					{Header: "Trust decision"},
					{Text: "This session", Detail: trustDetail, Desc: trustDesc},
					{Text: "Trust store", Detail: "~/.local/share/marshal/trust.json", Desc: "Permanent decisions keyed by absolute project path; marshal --trust writes it without starting the TUI."},
					{Text: "Project config found", Detail: configDetail, Desc: configDesc},
					{Text: "Config hash", Detail: hashDetail, Desc: hashDesc},
					{Header: "What trusting means"},
					{Text: "Trusting lets Marshal load .marshal/config.toml, which can define providers, model settings, agents, hooks, and MCP servers — a code-execution-adjacent decision. A prompt appears only when this file exists."},
					{Header: "How to grant or change trust"},
					{Text: "In this TUI", Detail: "run /trust again — if a trust decision is pending, the choice panel opens"},
					{Text: "From the shell", Detail: "marshal --trust (permanently trusts the current directory)"},
					{Text: "Restart", Detail: "launching with .marshal/config.toml present re-prompts when trust is absent or the config hash changed"},
				}
				return Panel("Trust", false, rows)
			},
		},
		{
			Name:        "rename",
			Description: "Rename the current session (no args re-enables auto-titling)",
			Args:        "[<title>]",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				title := strings.Join(args, " ")
				if title == "" {
					if !state.TitleManuallySet() {
						return Text("No manual title set — auto-titling is active.")
					}
					state.ClearTitleManual()
					if db := state.DB(); db != nil {
						if err := db.UpdateSessionTitle(state.SessionID(), state.Title(), false); err != nil {
							return Text(fmt.Sprintf("Cleared locally, but failed to persist: %v", err))
						}
					}
					return Text("Manual title cleared — auto-titling re-enabled.")
				}
				// Truncate on a rune boundary: slicing bytes can split a
				// multibyte character and store an invalid title.
				title = strutil.Truncate(title, 200, false)
				state.SetTitleManual(title)
				if db := state.DB(); db != nil {
					if err := db.UpdateSessionTitle(state.SessionID(), title, true); err != nil {
						return Text(fmt.Sprintf("Renamed locally, but failed to persist: %v", err))
					}
				}
				return Text("Session renamed.")
			},
		},
		{
			Name:        "rewind",
			Description: "Rewind the conversation to before a prior user turn (starts a new branch)",
			Args:        "[turn-number]",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				msgs := state.Messages()
				var turns []session.Message
				for _, m := range msgs {
					if m.Role == session.RoleUser && m.ContentType != session.ContentTypeSubagentReport && m.ContentType != session.ContentTypeWatchReport && m.ContentType != session.ContentTypeSteering {
						if _, isUpdate := acpwire.ThreadUpdateWords(m.Content); isUpdate {
							continue
						}
						turns = append(turns, m)
					}
				}
				if len(turns) == 0 {
					return Text("No user turns to rewind to.")
				}
				n := 0
				if len(args) > 0 {
					if k, err := strconv.Atoi(args[0]); err == nil && k >= 1 && k <= len(turns) {
						n = k - 1
					} else {
						return Text(fmt.Sprintf("Invalid turn number. Pick 1..%d.", len(turns)))
					}
				} else {
					n = len(turns) - 1
				}
				target := turns[n]
				newLeaf := state.Rewind(target.ID)

				restoreWarning := ""
				if sp, database, _ := snapshotContext(state); sp != nil && database != nil {
					// The snapshot to restore is the one that preceded the
					// TARGET turn. state.TurnIndex() is the current turn and
					// Rewind does not move it, so keying on it restored the
					// files to the present and quietly did nothing.
					var hash string
					if snaps, err := database.ListSnapshots(state.SessionID()); err != nil {
						state.Logger().Warn("rewind: list snapshots failed", "error", err)
					} else {
						for _, e := range BuildTimeline(msgs, snaps, state.LeafID()) {
							if e.MsgID == target.ID {
								hash = e.SnapshotHash
								break
							}
						}
					}
					if hash == "" {
						restoreWarning = " Note: no snapshot to restore files to for this turn — files were left as-is."
					} else {
						if rerr := sp.Restore(context.Background(), hash); rerr != nil {
							restoreWarning = fmt.Sprintf(" Warning: file restore failed — %s. Your files were not rewound, but the conversation branch was.", rerr)
						}
					}
				}
				return Text(fmt.Sprintf("Rewound to before: %q. Your next message starts a new branch (leaf %d).%s", strutil.Truncate(target.Content, 60, true), newLeaf, restoreWarning))
			},
		},
		{
			Name:        "timeline",
			Description: "Navigate the session's turns, branches and restore points",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				return timelineDoc(state)
			},
		},
		{
			Name:        "branches",
			Description: "List branches and switch to one (e.g. /branches 2)",
			Args:        "[branch-number]",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				leaves := state.Branches()
				if len(leaves) == 0 {
					return Text("No branches.")
				}
				if len(args) > 0 {
					k, err := strconv.Atoi(args[0])
					if err != nil || k < 1 || k > len(leaves) {
						return Text(fmt.Sprintf("Invalid branch. Pick 1..%d.", len(leaves)))
					}
					state.SwitchBranch(leaves[k-1])
					return Text(fmt.Sprintf("Switched to branch %d (leaf %d).", k, leaves[k-1]))
				}
				cur := state.LeafID()
				var rows []Row
				for i, id := range leaves {
					i, id := i, id
					marker := "  "
					if id == cur {
						marker = "* "
					}
					rows = append(rows, Row{
						Text:        fmt.Sprintf("%sbranch %d", marker, i+1),
						Detail:      fmt.Sprintf("leaf %d", id),
						Desc:        "switch the conversation to this branch",
						ActionLabel: "↵ switch",
						Action: func(s *session.State) Result {
							s.SwitchBranch(id)
							return Text(fmt.Sprintf("Switched to branch %d (leaf %d).", i+1, id))
						},
					})
				}
				return Panel("Branches", false, rows)
			},
		},
		{
			Name:        "history",
			Description: "List generations, dump a transcript, or search archived turns",
			Args:        "[dump <seq>|search <query>]",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				database := state.DB()
				if database == nil {
					return Text("No database available.")
				}
				// dump/search keep their text behavior via historyCommand.
				if len(args) > 0 {
					cmd := &historyCommand{database: database, sessionID: state.SessionID()}
					out, err := cmd.Run(context.Background(), args)
					if err != nil {
						return Text(err.Error())
					}
					return Text(out)
				}
				summaries, err := history.ListGenerations(context.Background(), database, state.SessionID())
				if err != nil {
					return Text(fmt.Sprintf("list generations: %v", err))
				}
				if len(summaries) == 0 {
					return Text("No generations yet.")
				}
				var rows []Row
				for _, s := range summaries {
					s := s
					status := "ended"
					if s.Live {
						status = "live"
					}
					rows = append(rows, Row{
						Text:     fmt.Sprintf("%d  %s", s.Seq, s.StartedAt.UTC().Format("2006-01-02 15:04:05")),
						Detail:   fmt.Sprintf("%d turns · %s", s.TurnCount, status),
						Desc:     "digest=" + s.SeedDigest,
						Children: generationTurnRows(database, s),
					})
				}
				return Panel("Generations", true, rows)
			},
		},
		{
			Name:        "worktrees",
			Description: "List agent worktrees and their status vs the project root",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				root := state.Workspace().ProjectRoot
				if root == "" {
					root = state.WorkingDir
				}
				// Ahead/behind is against the project root's HEAD. A literal
				// "HEAD" would resolve inside each worktree to its own tip and
				// always read 0/0, so resolve the SHA once here.
				base, err := listFleetBase(root)
				if err != nil {
					return Text(fmt.Sprintf("worktrees: %v", err))
				}
				rows, err := listFleet(worktree.CLIGitOps{}, root, base)
				if err != nil {
					return Text(fmt.Sprintf("worktrees: worktree list failed: %v", err))
				}
				if len(rows) == 0 {
					return Text("No agent worktrees.")
				}
				var docRows []Row
				for _, r := range rows {
					r := r
					dirty := "clean"
					if r.Dirty {
						dirty = "dirty"
					}
					docRows = append(docRows, Row{
						Text:   r.Branch,
						Detail: fmt.Sprintf("↑%d ↓%d · %s · %s", r.Ahead, r.Behind, dirty, strutil.HumanAge(r.Age)),
						Desc:   r.Path,
						// Read-only listing: no row Actions.
					})
				}
				return Panel("Worktrees", false, docRows)
			},
		},
		{
			Name:        "export",
			Description: "Export this session to a self-contained HTML file",
			Args:        "[relative-path]",
			Group:       groupChat,
			Handler: func(state *session.State, args []string) Result {
				rel := strings.TrimSpace(strings.Join(args, " "))
				if rel == "" {
					rel = "marshal-session-" + state.SessionID() + ".html"
				}
				// F-SEC-38: clamp the export to the working dir.
				if filepath.IsAbs(rel) {
					return Text("Export failed: path must be relative to the working directory")
				}
				cleaned := filepath.Clean(rel)
				if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
					return Text("Export failed: path escapes the working directory")
				}
				path := filepath.Join(state.WorkingDir, cleaned)
				// Resolve symlinks to prevent escapes via symlinked paths.
				// The target usually does not exist yet (export creates it)
				// and may sit in directories that do not exist either, so
				// resolve the nearest existing ancestor and re-append the
				// unresolved tail.
				resolvedPath, rErr := resolveNearestExisting(path)
				if rErr != nil {
					return Text("Export failed: cannot resolve path: " + rErr.Error())
				}
				path = resolvedPath
				// Verify the resolved path is still within the working
				// directory.
				if !exportPathWithin(state.WorkingDir, path) {
					return Text("Export failed: path escapes the working directory via symlink")
				}
				// The containment check above is on the resolved path, so it is
				// safe to create the missing directories here: they are inside
				// the working directory.
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return Text("Export failed: " + err.Error())
				}
				redactOn := state.Config.Privacy.RedactSecrets
				if err := export.Write(state, path, redactOn); err != nil {
					return Text("Export failed: " + err.Error())
				}
				return Text("Exported to " + path)
			},
		},
		{
			Name:        "reflect",
			Description: "Review recent completed turns for a durable lesson (advisory only; sends selected evidence to the configured model, which may be remote)",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "learn",
			Description: "Propose project skills from this session, and review them",
			Group:       groupWorkflow,
			TUIOnly:     true,
		},
		{
			Name:        "postmortem",
			Description: "Write a session postmortem report (harness-usage issues) to the user config dir",
			Args:        "[--agent]",
			Group:       groupWorkflow,
			Handler: func(state *session.State, args []string) Result {
				agent := false
				for _, a := range args {
					if a == "--agent" {
						agent = true
					}
				}
				report, err := postmortem.Build(state, state.DB())
				if err != nil {
					return Text("Postmortem failed: " + err.Error())
				}
				home, err := os.UserHomeDir()
				if err != nil {
					return Text("Postmortem failed: " + err.Error())
				}
				slug := postmortem.ProjectSlug(state.WorkingDir)
				path, err := postmortem.Write(report, home, slug, state.SessionID())
				if err != nil {
					return Text("Postmortem failed: " + err.Error())
				}
				summary := postmortem.Summarize(report)
				if agent {
					// The agent pass edits the report at an absolute path outside
					// the workspace, so it needs system access. The grant is
					// disclosed in the transcript alongside the report path.
					on := true
					patch := interaction.Patch{System: &on}
					if state.InteractionState().Mode == interaction.ModeAsk {
						act := interaction.ModeAct
						patch.Mode = &act
					}
					if _, err := state.ApplyInteraction(patch); err != nil {
						return Text(summary + " — " + path + "\nAgent pass unavailable: " + err.Error())
					}
					return Result{
						Text: summary + " — " + path +
							"\nThe agent pass runs in Act with system access: it may edit this file at an absolute path outside the workspace.",
						AgentGoal: "Run the postmortem skill: review this session's transcript and append semantic observations into the agent_observations field of " + path + ". Extraction only — record observations, do not summarize or rank.",
					}
				}
				return Text(summary + " — " + path)
			},
		},
	}

	for _, cmd := range commands {
		if err := cmdReg.Register(cmd); err != nil {
			return err
		}
	}
	return nil
}

// generationTurnRows loads a generation's archived turns as drill-in rows,
// capped so a huge generation cannot stall the panel.
func generationTurnRows(database *db.DB, s history.GenerationSummary) []Row {
	turns, err := database.TurnsForGeneration(s.ID)
	if err != nil {
		return []Row{{Text: "failed to load turns", Detail: err.Error()}}
	}
	const cap = 200
	var rows []Row
	for _, turn := range turns {
		snippet := strutil.Truncate(turn.Content, 80, true)
		rows = append(rows, Row{
			Text:   fmt.Sprintf("turn %d (%s)", turn.TurnSeq, turn.Role),
			Detail: snippet,
		})
		if len(rows) >= cap {
			rows = append(rows, Row{Text: fmt.Sprintf("… %d more turns", len(turns)-cap)})
			break
		}
	}
	return rows
}

// exportPathWithin reports whether path stays inside wd once wd's symlinks
// are resolved. It compares with filepath.Rel rather than a string prefix:
// the prefix form builds "//" when the working directory is "/", which
// rejected every export in a container or on a mounted root.
func exportPathWithin(wd, path string) bool {
	wdResolved, err := filepath.EvalSymlinks(wd)
	if err != nil {
		wdResolved = wd
	}
	rel, err := filepath.Rel(wdResolved, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolveNearestExisting canonicalizes path's symlinks by resolving its
// nearest existing ancestor and re-appending the part that does not exist yet.
// Plain EvalSymlinks fails when the leaf — or a directory the caller is about
// to create — does not exist, which made exporting into a new subdirectory
// impossible; resolving the ancestor keeps the same containment guarantee.
func resolveNearestExisting(path string) (string, error) {
	tail := ""
	cur := filepath.Clean(path)
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(resolved, tail), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}
