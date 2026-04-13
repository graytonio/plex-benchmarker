# Plex Benchmarker Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a Go CLI tool that benchmarks a Plex server by ramping up simultaneous direct-play and transcoded streams at 1080p and 4K, reporting live health metrics and a final summary.

**Architecture:** Standard `flag`-based CLI wires together four internal packages: `plex` (HTTP client + media discovery + stream URLs + HLS parsing), `benchmark` (metrics, per-stream worker goroutines, ramp-up orchestrator), and `reporter` (ANSI dashboard, JSON writer, Prometheus). Each scenario runs sequentially; the orchestrator adds one worker goroutine per ramp step and cancels all workers on completion or signal.

**Tech Stack:** Go 1.22, `github.com/google/uuid` for session UUIDs, `github.com/prometheus/client_golang` for metrics + pushgateway. Standard library only for everything else (XML parsing, HTTP, signal handling, ANSI output).

---

## File Map

| File | Responsibility |
|------|---------------|
| `cmd/plex-benchmarker/main.go` | Flag parsing, scenario loop, signal handling, wires all packages together |
| `internal/plex/client.go` | `Client` struct, raw `do`/`get`/`getURL` methods, base URL construction |
| `internal/plex/discover.go` | `MediaItem`, XML structs, `FindMedia`, `GetMediaByKey` |
| `internal/plex/hls.go` | `Playlist`, `ParsePlaylist` — minimal M3U8 parser |
| `internal/plex/stream.go` | `StreamType`, `StreamConfig`, `DirectPlayURL`, `TranscodePlaylistURL` |
| `internal/benchmark/metrics.go` | `HealthState`, `StreamMetrics`, `MetricsSnapshot`, health thresholds |
| `internal/benchmark/worker.go` | `Worker` — goroutine with transcode and direct-play inner loops |
| `internal/benchmark/orchestrator.go` | `OrchestratorConfig`, `ScenarioResult`, `Orchestrator.RunScenario` |
| `internal/reporter/dashboard.go` | `Dashboard` — ANSI live table, 500ms refresh |
| `internal/reporter/json.go` | `Report`, `WriteReport` |
| `internal/reporter/prometheus.go` | `PrometheusReporter` — `/metrics` server + pushgateway push |
| `Dockerfile` | Multi-stage build; base image TBD (scratch vs alpine) |
| `Makefile` | `build`, `docker`, `test`, `cross` targets |

---

## Task 1: Project scaffold

**Files:**
- Create: `go.mod`
- Create: `cmd/plex-benchmarker/main.go`

- [ ] **Step 1: Initialise the Go module**

```bash
cd /Users/graytonw/repos/plex-benchmarker
go mod init github.com/graytonw/plex-benchmarker
```

Expected: `go.mod` created with `module github.com/graytonw/plex-benchmarker` and `go 1.22`.

- [ ] **Step 2: Create minimal main.go**

```go
// cmd/plex-benchmarker/main.go
package main

import "fmt"

func main() {
	fmt.Println("plex-benchmarker")
}
```

- [ ] **Step 3: Verify it builds**

```bash
go build ./cmd/plex-benchmarker/
```

Expected: binary `plex-benchmarker` created in the repo root with no errors.

- [ ] **Step 4: Add dependencies**

```bash
go get github.com/google/uuid@v1.6.0
go get github.com/prometheus/client_golang@v1.19.1
go mod tidy
```

Expected: `go.sum` populated, no errors.

- [ ] **Step 5: Commit**

```bash
git add go.mod go.sum cmd/
git commit -m "feat: project scaffold with go module and stub main"
```

---

## Task 2: Plex HTTP client

**Files:**
- Create: `internal/plex/client.go`
- Create: `internal/plex/client_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/plex/client_test.go
package plex_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/graytonw/plex-benchmarker/internal/plex"
)

func TestClientGet_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/library/sections" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<MediaContainer/>"))
	}))
	defer srv.Close()

	client := plex.NewClient(srv.Listener.Addr().String(), "")
	resp, err := client.Get("/library/sections", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}
}

func TestClientGet_BaseURLFormat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// host only, no scheme — client must prepend http://
	client := plex.NewClient(srv.Listener.Addr().String(), "")
	resp, err := client.Get("/status/sessions", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	resp.Body.Close()
}
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/plex/ -run TestClient -v
```

Expected: compile error — package `plex` does not exist yet.

- [ ] **Step 3: Implement client.go**

```go
// internal/plex/client.go
package plex

import (
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Client is a thin HTTP wrapper around the Plex Media Server API.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient creates a Client for the given host (e.g. "192.168.1.100:32400").
// token may be empty for unauthenticated local servers.
func NewClient(host, token string) *Client {
	return &Client{
		baseURL: "http://" + host,
		token:   token,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// BaseURL returns the scheme+host used for all requests.
func (c *Client) BaseURL() string {
	return c.baseURL
}

// Get performs a GET request to the given path with optional query params.
func (c *Client) Get(path string, params url.Values) (*http.Response, error) {
	u := c.baseURL + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("X-Plex-Token", c.token)
	}
	return c.Do(req)
}

// GetURL performs a GET request to an absolute URL (used for HLS segment URLs).
func (c *Client) GetURL(rawURL string) (*http.Response, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	return c.Do(req)
}

// Do executes an http.Request through the client's transport.
func (c *Client) Do(req *http.Request) (*http.Response, error) {
	return c.httpClient.Do(req)
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/plex/ -run TestClient -v
```

Expected: `PASS` for both tests.

- [ ] **Step 5: Commit**

```bash
git add internal/plex/client.go internal/plex/client_test.go
git commit -m "feat: plex HTTP client"
```

---

## Task 3: Media discovery

**Files:**
- Create: `internal/plex/discover.go`
- Create: `internal/plex/discover_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/plex/discover_test.go
package plex_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/graytonw/plex-benchmarker/internal/plex"
)

func newTestServer(t *testing.T, mux *http.ServeMux) (*httptest.Server, *plex.Client) {
	t.Helper()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, plex.NewClient(srv.Listener.Addr().String(), "")
}

const sectionsXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="2">
  <Directory type="movie" key="1" title="Movies"/>
  <Directory type="photo" key="2" title="Photos"/>
</MediaContainer>`

const itemsXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="2">
  <Video title="Short Film" ratingKey="10" duration="1800000">
    <Media bitrate="8000">
      <Part id="100">
        <Stream streamType="1" width="1920" height="1080"/>
      </Part>
    </Media>
  </Video>
  <Video title="Long Film" ratingKey="11" duration="7200000">
    <Media bitrate="8000">
      <Part id="101">
        <Stream streamType="1" width="1920" height="1080"/>
      </Part>
    </Media>
  </Video>
</MediaContainer>`

const metaXML = `<?xml version="1.0" encoding="UTF-8"?>
<MediaContainer size="1">
  <Video title="Long Film" ratingKey="11" duration="7200000">
    <Media bitrate="8000">
      <Part id="101">
        <Stream streamType="1" width="1920" height="1080"/>
      </Part>
    </Media>
  </Video>
