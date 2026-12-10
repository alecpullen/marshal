# First managed daemon update on Strix

This is the operator procedure to rehearse in [release acceptance](plans/2026-12-10-drain-7-acceptance-plan.md). The stage, adoption and drain commands below are planned interfaces. Use them after the accepted build has passed the disposable migration test. A running legacy daemon cannot install an admission gate into its existing children.

## Before the maintenance window

1. On the target host, read `marshal daemon status --json` using its installed CLI (on Strix the checkout has supplied `~/projects/marshal/marshal`). Record daemon instance, start time, running build, pending restart reasons, project children, fleet/Factory work and any unanswered requests. Consult Studio for their actual sessions. On the earlier Strix inspection every fleet agent was idle while two project sessions had active turns. Take a fresh reading on the day.
2. Check which binaries and data directory the current unit uses. On Linux compare the executable of the current service PID with the installed file. A replaced executable or an existing “new webbridge build” reason means the old daemon may activate independently. A disappearing blocker or changed start time calls for a fresh inventory.
3. Build or unpack the accepted binaries in a private candidate directory outside every watched installation path. For a checkout set `candidate_dir` to an existing absolute directory there, then run `CGO_ENABLED=1 go build -o "$candidate_dir/" ./cmd/marshal ./cmd/webbridge`. Verify both versions and hashes. Keep a verified prior pair and the service configuration available. Determine state-format compatibility and use the release's consistent backup/restore procedure if migrations require one.
4. Arrange a first-install window with the people and automated producers that can submit to this host. Let admitted turns, pending approvals, watches, terminals and effects reach their natural end or an established durable boundary. Keep replies and reads accessible. If a producer cannot be held, an owner is missing, or an effect is unresolved, defer the legacy cutover. Idle snapshots alone cannot close the legacy admission race.

## During the window

1. Recheck the service generation, project work, scheduled/Factory dispatch and pending requests. Keep other producers held through verification. If any new work has started, let it finish. A legacy service stop can terminate its entire control group.
2. From the verified candidate, run the planned `"$candidate_dir/marshal" daemon install --adopt-generation` for the existing instance, using the same config and data locations. This is the one planned service transition. The installer seeds the managed pair, preserves the existing host paths and installs the stable service launcher. Use the isolated rehearsal's explicit Studio path when the candidate lives away from the checkout assets.
3. Read `daemon status --json` and reopen Studio. Verify the expected instance, a fresh generation, exact executable pair, `durableRestartDrain`, the management socket, Studio assets and retained sessions. Confirm the next container image independently if that release changes it. A retained older child that lacks the handshake is reported as a blocker. Never replace it while it owns work.
4. Release held producers once service admission and retained work have reconciled. If activation fails before readiness, inspect offline status and the service log. Record the failed attempt, compare verified generations and state compatibility, and follow the rehearsed recovery action. Repeated unit restarts do not establish which build is safe.

## Subsequent updates

Stage a new pair with `marshal daemon stage --from "$candidate_dir"`. Request `marshal daemon restart --drain` on the target or choose **Restart when work finishes** under **Settings → Hosts** where Studio control is enabled. Keep the operation ID. The operator can disconnect, answer blockers on another device, or withdraw using `marshal daemon restart --cancel-drain ID` before activation commits. Verify the matching target and the durable active outcome after reconnecting.
