# Plex Benchmarker — Design Spec

**Date:** 2026-04-13
**Status:** Approved

## Overview

A CLI tool that benchmarks a Plex Media Server by measuring how many simultaneous direct-play and transcoded streams it can sustain at 1080p and 4K. Distributed as a standalone binary and Docker image.

---

## Architecture

Five focused packages, each with one clear job:

```
plex-benchmarker/
├── cmd/
│   └── plex-benchmarker/
│       └── main.go           # CLI entry point, flag parsing, scenario orchestration
├── internal/
│   ├── plex/
│   │   ├── client.go         # HTTP client wrapper for Plex API
│   │   ├── discover.go       # Media discovery (library walk + resolution filter)
│   │   └── stream.go         # Stream URL construction (direct / transcode)
│   ├── benchmark/
│   │   ├── orchestrator.go   # Ramp-up loop, stability decisions
│   │   ├── worker.go         # Per-stream goroutine (HLS segment fetching)
│   │   └── metrics.go        # Health state, per-stream metric collection
│   └── reporter/
│       ├── dashboard.go      # Live ANSI terminal dashboard
│       ├── json.go           # JSON report writer
│       └── prometheus.go     # /metrics endpoint + Pushgateway push
├── Dockerfile
├── go.mod
└── go.sum
```

**Data flow:** CLI → discovers media via Plex client → Orchestrator launches worker goroutines → Reporter reads metrics channel and renders live dashboard → on completion, Reporter writes JSON and/or pushes Prometheus metrics.

---

## CLI Interface

```
plex-benchmarker [flags]

# Run full suite (all 4 scenarios) — simplest usage
plex-benchmarker --host 192.168.1.100:32400

# Target a single scenario
plex-benchmarker --host 192.168.1.100:32400 --resolution 4k --type transcode

# Stop once 4 streams are stable
plex-benchmarker --host 192.168.1.100:32400 --streams 4

# With Prometheus export
plex-benchmarker --host 192.168.1.100:32400 --metrics-port 9090 --pushgateway localhost:9091
```

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--host` | `localhost:32400` | Plex server address |
| `--token` | — | Auth token (reserved for future use) |
| `--resolution` | `both` | `1080p` \| `4k` \| `both` |
| `--type` | `both` | `direct` \| `transcode` \| `both` |
| `--streams N` | — | Stop once N streams are stable (optional cap) |
| `--ramp-interval` | `10s` | Delay between adding streams |
| `--stability-window` | `30s` | How long a stream must be healthy to count as stable |
| `--media-1080p` | — | Plex rating key override for 1080p test media |
| `--media-4k` | — | Plex rating key override for 4K test media |
| `--json` | false | Print JSON report to stdout on exit |
| `--output <file>` | — | Write JSON report to file on exit (implies `--json`) |
| `--metrics-port` | — | Expose Prometheus `/metrics` on this port during test |
| `--pushgateway` | — | Push final summary metrics to this Pushgateway address |

### Scenario execution order

When `--resolution both` and `--type both` (the default), scenarios run sequentially:

1. 1080p direct play
2. 1080p transcode
3. 4K direct play
4. 4K transcode

---

## Core Algorithm

### Ramp-up loop (runs once per scenario)

1. **Discover media** — query Plex library for the longest item at the target resolution. Use `--media-1080p` / `--media-4k` override if provided.
2. **Launch stream #N** — spawn a worker goroutine with a unique Plex session ID.
3. **Wait for stability window** (default 30s) — observe all running streams.
   - All streams healthy for the full window → add the next stream (go to step 2).
   - `--streams N` set and N streams are stable → scenario complete, record result.
4. **Detect limit** — if any stream enters DEGRADED or FAILED during the stability window → record max stable count as N−1, stop scenario.

### Stream health states

| State | Criteria |
|-------|----------|
| **STABLE** | No HTTP errors; segment delivery ratio ≥ 0.9 |
| **DEGRADED** | No HTTP errors; delivery ratio 0.5–0.9 (falling behind real-time) |
| **FAILED** | HTTP errors or timeouts; delivery ratio < 0.5; or session dropped by Plex |

**Delivery ratio** = segment duration / actual delivery time. A ratio ≥ 1.0 means the segment arrived faster than it plays; < 1.0 means falling behind.

### Per-stream metrics

| Metric | Description |
|--------|-------------|
| `segments_requested` | Total HLS segments requested |
| `segments_received` | Segments successfully downloaded |
| `delivery_ratio` | Rolling average of segment_duration / delivery_time |
| `latency_p50` | Median segment request latency |
| `latency_p95` | 95th percentile segment request latency |
| `http_errors` | Count of non-2xx responses |
| `timeouts` | Count of requests that exceeded deadline |

---

## Plex API Interaction

### Media discovery

```
GET /library/sections
  → filter to movie/show libraries

