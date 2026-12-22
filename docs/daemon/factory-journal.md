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
it treats the journal as corrupt. To roll back to such a build, first rewrite
the journal to formats 1–2 in one of two ways:

- start the newer build once with `MARSHAL_FACTORY_COMPACT=always`, which
  compacts the journal and leaves no format 3 record; or
- stop the newer build, set `MARSHAL_FACTORY_PATCH=never` in its environment
  and start it again, so every append writes whole records. A journal that
  already holds a format 3 record still needs the compaction above.

Only then can the older build open the journal. The kept journals written by a
compaction hold the same formats 2 records, so the same rule applies to them.
