package reporter_test

import (
	"bytes"
	"testing"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/reporter"
)

func TestDashboard_DoesNotPanic(t *testing.T) {
	var buf bytes.Buffer
	d := reporter.NewDashboard(&buf)
	snaps := []benchmark.MetricsSnapshot{
		{StreamID: 1, State: benchmark.HealthStable, DeliveryRatio: 1.1, LatencyP50Ms: 200, LatencyP95Ms: 350},
		{StreamID: 2, State: benchmark.HealthDegraded, DeliveryRatio: 0.7, LatencyP50Ms: 800, LatencyP95Ms: 1200},
		{StreamID: 3, State: benchmark.HealthFailed, HTTPErrors: 2},
	}
	d.Update("4k", "transcode", snaps, 2)
	if buf.Len() == 0 {
		t.Error("expected some output from dashboard Update")
	}
}

func TestDashboard_PrintSummary_DoesNotPanic(t *testing.T) {
	var buf bytes.Buffer
	d := reporter.NewDashboard(&buf)
	results := []benchmark.ScenarioResult{
		{Resolution: "1080p", Type: "direct", MaxStableStreams: 8},
		{Resolution: "4k", Type: "transcode", MaxStableStreams: 2},
	}
	d.PrintSummary(results)
	if buf.Len() == 0 {
		t.Error("expected some output from PrintSummary")
	}
}
