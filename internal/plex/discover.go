package plex

import (
	"encoding/xml"
	"fmt"
	"io"
)

// plexStreamTypeVideo represents a video stream in Plex metadata
const plexStreamTypeVideo = 1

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
				it := item
				best = &it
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
	item := videoToItem(container.Videos[0])
	if item == nil {
		return nil, fmt.Errorf("video %s has no usable media or stream data", ratingKey)
	}
	return item, nil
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
	StreamType int `xml:"streamType,attr"`
	Width      int `xml:"width,attr"`
	Height     int `xml:"height,attr"`
}

type xmlPart struct {
	ID      string      `xml:"id,attr"`
	Streams []xmlStream `xml:"Stream"`
}

type xmlMedia struct {
	Bitrate int       `xml:"bitrate,attr"`
	Width   int       `xml:"width,attr"`
	Height  int       `xml:"height,attr"`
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

	// Bulk library listings expose dimensions on the Media element.
	// Individual metadata fetches (GetMediaByKey) include them on Part/Stream.
	// Prefer Media-level; fall back to Stream-level.
	width, height := m.Width, m.Height
	if width == 0 {
		for _, s := range p.Streams {
			if s.StreamType == plexStreamTypeVideo {
				width, height = s.Width, s.Height
				break
			}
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
