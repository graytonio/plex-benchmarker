package benchmark_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/plex"
)

// buildTranscodeServer returns a test server that serves a 3-segment HLS playlist
// then serves the segment bytes.
func buildTranscodeServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/video/:/transcode/universal/start.m3u8", func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		playlist := fmt.Sprintf(`#EXTM3U
#EXT-X-TARGETDURATION:1
#EXTINF:1.0,
http://%s/seg/0.ts
#EXTINF:1.0,
http://%s/seg/1.ts
#EXTINF:1.0,
http://%s/seg/2.ts
#EXT-X-ENDLIST`, host, host, host)
		w.Write([]byte(playlist))
	})
	mux.HandleFunc("/seg/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("fakesegmentdata"))
	})
	mux.HandleFunc("/video/:/transcode/universal/session", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusOK)
		}
	})
	return httptest.NewServer(mux)
}

func TestWorker_Transcode_RecordsDeliveries(t *testing.T) {
	srv := buildTranscodeServer(t)
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "1", Width: 1920},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess-test",
		ClientID:  "client-test",
	}

	w := benchmark.NewWorker(1, client, cfg)
	w.Start()
	// Let it run through the 3-segment playlist (1s each)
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

	w := benchmark.NewWorker(2, client, cfg)
	w.Start()
	time.Sleep(600 * time.Millisecond)
	w.Stop()

	snap := w.Metrics.Snapshot(2)
	if snap.SegmentsRequested == 0 {
		t.Error("expected at least one range request")
	}
}
