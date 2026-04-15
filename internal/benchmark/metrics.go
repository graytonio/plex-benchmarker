package benchmark

import (
	"encoding/json"
	"sort"
	"sync"
	"time"
)

// HealthState represents the health of a single stream.
type HealthState int

const (
	HealthStable   HealthState = 0
	HealthDegraded HealthState = 1
	HealthFailed   HealthState = 2
)

func (h HealthState) String() string {
	switch h {
	case HealthStable:
		return "stable"
	case HealthDegraded:
		return "degraded"
	case HealthFailed:
		return "failed"
	default:
		return "unknown"
	}
}

func (h HealthState) MarshalJSON() ([]byte, error) {
	return json.Marshal(h.String())
}

// MetricsSnapshot is a point-in-time copy of a stream's metrics, safe to read
// without holding a lock. Used by the dashboard and JSON reporter.
type MetricsSnapshot struct {
	StreamID          int         `json:"id"`
	State             HealthState `json:"state"`
	SegmentsRequested int64       `json:"segments_requested"`
	SegmentsReceived  int64       `json:"segments_received"`
	DeliveryRatio     float64     `json:"delivery_ratio"`
	LatencyP50Ms      int64       `json:"latency_p50_ms"`
	LatencyP95Ms      int64       `json:"latency_p95_ms"`
	HTTPErrors        int64       `json:"http_errors"`
	Timeouts          int64       `json:"timeouts"`
	StartedAt         time.Time   `json:"-"` // used for startup grace period, not serialized
}

// rollingWindow is how many recent delivery samples to consider for health state.
const rollingWindow = 10

// latencyWindow caps the number of latency samples retained for percentile calculation.
const latencyWindow = 1000

// StreamMetrics accumulates per-stream counters and computes health state.
// All methods are safe for concurrent use.
type StreamMetrics struct {
	mu                sync.RWMutex
	startedAt         time.Time
	warmupSegments    int64 // number of initial deliveries to exclude from health checks
	segmentsRequested int64
	segmentsReceived  int64
	httpErrors        int64
	timeouts          int64
	deliveryRatios    []float64
	latencies         []time.Duration
	state             HealthState
}

// NewStreamMetrics creates a StreamMetrics. warmupSegments deliveries are
// excluded from the health rolling window so that slow transcode startup
// ratios do not immediately trip health checks.
func NewStreamMetrics(warmupSegments int) *StreamMetrics {
	return &StreamMetrics{
		startedAt:      time.Now(),
		warmupSegments: int64(warmupSegments),
	}
}

// Heartbeat resets the startup grace clock. Call when the worker is actively
// making requests but has not yet received a segment (e.g. during HLS
// playlist polling while the transcoder is starting up).
func (m *StreamMetrics) Heartbeat() {
	m.mu.Lock()
	m.startedAt = time.Now()
	m.mu.Unlock()
}

// RecordStarted marks a segment request as dispatched. Call this immediately
// before issuing the HTTP request so the startup grace does not expire while
// waiting for a slow first response (e.g. transcode startup latency).
func (m *StreamMetrics) RecordStarted() {
	m.mu.Lock()
	m.segmentsRequested++
	m.mu.Unlock()
}

// RecordDelivery records a successful segment delivery.
// ratio = segment_duration / delivery_time (or throughput_actual / throughput_expected for direct play).
func (m *StreamMetrics) RecordDelivery(ratio float64, latency time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.segmentsReceived++
	// Only feed the health rolling window after the warmup period so that
	// slow transcode startup ratios do not pollute health checks.
	if m.segmentsReceived > m.warmupSegments {
		m.deliveryRatios = append(m.deliveryRatios, ratio)
		if len(m.deliveryRatios) > rollingWindow {
			m.deliveryRatios = m.deliveryRatios[len(m.deliveryRatios)-rollingWindow:]
		}
	}
	m.latencies = append(m.latencies, latency)
	if len(m.latencies) > latencyWindow {
		m.latencies = m.latencies[len(m.latencies)-latencyWindow:]
	}
	m.updateState()
}

// RecordError records a failed segment request.
// isTimeout distinguishes network timeouts from other HTTP errors.
func (m *StreamMetrics) RecordError(isTimeout bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if isTimeout {
		m.timeouts++
	} else {
		m.httpErrors++
	}
	m.state = HealthFailed
}

// Snapshot returns a point-in-time copy of all metrics for this stream.
func (m *StreamMetrics) Snapshot(id int) MetricsSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	snap := MetricsSnapshot{
		StreamID:          id,
		State:             m.state,
		SegmentsRequested: m.segmentsRequested,
		SegmentsReceived:  m.segmentsReceived,
		HTTPErrors:        m.httpErrors,
		Timeouts:          m.timeouts,
		StartedAt:         m.startedAt,
	}
	if len(m.deliveryRatios) > 0 {
		sum := 0.0
		for _, r := range m.deliveryRatios {
			sum += r
		}
		snap.DeliveryRatio = sum / float64(len(m.deliveryRatios))
	}
	if len(m.latencies) > 0 {
		sorted := make([]time.Duration, len(m.latencies))
		copy(sorted, m.latencies)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		snap.LatencyP50Ms = int64(sorted[(len(sorted)-1)/2].Milliseconds())
		snap.LatencyP95Ms = int64(sorted[int(float64(len(sorted))*0.95)].Milliseconds())
	}
	return snap
}

// updateState recalculates state from the current rolling window. Must be called with m.mu held.
func (m *StreamMetrics) updateState() {
	if m.state == HealthFailed {
		return // errors latch to failed
	}
	if len(m.deliveryRatios) == 0 {
		m.state = HealthStable
		return
	}
	sum := 0.0
	for _, r := range m.deliveryRatios {
		sum += r
	}
	avg := sum / float64(len(m.deliveryRatios))

	switch {
	case avg >= 0.9:
		m.state = HealthStable
	case avg >= 0.5:
		m.state = HealthDegraded
	default:
		m.state = HealthFailed
	}
}
