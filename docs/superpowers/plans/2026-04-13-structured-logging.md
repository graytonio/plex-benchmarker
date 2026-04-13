# Structured Run Logging Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add per-run NDJSON structured logging that captures every segment request outcome and all orchestrator-level events so operators can diagnose failures after a run.

**Architecture:** A new `internal/logger` package provides a `Logger` interface, a `Nop` discard implementation, and an `AsyncLogger` that drains events to an `io.Writer` via a buffered channel — workers never block on I/O. `Worker` and `Orchestrator` accept a `Logger` at construction. `main` wires the right implementation based on `--log-file` / JSON mode flags.

**Tech Stack:** Go standard library only (`encoding/json`, `sync`, `io`). No new external dependencies.

---

## Context for implementer

This is the `github.com/graytonw/plex-benchmarker` Go module. Key existing files:

- `internal/benchmark/worker.go` — `Worker` struct, `NewWorker(id int, client *plex.Client, cfg plex.StreamConfig) *Worker`
- `internal/benchmark/orchestrator.go` — `Orchestrator` struct, `NewOrchestrator(client *plex.Client, cfg OrchestratorConfig) *Orchestrator`
- `cmd/plex-benchmarker/main.go` — CLI entry point, flag parsing, reporter wiring
- `internal/benchmark/metrics.go` — `HealthState` with `.String()` returning `"stable"`, `"degraded"`, `"failed"`

Run tests with: `go test ./... -timeout 60s`

---

### Task 1: `internal/logger` package

**Files:**
- Create: `internal/logger/logger.go`
- Create: `internal/logger/logger_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/logger/logger_test.go
package logger_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/logger"
)

func TestAsyncLogger_WritesEvents(t *testing.T) {
	var buf bytes.Buffer
	l := logger.NewAsyncLogger(&buf, 10)
	l.Log(logger.Event{Time: time.Now(), Type: "scenario_start", Resolution: "1080p"})
	l.Close()

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d:\n%s", len(lines), buf.String())
	}
	var e logger.Event
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if e.Type != "scenario_start" {
		t.Errorf("expected type scenario_start, got %s", e.Type)
	}
	if e.Resolution != "1080p" {
		t.Errorf("expected resolution 1080p, got %s", e.Resolution)
	}
}

func TestAsyncLogger_Close_FlushesAllBuffered(t *testing.T) {
	var buf bytes.Buffer
	l := logger.NewAsyncLogger(&buf, 100)
	for i := 0; i < 5; i++ {
		l.Log(logger.Event{Time: time.Now(), Type: "worker_added", WorkerID: i + 1})
	}
	l.Close()

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 5 {
		t.Errorf("expected 5 lines, got %d", len(lines))
	}
}

func TestAsyncLogger_NonBlocking_FullBuffer(t *testing.T) {
	var buf bytes.Buffer
	l := logger.NewAsyncLogger(&buf, 2) // tiny buffer
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			l.Log(logger.Event{Time: time.Now(), Type: "request"})
		}
		close(done)
	}()
	select {
	case <-done:
		// good — Log never blocked
	case <-time.After(time.Second):
		t.Fatal("Log blocked on full channel")
	}
	l.Close()
}

func TestNop_DoesNotPanic(t *testing.T) {
	var n logger.Nop
	n.Log(logger.Event{Type: "scenario_start"}) // must not panic
}

func TestAsyncLogger_MaxStableStreams_ZeroSerializes(t *testing.T) {
	var buf bytes.Buffer
	l := logger.NewAsyncLogger(&buf, 10)
	zero := 0
	l.Log(logger.Event{Time: time.Now(), Type: "scenario_end", MaxStableStreams: &zero})
	l.Close()

	var out map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &out); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	v, ok := out["max_stable_streams"]
	if !ok {
		t.Fatal("max_stable_streams must be present even when 0")
	}
	if v.(float64) != 0 {
		t.Errorf("expected 0, got %v", v)
	}
}
```

- [ ] **Step 2: Run tests to confirm they fail**

```
go test ./internal/logger/... -v
```

Expected: compile error `cannot find package "...internal/logger"`

- [ ] **Step 3: Implement `internal/logger/logger.go`**

