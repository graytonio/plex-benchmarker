package benchmark_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

func TestHealthState_StableAfterGoodDeliveries(t *testing.T) {
	m := benchmark.NewStreamMetrics(0)
	for i := 0; i < 5; i++ {
		m.RecordDelivery(1.2, 200*time.Millisecond) // ratio > 0.9
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthStable {
		t.Errorf("expected stable, got %v", snap.State)
	}
}

func TestHealthState_DegradedWhenDeliverySlows(t *testing.T) {
	m := benchmark.NewStreamMetrics(0)
	for i := 0; i < 5; i++ {
		m.RecordDelivery(0.7, 800*time.Millisecond) // 0.5 <= ratio < 0.9
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthDegraded {
		t.Errorf("expected degraded, got %v", snap.State)
	}
}

func TestHealthState_FailedOnHTTPError(t *testing.T) {
	m := benchmark.NewStreamMetrics(0)
	m.RecordError(false)
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthFailed {
		t.Errorf("expected failed, got %v", snap.State)
	}
}

func TestHealthState_FailedWhenDeliveryVeryLow(t *testing.T) {
	m := benchmark.NewStreamMetrics(0)
	for i := 0; i < 5; i++ {
		m.RecordDelivery(0.3, 2000*time.Millisecond) // ratio < 0.5
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthFailed {
		t.Errorf("expected failed, got %v", snap.State)
	}
}

func TestMetricsSnapshot_Counts(t *testing.T) {
	m := benchmark.NewStreamMetrics(0)
	m.RecordStarted()
	m.RecordDelivery(1.0, 100*time.Millisecond)
	m.RecordStarted()
	m.RecordDelivery(1.0, 200*time.Millisecond)
	m.RecordStarted()
	m.RecordError(true)
	snap := m.Snapshot(5)
	if snap.StreamID != 5 {
		t.Errorf("expected stream ID 5, got %d", snap.StreamID)
	}
	if snap.SegmentsRequested != 3 {
		t.Errorf("expected 3 requested, got %d", snap.SegmentsRequested)
	}
	if snap.SegmentsReceived != 2 {
		t.Errorf("expected 2 received, got %d", snap.SegmentsReceived)
	}
	if snap.Timeouts != 1 {
		t.Errorf("expected 1 timeout, got %d", snap.Timeouts)
	}
}

func TestHealthState_FailedLatches(t *testing.T) {
	m := benchmark.NewStreamMetrics(0)
	m.RecordError(false)
	for i := 0; i < 15; i++ {
		m.RecordDelivery(1.2, 100*time.Millisecond)
	}
	if m.Snapshot(1).State != benchmark.HealthFailed {
		t.Error("failed state must not recover via RecordDelivery")
	}
}

func TestHealthState_MarshalJSON(t *testing.T) {
	b, err := json.Marshal(benchmark.HealthStable)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	if string(b) != `"stable"` {
		t.Errorf("got %s, want \"stable\"", b)
	}
}