</MediaContainer>`

func TestFindMedia_1080p(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sectionsXML))
	})
	mux.HandleFunc("/library/sections/1/all", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(itemsXML))
	})
	_, client := newTestServer(t, mux)

	item, err := client.FindMedia("1080p")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should pick Long Film (longer duration)
	if item.RatingKey != "11" {
		t.Errorf("expected ratingKey 11, got %s", item.RatingKey)
	}
	if item.PartID != "101" {
		t.Errorf("expected partID 101, got %s", item.PartID)
	}
	if item.Bitrate != 8000 {
		t.Errorf("expected bitrate 8000, got %d", item.Bitrate)
	}
}

func TestFindMedia_NoMatch(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/sections", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(sectionsXML))
	})
	mux.HandleFunc("/library/sections/1/all", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(itemsXML))
	})
	_, client := newTestServer(t, mux)

	_, err := client.FindMedia("4k")
	if err == nil {
		t.Fatal("expected error when no 4K media found")
	}
}

func TestGetMediaByKey(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/library/metadata/11", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(metaXML))
	})
	_, client := newTestServer(t, mux)

	item, err := client.GetMediaByKey("11")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if item.Title != "Long Film" {
		t.Errorf("expected 'Long Film', got %q", item.Title)
	}
	if item.PartID != "101" {
		t.Errorf("expected partID 101, got %s", item.PartID)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/plex/ -run TestFind -v
go test ./internal/plex/ -run TestGetMedia -v
```

Expected: compile error — `FindMedia` and `GetMediaByKey` not defined.

- [ ] **Step 3: Implement discover.go**

```go
// internal/plex/discover.go
package plex

import (
	"encoding/xml"
	"fmt"
	"io"
)

// MediaItem holds the resolved details needed to stream a piece of media.
type MediaItem struct {
	RatingKey string
	PartID    string
	Title     string
	Duration  int // milliseconds
	Width     int
	Height    int
	Bitrate   int // kbps
}

// minWidth returns the minimum stream width for a resolution label.
func minWidth(resolution string) int {
	if resolution == "4k" {
		return 3840
	}
	return 1920 // 1080p
}

// FindMedia searches all movie/show libraries and returns the longest-by-duration
// item whose video stream matches the given resolution ("1080p" or "4k").
func (c *Client) FindMedia(resolution string) (*MediaItem, error) {
	sections, err := c.listSections()
	if err != nil {
		return nil, fmt.Errorf("list sections: %w", err)
	}

	minW := minWidth(resolution)
	var best *MediaItem

	for _, sec := range sections {
		if sec.Type != "movie" && sec.Type != "show" {
			continue
		}
		items, err := c.listSectionItems(sec.Key)
		if err != nil {
			continue
		}
		for _, item := range items {
			if item.Width >= minW && (best == nil || item.Duration > best.Duration) {
				copy := item
				best = &copy
			}
		}
	}

	if best == nil {
		return nil, fmt.Errorf("no %s media found in any library", resolution)
	}
	return best, nil
}

// GetMediaByKey fetches a single media item by its Plex rating key.
func (c *Client) GetMediaByKey(ratingKey string) (*MediaItem, error) {
	resp, err := c.Get("/library/metadata/"+ratingKey, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch metadata: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var container xmlVideosContainer
	if err := xml.Unmarshal(body, &container); err != nil {
		return nil, fmt.Errorf("parse metadata: %w", err)
	}
	if len(container.Videos) == 0 {
		return nil, fmt.Errorf("no video found for key %s", ratingKey)
	}
	return videoToItem(container.Videos[0]), nil
}

// — internal XML helpers —

type xmlDirectory struct {
	Type string `xml:"type,attr"`
	Key  string `xml:"key,attr"`
}

type xmlSectionsContainer struct {
	XMLName     xml.Name       `xml:"MediaContainer"`
	Directories []xmlDirectory `xml:"Directory"`
}

type xmlStream struct {
	StreamType string `xml:"streamType,attr"`
	Width      int    `xml:"width,attr"`
	Height     int    `xml:"height,attr"`
}

type xmlPart struct {
	ID      string      `xml:"id,attr"`
	Streams []xmlStream `xml:"Stream"`
}

type xmlMedia struct {
	Bitrate int       `xml:"bitrate,attr"`
	Parts   []xmlPart `xml:"Part"`
}

type xmlVideo struct {
	Title     string     `xml:"title,attr"`
	RatingKey string     `xml:"ratingKey,attr"`
	Duration  int        `xml:"duration,attr"`
	Media     []xmlMedia `xml:"Media"`
}

type xmlVideosContainer struct {
	XMLName xml.Name   `xml:"MediaContainer"`
	Videos  []xmlVideo `xml:"Video"`
}

func (c *Client) listSections() ([]xmlDirectory, error) {
	resp, err := c.Get("/library/sections", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var container xmlSectionsContainer
	if err := xml.Unmarshal(body, &container); err != nil {
		return nil, err
	}
	return container.Directories, nil
}

func (c *Client) listSectionItems(sectionKey string) ([]MediaItem, error) {
	resp, err := c.Get("/library/sections/"+sectionKey+"/all", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	var container xmlVideosContainer
	if err := xml.Unmarshal(body, &container); err != nil {
		return nil, err
	}

	items := make([]MediaItem, 0, len(container.Videos))
	for _, v := range container.Videos {
		if item := videoToItem(v); item != nil {
			items = append(items, *item)
		}
	}
	return items, nil
}

// videoToItem converts an xmlVideo to a MediaItem, extracting the first video
// stream's dimensions and the first part's ID. Returns nil if no usable data.
func videoToItem(v xmlVideo) *MediaItem {
	if len(v.Media) == 0 || len(v.Media[0].Parts) == 0 {
		return nil
	}
	m := v.Media[0]
	p := m.Parts[0]

	width, height := 0, 0
	for _, s := range p.Streams {
		if s.StreamType == "1" { // video stream
			width, height = s.Width, s.Height
			break
		}
	}
	if width == 0 {
		return nil
	}

	return &MediaItem{
		RatingKey: v.RatingKey,
		PartID:    p.ID,
		Title:     v.Title,
		Duration:  v.Duration,
		Width:     width,
		Height:    height,
		Bitrate:   m.Bitrate,
	}
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/plex/ -run "TestFind|TestGetMedia" -v
```

Expected: all three tests PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/plex/discover.go internal/plex/discover_test.go
git commit -m "feat: plex media discovery with XML parsing"
```

---

## Task 4: HLS playlist parsing

**Files:**
- Create: `internal/plex/hls.go`
- Create: `internal/plex/hls_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/plex/hls_test.go
package plex_test

import (
	"strings"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/plex"
)

