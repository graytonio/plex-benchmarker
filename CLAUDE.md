# CLAUDE.md — plex-benchmarker

Context for AI-assisted development on this repository.

## What this project is

A Go CLI tool that load-tests a Plex Media Server by ramping up concurrent simulated streams and measuring delivery performance. The primary metric is **max stable streams** — the highest number of simultaneous streams the server can sustain with all delivery ratios healthy.

## Package layout

```
cmd/plex-benchmarker/   main.go — flag parsing, wiring, scenario loop
internal/
  plex/
    client.go           Thin HTTP wrapper; adds X-Plex-Token to every request
    discover.go         Library search + GetMediaByKey; produces MediaItem structs
    stream.go           StreamConfig, StreamType constants, URL builders
    hls.go              M3U8 playlist parsing for transcode workers
  benchmark/
    orchestrator.go     Ramp-up loop; adds workers, calls waitForStability
    worker.go           Per-stream goroutine; runDirectLoop / runTranscodeLoop
    metrics.go          StreamMetrics (thread-safe); MetricsSnapshot; health state
  logger/
    logger.go           AsyncLogger (NDJSON via buffered channel) + Nop
  reporter/
    dashboard.go        Live ANSI table written to stderr every 500 ms
    json.go             Final JSON report (WriteReport)
    prometheus.go       Gauge/counter/histogram exposure + Pushgateway push
```

## Core concepts

### Delivery ratio

```
ratio = segment_duration_seconds / delivery_time_seconds
```

Both loop types simulate 4-second segments. Ratio > 1.0 = server is ahead of real-time. Health thresholds (rolling 10-sample average):

- **stable**: avg ≥ 0.9
- **degraded**: avg 0.5–0.9
- **failed**: avg < 0.5 OR any HTTP error/timeout (latches — does not recover)

### Stability check (`anyUnhealthy`)

`waitForStability` ticks every 500 ms. On each tick, `anyUnhealthy` returns true if any snapshot has:
- `State != HealthStable`, **or**
- `SegmentsRequested == 0` AND `time.Since(StartedAt) >= StartupGrace`

The `StartupGrace` condition is important: without it, any worker whose first request takes ≥ 500 ms is falsely declared unstable. This is common for large 4K chunks (~39 MB) and transcode workers that must fetch the HLS playlist before any segment. The default grace period is 5 s.

`StartedAt` is set in `NewStreamMetrics()` and carried through `MetricsSnapshot` (tagged `json:"-"` so it never appears in output).

### Direct play loop (`runDirectLoop`)

- Chunk size = `bitrate_kbps * 1000 / 8 * 4` bytes (4 s at file bitrate)
- Issues HTTP range requests against the raw file URL
- After each chunk downloads, waits `4s - deliveryTime` to simulate real playback pace
- Loops back to byte 0 when it reaches end of file

### Transcode loop (`runTranscodeLoop`)

- Fetches M3U8 playlist first, then iterates segments
- `ratio = targetDuration / deliveryTime` per segment
- Waits `targetDuration - deliveryTime` after each segment to simulate real-time pace
- Sends DELETE to `/video/:/transcode/universal/stop?session={id}&X-Plex-Client-Identifier={clientID}` on Stop()

## Important implementation details

### AsyncLogger must be flushed before file close

`AsyncLogger.Close()` drains the channel; the file's `Close()` must happen after. In `main.go` these are coupled in `closeLog`. Do not reorder or split them — events logged during `RunScenario` are buffered and will be lost if the file closes first.

### `waitForStability` deadline vs tick

The deadline fires after `StabilityWindow` and returns `true` unconditionally — by then the tick has been checking health every 500 ms throughout the window. The `StartupGrace` duration should always be shorter than `StabilityWindow`; if it is longer, a worker could reach the deadline with 0 requests and incorrectly pass.

### Worker context is independent of scenario context

`NewWorker` creates its own `context.WithCancel`. Workers are stopped via `w.Stop()` in `defer` inside `RunScenario`. The scenario context cancellation (SIGINT) sets `reason = "interrupted"`, not `"stability_failure"`.

### Media selection

`FindMedia` picks the longest-duration file meeting the resolution requirement. Longer files prevent the direct-play loop from looping back to byte 0 mid-scenario (which would alter timing). When you need reproducible runs, pin files with `--media-1080p` / `--media-4k` using the Plex rating key.

## Build and test

```sh
mise run build   # go build -trimpath -ldflags='-s -w' -o plex-benchmarker
mise run test    # go test ./... -timeout 60s
mise run lint    # go vet ./...
mise run cross   # produces dist/ binaries for linux/darwin/windows
```

Tests use `httptest.Server` with a fast in-process HLS server (4-byte segments, 100 ms target duration). They set short `StabilityWindow` and `RampInterval` values so they run in under 5 s total. The `StartupGrace` field defaults to 0 in test configs (zero means immediate penalty for no requests), which is fine because the in-process server responds in microseconds.

## Prometheus metrics

Labels: `scenario` = `"1080p_direct"` etc., `stream_id` = stream number as string.

`httpErrors` is a monotonic counter — `Update` adds only the positive delta since the last call to avoid double-counting.

## Known constraints / things to watch

- The Plex `--token` flag is wired through but not yet used in URL construction (reserved for remote/managed server support).
- `findMedia` picks the first `Media[0]` element. Servers with multiple media versions of the same item (e.g. 1080p + 4K versions of the same movie in one library entry) will only benchmark the first one.
- `deliveryRatios` rolling window is 10 samples. Changing this constant affects how quickly health state reacts to degradation — smaller = more reactive but noisier.
