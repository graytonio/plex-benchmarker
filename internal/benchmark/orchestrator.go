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
	StartupGrace    time.Duration // how long to wait before penalising a worker with no requests yet
	TranscodeWarmup int          // initial segments excluded from health checks for transcode workers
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
	client   *plex.Client
	cfg      OrchestratorConfig
	log      logger.Logger
	clientID string // shared across all workers; matches browser behaviour where all tabs share one X-Plex-Client-Identifier
	// OnUpdate is called every ~500ms with the current snapshots and max stable count.
	// Optional — leave nil to skip live updates.
	OnUpdate func(resolution, streamType string, snapshots []MetricsSnapshot, maxStable int)
}

// NewOrchestrator creates an Orchestrator.
func NewOrchestrator(client *plex.Client, cfg OrchestratorConfig, log logger.Logger) *Orchestrator {
	return &Orchestrator{client: client, cfg: cfg, log: log, clientID: uuid.New().String()}
}

// RunScenario executes the ramp-up loop for a single resolution+type scenario.
// It blocks until the scenario ends (limit found, MaxStreams reached, or ctx cancelled).
func (o *Orchestrator) RunScenario(ctx context.Context, item *plex.MediaItem, streamType plex.StreamType) ScenarioResult {
	startTime := time.Now()
	resolution := "1080p"
	if item.Width >= 3840 {
		resolution = "4k"
	}
	typeStr := string(streamType)

	o.log.Log(logger.Event{
		Time:        startTime,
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
			Item:              item,
			Type:              streamType,
			SessionID:         uuid.New().String(),
			ClientID:          o.clientID,
			SessionIdentifier: uuid.New().String(),
			PlaybackSessionID: uuid.New().String(),
		}
		warmup := 0
		if streamType == plex.StreamTypeTranscode {
			warmup = o.cfg.TranscodeWarmup
		}
		w := NewWorker(id, o.client, cfg, warmup, o.log)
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
			if ctx.Err() != nil {
				break loop // reason stays "interrupted"
			}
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
			if anyUnhealthy(snaps, o.cfg.StartupGrace) {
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

func collectSnapshots(workers []*Worker) []MetricsSnapshot {
	snaps := make([]MetricsSnapshot, len(workers))
	for i, w := range workers {
		snaps[i] = w.Metrics.Snapshot(w.ID)
	}
	return snaps
}

func anyUnhealthy(snaps []MetricsSnapshot, grace time.Duration) bool {
	now := time.Now()
	for _, s := range snaps {
		if s.State != HealthStable {
			return true
		}
		// A worker with no activity yet is not proven stable — unless it is still
		// within the startup grace period, where slow first-chunk latency is expected.
		if s.SegmentsRequested == 0 && now.Sub(s.StartedAt) >= grace {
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