```go
package logger

import (
	"encoding/json"
	"io"
	"time"
)

// Event is a structured log entry. Fields irrelevant to the event type are
// zero-valued and omitted from JSON output via omitempty.
type Event struct {
	Time time.Time `json:"time"`
	Type string    `json:"type"`

	// scenario_start
	Resolution  string `json:"resolution,omitempty"`
	StreamType  string `json:"stream_type,omitempty"`
	Title       string `json:"title,omitempty"`
	BitrateKbps int    `json:"bitrate_kbps,omitempty"`
	DurationMs  int    `json:"duration_ms,omitempty"`

	// worker_added / request / health_change
	WorkerID     int `json:"worker_id,omitempty"`
	TotalWorkers int `json:"total_workers,omitempty"`

	// request
	StatusCode    int     `json:"status_code,omitempty"`
	LatencyMs     int64   `json:"latency_ms,omitempty"`
	DeliveryRatio float64 `json:"delivery_ratio,omitempty"`
	Outcome       string  `json:"outcome,omitempty"`

	// health_change
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`

	// scenario_end
	Reason string `json:"reason,omitempty"`
	// Pointer so that zero stable streams serializes as 0, not omitted.
	MaxStableStreams *int  `json:"max_stable_streams,omitempty"`
	ElapsedMs        int64 `json:"elapsed_ms,omitempty"`
}

// Logger is the single seam for all structured log output.
type Logger interface {
	Log(Event)
}

// Nop silently discards all events. Used when no log output is configured.
type Nop struct{}

func (Nop) Log(Event) {}

// AsyncLogger writes NDJSON events to an io.Writer via a buffered channel.
// Log is non-blocking: events are dropped if the channel is full.
// Call Close to flush all buffered events before program exit.
type AsyncLogger struct {
	ch   chan Event
	done chan struct{}
}

// NewAsyncLogger creates an AsyncLogger writing to w with the given channel buffer size.
// It starts the drain goroutine immediately.
func NewAsyncLogger(w io.Writer, bufSize int) *AsyncLogger {
	l := &AsyncLogger{
		ch:   make(chan Event, bufSize),
		done: make(chan struct{}),
	}
	go l.drain(w)
	return l
}

// Log sends e to the drain goroutine without blocking. Drops the event if the
// channel is full rather than stalling the caller.
func (l *AsyncLogger) Log(e Event) {
	select {
	case l.ch <- e:
	default:
		// channel full — drop rather than block the worker
	}
}

// Close flushes all buffered events and waits for the drain goroutine to exit.
// Must be called before program exit to avoid losing buffered events.
func (l *AsyncLogger) Close() {
	close(l.ch)
	<-l.done
}

func (l *AsyncLogger) drain(w io.Writer) {
	defer close(l.done)
	enc := json.NewEncoder(w)
	for e := range l.ch {
		enc.Encode(e) //nolint:errcheck
	}
}
```

- [ ] **Step 4: Run tests to confirm they pass**

```
go test ./internal/logger/... -v
```

Expected: all 5 tests PASS

- [ ] **Step 5: Commit**

```bash
git add internal/logger/logger.go internal/logger/logger_test.go
git commit -m "feat: add internal/logger package with AsyncLogger and Nop"
```

---

### Task 2: Wire Logger into Worker

**Files:**
- Modify: `internal/benchmark/worker.go`
- Modify: `internal/benchmark/worker_test.go`

- [ ] **Step 1: Write the new capturing-logger test**

Add this to `internal/benchmark/worker_test.go` after the existing imports block. First add the new import and helper type, then the new test.

New imports needed (add to the existing import block):
```go
"sync"
"github.com/graytonw/plex-benchmarker/internal/logger"
```

Add this helper type and test at the bottom of `internal/benchmark/worker_test.go`:

```go
// capLog captures log events for test assertions.
type capLog struct {
	mu     sync.Mutex
	events []logger.Event
}

func (c *capLog) Log(e logger.Event) {
	c.mu.Lock()
	c.events = append(c.events, e)
	c.mu.Unlock()
}

