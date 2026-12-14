## Findings

1. **Every recent Studio fault was a wire mismatch that fakes hid.** *(read)*
   PR 215: the Bots tab sent `root` where the bridge reads `projectRoot`, and
   two lists were read bare where the bridge wraps them (`{"drafts"}`,
   `{"history"}`). PR 216: grants were listed for projects the bridge no longer
   held. Factory-ready: the host name, `{"model"}` for `{"profile"}`, and a JSON
   `null` route. Working-drafts finding 1 is the same kind on the Go side. In
   each case the test's fake answered what the client expected, not what the
   bridge sends.
2. **The app's tests never reach a bridge.** *(read)* `test/support/fake_bridge.dart`
   scripts answers per path. `contract_fixture_test.dart` round-trips the
   contract's types, which catches a renamed field. It cannot catch a route,
   a method, a query key, an envelope or a status.
3. **The client has 182 calls, each with a literal path.** *(read)*
   `bridge_client.dart` builds each request by hand through `_objectOf`,
   `_listOf` and `_draftOf`. Nothing ties a call to the route the bridge
   registers.
4. **The smoke test proves the build is served, not that it works.** *(read)*
   `scripts/studio-smoke.sh` checks `GET /`, `GET /api/agents` and the guard's
   two refusals.
5. **The bridge can be built whole in a test.** *(read)* `NewServer` on a
   `ctlFleet` with a `fakeAgent` (as `studioFactoryFixture` does) serves every
   route `webbridge` serves, with the agent side scripted. Only the agent
   behind the bridge is fake, and the ACP side has its own contract and tests.