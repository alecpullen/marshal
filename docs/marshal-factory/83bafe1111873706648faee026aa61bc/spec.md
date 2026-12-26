# A subscription sign-in is kept on a machine with no desktop

**Factory key** `sign-in-storage` · **Status** approved by the user 2026-12-26

## What is wrong

A ChatGPT subscription (the `openai_codex` provider) signs in and gets a token that has to be stored. Marshal stores it
only in the desktop's keyring. A server has none, so signing in there ends with "OS keychain unavailable". The machine
this was found on is worse than empty: a keyring service runs, but holds only an in-memory collection, so opening it
succeeds and saving fails.

Codex keeps the same sign-in in a private file when there is no keyring. Marshal's API keys are already in a private file,
its user config.

## What changes

- **K1.** On Linux, a subscription's sign-in goes to the keyring when the keyring can really keep it, and otherwise to a
  file only the user's account can read, `<data dir>/sign-ins/<id>.json` (`0600`, in a `0700` directory).
- **K2.** "Can really keep it" is proven by saving the sign-in and reading it back, within a few seconds. A keyring that
  asks a question nobody can answer counts as unable.
- **K3.** A sign-in stays where it is. Every Marshal process reads the file first, so none of them disagree about which
  copy is current.
- **K4.** On macOS and Windows nothing changes: the keychain, or an error.
- **K5.** `[credentials] sign_ins` in the user's config is `"auto"` (K1, the default), `"keychain"` (never a file) or
  `"file"` (always the file). A project's config cannot set it.
- **K6.** Two Marshal processes never renew the same sign-in at once. ChatGPT replaces the renewal token at each use and
  refuses the old one, so a lost race signs the person out.
- **K7.** `marshal daemon check` says where a subscription's sign-in is kept, and no longer says it cannot be stored where
  a file would take it.

## Safety

The file is not encrypted. Anything that runs as the user can read it, as it can the API keys in the config and Codex's
own `auth.json`. A file or directory that other users can read is refused, not repaired. Marshal's own tools do not read
it for a model: the read tools refuse paths outside the project, and contained commands already hide the data directory.
Tokens stay registered for redaction, so they reach no log or transcript.

## Not here

- The sign-in itself in the Studio, with a code typed on another device. It is the next plan.
- Sign-ins for MCP servers and external agents' keys. They keep their stores and their own setting.
- Reading or sharing Codex's `auth.json`: two programs renewing one sign-in sign each other out.
- Moving a sign-in between the two stores. Signing in again after changing `sign_ins` does it.
