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
	if !strings.Contains(u, "directStream=0") {
		t.Errorf("missing directStream=0 in URL: %s", u)
	}
	if !strings.Contains(u, "X-Plex-Session-Identifier=sess1") {
		t.Errorf("missing session ID in URL: %s", u)
	}
	if !strings.Contains(u, "X-Plex-Client-Identifier=client1") {
		t.Errorf("missing client ID in URL: %s", u)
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