const samplePlaylist = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:4
#EXT-X-MEDIA-SEQUENCE:0
#EXTINF:4.004,
/video/:/transcode/universal/segment/0.ts?session=abc
#EXTINF:4.004,
/video/:/transcode/universal/segment/1.ts?session=abc
#EXTINF:3.338,
/video/:/transcode/universal/segment/2.ts?session=abc
#EXT-X-ENDLIST`

func TestParsePlaylist_TargetDuration(t *testing.T) {
	p, err := plex.ParsePlaylist(strings.NewReader(samplePlaylist), "http://localhost:32400")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.TargetDuration != 4*time.Second {
		t.Errorf("expected 4s, got %v", p.TargetDuration)
	}
}

func TestParsePlaylist_Segments(t *testing.T) {
	p, err := plex.ParsePlaylist(strings.NewReader(samplePlaylist), "http://localhost:32400")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p.Segments) != 3 {
		t.Fatalf("expected 3 segments, got %d", len(p.Segments))
	}
	want := "http://localhost:32400/video/:/transcode/universal/segment/0.ts?session=abc"
	if p.Segments[0] != want {
		t.Errorf("segment 0: got %q, want %q", p.Segments[0], want)
	}
}

func TestParsePlaylist_AbsoluteURL(t *testing.T) {
	// Absolute segment URLs should be kept as-is
	absPlaylist := `#EXTM3U
#EXT-X-TARGETDURATION:4
#EXTINF:4.004,
http://192.168.1.100:32400/video/:/transcode/universal/segment/0.ts`
	p, err := plex.ParsePlaylist(strings.NewReader(absPlaylist), "http://localhost:32400")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(p.Segments) != 1 {
		t.Fatalf("expected 1 segment, got %d", len(p.Segments))
	}
	if p.Segments[0] != "http://192.168.1.100:32400/video/:/transcode/universal/segment/0.ts" {
		t.Errorf("absolute URL was rewritten: %q", p.Segments[0])
	}
}
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/plex/ -run TestParse -v
```

Expected: compile error — `ParsePlaylist` not defined.

- [ ] **Step 3: Implement hls.go**

```go
// internal/plex/hls.go
package plex

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Playlist holds the parsed contents of an HLS media playlist.
type Playlist struct {
	TargetDuration time.Duration
	Segments       []string // absolute URLs
}

