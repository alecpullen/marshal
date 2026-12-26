# Sign in to a ChatGPT subscription from the Studio

**Factory key** `subscription-sign-in` · **Status** screens approved by the user 2026-12-26
**Needs** `sign-in-storage` (where the sign-in is kept)

## What is wrong

The Studio cannot sign in to a ChatGPT subscription. Its *Add provider* form offers keys and addresses only. The
terminal's sign-in sends the browser back to `127.0.0.1` on Marshal's machine, which does not work when the browser is on
a laptop or a phone.

Codex's answer is a code: a page opened on any device, a short code typed into it, and the machine that asked waits.
Marshal's own notes on Codex record how that works.

## What changes

- **S1.** *Add provider* starts with **ChatGPT subscription**, "Sign in with your account. No API key needed", above the
  form for a key or an address. It is offered where the host's build has it.
- **S2.** Pressing it shows the address to open, with *Open the page* and *Copy link*, and the code, with *Copy*. Below is
  "Waiting for you to approve it" and the time left. The page may be opened on any device.
- **S3.** The same place says where the sign-in will be kept: the keyring, or a private file that is not encrypted.
- **S4.** Once it is approved the sheet says "Signed in", the plan and how many models there are, by itself. *Choose where
  it is used* opens Models and routing.
- **S5.** Nothing is saved until it is approved. *Cancel* or closing the sheet leaves no provider behind.
- **S6.** A code that runs out, is refused or cannot be had says so in words, with *Get a new code*. It names ChatGPT's own
  setting that has to be on for this.
- **S7.** *Connections* shows a subscription as "signed in, kept in …" with *Sign out*, or as needing attention with *Sign
  in again*. A subscription has no *Set key*. Removing it signs it out first.
- **S8.** The terminal's sign-in offers the same code: `c` on its sign-in step, and by itself where the browser way cannot
  start.

## Safety

The code is shown only to the person who asked and is in no log. No token, code or account name is in any answer but the
code itself. Signing out removes the sign-in from this machine; it does not end it at OpenAI, and the words say "on this
host". Using a subscription this way is not an officially supported API; `docs/oauth-providers.md` already says so.

## Not here

MCP servers' sign-ins, more than one ChatGPT account, and using Codex's own sign-in file.

## Pictures

`sign-in-desktop.png`: the four sheets and the Connections rows. `sign-in-phone.png`: the code on a phone, light and dark.
