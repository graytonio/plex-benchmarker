package benchmark_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/logger"
	"github.com/graytonw/plex-benchmarker/internal/plex"
)

// buildDASHServer returns a test server that serves a 3-segment DASH MPD
// (100 ms per segment) and the corresponding .m4s segment bytes.
func buildDASHServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	// 3 segments × 100 ms = 300 ms total presentation duration
	const mpd = `<?xml version="1.0" encoding="utf-8"?>` + "\n" +
		`<MPD mediaPresentationDuration="PT0.3S">` + "\n" +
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
		w.Write([]byte("fakesegmentdata"))
	})
	mux.HandleFunc("/video/:/transcode/universal/session", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return httptest.NewServer(mux)
}

func TestWorker_Transcode_RecordsDeliveries(t *testing.T) {
	srv := buildDASHServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "1", Width: 1920},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess-test",
		ClientID:  "client-test",
	}

	w := benchmark.NewWorker(1, client, cfg, 0, logger.Nop{})
	w.Start()
	// 3 segments × 100 ms ≈ 300 ms; give 500 ms to receive at least one.
	time.Sleep(500 * time.Millisecond)
	w.Stop()

	snap := w.Metrics.Snapshot(1)
	if snap.SegmentsReceived == 0 {
		t.Error("expected at least one segment received")
	}
}

func TestWorker_DirectPlay_RecordsDeliveries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/library/parts/") {
			// Serve a fixed chunk for each range request
			w.Header().Set("Content-Range", "bytes 0-999/100000")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(make([]byte, 1000))
		}
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	cfg := plex.StreamConfig{
		Item: &plex.MediaItem{
			PartID:   "42",
			Width:    1920,
			Bitrate:  1000, // 1 Mbps → small chunks for test
			Duration: 60000,
		},
		Type:      plex.StreamTypeDirect,
		SessionID: "sess-test",
		ClientID:  "client-test",
	}

	w := benchmark.NewWorker(2, client, cfg, 0, logger.Nop{})
	w.Start()
	time.Sleep(600 * time.Millisecond)
	w.Stop()

	snap := w.Metrics.Snapshot(2)
	if snap.SegmentsRequested == 0 {
		t.Error("expected at least one range request")
	}
}

// capLog captures log events for test assertions.
type capLog struct {
	mu     sync.Mutex
	events []logger.Event
}

func (c *capLog) Log(e logger.Event) {
	c.mu.Lock()
	c.events = append(c.events, e)
	c.mu.Unlock()
}

func (c *capLog) ofType(typ string) []logger.Event {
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

func TestWorker_Transcode_LogsRequestEvents(t *testing.T) {
	srv := buildDASHServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "1", Width: 1920},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess-log-test",
		ClientID:  "client-log-test",
	}

	cl := &capLog{}
	w := benchmark.NewWorker(1, client, cfg, 0, cl)
	w.Start()
	time.Sleep(500 * time.Millisecond)
	w.Stop()

	events := cl.ofType("request")
	if len(events) == 0 {
		t.Fatal("expected at least one request log event")
	}
	for _, e := range events {
		if e.WorkerID != 1 {
			t.Errorf("expected worker_id 1, got %d", e.WorkerID)
		}
		if e.Outcome == "" {
			t.Error("outcome must not be empty")
		}
	}
	// Successful segments must have latency and delivery_ratio set.
	var okCount int
	for _, e := range events {
		if e.Outcome == "ok" {
			okCount++
			if e.LatencyMs < 0 {
				t.Error("ok event must have non-negative latency_ms")
			}
			if e.StatusCode != http.StatusOK {
				t.Errorf("ok event must have status_code 200, got %d", e.StatusCode)
			}
			if e.DeliveryRatio <= 0 {
				t.Error("ok event must have delivery_ratio > 0")
			}
		}
	}
	if okCount == 0 {
		t.Error("expected at least one ok request event")
	}
}

func TestWorker_DirectPlay_LogsRequestEvents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/library/parts/") {
			w.Header().Set("Content-Range", "bytes 0-999/100000")
			w.WriteHeader(http.StatusPartialContent)
			w.Write(make([]byte, 1000))
		}
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	cfg := plex.StreamConfig{
		Item: &plex.MediaItem{
			PartID:   "42",
			Width:    1920,
			Bitrate:  1000,
			Duration: 60000,
		},
		Type:      plex.StreamTypeDirect,
		SessionID: "sess-direct-log",
		ClientID:  "client-direct-log",
	}

	cl := &capLog{}
	w := benchmark.NewWorker(3, client, cfg, 0, cl)
	w.Start()
	time.Sleep(600 * time.Millisecond)
	w.Stop()

	events := cl.ofType("request")
	if len(events) == 0 {
		t.Fatal("expected at least one request log event from direct-play worker")
	}
	var okCount int
	for _, e := range events {
		if e.WorkerID != 3 {
			t.Errorf("expected worker_id 3, got %d", e.WorkerID)
		}
		if e.Outcome == "ok" {
			okCount++
			if e.StatusCode != http.StatusPartialContent {
				t.Errorf("ok direct-play event must have status_code 206, got %d", e.StatusCode)
			}
			if e.DeliveryRatio <= 0 {
				t.Error("ok direct-play event must have delivery_ratio > 0")
			}
		}
	}
	if okCount == 0 {
		t.Error("expected at least one ok request event from direct-play worker")
	}
}
