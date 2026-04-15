package benchmark_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/logger"
	"github.com/graytonw/plex-benchmarker/internal/plex"
)

// fastDASHServer serves a 20-segment DASH MPD with 100 ms target duration
// so tests can run quickly with a short stability window.
func fastDASHServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	// 20 segments × 100 ms = 2 s total presentation duration
	const mpd = `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<MPD mediaPresentationDuration="PT2S">` + "\n" +
		`  <Period>` + "\n" +
		`    <AdaptationSet>` + "\n" +
		`      <SegmentTemplate timescale="10" duration="1" media="seg/$Number$.m4s" startNumber="0"/>` + "\n" +
		`      <Representation id="0" mimeType="video/mp4"/>` + "\n" +
		`    </AdaptationSet>` + "\n" +
		`  </Period>` + "\n" +
		`</MPD>` + "\n"

	mux.HandleFunc("/video/:/transcode/universal/start.mpd", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/xml")
		w.Write([]byte(mpd))
	})
	mux.HandleFunc("/video/:/transcode/universal/decision", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/video/:/transcode/universal/seg/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("data"))
	})
	mux.HandleFunc("/video/:/transcode/universal/session", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return httptest.NewServer(mux)
}

func TestOrchestrator_ReachesMaxStreams(t *testing.T) {
	srv := fastDASHServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	item := &plex.MediaItem{RatingKey: "1", Width: 1920, Bitrate: 8000, Duration: 3600000}

	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    50 * time.Millisecond,
		StabilityWindow: 300 * time.Millisecond,
		MaxStreams:       2,
	}, logger.Nop{})

	result := orch.RunScenario(context.Background(), item, plex.StreamTypeTranscode)
	if result.MaxStableStreams != 2 {
		t.Errorf("expected 2 max stable streams, got %d", result.MaxStableStreams)
	}
	if len(result.Streams) < 2 {
		t.Errorf("expected at least 2 stream summaries, got %d", len(result.Streams))
	}
}

func TestOrchestrator_OnUpdate_Called(t *testing.T) {
	srv := fastDASHServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	item := &plex.MediaItem{RatingKey: "1", Width: 1920, Bitrate: 8000, Duration: 3600000}

	updateCalled := false
	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    50 * time.Millisecond,
		StabilityWindow: 200 * time.Millisecond,
		MaxStreams:       1,
	}, logger.Nop{})
	orch.OnUpdate = func(res, st string, snaps []benchmark.MetricsSnapshot, maxStable int) {
		updateCalled = true
	}

	orch.RunScenario(context.Background(), item, plex.StreamTypeTranscode)
	if !updateCalled {
		t.Error("expected OnUpdate to be called during scenario")
	}
}

// orchCapLog captures events for orchestrator test assertions.
type orchCapLog struct {
	mu     sync.Mutex
	events []logger.Event
}

func (c *orchCapLog) Log(e logger.Event) {
	c.mu.Lock()
	c.events = append(c.events, e)
	c.mu.Unlock()
}

func (c *orchCapLog) ofType(typ string) []logger.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []logger.Event
	for _, e := range c.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestOrchestrator_LogsScenarioEvents(t *testing.T) {
	srv := fastDASHServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	item := &plex.MediaItem{RatingKey: "1", Width: 1920, Bitrate: 8000, Duration: 3600000, Title: "Test Film"}

	cl := &orchCapLog{}
	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    50 * time.Millisecond,
		StabilityWindow: 200 * time.Millisecond,
		MaxStreams:       2,
	}, cl)

	orch.RunScenario(context.Background(), item, plex.StreamTypeTranscode)

	// scenario_start
	starts := cl.ofType("scenario_start")
	if len(starts) != 1 {
		t.Fatalf("expected 1 scenario_start, got %d", len(starts))
	}
	if starts[0].Resolution != "1080p" {
		t.Errorf("expected resolution 1080p, got %s", starts[0].Resolution)
	}
	if starts[0].Title != "Test Film" {
		t.Errorf("expected title Test Film, got %s", starts[0].Title)
	}

	// worker_added (2 workers for MaxStreams=2)
	added := cl.ofType("worker_added")
	if len(added) < 2 {
		t.Errorf("expected at least 2 worker_added events, got %d", len(added))
	}
	if added[0].WorkerID != 1 || added[0].TotalWorkers != 1 {
		t.Errorf("first worker_added: got worker_id=%d total=%d", added[0].WorkerID, added[0].TotalWorkers)
	}

	// scenario_end
	ends := cl.ofType("scenario_end")
	if len(ends) != 1 {
		t.Fatalf("expected 1 scenario_end, got %d", len(ends))
	}
	if ends[0].Reason != "max_streams" {
		t.Errorf("expected reason max_streams, got %s", ends[0].Reason)
	}
	if ends[0].MaxStableStreams == nil || *ends[0].MaxStableStreams != 2 {
		t.Errorf("expected max_stable_streams=2, got %v", ends[0].MaxStableStreams)
	}
	if ends[0].ElapsedMs <= 0 {
		t.Error("expected elapsed_ms > 0")
	}
}
