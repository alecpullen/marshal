# Studio: seven faults seen in the live build

Seen on 23 December in the running Studio and its rendered screens, after the model and
effort menus, the new transcripts and the Work page.

## Decisions

- **L1. Agent option chips.** A conversation on an external agent shows its Model and
  Effort chips whenever the agent offers them. When the value in use is not known, as
  after a restart, the chip shows the option's own name ("Model", "Effort"), and its menu
  marks no value. No model is guessed.
- **L2. The start page after a reload.** The page waits, loading, until its host has
  been read once. It then follows the host: a host that could not be read and later
  answers stops blocking Send without another reload.
- **L3. Review findings.** A finding's title and sentence draw `` `code` `` in the mono
  role and `**bold**` in weight 600. The markers are not drawn.
- **L4. The findings heading.** It uses the rows' own words: "2 blocking · 1 should be
  fixed · 6 nits", leaving out a count of zero. With neither a blocking nor a should-fix
  finding it still says "Nothing must be fixed".
- **L5. A stopped item in Now's side panel.** Its Stage names the stage alone
  ("Implementing"). The heading above already says "Stopped".
- **L6. A linked value in a property list.** It starts where the other values start, and
  on a phone its label is centred on it. Its touch target stays 44.
- **L7. One New in the shell.** A window that shows the sidebar or the rail has its plus
  there (Work layout S6), so the top bar adds none. A phone keeps the bar's. Settings,
  whose sidebar has no New, keeps the bar's too. A page's own New is not affected.

## Not in scope

The effort missing from the session panel, the phone composer's paperclip row, and any
change to the daemon.
