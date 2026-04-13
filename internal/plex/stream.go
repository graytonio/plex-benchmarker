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
// item must not be nil.
func (c *Client) DirectPlayURL(item *MediaItem) string {
	return fmt.Sprintf("%s/library/parts/%s/file", c.baseURL, item.PartID)
}

// TranscodePlaylistURL returns the URL for the HLS playlist that triggers a
// server-side transcode. videoResolution is derived from item.Width.
// cfg.Item must not be nil. The worker dispatches on cfg.Type before calling
// this method — the URL builder itself does not read cfg.Type.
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
