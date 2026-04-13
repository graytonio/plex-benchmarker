package reporter_test

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/reporter"
)

func TestPrometheusReporter_MetricsEndpoint(t *testing.T) {
	pr := reporter.NewPrometheusReporter(0, "") // port 0 = OS assigns
	if err := pr.StartServer(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer pr.Shutdown()

	// Give the server a moment to bind.
	time.Sleep(50 * time.Millisecond)

	snaps := []benchmark.MetricsSnapshot{
		{StreamID: 1, State: benchmark.HealthStable, DeliveryRatio: 1.0, LatencyP50Ms: 200},
	}
	pr.Update("4k", "transcode", snaps, 1)

	resp, err := http.Get("http://" + pr.Addr() + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if len(body) == 0 {
		t.Error("expected non-empty metrics body")
	}
}

func TestPrometheusReporter_NoPort_ServerNotStarted(t *testing.T) {
	pr := reporter.NewPrometheusReporter(0, "")
	// Don't start the server — Shutdown should be a no-op.
	pr.Shutdown() // must not panic
}
