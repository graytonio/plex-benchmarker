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

func TestAsyncLogger_Close_SafeToCallTwice(t *testing.T) {
	var buf bytes.Buffer
	l := logger.NewAsyncLogger(&buf, 10)
	l.Close()
	l.Close() // must not panic
}