func (c *capLog) ofType(typ string) []logger.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []logger.Event
	for _, e := range c.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestWorker_Transcode_LogsRequestEvents(t *testing.T) {
	srv := buildTranscodeServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "1", Width: 1920},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess-log-test",
		ClientID:  "client-log-test",
	}

	cl := &capLog{}
	w := benchmark.NewWorker(1, client, cfg, cl)
	w.Start()
	time.Sleep(500 * time.Millisecond)
	w.Stop()

	events := cl.ofType("request")
	if len(events) == 0 {
		t.Fatal("expected at least one request log event")
	}
	for _, e := range events {
		if e.WorkerID != 1 {
			t.Errorf("expected worker_id 1, got %d", e.WorkerID)
		}
		if e.Outcome == "" {
			t.Error("outcome must not be empty")
		}
	}
	// Successful segments must have latency and delivery_ratio set.
	var okCount int
	for _, e := range events {
		if e.Outcome == "ok" {
			okCount++
			if e.LatencyMs <= 0 {
				t.Error("ok event must have latency_ms > 0")
			}
			if e.DeliveryRatio <= 0 {
				t.Error("ok event must have delivery_ratio > 0")
			}
		}
	}
	if okCount == 0 {
		t.Error("expected at least one ok request event")
	}
}
```

- [ ] **Step 2: Update the two existing tests to pass `logger.Nop{}`**

In `TestWorker_Transcode_RecordsDeliveries` change:
```go
w := benchmark.NewWorker(1, client, cfg)
```
to:
```go
w := benchmark.NewWorker(1, client, cfg, logger.Nop{})
```

In `TestWorker_DirectPlay_RecordsDeliveries` change:
```go
w := benchmark.NewWorker(2, client, cfg)
```
to:
```go
w := benchmark.NewWorker(2, client, cfg, logger.Nop{})
```

- [ ] **Step 3: Run tests to confirm they fail**

```
go test ./internal/benchmark/... -v -run TestWorker
```

Expected: compile error — `NewWorker` called with wrong number of arguments

- [ ] **Step 4: Update `internal/benchmark/worker.go`**

Add the import for logger at the top of the import block:
```go
"github.com/graytonw/plex-benchmarker/internal/logger"
```

Add `log logger.Logger` to the `Worker` struct (after the `done` field):
```go
type Worker struct {
	ID      int
	Metrics *StreamMetrics
	client  *plex.Client
	cfg     plex.StreamConfig
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	log     logger.Logger
}
```

Update `NewWorker` signature and body:
```go
func NewWorker(id int, client *plex.Client, cfg plex.StreamConfig, log logger.Logger) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	return &Worker{
		ID:      id,
		Metrics: NewStreamMetrics(),
		client:  client,
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
		log:     log,
	}
}
```

Replace the segment-request block in `runTranscodeLoop` (from `start := time.Now()` through `w.Metrics.RecordDelivery(ratio, deliveryTime)` and the wait block stays unchanged) with:

```go
		start := time.Now()
		segResp, err := w.client.Do(segReq)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			isTimeout := errors.Is(err, context.DeadlineExceeded)
			w.Metrics.RecordError(isTimeout)
			outcome := "http_error"
			if isTimeout {
				outcome = "timeout"
			}
			w.log.Log(logger.Event{
				Time:     time.Now(),
				Type:     "request",
				WorkerID: w.ID,
				Outcome:  outcome,
			})
			continue
		}

		if segResp.StatusCode != http.StatusOK {
			segResp.Body.Close()
			w.Metrics.RecordError(false)
			w.log.Log(logger.Event{
				Time:       time.Now(),
				Type:       "request",
				WorkerID:   w.ID,
				StatusCode: segResp.StatusCode,
				Outcome:    "http_error",
			})
			continue
		}

		io.Copy(io.Discard, segResp.Body)
		segResp.Body.Close()

		deliveryTime := time.Since(start)
		ratio := playlist.TargetDuration.Seconds() / deliveryTime.Seconds()
		w.Metrics.RecordDelivery(ratio, deliveryTime)
		w.log.Log(logger.Event{
			Time:          time.Now(),
			Type:          "request",
			WorkerID:      w.ID,
			StatusCode:    http.StatusOK,
			LatencyMs:     deliveryTime.Milliseconds(),
			DeliveryRatio: ratio,
			Outcome:       "ok",
		})
