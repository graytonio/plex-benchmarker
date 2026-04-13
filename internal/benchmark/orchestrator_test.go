package benchmark_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/plex"
)

// fastTranscodeServer serves a 20-segment HLS playlist with 100ms target duration
// so tests can run quickly with a short stability window.
func fastTranscodeServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/video/:/transcode/universal/start.m3u8", func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		pl := fmt.Sprintf("#EXTM3U\n#EXT-X-TARGETDURATION:1\n")
		for i := 0; i < 20; i++ {
			pl += fmt.Sprintf("#EXTINF:0.1,\nhttp://%s/seg/%d.ts\n", host, i)
		}
		pl += "#EXT-X-ENDLIST\n"
		w.Write([]byte(pl))
	})
	mux.HandleFunc("/seg/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("data"))
	})
	mux.HandleFunc("/video/:/transcode/universal/session", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return httptest.NewServer(mux)
}

func TestOrchestrator_ReachesMaxStreams(t *testing.T) {
	srv := fastTranscodeServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	item := &plex.MediaItem{RatingKey: "1", Width: 1920, Bitrate: 8000, Duration: 3600000}

	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    50 * time.Millisecond,
		StabilityWindow: 300 * time.Millisecond,
		MaxStreams:       2,
	})

	result := orch.RunScenario(context.Background(), item, plex.StreamTypeTranscode)
	if result.MaxStableStreams != 2 {
		t.Errorf("expected 2 max stable streams, got %d", result.MaxStableStreams)
	}
	if len(result.Streams) < 2 {
		t.Errorf("expected at least 2 stream summaries, got %d", len(result.Streams))
	}
}

func TestOrchestrator_OnUpdate_Called(t *testing.T) {
	srv := fastTranscodeServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	item := &plex.MediaItem{RatingKey: "1", Width: 1920, Bitrate: 8000, Duration: 3600000}

	updateCalled := false
	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    50 * time.Millisecond,
		StabilityWindow: 200 * time.Millisecond,
		MaxStreams:       1,
	})
	orch.OnUpdate = func(res, st string, snaps []benchmark.MetricsSnapshot, maxStable int) {
		updateCalled = true
	}

	orch.RunScenario(context.Background(), item, plex.StreamTypeTranscode)
	if !updateCalled {
		t.Error("expected OnUpdate to be called during scenario")
	}
}
