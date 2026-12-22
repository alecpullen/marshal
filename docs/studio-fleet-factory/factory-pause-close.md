# Factory pause and close

A stop is a pause, not an end. `close` is the only manual end.

- **Pause** (`stop`, the stored state stays `stopped`): the workers and their
  checkouts are kept for the checkout grace and then retired (the checkout is
  removed and the worker record is kept and marked `retired`); the pull request
  is left open and still followed, closing the item when it merges or closes.
  Every stop journals who asked for it and why: `stop_requested` carries the
  principal and the reason, a settle on `stopped` (or `pr_closed`) carries its
  own event, and a stop the factory starts on its own carries actor `factory`
  and its cause.
- **Dependents of a paused need wait.** A `stopped` need is waiting, not
  failed: the dependent reports "need X (title) is paused; resume it or drop the
  need", and a decision raised because a need was stopped is cleared on the
  next pass with a `need_paused_wait` event. A closed or discarded need still
  fails.
- **Resume** (`resume`) is admitted only on a `stopped` item. It journals a
  `resumed` event and puts the item in the state its newest effect implies,
  or `queued` when it has none; rounds, approvals, workers, pull requests and
  edges are unchanged. A worker whose checkout was retired, or whose checkout
  directory is gone, has it prepared again from the item's branch head, with
  no reset of the branch.
- **Close** (`close`, required reason, optional `close: {closePR}`) is admitted
  on `stopped`, `needs_input` and `ready`. It journals `closed_by_person`
  with the principal, the reason and the choice, settles the run closed
  (through `stopping` while an effect is live), and with `closePR` queues a
  `close_pr` effect that comments the reason on the open pull request and
  closes it through the forge's optional `FactoryPRCloser`. Retirement measures
  its grace from `closed_by_person` as from `pr_closed` and `discarded`.
- **Words.** The Studio and MCP call `stop` **Pause** and `stopped` **Paused**
  (`Status.idle`), and label the new commands **Resume** and **Close**. The
  audit log says "paused work on", "resumed work on" and "closed".