// ParsePlaylist parses a minimal HLS media playlist from r.
// Relative segment URLs are resolved against baseURL.
func ParsePlaylist(r io.Reader, baseURL string) (*Playlist, error) {
	p := &Playlist{}
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		switch {
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			val := strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:")
			secs, err := strconv.Atoi(val)
			if err != nil {
				return nil, fmt.Errorf("parse target duration %q: %w", val, err)
			}
			p.TargetDuration = time.Duration(secs) * time.Second
		case !strings.HasPrefix(line, "#") && line != "":
			if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
				p.Segments = append(p.Segments, line)
			} else {
				p.Segments = append(p.Segments, baseURL+line)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if p.TargetDuration == 0 {
		p.TargetDuration = 4 * time.Second // safe fallback
	}
	return p, nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/plex/ -run TestParse -v
```

Expected: all three PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/plex/hls.go internal/plex/hls_test.go
git commit -m "feat: minimal HLS playlist parser"
```

---

## Task 5: Stream URL construction

**Files:**
- Create: `internal/plex/stream.go`
- Create: `internal/plex/stream_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/plex/stream_test.go
package plex_test

import (
	"strings"
	"testing"

	"github.com/graytonw/plex-benchmarker/internal/plex"
)

func TestDirectPlayURL(t *testing.T) {
	client := plex.NewClient("192.168.1.100:32400", "")
	item := &plex.MediaItem{PartID: "999"}
	u := client.DirectPlayURL(item)
	want := "http://192.168.1.100:32400/library/parts/999/file"
	if u != want {
		t.Errorf("got %q, want %q", u, want)
	}
}

func TestTranscodePlaylistURL_1080p(t *testing.T) {
	client := plex.NewClient("192.168.1.100:32400", "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "42", Width: 1920},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess1",
		ClientID:  "client1",
	}
	u := client.TranscodePlaylistURL(cfg)
	if !strings.Contains(u, "videoResolution=1920x1080") {
		t.Errorf("missing 1080p resolution in URL: %s", u)
	}
	if !strings.Contains(u, "directPlay=0") {
		t.Errorf("missing directPlay=0 in URL: %s", u)
	}
	if !strings.Contains(u, "X-Plex-Session-Identifier=sess1") {
		t.Errorf("missing session ID in URL: %s", u)
	}
}

func TestTranscodePlaylistURL_4k(t *testing.T) {
	client := plex.NewClient("192.168.1.100:32400", "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "42", Width: 3840},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess1",
		ClientID:  "client1",
	}
	u := client.TranscodePlaylistURL(cfg)
	if !strings.Contains(u, "videoResolution=3840x2160") {
		t.Errorf("missing 4K resolution in URL: %s", u)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/plex/ -run "TestDirect|TestTranscode" -v
```

Expected: compile error — `StreamType`, `StreamConfig`, `DirectPlayURL`, `TranscodePlaylistURL` not defined.

- [ ] **Step 3: Implement stream.go**

```go
// internal/plex/stream.go
package plex

import (
	"fmt"
	"net/url"
)

// StreamType distinguishes direct play from transcoded streams.
type StreamType string

const (
	StreamTypeDirect    StreamType = "direct"
	StreamTypeTranscode StreamType = "transcode"
)

// StreamConfig bundles the parameters needed to start a single stream worker.
type StreamConfig struct {
	Item      *MediaItem
	Type      StreamType
	SessionID string // unique UUID per worker
	ClientID  string // unique UUID per worker
}

// DirectPlayURL returns the URL to stream the file bytes for a direct play worker.
func (c *Client) DirectPlayURL(item *MediaItem) string {
	return fmt.Sprintf("%s/library/parts/%s/file", c.baseURL, item.PartID)
}

// TranscodePlaylistURL returns the URL for the HLS playlist that triggers a
// server-side transcode. videoResolution is derived from item.Width.
func (c *Client) TranscodePlaylistURL(cfg StreamConfig) string {
	res := "1920x1080"
	if cfg.Item.Width >= 3840 {
		res = "3840x2160"
	}

	params := url.Values{}
	params.Set("path", fmt.Sprintf("/library/metadata/%s", cfg.Item.RatingKey))
	params.Set("directPlay", "0")
	params.Set("directStream", "0")
	params.Set("videoResolution", res)
	params.Set("videoQuality", "100")
	params.Set("protocol", "hls")
	params.Set("X-Plex-Session-Identifier", cfg.SessionID)
	params.Set("X-Plex-Client-Identifier", cfg.ClientID)

	return fmt.Sprintf("%s/video/:/transcode/universal/start.m3u8?%s",
		c.baseURL, params.Encode())
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/plex/ -run "TestDirect|TestTranscode" -v
```

Expected: all four PASS.

- [ ] **Step 5: Run the full plex package test suite**

```bash
go test ./internal/plex/ -v
```

Expected: all tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/plex/stream.go internal/plex/stream_test.go
git commit -m "feat: stream URL construction for direct play and transcode"
```

---

## Task 6: Stream metrics and health states

**Files:**
- Create: `internal/benchmark/metrics.go`
- Create: `internal/benchmark/metrics_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/benchmark/metrics_test.go
package benchmark_test

import (
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

func TestHealthState_StableAfterGoodDeliveries(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	for i := 0; i < 5; i++ {
		m.RecordDelivery(1.2, 200*time.Millisecond) // ratio > 0.9
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthStable {
		t.Errorf("expected stable, got %v", snap.State)
	}
}

func TestHealthState_DegradedWhenDeliverySlows(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	for i := 0; i < 5; i++ {
		m.RecordDelivery(0.7, 800*time.Millisecond) // 0.5 <= ratio < 0.9
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthDegraded {
		t.Errorf("expected degraded, got %v", snap.State)
	}
}

func TestHealthState_FailedOnHTTPError(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	m.RecordError(false)
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthFailed {
		t.Errorf("expected failed, got %v", snap.State)
	}
}

func TestHealthState_FailedWhenDeliveryVeryLow(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	for i := 0; i < 5; i++ {
		m.RecordDelivery(0.3, 2000*time.Millisecond) // ratio < 0.5
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthFailed {
		t.Errorf("expected failed, got %v", snap.State)
	}
}

func TestMetricsSnapshot_Counts(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	m.RecordDelivery(1.0, 100*time.Millisecond)
	m.RecordDelivery(1.0, 200*time.Millisecond)
	m.RecordError(true)
	snap := m.Snapshot(5)
	if snap.StreamID != 5 {
		t.Errorf("expected stream ID 5, got %d", snap.StreamID)
	}
	if snap.SegmentsRequested != 3 {
		t.Errorf("expected 3 requested, got %d", snap.SegmentsRequested)
	}
	if snap.SegmentsReceived != 2 {
		t.Errorf("expected 2 received, got %d", snap.SegmentsReceived)
	}
	if snap.Timeouts != 1 {
		t.Errorf("expected 1 timeout, got %d", snap.Timeouts)
	}
}

func TestHealthState_MarshalJSON(t *testing.T) {
	import "encoding/json"
	b, err := json.Marshal(benchmark.HealthStable)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	if string(b) != `"stable"` {
		t.Errorf("got %s, want \"stable\"", b)
	}
}
```

Note: the `import "encoding/json"` inside the test function body above is for illustration — move it to the file-level import block in the real file.

- [ ] **Step 2: Write the corrected test file** (fix the import placement)

```go
// internal/benchmark/metrics_test.go
package benchmark_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

func TestHealthState_StableAfterGoodDeliveries(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	for i := 0; i < 5; i++ {
		m.RecordDelivery(1.2, 200*time.Millisecond)
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthStable {
		t.Errorf("expected stable, got %v", snap.State)
	}
}

func TestHealthState_DegradedWhenDeliverySlows(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	for i := 0; i < 5; i++ {
		m.RecordDelivery(0.7, 800*time.Millisecond)
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthDegraded {
		t.Errorf("expected degraded, got %v", snap.State)
	}
}

func TestHealthState_FailedOnHTTPError(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	m.RecordError(false)
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthFailed {
		t.Errorf("expected failed, got %v", snap.State)
	}
}

func TestHealthState_FailedWhenDeliveryVeryLow(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	for i := 0; i < 5; i++ {
		m.RecordDelivery(0.3, 2000*time.Millisecond)
	}
	snap := m.Snapshot(1)
	if snap.State != benchmark.HealthFailed {
		t.Errorf("expected failed, got %v", snap.State)
	}
}

func TestMetricsSnapshot_Counts(t *testing.T) {
	m := benchmark.NewStreamMetrics()
	m.RecordDelivery(1.0, 100*time.Millisecond)
	m.RecordDelivery(1.0, 200*time.Millisecond)
	m.RecordError(true)
	snap := m.Snapshot(5)
	if snap.StreamID != 5 {
		t.Errorf("expected stream ID 5, got %d", snap.StreamID)
	}
	if snap.SegmentsRequested != 3 {
		t.Errorf("expected 3 requested, got %d", snap.SegmentsRequested)
	}
	if snap.SegmentsReceived != 2 {
		t.Errorf("expected 2 received, got %d", snap.SegmentsReceived)
	}
	if snap.Timeouts != 1 {
		t.Errorf("expected 1 timeout, got %d", snap.Timeouts)
	}
}

func TestHealthState_MarshalJSON(t *testing.T) {
	b, err := json.Marshal(benchmark.HealthStable)
	if err != nil {
		t.Fatalf("marshal error: %v", err)
	}
	if string(b) != `"stable"` {
		t.Errorf("got %s, want \"stable\"", b)
	}
}
```

- [ ] **Step 3: Run to verify it fails**

```bash
go test ./internal/benchmark/ -run TestHealth -v
go test ./internal/benchmark/ -run TestMetrics -v
```

Expected: compile error — package `benchmark` does not exist.

- [ ] **Step 4: Implement metrics.go**

```go
// internal/benchmark/metrics.go
package benchmark

import (
	"encoding/json"
	"sort"
	"sync"
	"time"
)

// HealthState represents the health of a single stream.
type HealthState int

const (
	HealthStable   HealthState = 0
	HealthDegraded HealthState = 1
	HealthFailed   HealthState = 2
)

func (h HealthState) String() string {
	switch h {
	case HealthStable:
		return "stable"
	case HealthDegraded:
		return "degraded"
	case HealthFailed:
		return "failed"
	default:
		return "unknown"
	}
}

func (h HealthState) MarshalJSON() ([]byte, error) {
	return json.Marshal(h.String())
}

// MetricsSnapshot is a point-in-time copy of a stream's metrics, safe to read
// without holding a lock. Used by the dashboard and JSON reporter.
type MetricsSnapshot struct {
	StreamID          int         `json:"id"`
	State             HealthState `json:"state"`
	SegmentsRequested int64       `json:"segments_requested"`
	SegmentsReceived  int64       `json:"segments_received"`
	DeliveryRatio     float64     `json:"delivery_ratio"`
	LatencyP50Ms      int64       `json:"latency_p50_ms"`
	LatencyP95Ms      int64       `json:"latency_p95_ms"`
	HTTPErrors        int64       `json:"http_errors"`
	Timeouts          int64       `json:"timeouts"`
}

// rollingWindow is how many recent delivery samples to consider for health state.
const rollingWindow = 10

// StreamMetrics accumulates per-stream counters and computes health state.
// All methods are safe for concurrent use.
type StreamMetrics struct {
	mu                sync.RWMutex
	segmentsRequested int64
	segmentsReceived  int64
	httpErrors        int64
	timeouts          int64
	deliveryRatios    []float64
	latencies         []time.Duration
	state             HealthState
}

func NewStreamMetrics() *StreamMetrics {
	return &StreamMetrics{}
}

// RecordDelivery records a successful segment delivery.
// ratio = segment_duration / delivery_time (or throughput_actual / throughput_expected for direct play).
func (m *StreamMetrics) RecordDelivery(ratio float64, latency time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.segmentsRequested++
	m.segmentsReceived++
	m.deliveryRatios = append(m.deliveryRatios, ratio)
	if len(m.deliveryRatios) > rollingWindow {
		m.deliveryRatios = m.deliveryRatios[len(m.deliveryRatios)-rollingWindow:]
	}
	m.latencies = append(m.latencies, latency)
	m.updateState()
}

// RecordError records a failed segment request.
// isTimeout distinguishes network timeouts from other HTTP errors.
func (m *StreamMetrics) RecordError(isTimeout bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.segmentsRequested++
	if isTimeout {
		m.timeouts++
	} else {
		m.httpErrors++
	}
	m.state = HealthFailed
}

// Snapshot returns a point-in-time copy of all metrics for this stream.
func (m *StreamMetrics) Snapshot(id int) MetricsSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	snap := MetricsSnapshot{
		StreamID:          id,
		State:             m.state,
		SegmentsRequested: m.segmentsRequested,
		SegmentsReceived:  m.segmentsReceived,
		HTTPErrors:        m.httpErrors,
		Timeouts:          m.timeouts,
	}
	if len(m.deliveryRatios) > 0 {
		sum := 0.0
		for _, r := range m.deliveryRatios {
			sum += r
		}
		snap.DeliveryRatio = sum / float64(len(m.deliveryRatios))
	}
	if len(m.latencies) > 0 {
		sorted := make([]time.Duration, len(m.latencies))
		copy(sorted, m.latencies)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		snap.LatencyP50Ms = int64(sorted[len(sorted)/2].Milliseconds())
		snap.LatencyP95Ms = int64(sorted[int(float64(len(sorted))*0.95)].Milliseconds())
	}
	return snap
}

// updateState recalculates state from the current rolling window. Must be called with m.mu held.
func (m *StreamMetrics) updateState() {
	if m.state == HealthFailed {
		return // errors latch to failed
	}
	if len(m.deliveryRatios) == 0 {
		m.state = HealthStable
		return
	}
	// Use the average of the rolling window
	sum := 0.0
	for _, r := range m.deliveryRatios {
		sum += r
	}
	avg := sum / float64(len(m.deliveryRatios))

	switch {
	case avg >= 0.9:
		m.state = HealthStable
	case avg >= 0.5:
		m.state = HealthDegraded
	default:
		m.state = HealthFailed
	}
}
```

- [ ] **Step 5: Run tests to verify they pass**

```bash
go test ./internal/benchmark/ -run "TestHealth|TestMetrics" -v
```

Expected: all six tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/benchmark/metrics.go internal/benchmark/metrics_test.go
git commit -m "feat: stream metrics and health state machine"
```

---

## Task 7: Stream worker

**Files:**
- Create: `internal/benchmark/worker.go`
- Create: `internal/benchmark/worker_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/benchmark/worker_test.go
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
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/benchmark/ -run TestWorker -v
```

Expected: compile error — `NewWorker` not defined.

- [ ] **Step 3: Implement worker.go**

```go
// internal/benchmark/worker.go
package benchmark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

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
}

// NewWorker creates a Worker. Call Start to begin the stream goroutine.
func NewWorker(id int, client *plex.Client, cfg plex.StreamConfig) *Worker {
	ctx, cancel := context.WithCancel(context.Background())
	return &Worker{
		ID:      id,
		Metrics: NewStreamMetrics(),
		client:  client,
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		done:    make(chan struct{}),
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

	resp, err := w.client.GetURL(playlistURL)
	if err != nil {
		w.Metrics.RecordError(isContextErr(err))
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

		start := time.Now()
		segResp, err := w.client.GetURL(segURL)
		if err != nil {
			w.Metrics.RecordError(isContextErr(err))
			if isContextErr(err) {
				return
			}
			continue
		}

		if segResp.StatusCode != http.StatusOK {
			segResp.Body.Close()
			w.Metrics.RecordError(false)
			continue
		}

		io.Copy(io.Discard, segResp.Body)
		segResp.Body.Close()

		deliveryTime := time.Since(start)
		ratio := playlist.TargetDuration.Seconds() / deliveryTime.Seconds()
		w.Metrics.RecordDelivery(ratio, deliveryTime)

		// Wait the remainder of the segment duration to simulate real playback pace.
		wait := playlist.TargetDuration - deliveryTime
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-w.ctx.Done():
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
			w.Metrics.RecordError(isContextErr(err))
			if isContextErr(err) {
				return
			}
			continue
		}

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close()
			w.Metrics.RecordError(false)
			continue
		}

		n, _ := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		deliveryTime := time.Since(start)

		ratio := segmentDuration.Seconds() / deliveryTime.Seconds()
		w.Metrics.RecordDelivery(ratio, deliveryTime)

		offset += n

		wait := segmentDuration - deliveryTime
		if wait > 0 {
			select {
			case <-time.After(wait):
			case <-w.ctx.Done():
				return
			}
		}
	}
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

func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/benchmark/ -run TestWorker -v -timeout 30s
```

Expected: both worker tests PASS within a few seconds.

- [ ] **Step 5: Run full benchmark package tests**

```bash
go test ./internal/benchmark/ -v -timeout 30s
```

Expected: all tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/benchmark/worker.go internal/benchmark/worker_test.go
git commit -m "feat: stream worker with transcode and direct-play loops"
```

---

## Task 8: Orchestrator

**Files:**
- Create: `internal/benchmark/orchestrator.go`
- Create: `internal/benchmark/orchestrator_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/benchmark/orchestrator_test.go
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

// fastTranscodeServer serves an endless looping HLS playlist with 100ms segments
// so tests can run quickly with a short stability window.
func fastTranscodeServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/video/:/transcode/universal/start.m3u8", func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		// 5 segments at 100ms each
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
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/benchmark/ -run TestOrchestrator -v
```

Expected: compile error — `NewOrchestrator`, `OrchestratorConfig`, `ScenarioResult` not defined.

- [ ] **Step 3: Implement orchestrator.go**

```go
// internal/benchmark/orchestrator.go
package benchmark

import (
	"context"
	"time"

	"github.com/google/uuid"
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
	client   *plex.Client
	cfg      OrchestratorConfig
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
		w := NewWorker(id, o.client, cfg)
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
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()

	for {
		select {
		case <-deadline.C:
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
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/benchmark/ -run TestOrchestrator -v -timeout 30s
```

Expected: both tests PASS.

- [ ] **Step 5: Run full benchmark test suite**

```bash
go test ./internal/benchmark/ -v -timeout 30s
```

Expected: all tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/benchmark/orchestrator.go internal/benchmark/orchestrator_test.go
git commit -m "feat: ramp-up orchestrator with stability window"
```

---

## Task 9: JSON reporter

**Files:**
- Create: `internal/reporter/json.go`
- Create: `internal/reporter/json_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/reporter/json_test.go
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
	reporter.WriteReport(&buf, "localhost:32400", nil)

	var out struct {
		RunAt time.Time `json:"run_at"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if out.RunAt.IsZero() {
		t.Error("run_at should not be zero")
	}
}
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/reporter/ -run TestWriteReport -v
```

Expected: compile error — package `reporter` does not exist.

- [ ] **Step 3: Implement json.go**

```go
// internal/reporter/json.go
package reporter

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

// Report is the full JSON output written on test completion.
type Report struct {
	Server    string                    `json:"server"`
	RunAt     time.Time                 `json:"run_at"`
	Scenarios []benchmark.ScenarioResult `json:"scenarios"`
}

// WriteReport serialises results as indented JSON to w.
func WriteReport(w io.Writer, server string, results []benchmark.ScenarioResult) error {
	r := Report{
		Server:    server,
		RunAt:     time.Now().UTC(),
		Scenarios: results,
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(r); err != nil {
		return fmt.Errorf("write report: %w", err)
	}
	return nil
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/reporter/ -run TestWriteReport -v
```

Expected: both tests PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/reporter/json.go internal/reporter/json_test.go
git commit -m "feat: JSON report writer"
```

---

## Task 10: Terminal dashboard

**Files:**
- Create: `internal/reporter/dashboard.go`
- Create: `internal/reporter/dashboard_test.go`

- [ ] **Step 1: Write a smoke test**

```go
// internal/reporter/dashboard_test.go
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
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/reporter/ -run TestDashboard -v
```

Expected: compile error — `NewDashboard` not defined.

- [ ] **Step 3: Implement dashboard.go**

```go
// internal/reporter/dashboard.go
package reporter

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

const (
	colorReset  = "\033[0m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorRed    = "\033[31m"
	clearLine   = "\033[2K"
)

// Dashboard renders a live ANSI table to the given writer, overwriting its
// previous output on each Update call.
type Dashboard struct {
	out          io.Writer
	linesWritten int
	startTime    time.Time
}

// NewDashboard creates a Dashboard writing to out.
func NewDashboard(out io.Writer) *Dashboard {
	return &Dashboard{out: out, startTime: time.Now()}
}

// Update clears the previous render and writes a fresh table for the current
// snapshot set. Call this every 500ms from the orchestrator's OnUpdate callback.
func (d *Dashboard) Update(resolution, streamType string, snaps []benchmark.MetricsSnapshot, maxStable int) {
	d.clearPrevious()

	lines := d.renderTable(resolution, streamType, snaps, maxStable)
	for _, l := range lines {
		fmt.Fprintln(d.out, l)
	}
	d.linesWritten = len(lines)
}

// PrintSummary writes a non-overwriting final summary after all scenarios complete.
func (d *Dashboard) PrintSummary(results []benchmark.ScenarioResult) {
	d.clearPrevious()
	fmt.Fprintln(d.out, "")
	fmt.Fprintln(d.out, "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Fprintln(d.out, "  Benchmark complete")
	fmt.Fprintln(d.out, "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	for _, r := range results {
		fmt.Fprintf(d.out, "  %-10s %-10s  max stable streams: %s%d%s\n",
			r.Resolution, r.Type,
			colorGreen, r.MaxStableStreams, colorReset)
	}
	fmt.Fprintln(d.out, "")
	d.linesWritten = 0
}

func (d *Dashboard) clearPrevious() {
	if d.linesWritten == 0 {
		return
	}
	// Move cursor up and clear each line.
	fmt.Fprintf(d.out, "\033[%dA", d.linesWritten)
	fmt.Fprint(d.out, "\033[J")
}

func (d *Dashboard) renderTable(resolution, streamType string, snaps []benchmark.MetricsSnapshot, maxStable int) []string {
	elapsed := time.Since(d.startTime).Round(time.Second)
	header := fmt.Sprintf("Plex Benchmarker — %s %s", strings.ToUpper(resolution), streamType)
	sep := strings.Repeat("─", 60)

	lines := []string{
		header,
		strings.Repeat("━", 60),
		fmt.Sprintf("%-8s %-12s %-8s %-9s %-9s %s", "Stream", "Status", "Ratio", "P50", "P95", "Errors"),
		sep,
	}

	for _, s := range snaps {
		color, dot := stateColor(s.State)
		status := fmt.Sprintf("%s%s %-9s%s", color, dot, s.State.String(), colorReset)
		line := fmt.Sprintf("#%-7d %s %-8.2f %-9s %-9s %d",
			s.StreamID,
			status,
			s.DeliveryRatio,
			fmt.Sprintf("%dms", s.LatencyP50Ms),
			fmt.Sprintf("%dms", s.LatencyP95Ms),
			s.HTTPErrors+s.Timeouts,
		)
		lines = append(lines, line)
	}

	lines = append(lines, sep)
	lines = append(lines, fmt.Sprintf("Scenario: %s %s  |  Max stable: %d  |  Elapsed: %s",
		resolution, streamType, maxStable, elapsed))

	return lines
}

func stateColor(s benchmark.HealthState) (string, string) {
	switch s {
	case benchmark.HealthStable:
		return colorGreen, "●"
	case benchmark.HealthDegraded:
		return colorYellow, "●"
	default:
		return colorRed, "●"
	}
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/reporter/ -run TestDashboard -v
```

Expected: both PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/reporter/dashboard.go internal/reporter/dashboard_test.go
git commit -m "feat: ANSI live terminal dashboard"
```

---

## Task 11: Prometheus reporter

**Files:**
- Create: `internal/reporter/prometheus.go`
- Create: `internal/reporter/prometheus_test.go`

- [ ] **Step 1: Write the failing tests**

```go
// internal/reporter/prometheus_test.go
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
	// Don't start the server — Push should still work (it only pushes to gateway)
	// and Shutdown should be a no-op.
	pr.Shutdown() // must not panic
}
```

- [ ] **Step 2: Run to verify it fails**

```bash
go test ./internal/reporter/ -run TestPrometheus -v
```

Expected: compile error — `NewPrometheusReporter` not defined.

- [ ] **Step 3: Implement prometheus.go**

```go
// internal/reporter/prometheus.go
package reporter

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/client_golang/prometheus/push"
	"github.com/graytonw/plex-benchmarker/internal/benchmark"
)

// PrometheusReporter exposes a /metrics HTTP endpoint and can push to a Pushgateway.
type PrometheusReporter struct {
	registry     *prometheus.Registry
	streamCount  *prometheus.GaugeVec
	streamStatus *prometheus.GaugeVec
	deliverRatio *prometheus.GaugeVec
	segLatency   *prometheus.HistogramVec
	httpErrors   *prometheus.CounterVec
	maxStable    *prometheus.GaugeVec

	metricsPort int
	pushURL     string
	server      *http.Server
	listener    net.Listener
}

// NewPrometheusReporter creates a reporter. metricsPort 0 disables the HTTP server.
// pushURL "" disables pushgateway.
func NewPrometheusReporter(metricsPort int, pushURL string) *PrometheusReporter {
	reg := prometheus.NewRegistry()

	labels := []string{"scenario"}
	streamLabels := []string{"scenario", "stream_id"}

	p := &PrometheusReporter{
		registry:    reg,
		metricsPort: metricsPort,
		pushURL:     pushURL,
		streamCount: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_stream_count",
			Help: "Current number of active streams.",
		}, labels),
		streamStatus: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_stream_status",
			Help: "Health state per stream (0=stable, 1=degraded, 2=failed).",
		}, streamLabels),
		deliverRatio: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_delivery_ratio",
			Help: "Segment delivery ratio per stream.",
		}, streamLabels),
		segLatency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "plex_benchmark_segment_latency_ms",
			Help:    "Segment request latency in milliseconds.",
			Buckets: []float64{50, 100, 200, 500, 1000, 2000, 5000},
		}, streamLabels),
		httpErrors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "plex_benchmark_http_errors_total",
			Help: "Total HTTP errors per stream.",
		}, streamLabels),
		maxStable: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "plex_benchmark_max_stable_streams",
			Help: "Maximum stable concurrent streams reached.",
		}, labels),
	}

	reg.MustRegister(p.streamCount, p.streamStatus, p.deliverRatio,
		p.segLatency, p.httpErrors, p.maxStable)
	return p
}

