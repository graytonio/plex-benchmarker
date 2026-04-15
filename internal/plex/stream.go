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
	Item              *MediaItem
	Type              StreamType
	SessionID         string // unique UUID per worker
	ClientID          string // shared across all workers for a single benchmark run
	SessionIdentifier string // unique per stream (X-Plex-Session-Identifier)
	PlaybackSessionID string // unique per playback (X-Plex-Playback-Session-Id)
}

// DirectPlayURL returns the URL to stream the file bytes for a direct play worker.
// item must not be nil.
func (c *Client) DirectPlayURL(item *MediaItem) string {
	return fmt.Sprintf("%s/library/parts/%s/file", c.baseURL, item.PartID)
}

// dashParams returns the MPEG-DASH query parameters shared by the decision
// and manifest endpoints. These match what Plex Web sends when starting a
// DASH transcode session, which supports multiple concurrent streams.
func (c *Client) dashParams(cfg StreamConfig) url.Values {
	params := url.Values{}
	params.Set("hasMDE", "1")
	params.Set("path", fmt.Sprintf("/library/metadata/%s", cfg.Item.RatingKey))
	params.Set("mediaIndex", "0")
	params.Set("partIndex", "0")
	params.Set("protocol", "dash")
	params.Set("fastSeek", "1")
	params.Set("directPlay", "0")
	params.Set("directStream", "1")
	params.Set("directStreamAudio", "0")
	params.Set("mediaBufferSize", "102400")
	params.Set("session", cfg.SessionID)
	params.Set("X-Plex-Incomplete-Segments", "1")
	params.Set("X-Plex-Product", "Plex Web")
	params.Set("X-Plex-Version", "4.159.0")
	params.Set("X-Plex-Client-Identifier", cfg.ClientID)
	params.Set("X-Plex-Platform", "Firefox")
	params.Set("X-Plex-Platform-Version", "149.0")
	params.Set("X-Plex-Device", "Linux")
	params.Set("X-Plex-Device-Name", "Firefox")
	params.Set("X-Plex-Language", "en")
	if cfg.SessionIdentifier != "" {
		params.Set("X-Plex-Session-Identifier", cfg.SessionIdentifier)
	}
	if cfg.PlaybackSessionID != "" {
		params.Set("X-Plex-Playback-Session-Id", cfg.PlaybackSessionID)
	}
	return params
}

// TranscodeDecisionURL returns the URL for the /decision endpoint. Calling it
// before TranscodeDASHManifestURL registers the session as a new concurrent
// stream rather than a replacement for an existing session from the same client.
func (c *Client) TranscodeDecisionURL(cfg StreamConfig) string {
	return fmt.Sprintf("%s/video/:/transcode/universal/decision?%s",
		c.baseURL, c.dashParams(cfg).Encode())
}

// TranscodeDASHManifestURL returns the URL for the MPEG-DASH MPD manifest that
// triggers a server-side transcode. cfg.Item must not be nil. Unlike the HLS
// endpoint, DASH supports multiple concurrent sessions from the same client
// identifier, matching Plex Web browser behaviour.
func (c *Client) TranscodeDASHManifestURL(cfg StreamConfig) string {
	return fmt.Sprintf("%s/video/:/transcode/universal/start.mpd?%s",
		c.baseURL, c.dashParams(cfg).Encode())
}
