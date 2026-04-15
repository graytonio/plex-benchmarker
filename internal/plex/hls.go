package plex

import (
	"bufio"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Playlist holds the parsed contents of an HLS playlist.
type Playlist struct {
	TargetDuration time.Duration
	Segments       []string // absolute URLs (segments for media playlists, variant URLs for master playlists)
	IsEnd          bool     // true when #EXT-X-ENDLIST is present (VOD/complete media playlist)
	IsMaster       bool     // true when #EXT-X-STREAM-INF is present (master playlist)
}

// ParsePlaylist parses a minimal HLS playlist from r.
// playlistURL is the URL the playlist was fetched from; it is used as the
// base for resolving relative URLs via url.URL.Parse so that both
// absolute-path (/foo) and relative-path (session/foo) URLs work correctly.
func ParsePlaylist(r io.Reader, playlistURL string) (*Playlist, error) {
	base, err := url.Parse(playlistURL)
	if err != nil {
		return nil, fmt.Errorf("parse playlist URL %q: %w", playlistURL, err)
	}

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
		case line == "#EXT-X-ENDLIST":
			p.IsEnd = true
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			p.IsMaster = true
		case !strings.HasPrefix(line, "#") && line != "":
			resolved, err := base.Parse(line)
			if err != nil {
				return nil, fmt.Errorf("resolve URL %q against %q: %w", line, playlistURL, err)
			}
			p.Segments = append(p.Segments, resolved.String())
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
