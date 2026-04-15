# plex-benchmarker

A load-testing tool that finds how many simultaneous streams your Plex Media Server can handle before quality degrades. It ramps up concurrent streams one at a time, measures delivery performance at each level, and reports the highest count that remained stable.

## How it works

For each scenario (1080p direct, 1080p transcode, 4K direct, 4K transcode), the tool:

1. Adds one simulated stream and waits for it to prove stable over a configurable **stability window** (default 30 s).
2. If stable, waits a **ramp interval** (default 10 s) then adds another stream.
3. Repeats until a stream fails to stay healthy, at which point the previous count is the result.

**Direct play** streams make HTTP range requests sized to 4 seconds of data at the file's bitrate, mimicking what a Plex client does when buffering ahead. **Transcode** streams fetch the HLS playlist and download each segment at real-time playback pace.

Health is measured by the **delivery ratio**: how many times faster than real-time the server can serve the content. A ratio of 1.0 means the server is just keeping up. A ratio of 12.0 means it is delivering content 12× faster than playback speed, leaving plenty of headroom for more streams.

---

## Quick start

```sh
# Run against a local Plex server (no auth required on most LAN setups)
./plex-benchmarker --host 192.168.1.100:32400

# Save the structured event log and a JSON summary
./plex-benchmarker --host 192.168.1.100:32400 \
  --log-file run.log \
  --output results.json
```

---

## Building

**Go toolchain** (requires Go 1.21+):

```sh
go build -o plex-benchmarker ./cmd/plex-benchmarker/
```

**mise** (recommended — also cross-compiles and builds Docker images):

```sh
mise run build          # build for current platform
mise run test           # run all tests
mise run cross          # build for linux/darwin × amd64/arm64 + windows/amd64
mise run docker         # build Docker image
```

**Docker**:

```sh
docker build -t plex-benchmarker .
docker run --rm -it plex-benchmarker --host 192.168.1.100:32400 --json
```

---

## Flags

| Flag | Default | Description |
|------|---------|-------------|
| `--host` | `localhost:32400` | Plex server address (`host:port`) |
| `--token` | _(empty)_ | Plex auth token — required for remote or managed servers |
| `--resolution` | `both` | `1080p`, `4k`, or `both` |
| `--type` | `both` | `direct`, `transcode`, or `both` |
| `--streams` | `0` | Stop after N stable streams instead of ramping to failure |
| `--stability-window` | `30s` | How long all streams must stay healthy before adding another |
| `--ramp-interval` | `10s` | Pause between adding streams once the window passes |
| `--startup-grace` | `5s` | How long to wait for a new stream's first request before penalising it |
| `--media-1080p` | _(auto)_ | Plex rating key to use for 1080p tests instead of auto-discovery |
| `--media-4k` | _(auto)_ | Plex rating key to use for 4K tests instead of auto-discovery |
| `--log-file` | _(none)_ | Write a structured NDJSON event log to this file |
| `--json` | `false` | Print a JSON summary report to stdout on exit |
| `--output` | _(none)_ | Write JSON summary to file (implies `--json`) |
| `--metrics-port` | `0` | Serve Prometheus `/metrics` on this port during the run |
| `--pushgateway` | _(none)_ | Push final metrics to a Prometheus Pushgateway at this address |

### Media auto-discovery

When no `--media-1080p` or `--media-4k` override is given, the tool queries all movie and TV libraries and picks the **longest file** that meets the resolution requirement. Longer files are preferred so the stream never loops and restarts during a scenario, which would distort timing.

### Startup grace

Large files (especially 4K direct at ~82 Mbps) require downloading ~39 MB per simulated segment. On a 1 Gbps LAN this takes roughly 300–500 ms. Transcode streams need an extra playlist fetch before the first segment. The `--startup-grace` window lets a newly-added stream's first request finish before it is evaluated for health. Set it higher on slower networks; lower if you want stricter startup-time enforcement.

---

## Live dashboard

While running, a live table is written to stderr:

```
Plex Benchmarker — 1080P direct
════════════════════════════════════════════════════════════
Stream   Status       Ratio    P50       P95       Errors
────────────────────────────────────────────────────────────
#1       ● stable     13.45    285ms     310ms     0
#2       ● stable     12.87    302ms     340ms     0
────────────────────────────────────────────────────────────
Scenario: 1080p direct  |  Max stable: 2  |  Elapsed: 1m23s
```

| Column | What it means |
|--------|---------------|
| **Stream** | Worker number, assigned in ramp-up order |
| **Status** | `stable` / `degraded` / `failed` (see below) |
| **Ratio** | Rolling 10-sample average delivery ratio |
| **P50 / P95** | Median and 95th-percentile request latency |
| **Errors** | Cumulative HTTP errors + timeouts |

