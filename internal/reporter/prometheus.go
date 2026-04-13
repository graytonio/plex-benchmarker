package reporter

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/push"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

// PrometheusReporter exposes a /metrics HTTP endpoint and can push to a Pushgateway.
type PrometheusReporter struct {
	registry     *prometheus.Registry
	streamCount  *prometheus.GaugeVec
	streamStatus *prometheus.GaugeVec
	deliverRatio *prometheus.GaugeVec
	segLatency   *prometheus.HistogramVec
	httpErrors   *prometheus.CounterVec
	maxStable    *prometheus.GaugeVec

	// lastHTTPErrors tracks the last-seen HTTPErrors+Timeouts per stream key so
	// Update can add only the positive delta to the monotonic counter.
	lastHTTPErrors map[string]int64

	metricsPort int
	pushURL     string
	server      *http.Server
	listener    net.Listener
}

// NewPrometheusReporter creates a reporter.
// metricsPort 0 = OS-assigned ephemeral port (useful for tests); call StartServer
// explicitly when a live endpoint is needed. pushURL "" disables pushgateway.
func NewPrometheusReporter(metricsPort int, pushURL string) *PrometheusReporter {
	reg := prometheus.NewRegistry()

	labels := []string{"scenario"}
	streamLabels := []string{"scenario", "stream_id"}

	p := &PrometheusReporter{
		registry:       reg,
		metricsPort:    metricsPort,
		pushURL:        pushURL,
		lastHTTPErrors: make(map[string]int64),
		streamCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_stream_count",
			Help: "Current number of active streams.",
		}, labels),
		streamStatus: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_stream_status",
			Help: "Health state per stream (0=stable, 1=degraded, 2=failed).",
		}, streamLabels),
		deliverRatio: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_delivery_ratio",
			Help: "Segment delivery ratio per stream.",
		}, streamLabels),
		segLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "plex_benchmark_segment_latency_ms",
			Help:    "Segment request latency in milliseconds.",
			Buckets: []float64{50, 100, 200, 500, 1000, 2000, 5000},
		}, streamLabels),
		httpErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "plex_benchmark_http_errors_total",
			Help: "Total HTTP errors per stream.",
		}, streamLabels),
		maxStable: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_max_stable_streams",
			Help: "Maximum stable concurrent streams reached.",
		}, labels),
	}

	reg.MustRegister(p.streamCount, p.streamStatus, p.deliverRatio,
		p.segLatency, p.httpErrors, p.maxStable)
	return p
}

// StartServer binds the HTTP /metrics endpoint. Non-blocking after bind.
// Port 0 lets the OS assign an ephemeral port; use Addr() to discover it.
func (p *PrometheusReporter) StartServer() error {
	addr := fmt.Sprintf(":%d", p.metricsPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	p.listener = ln

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(p.registry, promhttp.HandlerOpts{}))
	p.server = &http.Server{Handler: mux}

	go p.server.Serve(ln) //nolint:errcheck
	return nil
}

// Addr returns the address the server is listening on (useful when port was 0).
func (p *PrometheusReporter) Addr() string {
	if p.listener == nil {
		return ""
	}
	return p.listener.Addr().String()
}

// Update refreshes all gauges from the latest metric snapshots.
func (p *PrometheusReporter) Update(resolution, streamType string, snaps []benchmark.MetricsSnapshot, maxStable int) {
	scenario := resolution + "_" + streamType
	p.streamCount.WithLabelValues(scenario).Set(float64(len(snaps)))
	p.maxStable.WithLabelValues(scenario).Set(float64(maxStable))

	for _, s := range snaps {
		id := fmt.Sprintf("%d", s.StreamID)
		p.streamStatus.WithLabelValues(scenario, id).Set(float64(s.State))
		p.deliverRatio.WithLabelValues(scenario, id).Set(s.DeliveryRatio)
		p.segLatency.WithLabelValues(scenario, id).Observe(float64(s.LatencyP50Ms))

		// httpErrors is a monotonic counter; add only the positive delta since
		// the last Update call to avoid double-counting.
		key := scenario + "_" + id
		current := s.HTTPErrors + s.Timeouts
		if delta := current - p.lastHTTPErrors[key]; delta > 0 {
			p.httpErrors.WithLabelValues(scenario, id).Add(float64(delta))
			p.lastHTTPErrors[key] = current
		}
	}
}

// Push sends the final scenario results to the configured Pushgateway.
// No-op if pushURL is empty. Push is intended to be called once at program exit;
// gauge values set here persist in the registry after the call returns.
func (p *PrometheusReporter) Push(results []benchmark.ScenarioResult) error {
	if p.pushURL == "" {
		return nil
	}
	for _, r := range results {
		scenario := r.Resolution + "_" + r.Type
		p.maxStable.WithLabelValues(scenario).Set(float64(r.MaxStableStreams))
		p.streamCount.WithLabelValues(scenario).Set(float64(len(r.Streams)))
	}

	pusher := push.New(p.pushURL, "plex_benchmarker").
		Gatherer(p.registry)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := pusher.PushContext(ctx); err != nil {
		return fmt.Errorf("push to gateway: %w", err)
	}
	return nil
}

// Shutdown gracefully stops the HTTP server.
func (p *PrometheusReporter) Shutdown() {
	if p.server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// context expiry is the only error case; ignore it on best-effort shutdown
	p.server.Shutdown(ctx) //nolint:errcheck
}
