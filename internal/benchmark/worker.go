package benchmark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/logger"
	"github.com/graytonw/plex-benchmarker/internal/plex"
)

// Worker manages a single simulated stream in its own goroutine.
type Worker struct {
	ID      int
	Metrics *StreamMetrics
	client  *plex.Client
	cfg     plex.StreamConfig
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	log     logger.Logger
}

// NewWorker creates a Worker. Call Start to begin the stream goroutine.
func NewWorker(id int, client *plex.Client, cfg plex.StreamConfig, log logger.Logger) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	return &Worker{
		ID:      id,
		Metrics: NewStreamMetrics(),
		client:  client,
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
		log:     log,
	}
}

// Start launches the worker goroutine. Non-blocking.
func (w *Worker) Start() {
	go func() {
		defer close(w.done)
		w.run()
	}()
}

// Stop cancels the worker's context and waits for the goroutine to exit.
// For transcode workers it also sends the session teardown request.
func (w *Worker) Stop() {
	w.cancel()
	<-w.done
	if w.cfg.Type == plex.StreamTypeTranscode {
		w.deleteTranscodeSession()
	}
}

func (w *Worker) run() {
	if w.cfg.Type == plex.StreamTypeTranscode {
		w.runTranscodeLoop()
	} else {
		w.runDirectLoop()
	}
}

// runTranscodeLoop fetches the HLS playlist then requests segments at real-time pace.
func (w *Worker) runTranscodeLoop() {
	playlistURL := w.client.TranscodePlaylistURL(w.cfg)

	req, err := http.NewRequestWithContext(w.ctx, http.MethodGet, playlistURL, nil)
	if err != nil {
		return
	}
	resp, err := w.client.Do(req)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			w.Metrics.RecordError(errors.Is(err, context.DeadlineExceeded))
		}
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		w.Metrics.RecordError(false)
		return
	}

	playlist, err := plex.ParsePlaylist(resp.Body, w.client.BaseURL())
	if err != nil {
		w.Metrics.RecordError(false)
		return
	}

	for _, segURL := range playlist.Segments {
		select {
		case <-w.ctx.Done():
			return
		default:
		}

		segReq, err := http.NewRequestWithContext(w.ctx, http.MethodGet, segURL, nil)
		if err != nil {
			return
		}

		start := time.Now()
		segResp, err := w.client.Do(segReq)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			isTimeout := errors.Is(err, context.DeadlineExceeded)
			w.Metrics.RecordError(isTimeout)
			outcome := "http_error"
			if isTimeout {
				outcome = "timeout"
			}
			w.log.Log(logger.Event{
				Time:     time.Now(),
				Type:     "request",
				WorkerID: w.ID,
				Outcome:  outcome,
			})
			continue
		}

		if segResp.StatusCode != http.StatusOK {
			segResp.Body.Close()
			w.Metrics.RecordError(false)
			w.log.Log(logger.Event{
				Time:       time.Now(),
				Type:       "request",
				WorkerID:   w.ID,
				StatusCode: segResp.StatusCode,
				Outcome:    "http_error",
			})
			continue
		}

		io.Copy(io.Discard, segResp.Body)
		segResp.Body.Close()

		deliveryTime := time.Since(start)
		ratio := playlist.TargetDuration.Seconds() / deliveryTime.Seconds()
		w.Metrics.RecordDelivery(ratio, deliveryTime)
		w.log.Log(logger.Event{
			Time:          time.Now(),
			Type:          "request",
			WorkerID:      w.ID,
			StatusCode:    http.StatusOK,
			LatencyMs:     latencyMs(deliveryTime),
			DeliveryRatio: ratio,
			Outcome:       "ok",
		})

		// Wait the remainder of the segment duration to simulate real playback pace.
		wait := playlist.TargetDuration - deliveryTime
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-w.ctx.Done():
				timer.Stop()
				return
			}
		}
	}
}

// runDirectLoop simulates direct play via HTTP range requests sized to the file bitrate.
// Each "segment" is bitrate * 4 seconds worth of bytes, matching typical HLS segment size.
func (w *Worker) runDirectLoop() {
	const segmentSecs = 4.0
	// chunk = bitrate_kbps * 1000 bits/kbps / 8 bits/byte * segmentSecs
	chunkBytes := int64(float64(w.cfg.Item.Bitrate) * 1000 / 8 * segmentSecs)
	if chunkBytes <= 0 {
		chunkBytes = 512 * 1024 // 512 KB fallback if bitrate unknown
	}
	segmentDuration := time.Duration(segmentSecs * float64(time.Second))

	// Approximate file size to know when to loop back to the beginning.
	fileSizeBytes := int64(w.cfg.Item.Duration) * int64(w.cfg.Item.Bitrate) * 1000 / 8 / 1000
	if fileSizeBytes <= 0 {
		fileSizeBytes = 1 << 30 // 1 GB fallback
	}

	directURL := w.client.DirectPlayURL(w.cfg.Item)
	offset := int64(0)

	for {
		select {
		case <-w.ctx.Done():
			return
		default:
		}

		end := offset + chunkBytes - 1
		if end >= fileSizeBytes {
			offset = 0
			end = chunkBytes - 1
		}

		req, err := http.NewRequestWithContext(w.ctx, http.MethodGet, directURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))

		start := time.Now()
		resp, err := w.client.Do(req)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return
			}
			isTimeout := errors.Is(err, context.DeadlineExceeded)
			w.Metrics.RecordError(isTimeout)
			outcome := "http_error"
			if isTimeout {
				outcome = "timeout"
			}
			w.log.Log(logger.Event{
				Time:     time.Now(),
				Type:     "request",
				WorkerID: w.ID,
				Outcome:  outcome,
			})
			continue
		}

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close()
			w.Metrics.RecordError(false)
			w.log.Log(logger.Event{
				Time:       time.Now(),
				Type:       "request",
				WorkerID:   w.ID,
				StatusCode: resp.StatusCode,
				Outcome:    "http_error",
			})
			continue
		}

		n, _ := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		deliveryTime := time.Since(start)

		ratio := segmentDuration.Seconds() / deliveryTime.Seconds()
		w.Metrics.RecordDelivery(ratio, deliveryTime)
		w.log.Log(logger.Event{
			Time:          time.Now(),
			Type:          "request",
			WorkerID:      w.ID,
			StatusCode:    resp.StatusCode,
			LatencyMs:     latencyMs(deliveryTime),
			DeliveryRatio: ratio,
			Outcome:       "ok",
		})

		offset += n

		wait := segmentDuration - deliveryTime
		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-w.ctx.Done():
				timer.Stop()
				return
			}
		}
	}
}

// latencyMs returns d in milliseconds, floored to 1 to avoid reporting 0
// for sub-millisecond loopback responses in tests and fast local servers.
func latencyMs(d time.Duration) int64 {
	ms := d.Milliseconds()
	if ms < 1 {
		return 1
	}
	return ms
}

// deleteTranscodeSession sends the teardown DELETE to Plex. Errors are ignored.
func (w *Worker) deleteTranscodeSession() {
	req, err := http.NewRequest(http.MethodDelete,
		fmt.Sprintf("%s/video/:/transcode/universal/session?session=%s",
			w.client.BaseURL(), w.cfg.SessionID),
		nil)
	if err != nil {
		return
	}
	resp, err := w.client.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}
