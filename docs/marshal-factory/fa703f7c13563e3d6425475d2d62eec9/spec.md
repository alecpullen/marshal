# A factory worker's temporary folder has a short path

## Why

Each worker builds in `<state dir>/tmp/<agent id>`, a path of 71 characters on this host. A unix socket's path may
hold about 107 characters, so tests that open a socket in their own temporary folder fail inside a worker with
"bind: invalid argument" and pass everywhere else. The worker on item `6b5525cd` had most of `web/bridge`'s session
tests fail for this reason, reported two of them wrongly as old failures, and spent half an hour finding out. Every
worker that runs those tests meets it.

## Decisions

- **S1.** A worker's temporary folder is `/var/tmp/marshal-<uid>-<8 hex of the state directory>/<agent id>`, about 47
  characters. `/var/tmp` is on disk, so the reason for leaving `/tmp` (factory-worker-tmp) still holds.
- **S2.** The folder above it is private to the user. When it is a link, belongs to somebody else or cannot be
  made private, the daemon uses the old place and says so once in its log.
- **S3.** Two daemons never share a folder, so one's clean-up cannot remove another's work.
- **S4.** Clean-up covers the new place and the old one, so nothing left by the version before stays behind.