---

## Understanding the numbers

### Delivery ratio

```
ratio = segment_duration / delivery_time
```

For both direct and transcode streams, a "segment" is defined as 4 seconds of content. The ratio measures how many times faster than real-time the server delivered it.

| Ratio | Interpretation |
|-------|----------------|
| > 1.0 | Server is ahead of playback — healthy headroom |
| ≈ 1.0 | Server is just keeping up — borderline |
| < 1.0 | Server is falling behind — client will buffer or stall |
| < 0.5 | Severe degradation |

A ratio of 12–14 on a direct 1080p stream (as is typical on a LAN) means the server has enormous headroom for that single stream, which is why the ramp-up can add many streams before anything degrades.

### Health states

Health is computed from a **rolling window of the last 10 delivery ratio samples**:

| State | Condition | Dashboard colour |
|-------|-----------|-----------------|
| `stable` | Rolling average ≥ 0.9 | Green |
| `degraded` | Rolling average 0.5–0.9 | Yellow |
| `failed` | Rolling average < 0.5, or any HTTP error/timeout | Red |

Once a stream enters `failed` it latches there — good deliveries afterwards do not recover it. This prevents a briefly-recovered stream from masking a real problem.

### Max stable streams

This is the highest number of **simultaneously healthy** streams the server sustained for the full stability window. It does not count the stream that triggered the failure.

---

## Output formats

### JSON summary (`--json` / `--output`)

Written once at exit:

```json
{
  "server": "192.168.1.100:32400",
  "run_at": "2026-04-13T22:00:00Z",
  "scenarios": [
    {
      "resolution": "1080p",
      "type": "direct",
      "max_stable_streams": 5,
      "streams": [
        {
          "id": 1,
          "state": "stable",
          "segments_requested": 312,
          "segments_received": 312,
          "delivery_ratio": 13.2,
          "latency_p50_ms": 285,
          "latency_p95_ms": 340,
          "http_errors": 0,
          "timeouts": 0
        }
      ]
    }
  ]
}
```

### NDJSON event log (`--log-file`)

One JSON object per line, emitted in real time. Useful for post-run analysis or piping into `jq`.

**Event types:**

| `type` | Fields | Description |
|--------|--------|-------------|
| `scenario_start` | `resolution`, `stream_type`, `title`, `bitrate_kbps`, `duration_ms` | A new scenario begins |
| `worker_added` | `worker_id`, `total_workers` | A new stream is started |
| `request` | `worker_id`, `status_code`, `latency_ms`, `delivery_ratio`, `outcome` | One segment request completed (`ok`, `http_error`, or `timeout`) |
| `health_change` | `worker_id`, `from`, `to` | A stream's health state changed |
| `scenario_end` | `reason`, `max_stable_streams`, `elapsed_ms` | Scenario finished (`stability_failure`, `max_streams`, or `interrupted`) |

Example queries with `jq`:

```sh
# Show all request latencies for worker 2
jq 'select(.type == "request" and .worker_id == 2) | .latency_ms' run.log

# Summary of max stable streams per scenario
jq 'select(.type == "scenario_end") | {resolution, stream_type, max_stable_streams}' run.log
```

### Prometheus metrics (`--metrics-port` / `--pushgateway`)

Live gauges and counters are exposed at `/metrics` during the run:

| Metric | Type | Description |
|--------|------|-------------|
| `plex_benchmark_stream_count` | gauge | Active stream count per scenario |
| `plex_benchmark_stream_status` | gauge | Health state per stream (0=stable, 1=degraded, 2=failed) |
| `plex_benchmark_delivery_ratio` | gauge | Delivery ratio per stream |
| `plex_benchmark_segment_latency_ms` | histogram | Segment latency distribution per stream |
| `plex_benchmark_http_errors_total` | counter | Cumulative HTTP errors + timeouts per stream |
| `plex_benchmark_max_stable_streams` | gauge | Max stable count reached per scenario |

---

## Tuning for your setup

**Slow results / false zeros:** Increase `--startup-grace`. This is most common on slower NICs, spinning-disk NAS, or when the Plex transcoder needs cold-start time.

**Tests end too quickly:** Increase `--stability-window`. The default 30 s is enough for most cases, but if your server shows brief latency spikes under load, a longer window avoids declaring stability prematurely.

**Runs take too long:** Decrease `--stability-window` and `--ramp-interval`. For a quick sanity check, `--stability-window 10s --ramp-interval 5s` is reasonable.

**Pinning specific media:** Use `--media-1080p` and `--media-4k` with a Plex rating key (the number in the URL when you open an item in the web UI) to force a specific file. This is useful when you want repeatable results with the same source content.
