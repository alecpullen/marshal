# The factory journal's patch records

The factory journal in `<state>/factory/v1/journal.jsonl` writes one record per
item version. A small change used to re-send the whole item; it now writes a
patch from the item's previous version (journal format 3) when the patch is
smaller than half the item, and writes a whole record again after 50 patch
records on one item (design D3). Format 1 and format 2 records are unchanged,
and a journal that mixes formats 1, 2 and 3 replays to the same items.

## Writing whole records again

`MARSHAL_FACTORY_PATCH=never` writes only format 1 records, for an operator or
a downgrade that needs the old format. It is read on every append, so setting it
takes effect for the next write.

## Rolling back to a build without patches

A build from before format 3 cannot read a journal that holds a format 3 record:
it treats the journal as corrupt. Compaction runs only when the store opens —
`s.compact()` has one call site, at open in `web/bridge/factory_store.go` — so
a plain start with `MARSHAL_FACTORY_COMPACT=always` rewrites the journal once
and then every later append in that same session writes a format 3 record again.
To roll back to an older build, stop the newer build and start it once with
both switches set:

- `MARSHAL_FACTORY_COMPACT=always` rewrites the journal at open, replacing any
  format 3 record with a format 2 snapshot; and
- `MARSHAL_FACTORY_PATCH=never` keeps every append during that session whole,
  so no new format 3 record is written after the compaction.

Stop that daemon, then start the older build. (`MARSHAL_FACTORY_PATCH=never`
alone only stops new format 3 records: a journal that already holds one still
needs the compaction above.)

The kept journal a compaction writes (`journal.<UTC timestamp>.jsonl`) still
holds the pre-compaction journal's records, format 3 records included; the
format 2 preamble is in the new `journal.jsonl`. An older build sees the kept
journal only if `journal.jsonl` is missing, when `recoverSwap` promotes the
newest kept journal back to `journal.jsonl` after an interrupted swap.
