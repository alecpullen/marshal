# Factory dead connection: a lost network connection is dropped in seconds, not fifteen minutes

## Problem

On 2026-12-22 at about 23:43Z this host lost its network for a moment. New requests worked again within minutes:
`curl` and `gh` reached GitHub normally at 23:50Z. The factory did not. Every read of its pull requests timed out
after 30 seconds, six items stopped advancing, and passes took minutes.

The daemon was still using one HTTP/2 connection from before the drop. Its socket held 2.7 KB that was never
acknowledged and was on its twelfth retransmission. Go puts every request to a host on one HTTP/2 connection, and
does not check whether that connection still works. A timed-out request does not close it. Linux gives up after about
15 minutes, and only then is a new one made.

Model providers are reached the same way. A worker's Ollama request failed at 23:48Z with no activity for five
minutes and its reconnect budget spent.

## Design

- **D1. A quiet HTTP/2 connection is checked.** After 15 seconds with nothing received, the client pings; with no
  answer in 10 seconds it closes the connection, and the next request makes a new one.
- **D2. A connection that cannot send is closed** after 15 seconds in which no byte could be written.
- **D3. This applies to the forge client and to the model providers' default client.** A long answer that is quiet
  because the model is thinking is not affected: the server answers pings while it works.

## Non-goals

Changing request timeouts, retries or reconnect budgets, and the clients that talk to local sockets.

## Acceptance

- When a connection's packets are silently dropped, the next request after the check succeeds on a new connection.
- A stream that sends nothing for longer than the check, on a healthy connection, is not cut.
