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

func TestTranscodeDASHManifestURL_params(t *testing.T) {
	client := plex.NewClient("192.168.1.100:32400", "")
	cfg := plex.StreamConfig{
		Item:      &plex.MediaItem{RatingKey: "42", Width: 1920},
		Type:      plex.StreamTypeTranscode,
		SessionID: "sess1",
		ClientID:  "client1",
	}
	u := client.TranscodeDASHManifestURL(cfg)
	checks := map[string]string{
		"protocol=dash":                    "protocol",
		"directPlay=0":                     "directPlay",
		"directStream=1":                   "directStream",
		"directStreamAudio=0":              "directStreamAudio",
		"session=sess1":                    "session",
		"X-Plex-Client-Identifier=client1": "X-Plex-Client-Identifier",
		"start.mpd":                        "endpoint",
	}
	for substr, label := range checks {
		if !strings.Contains(u, substr) {
			t.Errorf("missing %s (%q) in URL: %s", label, substr, u)
		}
	}
}

func TestTranscodeDASHManifestURL_sessionIdentifiers(t *testing.T) {
	client := plex.NewClient("192.168.1.100:32400", "")
	cfg := plex.StreamConfig{
		Item:              &plex.MediaItem{RatingKey: "42", Width: 1920},
		Type:              plex.StreamTypeTranscode,
		SessionID:         "sess1",
		ClientID:          "client1",
		SessionIdentifier: "sessid1",
		PlaybackSessionID: "pbsess1",
	}
	u := client.TranscodeDASHManifestURL(cfg)
	if !strings.Contains(u, "X-Plex-Session-Identifier=sessid1") {
		t.Errorf("missing X-Plex-Session-Identifier in URL: %s", u)
	}
	if !strings.Contains(u, "X-Plex-Playback-Session-Id=pbsess1") {
		t.Errorf("missing X-Plex-Playback-Session-Id in URL: %s", u)
	}
}
