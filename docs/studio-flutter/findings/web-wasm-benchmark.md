# Studio web release benchmark

The benchmark compares a JavaScript/CanvasKit release against Flutter's
`--wasm` release on the real Studio and webbridge. It visits the default Factory
floor on an empty, isolated local daemon and selects the Queue tab. The
benchmark is an opt-in developer tool.

## Results

One Linux host (7.3.4), Flutter 3.50.0 (framework `ab2912035e`, release builds),
Chromium 159.0.8154.6 driven by Playwright 1.66.0, both builds served on
loopback with no proxy, no compression and no simulated latency. Five
cold/reload pairs per build, build order alternated. Values are medians with
the observed range.

| Measurement | JS / CanvasKit | WASM / Skwasm | Difference |
| --- | --- | --- | --- |
| Cold first frame (ms) | 483.4 (481.5–488.4) | 219.8 (218.4–224.0) | −54.5% |
| Reload first frame (ms) | 248.4 (238.8–250.4) | 140.3 (136.3–163.3) | −43.5% |
| Cold Queue interaction (ms) | 27.0 (24.1–28.5) | 15.0 (14.5–15.3) | −44.4% |
| Reload Queue interaction (ms) | 28.5 (27.7–29.8) | 15.9 (15.1–17.6) | −44.2% |
| Cold transfer (KiB) | 11 067.8 | 8 959.2 | −19.0% |

The WebAssembly build reached its first frame in less than half the time of the
JavaScript build, on both a cold navigation and a warm reload, and the two
largest downloads shrank from 9.4 MiB to 7.3 MiB:

| Build | App binary | Renderer engine |
| --- | --- | --- |
| JS / CanvasKit | `/main.dart.js` 4 251.6 KiB | `/canvaskit/chromium/canvaskit.wasm` 5 335.5 KiB |
| WASM / Skwasm | `/main.dart.wasm` 3 941.6 KiB | `/canvaskit/skwasm.wasm` 3 527.4 KiB |

A reload transferred about 28 KiB of the 46–48 requests in both builds — the
rest came from the HTTP cache — so the reload column compares warm startups of
comparable cache state, and the cold column is the one that reflects a first
visit.

Every sample reported `crossOriginIsolated: false`, and the loader selected
`/canvaskit/skwasm.wasm`. That is the single-threaded Skwasm variant: the
default webbridge listener serves without the isolation headers, so a threaded
build was not exercised here. One interaction on an empty floor is a narrow
proxy for input latency, and this is one machine on loopback, so these numbers
compare the two release artifacts against each other rather than predicting a
particular network.

## Compressed startup and fallback

The development and release builds use `--wasm`. Flutter picks Skwasm on
supported browsers and ships the JavaScript/CanvasKit fallback in the same
bundle. The HTML startup view uses no external fonts or scripts and leaves
on `flutter-first-frame`.

A separate check on Linux used the Flutter 3.50.0 build at `15121bda` with
the startup view, gzip sidecars and Chromium 156.0.8078.79. To exercise the
fallback, a second copy of the output set `_flutter.supportsDart2Wasm` to
`false` in its generated bootstrap before loading. The benchmark alternated
three cold/reload pairs per variant with 80 ms simulated latency. These are
medians in milliseconds on that machine.

| Milestone | JS fallback | WASM |
| --- | ---: | ---: |
| Cold first contentful paint | 172 | 156 |
| Cold first Flutter frame | 2136 | 1136 |
| Reload first contentful paint | 132 | 128 |
| Reload first Flutter frame | 1292 | 909 |

Each run also opened the Queue tab. First contentful paint measures the
startup view, and the first Flutter frame can still show loading data.
Forcing the fallback in Chromium checks that both artifacts work there.
It leaves browser-specific compatibility testing to other devices.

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

- **First contentful paint** records when Chromium first painted content, including
  the HTML startup view. It can be null if the browser exposes no paint timing.
  The benchmark fails if the startup view remains when the Queue tab is available.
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
