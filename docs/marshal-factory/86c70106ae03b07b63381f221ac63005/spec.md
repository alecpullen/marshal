# The Studio shows dates and times in the person's own time zone

**Factory key** `local-times`

## What is wrong

The Studio mixes two clocks. Most times of day are in the zone of the device it runs on, but these are in UTC:

- the exact time in the tooltip behind every age ("8m", "2d"), and the sentences that use the same words;
- a schedule's next and last run, a host's certificate and reading times, a suggestion's resolved time, and when a merge
  permission was granted;
- the date a shared link expires;
- the time on a merged row in Work, which is UTC and does not say so;
- the days on the Usage page and the spend by day: in Sydney, "Today" starts at 11 in the morning;
- times the factory writes inside its own sentences, such as `2026-12-28T00:00:00Z` in a decision's reason.

## What changes

- **L1.** Every date and time the Studio shows is in the zone of the device it runs on. An exact time reads
  `2026-12-28 11:00`, with no zone name.
- **L2.** One function makes an exact time. The four private copies go.
- **L3.** A schedule's cron line keeps the zone it runs in and always names it, UTC included, because its next run is now
  shown in local time.
- **L4.** The Studio sends its offset from UTC when it asks for usage by day, and the daemon groups by that day. A request
  without one is answered in UTC days, as now.
- **L5.** A full UTC stamp inside a sentence the factory wrote is shown as a local exact time.
- **L6.** A test fails if a screen or a model writes "UTC" after a time again.

## What stays

- What is stored and sent stays UTC. Only what is drawn changes.
- The daily spending cap still resets at midnight UTC.
- A window of usage that crosses a daylight saving change uses today's offset for all of it, so one hour a day may be
  counted on the day beside it.
- A host with an older daemon ignores the offset and answers in UTC days until it is updated.
- Logs, exports, the terminal app and what agents read are unchanged.
