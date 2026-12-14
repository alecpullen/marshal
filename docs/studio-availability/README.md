# Studio availability during daemon restarts

## Findings from December 12–13, 2026

The local daemon logged 21 requested restarts with 52–246 seconds between the restart request and Studio serving again. At 19:59 on December 13 that interval was 149 seconds. Replay and compaction on a temporary copy of that restart's 324 MB Factory journal took 4.1 seconds. The daemon opens the journal and then reconciles unfinished Factory items serially before binding its listeners. Worker reattachment and remote Git and forge reads are on that path. The logs did not time those operations individually.

Twenty restarts logged an HTTP shutdown timeout. An isolated webbridge SSE handler with one open stream consumed a 200 ms graceful shutdown deadline. In Studio, the client marks an open but silent stream stale after 35 seconds and keeps waiting on the same read. The local logs establish the server-side interruptions. They cannot show whether a browser connection remained open and silent through them.

## Decisions

1. Bind Studio and expose safe local reads after Factory journal replay. Hold work admission during Factory reconciliation. Continue to require successful reconciliation and the existing durable activation checks before admitting work. Lock, replay and recovery failures still fail startup.
2. End established event streams when graceful shutdown starts, including streams forwarded through another host. Ordinary requests retain their graceful shutdown window.
3. Reconnect event streams that miss the first response line or subsequent heartbeats. Cancel the old transport operation, then use existing backoff and the last complete event ID. Keep signed-out responses terminal and preserve the replay-gap snapshot refresh.

The scope covers the daemon and Studio outages. Ollama Cloud quota pauses, Factory journal storage format, live deployment, proxy changes and visual redesign are outside this work.

## Implementation order

1. [Serve Studio during Factory recovery](plans/2026-12-13-factory-recovery-plan.md)
2. [Close Studio event streams during shutdown](plans/2026-12-13-stream-shutdown-plan.md)
3. [Reconnect silent Studio event streams](plans/2026-12-13-stream-reconnect-plan.md)
