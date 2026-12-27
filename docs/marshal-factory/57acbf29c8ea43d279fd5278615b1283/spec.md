# Programs a worker leaves running are stopped

## What is wrong

A command a factory worker runs can end and leave a program behind. The test runner's helpers do this most: on 27 December, 10
idle `flutter_tester` programs from ended workers held about 2.7 GB, the oldest for five days. A command that times out has its
whole process group stopped. One that ends by itself does not, and nothing looks again.

Each of those programs has the same marks. Its working folder is its worker's checkout, which has often been deleted since. Its
parent has gone, so the system's service manager has adopted it. It is still in the daemon's own service group.

## Decisions

- **P1. Stopped after the worker, not after the command.** A command may leave a server running on purpose while its worker goes
  on. The daemon stops leftovers only once the worker is parked or gone, on the sweep it already runs at start-up and every hour
  for workers' temporary folders.
- **P2. All of these must be true, or the program is left alone:**
  1. its working folder is in a worker's checkout under the daemon's state folder, or was before the checkout was deleted;
  2. that worker is not live;
  3. it runs as the daemon's user, in the daemon's own systemd service group;
  4. following its parents never reaches the daemon, so the daemon, a project's Marshal and a check the daemon runs in a parked
     checkout are never touched;
  5. it has run for at least ten minutes.
- **P3. Asked, then made to.** Each program is asked to end, and made to after two seconds. Every mark is read again before each of
  the two signals, with the time the program started, so a process number that was used again is never signalled.
- **P4. Anything that cannot be read is left alone.** So is everything when the daemon does not run as a systemd service: a
  person's own shell would share its group. macOS keeps today's behaviour.
- **P5. The daemon log says how many it stopped,** with their names and workers. It never logs a command line or an environment,
  which can hold a secret.

## Not in this work

- Containerized workers, whose programs end with the container.
- Programs whose working folder is a project of the person's, a conversation's or thread's folder, or an agent worktree in a
  project. The daemon cannot tell those from programs the person wants.
- The commands' own process groups, time limits, and what a running worker leaves behind while it is live.

## What to expect after the update

The first sweep, at start-up, stops the leftovers of ended workers that are in the service group then. A restart of the whole
service already ends them all, since systemd stops the group; the daemon's own in-place restart does not.