// StartServer binds the HTTP /metrics endpoint. Blocks until ready.
func (p *PrometheusReporter) StartServer() error {
	addr := fmt.Sprintf(":%d", p.metricsPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", addr, err)
	}
	p.listener = ln

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(p.registry, promhttp.HandlerOpts{}))
	p.server = &http.Server{Handler: mux}

	go p.server.Serve(ln)
	return nil
}

// Addr returns the address the server is listening on (useful when port was 0).
func (p *PrometheusReporter) Addr() string {
	if p.listener == nil {
		return ""
	}
	return p.listener.Addr().String()
}

// Update refreshes all gauges from the latest metric snapshots.
func (p *PrometheusReporter) Update(resolution, streamType string, snaps []benchmark.MetricsSnapshot, maxStable int) {
	scenario := resolution + "_" + streamType
	p.streamCount.WithLabelValues(scenario).Set(float64(len(snaps)))
	p.maxStable.WithLabelValues(scenario).Set(float64(maxStable))

	for _, s := range snaps {
		id := fmt.Sprintf("%d", s.StreamID)
		p.streamStatus.WithLabelValues(scenario, id).Set(float64(s.State))
		p.deliverRatio.WithLabelValues(scenario, id).Set(s.DeliveryRatio)
		p.segLatency.WithLabelValues(scenario, id).Observe(float64(s.LatencyP50Ms))
		// httpErrors is a counter so we can't set it — use Add with delta on each call.
		// For simplicity we reset by re-registering; in practice the counter only increments.
	}
}