```

Replace the range-request block in `runDirectLoop` (from `start := time.Now()` through `w.Metrics.RecordDelivery(ratio, deliveryTime)`) with:

```go
		start := time.Now()
		resp, err := w.client.Do(req)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			isTimeout := errors.Is(err, context.DeadlineExceeded)
			w.Metrics.RecordError(isTimeout)
			outcome := "http_error"
			if isTimeout {
				outcome = "timeout"
			}
			w.log.Log(logger.Event{
				Time:     time.Now(),
				Type:     "request",
				WorkerID: w.ID,
				Outcome:  outcome,
			})
			continue
		}

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close()
			w.Metrics.RecordError(false)
			w.log.Log(logger.Event{
				Time:       time.Now(),
				Type:       "request",
				WorkerID:   w.ID,
				StatusCode: resp.StatusCode,
				Outcome:    "http_error",
			})
			continue
		}

		n, _ := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		deliveryTime := time.Since(start)

		ratio := segmentDuration.Seconds() / deliveryTime.Seconds()
		w.Metrics.RecordDelivery(ratio, deliveryTime)
		w.log.Log(logger.Event{
			Time:          time.Now(),
			Type:          "request",
			WorkerID:      w.ID,
			StatusCode:    resp.StatusCode,
			LatencyMs:     deliveryTime.Milliseconds(),
			DeliveryRatio: ratio,
			Outcome:       "ok",
		})

		offset += n
```

- [ ] **Step 5: Run tests to confirm they pass**

```
go test ./internal/benchmark/... -v -run TestWorker
```

Expected: all 3 worker tests PASS

- [ ] **Step 6: Commit**

```bash
git add internal/benchmark/worker.go internal/benchmark/worker_test.go
git commit -m "feat: wire Logger into Worker, emit request events"
```

---

### Task 3: Wire Logger into Orchestrator

**Files:**
- Modify: `internal/benchmark/orchestrator.go`
- Modify: `internal/benchmark/orchestrator_test.go`

- [ ] **Step 1: Write the new log-assertions test**

Add the following to `internal/benchmark/orchestrator_test.go`. New imports needed (add to the existing import block):
```go
"sync"
"github.com/graytonw/plex-benchmarker/internal/logger"
```

Add this helper type and test at the bottom of the file:

```go
// orchCapLog captures events for orchestrator test assertions.
type orchCapLog struct {
	mu     sync.Mutex
	events []logger.Event
}

func (c *orchCapLog) Log(e logger.Event) {
	c.mu.Lock()
	c.events = append(c.events, e)
	c.mu.Unlock()
}

