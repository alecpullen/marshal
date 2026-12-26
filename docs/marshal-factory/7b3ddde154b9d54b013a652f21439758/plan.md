# The Studio downloads less — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Base commit:** `12a0b3c0f`. Find each anchor by name.

## Goal

A rebuilt Studio costs a returning browser only what changed, and what it does download
is Brotli-compressed when the browser accepts that.

## Non-goals

No change to the Flutter app, its fonts or its build flags, and none to `apigzip.go`.

## Assumptions

- `web/` is standard library only, and Go's standard library has no Brotli. The daemon
  serves files compressed at build time and never compresses.
- In `web/bridge/assets.go`: `serveFile` sets the cache policy, then calls
  `serveStudioGzip(w, r, root, name, info)` when `studioCompressible(name)` and
  `studioEncodingQuality` allow it, and otherwise uses `http.ServeContent`.
- `http.ServeContent` answers `If-None-Match` from an `ETag` header set before the call,
  and prefers it to `If-Modified-Since`.
- `scripts/compress-studio.sh` writes `<file>.gz` beside `.js` and `.wasm` files over
  32768 bytes. `scripts/dev-daemon.sh`, `.github/workflows/go-checks.yml` and
  `.github/workflows/release.yaml` (job `studio-web`) run it after each Studio build.
- `scripts/dev-daemon-drain_test.sh` copies `compress-studio.sh` into a scratch
  repository, so the script must keep working where `brotli` is not installed.

## Contracts

All in `web/bridge/assets.go`.

```go
// studioTagKey names one version of a file on disk.
type studioTagKey struct {
	dir, name string
	size      int64
	modTime   time.Time
}

// studioTags remembers the content tag of each Studio file the server has read, keyed by
// file and version, so a file is hashed once for each build. It is safe for concurrent
// use.
type studioTags struct {
	mu   sync.Mutex
	tags map[studioTagKey]string
}

// tag answers the content tag of the file name in root: the first 32 hexadecimal
// characters of its SHA-256. dir is root's directory. Adding a version forgets the other
// versions of the same file. A file that cannot be read has the tag "".
func (t *studioTags) tag(dir string, root fs.FS, name string, info fs.FileInfo) string

// studioEncoding is one representation the client accepts, best first.
type studioEncoding struct {
	Name   string // the Content-Encoding: "br" or "gzip"
	Suffix string // the sidecar's suffix: ".br" or ".gz"
}

// studioEncodings answers the compressed representations to try, in order, and whether
// the plain file is acceptable. A coding is tried when its quality is above zero and at
// least the plain file's. Brotli comes before gzip at equal quality.
func studioEncodings(accept []string) (try []studioEncoding, identity bool)
```

- `Server` gains the field `studioTags studioTags`, whose zero value is ready to use.
- `serveStudioGzip` becomes
  `serveStudioSidecar(w http.ResponseWriter, r *http.Request, root fs.FS, name string, source fs.FileInfo, enc studioEncoding) bool`,
  with the same freshness and size rules and the same multi-range rule.
- `studioEncodings` replaces `studioEncodingQuality`. It keeps that function's rules for
  repeated headers, weights, bad weights, `*` and an unnamed `identity`.
- `serveFrom` and `serveFile` take what they need to reach the tags (the server, or the
  directory and `*studioTags`).

## Task 1: Tag unhashed files with their content

**Goal:** R1.

**Files:** `web/bridge/assets.go`, `web/bridge/assets_test.go`,
`web/bridge/assets_compression_test.go`, and the file that declares `Server`

**Steps**

1. Add `studioTags` and the `Server` field.
2. In `serveFile`'s default case only (the `no-cache` branch), set
   `ETag: "<tag>"` when the tag is not empty. `index.html` and hashed files get none.
3. In the sidecar path, when an `ETag` is set, change it to `"<tag>-<encoding name>"`
   before `ServeContent`, because two encodings of one file must not share a tag. Set it
   only once the sidecar is known to be usable, so falling back to the plain file keeps
   the plain tag.
4. Keep `Last-Modified` as it is.

**Tests**

- `TestARebuiltStudioFileWithTheSameContentIsNotSentAgain`: get
  `/canvaskit/skwasm.wasm`, move its modification time forward, ask again with
  `If-None-Match` and the old `If-Modified-Since`; the answer is 304 with no body.
- `TestARebuiltStudioFileWithNewContentIsSent`: the same with new content of the same
  length and a new time; the answer is 200 with the new body and another `ETag`.