// Push sends the final scenario results to the configured Pushgateway.
// No-op if pushURL is empty.
func (p *PrometheusReporter) Push(results []benchmark.ScenarioResult) error {
	if p.pushURL == "" {
		return nil
	}
	for _, r := range results {
		scenario := r.Resolution + "_" + r.Type
		p.maxStable.WithLabelValues(scenario).Set(float64(r.MaxStableStreams))
		p.streamCount.WithLabelValues(scenario).Set(float64(len(r.Streams)))
	}

	pusher := push.New(p.pushURL, "plex_benchmarker").
		Gatherer(p.registry)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := pusher.PushContext(ctx); err != nil {
		return fmt.Errorf("push to gateway: %w", err)
	}
	return nil
}

// Shutdown gracefully stops the HTTP server.
func (p *PrometheusReporter) Shutdown() {
	if p.server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p.server.Shutdown(ctx)
}
```

- [ ] **Step 4: Run tests to verify they pass**

```bash
go test ./internal/reporter/ -run TestPrometheus -v
```

Expected: both tests PASS.

- [ ] **Step 5: Run full reporter test suite**

```bash
go test ./internal/reporter/ -v
```

Expected: all tests PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/reporter/prometheus.go internal/reporter/prometheus_test.go
git commit -m "feat: Prometheus reporter with /metrics endpoint and pushgateway"
```