func (c *orchCapLog) ofType(typ string) []logger.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []logger.Event
	for _, e := range c.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestOrchestrator_LogsScenarioEvents(t *testing.T) {
	srv := fastTranscodeServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	item := &plex.MediaItem{RatingKey: "1", Width: 1920, Bitrate: 8000, Duration: 3600000, Title: "Test Film"}

	cl := &orchCapLog{}
	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    50 * time.Millisecond,
		StabilityWindow: 200 * time.Millisecond,
		MaxStreams:       2,
	}, cl)

	orch.RunScenario(context.Background(), item, plex.StreamTypeTranscode)

	// scenario_start
	starts := cl.ofType("scenario_start")
	if len(starts) != 1 {
		t.Fatalf("expected 1 scenario_start, got %d", len(starts))
	}
	if starts[0].Resolution != "1080p" {
		t.Errorf("expected resolution 1080p, got %s", starts[0].Resolution)
	}
	if starts[0].Title != "Test Film" {
		t.Errorf("expected title Test Film, got %s", starts[0].Title)
	}

	// worker_added (2 workers for MaxStreams=2)
	added := cl.ofType("worker_added")
	if len(added) < 2 {
		t.Errorf("expected at least 2 worker_added events, got %d", len(added))
	}
	if added[0].WorkerID != 1 || added[0].TotalWorkers != 1 {
		t.Errorf("first worker_added: got worker_id=%d total=%d", added[0].WorkerID, added[0].TotalWorkers)
	}

	// scenario_end
	ends := cl.ofType("scenario_end")
	if len(ends) != 1 {
		t.Fatalf("expected 1 scenario_end, got %d", len(ends))
	}
	if ends[0].Reason != "max_streams" {
		t.Errorf("expected reason max_streams, got %s", ends[0].Reason)
	}
	if ends[0].MaxStableStreams == nil || *ends[0].MaxStableStreams != 2 {
		t.Errorf("expected max_stable_streams=2, got %v", ends[0].MaxStableStreams)
	}
	if ends[0].ElapsedMs <= 0 {
		t.Error("expected elapsed_ms > 0")
	}
}
```

- [ ] **Step 2: Update the two existing tests to pass `logger.Nop{}`**

In `TestOrchestrator_ReachesMaxStreams` change:
```go
orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
    RampInterval:    50 * time.Millisecond,
    StabilityWindow: 300 * time.Millisecond,
    MaxStreams:       2,
})
```
to:
```go
orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
    RampInterval:    50 * time.Millisecond,
    StabilityWindow: 300 * time.Millisecond,
    MaxStreams:       2,
}, logger.Nop{})
```

In `TestOrchestrator_OnUpdate_Called` change:
```go
orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
    RampInterval:    50 * time.Millisecond,
    StabilityWindow: 200 * time.Millisecond,
    MaxStreams:       1,
})
```
to:
```go
orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
    RampInterval:    50 * time.Millisecond,
    StabilityWindow: 200 * time.Millisecond,
    MaxStreams:       1,
}, logger.Nop{})
```

- [ ] **Step 3: Run tests to confirm they fail**

```
go test ./internal/benchmark/... -v -run TestOrchestrator
```

Expected: compile error — `NewOrchestrator` called with wrong number of arguments

- [ ] **Step 4: Update `internal/benchmark/orchestrator.go`**

Add import:
```go
"github.com/graytonw/plex-benchmarker/internal/logger"
```

Add `log logger.Logger` field to `Orchestrator`:
```go
type Orchestrator struct {
	client *plex.Client
	cfg    OrchestratorConfig
	log    logger.Logger
	// OnUpdate is called every ~500ms with the current snapshots and max stable count.
	// Optional — leave nil to skip live updates.
	OnUpdate func(resolution, streamType string, snapshots []MetricsSnapshot, maxStable int)
}
```

Update `NewOrchestrator`:
```go
func NewOrchestrator(client *plex.Client, cfg OrchestratorConfig, log logger.Logger) *Orchestrator {
	return &Orchestrator{client: client, cfg: cfg, log: log}
}
```

Replace `RunScenario` entirely with:
```go
func (o *Orchestrator) RunScenario(ctx context.Context, item *plex.MediaItem, streamType plex.StreamType) ScenarioResult {
	startTime := time.Now()
	resolution := "1080p"
	if item.Width >= 3840 {
		resolution = "4k"
	}
	typeStr := string(streamType)

	o.log.Log(logger.Event{
		Time:        time.Now(),
		Type:        "scenario_start",
		Resolution:  resolution,
		StreamType:  typeStr,
		Title:       item.Title,
		BitrateKbps: item.Bitrate,
		DurationMs:  item.Duration,
	})

	var workers []*Worker
	maxStable := 0
	reason := "interrupted"

	defer func() {
		for _, w := range workers {
			w.Stop()
		}
	}()

loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		default:
		}

		id := len(workers) + 1
		cfg := plex.StreamConfig{
			Item:      item,
			Type:      streamType,
			SessionID: uuid.New().String(),
			ClientID:  uuid.New().String(),
		}
		w := NewWorker(id, o.client, cfg, o.log)
		w.Start()
		workers = append(workers, w)

		o.log.Log(logger.Event{
			Time:         time.Now(),
			Type:         "worker_added",
			WorkerID:     id,
			TotalWorkers: len(workers),
		})

		stable := o.waitForStability(ctx, resolution, typeStr, workers, &maxStable)
		if !stable {
			reason = "stability_failure"
			if maxStable > len(workers)-1 {
				maxStable = len(workers) - 1
			}
			break loop
		}

		maxStable = len(workers)

		if o.cfg.MaxStreams > 0 && len(workers) >= o.cfg.MaxStreams {
			reason = "max_streams"
			break loop
		}

		select {
		case <-time.After(o.cfg.RampInterval):
		case <-ctx.Done():
			break loop
		}
	}

	elapsed := time.Since(startTime)
	o.log.Log(logger.Event{
		Time:            time.Now(),
		Type:            "scenario_end",
		Reason:          reason,
		MaxStableStreams: &maxStable,
		ElapsedMs:       elapsed.Milliseconds(),
	})

	return o.buildResult(resolution, typeStr, maxStable, workers)
}
```

Add `logHealthChanges` method and update `waitForStability` to call it. Replace `waitForStability` entirely with:

```go
func (o *Orchestrator) waitForStability(
	ctx context.Context,
	resolution, typeStr string,
	workers []*Worker,
	maxStable *int,
) bool {
	deadline := time.NewTimer(o.cfg.StabilityWindow)
	defer deadline.Stop()

	tickInterval := 500 * time.Millisecond
	if o.cfg.StabilityWindow < tickInterval {
		tickInterval = o.cfg.StabilityWindow / 2
		if tickInterval < 10*time.Millisecond {
			tickInterval = 10 * time.Millisecond
		}
	}
	tick := time.NewTicker(tickInterval)
	defer tick.Stop()

	lastState := make(map[int]HealthState)

	for {
		select {
		case <-deadline.C:
			snaps := collectSnapshots(workers)
			o.logHealthChanges(snaps, lastState)
			if o.OnUpdate != nil {
				o.OnUpdate(resolution, typeStr, snaps, *maxStable)
			}
			return true
		case <-tick.C:
			snaps := collectSnapshots(workers)
			o.logHealthChanges(snaps, lastState)
			if o.OnUpdate != nil {
				o.OnUpdate(resolution, typeStr, snaps, *maxStable)
			}
			if anyUnhealthy(snaps) {
				return false
			}
		case <-ctx.Done():
			return false
		}
	}
}

