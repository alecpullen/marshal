# Studio web release benchmark

The benchmark compares the current JavaScript/CanvasKit release against Flutter's
`--wasm` release on the real Studio and webbridge. It visits the default Factory
floor on an empty, isolated local daemon and selects the Queue tab. The
benchmark is an opt-in developer tool.

## Reproduce

From the repository root, build both variants with the same Flutter SDK and
locked dependencies. The local engine assets are required in both builds. The
JavaScript build skips the compatibility dry run because the next command
compiles WebAssembly directly.

```sh
bench=$(mktemp -d)
go build -o "$bench/webbridge" ./cmd/webbridge
(
  cd app
  flutter pub get --enforce-lockfile
  flutter build web --release --no-pub --base-href / --no-web-resources-cdn \
    --no-wasm-dry-run --output "$bench/js"
  flutter build web --release --no-pub --base-href / --no-web-resources-cdn \
    --wasm --output "$bench/wasm"
)
```

Serve each build on its own loopback origin with fresh state and configuration.
Use the process IDs to stop the servers after the run.

```sh
serve_studio() (
  variant=$1
  port=$2
  state="$bench/$variant-state"
  mkdir -p "$state"
  MARSHAL_CONFIG_DIR="$state/config" MARSHAL_DATA_DIR="$state/data" \
    exec "$bench/webbridge" --socket "$state/web.sock" --state-dir "$state/state" \
    --workspace "$state/fleet.json" --web-listen "127.0.0.1:$port" \
    --studio-dir "$bench/$variant"
)
serve_studio js 4190 &
js_pid=$!
serve_studio wasm 4191 &
wasm_pid=$!
```

Install Python Playwright and run the benchmark with its
Chromium (`python3 -m playwright install chromium`) or point it at an installed
Chromium executable with `--chromium`.

```sh
python3 scripts/studio-web-benchmark.py \
  --js-url http://127.0.0.1:4190 --wasm-url http://127.0.0.1:4191 \
  --runs 5 > "$bench/results.jsonl"
kill "$js_pid" "$wasm_pid"
```

The script alternates build order and uses a fresh browser context for every
cold/reload pair. The reload uses that context's normal HTTP cache. Every sample
must reach the Factory floor, load the expected app and renderer binaries, and
select the Queue tab. The JSON Lines output records:

- **First frame** in milliseconds from the navigation origin to Flutter's
  `flutter-first-frame` event. The script enables accessibility after this event
  so it can use the app's semantic controls for the interaction.
- **Queue interaction** in milliseconds from pointer down until the Queue tab's
  accessibility state changes to selected. This includes pointer dispatch and
  Flutter's accessibility update. It serves as a proxy for one local interaction
  on an empty floor, with no measurement of pixels presented or loaded-floor
  behavior.
- **Resource timing** for requests visible in the page's performance timeline
  when the Factory floor and Queue control are available. Transfer bytes include
  response headers, and the browser can report zero when a response comes from
  cache. Requests made solely inside a worker may be missing.
- **Cross-origin isolation** as seen by Chromium. The default webbridge listener
  serves without the isolation headers enabled. The Flutter loader can select
  another Skwasm variant at an isolated origin.

An optional `--latency-ms 80` adds simulated request latency through Chromium
without a bandwidth cap. The local run uses webbridge's cache and response
behavior directly, without a proxy, WAN connection, or compression.
