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
	baseURL = strings.TrimRight(baseURL, "/")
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
