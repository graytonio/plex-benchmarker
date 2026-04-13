package reporter_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/reporter"
)

func TestWriteReport_ValidJSON(t *testing.T) {
	results := []benchmark.ScenarioResult{
		{
			Resolution:      "1080p",
			Type:            "transcode",
			MaxStableStreams: 4,
			Streams: []benchmark.MetricsSnapshot{
				{StreamID: 1, State: benchmark.HealthStable, SegmentsRequested: 10, SegmentsReceived: 10},
			},
		},
	}

	var buf bytes.Buffer
	err := reporter.WriteReport(&buf, "192.168.1.100:32400", results)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var out map[string]any
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("output is not valid JSON: %v\noutput: %s", err, buf.String())
	}
	if out["server"] != "192.168.1.100:32400" {
		t.Errorf("expected server field, got %v", out["server"])
	}
	scenarios, ok := out["scenarios"].([]any)
	if !ok || len(scenarios) != 1 {
		t.Errorf("expected 1 scenario, got %v", out["scenarios"])
	}
}

func TestWriteReport_RunAt_IsISO8601(t *testing.T) {
	var buf bytes.Buffer
	if err := reporter.WriteReport(&buf, "localhost:32400", nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var out struct {
		RunAt time.Time `json:"run_at"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if out.RunAt.IsZero() {
		t.Error("run_at should not be zero")
	}
	if time.Since(out.RunAt) > 5*time.Second {
		t.Errorf("run_at is too far in the past: %v", out.RunAt)
	}
}
