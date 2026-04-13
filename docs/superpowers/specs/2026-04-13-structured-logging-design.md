# Structured Run Logging Design

## Goal

Add per-run structured logging so operators can replay exactly what happened after a benchmark: when workers were added, when streams degraded, and the outcome of every individual segment or direct-play request.

## Architecture

A new `internal/logger` package defines a `Logger` interface and two implementations: `Nop` (discards everything) and `AsyncLogger` (non-blocking channel-backed NDJSON writer). `Orchestrator` and `Worker` both accept a `Logger` at construction time. `main` wires the right implementation based on flags.

Output is NDJSON — one JSON object per line. When written to stdout in JSON mode, log events stream out first; the final `reporter.WriteReport` object lands at the end. The complete stdout is valid NDJSON throughout.

## Event Schema

Every event is a flat JSON object. Fields not relevant to a given type are omitted (`omitempty`).

```json
{"time":"2026-04-13T10:00:00.000Z","type":"scenario_start","resolution":"1080p","stream_type":"transcode","title":"Inception","bitrate_kbps":8000,"duration_ms":7200000}
{"time":"2026-04-13T10:00:00.012Z","type":"worker_added","worker_id":1,"total_workers":1}
{"time":"2026-04-13T10:00:02.345Z","type":"request","worker_id":1,"status_code":200,"latency_ms":143,"delivery_ratio":2.1,"outcome":"ok"}
{"time":"2026-04-13T10:00:05.100Z","type":"health_change","worker_id":1,"from":"stable","to":"degraded"}
{"time":"2026-04-13T10:00:35.000Z","type":"scenario_end","reason":"stability_failure","max_stable_streams":2,"elapsed_ms":35000}
```

### Event types

| type | Logged by | Key fields |
|------|-----------|------------|
| `scenario_start` | Orchestrator | `resolution`, `stream_type`, `title`, `bitrate_kbps`, `duration_ms` |
| `worker_added` | Orchestrator | `worker_id`, `total_workers` |
| `request` | Worker | `worker_id`, `status_code`, `latency_ms`, `delivery_ratio`, `outcome` |
| `health_change` | Orchestrator | `worker_id`, `from`, `to` |
| `scenario_end` | Orchestrator | `reason`, `max_stable_streams`, `elapsed_ms` |

**`outcome` values for `request`:** `ok`, `http_error`, `timeout`, `canceled`

**`reason` values for `scenario_end`:** `stability_failure`, `max_streams`, `interrupted`

**`health_change` `from`/`to` values:** `stable`, `degraded`, `failed`

Segment URLs are intentionally excluded from `request` events — they are long, repetitive, and not needed for post-run diagnosis.

## `internal/logger` Package

```
internal/logger/
  logger.go   — Event struct, Logger interface, Nop, AsyncLogger
```

### `Event` struct

```go
type Event struct {
    Time          time.Time `json:"time"`
    Type          string    `json:"type"`

    // scenario_start
    Resolution    string `json:"resolution,omitempty"`
    StreamType    string `json:"stream_type,omitempty"`
    Title         string `json:"title,omitempty"`
    BitrateKbps   int    `json:"bitrate_kbps,omitempty"`
    DurationMs    int    `json:"duration_ms,omitempty"`

    // worker_added / request / health_change
    WorkerID      int    `json:"worker_id,omitempty"`
    TotalWorkers  int    `json:"total_workers,omitempty"`

    // request
    StatusCode    int     `json:"status_code,omitempty"`
    LatencyMs     int64   `json:"latency_ms,omitempty"`
    DeliveryRatio float64 `json:"delivery_ratio,omitempty"`
    Outcome       string  `json:"outcome,omitempty"`

    // health_change
    From          string `json:"from,omitempty"`
    To            string `json:"to,omitempty"`

    // scenario_end
    Reason            string `json:"reason,omitempty"`
    // Pointer so that zero stable streams serializes as 0, not omitted.
    MaxStableStreams   *int   `json:"max_stable_streams,omitempty"`
    ElapsedMs         int64  `json:"elapsed_ms,omitempty"`
}
```

### `Logger` interface

```go
type Logger interface {
    Log(Event)
}
```

### `Nop`

```go
type Nop struct{}
func (Nop) Log(Event) {}
```

### `AsyncLogger`

```go
type AsyncLogger struct {
    ch   chan Event
    done chan struct{}
}

func NewAsyncLogger(w io.Writer, bufSize int) *AsyncLogger
func (l *AsyncLogger) Log(e Event)   // non-blocking send; drops if channel full
func (l *AsyncLogger) Close()        // closes ch, waits for drain goroutine to finish
```

- Buffer size: 1000 events
- Single drain goroutine owns the `json.Encoder` — no mutex required
- `Log` uses a non-blocking `select`/`default` so workers never stall on I/O
- `Close` must be called before `reporter.WriteReport` in `main` to flush buffered events before the final report object

## Changes to Existing Code

### `internal/benchmark/worker.go`

`NewWorker` gains a `log logger.Logger` parameter. Workers call `log.Log(...)` after each segment or direct-play chunk completes, recording `status_code`, `latency_ms`, `delivery_ratio`, and `outcome`.

`outcome` is derived from:
- `context.Canceled` → `"canceled"` (no log; worker exits silently)
- `context.DeadlineExceeded` → `"timeout"`
- non-2xx status → `"http_error"`
- success → `"ok"`

`canceled` requests are not logged (they are normal shutdown, not failures).

### `internal/benchmark/orchestrator.go`

`NewOrchestrator` gains a `log logger.Logger` parameter.

The orchestrator logs:
- `scenario_start` at the top of `RunScenario`
- `worker_added` each time a new worker is launched
- `health_change` in `waitForStability` tick loop, by tracking `lastState map[int]HealthState` and comparing to each snapshot
- `scenario_end` before returning from `RunScenario`, with the appropriate reason

### `cmd/plex-benchmarker/main.go`

New flag: `--log-file <path>`

Logger construction:
```
if --log-file given         → open file, NewAsyncLogger(file, 1000)
else if --json or --output  → NewAsyncLogger(os.Stdout, 1000)
else                        → logger.Nop{}
```

`logger.Close()` (if AsyncLogger) is called after all scenarios complete and before `reporter.WriteReport`.

## Testing

- `internal/logger`: unit tests for `AsyncLogger` — verify events appear in output, verify `Close` flushes, verify non-blocking under full buffer
- `internal/benchmark/worker_test.go`: extend existing httptest-based tests to pass a capturing logger and assert `request` events are emitted with correct fields
- `internal/benchmark/orchestrator_test.go`: extend existing tests to assert `scenario_start`, `worker_added`, and `scenario_end` events are emitted
- No test for `health_change` in unit tests — requires a worker that degrades mid-run; covered implicitly by the orchestrator integration test
