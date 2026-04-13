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

func TestParsePlaylist_FallbackDuration(t *testing.T) {
	p, err := plex.ParsePlaylist(strings.NewReader("#EXTM3U\n"), "http://h")
	if err != nil {
		t.Fatal(err)
	}
	if p.TargetDuration != 4*time.Second {
		t.Errorf("expected 4s fallback, got %v", p.TargetDuration)
	}
}
