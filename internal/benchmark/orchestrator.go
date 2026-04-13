package benchmark

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/graytonw/plex-benchmarker/internal/logger"
	"github.com/graytonw/plex-benchmarker/internal/plex"
)

// OrchestratorConfig controls the ramp-up behaviour.
type OrchestratorConfig struct {
	RampInterval    time.Duration // pause between adding streams
	StabilityWindow time.Duration // how long all streams must be healthy
	MaxStreams       int          // 0 = ramp until failure
}

// ScenarioResult captures the outcome of a single benchmark scenario.
type ScenarioResult struct {
	Resolution      string            `json:"resolution"`
	Type            string            `json:"type"`
	MaxStableStreams int               `json:"max_stable_streams"`
	Streams         []MetricsSnapshot `json:"streams"`
}

// Orchestrator manages the ramp-up loop for a single scenario.
type Orchestrator struct {
	client *plex.Client
	cfg    OrchestratorConfig
	// OnUpdate is called every 500ms with the current snapshots and max stable count.
	// Optional — leave nil to skip live updates.
	OnUpdate func(resolution, streamType string, snapshots []MetricsSnapshot, maxStable int)
}

// NewOrchestrator creates an Orchestrator.
func NewOrchestrator(client *plex.Client, cfg OrchestratorConfig) *Orchestrator {
	return &Orchestrator{client: client, cfg: cfg}
}

// RunScenario executes the ramp-up loop for a single resolution+type scenario.
// It blocks until the scenario ends (limit found, MaxStreams reached, or ctx cancelled).
func (o *Orchestrator) RunScenario(ctx context.Context, item *plex.MediaItem, streamType plex.StreamType) ScenarioResult {
	resolution := "1080p"
	if item.Width >= 3840 {
		resolution = "4k"
	}
	typeStr := string(streamType)

	var workers []*Worker
	maxStable := 0

	defer func() {
		for _, w := range workers {
			w.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return o.buildResult(resolution, typeStr, maxStable, workers)
		default:
		}

		// Launch the next worker.
		id := len(workers) + 1
		cfg := plex.StreamConfig{
			Item:      item,
			Type:      streamType,
			SessionID: uuid.New().String(),
			ClientID:  uuid.New().String(),
		}
		w := NewWorker(id, o.client, cfg, logger.Nop{})
		w.Start()
		workers = append(workers, w)

		// Observe for the stability window.
		stable := o.waitForStability(ctx, resolution, typeStr, workers, &maxStable)
		if !stable {
			// At least one stream degraded — record N-1 as the max stable count.
			if maxStable > len(workers)-1 {
				maxStable = len(workers) - 1
			}
			break
		}

		maxStable = len(workers)

		// Check the --streams cap.
		if o.cfg.MaxStreams > 0 && len(workers) >= o.cfg.MaxStreams {
			break
		}

		// Pause before adding the next stream.
		select {
		case <-time.After(o.cfg.RampInterval):
		case <-ctx.Done():
			return o.buildResult(resolution, typeStr, maxStable, workers)
		}
	}

	return o.buildResult(resolution, typeStr, maxStable, workers)
}

// waitForStability observes all workers for the full stability window.
// Returns true if all streams remained healthy, false if any went degraded/failed.
func (o *Orchestrator) waitForStability(
	ctx context.Context,
	resolution, typeStr string,
	workers []*Worker,
	maxStable *int,
) bool {
	deadline := time.NewTimer(o.cfg.StabilityWindow)
	defer deadline.Stop()

	// Use the smaller of 500ms or the stability window so OnUpdate fires at least once.
	tickInterval := 500 * time.Millisecond
	if o.cfg.StabilityWindow < tickInterval {
		tickInterval = o.cfg.StabilityWindow / 2
		if tickInterval < 10*time.Millisecond {
			tickInterval = 10 * time.Millisecond
		}
	}
	tick := time.NewTicker(tickInterval)
	defer tick.Stop()

	for {
		select {
		case <-deadline.C:
			snaps := collectSnapshots(workers)
			if o.OnUpdate != nil {
				o.OnUpdate(resolution, typeStr, snaps, *maxStable)
			}
			return true
		case <-tick.C:
			snaps := collectSnapshots(workers)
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

func collectSnapshots(workers []*Worker) []MetricsSnapshot {
	snaps := make([]MetricsSnapshot, len(workers))
	for i, w := range workers {
		snaps[i] = w.Metrics.Snapshot(w.ID)
	}
	return snaps
}

func anyUnhealthy(snaps []MetricsSnapshot) bool {
	for _, s := range snaps {
		if s.State != HealthStable {
			return true
		}
		// A worker with no activity yet is not proven stable.
		if s.SegmentsRequested == 0 {
			return true
		}
	}
	return false
}

func (o *Orchestrator) buildResult(resolution, typeStr string, maxStable int, workers []*Worker) ScenarioResult {
	snaps := collectSnapshots(workers)
	return ScenarioResult{
		Resolution:      resolution,
		Type:            typeStr,
		MaxStableStreams: maxStable,
		Streams:         snaps,
	}
}