- `TestAStudioSidecarHasItsOwnTag`: the gzip and plain answers for one file have
  different `ETag`s, and each gets a 304 for its own.
- `TestStudioIndexAndHashedFilesHaveNoTag`.
- `TestStudioTagsForgetOldVersions`: after three versions of one file, one entry is held.
- `TestAStudioFileAnswersIfModifiedSince` passes unchanged.

**Verify:** `go test -race ./web/bridge -run 'Studio|Flutter|Root'`

**Commit:** `studio: do not send an unchanged file again after a build`, with `Plan-step: 1`

## Task 2: Serve Brotli files and compressed fonts

**Goal:** the serving half of R2 and R3.

**Files:** `web/bridge/assets.go`, `web/bridge/assets_compression_test.go`

**Steps**

1. Add `studioEncodings` and `serveStudioSidecar`, and try each encoding in order until
   one is served. Then use the plain file, or answer 406 when it is not acceptable.
2. Add `.ttf` and `.otf` to `studioCompressible`.

**Tests**

- `TestStudioGzipNegotiation` passes with its cases unchanged: it has no `.br` file, so
  `gzip, deflate, br` still answers gzip.
- `TestStudioBrotliNegotiation`, a table with `.br` and `.gz` files present:
  `gzip, deflate, br` answers `br`; `gzip` answers `gzip`; `br;q=0, gzip` answers `gzip`;
  `br;q=0.5, gzip;q=0.9` answers `gzip`; `*` answers `br`; no header answers the plain
  file; `identity;q=0, br;q=0, gzip;q=0` answers 406.
- `TestStudioStaleBrotliFallsBackToGzip`: a `.br` older than its file is passed over for
  a current `.gz`.
- `TestStudioFontIsServedCompressed`: a hashed `.ttf` with a `.gz` answers gzip, the
  font's content type and the immutable cache policy.

**Verify:** `go test ./web/bridge -run Studio`

**Commit:** `studio: serve Brotli files and compressed fonts`, with `Plan-step: 2`

## Task 3: Make the compressed files

**Goal:** the building half of R2 and R3, and R4.

**Files:** `scripts/compress-studio.sh`, `scripts/compress-studio_test.sh` (new),
`.github/workflows/go-checks.yml`, `.github/workflows/release.yaml`,
`docs/dev-loop.md`

**Steps**

1. Add `*.ttf` and `*.otf` to the script's `find`, with the same minimum size.
2. When `command -v brotli` succeeds, also write `<file>.br` with
   `brotli -q 11 -w 24 -c`, through the same temporary file, `chmod` and rename. When it
   does not, print one line to stderr:
   `compress-studio: brotli is not installed; the Studio is served with gzip only`, and
   exit 0. Remove any `.br` files left from an earlier build in that case.
3. Compress files at the same time, up to the number of processors, with `xargs -0 -P`.
   Fail when any file fails.
4. In both workflows, install `brotli` with `apt-get` before the Studio build step. In
   `go-checks.yml`, extend the step "The Studio's engine is local, not a CDN" to require
   `canvaskit/skwasm.wasm.br` and one `main.dart.*.wasm.br`.
5. In `docs/dev-loop.md`, where it describes the gzip sidecars, say which files are
   compressed, that Brotli needs the `brotli` package, and what happens without it.

**Tests** (in `scripts/compress-studio_test.sh`, in the style of
`scripts/install_test.sh`; run it in CI beside the other script tests)

- With a stub `brotli` on `PATH`: a large `.wasm`, `.js` and `.ttf` each get a `.gz` and
  a `.br`, and a small `.js` gets neither.
- Without `brotli` on `PATH`: the `.gz` files are made, an old `.br` is removed, the
  message is printed and the exit status is 0.
- With a `brotli` that fails: the exit status is not 0 and no temporary file is left.

**Verify:** `sh scripts/compress-studio_test.sh && sh scripts/dev-daemon-drain_test.sh`

**Commit:** `studio: compress fonts, and use Brotli when it is installed`, with `Plan-step: 3`

## Final verification

```bash
gofmt -l web
go vet ./web/...
go test ./web/...
sh scripts/compress-studio_test.sh
sh scripts/ci/changes_test.sh
```

`TestWebIsStdlibOnly` passes unchanged.

## Integration note

The first load after this ships still downloads the changed files once. The next build
is the first that downloads less. A development machine needs the `brotli` package for
the smaller files.