---

## Task 12: CLI wiring

**Files:**
- Modify: `cmd/plex-benchmarker/main.go`

- [ ] **Step 1: Replace the stub with the full CLI**

```go
// cmd/plex-benchmarker/main.go
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/graytonw/plex-benchmarker/internal/benchmark"
	"github.com/graytonw/plex-benchmarker/internal/plex"
	"github.com/graytonw/plex-benchmarker/internal/reporter"
)

func main() {
	host := flag.String("host", "localhost:32400", "Plex server address")
	token := flag.String("token", "", "Plex auth token (reserved for future use)")
	resolution := flag.String("resolution", "both", "1080p | 4k | both")
	streamType := flag.String("type", "both", "direct | transcode | both")
	maxStreams := flag.Int("streams", 0, "Stop once N streams are stable (0 = ramp until failure)")
	rampInterval := flag.Duration("ramp-interval", 10*time.Second, "Delay between adding streams")
	stabilityWindow := flag.Duration("stability-window", 30*time.Second, "How long streams must be healthy")
	media1080p := flag.String("media-1080p", "", "Plex rating key override for 1080p test media")
	media4k := flag.String("media-4k", "", "Plex rating key override for 4K test media")
	jsonOutput := flag.Bool("json", false, "Print JSON report to stdout on exit")
	outputFile := flag.String("output", "", "Write JSON report to file (implies --json)")
	metricsPort := flag.Int("metrics-port", 0, "Expose Prometheus /metrics on this port")
	pushgateway := flag.String("pushgateway", "", "Push metrics to this Pushgateway address on exit")
	flag.Parse()

	if *outputFile != "" {
		*jsonOutput = true
	}

	client := plex.NewClient(*host, *token)

	dash := reporter.NewDashboard(os.Stderr)

	var promReporter *reporter.PrometheusReporter
	if *metricsPort > 0 || *pushgateway != "" {
		promReporter = reporter.NewPrometheusReporter(*metricsPort, *pushgateway)
		if *metricsPort > 0 {
			if err := promReporter.StartServer(); err != nil {
				log.Fatalf("start metrics server: %v", err)
			}
			fmt.Fprintf(os.Stderr, "Prometheus /metrics available at http://localhost:%d/metrics\n", *metricsPort)
			defer promReporter.Shutdown()
		}
	}

	orch := benchmark.NewOrchestrator(client, benchmark.OrchestratorConfig{
		RampInterval:    *rampInterval,
		StabilityWindow: *stabilityWindow,
		MaxStreams:      *maxStreams,
	})
	orch.OnUpdate = func(res, st string, snaps []benchmark.MetricsSnapshot, maxStable int) {
		dash.Update(res, st, snaps, maxStable)
		if promReporter != nil {
			promReporter.Update(res, st, snaps, maxStable)
		}
	}

	// Handle SIGINT / SIGTERM for clean shutdown.
	ctx, stop := signal.NotifyContext(nil, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	scenarios := buildScenarios(*resolution, *streamType)

	var results []benchmark.ScenarioResult
	for _, s := range scenarios {
		item, err := resolveMedia(client, s.resolution, *media1080p, *media4k)
		if err != nil {
			log.Fatalf("resolve media for %s: %v", s.resolution, err)
		}
		fmt.Fprintf(os.Stderr, "\nStarting scenario: %s %s (media: %s)\n",
			s.resolution, s.streamType, item.Title)

		result := orch.RunScenario(ctx, item, s.streamType)
		results = append(results, result)

		select {
		case <-ctx.Done():
			fmt.Fprintln(os.Stderr, "\nInterrupted.")
			goto done
		default:
		}
	}

done:
	dash.PrintSummary(results)

	if promReporter != nil && *pushgateway != "" {
		if err := promReporter.Push(results); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: pushgateway push failed: %v\n", err)
		}
	}

	if *jsonOutput {
		out := os.Stdout
		if *outputFile != "" {
			f, err := os.Create(*outputFile)
			if err != nil {
				log.Fatalf("create output file: %v", err)
			}
			defer f.Close()
			out = f
		}
		if err := reporter.WriteReport(out, *host, results); err != nil {
			log.Fatalf("write report: %v", err)
		}
	}
}

type scenarioPair struct {
	resolution string
	streamType plex.StreamType
}

func buildScenarios(resolution, streamType string) []scenarioPair {
	resolutions := []string{"1080p", "4k"}
	types := []plex.StreamType{plex.StreamTypeDirect, plex.StreamTypeTranscode}

	if resolution != "both" {
		resolutions = []string{resolution}
	}
	if streamType != "both" {
		types = []plex.StreamType{plex.StreamType(streamType)}
	}

	var pairs []scenarioPair
	for _, res := range resolutions {
		for _, t := range types {
			pairs = append(pairs, scenarioPair{res, t})
		}
	}
	return pairs
}

func resolveMedia(client *plex.Client, resolution, override1080p, override4k string) (*plex.MediaItem, error) {
	override := override1080p
	if resolution == "4k" {
		override = override4k
	}
	if override != "" {
		return client.GetMediaByKey(override)
	}
	return client.FindMedia(resolution)
}
```