func (o *Orchestrator) logHealthChanges(snaps []MetricsSnapshot, lastState map[int]HealthState) {
	for _, s := range snaps {
		if prev, seen := lastState[s.StreamID]; seen && prev != s.State {
			o.log.Log(logger.Event{
				Time:     time.Now(),
				Type:     "health_change",
				WorkerID: s.StreamID,
				From:     prev.String(),
				To:       s.State.String(),
			})
		}
		lastState[s.StreamID] = s.State
	}
}
```

- [ ] **Step 5: Run tests to confirm they pass**

```
go test ./internal/benchmark/... -v -run TestOrchestrator
```

Expected: all 3 orchestrator tests PASS

- [ ] **Step 6: Run full suite**

```
go test ./... -timeout 60s
```

Expected: all packages PASS

- [ ] **Step 7: Commit**

```bash
git add internal/benchmark/orchestrator.go internal/benchmark/orchestrator_test.go
git commit -m "feat: wire Logger into Orchestrator, emit scenario/worker/health events"
```

---

### Task 4: Wire logger in `main.go`

**Files:**
- Modify: `cmd/plex-benchmarker/main.go`

- [ ] **Step 1: Add the `--log-file` flag and logger wiring**

Add the import:
```go
"github.com/graytonw/plex-benchmarker/internal/logger"
```

Add the flag after the existing flag declarations (after `pushgateway`):
```go
logFile := flag.String("log-file", "", "Write structured NDJSON run log to this file")
```

After `flag.Parse()` and the `*outputFile != ""` check, add the logger construction block:

```go
var runLog logger.Logger = logger.Nop{}
var closeLog func()
if *logFile != "" {
    f, err := os.Create(*logFile)
    if err != nil {
        log.Fatalf("create log file: %v", err)
    }
    defer f.Close()
    al := logger.NewAsyncLogger(f, 1000)
    runLog = al
    closeLog = al.Close
} else if *jsonOutput {
    al := logger.NewAsyncLogger(os.Stdout, 1000)
    runLog = al
    closeLog = al.Close
}
```

- [ ] **Step 2: Pass `runLog` to `NewOrchestrator`**

Change:
```go
orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
    RampInterval:    *rampInterval,
    StabilityWindow: *stabilityWindow,
    MaxStreams:      *maxStreams,
})
```
to:
```go
orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
    RampInterval:    *rampInterval,
    StabilityWindow: *stabilityWindow,
    MaxStreams:      *maxStreams,
}, runLog)
```

- [ ] **Step 3: Call `closeLog` before `reporter.WriteReport`**

Locate the `done:` label block. Add the close call between the `dash.PrintSummary` call and the `if promReporter != nil` block:

```go
done:
	dash.PrintSummary(results)

	// Flush log events before the final JSON report so NDJSON consumers see
	// events before the summary object.
	if closeLog != nil {
		closeLog()
	}

	if promReporter != nil && *pushgateway != "" {
```

- [ ] **Step 4: Build to confirm it compiles**

```
go build ./cmd/plex-benchmarker/
```

Expected: binary `plex-benchmarker` produced with no errors

- [ ] **Step 5: Run full test suite**

```
go test ./... -timeout 60s
```

Expected: all packages PASS

- [ ] **Step 6: Smoke-test the log file flag**

```
./plex-benchmarker --help
```

Expected: `--log-file` appears in the usage output.

- [ ] **Step 7: Commit**

```bash
git add cmd/plex-benchmarker/main.go
git commit -m "feat: add --log-file flag and wire AsyncLogger into main"
```