GET /library/sections/{id}/all?type=1
  → filter items by video stream resolution (width ≥ 1920 for 1080p, ≥ 3840 for 4K)
  → select the longest item by duration (maximises content available before looping)
  → return both the rating key (for transcode requests) and part ID (for direct play requests)
```

Override: if `--media-1080p` / `--media-4k` is provided, skip discovery and use that rating key directly (the part ID is resolved from the item metadata).

### Direct play

```
GET /library/parts/{partId}/file
Range: bytes=0-
```

Plex serves raw file bytes. No transcoding. Tests disk I/O and network throughput. The worker reads chunks and discards them.

### Transcode

```
GET /video/:/transcode/universal/start.m3u8
  ?directPlay=0
  &directStream=0
  &videoResolution=1920x1080   (or 3840x2160 for 4K)
  &videoQuality=100
  &protocol=hls
  &X-Plex-Session-Identifier={uuid}
  &X-Plex-Client-Identifier={uuid}
```

Returns an HLS playlist. The worker fetches segment URLs from the playlist and requests each segment at real-time pace (one segment per segment-duration interval).

### Session management

- Each worker generates a unique UUID pair for `X-Plex-Session-Identifier` and `X-Plex-Client-Identifier`. Plex treats each as a separate client, creating distinct sessions visible in the Plex dashboard.
- **Transcode cleanup on exit:** each transcode worker sends `DELETE /video/:/transcode/universal/session?session={id}` to tear down its transcode session. If the DELETE fails, it is logged and ignored — the process exits regardless.
- **Direct play cleanup on exit:** direct play workers simply close the HTTP connection. No server-side session teardown is required.
- **Signal handling:** the tool catches `SIGINT` and `SIGTERM` and runs full cleanup before exiting. Ctrl+C will not leave orphaned transcode processes on the Plex server.

---

## Output

### Live terminal dashboard

Rendered with ANSI escape codes, refreshed every 500ms during the test.

```
Plex Benchmarker — 4K Transcode
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
Stream  Status      Seg/s   P50      P95      Errors
──────────────────────────────────────────────────
#1      ● stable    1.02    210ms    280ms    0
#2      ● stable    0.98    240ms    310ms    0
#3      ● degraded  0.41    890ms    1400ms   0
──────────────────────────────────────────────────
Scenario: 4K transcode  |  Max stable so far: 2  |  Elapsed: 1m42s
```

### JSON report

Written to stdout (`--json`) or a file (`--output <path>`) on completion. Contains per-scenario results and per-stream metrics for all streams tested.

```json
{
  "server": "192.168.1.100:32400",
  "run_at": "2026-04-13T14:00:00Z",
  "scenarios": [
    {
      "resolution": "1080p",
      "type": "direct",
      "max_stable_streams": 12,
      "streams": [...]
    },
    {
      "resolution": "4k",
      "type": "transcode",
      "max_stable_streams": 2,
      "streams": [...]
    }
  ]
}
```

### Prometheus metrics

**Live endpoint** (`--metrics-port <port>`): exposes `/metrics` in Prometheus text format during the test run. Useful for live Grafana dashboards.

**Pushgateway** (`--pushgateway <addr>`): pushes a final summary on test completion so results persist after the process exits. Designed for job-based metrics per the Prometheus Pushgateway pattern.

Key metric names:

| Metric | Type | Description |
|--------|------|-------------|
| `plex_benchmark_stream_count` | gauge | Current number of active streams |
| `plex_benchmark_stream_status` | gauge | Health state per stream (0=stable, 1=degraded, 2=failed) |
| `plex_benchmark_delivery_ratio` | gauge | Segment delivery ratio per stream |
| `plex_benchmark_segment_latency_ms` | histogram | Segment request latency per stream |
| `plex_benchmark_http_errors_total` | counter | HTTP errors per stream |
| `plex_benchmark_max_stable_streams` | gauge | Max stable streams reached (pushed to gateway on exit) |

---

## Distribution

- **Binary:** built with `go build`, cross-compiled for linux/amd64, linux/arm64, darwin/amd64, darwin/arm64, windows/amd64.
- **Docker:** base image to be decided after development. `FROM scratch` (statically linked, minimal) is the ideal target, but `FROM alpine` may be needed depending on runtime dependencies. This is an open question to revisit once the codebase is built.

---

## Out of scope (v1)

- Plex authentication / remote server access (flag reserved, not implemented)
- Mixed-workload mode (concurrent scenarios)
- Audio-only stream benchmarking
- Hardware transcoding detection