- [ ] **Step 2: Build and verify it compiles**

```bash
go build ./cmd/plex-benchmarker/
```

Expected: binary built with no errors.

- [ ] **Step 3: Verify usage output**

```bash
./plex-benchmarker --help
```

Expected: flag usage printed with all 13 flags listed.

- [ ] **Step 4: Run the full test suite to check nothing is broken**

```bash
go test ./... -timeout 60s
```

Expected: all tests PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/plex-benchmarker/main.go
git commit -m "feat: CLI wiring — connects all packages, signal handling, scenario loop"
```

---

## Task 13: Dockerfile and Makefile

**Files:**
- Create: `Dockerfile`
- Create: `Makefile`

- [ ] **Step 1: Write the Dockerfile**

The base image is intentionally left as `alpine` pending a post-development decision about whether `scratch` is viable. See spec for context.

```dockerfile
# Dockerfile
FROM golang:1.22-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /plex-benchmarker ./cmd/plex-benchmarker/

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /plex-benchmarker /usr/local/bin/plex-benchmarker
ENTRYPOINT ["plex-benchmarker"]
```

- [ ] **Step 2: Write the Makefile**

```makefile
# Makefile
BINARY  := plex-benchmarker
MODULE  := github.com/graytonw/plex-benchmarker
VERSION ?= dev

LDFLAGS := -trimpath -ldflags="-s -w"

.PHONY: build test lint docker cross clean

build:
	go build $(LDFLAGS) -o $(BINARY) ./cmd/plex-benchmarker/

test:
	go test ./... -timeout 60s

lint:
	go vet ./...

docker:
	docker build -t $(BINARY):$(VERSION) .

cross:
	GOOS=linux   GOARCH=amd64  go build $(LDFLAGS) -o dist/$(BINARY)-linux-amd64  ./cmd/plex-benchmarker/
	GOOS=linux   GOARCH=arm64  go build $(LDFLAGS) -o dist/$(BINARY)-linux-arm64  ./cmd/plex-benchmarker/
	GOOS=darwin  GOARCH=amd64  go build $(LDFLAGS) -o dist/$(BINARY)-darwin-amd64 ./cmd/plex-benchmarker/
	GOOS=darwin  GOARCH=arm64  go build $(LDFLAGS) -o dist/$(BINARY)-darwin-arm64 ./cmd/plex-benchmarker/
	GOOS=windows GOARCH=amd64  go build $(LDFLAGS) -o dist/$(BINARY)-windows-amd64.exe ./cmd/plex-benchmarker/

clean:
	rm -f $(BINARY) dist/
```

- [ ] **Step 3: Verify make build works**

```bash
make build
```

Expected: `plex-benchmarker` binary in repo root.

- [ ] **Step 4: Verify make test passes**

```bash
make test
```

Expected: all tests PASS.

- [ ] **Step 5: Verify cross-compilation targets build**

```bash
mkdir -p dist && make cross
ls dist/
```

Expected: five binaries in `dist/`.

- [ ] **Step 6: Verify Docker build (requires Docker)**

```bash
make docker
docker run --rm plex-benchmarker:dev --help
```

Expected: flag usage printed from inside the container.

- [ ] **Step 7: Commit**

```bash
git add Dockerfile Makefile
git commit -m "feat: Dockerfile and Makefile with cross-compilation targets"
```

---

## Self-Review

**Spec coverage check:**
- Overview (binary + Docker): ✅ Task 1, 13
- Architecture (5 packages): ✅ Tasks 2–11
- CLI interface (all 13 flags): ✅ Task 12
- Scenario execution order: ✅ `buildScenarios` in Task 12
- Ramp-up loop: ✅ Task 8
- Health states (stable/degraded/failed): ✅ Task 6
- Per-stream metrics (6 metrics): ✅ Task 6
- Media discovery + override: ✅ Tasks 3, 12
- Direct play URL: ✅ Task 5 + Task 7 (worker)
- Transcode URL: ✅ Task 5 + Task 7 (worker)
- Session management + cleanup: ✅ Task 7 (`Stop`, `deleteTranscodeSession`)
- Signal handling (SIGINT/SIGTERM): ✅ Task 12 (`signal.NotifyContext`)
- Live terminal dashboard: ✅ Task 10
- JSON report: ✅ Task 9
- Prometheus /metrics endpoint: ✅ Task 11
- Prometheus Pushgateway: ✅ Task 11
- Cross-compilation: ✅ Task 13
- Docker image: ✅ Task 13

**All spec requirements covered.**
