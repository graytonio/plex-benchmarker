package logger

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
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

	// transcode_poll
	SegmentCount int `json:"segment_count,omitempty"`

	// request
	StatusCode    int     `json:"status_code,omitempty"`
	LatencyMs     int64   `json:"latency_ms,omitempty"`
	DeliveryRatio float64 `json:"delivery_ratio,omitempty"`
	Outcome       string  `json:"outcome,omitempty"`
	ErrorBody     string  `json:"error_body,omitempty"` // first 512 bytes of non-200 response bodies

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
	once sync.Once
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
// Safe to call multiple times.
func (l *AsyncLogger) Close() {
	l.once.Do(func() {
		close(l.ch)
		<-l.done
	})
}

func (l *AsyncLogger) drain(w io.Writer) {
	defer close(l.done)
	enc := json.NewEncoder(w)
	for e := range l.ch {
		if err := enc.Encode(e); err != nil {
			fmt.Fprintf(os.Stderr, "logger: encode error: %v\n", err)
		}
	}
}
