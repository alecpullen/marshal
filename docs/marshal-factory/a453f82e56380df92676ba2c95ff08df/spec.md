# Two people, one Marshal, each with their own Claude account

**Status:** decided 2026-12-25.

## Why

The beta is two people on one Marshal, each with a Claude account. Marshal knows who each person is from their Tailscale
login, but it has one Claude sign-in, so everything on Claude uses the same account.

They work together and share things. So accounts add a choice, and nothing is closed to either person unless they turn a
limit on.

## Accounts

- **T1. An external agent can have more than one account.** An account is a name, the person it belongs to and a folder of its
  own for that agent's sign-in. The sign-in there is today stays as it is.
- **T2. You sign in once, on the machine,** with a short command that runs Claude's own sign-in:
  `marshal agents login claude sam`. Marshal reads none of what it stores.
- **T3. Every place that offers Claude Agent offers each account:** "Claude Agent" and "Claude Agent (Sam)". That is
  threads, conversations, and the implementer and reviewer of a work item.
- **T4. Yours is suggested.** Where you have not chosen, the account that belongs to you is chosen already. You can pick any
  other. A work item uses the account it names, whoever approves it.
- **T5. A conversation keeps the account it started on,** because Claude's side of the conversation is stored with it.
- **T6. Usage and limits are for each account.** One that reaches its limit pauses only the work that uses it.

## Open by default

- **T7.** Both people see all the work, and either can approve, merge, pause or close it. Either can send messages in any
  conversation, including one on the other's Claude account. Both use every model provider.

## Limits you can turn on

Each is off until someone turns it on in Settings.

- **T8. Only its owner sends messages on an account.** Others can read the conversation.
- **T9. A model provider is for some people only.** Work that someone else approves skips it. openscale's plans say
  "Personal use only", which is a reason to use this. Marshal says nothing about it by itself.
  It is applied when work is approved, so work already approved carries on.
- **T10. Work on Claude uses the approver's account.** A project can choose this in place of a named account.
  An approver with no account there is told so, and nobody else's is used.

## What this does not protect

Everything runs as one user on this machine. Anyone who can use the Studio can open a terminal here and could use the other
person's sign-in on purpose. Accounts keep the two apart in normal use. They are not a lock.

Pull requests come from the one forge sign-in the repository is connected with.

## Before the beta

Each person signs in with their own account and uses the unmodified Claude Code. Anthropic's pages do not fully say whether a
program like Marshal may run it for a second person. `docs/external-agents/design.md` (open question 1) records that only a
written answer settles it.

## Build order

1. **Accounts** (T1 to T7), after the usage and limits plans.
2. **Settings and pictures of whose account is used,** outside the factory, from approved pictures. Until then accounts are
   added from the terminal.
3. **The limits** (T8 to T10), after priority routing 1, 2 and 4, which change the same code.
