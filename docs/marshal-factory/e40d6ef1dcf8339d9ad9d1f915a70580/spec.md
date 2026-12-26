# Two tests that fail on a slow machine

**Factory key** `unreliable-tests-tunnels-threads`

On 26 December "Go tests and vet" failed on a pull request (#865) that touched neither area. Two tests each looked a moment too early:

- `TestRealSSHDReconnectAndRemovalTearsDownWhatItOwned` (`internal/tunnels`): "solo's socket file survived its removal".
  Marshal deletes the file after the SSH process has ended; the test looks as soon as the process has ended.
- `TestThreadIsNotWokenDuringATurn` (`web/bridge`): "2 prompts, want 1". The test marks the session busy while the end of
  its first turn may still mark it free.

## What changes

- **U1.** The tunnel test waits, for a bounded time, for each file to go.
- **U2.** The thread test waits until the first turn has fully ended before it marks the session busy.
- **U3.** Both still fail when Marshal really leaves the file, or really wakes a busy thread.

Marshal's own behaviour does not change.
